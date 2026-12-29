package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"avari-control-plane/internal/config"
	"avari-control-plane/internal/cpsec"
	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/store"
)

func TestAppCompatibilitySurfaceAndLifecycleWrappers(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	now := e.now
	// SeedNode + Endpoint surface.
	n := &store.Node{ID: newID(), Slug: "compat-node", DisplayName: "Compat", Country: "NL", Enabled: true, Health: "healthy", GateURL: e.gateSrv.URL, Revision: 1, TokenVersion: 1, CreatedAt: now, UpdatedAt: now}
	seeded, err := e.app.SeedNode(ctx, n, "EXAMPLE_TOKEN", []store.NodeCapability{{NodeID: n.ID, Protocol: "awg", Direct: true, MaxCredentials: 10}})
	if err != nil {
		t.Fatal(err)
	}
	ep, err := e.app.Endpoint(ctx, seeded)
	if err != nil || ep.Token != "EXAMPLE_TOKEN" {
		t.Fatalf("endpoint = %+v err=%v", ep, err)
	}
	// One-shot wrappers used by background/caller compatibility.
	if _, err := e.app.HealthCheckOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := e.app.ReconcileOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if err := e.app.RecordAvailability(ctx, now.Truncate(quarter).Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := e.app.RunNodeDiagnostics(ctx, seeded.ID, "manual", false); err != nil {
		t.Fatal(err)
	}
	if _, err := e.app.RunDiagnosticsOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := e.app.RunBillingOnce(ctx, now); err != nil {
		t.Fatal(err)
	}
	if _, err := e.app.PollUsageOnce(ctx, now); err != nil {
		t.Fatal(err)
	}
	if err := e.app.ExpireMCPActionsOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if err := e.app.ExpireStepUpOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := e.app.ProcessOnce(ctx); err != nil {
		t.Fatal(err)
	}
	// Background loop compatibility wrappers exit immediately on a canceled context.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	e.app.RunOutbox(cctx)
	e.app.RunHealthLoop(cctx)
	e.app.RunAvailabilityLoop(cctx)
	e.app.RunDiagnosticsLoop(cctx)
	e.app.RunReconcileLoop(cctx)
	e.app.RunStepUpLoop(cctx)
	e.app.RunMCPActionsLoop(cctx)
	e.app.RunUsageLoop(cctx)
	e.app.RunBillingLoop(cctx)

	// Compatibility helpers/types.
	if NewTelegramBotNotifier("tok") == nil || NewDefaultMCPExportStore() == nil || NewMCPExportStore(time.Minute, 2) == nil {
		t.Fatal("constructor wrappers failed")
	}
	if NewDefaultDiagnosticProber(config.DiagnosticsConfig{}) == nil {
		t.Fatal("prober wrapper failed")
	}
	if _, bt, _, _ := ClassifyNodeDiagnostic(true, []ProbeCheck{{VantageKind: "control", Layer: "tcp", Outcome: "ok"}}); bt != "none" {
		t.Fatal("classify wrapper failed")
	}
	if len(DecodeProbeChecks("")) != 0 || len(decodeProbeChecks("bad")) != 0 {
		t.Fatal("decode probe wrapper failed")
	}
	if port, ok := portFromTarget("127.0.0.1:443"); !ok || port != 443 {
		t.Fatal("portFromTarget wrapper failed")
	}
	diagAt := now
	if effectiveCheckedAt(store.Node{}, &store.NodeDiagnostic{CheckedAt: diagAt}) == nil || !nodeHealthUsable("degraded") {
		t.Fatal("effective health wrappers failed")
	}
	if effectiveHealthFor(store.Node{Health: "healthy"}, &store.NodeDiagnostic{Verdict: "blocked"}) != "unhealthy" {
		t.Fatal("effectiveHealthFor wrapper failed")
	}
	if got := applyEffectiveNodeList(ctx, e.st, []store.NodeWithCapabilities{{Node: *seeded}}); len(got) != 1 {
		t.Fatal("effective node wrapper failed")
	}
	if e.app.now().IsZero() || e.app.argonParams().SaltLength != 16 || e.app.stepUpCodeHash("c", "1") == "" {
		t.Fatal("app helper wrappers failed")
	}
	if e.app.availabilityAffectedCounts(ctx, *seeded, nil) == nil {
		t.Fatal("availability counts wrapper failed")
	}
	if err := e.app.recordAvailability(ctx, now.Truncate(quarter).Unix()); err != nil {
		t.Fatal(err)
	}
	e.app.handleGateFailure(ctx, seeded, nil, "noop")
	if newID() == "" || clientIP(httptest.NewRequest("GET", "/", nil)) == "" {
		t.Fatal("id/clientIP wrappers failed")
	}
	if e.app.originAllowed("https://cp.avari.dev") != true || e.app.originAllowed("https://evil.example") != false {
		t.Fatal("originAllowed wrapper failed")
	}
	if errf(400, "X", "x") == nil || badRequest("x") == nil || errNotFound("X") == nil || rateError(2) == nil {
		t.Fatal("error wrappers failed")
	}
	if requestIDFrom(ctx) != "" || auditJSON(&store.AuditEvent{ID: "a"})["audit_id"] != "a" || operationJSON(&store.Operation{ID: "o"})["operation_id"] != "o" {
		t.Fatal("JSON wrappers failed")
	}
	if registrationJSON(&store.Registration{ID: "r"})["registration_id"] != "r" || passkeyJSON(&store.Passkey{ID: "p"})["passkey_id"] != "p" {
		t.Fatal("registration/passkey wrappers failed")
	}
	if fmtTS(now) == "" || fmtTSP(nil) != nil || strPtrVal(nil) != nil || nilIfEmpty("") != nil {
		t.Fatal("format wrappers failed")
	}
	if _, err := parseTimeValue(now.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	if maxCredentialsFor("awg", store.NodeCapability{}) != 100 || parseLimit("", 20) != 20 {
		t.Fatal("profile wrappers failed")
	}
	if deriveBotAPIKey("tok") == "" {
		t.Fatal("derive bot key wrapper failed")
	}
	if billingPeriodFor(now) == "" || billingDateFor(now) == "" || billingDaysInMonth("2024-02") != 29 || billingPrevPeriod("2026-01") != "2025-12" {
		t.Fatal("billing wrappers failed")
	}
	if _, _ = billingPeriodRange("2026-01"); planDailyAmount(&store.BillingPlan{MonthlyAmountLMT: 10, DaysInMonth: 10}, 1) != 1 || maxInt(1, 2) != 2 || !validCascadeMode("split") {
		t.Fatal("billing/cascade wrappers failed")
	}
	if outer := (&App{Cfg: e.cfg, runtime: e.app.runtime}); outer.originAllowed("x") {
		t.Fatal("outer origin expected false")
	}
}

func TestHTTPHelpersAndHandler(t *testing.T) {
	e := newEnv(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/healthz", nil)
	e.app.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("healthz = %d", rec.Code)
	}
	// Direct compat helper wrappers not covered by app HTTP tests.
	if refreshCookieName == "" || csrfCookieName == "" || botAPIKeyHeader == "" || telegramUserIDHeader == "" {
		t.Fatal("header constants missing")
	}
	if adminNotificationAADPrefix == "" || defaultAdminNotificationLifetime == 0 || availabilityFeedbackWindow == 0 {
		t.Fatal("notification constants missing")
	}
	if availabilityFeedbackKindUnavailable != adminNotifNodeUnavailable || availabilityFeedbackKindRecovered != adminNotifNodeRecovered {
		t.Fatal("feedback constants mismatch")
	}
	_ = shared.NoopNotifier{}
}

type countingLoginStore struct {
	store.Store
	logins int32
}

func (c *countingLoginStore) GetUserByLogin(ctx context.Context, login string) (*store.User, error) {
	atomic.AddInt32(&c.logins, 1)
	return c.Store.GetUserByLogin(ctx, login)
}

func TestAppMutableStatePropagatesToDomains(t *testing.T) {
	e := newEnv(t)
	e.seedUser("mutable_user", "Password1", "user", "active", "")
	wrapped := &countingLoginStore{Store: e.app.Store}
	e.app.Store = wrapped
	rec := e.request("POST", "/v1/auth/login", map[string]string{"login": "mutable_user", "password": "Password1"}, "", nil)
	if rec.Code != 200 || atomic.LoadInt32(&wrapped.logins) == 0 {
		t.Fatalf("reassigned App.Store did not reach domain handler: status=%d logins=%d", rec.Code, atomic.LoadInt32(&wrapped.logins))
	}
	newArgon := cpsec.Argon2Params{Memory: 4 * 1024, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32}
	e.app.Argon2 = newArgon
	if got := e.app.authSvc.ArgonParams(); got != newArgon {
		t.Fatalf("reassigned App.Argon2 did not propagate: got %+v want %+v", got, newArgon)
	}
	newExports := NewDefaultMCPExportStore()
	e.app.MCPExports = newExports
	if got := e.app.mcpSvc.CurrentExports(); got != newExports {
		t.Fatal("reassigned App.MCPExports did not propagate")
	}
}
