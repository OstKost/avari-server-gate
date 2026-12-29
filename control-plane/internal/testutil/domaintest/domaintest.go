// Package domaintest provides isolated SQLite/runtime/HTTP helpers for
// bounded-context tests. It intentionally does not import internal/app.
package domaintest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	authcore "avari-control-plane/internal/auth"
	"avari-control-plane/internal/config"
	"avari-control-plane/internal/cpsec"
	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/fakegate"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
	"avari-control-plane/internal/store/sqlite"
)

type Clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *Clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type FakeNotifier struct {
	mu               sync.Mutex
	Codes            []string
	TGIDs            []int64
	StepUpCodes      []string
	StepUpSummaries  []string
	StepUpChallenges []string
	StepUpMessageID  int64
	DeletedMessages  []string
	FailedMessages   []string
	ConfirmedEdits   []string
	BillingMessages  []string
	FailStepUp       bool
}

func (f *FakeNotifier) SendRecoveryCode(_ context.Context, tgID int64, code string, _ time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Codes = append(f.Codes, code)
	f.TGIDs = append(f.TGIDs, tgID)
	return nil
}

func (f *FakeNotifier) SendStepUpCode(_ context.Context, tgID int64, code string, _ time.Duration, summary, challengeID string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.FailStepUp {
		return 0, errors.New("send failed")
	}
	f.StepUpCodes = append(f.StepUpCodes, code)
	f.StepUpSummaries = append(f.StepUpSummaries, summary)
	f.StepUpChallenges = append(f.StepUpChallenges, challengeID)
	f.TGIDs = append(f.TGIDs, tgID)
	f.StepUpMessageID++
	return f.StepUpMessageID, nil
}

func (f *FakeNotifier) DeleteMessage(_ context.Context, chatID, messageID int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.DeletedMessages = append(f.DeletedMessages, fmtPair(chatID, messageID))
	return nil
}

func (f *FakeNotifier) EditMessageFailure(_ context.Context, chatID, messageID int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.FailedMessages = append(f.FailedMessages, fmtPair(chatID, messageID))
	return nil
}

func (f *FakeNotifier) EditMessageConfirmed(_ context.Context, chatID, messageID int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ConfirmedEdits = append(f.ConfirmedEdits, fmtPair(chatID, messageID))
	return nil
}

func (f *FakeNotifier) SendBillingMessage(_ context.Context, tgID int64, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.BillingMessages = append(f.BillingMessages, fmt.Sprintf("%d:%s", tgID, text))
	return nil
}

func fmtPair(a, b int64) string { return fmt.Sprintf("%d:%d", a, b) }

type Env struct {
	Cfg      *config.Config
	Store    *sqlite.DB
	Cipher   *cpsec.TokenCipher
	JWT      *authcore.JWT
	Runtime  *shared.Runtime
	Clock    *Clock
	Notifier *FakeNotifier
	LogBuf   *bytes.Buffer
}

// NewEnv builds an isolated environment with a migrated temporary SQLite DB
// and explicit dependencies. No internal/app.App is constructed.
func NewEnv(t *testing.T) *Env {
	t.Helper()
	cfg := config.Default()
	cfg.ListenAddr = "127.0.0.1:0"
	cfg.DBPath = ":memory:"
	cfg.PublicBaseURL = "https://cp.avari.dev"
	cfg.AllowedOrigins = []string{"https://keys.avari.dev", "https://cp.avari.dev"}
	cfg.WebAuthnRPID = "cp.avari.dev"
	cfg.WebAuthnRPName = "Avari Keys"
	cfg.TelegramBotToken = "EXAMPLE_FAKE_BOT_TOKEN"
	cfg.JWTKey = []byte("EXAMPLE_ONLY_JWT_KEY_FOR_TESTS_0123456789")
	cfg.Argon2 = config.Argon2Config{MemoryKiB: 8 * 1024, Iterations: 1, Parallelism: 1}
	cfg.Settings.RegistrationPerIPPerHour = 1000
	cfg.Settings.AuthAttemptsPerIPPerMinute = 1000
	cfg.Settings.AuthAttemptsPerLoginPerMin = 1000
	cfg.Settings.SecretRequestsPerUserPerMin = 1000
	cfg.Settings.GeneralRequestsPerUserPerMin = 100000
	cfg.Worker.BaseBackoffMS = 500
	cfg.Worker.MaxBackoffMS = 30000
	cfg.Gate.RequestTimeoutMS = 1000
	cfg.Gate.SecretTimeoutMS = 1000
	cfg.Gate.ResponseMaxBytes = 1 << 20

	dbPath := filepath.Join(t.TempDir(), "cp.db")
	st, err := sqlite.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	cipher, err := cpsec.NewTokenCipher(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	clk := &Clock{now: time.Unix(1_800_000_000, 0).UTC()}
	logBuf := &bytes.Buffer{}
	log := slog.New(slog.NewTextHandler(logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	notifier := &FakeNotifier{}
	deps := shared.NewDeps(cfg, st, cipher, authcore.NewJWT(cfg.JWTKey), notifier, log)
	deps.Clock = clk.Now
	deps.Limiter = httpapi.NewRateLimiter(clk.Now)
	deps.Origins = httpapi.NewOriginPolicy(cfg.AllowedOrigins)
	deps.Argon2 = cpsec.Argon2Params{Memory: cfg.Argon2.MemoryKiB, Iterations: cfg.Argon2.Iterations, Parallelism: cfg.Argon2.Parallelism, SaltLength: 16, KeyLength: 32}
	deps.WorkerID = "worker-test"
	e := &Env{
		Cfg: cfg, Store: st, Cipher: cipher, Runtime: shared.NewRuntime(deps),
		Clock: clk, Notifier: notifier, LogBuf: logBuf,
	}
	e.JWT = deps.JWT
	t.Cleanup(func() { _ = st.Close() })
	return e
}

func (e *Env) NewRouter(logger *slog.Logger) *httpapi.Router {
	return httpapi.NewRouter(httpapi.NewOriginPolicy(e.Cfg.AllowedOrigins), logger)
}

// SeedUser creates a user directly in storage with a valid password hash.
func (e *Env) SeedUser(t *testing.T, login, password, role, status, tgID string) *store.User {
	t.Helper()
	hash, err := cpsec.HashPassword(password, e.Runtime.ArgonParams())
	if err != nil {
		t.Fatal(err)
	}
	now := e.Clock.Now()
	u := &store.User{ID: shared.NewID(), Login: login, PasswordHash: hash, Role: role, Status: status, Revision: 1, CreatedAt: now, UpdatedAt: now}
	if tgID != "" {
		tg := tgID
		u.TelegramUserID = &tg
		u.TelegramLinkedAt = &now
	}
	if err := e.Store.CreateUser(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	return u
}

// ActiveSession creates a session row and returns a signed access token plus
// CSRF/refresh values for handler tests.
func (e *Env) ActiveSession(t *testing.T, u *store.User) (access, refresh, csrf, sid string) {
	t.Helper()
	now := e.Clock.Now()
	sid = shared.NewID()
	refreshJTI := shared.NewID()
	csrf = "csrf-test-" + sid
	refresh = "refresh-test-" + sid
	exp := now.Add(e.Cfg.RefreshTTL())
	sess := &store.Session{
		ID: sid, UserID: u.ID, FamilyID: sid, CSRFHash: cpsec.HashToken("csrf", csrf),
		AuthTime: now, ExpiresAt: exp, IP: "192.0.2.10", UserAgent: "test", CreatedAt: now, LastSeenAt: &now,
	}
	rt := &store.RefreshToken{
		JTIHash: cpsec.HashToken("refresh_jti", refreshJTI), SessionID: sid, FamilyID: sid,
		UserID: u.ID, ExpiresAt: exp, CreatedAt: now,
	}
	if err := e.Store.CreateSessionWithRefresh(context.Background(), sess, rt); err != nil {
		t.Fatal(err)
	}
	access, err := e.JWT.Sign(authcore.Claims{
		Sub: u.ID, Role: u.Role, Sid: sid, AuthTime: now.Unix(),
		Type: "access", JTI: shared.NewID(), Iat: now.Unix(), Exp: now.Add(e.Cfg.AccessTTL()).Unix(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return access, refresh, csrf, sid
}

// FakeGuard returns a configured principal and records guard calls for
// handlers that depend on shared.AuthGuard.
type FakeGuard struct {
	Auth  *shared.AuthContext
	Deny  bool
	Calls []string
}

func (g *FakeGuard) RequireAuth(w http.ResponseWriter, r *http.Request) (*shared.AuthContext, bool) {
	g.Calls = append(g.Calls, "auth")
	if g.Deny || g.Auth == nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "UNAUTHENTICATED", "Authentication required"))
		return nil, false
	}
	return g.Auth, true
}

func (g *FakeGuard) RequireActive(w http.ResponseWriter, r *http.Request, ac *shared.AuthContext) bool {
	g.Calls = append(g.Calls, "active")
	if ac != nil && ac.User != nil && ac.User.Status != "active" {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "APPROVAL_REQUIRED", "Account approval is required"))
		return false
	}
	return true
}

func (g *FakeGuard) RequireAdmin(w http.ResponseWriter, r *http.Request, ac *shared.AuthContext) bool {
	g.Calls = append(g.Calls, "admin")
	if ac == nil || ac.User == nil || ac.User.Role != "admin" || ac.User.Status != "active" {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "ADMIN_ONLY", "Administrator role required"))
		return false
	}
	return true
}

func (g *FakeGuard) RequireFreshStepUp(w http.ResponseWriter, r *http.Request, ac *shared.AuthContext) bool {
	g.Calls = append(g.Calls, "fresh")
	if g.Deny {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "STEP_UP_REQUIRED", "Fresh step-up confirmation is required"))
		return false
	}
	return true
}

func (g *FakeGuard) RequireStepUp(w http.ResponseWriter, r *http.Request, ac *shared.AuthContext, confirm bool) bool {
	g.Calls = append(g.Calls, "stepup")
	if !confirm || g.Deny {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "STEP_UP_REQUIRED", "Fresh step-up confirmation is required"))
		return false
	}
	return g.RequireAdmin(w, r, ac)
}

// Request performs an HTTP request against a handler and returns the recorder.
func Request(h http.Handler, method, path string, body any, headers map[string]string) *httptest.ResponseRecorder {
	var rdr io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			panic(err)
		}
		rdr = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, rdr)
	req.RemoteAddr = "192.0.2.10:12345"
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func Decode(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
			t.Fatalf("invalid JSON (status %d): %s", rec.Code, rec.Body.String())
		}
	}
	return m
}

// StartFakeGate starts an in-process fake Gate HTTP server.
func StartFakeGate(t *testing.T) (*fakegate.Server, *httptest.Server) {
	t.Helper()
	fake := fakegate.New()
	srv := httptest.NewServer(fake.Handler())
	t.Cleanup(srv.Close)
	return fake, srv
}

// GrantAllNodes creates or updates the shared "test-all" access group with all
// ordinary nodes and adds the user to it. Tests that exercise unrelated flows
// use it to preserve the pre-group default access.
func GrantAllNodes(t testing.TB, st store.Store, userID string) {
	t.Helper()
	ctx := context.Background()
	nodes, err := st.ListNodesWithCapabilities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	nodeIDs := make([]string, 0, len(nodes))
	for i := range nodes {
		if !nodes[i].Node.AdminOnly {
			nodeIDs = append(nodeIDs, nodes[i].Node.ID)
		}
	}
	groups, err := st.ListAccessGroups(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var group *store.AccessGroup
	for i := range groups {
		if groups[i].Name == "test-all" {
			group = &groups[i]
			break
		}
	}
	now := time.Now().UTC()
	if group == nil {
		group = &store.AccessGroup{ID: "grp-test-all", Name: "test-all", Revision: 1, CreatedAt: now, UpdatedAt: now}
		if err := st.CreateAccessGroup(ctx, group); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.ReplaceAccessGroupNodes(ctx, group.ID, nodeIDs, now); err != nil {
		t.Fatal(err)
	}
	if err := st.AddUserAccessGroups(ctx, userID, []string{group.ID}, now); err != nil {
		t.Fatal(err)
	}
}
