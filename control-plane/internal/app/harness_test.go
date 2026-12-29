package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"avari-control-plane/internal/auth"
	"avari-control-plane/internal/config"
	"avari-control-plane/internal/cpsec"
	"avari-control-plane/internal/fakegate"
	"avari-control-plane/internal/store"
	"avari-control-plane/internal/store/sqlite"
)

type fakeNotifier struct {
	codes            []string
	tgIDs            []int64
	stepUpCodes      []string
	stepUpSummaries  []string
	stepUpChallenges []string
	stepUpMessageID  int64
	deletedMessages  []string
	failedMessages   []string
	confirmedEdits   []string
	billingMessages  []string
}

func (f *fakeNotifier) SendRecoveryCode(ctx context.Context, tgID int64, code string, ttl time.Duration) error {
	f.codes = append(f.codes, code)
	f.tgIDs = append(f.tgIDs, tgID)
	return nil
}

func (f *fakeNotifier) SendStepUpCode(ctx context.Context, tgID int64, code string, ttl time.Duration, summary, challengeID string) (int64, error) {
	f.stepUpCodes = append(f.stepUpCodes, code)
	f.stepUpSummaries = append(f.stepUpSummaries, summary)
	f.stepUpChallenges = append(f.stepUpChallenges, challengeID)
	f.tgIDs = append(f.tgIDs, tgID)
	f.stepUpMessageID++
	return f.stepUpMessageID, nil
}

func (f *fakeNotifier) DeleteMessage(ctx context.Context, chatID, messageID int64) error {
	f.deletedMessages = append(f.deletedMessages, fmt.Sprintf("%d:%d", chatID, messageID))
	return nil
}

func (f *fakeNotifier) EditMessageFailure(ctx context.Context, chatID, messageID int64) error {
	f.failedMessages = append(f.failedMessages, fmt.Sprintf("%d:%d", chatID, messageID))
	return nil
}

func (f *fakeNotifier) EditMessageConfirmed(ctx context.Context, chatID, messageID int64) error {
	f.confirmedEdits = append(f.confirmedEdits, fmt.Sprintf("%d:%d", chatID, messageID))
	return nil
}

func (f *fakeNotifier) SendBillingMessage(ctx context.Context, tgID int64, text string) error {
	f.billingMessages = append(f.billingMessages, fmt.Sprintf("%d:%s", tgID, text))
	return nil
}

type testEnv struct {
	t        *testing.T
	cfg      *config.Config
	st       *sqlite.DB
	dbPath   string
	fake     *fakegate.Server
	gateSrv  *httptest.Server
	app      *App
	now      time.Time
	logBuf   *bytes.Buffer
	notifier *fakeNotifier
}

func newEnv(t *testing.T) *testEnv {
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
	fake := fakegate.New()
	gateSrv := httptest.NewServer(fake.Handler())
	logBuf := &bytes.Buffer{}
	log := slog.New(slog.NewTextHandler(logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	env := &testEnv{t: t, cfg: cfg, st: st, dbPath: dbPath, fake: fake, gateSrv: gateSrv, logBuf: logBuf, notifier: &fakeNotifier{}}
	env.now = time.Unix(1_800_000_000, 0).UTC()
	a := New(cfg, st, cipher, auth.NewJWT(cfg.JWTKey), env.notifier, log)
	a.Now = func() time.Time { return env.now }
	env.app = a
	t.Cleanup(func() {
		gateSrv.Close()
		_ = st.Close()
	})
	return env
}

func (e *testEnv) advance(d time.Duration) { e.now = e.now.Add(d) }

type session struct {
	Access  string
	CSRF    string
	Refresh string
	UserID  string
}

func (e *testEnv) seedUser(login, password, role, status, tgID string) *store.User {
	e.t.Helper()
	hash, err := cpsec.HashPassword(password, e.app.argonParams())
	if err != nil {
		e.t.Fatal(err)
	}
	now := e.now
	u := &store.User{ID: newID(), Login: login, PasswordHash: hash, Role: role, Status: status, Revision: 1, CreatedAt: now, UpdatedAt: now}
	if tgID != "" {
		tg := tgID
		u.TelegramUserID = &tg
		u.TelegramLinkedAt = &now
	}
	if err := e.st.CreateUser(context.Background(), u); err != nil {
		e.t.Fatal(err)
	}
	if role != "admin" {
		e.grantTestAccess(u.ID)
	}
	return u
}

func (e *testEnv) testGroupID() string {
	e.t.Helper()
	ctx := context.Background()
	groups, _ := e.st.ListAccessGroups(ctx)
	for i := range groups {
		if groups[i].ID == "grp-test-all" {
			return "grp-test-all"
		}
	}
	if err := e.st.CreateAccessGroup(ctx, &store.AccessGroup{ID: "grp-test-all", Name: "test-all", Revision: 1, CreatedAt: e.now, UpdatedAt: e.now}); err != nil {
		e.t.Fatal(err)
	}
	return "grp-test-all"
}

func (e *testEnv) grantTestAccess(userID string) {
	e.t.Helper()
	ctx := context.Background()
	groups, err := e.st.ListAccessGroups(ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	var group *store.AccessGroup
	for i := range groups {
		if groups[i].Name == "test-all" {
			group = &groups[i]
			break
		}
	}
	if group == nil {
		group = &store.AccessGroup{ID: "grp-test-all", Name: "test-all", Revision: 1, CreatedAt: e.now, UpdatedAt: e.now}
		if err := e.st.CreateAccessGroup(ctx, group); err != nil {
			e.t.Fatal(err)
		}
	}
	if err := e.st.AddUserAccessGroups(ctx, userID, []string{group.ID}, e.now); err != nil {
		e.t.Fatal(err)
	}
}

func (e *testEnv) refreshTestAccessNodes() {
	e.t.Helper()
	ctx := context.Background()
	nodes, err := e.st.ListNodes(ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	var ids []string
	for i := range nodes {
		if !nodes[i].AdminOnly {
			ids = append(ids, nodes[i].ID)
		}
	}
	if err := e.st.ReplaceAccessGroupNodes(ctx, "grp-test-all", ids, e.now); err != nil {
		// The group may not exist yet when an admin-only node is seeded first.
		if len(ids) > 0 {
			e.t.Fatal(err)
		}
	}
}

func (e *testEnv) addNode(slug, displayName, country string, adminOnly bool, health string, caps ...store.NodeCapability) *store.Node {
	e.t.Helper()
	now := e.now
	n := &store.Node{
		ID: newID(), Slug: slug, DisplayName: displayName, Country: country, Enabled: true, AdminOnly: adminOnly,
		GateURL: e.gateSrv.URL, GateExitID: slug, Health: health, GateReachable: health == "healthy",
		Revision: 1, TokenVersion: 1, CreatedAt: now, UpdatedAt: now,
	}
	if health == "healthy" {
		lc := now
		n.LastCheckedAt = &lc
	}
	for i := range caps {
		caps[i].NodeID = n.ID
	}
	node, err := e.app.SeedNode(context.Background(), n, "EXAMPLE_FAKE_GATE_TOKEN_"+slug, caps)
	if err != nil {
		e.t.Fatal(err)
	}
	if !adminOnly {
		// Ensure the shared group exists even if no ordinary user was seeded yet.
		groups, _ := e.st.ListAccessGroups(context.Background())
		found := false
		for i := range groups {
			if groups[i].ID == "grp-test-all" {
				found = true
				break
			}
		}
		if !found {
			_ = e.st.CreateAccessGroup(context.Background(), &store.AccessGroup{ID: "grp-test-all", Name: "test-all", Revision: 1, CreatedAt: now, UpdatedAt: now})
		}
		e.refreshTestAccessNodes()
	}
	return node
}

func capDirect(protocol string, maxCred int) store.NodeCapability {
	return store.NodeCapability{Protocol: protocol, Direct: true, MaxCredentials: maxCred, CapacityWarningPercent: 80}
}

func capEntry(protocol string, maxCred int) store.NodeCapability {
	return store.NodeCapability{Protocol: protocol, CascadeEntry: true, SplitEnabled: true, MaxCredentials: maxCred, CapacityWarningPercent: 80}
}

func capExit(protocol string) store.NodeCapability {
	return store.NodeCapability{Protocol: protocol, CascadeExit: true, SplitEnabled: true, CapacityWarningPercent: 80}
}

func (e *testEnv) request(method, path string, body any, token string, headers map[string]string) *httptest.ResponseRecorder {
	e.t.Helper()
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			e.t.Fatal(err)
		}
		rdr = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, rdr)
	req.RemoteAddr = "192.0.2.10:12345"
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	e.app.Handler().ServeHTTP(rec, req)
	return rec
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
			t.Fatalf("invalid json response (status %d): %s", rec.Code, rec.Body.String())
		}
	}
	return m
}

func errCode(m map[string]any) string {
	if e, ok := m["error"].(map[string]any); ok {
		if c, ok := e["code"].(string); ok {
			return c
		}
	}
	return ""
}

func (e *testEnv) loginRec(login, password string) (session, *httptest.ResponseRecorder) {
	e.t.Helper()
	rec := e.request("POST", "/v1/auth/login", map[string]string{"login": login, "password": password}, "", nil)
	if rec.Code != 200 {
		e.t.Fatalf("login %s failed: %d %s", login, rec.Code, rec.Body.String())
	}
	m := decodeBody(e.t, rec)
	s := session{Access: m["access_token"].(string), CSRF: m["csrf_token"].(string), UserID: m["user"].(map[string]any)["user_id"].(string)}
	for _, c := range rec.Result().Cookies() {
		if c.Name == refreshCookieName {
			s.Refresh = c.Value
		}
	}
	if s.Refresh == "" {
		e.t.Fatal("no refresh cookie set")
	}
	return s, rec
}

func (e *testEnv) login(login, password string) session {
	e.t.Helper()
	s, _ := e.loginRec(login, password)
	return s
}

func (e *testEnv) stepUp(s *session, password string) {
	e.t.Helper()
	rec := e.request("POST", "/v1/auth/step-up", map[string]any{"method": "password", "password": password}, s.Access, nil)
	if rec.Code != 200 {
		e.t.Fatalf("step-up failed: %d %s", rec.Code, rec.Body.String())
	}
	m := decodeBody(e.t, rec)
	s.Access = m["access_token"].(string)
}

func (e *testEnv) adminSession(login, password string) session {
	e.t.Helper()
	e.seedUser(login, password, "admin", "active", "")
	return e.login(login, password)
}

func (e *testEnv) userSession(login, password string) session {
	e.t.Helper()
	e.seedUser(login, password, "user", "active", "")
	return e.login(login, password)
}

func (e *testEnv) processOnce() int {
	e.t.Helper()
	n, err := e.app.ProcessOnce(context.Background())
	if err != nil {
		e.t.Fatalf("process once: %v", err)
	}
	return n
}

func (e *testEnv) auditActions() []string {
	e.t.Helper()
	evs, _, err := e.st.ListAudit(context.Background(), store.AuditFilter{Limit: 100})
	if err != nil {
		e.t.Fatal(err)
	}
	out := make([]string, 0, len(evs))
	for _, ev := range evs {
		out = append(out, ev.Action)
	}
	return out
}

func hasString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func countString(list []string, want string) int {
	n := 0
	for _, s := range list {
		if s == want {
			n++
		}
	}
	return n
}

func bearer(s session) map[string]string {
	return map[string]string{"Authorization": "Bearer " + s.Access}
}

func cookieHeaders(s session, csrf string) map[string]string {
	return map[string]string{
		"Origin":       "https://cp.avari.dev",
		"Cookie":       refreshCookieName + "=" + s.Refresh,
		"X-CSRF-Token": csrf,
	}
}

func (e *testEnv) createProfile(s session, protocol, route string, headers map[string]string) *httptest.ResponseRecorder {
	e.t.Helper()
	if headers == nil {
		headers = map[string]string{}
	}
	headers["Authorization"] = "Bearer " + s.Access
	headers["Idempotency-Key"] = newID()
	return e.request("POST", "/v1/profiles", map[string]any{"protocol": protocol, "route": route}, "", headers)
}

func (e *testEnv) createAndApply(s session, protocol, route string) (profileID string) {
	e.t.Helper()
	rec := e.createProfile(s, protocol, route, nil)
	if rec.Code != 202 {
		e.t.Fatalf("create profile failed: %d %s", rec.Code, rec.Body.String())
	}
	m := decodeBody(e.t, rec)
	profileID = m["profile"].(map[string]any)["profile_id"].(string)
	e.processOnce()
	return profileID
}

func (e *testEnv) getProfileAs(sessionToken, profileID string) map[string]any {
	e.t.Helper()
	rec := e.request("GET", "/v1/profiles/"+profileID, nil, sessionToken, nil)
	if rec.Code != 200 {
		e.t.Fatalf("get profile failed: %d %s", rec.Code, rec.Body.String())
	}
	return decodeBody(e.t, rec)
}

func containsSecretLeak(env *testEnv, secrets ...string) {
	env.t.Helper()
	for _, sec := range secrets {
		if strings.Contains(env.logBuf.String(), sec) {
			env.t.Fatalf("secret leaked into logs: %q", sec)
		}
	}
}
