package shared

import (
	"bytes"
	"context"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	authcore "avari-control-plane/internal/auth"
	"avari-control-plane/internal/config"
	"avari-control-plane/internal/cpsec"
	"avari-control-plane/internal/gate"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
	"avari-control-plane/internal/store/sqlite"
)

func testEnv(t *testing.T) *EnvForTest {
	t.Helper()
	cfg := config.Default()
	cfg.JWTKey = []byte("EXAMPLE_ONLY_JWT_KEY_FOR_TESTS_0123456789")
	cfg.AllowedOrigins = []string{"https://cp.avari.dev"}
	cfg.Settings.GeneralRequestsPerUserPerMin = 1
	ctx := context.Background()
	st, err := sqlite.Open(filepath.Join(t.TempDir(), "cp.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cipher, err := cpsec.NewTokenCipher(bytes.Repeat([]byte{3}, 32))
	if err != nil {
		t.Fatal(err)
	}
	deps := NewDeps(cfg, st, cipher, authcore.NewJWT(cfg.JWTKey), nil, nil)
	now := time.Unix(1_800_000_000, 0).UTC()
	deps.Clock = func() time.Time { return now }
	deps.Gate = gate.NewClient(nil, gate.Options{}, nil)
	deps.Argon2 = cpsec.Argon2Params{Memory: 1024, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32}
	return &EnvForTest{cfg: cfg, st: st, cipher: cipher, deps: deps, runtime: NewRuntime(deps)}
}

type EnvForTest struct {
	cfg     *config.Config
	st      *sqlite.DB
	cipher  *cpsec.TokenCipher
	deps    *Deps
	runtime *Runtime
}

func TestDepsRuntimeAuditAndSeedNode(t *testing.T) {
	env := testEnv(t)
	ctx := context.Background()
	if env.deps.Now().UTC().Unix() != 1_800_000_000 {
		t.Fatal("clock not used")
	}
	if env.deps.ArgonParams().SaltLength != 16 || env.deps.ArgonParams().KeyLength != 32 {
		t.Fatal("argon params not copied")
	}
	if ok, _ := env.deps.AllowRate("x", 0, time.Minute); !ok {
		t.Fatal("zero limit must allow")
	}
	if ok, _ := env.deps.AllowRate("g", 1, time.Minute); ok != true {
		t.Fatal("first general rate call should pass")
	}
	req := httptest.NewRequest("GET", "/x", nil)
	req.RemoteAddr = "192.0.2.1:1"
	if e := env.deps.GeneralRateLimit(req, "u"); e != nil {
		t.Fatalf("first general rate call should pass: %v", e)
	}
	if e := env.deps.GeneralRateLimit(req, "u"); e == nil {
		t.Fatal("second general rate call should be limited")
	}
	if err := env.st.SetSetting(ctx, "orphan_grace_hours", "24", env.deps.Now()); err != nil {
		t.Fatal(err)
	}
	if got := env.deps.SettingInt(ctx, "orphan_grace_hours", 48); got != 24 {
		t.Fatalf("setting int = %d", got)
	}
	if err := env.st.SetSetting(ctx, "bad_int", "nope", env.deps.Now()); err != nil {
		t.Fatal(err)
	}
	if got := env.deps.SettingInt(ctx, "bad_int", 7); got != 7 {
		t.Fatalf("bad setting fallback = %d", got)
	}
	if got := env.deps.SettingInt(ctx, "missing", 9); got != 9 {
		t.Fatalf("missing setting fallback = %d", got)
	}

	now := env.deps.Now()
	user := &store.User{ID: "u1", Login: "alice", Role: "user", Status: "pending_approval", Revision: 1, CreatedAt: now, UpdatedAt: now}
	if err := env.st.CreateUser(ctx, user); err != nil {
		t.Fatal(err)
	}
	env.runtime.Audit(ctx, req, &AuthContext{User: user}, "test.action", "user", user.ID, "op1", "success", AuditMeta{"x": 1})
	env.runtime.AuditSystem(ctx, "test.system", "node", "n1", "", "failure", nil)
	events, _, err := env.st.ListAudit(ctx, store.AuditFilter{Limit: 10})
	if err != nil || len(events) < 2 {
		t.Fatalf("audit events = %d err=%v", len(events), err)
	}
	if events[0].MetadataJSON == "" {
		t.Fatal("audit metadata should default to {}")
	}

	node := &store.Node{Slug: "bree", DisplayName: "Bree", Country: "NL", Enabled: true, SSHHost: "192.0.2.2"}
	seeded, err := env.deps.SeedNode(ctx, node, "EXAMPLE_TOKEN", []store.NodeCapability{{Protocol: "awg", Direct: true, MaxCredentials: 10}})
	if err != nil || seeded.ID == "" || seeded.GateExitID != "bree" || len(seeded.GateTokenCiphertext) == 0 {
		t.Fatalf("seed node failed: %+v err=%v", seeded, err)
	}
	ep, err := env.deps.Endpoint(ctx, seeded)
	if err != nil || ep.Token != "EXAMPLE_TOKEN" || ep.SSHHost != "192.0.2.2" {
		t.Fatalf("endpoint failed: %+v err=%v", ep, err)
	}
	seeded2, err := env.deps.SeedNode(ctx, &store.Node{Slug: "bree", DisplayName: "Bree2", Enabled: true}, "", []store.NodeCapability{{Protocol: "awg", Direct: true}})
	if err != nil || seeded2.ID != seeded.ID || seeded2.DisplayName != "Bree2" || seeded2.TokenVersion != seeded.TokenVersion {
		t.Fatalf("seed update failed: %+v err=%v", seeded2, err)
	}
	_, err = env.deps.SeedNode(ctx, &store.Node{Slug: "new", Enabled: true}, "tok", nil)
	if err != nil {
		t.Fatal(err)
	}
	noToken := &store.Node{ID: "n", Slug: "n", TokenVersion: 1}
	if _, err := env.deps.Endpoint(ctx, noToken); err == nil {
		t.Fatal("endpoint without token must fail")
	}
	emptyGate := &Deps{Cfg: env.cfg, Store: env.st}
	if _, err := emptyGate.Endpoint(ctx, seeded); err == nil {
		t.Fatal("endpoint without gate/cipher must fail")
	}
	badToken := *seeded
	badToken.GateTokenCiphertext = []byte("bad")
	if _, err := env.deps.Endpoint(ctx, &badToken); err == nil {
		t.Fatal("corrupt token must fail")
	}
	noCipher := *env.deps
	noCipher.Cipher = nil
	if _, err := noCipher.SeedNode(ctx, &store.Node{Slug: "c"}, "tok", nil); err == nil {
		t.Fatal("seed with token and nil cipher must fail")
	}
	// A nil clock/limiter uses safe defaults.
	defaultDeps := &Deps{Cfg: env.cfg, Store: env.st}
	if defaultDeps.Now().IsZero() {
		t.Fatal("default deps fallback failed")
	}
	// Trie-like helper coverage.
	if NewID() == "" || Ptr(3) == nil || ToJSONMap(map[string]any{"a": 1})["a"] == nil {
		t.Fatal("shared helpers failed")
	}
	if _, err := ParseTimeValue("2026-01-01T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	if got, err := ParseTelegramID(" 123 "); err != nil || got != 123 {
		t.Fatalf("parse telegram id = %d %v", got, err)
	}
	if _, err := ParseTelegramID("abc"); err == nil {
		t.Fatal("bad telegram id must fail")
	}
}

func TestSerializerProjections(t *testing.T) {
	env := testEnv(t)
	ctx := context.Background()
	now := env.deps.Now()
	user := &store.User{ID: "u1", Login: "alice", Role: "admin", BillingRole: "", Status: "active", Revision: 2, CreatedAt: now, UpdatedAt: now}
	if err := env.st.CreateUser(ctx, user); err != nil {
		t.Fatal(err)
	}
	u2 := &store.User{ID: "u2", Login: "bob", Role: "user", BillingRole: "exclusive", Status: "active", Revision: 1, CreatedAt: now, UpdatedAt: now, QuotaOverrideJSON: `{"max_active_profiles":7,"max_per_protocol":3}`}
	if err := env.st.CreateUser(ctx, u2); err != nil {
		t.Fatal(err)
	}
	if q := env.runtime.QuotaFor(ctx, user); q["source"] != "role_default" || q["max_active_profiles"] != env.cfg.Settings.AdminMaxActiveProfiles {
		t.Fatalf("admin quota = %v", q)
	}
	if q := env.runtime.QuotaFor(ctx, u2); q["source"] != "user_override" || q["max_active_profiles"] != 7 {
		t.Fatalf("override quota = %v", q)
	}
	if q := env.runtime.QuotaFor(ctx, &store.User{ID: "missing", Role: "user"}); q["active_profiles"] != 0 {
		t.Fatalf("missing quota = %v", q)
	}
	if m := env.runtime.UserJSON(ctx, user); m["login"] != "alice" || m["billing_role"] != "standard" {
		t.Fatalf("user JSON = %v", m)
	}
	if m := env.runtime.AdminUserJSON(ctx, user); m["login"] != "alice" || m["passkeys_count"] == nil {
		t.Fatalf("admin user JSON = %v", m)
	}
	if BillingRoleOrDefault("premium") != "premium" || BillingRoleOrDefault("") != "standard" {
		t.Fatal("billing role default failed")
	}
	label := "Laptop"
	reg := &store.Registration{ID: "r1", UserID: user.ID, Login: user.Login, Note: &label, Status: "approved", SubmittedAt: now, BootstrapStatus: "", BootstrapProfileID: nil}
	if m := RegistrationJSON(reg); m["login"] != "alice" || m["note"] != "Laptop" {
		t.Fatalf("registration JSON = %v", m)
	}
	if m := env.runtime.BootstrapJSON(ctx, reg); m["status"] != "awaiting_node" {
		t.Fatalf("approved bootstrap = %v", m)
	}
	reg.Status = "pending"
	if m := env.runtime.BootstrapJSON(ctx, reg); m["status"] != "not_started" {
		t.Fatalf("pending bootstrap = %v", m)
	}
	reg.Status = "rejected"
	if m := env.runtime.BootstrapJSON(ctx, reg); m["status"] != "failed" || m["reason"] != "REGISTRATION_REJECTED" {
		t.Fatalf("rejected bootstrap = %v", m)
	}
	node := &store.Node{ID: "n1", Slug: "bree", DisplayName: "Bree", Country: "NL", Enabled: true, Health: "healthy", IP: "192.0.2.2", Revision: 1, CreatedAt: now, UpdatedAt: now, AdminOnly: true}
	if err := env.st.InsertNode(ctx, node, []store.NodeCapability{{NodeID: node.ID, Protocol: "awg", Direct: true, MaxCredentials: 10}}); err != nil {
		t.Fatal(err)
	}
	profile := &store.Profile{ID: "p1", UserID: user.ID, Protocol: "awg", Route: "cascade", NodeID: node.ID, CredentialID: "c1", Status: "active", Revision: 1, CreatedAt: now, UpdatedAt: now, Label: &label, AdminOnly: true}
	cred := &store.Credential{CredentialID: "c1", NodeID: node.ID, ProfileID: &profile.ID, Protocol: "awg", Route: "cascade", SpecJSON: `{"cascade_mode":"full"}`, State: "active", CreatedAt: now, UpdatedAt: now}
	if err := env.st.CreateProfileBundle(ctx, profile, cred, &store.Operation{ID: "op1", Type: "create_profile", State: "pending", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	reg.Status = "approved"
	bp := profile.ID
	reg.BootstrapProfileID = &bp
	if m := env.runtime.BootstrapJSON(ctx, reg); m["status"] != "ready" || m["node_id"] != node.ID {
		t.Fatalf("ready bootstrap = %v", m)
	}
	env.runtime.Serializer.EffectiveCascadeMode = func(protocol, route, spec string) string {
		if strings.Contains(spec, "full") {
			return "full"
		}
		return "split"
	}
	if m := env.runtime.ProfileJSON(ctx, profile); m["cascade_mode"] != "full" || m["technical_name"] == "" {
		t.Fatalf("profile JSON = %v", m)
	}
	env.runtime.Serializer.DiagnosticsSummary = func(context.Context, store.Node) any { return map[string]any{"verdict": "available"} }
	nw, err := env.st.GetNodeWithCapabilities(ctx, node.ID)
	if err != nil {
		t.Fatal(err)
	}
	if m := env.runtime.NodeJSON(ctx, *nw); m["ip"] != "192.0.2.2" || m["diagnostics"] == nil || m["capabilities"] == nil {
		t.Fatalf("node JSON = %v", m)
	}
	if m := env.runtime.AgentNodeJSON(ctx, *nw); m["ip"] != nil {
		t.Fatalf("agent node JSON leaked ip: %v", m)
	}
	op := &store.Operation{ID: "op2", Type: "rotate_profile", State: "failed", ErrorCode: "E", ErrorMessage: "bad", CreatedAt: now, UpdatedAt: now, ActorID: &user.ID}
	if m := OperationJSON(op); m["error"] == nil || m["user_id"] != user.ID {
		t.Fatalf("operation JSON = %v", m)
	}
	ev := &store.AuditEvent{ID: "a1", At: now, ActorID: user.ID, Action: "x", TargetType: "user", TargetID: user.ID, Result: "success", RequestID: "r", MetadataJSON: `{"ok":true}`}
	if m := AuditJSON(ev); m["metadata"] == nil {
		t.Fatalf("audit JSON = %v", m)
	}
	pk := &store.Passkey{ID: "pk1", Label: "Key", CreatedAt: now}
	if m := PasskeyJSON(pk); m["passkey_id"] != "pk1" {
		t.Fatalf("passkey JSON = %v", m)
	}
	if FmtTS(now) == "" || FmtTSP(nil) != nil || NilIfEmpty("") != nil || StrPtrVal(nil) != nil {
		t.Fatal("format helpers failed")
	}
	if FallbackTechnicalName("Bree", "awg", "direct", &label) == "" {
		t.Fatal("fallback technical name empty")
	}
}

func TestIdempotencyAndEffectiveHealth(t *testing.T) {
	env := testEnv(t)
	ctx := context.Background()
	now := env.deps.Now()
	user := &store.User{ID: "u1", Login: "alice", Role: "user", Status: "active", Revision: 1, CreatedAt: now, UpdatedAt: now}
	if err := env.st.CreateUser(ctx, user); err != nil {
		t.Fatal(err)
	}
	ac := &AuthContext{User: user}
	req := httptest.NewRequest("POST", "/v1/x", strings.NewReader("{}"))
	rec := httptest.NewRecorder()
	env.runtime.RunIdempotent(rec, req, ac, []byte("{}"), true, func() (int, any, string, *httpapi.Error) {
		return 201, map[string]any{"ok": true}, "op", nil
	})
	if rec.Code != 400 {
		t.Fatalf("missing key should be bad request, got %d", rec.Code)
	}
	// Rewrite with a valid required key flow.
	req = httptest.NewRequest("POST", "/v1/x", strings.NewReader("{}"))
	req.Header.Set("Idempotency-Key", "key-12345678")
	rec = httptest.NewRecorder()
	env.runtime.RunIdempotent(rec, req, ac, []byte("{}"), true, func() (int, any, string, *httpapi.Error) {
		return 201, map[string]any{"ok": true}, "op", nil
	})
	if rec.Code != 201 {
		t.Fatalf("idempotent create status = %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	env.runtime.RunIdempotent(rec, req, ac, []byte("{}"), true, func() (int, any, string, *httpapi.Error) {
		t.Fatal("replay must not call fn")
		return 0, nil, "", nil
	})
	if rec.Code != 201 {
		t.Fatalf("idempotent replay status = %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	env.runtime.RunIdempotent(rec, req, ac, []byte(`{"other":1}`), true, func() (int, any, string, *httpapi.Error) {
		t.Fatal("conflict must not call fn")
		return 0, nil, "", nil
	})
	if rec.Code != 409 {
		t.Fatalf("idempotency conflict status = %d", rec.Code)
	}
	req = httptest.NewRequest("POST", "/v1/y", strings.NewReader("{}"))
	rec = httptest.NewRecorder()
	env.runtime.RunIdempotent(rec, req, ac, []byte("{}"), false, func() (int, any, string, *httpapi.Error) {
		return 200, map[string]any{"ok": true}, "", nil
	})
	if rec.Code != 200 {
		t.Fatalf("optional idempotency status = %d", rec.Code)
	}
	req.Header.Set("Idempotency-Key", "short")
	rec = httptest.NewRecorder()
	env.runtime.RunIdempotent(rec, req, ac, []byte("{}"), false, func() (int, any, string, *httpapi.Error) { return 200, nil, "", nil })
	if rec.Code != 400 {
		t.Fatalf("short key status = %d", rec.Code)
	}
	req = httptest.NewRequest("POST", "/v1/z", strings.NewReader("{}"))
	req.Header.Set("Idempotency-Key", "key-12345678")
	rec = httptest.NewRecorder()
	env.runtime.RunIdempotent(rec, req, ac, []byte("{}"), false, func() (int, any, string, *httpapi.Error) {
		return 0, nil, "", httpapi.ErrF(400, "BAD", "bad")
	})
	if rec.Code != 400 {
		t.Fatalf("error must not be cached, status=%d", rec.Code)
	}
	// Effective health projections.
	if !NodeHealthUsable("healthy") || !NodeHealthUsable("degraded") || NodeHealthUsable("unhealthy") {
		t.Fatal("NodeHealthUsable failed")
	}
	if EffectiveHealthFor(store.Node{Health: "healthy"}, &store.NodeDiagnostic{Verdict: "blocked"}) != "unhealthy" ||
		EffectiveHealthFor(store.Node{Health: "healthy"}, &store.NodeDiagnostic{Verdict: "degraded"}) != "degraded" ||
		EffectiveHealthFor(store.Node{Health: "unknown"}, &store.NodeDiagnostic{Verdict: "available"}) != "healthy" ||
		EffectiveHealthFor(store.Node{Health: "healthy"}, nil) != "healthy" {
		t.Fatal("EffectiveHealthFor failed")
	}
	at := now.Add(-time.Minute)
	checked := EffectiveCheckedAt(store.Node{}, &store.NodeDiagnostic{CheckedAt: at})
	if checked == nil || !checked.Equal(at) {
		t.Fatal("EffectiveCheckedAt failed")
	}
	if EffectiveCheckedAt(store.Node{}, nil) != nil {
		t.Fatal("nil checked at failed")
	}
	if err := env.st.InsertNode(ctx, &store.Node{ID: "n1", Slug: "n1", DisplayName: "N1", Enabled: true, Revision: 1, CreatedAt: now, UpdatedAt: now}, nil); err != nil {
		t.Fatal(err)
	}
	if err := env.st.UpsertNodeDiagnostic(ctx, &store.NodeDiagnostic{NodeID: "n1", Verdict: "blocked", BlockType: "ip", CheckedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	nodes := []store.NodeWithCapabilities{{Node: store.Node{ID: "n1", Health: "healthy"}}, {Node: store.Node{ID: "n2", Health: "healthy"}}}
	effective := env.runtime.EffectiveNodeList(ctx, nodes)
	if effective[0].Node.Health != "unhealthy" || effective[1].Node.Health != "healthy" {
		t.Fatalf("effective list = %+v", effective)
	}
	if len(env.runtime.EffectiveNodeList(ctx, nil)) != 0 {
		t.Fatal("empty effective list should remain empty")
	}
}

func TestValidOperationStatusRejectsEmpty(t *testing.T) {
	if ValidOperationStatus("") {
		t.Fatal("empty operation status must be rejected by the shared filter helper")
	}
	for _, s := range []string{"pending", "dispatched", "applied", "failed", "unknown"} {
		if !ValidOperationStatus(s) {
			t.Fatalf("status %q should be valid", s)
		}
	}
	if ValidOperationStatus("other") {
		t.Fatal("unknown operation status must be rejected")
	}
}
