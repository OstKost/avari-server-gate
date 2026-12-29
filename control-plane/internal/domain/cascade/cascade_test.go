package cascade

import (
	"context"
	"net/http"
	"testing"
	"time"

	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/gate"
	"avari-control-plane/internal/protocolcatalog"
	"avari-control-plane/internal/store"
	"avari-control-plane/internal/testutil/domaintest"
)

type cascadeTestEnv struct {
	t     *testing.T
	env   *domaintest.Env
	guard *domaintest.FakeGuard
	svc   *Service
	http  http.Handler
	user  *store.User
	admin *store.User
}

func newCascadeTestEnv(t *testing.T) *cascadeTestEnv {
	t.Helper()
	env := domaintest.NewEnv(t)
	user := env.SeedUser(t, "cascade_user", "Password1", "user", "active", "555000111")
	admin := env.SeedUser(t, "cascade_admin", "Password1", "admin", "active", "")
	guard := &domaintest.FakeGuard{Auth: &shared.AuthContext{User: user}}
	rt := env.Runtime
	rt.Serializer.EffectiveCascadeMode = EffectiveCascadeMode
	rt.Serializer.DiagnosticsSummary = func(context.Context, store.Node) any {
		return map[string]any{"verdict": "unknown", "effective_health": "unknown"}
	}
	svc := New(rt, guard)
	router := env.NewRouter(nil)
	svc.Register(router)
	return &cascadeTestEnv{t: t, env: env, guard: guard, svc: svc, http: router.Handler(), user: user, admin: admin}
}

func (e *cascadeTestEnv) asUser()  { e.guard.Auth = &shared.AuthContext{User: e.user} }
func (e *cascadeTestEnv) asAdmin() { e.guard.Auth = &shared.AuthContext{User: e.admin} }

func (e *cascadeTestEnv) addNode(slug string, caps ...store.NodeCapability) *store.Node {
	e.t.Helper()
	now := e.env.Clock.Now()
	n := &store.Node{ID: shared.NewID(), Slug: slug, DisplayName: slug, Country: "NL", Enabled: true, Health: "healthy", GateExitID: slug, Revision: 1, TokenVersion: 1, CreatedAt: now, UpdatedAt: now}
	for i := range caps {
		caps[i].NodeID = n.ID
	}
	if err := e.env.Store.InsertNode(context.Background(), n, caps); err != nil {
		e.t.Fatal(err)
	}
	domaintest.GrantAllNodes(e.t, e.env.Store, e.user.ID)
	return n
}

func TestCascadeModePureHelpers(t *testing.T) {
	if !ValidCascadeMode("split") || !ValidCascadeMode("full") || ValidCascadeMode("x") {
		t.Fatal("ValidCascadeMode failed")
	}
	if mode, e := NormalizeCreateCascadeMode("awg", "cascade", ""); e != nil || mode != CascadeModeSplit {
		t.Fatalf("default mode = %s err=%v", mode, e)
	}
	if mode, e := NormalizeCreateCascadeMode("awg", "cascade", "full"); e != nil || mode != "full" {
		t.Fatalf("explicit mode = %s err=%v", mode, e)
	}
	if _, e := NormalizeCreateCascadeMode("mieru", "direct", "full"); e == nil {
		t.Fatal("unsupported protocol must fail")
	}
	if _, e := NormalizeCreateCascadeMode("awg", "direct", "split"); e == nil {
		t.Fatal("direct explicit mode must fail")
	}
	if _, e := NormalizeCreateCascadeMode("awg", "cascade", "bad"); e == nil {
		t.Fatal("invalid mode must fail")
	}
	if ValidateRotateCascadeMode("awg", "cascade", "") != nil || ValidateRotateCascadeMode("awg", "cascade", "full") != nil {
		t.Fatal("valid rotate modes failed")
	}
	if ValidateRotateCascadeMode("mieru", "cascade", "full") == nil || ValidateRotateCascadeMode("awg", "cascade", "bad") == nil {
		t.Fatal("invalid rotate modes accepted")
	}
	if CascadeModeFromSpecJSON("") != "" || CascadeModeFromSpecJSON("not json") != "" || CascadeModeFromSpecJSON(`{"x":1}`) != "" || CascadeModeFromSpecJSON(`{"cascade_mode":"bad"}`) != "" {
		t.Fatal("invalid spec modes accepted")
	}
	if CascadeModeFromSpecJSON(`{"cascade_mode":"full"}`) != "full" {
		t.Fatal("spec mode parse failed")
	}
	if EffectiveCascadeMode("mieru", "direct", "{}") != "" || EffectiveCascadeMode("awg", "cascade", "{}") != "split" {
		t.Fatal("EffectiveCascadeMode failed")
	}
	if SpecJSONWithCascadeMode("", "full") != `{"cascade_mode":"full"}` || SpecJSONWithCascadeMode(`{"x":1}`, "") != `{"x":1}` || SpecJSONWithCascadeMode("", "") != "{}" {
		t.Fatal("SpecJSONWithCascadeMode failed")
	}
	if CreateCredentialSpecJSON("awg", "cascade", "") != `{"cascade_mode":"split"}` || CreateCredentialSpecJSON("mieru", "direct", "full") != "{}" {
		t.Fatal("CreateCredentialSpecJSON failed")
	}
	cred := &store.Credential{Protocol: "awg", Route: "cascade", SpecJSON: `{"cascade_mode":"full"}`}
	if gateSpec := GateSpecFromCredential(cred); gateSpec.CascadeMode != "full" {
		t.Fatalf("GateSpecFromCredential = %+v", gateSpec)
	}
	if GateSpecFromCredential(nil).CascadeMode != "" {
		t.Fatal("nil credential spec")
	}
	cp := &store.Credential{Protocol: "awg", Route: "cascade", SpecJSON: "{}"}
	if !SyncCredentialCascadeModeFromGate(cp, `{"cascade_mode":"full"}`) || CascadeModeFromSpecJSON(cp.SpecJSON) != "full" {
		t.Fatalf("sync mode full failed: %s", cp.SpecJSON)
	}
	if SyncCredentialCascadeModeFromGate(cp, `{"cascade_mode":"full"}`) {
		t.Fatal("same mode should be unchanged")
	}
	legacy := &store.Credential{Protocol: "awg", Route: "cascade", SpecJSON: "{}"}
	if !SyncCredentialCascadeModeFromGate(legacy, "{}") || CascadeModeFromSpecJSON(legacy.SpecJSON) != "split" {
		t.Fatalf("legacy normalization failed: %s", legacy.SpecJSON)
	}
	if SyncCredentialCascadeModeFromGate(&store.Credential{Protocol: "mieru"}, "{}") {
		t.Fatal("non-awg cascade sync must no-op")
	}
}

func TestCascadeStateProjectionAndCapabilities(t *testing.T) {
	e := newCascadeTestEnv(t)
	ctx := context.Background()
	now := e.env.Clock.Now()
	entry := e.addNode("entry", store.NodeCapability{Protocol: "awg", CascadeEntry: true, SplitEnabled: true, MaxCredentials: 10})
	exit1 := e.addNode("exit1", store.NodeCapability{Protocol: "awg", CascadeExit: true})
	exit2 := e.addNode("exit2", store.NodeCapability{Protocol: "awg", CascadeExit: true})
	e.addNode("direct", store.NodeCapability{Protocol: "mieru", Direct: true})
	e.addNode("admin-only", store.NodeCapability{Protocol: "mieru", Direct: true})
	_ = exit2

	if err := e.svc.SyncCascadeFromGate(ctx, "awg", gate.Cascade{
		Protocol: "awg", Version: 3, Phase: "steady", ActiveExit: "exit1",
		Exits:      []gate.CascadeExit{{ID: "exit1", Enabled: true}, {ID: "exit2", Enabled: true}},
		ExitHealth: []gate.CascadeExitHealth{{ExitID: "exit1", State: "healthy", CheckedAt: now.Format(time.RFC3339)}},
	}, now); err != nil {
		t.Fatal(err)
	}
	state, err := e.env.Store.GetCascadeState(ctx, "awg")
	if err != nil || state.ActiveExitNodeID == nil || *state.ActiveExitNodeID != exit1.ID || state.Version != 3 {
		t.Fatalf("sync cascade state = %+v err=%v", state, err)
	}
	// Failover observation must audit when active changes.
	if err := e.svc.SyncCascadeFromGate(ctx, "awg", gate.Cascade{
		Protocol: "awg", Version: 4, ActiveExit: "exit2", Exits: []gate.CascadeExit{{ID: "exit1"}, {ID: "exit2"}},
	}, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	events, _, _ := e.env.Store.ListAudit(ctx, store.AuditFilter{Action: "cascade.failover_observed", Limit: 10})
	if len(events) == 0 {
		t.Fatal("failover audit expected")
	}
	e.svc.MarkCascadeUnknown(ctx, "mieru", "GATE_UNREACHABLE", now)
	unknown, err := e.env.Store.GetCascadeState(ctx, "mieru")
	if err != nil || unknown.GateState != "unknown" {
		t.Fatalf("mark unknown = %+v err=%v", unknown, err)
	}
	// Capabilities and split freshness.
	caps := &gate.Capabilities{AWGCascadeModes: 1}
	e.svc.RecordGateCapabilities(entry.ID, now, caps)
	if !e.svc.NodeSupportsAWGCascadeModes(entry.ID, now.Add(time.Second)) {
		t.Fatal("capability should be fresh")
	}
	if e.svc.NodeSupportsAWGCascadeModes(entry.ID, now.Add(24*time.Hour)) {
		t.Fatal("stale capability must be false")
	}
	e.svc.ClearGateCapabilities(entry.ID)
	if e.svc.NodeSupportsAWGCascadeModes(entry.ID, now) {
		t.Fatal("cleared capability must be false")
	}
	splitAt := now
	status := &gate.AWGSplitStatus{State: "ok", SetsState: "ok", RouteState: "ok", Source: "cache", CheckedAt: &splitAt}
	e.svc.RecordEntrySplit(entry.ID, now, now, status)
	views := e.svc.EntrySplitViews([]store.NodeWithCapabilities{{Node: *entry, Capabilities: []store.NodeCapability{{Protocol: "awg", CascadeEntry: true, SplitEnabled: true}}}}, now.Add(time.Second))
	if len(views) != 1 || views[0].SplitStatus.State != "ok" {
		t.Fatalf("split views = %+v", views)
	}
	old := now.Add(-time.Hour)
	if got := (entrySplitObservation{startedAt: old, polledAt: old, status: gate.AWGSplitStatus{State: "ok"}}).freshStatus(now, time.Minute); got.State != "unknown" {
		t.Fatalf("stale split status = %+v", got)
	}

	// Projection helpers.
	nw, _ := e.env.Store.ListNodesWithCapabilities(ctx)
	comp := e.svc.ComputeCascade(ctx, "awg", nw, state, true, now)
	av := comp.AvailabilityJSON()
	if av["available"] == nil || av["exit_pool"] == nil || av["entry_nodes"] == nil {
		t.Fatalf("availability json = %v", av)
	}
	direct := e.svc.DirectAvailability("mieru", nw, false)
	if direct["available"] == nil {
		t.Fatalf("direct availability = %v", direct)
	}
	if e.svc.DirectAvailability("awg", nw, false)["available"] != false {
		t.Fatal("awg direct should be unavailable")
	}
	viewsJSON := e.svc.CascadeProtocolViews(ctx, now)
	if len(viewsJSON) != 3 {
		t.Fatalf("protocol views = %v", viewsJSON)
	}
}

func TestAvailabilityEndpointsAndHistory(t *testing.T) {
	e := newCascadeTestEnv(t)
	ctx := context.Background()
	now := e.env.Clock.Now()
	entry := e.addNode("entry", store.NodeCapability{Protocol: "awg", CascadeEntry: true, SplitEnabled: true, MaxCredentials: 10})
	exit := e.addNode("exit", store.NodeCapability{Protocol: "awg", CascadeExit: true})
	e.addNode("direct", store.NodeCapability{Protocol: "mieru", Direct: true})
	_ = entry
	e.addNode("admin", store.NodeCapability{Protocol: "mieru", Direct: true})
	// mark admin-only node
	adminNode, _ := e.env.Store.GetNodeBySlug(ctx, "admin")
	adminNode.AdminOnly = true
	adminNode.Revision = 1
	if err := e.env.Store.UpdateNode(ctx, adminNode, 1); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SyncCascadeFromGate(ctx, "awg", gate.Cascade{
		Protocol: "awg", Version: 1, ActiveExit: exit.Slug,
		Exits: []gate.CascadeExit{{ID: exit.Slug}},
	}, now); err != nil {
		t.Fatal(err)
	}
	e.asUser()
	assertAvailabilityProtocols := func(body map[string]any) {
		t.Helper()
		items, ok := body["protocols"].([]any)
		if !ok {
			t.Fatalf("protocols missing: %v", body)
		}
		byProtocol := map[string]map[string]any{}
		for _, item := range items {
			entry, ok := item.(map[string]any)
			if !ok {
				t.Fatalf("protocol entry type = %T", item)
			}
			byProtocol[entry["protocol"].(string)] = entry
		}
		for _, protocol := range protocolcatalog.CredentialProtocolIDs() {
			entry, ok := byProtocol[protocol]
			if !ok {
				t.Fatalf("availability missing credential protocol %q: %v", protocol, byProtocol)
			}
			direct, ok := entry["direct"].(map[string]any)
			if !ok {
				t.Fatalf("%s direct availability missing: %#v", protocol, entry["direct"])
			}
			if _, ok := direct["available"].(bool); !ok {
				t.Fatalf("%s direct availability malformed: %#v", protocol, direct)
			}
			cascade, hasCascade := entry["cascade"]
			if protocolcatalog.IsCascadeProtocol(protocol) {
				if !hasCascade || cascade == nil {
					t.Fatalf("%s cascade availability missing", protocol)
				}
			} else if hasCascade {
				t.Fatalf("%s direct-only unexpectedly exposes cascade: %#v", protocol, cascade)
			}
		}
	}
	rec := domaintest.Request(e.http, "GET", "/v1/availability", nil, nil)
	if rec.Code != 200 {
		t.Fatalf("availability failed: %d %s", rec.Code, rec.Body.String())
	}
	assertAvailabilityProtocols(domaintest.Decode(t, rec))
	rec = domaintest.Request(e.http, "GET", "/v1/public/topology", nil, nil)
	if rec.Code != 200 {
		t.Fatalf("public topology failed: %d %s", rec.Code, rec.Body.String())
	}
	topology := domaintest.Decode(t, rec)
	if topology["role"] != "user" {
		t.Fatalf("public topology role = %v", topology["role"])
	}
	assertAvailabilityProtocols(topology)
	rec = domaintest.Request(e.http, "GET", "/v1/availability/history?days=7", nil, nil)
	if rec.Code != 200 {
		t.Fatalf("history failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "GET", "/v1/availability/history?days=2", nil, nil)
	if rec.Code != 400 {
		t.Fatalf("bad history days status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "GET", "/v1/me/availability-notifications", nil, nil)
	if rec.Code != 200 || domaintest.Decode(t, rec)["enabled"] != true {
		t.Fatalf("notifications pref failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "PATCH", "/v1/me/availability-notifications", map[string]any{}, nil)
	if rec.Code != 400 {
		t.Fatalf("missing enabled status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "PATCH", "/v1/me/availability-notifications", map[string]any{"enabled": false}, nil)
	if rec.Code != 200 || domaintest.Decode(t, rec)["enabled"] != false {
		t.Fatalf("update notifications pref failed: %d %s", rec.Code, rec.Body.String())
	}
	if err := e.svc.RecordAvailability(ctx, now.Truncate(quarter).Unix()); err != nil {
		t.Fatal(err)
	}
	hist, err := e.env.Store.AvailabilityHistory(ctx, "user", 0)
	if err != nil || len(hist) == 0 {
		t.Fatalf("recorded history = %d err=%v", len(hist), err)
	}
}

func TestAvailabilityNotificationsQueueAndAdminCascades(t *testing.T) {
	e := newCascadeTestEnv(t)
	ctx := context.Background()
	now := e.env.Clock.Now()
	e.addNode("entry", store.NodeCapability{Protocol: "awg", CascadeEntry: true, SplitEnabled: true, MaxCredentials: 10})
	exit := e.addNode("exit", store.NodeCapability{Protocol: "awg", CascadeExit: true})
	direct := e.addNode("direct", store.NodeCapability{Protocol: "awg", Direct: true})
	if err := e.svc.SyncCascadeFromGate(ctx, "awg", gate.Cascade{
		Protocol: "awg", Version: 2, ActiveExit: exit.Slug,
		Exits: []gate.CascadeExit{{ID: exit.Slug}},
	}, now); err != nil {
		t.Fatal(err)
	}
	// Add profile for user to compute affected counts.
	node := exit
	profile := &store.Profile{ID: "p1", UserID: e.user.ID, Protocol: "awg", Route: "cascade", NodeID: direct.ID, CredentialID: "c1", Status: "active", Revision: 1, CreatedAt: now, UpdatedAt: now}
	if err := e.env.Store.CreateProfileBundle(ctx, profile, &store.Credential{CredentialID: "c1", NodeID: direct.ID, ProfileID: &profile.ID, Protocol: "awg", Route: "cascade", SpecJSON: "{}", State: "active", CreatedAt: now, UpdatedAt: now}, &store.Operation{ID: "op1", Type: "create_profile", State: "applied", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := e.env.Store.SetAvailabilityNotificationsEnabled(ctx, e.user.ID, true, now); err != nil {
		t.Fatal(err)
	}
	recipients, err := e.env.Store.ListAvailabilityNotificationRecipients(ctx)
	if err != nil || len(recipients) == 0 {
		t.Fatalf("recipients = %+v err=%v", recipients, err)
	}
	counts := e.svc.AvailabilityAffectedCounts(ctx, *node, recipients)
	if counts[e.user.ID] != 1 {
		t.Fatalf("affected counts = %v", counts)
	}
	event, enqueued := e.svc.EnqueueUserAvailabilityOutage(ctx, *node, &store.NodeDiagnostic{NodeID: node.ID, Verdict: "blocked", BlockType: "ip"}, now)
	if event == nil || enqueued != 1 {
		t.Fatalf("outage event=%+v enqueued=%d", event, enqueued)
	}
	recEvent, recEnqueued := e.svc.EnqueueUserAvailabilityRecovery(ctx, *node, now.Add(time.Minute))
	if recEvent == nil || recEnqueued != 1 {
		t.Fatalf("recovery event=%+v enqueued=%d", recEvent, recEnqueued)
	}
	if _, enq := e.svc.EnqueueUserAvailabilityOutage(ctx, *node, &store.NodeDiagnostic{NodeID: node.ID, Verdict: "blocked", BlockType: "ip"}, now.Add(2*time.Minute)); enq < 0 {
		t.Fatal("outage enqueued negative")
	}
	if availabilityUserReason("ip") == "" || availabilityUserReason("dpi") == "" || availabilityUserReason("service") == "" || availabilityUserReason("other") != "" {
		t.Fatal("availabilityUserReason failed")
	}
	if availabilityRecipientCanSeeNode(store.Node{ID: "n1", AdminOnly: true}, store.AvailabilityRecipient{Role: "user", AccessNodeIDs: []string{"n1"}}) {
		t.Fatal("admin-only visibility failed")
	}
	if availabilityRecipientCanSeeNode(store.Node{ID: "n1", BillingExclusive: true}, store.AvailabilityRecipient{Role: "user"}) {
		t.Fatal("node outside groups visibility failed")
	}
	if !availabilityRecipientCanSeeNode(store.Node{ID: "n1", BillingExclusive: true}, store.AvailabilityRecipient{Role: "user", AccessNodeIDs: []string{"n1"}}) {
		t.Fatal("group node visibility failed")
	}
	if !availabilityRecipientCanSeeNode(store.Node{ID: "n1", AdminOnly: true}, store.AvailabilityRecipient{Role: "admin"}) {
		t.Fatal("admin visibility failed")
	}

	// Admin cascade overview/switch.
	e.asUser()
	if rec := domaintest.Request(e.http, "GET", "/v1/admin/cascades", nil, nil); rec.Code != 403 {
		t.Fatalf("non-admin cascades status = %d", rec.Code)
	}
	e.asAdmin()
	rec := domaintest.Request(e.http, "GET", "/v1/admin/cascades", nil, nil)
	if rec.Code != 200 || domaintest.Decode(t, rec)["protocols"] == nil {
		t.Fatalf("admin cascades failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/admin/cascades/bad/switch", map[string]any{"confirm": true, "expected_revision": 2, "target_exit_node_id": exit.ID}, map[string]string{"Idempotency-Key": "sw-key-0001"})
	if rec.Code != 400 {
		t.Fatalf("bad protocol switch status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/admin/cascades/awg/switch", map[string]any{"confirm": true, "expected_revision": 2, "target_exit_node_id": exit.ID, "reason": "test"}, map[string]string{"Idempotency-Key": "sw-key-0002"})
	if rec.Code != 202 || domaintest.Decode(t, rec)["operation_id"] == nil {
		t.Fatalf("switch failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/admin/cascades/awg/switch", map[string]any{"confirm": true, "expected_revision": 1, "target_exit_node_id": exit.ID, "reason": "test"}, map[string]string{"Idempotency-Key": "sw-key-0003"})
	if rec.Code != 409 {
		t.Fatalf("revision conflict switch status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/admin/cascades/awg/switch", map[string]any{"confirm": true, "expected_revision": 2, "target_exit_node_id": "missing", "reason": "test"}, map[string]string{"Idempotency-Key": "sw-key-0004"})
	if rec.Code != 404 {
		t.Fatalf("missing target switch status = %d", rec.Code)
	}
}

func TestHealthAndAvailabilityHistoryWithDiagnostics(t *testing.T) {
	e := newCascadeTestEnv(t)
	ctx := context.Background()
	now := e.env.Clock.Now()
	if n, err := e.svc.HealthCheckOnce(ctx); err != nil || n != 0 {
		t.Fatalf("empty health check = %d err=%v", n, err)
	}
	n := e.addNode("no-token", store.NodeCapability{Protocol: "awg", CascadeEntry: true})
	nw, err := e.env.Store.GetNodeWithCapabilities(ctx, n.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.svc.CheckNodeHealth(ctx, *nw, now)
	fresh, err := e.env.Store.GetNode(ctx, n.ID)
	if err != nil || fresh.Health != "unhealthy" || fresh.GateReachable {
		t.Fatalf("node health after missing token = %+v err=%v", fresh, err)
	}
	if state, _ := e.env.Store.GetCascadeState(ctx, "awg"); state == nil || state.GateState != "unknown" {
		t.Fatalf("entry cascade should be marked unknown: %+v", state)
	}
	if err := e.env.Store.UpsertNodeDiagnostic(ctx, &store.NodeDiagnostic{NodeID: n.ID, Verdict: "degraded", BlockType: "dpi", CheckedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RecordAvailability(ctx, now.Truncate(quarter).Unix()); err != nil {
		t.Fatal(err)
	}
	if e.svc.HealthPollDelay() <= 0 {
		t.Fatal("health poll delay must be positive")
	}
}

func TestCascadeSwitchRejectsDirectOnlyProtocol(t *testing.T) {
	e := newCascadeTestEnv(t)
	const synthetic = "test-direct-only"
	shared.ValidProtocols[synthetic] = true
	t.Cleanup(func() { delete(shared.ValidProtocols, synthetic) })
	e.asAdmin()
	rec := domaintest.Request(e.http, "POST", "/v1/admin/cascades/"+synthetic+"/switch", map[string]any{
		"confirm": true, "expected_revision": 1, "target_exit_node_id": "missing", "reason": "test",
	}, map[string]string{"Idempotency-Key": shared.NewID()})
	if rec.Code != 400 {
		t.Fatalf("direct-only cascade switch status = %d %s", rec.Code, rec.Body.String())
	}
}

func TestAvailabilityProtocolEntryOmitsUnsupportedCascade(t *testing.T) {
	e := newCascadeTestEnv(t)
	for _, protocol := range []string{"vless", "qeli", "trusttunnel"} {
		entry := e.svc.availabilityProtocolEntry(context.Background(), protocol, nil, false, e.env.Clock.Now())
		if entry["protocol"] != protocol || entry["direct"] == nil {
			t.Fatalf("direct-only availability entry = %#v", entry)
		}
		if _, ok := entry["cascade"]; ok {
			t.Fatalf("direct-only availability unexpectedly has cascade: %#v", entry)
		}
	}
}

func TestAvailabilityRespectsGroupScopedEntryAndExit(t *testing.T) {
	e := newCascadeTestEnv(t)
	e.asUser()
	ctx := context.Background()
	now := e.env.Clock.Now()
	entry := e.addNode("grp-entry", store.NodeCapability{Protocol: "awg", CascadeEntry: true, SplitEnabled: true, MaxCredentials: 10})
	exit := e.addNode("grp-exit", store.NodeCapability{Protocol: "awg", CascadeExit: true})
	if err := e.svc.SyncCascadeFromGate(ctx, "awg", gate.Cascade{
		Protocol: "awg", Version: 1, Phase: "steady", ActiveExit: "grp-exit",
		Exits:      []gate.CascadeExit{{ID: "grp-exit", Enabled: true}},
		ExitHealth: []gate.CascadeExitHealth{{ExitID: "grp-exit", State: "healthy", CheckedAt: now.Format(time.RFC3339)}},
	}, now); err != nil {
		t.Fatal(err)
	}
	if err := e.env.Store.SetUserAccessGroups(ctx, e.user.ID, nil, now); err != nil {
		t.Fatal(err)
	}
	awgCascade := func() (available bool, directNodes int) {
		rec := domaintest.Request(e.http, "GET", "/v1/availability", nil, nil)
		if rec.Code != 200 {
			t.Fatalf("availability = %d %s", rec.Code, rec.Body.String())
		}
		body := domaintest.Decode(t, rec)
		for _, raw := range body["protocols"].([]any) {
			p := raw.(map[string]any)
			if p["protocol"] != "awg" {
				continue
			}
			direct := p["direct"].(map[string]any)
			return p["cascade"].(map[string]any)["available"].(bool), len(direct["nodes"].([]any))
		}
		t.Fatal("awg protocol missing")
		return false, 0
	}
	if available, _ := awgCascade(); available {
		t.Fatal("no groups must not expose cascade nodes")
	}
	group := &store.AccessGroup{ID: "grp-cascade", Name: "Cascade", Revision: 1, CreatedAt: now, UpdatedAt: now}
	if err := e.env.Store.CreateAccessGroup(ctx, group); err != nil {
		t.Fatal(err)
	}
	if err := e.env.Store.ReplaceAccessGroupNodes(ctx, group.ID, []string{entry.ID}, now); err != nil {
		t.Fatal(err)
	}
	if err := e.env.Store.AddUserAccessGroups(ctx, e.user.ID, []string{group.ID}, now); err != nil {
		t.Fatal(err)
	}
	if available, _ := awgCascade(); available {
		t.Fatal("entry without accessible exit must not expose cascade")
	}
	if err := e.env.Store.ReplaceAccessGroupNodes(ctx, group.ID, []string{entry.ID, exit.ID}, now); err != nil {
		t.Fatal(err)
	}
	available, directNodes := awgCascade()
	if !available {
		t.Fatal("entry and exit in groups must expose cascade")
	}
	if directNodes != 0 {
		t.Fatalf("cascade nodes leaked into direct list: %d", directNodes)
	}
}
