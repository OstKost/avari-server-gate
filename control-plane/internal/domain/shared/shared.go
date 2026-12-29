// Package shared is the small domain kernel used by bounded-context packages:
// explicit dependencies, auth context/guard contracts, audit, JSON projections,
// idempotency and health projections. It contains no HTTP routing and no
// domain-specific request handlers.
package shared

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"avari-control-plane/internal/auth"
	"avari-control-plane/internal/config"
	"avari-control-plane/internal/cpsec"
	"avari-control-plane/internal/gate"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
)

// Notifier delivers OTP and billing messages through Telegram (fake in tests).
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

// AuthContext is the authenticated principal attached to a request by the auth
// domain guard and consumed by all other bounded contexts.
type AuthContext struct {
	User     *store.User
	Session  *store.Session
	Claims   *auth.Claims
	AuthTime time.Time
}

// AuthGuard enforces session/role/step-up boundaries without making every
// domain import the auth package.
type AuthGuard interface {
	RequireAuth(w http.ResponseWriter, r *http.Request) (*AuthContext, bool)
	RequireActive(w http.ResponseWriter, r *http.Request, ac *AuthContext) bool
	RequireAdmin(w http.ResponseWriter, r *http.Request, ac *AuthContext) bool
	RequireFreshStepUp(w http.ResponseWriter, r *http.Request, ac *AuthContext) bool
	RequireStepUp(w http.ResponseWriter, r *http.Request, ac *AuthContext, confirm bool) bool
}

// RecoveryEnqueuer is implemented by the bot domain and used by auth password
// recovery without creating an import cycle.
type RecoveryEnqueuer interface {
	EnqueueTelegramRecovery(ctx context.Context, user *store.User, tgID int64, now time.Time) bool
}

// Deps carries explicit infrastructure dependencies. Domain services embed
// Runtime (which embeds Deps) rather than reaching into a global App object.
type Deps struct {
	Cfg            *config.Config
	Store          store.Store
	StoreProvider  func() store.Store
	Gate           *gate.Client
	Cipher         *cpsec.TokenCipher
	JWT            *auth.JWT
	Notifier       Notifier
	Log            *slog.Logger
	Clock          func() time.Time
	Argon2         cpsec.Argon2Params
	Argon2Provider func() cpsec.Argon2Params
	Limiter        *httpapi.RateLimiter
	Origins        *httpapi.OriginPolicy
	WorkerID       string
}

func NewDeps(cfg *config.Config, st store.Store, cipher *cpsec.TokenCipher, jwtSvc *auth.JWT, notifier Notifier, logger *slog.Logger) *Deps {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if notifier == nil {
		notifier = NoopNotifier{}
	}
	if cfg == nil {
		cfg = config.Default()
	}
	return &Deps{
		Cfg:      cfg,
		Store:    st,
		Cipher:   cipher,
		JWT:      jwtSvc,
		Notifier: notifier,
		Log:      logger,
		Clock:    func() time.Time { return time.Now().UTC() },
		Argon2: cpsec.Argon2Params{
			Memory:      cfg.Argon2.MemoryKiB,
			Iterations:  cfg.Argon2.Iterations,
			Parallelism: cfg.Argon2.Parallelism,
			SaltLength:  16,
			KeyLength:   32,
		},
		Limiter: httpapi.NewRateLimiter(func() time.Time { return time.Now().UTC() }),
		Origins: httpapi.NewOriginPolicy(cfg.AllowedOrigins),
	}
}

func (d *Deps) Now() time.Time {
	if d.Clock == nil {
		return time.Now().UTC()
	}
	return d.Clock().UTC()
}

func (d *Deps) DB() store.Store {
	if d.StoreProvider != nil {
		return d.StoreProvider()
	}
	return d.Store
}

func (d *Deps) ArgonParams() cpsec.Argon2Params {
	if d.Argon2Provider != nil {
		return d.Argon2Provider()
	}
	return d.Argon2
}

func (d *Deps) AllowRate(key string, limit int, window time.Duration) (bool, int) {
	if d.Limiter == nil {
		return true, 0
	}
	return d.Limiter.Allow(key, limit, window)
}

func (d *Deps) SettingInt(ctx context.Context, key string, fallback int) int {
	if v, ok, err := d.DB().GetSetting(ctx, key); err == nil && ok {
		var n int
		if _, err := fmt.Sscanf(v, "%d", &n); err == nil {
			return n
		}
	}
	return fallback
}

func (d *Deps) GeneralRateLimit(r *http.Request, userID string) *httpapi.Error {
	limit := d.Cfg.Settings.GeneralRequestsPerUserPerMin
	if userID != "" {
		if ok, retry := d.AllowRate("general:user:"+userID, limit, time.Minute); !ok {
			return httpapi.RateError(retry)
		}
	}
	if ok, retry := d.AllowRate("general:ip:"+httpapi.ClientIP(r), limit*4, time.Minute); !ok {
		return httpapi.RateError(retry)
	}
	return nil
}

// Endpoint decrypts a node Gate token and returns connection parameters. The
// decrypted token lives only in memory for the duration of the request.
func (d *Deps) Endpoint(ctx context.Context, n *store.Node) (gate.NodeEndpoint, error) {
	if d.Gate == nil || d.Cipher == nil {
		return gate.NodeEndpoint{}, errors.New("gate client is not configured")
	}
	if len(n.GateTokenCiphertext) == 0 {
		return gate.NodeEndpoint{}, errors.New("node has no gate token")
	}
	token, err := d.Cipher.DecryptToken(n.ID, n.TokenVersion, n.GateTokenCiphertext)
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

// SeedNode creates or updates a node idempotently by slug. The token is
// encrypted with AES-GCM and never stored or logged in plaintext.
func (d *Deps) SeedNode(ctx context.Context, n *store.Node, token string, caps []store.NodeCapability) (*store.Node, error) {
	now := d.Now()
	if n.ID == "" {
		n.ID = httpapi.NewID()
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
		// Fallback mapping CP node -> Gate exit_id: node slug.
		n.GateExitID = n.Slug
	}
	ports, err := NormalizeProbeTCPPorts(n.ProbeTCPPorts)
	if err != nil {
		return nil, err
	}
	n.ProbeTCPPorts = ports
	if token != "" {
		if d.Cipher == nil {
			return nil, errors.New("token cipher is not configured")
		}
		ct, err := d.Cipher.EncryptToken(n.ID, n.TokenVersion, token, "")
		if err != nil {
			return nil, err
		}
		n.GateTokenCiphertext = ct
	}
	existing, err := d.DB().GetNodeBySlug(ctx, n.Slug)
	if err == nil {
		n.ID = existing.ID
		if token != "" {
			ct, e := d.Cipher.EncryptToken(n.ID, existing.TokenVersion, token, "")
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
		if err := d.DB().UpdateSeedNode(ctx, n, caps); err != nil {
			return nil, err
		}
	} else if errors.Is(err, store.ErrNotFound) {
		n.CreatedAt = now
		n.UpdatedAt = now
		if err := d.DB().InsertNode(ctx, n, caps); err != nil {
			return nil, err
		}
	} else {
		return nil, err
	}
	return d.DB().GetNodeBySlug(ctx, n.Slug)
}

// Runtime combines explicit dependencies with the shared audit, serializer
// and idempotency services. Domain services embed *Runtime for concise access
// to these cross-cutting concerns.
type Runtime struct {
	*Deps
	*Serializer
	*Idempotency
	Health *HealthTracker
}

func NewRuntime(d *Deps) *Runtime {
	r := &Runtime{Deps: d}
	r.Serializer = &Serializer{Deps: d}
	r.Idempotency = &Idempotency{Deps: d}
	r.Health = NewHealthTracker()
	return r
}

type AuditMeta map[string]any

func (r *Runtime) Audit(ctx context.Context, req *http.Request, ac *AuthContext, action, targetType, targetID, opID, result string, meta AuditMeta) {
	ev := &store.AuditEvent{
		ID:          httpapi.NewID(),
		At:          r.Now(),
		Action:      action,
		TargetType:  targetType,
		TargetID:    targetID,
		OperationID: opID,
		Result:      result,
		RequestID:   httpapi.RequestIDFrom(ctx),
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
	if err := r.DB().InsertAudit(ctx, ev); err != nil {
		r.Log.Error("audit insert failed", "error", err.Error(), "action", action)
	}
}

func (r *Runtime) AuditSystem(ctx context.Context, action, targetType, targetID, opID, result string, meta AuditMeta) {
	ev := &store.AuditEvent{
		ID:          httpapi.NewID(),
		At:          r.Now(),
		Action:      action,
		TargetType:  targetType,
		TargetID:    targetID,
		OperationID: opID,
		Result:      result,
		RequestID:   httpapi.RequestIDFrom(ctx),
	}
	if meta != nil {
		if b, err := json.Marshal(meta); err == nil {
			ev.MetadataJSON = string(b)
		}
	}
	if ev.MetadataJSON == "" {
		ev.MetadataJSON = "{}"
	}
	if err := r.DB().InsertAudit(ctx, ev); err != nil {
		r.Log.Error("audit insert failed", "error", err.Error(), "action", action)
	}
}

func NewID() string { return httpapi.NewID() }

func Ptr[T any](v T) *T { return &v }

func ParseTimeValue(s string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t, err = time.Parse(time.RFC3339, s)
	}
	return t, err
}

func ToJSONMap(v any) map[string]any {
	b, _ := json.Marshal(v)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	if m == nil {
		m = map[string]any{}
	}
	return m
}

const (
	AdminNotifRegistrationNew        = "registration_new"
	AdminNotifPasswordResetRequest   = "password_reset_request"
	AdminNotifPasswordResetOTP       = "password_reset_otp"
	AdminNotifRecoveryOTPSent        = "recovery_otp_sent"
	AdminNotifNodeUnavailable        = "node_unavailable"
	AdminNotifNodeRecovered          = "node_recovered"
	AdminNotifCabinetFirstVisit      = "cabinet_first_visit"
	AdminNotifTMAFirstVisit          = "tma_first_visit"
	DefaultAdminNotificationLifetime = 24 * time.Hour
	AvailabilityFeedbackWindow       = 30 * 24 * time.Hour
)

// AdminNotificationInput describes one admin Telegram outbox item.
type AdminNotificationInput struct {
	Kind              string
	UserID            string
	RegistrationID    string
	RecoveryRequestID string
	Login             string
	Payload           any
	Code              string
	TTL               time.Duration
}

// AdminNotifier enqueues admin outbox notifications for bounded contexts that
// must not import the admin package.
type AdminNotifier interface {
	EnqueueAdminNotification(ctx context.Context, in AdminNotificationInput) bool
}

func ParseTelegramID(value string) (int64, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil || id <= 0 {
		return 0, errors.New("invalid telegram id")
	}
	return id, nil
}

// RequireIdempotencyKeyHeader validates the optional/required Idempotency-Key
// header format without replaying a response body.
func RequireIdempotencyKeyHeader(w http.ResponseWriter, r *http.Request, required bool) *httpapi.Error {
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" {
		if required {
			return httpapi.BadRequest("Idempotency-Key header is required")
		}
		return nil
	}
	if len(key) < 8 || len(key) > 128 {
		return httpapi.BadRequest("Idempotency-Key must be 8..128 characters")
	}
	return nil
}
