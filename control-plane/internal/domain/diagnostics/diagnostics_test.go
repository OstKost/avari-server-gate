package diagnostics

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"avari-control-plane/internal/config"
	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/store"
	"avari-control-plane/internal/testutil/domaintest"
)

type fakeCascade struct {
	health     int
	outage     int
	recovery   int
	eventID    string
	userQueued int
}

func (f *fakeCascade) CheckNodeHealth(context.Context, store.NodeWithCapabilities, time.Time) {
	f.health++
}
func (f *fakeCascade) EnqueueUserAvailabilityOutage(context.Context, store.Node, *store.NodeDiagnostic, time.Time) (*store.AvailabilityEvent, int) {
	f.outage++
	return &store.AvailabilityEvent{ID: f.eventID}, f.userQueued
}
func (f *fakeCascade) EnqueueUserAvailabilityRecovery(context.Context, store.Node, time.Time) (*store.AvailabilityEvent, int) {
	f.recovery++
	return &store.AvailabilityEvent{ID: f.eventID}, f.userQueued
}

type fakeAdminNotifier struct {
	calls []shared.AdminNotificationInput
	ok    bool
}

func (f *fakeAdminNotifier) EnqueueAdminNotification(_ context.Context, in shared.AdminNotificationInput) bool {
	f.calls = append(f.calls, in)
	return f.ok
}

type fakeProber struct {
	checks []ProbeCheck
	err    error
	calls  int
}

func (f *fakeProber) Probe(context.Context, DiagnosticTarget) ([]ProbeCheck, error) {
	f.calls++
	return f.checks, f.err
}

type diagTestEnv struct {
	t        *testing.T
	env      *domaintest.Env
	guard    *domaintest.FakeGuard
	svc      *Service
	http     http.Handler
	prober   *fakeProber
	cascade  *fakeCascade
	notifier *fakeAdminNotifier
	user     *store.User
	admin    *store.User
}

func newDiagTestEnv(t *testing.T) *diagTestEnv {
	t.Helper()
	env := domaintest.NewEnv(t)
	user := env.SeedUser(t, "diag_user", "Password1", "user", "active", "")
	admin := env.SeedUser(t, "diag_admin", "Password1", "admin", "active", "")
	guard := &domaintest.FakeGuard{Auth: &shared.AuthContext{User: admin}}
	prober := &fakeProber{}
	cascade := &fakeCascade{eventID: "ev1", userQueued: 1}
	notifier := &fakeAdminNotifier{ok: true}
	svc := New(env.Runtime, guard, func() DiagnosticProber { return prober })
	svc.Cascade = cascade
	svc.Notifier = notifier
	env.Runtime.Serializer.DiagnosticsSummary = func(ctx context.Context, node store.Node) any { return svc.SummaryFor(ctx, node) }
	router := env.NewRouter(nil)
	svc.Register(router)
	return &diagTestEnv{t: t, env: env, guard: guard, svc: svc, http: router.Handler(), prober: prober, cascade: cascade, notifier: notifier, user: user, admin: admin}
}

func (e *diagTestEnv) addNode(slug, health string, reachable bool, caps ...store.NodeCapability) *store.Node {
	e.t.Helper()
	now := e.env.Clock.Now()
	n := &store.Node{ID: shared.NewID(), Slug: slug, DisplayName: slug, Country: "NL", IP: "192.0.2.55", Domain: "node.example", Enabled: true, Health: health, GateReachable: reachable, Revision: 1, TokenVersion: 1, CreatedAt: now, UpdatedAt: now}
	for i := range caps {
		caps[i].NodeID = n.ID
	}
	if err := e.env.Store.InsertNode(context.Background(), n, caps); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func check(vantageKind, layer, outcome string) ProbeCheck {
	return ProbeCheck{VantageKind: vantageKind, Layer: layer, Outcome: outcome, CheckedAt: time.Unix(1_800_000_000, 0).UTC()}
}

func TestClassifyNodeDiagnosticBranches(t *testing.T) {
	cases := []struct {
		name      string
		healthy   bool
		checks    []ProbeCheck
		verdict   string
		blockType string
	}{
		{"no net healthy", true, nil, "available", "none"},
		{"no net unhealthy", false, nil, "blocked", "service"},
		{"all ok multi", true, []ProbeCheck{check("control", "tcp", "ok"), check("ru", "tls", "ok")}, "available", "none"},
		{"all ok gate down", false, []ProbeCheck{check("control", "tcp", "ok")}, "degraded", "service"},
		{"all fail single tcp gate up", true, []ProbeCheck{check("control", "tcp", "timeout")}, "degraded", "unknown"},
		{"all fail single proto gate up", true, []ProbeCheck{check("control", "tls", "reset")}, "degraded", "unknown"},
		{"all fail proto reset multi gate up", true, []ProbeCheck{check("ru", "tls", "reset"), check("global", "tls", "blocked")}, "degraded", "dpi"},
		{"all fail multi gate up", true, []ProbeCheck{check("ru", "tcp", "timeout"), check("global", "tcp", "timeout")}, "degraded", "service"},
		{"all fail proto reset gate down", false, []ProbeCheck{check("ru", "tls", "reset")}, "blocked", "dpi"},
		{"all fail proto gate down", false, []ProbeCheck{check("ru", "tls", "timeout")}, "blocked", "ip"},
		{"all fail multi gate down", false, []ProbeCheck{check("ru", "tcp", "timeout"), check("global", "tcp", "timeout")}, "blocked", "ip"},
		{"tspsu ru tcp global ok", true, []ProbeCheck{check("ru", "tcp", "timeout"), check("global", "tcp", "ok")}, "degraded", "tspu"},
		{"tspu ru tcp control ok", true, []ProbeCheck{check("ru", "tcp", "timeout"), check("control", "tcp", "ok")}, "degraded", "tspu"},
		{"tspu ru proto global ok", true, []ProbeCheck{check("ru", "tls", "reset"), check("global", "tls", "ok")}, "degraded", "tspu"},
		{"tspu ru proto control ok", true, []ProbeCheck{check("ru", "tls", "reset"), check("control", "tls", "ok")}, "degraded", "tspu"},
		{"dpi tcp ok proto fail", true, []ProbeCheck{check("control", "tcp", "ok"), check("global", "tls", "reset")}, "degraded", "dpi"},
		{"mixed gate down", false, []ProbeCheck{check("control", "tcp", "ok"), check("global", "tcp", "timeout")}, "degraded", "service"},
		{"refused partial", true, []ProbeCheck{check("control", "tcp", "refused"), check("global", "tcp", "ok")}, "degraded", "service"},
		{"partial unknown", true, []ProbeCheck{check("control", "tcp", "timeout"), check("global", "tcp", "ok")}, "degraded", "unknown"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			verdict, block, _, _ := ClassifyNodeDiagnostic(tc.healthy, tc.checks)
			if verdict != tc.verdict || block != tc.blockType {
				t.Fatalf("got %s/%s want %s/%s", verdict, block, tc.verdict, tc.blockType)
			}
		})
	}
}

func TestNetworkDiagnosticProberLocalAndExternal(t *testing.T) {
	// TCP listener success and refused branch.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	host, portText, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portText)
	ok := probeTCP(context.Background(), time.Second, host, port, time.Now())
	if ok.Outcome != "ok" {
		t.Fatalf("local TCP probe = %+v", ok)
	}
	_ = ln.Close()
	refused := probeTCP(context.Background(), 200*time.Millisecond, host, port, time.Now())
	if refused.Outcome != "refused" {
		t.Fatalf("closed TCP probe = %+v", refused)
	}
	// TLS handshake success and failure on plain TCP.
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer tlsSrv.Close()
	u, _ := url.Parse(tlsSrv.URL)
	tlsPort, _ := strconv.Atoi(u.Port())
	tlsOK := probeTLS(context.Background(), time.Second, "127.0.0.1", "localhost", tlsPort, "hy2", time.Now())
	if tlsOK.Outcome != "ok" {
		t.Fatalf("TLS probe = %+v", tlsOK)
	}
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer plain.Close()
	pu, _ := url.Parse(plain.URL)
	plainPort, _ := strconv.Atoi(pu.Port())
	tlsFail := probeTLS(context.Background(), time.Second, "127.0.0.1", "localhost", plainPort, "hy2", time.Now())
	if tlsFail.Outcome == "ok" {
		t.Fatalf("plain server TLS should fail: %+v", tlsFail)
	}
	if outcome, class := classifyNetError(nil); outcome != "ok" || class != "" {
		t.Fatal("classifyNetError nil")
	}
	if outcome, class := classifyTLSError(nil); outcome != "ok" || class != "" {
		t.Fatal("classifyTLSError nil")
	}
	if outcome, _ := classifyNetError(context.DeadlineExceeded); outcome != "timeout" {
		t.Fatal("deadline classification")
	}
	if outcome, _ := classifyNetError(errors.New("connection refused")); outcome != "refused" {
		t.Fatal("refused string classification")
	}
	if outcome, _ := classifyNetError(errors.New("connection reset by peer")); outcome != "reset" {
		t.Fatal("reset string classification")
	}
	if outcome, class := classifyNetError(errors.New("no route to host")); outcome != "timeout" || class != "host_unreachable" {
		t.Fatal("unreachable classification")
	}
	if outcome, _ := classifyNetError(errors.New("weird failure")); outcome != "error" {
		t.Fatal("default classification")
	}
	if outcome, _ := classifyTLSError(errors.New("EOF")); outcome != "reset" {
		t.Fatal("TLS eof classification")
	}
	if outcome, _ := classifyTLSError(errors.New("deadline")); outcome != "timeout" {
		t.Fatal("TLS timeout classification")
	}
	if outcome, _ := classifyTLSError(errors.New("handshake bad")); outcome != "blocked" {
		t.Fatal("TLS blocked classification")
	}
	if !hasProtocolCap([]store.NodeCapability{{Protocol: "awg"}}, "awg") || hasMieruCapability(nil) {
		t.Fatal("capability helpers failed")
	}
	if ports := tcpPortsForTarget(nil, nil, nil); len(ports) != 1 || ports[0] != 28443 {
		t.Fatalf("default ports = %v", ports)
	}
	if ports := tcpPortsForTarget([]int{1, 2, 3}, nil, []int{2}); len(ports) != 2 || ports[1] != 3 {
		t.Fatalf("skip ports = %v", ports)
	}
	if _, ok := portFromTarget("127.0.0.1:443"); !ok {
		t.Fatal("portFromTarget failed")
	}
	if _, ok := portFromTarget("bad"); ok {
		t.Fatal("bad port parsed")
	}

	// External sensor contract, filtering and failure classes.
	var requests []externalProbeRequest
	sensor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req externalProbeRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad", 400)
			return
		}
		requests = append(requests, req)
		if r.URL.Query().Get("fail") == "1" {
			http.Error(w, "down", 503)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"checks": []map[string]any{
			{"vantage": "spoof", "vantage_kind": "ru", "layer": "tcp", "target": "192.0.2.55:28443", "outcome": "ok"},
			{"vantage": "spoof", "layer": "tcp", "target": "192.0.2.55:443", "outcome": "weird"},
			{"vantage": "spoof", "layer": "gate", "target": "x", "outcome": "ok"},
		}})
	}))
	defer sensor.Close()
	cfg := config.DiagnosticsConfig{
		TimeoutMS: 1000,
		TCPPorts:  []int{28443, 443},
		TLSProbes: []config.TLSProbeConfig{{Port: 443, Protocol: "hy2"}},
		ExternalProbes: []config.ExternalProbeConfig{{
			ID: "ru", VantageKind: "ru", URL: sensor.URL, TimeoutMS: 500,
		}},
	}
	p := NewDefaultDiagnosticProber(cfg)
	target := DiagnosticTarget{NodeID: "n1", Slug: "n1", IP: "192.0.2.55", Capabilities: []store.NodeCapability{{Protocol: "hy2"}}, SkipTCPPorts: []int{28443}}
	checks, err := p.Probe(context.Background(), target)
	if err != nil || len(checks) == 0 {
		t.Fatalf("probe external failed: %v len=%d", err, len(checks))
	}
	if len(requests) == 0 || requests[0].NodeID != "n1" {
		t.Fatalf("sensor request = %+v", requests)
	}
	// Only skipped port -> empty external result filtered -> sensor_empty error check.
	emptySensor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"checks": []map[string]any{
			{"layer": "tcp", "target": "192.0.2.55:28443", "outcome": "ok"},
		}})
	}))
	defer emptySensor.Close()
	emptyCfg := config.DiagnosticsConfig{TimeoutMS: 200, TCPPorts: []int{28443}, ExternalProbes: []config.ExternalProbeConfig{{ID: "ru", VantageKind: "ru", URL: emptySensor.URL}}}
	emptyChecks, _ := NewDefaultDiagnosticProber(emptyCfg).Probe(context.Background(), DiagnosticTarget{IP: "192.0.2.55", SkipTCPPorts: []int{28443}})
	if len(emptyChecks) != 0 {
		t.Fatalf("skipped-only sensor should return nil checks: %+v", emptyChecks)
	}
	// Failure classes: 503, bad JSON, unreachable, token file, invalid URL.
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("mode") {
		case "503":
			http.Error(w, "down", 503)
		case "badjson":
			_, _ = w.Write([]byte("{"))
		default:
			http.Error(w, "down", 503)
		}
	}))
	defer bad.Close()
	for _, ep := range []config.ExternalProbeConfig{
		{ID: "e1", VantageKind: "ru", URL: bad.URL + "?mode=503"},
		{ID: "e2", VantageKind: "ru", URL: bad.URL + "?mode=badjson"},
		{ID: "e3", VantageKind: "ru", URL: "http://127.0.0.1:1", TimeoutMS: 50},
		{ID: "e4", VantageKind: "ru", URL: sensor.URL, TokenFile: "/missing/token/file"},
		{ID: "e5", VantageKind: "ru", URL: "://bad"},
	} {
		checks := p.probeExternal(context.Background(), ep, target, []int{443})
		if len(checks) == 0 || checks[0].Outcome != "error" {
			t.Fatalf("external failure %s = %+v", ep.ID, checks)
		}
	}
}

func TestRunNodeDiagnosticsNotifyHistoryAndStatusHandlers(t *testing.T) {
	e := newDiagTestEnv(t)
	ctx := context.Background()
	node := e.addNode("bree", "unhealthy", false, store.NodeCapability{Protocol: "mieru", Direct: true}, store.NodeCapability{Protocol: "awg", Direct: true})
	e.prober.checks = []ProbeCheck{check("control", "tcp", "timeout")}
	diag, err := e.svc.RunNodeDiagnostics(ctx, node.ID, "", false)
	if err != nil || diag == nil || diag.Verdict != "blocked" || diag.BlockType != "ip" {
		t.Fatalf("manual diagnostics = %+v err=%v", diag, err)
	}
	if mita, err := e.svc.loadMitaStatus(ctx, node); err == nil || mita != nil {
		t.Fatal("loadMitaStatus without gate should fail")
	}
	// Auto source with refreshGate exercises cascade health + outage notifications.
	e.cascade.userQueued = 1
	e.notifier.ok = true
	diag, err = e.svc.RunNodeDiagnostics(ctx, node.ID, "auto", true)
	if err != nil || e.cascade.health != 1 || e.cascade.outage != 1 || len(e.notifier.calls) != 1 {
		t.Fatalf("auto outage diag=%+v err=%v health=%d outage=%d notify=%d", diag, err, e.cascade.health, e.cascade.outage, len(e.notifier.calls))
	}
	state, err := e.env.Store.GetNodeDiagnosticNotifyState(ctx, node.ID)
	if err != nil || state.State != "down" || !state.NotifiedDown {
		t.Fatalf("notify state = %+v err=%v", state, err)
	}
	// Second down run inside notification cooldown should not notify again.
	if _, err := e.svc.RunNodeDiagnostics(ctx, node.ID, "auto", false); err != nil {
		t.Fatal(err)
	}
	if len(e.notifier.calls) != 1 {
		t.Fatalf("cooldown should suppress repeated notification: %d", len(e.notifier.calls))
	}
	// Recover node and run with all-ok probes -> available -> recovery notification.
	if err := e.env.Store.UpdateNodeHealth(ctx, node.ID, "healthy", true, e.env.Clock.Now(), ""); err != nil {
		t.Fatal(err)
	}
	e.prober.checks = []ProbeCheck{check("control", "tcp", "ok")}
	e.env.Clock.Advance(2 * time.Hour)
	if _, err := e.svc.RunNodeDiagnostics(ctx, node.ID, "auto", false); err != nil {
		t.Fatal(err)
	}
	freshNode, _ := e.env.Store.GetNode(ctx, node.ID)
	recoveryDiag, _ := e.env.Store.GetNodeDiagnostic(ctx, node.ID)
	notifyState, _ := e.env.Store.GetNodeDiagnosticNotifyState(ctx, node.ID)
	if e.cascade.recovery != 1 || len(e.notifier.calls) != 2 {
		t.Fatalf("recovery notification missing: recovery=%d calls=%d fresh=%+v diag=%+v state=%+v", e.cascade.recovery, len(e.notifier.calls), freshNode, recoveryDiag, notifyState)
	}
	// RunDiagnosticsOnce iterates enabled nodes.
	e.prober.checks = []ProbeCheck{}
	if n, err := e.svc.RunDiagnosticsOnce(ctx); err != nil || n != 1 {
		t.Fatalf("RunDiagnosticsOnce = %d err=%v", n, err)
	}
	// Handlers: GET diagnostics, recheck, and status.
	rec := domaintest.Request(e.http, "GET", "/v1/admin/nodes/"+node.ID+"/diagnostics", nil, nil)
	if rec.Code != 200 || domaintest.Decode(t, rec)["diagnostic"] == nil {
		t.Fatalf("get diagnostics failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "GET", "/v1/admin/nodes/missing/diagnostics", nil, nil)
	if rec.Code != 404 {
		t.Fatalf("missing node diagnostic status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/admin/nodes/"+node.ID+"/diagnostics/recheck", nil, nil)
	if rec.Code != 200 {
		t.Fatalf("recheck failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "GET", "/v1/admin/diagnostics", nil, nil)
	if rec.Code != 200 || domaintest.Decode(t, rec)["control_point"] == nil {
		t.Fatalf("diagnostics status failed: %d %s", rec.Code, rec.Body.String())
	}
	// Status aggregation with external probe checks in history.
	urlText, host := sanitizeProbeURL("https://user:pass@sensor.example/path?token=secret#frag")
	if strings.Contains(urlText, "user") || strings.Contains(urlText, "secret") || host != "sensor.example" {
		t.Fatalf("sanitizeProbeURL = %s %s", urlText, host)
	}
	if u, h := sanitizeProbeURL("://bad"); u != "" || h != "" {
		t.Fatal("bad URL should sanitize empty")
	}
	if positiveInt(0, 5) != 5 || positiveInt(7, 5) != 7 {
		t.Fatal("positiveInt failed")
	}
	if DecodeProbeChecks("bad json") == nil || len(DecodeProbeChecks("")) != 0 {
		t.Fatal("DecodeProbeChecks failed")
	}
	if SummaryFor := e.svc.SummaryFor(ctx, *node); SummaryFor.Verdict == "" {
		t.Fatal("SummaryFor returned empty")
	}
}
