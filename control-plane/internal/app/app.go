// Package app реализует HTTP API Control Plane, бизнес-логику онбординга,
// профилей, outbox-воркера, reconcile и health-loop.
package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"avari-control-plane/internal/auth"
	"avari-control-plane/internal/config"
	"avari-control-plane/internal/cpsec"
	"avari-control-plane/internal/gate"
	"avari-control-plane/internal/store"
)

// Notifier доставляет OTP через Telegram-бота (в тестах — fake).
type Notifier interface {
	SendRecoveryCode(ctx context.Context, tgID int64, code string, ttl time.Duration) error
	SendStepUpCode(ctx context.Context, tgID int64, code string, ttl time.Duration, summary, challengeID string) (int64, error)
	DeleteMessage(ctx context.Context, chatID, messageID int64) error
	EditMessageFailure(ctx context.Context, chatID, messageID int64) error
	EditMessageConfirmed(ctx context.Context, chatID, messageID int64) error
	SendBillingMessage(ctx context.Context, tgID int64, text string) error
}

type NoopNotifier struct{}

func (NoopNotifier) SendRecoveryCode(context.Context, int64, string, time.Duration) error { return nil }
func (NoopNotifier) SendStepUpCode(context.Context, int64, string, time.Duration, string, string) (int64, error) {
	return 0, errors.New("telegram notifier is not configured")
}
func (NoopNotifier) DeleteMessage(context.Context, int64, int64) error        { return nil }
func (NoopNotifier) EditMessageFailure(context.Context, int64, int64) error   { return nil }
func (NoopNotifier) EditMessageConfirmed(context.Context, int64, int64) error { return nil }
func (NoopNotifier) SendBillingMessage(context.Context, int64, string) error  { return nil }

type App struct {
	Cfg      *config.Config
	Store    store.Store
	Gate     *gate.Client
	Cipher   *cpsec.TokenCipher
	JWT      *auth.JWT
	Notifier Notifier
	Log      *slog.Logger

	// DiagnosticProber выполняет активные пробы доступности узлов.
	// В тестах подменяется детерминированной реализацией.
	DiagnosticProber DiagnosticProber

	Now      func() time.Time
	Argon2   cpsec.Argon2Params
	workerID string

	rateMu sync.Mutex
	rates  map[string]*rateWindow

	splitMu           sync.RWMutex
	splitObservations map[string]entrySplitObservation

	gateCapsMu sync.RWMutex
	gateCaps   map[string]gateCapabilityObservation

	healthMu       sync.Mutex
	healthCounters map[string]*nodeHealthCounter

	MCPExports *MCPExportStore

	handler http.Handler
}

// New создаёт приложение. cipher/jwt/notifier могут быть nil для CLI-режима.
func New(cfg *config.Config, st store.Store, cipher *cpsec.TokenCipher, jwtSvc *auth.JWT, notifier Notifier, logger *slog.Logger) *App {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if notifier == nil {
		notifier = NoopNotifier{}
	}
	var gc *gate.Client
	if cipher != nil {
		connectTimeout := time.Duration(cfg.Gate.ConnectTimeoutMS) * time.Millisecond
		httpT := &gate.HTTPTransport{MaxBytes: cfg.Gate.ResponseMaxBytes}
		sshT := gate.NewSSHTransport(cfg.Gate.RemoteAddr, connectTimeout, cfg.Gate.ResponseMaxBytes)
		if cfg.Gate.UseJumpFallback {
			if jd := newJumpDialer(cfg.SSHJump); jd != nil {
				sshT = gate.NewSSHTransportWithFallback(cfg.Gate.RemoteAddr, connectTimeout, cfg.Gate.ResponseMaxBytes, jd)
			}
		}
		tr := &hybridTransport{http: httpT, ssh: sshT}
		gc = gate.NewClient(tr, gate.Options{
			RequestTimeout:       time.Duration(cfg.Gate.RequestTimeoutMS) * time.Millisecond,
			SecretTimeout:        time.Duration(cfg.Gate.SecretTimeoutMS) * time.Millisecond,
			MaxConcurrency:       cfg.Gate.MaxConcurrency,
			BreakerFailureThresh: cfg.Gate.BreakerFailureThresh,
			BreakerSuccessThresh: cfg.Gate.BreakerSuccessThresh,
			BreakerCooldown:      time.Duration(cfg.Gate.BreakerCooldownSeconds) * time.Second,
		}, nil)
	}
	a := &App{
		Cfg:      cfg,
		Store:    st,
		Gate:     gc,
		Cipher:   cipher,
		JWT:      jwtSvc,
		Notifier: notifier,
		Log:      logger,
		Now:      func() time.Time { return time.Now().UTC() },
		Argon2: cpsec.Argon2Params{
			Memory:      cfg.Argon2.MemoryKiB,
			Iterations:  cfg.Argon2.Iterations,
			Parallelism: cfg.Argon2.Parallelism,
			SaltLength:  16,
			KeyLength:   32,
		},
		workerID:       "worker-" + uuid.NewString(),
		rates:          map[string]*rateWindow{},
		healthCounters: map[string]*nodeHealthCounter{},
		MCPExports:     NewMCPExportStore(mcpExportTTL, mcpExportMaxEntries),
	}
	a.DiagnosticProber = NewDefaultDiagnosticProber(cfg.Diagnostics)
	if cfg.Diagnostics.ProbeFallback.Enabled {
		if jd := newJumpDialer(cfg.SSHJump); jd != nil {
			a.DiagnosticProber = NewDefaultDiagnosticProberWithFallback(cfg.Diagnostics, jd)
		}
	}
	a.handler = a.routes()
	return a
}

func (a *App) now() time.Time { return a.Now().UTC() }

// newJumpDialer создаёт jump dialer только при полном наборе обязательных
// полей (host/key_file/host_key_pin). Неполный конфиг = fallback выключен.
func newJumpDialer(cfg config.SSHJumpConfig) *gate.JumpDialer {
	if strings.TrimSpace(cfg.Host) == "" || strings.TrimSpace(cfg.KeyFile) == "" || strings.TrimSpace(cfg.HostKeyPin) == "" {
		return nil
	}
	return gate.NewJumpDialer(gate.JumpConfig{
		Host: cfg.Host, Port: cfg.Port, User: cfg.User, KeyFile: cfg.KeyFile,
		HostKeyPin: cfg.HostKeyPin, ConnectTimeout: time.Duration(cfg.ConnectTimeoutMS) * time.Millisecond,
	})
}

// normalizeProbeTCPPorts валидирует per-node список портов, сохраняя
// tri-state: nil = глобальный fallback, непустой указатель на [] = явный пустой.
func normalizeProbeTCPPorts(in *[]int) (*[]int, error) {
	if in == nil {
		return nil, nil
	}
	seen := map[int]bool{}
	out := make([]int, 0, len(*in))
	for _, port := range *in {
		if port < 1 || port > 65535 {
			return nil, fmt.Errorf("probe_tcp_ports must contain ports 1..65535")
		}
		if seen[port] {
			continue
		}
		seen[port] = true
		out = append(out, port)
	}
	return &out, nil
}

func newID() string {
	if id, err := uuid.NewV7(); err == nil {
		return id.String()
	}
	return uuid.NewString()
}

// hybridTransport: если у узла задан gate_url (fake/dev) — HTTP, иначе SSH.
type hybridTransport struct {
	http *gate.HTTPTransport
	ssh  *gate.SSHTransport
}

func (h *hybridTransport) Do(ctx context.Context, node gate.NodeEndpoint, method, path string, body []byte) (*http.Response, []byte, error) {
	if node.GateURL != "" {
		return h.http.Do(ctx, node, method, path, body)
	}
	return h.ssh.Do(ctx, node, method, path, body)
}

func (h *hybridTransport) Close(nodeID string) {
	h.http.Close(nodeID)
	h.ssh.Close(nodeID)
}

// SeedNode создаёт/обновляет узел (идемпотентно по slug). Токен шифруется AES-GCM.
func (a *App) SeedNode(ctx context.Context, n *store.Node, token string, caps []store.NodeCapability) (*store.Node, error) {
	now := a.now()
	if n.ID == "" {
		n.ID = newID()
	}
	if n.TokenVersion <= 0 {
		n.TokenVersion = 1
	}
	if n.Revision <= 0 {
		n.Revision = 1
	}
	if n.Health == "" {
		n.Health = "unknown"
	}
	if n.SSHPort <= 0 {
		n.SSHPort = 22
	}
	if n.SSHUser == "" {
		n.SSHUser = "avari-cp"
	}
	if n.GateExitID == "" {
		// Fallback mapping CP node -> Gate exit_id: slug узла.
		n.GateExitID = n.Slug
	}
	ports, err := normalizeProbeTCPPorts(n.ProbeTCPPorts)
	if err != nil {
		return nil, err
	}
	n.ProbeTCPPorts = ports
	if token != "" {
		if a.Cipher == nil {
			return nil, errors.New("token cipher is not configured")
		}
		ct, err := a.Cipher.EncryptToken(n.ID, n.TokenVersion, token, "")
		if err != nil {
			return nil, err
		}
		n.GateTokenCiphertext = ct
	}
	existing, err := a.Store.GetNodeBySlug(ctx, n.Slug)
	if err == nil {
		n.ID = existing.ID
		if token != "" {
			ct, e := a.Cipher.EncryptToken(n.ID, existing.TokenVersion, token, "")
			if e != nil {
				return nil, e
			}
			n.GateTokenCiphertext = ct
		} else {
			n.GateTokenCiphertext = existing.GateTokenCiphertext
		}
		n.TokenVersion = existing.TokenVersion
		n.CreatedAt = existing.CreatedAt
		n.UpdatedAt = now
		if err := a.Store.UpdateSeedNode(ctx, n, caps); err != nil {
			return nil, err
		}
	} else if errors.Is(err, store.ErrNotFound) {
		n.CreatedAt = now
		n.UpdatedAt = now
		if err := a.Store.InsertNode(ctx, n, caps); err != nil {
			return nil, err
		}
	} else {
		return nil, err
	}
	return a.Store.GetNodeBySlug(ctx, n.Slug)
}

// Endpoint расшифровывает токен Gate и возвращает параметры подключения.
// Расшифрованный токен живёт только в памяти на время запроса.
func (a *App) Endpoint(ctx context.Context, n *store.Node) (gate.NodeEndpoint, error) {
	if a.Gate == nil || a.Cipher == nil {
		return gate.NodeEndpoint{}, errors.New("gate client is not configured")
	}
	if len(n.GateTokenCiphertext) == 0 {
		return gate.NodeEndpoint{}, errors.New("node has no gate token")
	}
	token, err := a.Cipher.DecryptToken(n.ID, n.TokenVersion, n.GateTokenCiphertext)
	if err != nil {
		return gate.NodeEndpoint{}, err
	}
	return gate.NodeEndpoint{
		NodeID:     n.ID,
		GateURL:    n.GateURL,
		SSHHost:    n.SSHHost,
		SSHPort:    n.SSHPort,
		SSHUser:    n.SSHUser,
		SSHKeyRef:  n.SSHKeyRef,
		HostKeyPin: n.HostKeyPin,
		Token:      token,
	}, nil
}

func (a *App) settingInt(ctx context.Context, key string, fallback int) int {
	if v, ok, err := a.Store.GetSetting(ctx, key); err == nil && ok {
		var n int
		if _, err := fmt.Sscanf(v, "%d", &n); err == nil {
			return n
		}
	}
	return fallback
}

// --- audit ---

type auditMeta map[string]any

func (a *App) audit(ctx context.Context, r *http.Request, ac *authContext, action, targetType, targetID, opID, result string, meta auditMeta) {
	ev := &store.AuditEvent{
		ID:          newID(),
		At:          a.now(),
		Action:      action,
		TargetType:  targetType,
		TargetID:    targetID,
		OperationID: opID,
		Result:      result,
		RequestID:   requestIDFrom(ctx),
	}
	if ac != nil && ac.User != nil {
		ev.ActorID = ac.User.ID
		ev.ActorLogin = ac.User.Login
		ev.ActorRole = ac.User.Role
	}
	if meta != nil {
		if b, err := json.Marshal(meta); err == nil {
			ev.MetadataJSON = string(b)
		}
	}
	if ev.MetadataJSON == "" {
		ev.MetadataJSON = "{}"
	}
	if err := a.Store.InsertAudit(ctx, ev); err != nil {
		a.Log.Error("audit insert failed", "error", err.Error(), "action", action)
	}
}

func (a *App) auditSystem(ctx context.Context, action, targetType, targetID, opID, result string, meta auditMeta) {
	ev := &store.AuditEvent{ID: newID(), At: a.now(), Action: action, TargetType: targetType, TargetID: targetID, OperationID: opID, Result: result, RequestID: requestIDFrom(ctx)}
	if meta != nil {
		if b, err := json.Marshal(meta); err == nil {
			ev.MetadataJSON = string(b)
		}
	}
	if ev.MetadataJSON == "" {
		ev.MetadataJSON = "{}"
	}
	if err := a.Store.InsertAudit(ctx, ev); err != nil {
		a.Log.Error("audit insert failed", "error", err.Error(), "action", action)
	}
}

// --- API errors ---

type apiError struct {
	Status     int
	Code       string
	Message    string
	Details    any
	RetryAfter int
}

func (e *apiError) Error() string { return e.Code + ": " + e.Message }

func errf(status int, code, msg string) *apiError {
	return &apiError{Status: status, Code: code, Message: msg}
}

func badRequest(msg string) *apiError { return errf(http.StatusBadRequest, "VALIDATION_ERROR", msg) }

func errNotFound(code string) *apiError { return errf(http.StatusNotFound, code, "Resource not found") }

type ctxKey string

const ctxReqID ctxKey = "req_id"

func requestIDFrom(ctx context.Context) string {
	if v, ok := ctx.Value(ctxReqID).(string); ok {
		return v
	}
	return ""
}

func (a *App) writeError(w http.ResponseWriter, r *http.Request, e *apiError) {
	if e.Status == 0 {
		e.Status = http.StatusInternalServerError
	}
	if e.Code == "" {
		e.Code = "INTERNAL_ERROR"
	}
	if e.RetryAfter > 0 {
		w.Header().Set("Retry-After", fmt.Sprint(e.RetryAfter))
	}
	if e.Status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Bearer realm="avari-cp", error="invalid_token"`)
	}
	reqID := requestIDFrom(r.Context())
	if reqID == "" {
		reqID = "req_" + newID()
	}
	writeJSON(w, e.Status, map[string]any{
		"error": map[string]any{
			"code":       e.Code,
			"message":    e.Message,
			"request_id": reqID,
			"details":    e.Details,
		},
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	if v == nil {
		return
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func setNoStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
}

// --- JSON decoding ---

func decodeJSONBody(r *http.Request, dst any, allowEmpty bool) ([]byte, *apiError) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20+1))
	if err != nil {
		return nil, badRequest("unable to read request body")
	}
	if len(body) > 1<<20 {
		return nil, errf(http.StatusRequestEntityTooLarge, "VALIDATION_ERROR", "request body too large")
	}
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		if allowEmpty {
			return body, nil
		}
		return body, badRequest("request body is required")
	}
	dec := json.NewDecoder(strings.NewReader(string(body)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return body, badRequest("invalid JSON body")
	}
	if dec.More() {
		return body, badRequest("invalid JSON body")
	}
	return body, nil
}

func hashRequest(r *http.Request, body []byte) string {
	h := sha256.New()
	h.Write([]byte(r.Method))
	h.Write([]byte(" "))
	h.Write([]byte(r.URL.Path))
	h.Write([]byte("\n"))
	h.Write(body)
	return hex.EncodeToString(h.Sum(nil))
}

// --- rate limiting ---

type rateWindow struct {
	start time.Time
	count int
}

func (a *App) allowRate(key string, limit int, window time.Duration) (bool, int) {
	if limit <= 0 {
		return true, 0
	}
	now := a.now()
	a.rateMu.Lock()
	defer a.rateMu.Unlock()
	if len(a.rates) > 50000 {
		for k, v := range a.rates {
			if now.Sub(v.start) > window*2 {
				delete(a.rates, k)
			}
		}
	}
	w, ok := a.rates[key]
	if !ok || now.Sub(w.start) >= window {
		a.rates[key] = &rateWindow{start: now, count: 1}
		return true, 0
	}
	if w.count >= limit {
		remaining := window - now.Sub(w.start)
		secs := int(math.Ceil(remaining.Seconds()))
		if secs < 1 {
			secs = 1
		}
		return false, secs
	}
	w.count++
	return true, 0
}

func rateError(retry int) *apiError {
	e := errf(http.StatusTooManyRequests, "RATE_LIMITED", "Too many requests")
	e.RetryAfter = retry
	return e
}

func clientIP(r *http.Request) string {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		peer = r.RemoteAddr
	}
	if ip := net.ParseIP(peer); ip != nil && ip.IsLoopback() {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			first := strings.TrimSpace(strings.Split(xff, ",")[0])
			if first != "" {
				return first
			}
		}
		if xr := r.Header.Get("X-Real-IP"); xr != "" {
			return xr
		}
	}
	return peer
}

func (a *App) generalRateLimit(w http.ResponseWriter, r *http.Request, userID string) *apiError {
	limit := a.Cfg.Settings.GeneralRequestsPerUserPerMin
	if userID != "" {
		if ok, retry := a.allowRate("general:user:"+userID, limit, time.Minute); !ok {
			return rateError(retry)
		}
	}
	if ok, retry := a.allowRate("general:ip:"+clientIP(r), limit*4, time.Minute); !ok {
		return rateError(retry)
	}
	return nil
}

// --- misc helpers ---

func (a *App) argonParams() cpsec.Argon2Params { return a.Argon2 }

func parseTimeValue(s string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t, err = time.Parse(time.RFC3339, s)
	}
	return t, err
}

func ptr[T any](v T) *T { return &v }

func toJSONMap(v any) map[string]any {
	b, _ := json.Marshal(v)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	if m == nil {
		m = map[string]any{}
	}
	return m
}
