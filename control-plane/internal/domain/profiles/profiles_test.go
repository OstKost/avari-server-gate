package profiles

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"avari-control-plane/internal/domain/cascade"
	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/fakegate"
	"avari-control-plane/internal/gate"
	"avari-control-plane/internal/store"
	"avari-control-plane/internal/testutil/domaintest"
)

type fakeCascadeOps struct {
	calls int
	full  bool
}

func (f *fakeCascadeOps) NodeSupportsAWGCascadeModes(string, time.Time) bool { return f.full }
func (f *fakeCascadeOps) SyncCascadeFromGate(context.Context, string, gate.Cascade, time.Time) error {
	f.calls++
	return nil
}

type profileTestEnv struct {
	t       *testing.T
	env     *domaintest.Env
	guard   *domaintest.FakeGuard
	svc     *Service
	cascade *fakeCascadeOps
	http    http.Handler
	user    *store.User
	admin   *store.User
	node    *store.Node
	fake    *fakegate.Server
}

func newProfileTestEnv(t *testing.T, withGate bool) *profileTestEnv {
	t.Helper()
	env := domaintest.NewEnv(t)
	user := env.SeedUser(t, "profile_user", "Password1", "user", "active", "")
	admin := env.SeedUser(t, "profile_admin", "Password1", "admin", "active", "")
	guard := &domaintest.FakeGuard{Auth: &shared.AuthContext{User: user}}
	fc := &fakeCascadeOps{full: true}
	env.Runtime.Serializer.EffectiveCascadeMode = cascade.EffectiveCascadeMode
	svc := New(env.Runtime, guard, fc)
	router := env.NewRouter(nil)
	svc.Register(router)
	e := &profileTestEnv{t: t, env: env, guard: guard, svc: svc, cascade: fc, http: router.Handler(), user: user, admin: admin}
	if withGate {
		fake, srv := domaintest.StartFakeGate(t)
		e.fake = fake
		env.Runtime.Deps.Gate = gate.NewClient(&gate.HTTPTransport{MaxBytes: 1 << 20}, gate.Options{
			RequestTimeout: time.Second, SecretTimeout: time.Second, MaxConcurrency: 10,
			BreakerFailureThresh: 3, BreakerSuccessThresh: 2, BreakerCooldown: time.Second,
		}, nil)
		now := env.Clock.Now()
		n := &store.Node{ID: shared.NewID(), Slug: "gate-node", DisplayName: "Gate Node", Country: "NL", Enabled: true, Health: "healthy", GateReachable: true, GateURL: srv.URL, GateExitID: "gate-node", Revision: 1, TokenVersion: 1, CreatedAt: now, UpdatedAt: now}
		node, err := env.Runtime.SeedNode(context.Background(), n, "EXAMPLE_TOKEN", []store.NodeCapability{{NodeID: n.ID, Protocol: "awg", Direct: true, MaxCredentials: 10}, {NodeID: n.ID, Protocol: "mieru", Direct: true, MaxCredentials: 10}})
		if err != nil {
			t.Fatal(err)
		}
		e.node = node
		domaintest.GrantAllNodes(t, env.Store, user.ID)
	}
	return e
}

func (e *profileTestEnv) addNode(slug string, health string, caps ...store.NodeCapability) *store.Node {
	e.t.Helper()
	now := e.env.Clock.Now()
	n := &store.Node{ID: shared.NewID(), Slug: slug, DisplayName: slug, Country: "NL", Enabled: true, Health: health, GateReachable: health == "healthy", Revision: 1, TokenVersion: 1, CreatedAt: now, UpdatedAt: now}
	for i := range caps {
		caps[i].NodeID = n.ID
	}
	if err := e.env.Store.InsertNode(context.Background(), n, caps); err != nil {
		e.t.Fatal(err)
	}
	domaintest.GrantAllNodes(e.t, e.env.Store, e.user.ID)
	return n
}

func (e *profileTestEnv) asUser()  { e.guard.Auth.User = e.user }
func (e *profileTestEnv) asAdmin() { e.guard.Auth.User = e.admin }

func (e *profileTestEnv) createProfile(protocol, route string) (string, string) {
	e.t.Helper()
	rec := domaintest.Request(e.http, "POST", "/v1/profiles", map[string]any{"protocol": protocol, "route": route}, map[string]string{"Idempotency-Key": shared.NewID()})
	if rec.Code != 202 {
		e.t.Fatalf("create profile failed: %d %s", rec.Code, rec.Body.String())
	}
	m := domaintest.Decode(e.t, rec)
	return m["profile"].(map[string]any)["profile_id"].(string), m["operation_id"].(string)
}

func TestProfileHandlersValidationAndQuotas(t *testing.T) {
	e := newProfileTestEnv(t, false)
	e.asUser()
	rec := domaintest.Request(e.http, "POST", "/v1/profiles", map[string]any{"protocol": "bad", "route": "direct"}, map[string]string{"Idempotency-Key": "bad-key-1"})
	if rec.Code != 400 {
		t.Fatalf("bad protocol status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/profiles", map[string]any{"protocol": "awg", "route": "direct", "label": strings.Repeat("a", 65)}, map[string]string{"Idempotency-Key": "bad-key-2"})
	if rec.Code != 400 {
		t.Fatalf("long label status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/profiles", map[string]any{"protocol": "awg", "route": "direct", "cascade_mode": "full"}, map[string]string{"Idempotency-Key": "bad-key-3"})
	if rec.Code != 400 {
		t.Fatalf("cascade mode on direct status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/profiles", map[string]any{"protocol": "awg", "route": "direct"}, map[string]string{"Idempotency-Key": "bad-key-4"})
	if rec.Code != 409 {
		t.Fatalf("no node status = %d %s", rec.Code, rec.Body.String())
	}
	node := e.addNode("direct", "healthy", store.NodeCapability{Protocol: "awg", Direct: true, MaxCredentials: 1}, store.NodeCapability{Protocol: "mieru", Direct: true, MaxCredentials: 10})
	// Explicit node validations.
	rec = domaintest.Request(e.http, "POST", "/v1/profiles", map[string]any{"protocol": "awg", "route": "direct", "node_id": "missing"}, map[string]string{"Idempotency-Key": "bad-key-5"})
	if rec.Code != 404 {
		t.Fatalf("missing node status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/profiles", map[string]any{"protocol": "awg", "route": "cascade", "node_id": node.ID}, map[string]string{"Idempotency-Key": "bad-key-6"})
	if rec.Code != 409 {
		t.Fatalf("unsupported route status = %d", rec.Code)
	}
	// Create one direct profile, then capacity exceeded.
	pid, opID := e.createProfile("awg", "direct")
	if pid == "" || opID == "" {
		t.Fatal("empty profile or operation id")
	}
	rec = domaintest.Request(e.http, "POST", "/v1/profiles", map[string]any{"protocol": "awg", "route": "direct"}, map[string]string{"Idempotency-Key": "bad-key-7"})
	if rec.Code != 422 {
		t.Fatalf("capacity exceeded status = %d %s", rec.Code, rec.Body.String())
	}
	// List/filter/get/IDOR/admin list.
	rec = domaintest.Request(e.http, "GET", "/v1/profiles?protocol=bad", nil, nil)
	if rec.Code != 400 {
		t.Fatalf("bad list filter status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "GET", "/v1/profiles", nil, nil)
	if rec.Code != 200 || len(domaintest.Decode(t, rec)["items"].([]any)) != 1 {
		t.Fatalf("list profiles failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "GET", "/v1/profiles/"+pid, nil, nil)
	if rec.Code != 200 || domaintest.Decode(t, rec)["profile_id"] != pid {
		t.Fatalf("get profile failed: %d %s", rec.Code, rec.Body.String())
	}
	other := e.env.SeedUser(t, "profile_other", "Password1", "user", "active", "")
	e.guard.Auth.User = other
	rec = domaintest.Request(e.http, "GET", "/v1/profiles/"+pid, nil, nil)
	if rec.Code != 403 {
		t.Fatalf("IDOR get status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "GET", "/v1/profiles/missing", nil, nil)
	if rec.Code != 404 {
		t.Fatalf("missing profile status = %d", rec.Code)
	}
	e.asAdmin()
	rec = domaintest.Request(e.http, "GET", "/v1/admin/profiles", nil, nil)
	if rec.Code != 200 {
		t.Fatalf("admin list profiles failed: %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "GET", "/v1/operations/"+opID, nil, nil)
	if rec.Code != 200 || domaintest.Decode(t, rec)["operation_id"] != opID {
		t.Fatalf("get operation failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "GET", "/v1/operations/missing", nil, nil)
	if rec.Code != 404 {
		t.Fatalf("missing operation status = %d", rec.Code)
	}
	// Mutation validation (user owner).
	e.asUser()
	rec = domaintest.Request(e.http, "POST", "/v1/profiles/"+pid+"/rotate", map[string]any{"expected_revision": 0}, map[string]string{"Idempotency-Key": "rot-key-1"})
	if rec.Code != 400 {
		t.Fatalf("rotate invalid revision status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/profiles/"+pid+"/rotate", map[string]any{"expected_revision": 1, "cascade_mode": "full"}, map[string]string{"Idempotency-Key": "rot-key-2"})
	if rec.Code != 400 {
		t.Fatalf("rotate cascade mode on direct status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/profiles/"+pid+"/rotate", map[string]any{"expected_revision": 99}, map[string]string{"Idempotency-Key": "rot-key-3"})
	if rec.Code != 409 {
		t.Fatalf("rotate revision conflict status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/profiles/"+pid+"/rotate", map[string]any{"expected_revision": 1, "reason": "rotate"}, map[string]string{"Idempotency-Key": "rot-key-4"})
	if rec.Code != 409 {
		t.Fatalf("rotate while provisioning status = %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/profiles/"+pid+"/revoke", map[string]any{"expected_revision": 2}, map[string]string{"Idempotency-Key": "rev-key-1"})
	if rec.Code != 409 {
		t.Fatalf("revoke while rotation pending status = %d %s", rec.Code, rec.Body.String())
	}
}

func TestProfileSecretAndGateFailure(t *testing.T) {
	e := newProfileTestEnv(t, true)
	e.asUser()
	pid, _ := e.createProfile("awg", "direct")
	// secret for provisioning profile -> conflict.
	rec := domaintest.Request(e.http, "POST", "/v1/profiles/"+pid+"/secret", nil, nil)
	if rec.Code != 409 {
		t.Fatalf("secret provisioning status = %d", rec.Code)
	}
	// Process creation via outbox.
	if n, err := e.svc.ProcessOnce(context.Background()); err != nil || n != 1 {
		t.Fatalf("ProcessOnce create = %d err=%v", n, err)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/profiles/"+pid+"/secret", nil, nil)
	if rec.Code != 200 || domaintest.Decode(t, rec)["payload"] == nil || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("secret fetch failed: %d %s headers=%v", rec.Code, rec.Body.String(), rec.Header())
	}
	// Reconcile against fake gate (credential exists) and rotate/revoke via outbox.
	rec = domaintest.Request(e.http, "GET", "/v1/profiles/"+pid, nil, nil)
	rev := int64(domaintest.Decode(t, rec)["revision"].(float64))
	rec = domaintest.Request(e.http, "POST", "/v1/profiles/"+pid+"/rotate", map[string]any{"expected_revision": rev, "reason": "rotate"}, map[string]string{"Idempotency-Key": "rotate-key-x"})
	if rec.Code != 202 {
		t.Fatalf("rotate setup failed: %d %s", rec.Code, rec.Body.String())
	}
	if n, err := e.svc.ProcessOnce(context.Background()); err != nil || n != 1 {
		t.Fatalf("ProcessOnce rotate = %d err=%v", n, err)
	}
	rec = domaintest.Request(e.http, "GET", "/v1/profiles/"+pid, nil, nil)
	rev = int64(domaintest.Decode(t, rec)["revision"].(float64))
	rec = domaintest.Request(e.http, "POST", "/v1/profiles/"+pid+"/revoke", map[string]any{"expected_revision": rev, "reason": "revoke"}, map[string]string{"Idempotency-Key": "revoke-key-x"})
	if rec.Code != 202 {
		t.Fatalf("revoke setup failed: %d %s", rec.Code, rec.Body.String())
	}
	if n, err := e.svc.ProcessOnce(context.Background()); err != nil || n != 1 {
		t.Fatalf("ProcessOnce revoke = %d err=%v", n, err)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/profiles/"+pid+"/secret", nil, nil)
	if rec.Code != 409 {
		t.Fatalf("secret after revoke status = %d", rec.Code)
	}
	// Reconcile handles missing/unreachable safely.
	if _, err := e.svc.ReconcileOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Gate failure classification branches.
	now := e.env.Clock.Now()
	node := *e.node
	e.svc.HandleGateFailure(context.Background(), &node, &gate.TransportError{Class: "host_key_mismatch"}, "test")
	n, _ := e.env.Store.GetNode(context.Background(), node.ID)
	if n == nil || n.Health != "unhealthy" {
		t.Fatalf("host key failure not reflected: %+v", n)
	}
	e.svc.HandleGateFailure(context.Background(), &node, nil, "noop")
	e.svc.HandleGateFailure(context.Background(), &node, &gate.APIError{StatusCode: 400, Code: "BAD"}, "test")
	_ = now
}

func TestProfileCascadeAndQuotaBranches(t *testing.T) {
	e := newProfileTestEnv(t, false)
	e.asUser()
	// Cascade unavailable without exit.
	entry := e.addNode("entry", "healthy", store.NodeCapability{Protocol: "awg", CascadeEntry: true, SplitEnabled: true, MaxCredentials: 10})
	_ = entry
	rec := domaintest.Request(e.http, "POST", "/v1/profiles", map[string]any{"protocol": "awg", "route": "cascade"}, map[string]string{"Idempotency-Key": "casc-key-1"})
	if rec.Code != 409 {
		t.Fatalf("cascade without exit status = %d %s", rec.Code, rec.Body.String())
	}
	exit := e.addNode("exit", "healthy", store.NodeCapability{Protocol: "awg", CascadeExit: true})
	_ = exit
	// Full mode denied when node lacks capability.
	e.cascade.full = false
	rec = domaintest.Request(e.http, "POST", "/v1/profiles", map[string]any{"protocol": "awg", "route": "cascade", "cascade_mode": "full"}, map[string]string{"Idempotency-Key": "casc-key-2"})
	if rec.Code != 409 {
		t.Fatalf("full mode unsupported status = %d %s", rec.Code, rec.Body.String())
	}
	e.cascade.full = true
	rec = domaintest.Request(e.http, "POST", "/v1/profiles", map[string]any{"protocol": "awg", "route": "cascade"}, map[string]string{"Idempotency-Key": "casc-key-3"})
	if rec.Code != 202 {
		t.Fatalf("cascade create failed: %d %s", rec.Code, rec.Body.String())
	}
	// Quota total exceeded via config.
	e.env.Cfg.Settings.MaxActiveProfiles = 1
	rec = domaintest.Request(e.http, "POST", "/v1/profiles", map[string]any{"protocol": "awg", "route": "cascade"}, map[string]string{"Idempotency-Key": "casc-key-4"})
	if rec.Code != 409 {
		t.Fatalf("quota exceeded status = %d %s", rec.Code, rec.Body.String())
	}
	// Admin-only/exclusive node visibility.
	e.env.Cfg.Settings.MaxActiveProfiles = 100
	adminNode := e.addNode("admin-only", "healthy", store.NodeCapability{Protocol: "awg", Direct: true, MaxCredentials: 10})
	adminNode.AdminOnly = true
	adminNode.Revision = 1
	if err := e.env.Store.UpdateNode(context.Background(), adminNode, 1); err != nil {
		t.Fatal(err)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/profiles", map[string]any{"protocol": "awg", "route": "direct", "node_id": adminNode.ID}, map[string]string{"Idempotency-Key": "adm-key-1"})
	if rec.Code != 403 {
		t.Fatalf("admin-only node status = %d %s", rec.Code, rec.Body.String())
	}
	// Unavailable node / health branch.
	down := e.addNode("down", "unhealthy", store.NodeCapability{Protocol: "mieru", Direct: true})
	rec = domaintest.Request(e.http, "POST", "/v1/profiles", map[string]any{"protocol": "mieru", "route": "direct", "node_id": down.ID}, map[string]string{"Idempotency-Key": "down-key-1"})
	if rec.Code != 503 {
		t.Fatalf("unhealthy node status = %d %s", rec.Code, rec.Body.String())
	}
}

func TestProfileOutboxLostReplyRetriesFailureAndSwitch(t *testing.T) {
	e := newProfileTestEnv(t, true)
	ctx := context.Background()
	e.asUser()
	// Lost reply on create: observeOperation confirms and completes.
	pid, _ := e.createProfile("awg", "direct")
	e.fake.DropNextOps["create"] = true
	if n, err := e.svc.ProcessOnce(ctx); err != nil || n != 1 {
		t.Fatalf("ProcessOnce lost reply = %d err=%v", n, err)
	}
	rec := domaintest.Request(e.http, "GET", "/v1/profiles/"+pid, nil, nil)
	if rec.Code != 200 || domaintest.Decode(t, rec)["status"] != "active" {
		t.Fatalf("profile after lost reply = %d %s", rec.Code, rec.Body.String())
	}
	// Lost reply can mark the node unhealthy on transport error; restore health.
	if err := e.env.Store.UpdateNodeHealth(ctx, e.node.ID, "healthy", true, e.env.Clock.Now(), ""); err != nil {
		t.Fatal(err)
	}
	// Permanent Gate failure fails profile and operation.
	pid2, op2 := e.createProfile("mieru", "direct")
	e.fake.FailCreatePermanent = true
	if n, err := e.svc.ProcessOnce(ctx); err != nil || n != 1 {
		t.Fatalf("ProcessOnce permanent create = %d err=%v", n, err)
	}
	rec = domaintest.Request(e.http, "GET", "/v1/profiles/"+pid2, nil, nil)
	if rec.Code != 200 || domaintest.Decode(t, rec)["status"] != "failed" {
		t.Fatalf("profile after permanent fail = %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "GET", "/v1/operations/"+op2, nil, nil)
	if rec.Code != 200 || domaintest.Decode(t, rec)["status"] != "failed" {
		t.Fatalf("operation after fail = %d %s", rec.Code, rec.Body.String())
	}
	e.fake.FailCreatePermanent = false
	if err := e.env.Store.UpdateNodeHealth(ctx, e.node.ID, "healthy", true, e.env.Clock.Now(), ""); err != nil {
		t.Fatal(err)
	}

	// Retry path: Gate down then recovered after backoff.
	pid3, _ := e.createProfile("awg", "direct")
	e.fake.FailAll = true
	if n, err := e.svc.ProcessOnce(ctx); err != nil || n != 1 {
		t.Fatalf("ProcessOnce gate down = %d err=%v", n, err)
	}
	e.fake.FailAll = false
	if err := e.env.Store.UpdateNodeHealth(ctx, e.node.ID, "healthy", true, e.env.Clock.Now(), ""); err != nil {
		t.Fatal(err)
	}
	e.env.Clock.Advance(2 * time.Second)
	if n, err := e.svc.ProcessOnce(ctx); err != nil || n != 1 {
		t.Fatalf("ProcessOnce retry = %d err=%v", n, err)
	}
	rec = domaintest.Request(e.http, "GET", "/v1/profiles/"+pid3, nil, nil)
	if rec.Code != 200 || domaintest.Decode(t, rec)["status"] != "active" {
		t.Fatalf("profile after retry = %d %s", rec.Code, rec.Body.String())
	}

	// Lost reply on rotate and revoke is confirmed via Gate operation read.
	rec = domaintest.Request(e.http, "GET", "/v1/profiles/"+pid, nil, nil)
	rev := int64(domaintest.Decode(t, rec)["revision"].(float64))
	rec = domaintest.Request(e.http, "POST", "/v1/profiles/"+pid+"/rotate", map[string]any{"expected_revision": rev, "reason": "lost"}, map[string]string{"Idempotency-Key": "lost-rot-1"})
	if rec.Code != 202 {
		t.Fatalf("rotate prepare failed: %d %s", rec.Code, rec.Body.String())
	}
	e.fake.DropNextOps["rotate"] = true
	if n, err := e.svc.ProcessOnce(ctx); err != nil || n != 1 {
		t.Fatalf("ProcessOnce lost rotate = %d err=%v", n, err)
	}
	rec = domaintest.Request(e.http, "GET", "/v1/profiles/"+pid, nil, nil)
	if rec.Code != 200 || domaintest.Decode(t, rec)["status"] != "active" {
		t.Fatalf("profile after rotate = %d %s", rec.Code, rec.Body.String())
	}
	rev = int64(domaintest.Decode(t, rec)["revision"].(float64))
	rec = domaintest.Request(e.http, "POST", "/v1/profiles/"+pid+"/revoke", map[string]any{"expected_revision": rev, "reason": "lost revoke"}, map[string]string{"Idempotency-Key": "lost-rev-1"})
	if rec.Code != 202 {
		t.Fatalf("revoke prepare failed: %d %s", rec.Code, rec.Body.String())
	}
	e.fake.DropNextOps["revoke"] = true
	if n, err := e.svc.ProcessOnce(ctx); err != nil || n != 1 {
		t.Fatalf("ProcessOnce lost revoke = %d err=%v", n, err)
	}
	rec = domaintest.Request(e.http, "GET", "/v1/profiles/"+pid, nil, nil)
	if rec.Code != 200 || domaintest.Decode(t, rec)["status"] != "revoked" {
		t.Fatalf("profile after revoke = %d %s", rec.Code, rec.Body.String())
	}

	// Cascade switch operation via outbox (success and invalid payload).
	if err := e.env.Store.UpdateNodeHealth(ctx, e.node.ID, "healthy", true, e.env.Clock.Now(), ""); err != nil {
		t.Fatal(err)
	}
	// Refresh the Gate client to avoid an opened breaker from the lost-reply scenarios.
	e.env.Runtime.Deps.Gate = gate.NewClient(&gate.HTTPTransport{MaxBytes: 1 << 20}, gate.Options{
		RequestTimeout: time.Second, SecretTimeout: time.Second, MaxConcurrency: 10,
	}, nil)
	e.fake.Cascades["awg"].Version = 1
	now := e.env.Clock.Now()
	actor := e.admin.ID
	protocol := "awg"
	payload := `{"protocol":"awg","target_exit_node_id":"` + e.node.ID + `","gate_exit_id":"gate-node","version":1,"reason":"test"}`
	op := &store.Operation{ID: shared.NewID(), ActorID: &actor, Type: "switch_cascade_exit", NodeID: &e.node.ID, Protocol: &protocol, PayloadJSON: payload, State: "pending", CreatedAt: now, UpdatedAt: now}
	if err := e.env.Store.CreateOperation(ctx, op); err != nil {
		t.Fatal(err)
	}
	if n, err := e.svc.ProcessOnce(ctx); err != nil || n != 1 {
		t.Fatalf("ProcessOnce switch = %d err=%v", n, err)
	}
	gotOp, _ := e.env.Store.GetOperation(ctx, op.ID)
	if gotOp == nil || gotOp.State != "applied" || e.cascade.calls == 0 {
		t.Fatalf("cascade switch op=%+v syncCalls=%d", gotOp, e.cascade.calls)
	}
	badOp := &store.Operation{ID: shared.NewID(), Type: "switch_cascade_exit", NodeID: &e.node.ID, PayloadJSON: "{}", State: "pending", CreatedAt: now, UpdatedAt: now}
	if err := e.env.Store.CreateOperation(ctx, badOp); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ProcessOnce(ctx); err != nil {
		t.Fatal(err)
	}
	bad, _ := e.env.Store.GetOperation(ctx, badOp.ID)
	if bad == nil || bad.State != "failed" {
		t.Fatalf("invalid switch op = %+v", bad)
	}
	// Unsupported operation type fails cleanly.
	weird := &store.Operation{ID: shared.NewID(), Type: "weird_type", NodeID: &e.node.ID, PayloadJSON: "{}", State: "pending", CreatedAt: now, UpdatedAt: now}
	if err := e.env.Store.CreateOperation(ctx, weird); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ProcessOnce(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestProfileReconcileOrphanAndMissingCredential(t *testing.T) {
	e := newProfileTestEnv(t, true)
	ctx := context.Background()
	now := e.env.Clock.Now()
	// Gate has an orphan managed credential absent from CP; reconcile records and revokes after grace.
	e.fake.Credentials["orphan-1"] = &fakegate.Credential{CredentialID: "orphan-1", Revision: 1, Protocol: "awg", Route: "direct", Kind: "managed", State: "active", Spec: []byte(`{}`)}
	if _, err := e.svc.ReconcileOnce(ctx); err != nil {
		t.Fatal(err)
	}
	cp, err := e.env.Store.GetCredential(ctx, "orphan-1")
	if err != nil || cp.State != "orphan" || cp.OrphanSince == nil {
		t.Fatalf("orphan credential = %+v err=%v", cp, err)
	}
	old := now.Add(-48 * time.Hour)
	cp.OrphanSince = &old
	if err := e.env.Store.UpdateCredential(ctx, cp); err != nil {
		t.Fatal(err)
	}
	e.env.Clock.Advance(1 * time.Hour)
	if _, err := e.svc.ReconcileOnce(ctx); err != nil {
		t.Fatal(err)
	}
	cp, _ = e.env.Store.GetCredential(ctx, "orphan-1")
	if cp.State != "revoked" {
		t.Fatalf("orphan should be revoked after grace: %+v", cp)
	}
	// Breakglass credentials are ignored.
	e.fake.Credentials["break-1"] = &fakegate.Credential{CredentialID: "break-1", Revision: 1, Protocol: "awg", Route: "direct", Kind: "breakglass", State: "active"}
	if _, err := e.svc.ReconcileOnce(ctx); err != nil {
		t.Fatal(err)
	}
	// CP profile credential missing on Gate -> unavailable/failed and audited.
	profile := &store.Profile{ID: "rec-p1", UserID: e.user.ID, Protocol: "awg", Route: "direct", NodeID: e.node.ID, CredentialID: "missing-cred", Status: "active", Revision: 1, CreatedAt: now, UpdatedAt: now}
	if err := e.env.Store.CreateProfileBundle(ctx, profile, &store.Credential{CredentialID: "missing-cred", NodeID: e.node.ID, ProfileID: &profile.ID, Protocol: "awg", Route: "direct", SpecJSON: "{}", GateRevision: 1, State: "active", CreatedAt: now, UpdatedAt: now}, &store.Operation{ID: "rec-op", Type: "create_profile", State: "applied", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ReconcileOnce(ctx); err != nil {
		t.Fatal(err)
	}
	p, _ := e.env.Store.GetProfile(ctx, "rec-p1")
	cred, _ := e.env.Store.GetCredential(ctx, "missing-cred")
	if p.Status != "unavailable" || cred.State != "missing" {
		t.Fatalf("missing credential reconcile profile=%+v cred=%+v", p, cred)
	}
	// Node unreachable during reconcile is recorded as health failure.
	e.fake.FailAll = true
	if _, err := e.svc.ReconcileOnce(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestProfileRejectsDirectOnlyProtocolCascadeRoute(t *testing.T) {
	e := newProfileTestEnv(t, false)
	const synthetic = "test-direct-only"
	shared.ValidProtocols[synthetic] = true
	shared.DefaultMaxCredentials[synthetic] = 25
	t.Cleanup(func() {
		delete(shared.ValidProtocols, synthetic)
		delete(shared.DefaultMaxCredentials, synthetic)
	})
	e.asUser()
	rec := domaintest.Request(e.http, "POST", "/v1/profiles", map[string]any{"protocol": synthetic, "route": "cascade"}, map[string]string{"Idempotency-Key": shared.NewID()})
	if rec.Code != 400 {
		t.Fatalf("unsupported protocol/route status = %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "GET", "/v1/profiles?protocol="+synthetic+"&route=cascade", nil, nil)
	if rec.Code != 400 {
		t.Fatalf("unsupported protocol/route filter status = %d %s", rec.Code, rec.Body.String())
	}
}

func TestProfileDirectOnlyNewProtocolsUseDirectAndRejectCascade(t *testing.T) {
	e := newProfileTestEnv(t, false)
	e.asUser()
	e.addNode("direct-protocols", "healthy",
		store.NodeCapability{Protocol: "qeli", Direct: true, MaxCredentials: 10},
		store.NodeCapability{Protocol: "trusttunnel", Direct: true, MaxCredentials: 10},
	)
	for _, protocol := range []string{"qeli", "trusttunnel"} {
		rec := domaintest.Request(e.http, "POST", "/v1/profiles", map[string]any{"protocol": protocol, "route": "direct"}, map[string]string{"Idempotency-Key": shared.NewID()})
		if rec.Code != 202 {
			t.Fatalf("%s direct status = %d %s", protocol, rec.Code, rec.Body.String())
		}
		rec = domaintest.Request(e.http, "POST", "/v1/profiles", map[string]any{"protocol": protocol, "route": "cascade"}, map[string]string{"Idempotency-Key": shared.NewID()})
		if rec.Code != 400 {
			t.Fatalf("%s cascade status = %d %s", protocol, rec.Code, rec.Body.String())
		}
		rec = domaintest.Request(e.http, "GET", "/v1/profiles?protocol="+protocol+"&route=cascade", nil, nil)
		if rec.Code != 400 {
			t.Fatalf("%s cascade filter status = %d %s", protocol, rec.Code, rec.Body.String())
		}
	}
}

func TestServerAccessGroupsControlNodeChoice(t *testing.T) {
	e := newProfileTestEnv(t, false)
	e.asUser()
	ctx := context.Background()
	now := e.env.Clock.Now()

	// No groups: no automatic node, explicit node is denied.
	node := e.addNode("group-direct", "healthy", store.NodeCapability{Protocol: "awg", Direct: true, MaxCredentials: 10})
	if err := e.env.Store.SetUserAccessGroups(ctx, e.user.ID, nil, now); err != nil {
		t.Fatal(err)
	}
	rec := domaintest.Request(e.http, "POST", "/v1/profiles", map[string]any{"protocol": "awg", "route": "direct"}, map[string]string{"Idempotency-Key": "no-group-auto"})
	if rec.Code != 409 || domaintest.Decode(t, rec)["error"].(map[string]any)["code"] != "NO_ELIGIBLE_NODE" {
		t.Fatalf("auto without groups = %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/profiles", map[string]any{"protocol": "awg", "route": "direct", "node_id": node.ID}, map[string]string{"Idempotency-Key": "no-group-explicit"})
	if rec.Code != 403 || domaintest.Decode(t, rec)["error"].(map[string]any)["code"] != "NODE_ACCESS_DENIED" {
		t.Fatalf("explicit without groups = %d %s", rec.Code, rec.Body.String())
	}

	// A group grants the node, including a former billing-exclusive node.
	exclusive := *node
	exclusive.BillingExclusive = true
	exclusive.Revision++
	if err := e.env.Store.UpdateNode(ctx, &exclusive, node.Revision); err != nil {
		t.Fatal(err)
	}
	group := &store.AccessGroup{ID: "grp-profile-a", Name: "Profile A", Revision: 1, CreatedAt: now, UpdatedAt: now}
	if err := e.env.Store.CreateAccessGroup(ctx, group); err != nil {
		t.Fatal(err)
	}
	if err := e.env.Store.ReplaceAccessGroupNodes(ctx, group.ID, []string{node.ID}, now); err != nil {
		t.Fatal(err)
	}
	if err := e.env.Store.AddUserAccessGroups(ctx, e.user.ID, []string{group.ID}, now); err != nil {
		t.Fatal(err)
	}
	pid, _ := e.createProfile("awg", "direct")
	// Existing profile stays readable when access is later removed.
	if err := e.env.Store.SetUserAccessGroups(ctx, e.user.ID, nil, now); err != nil {
		t.Fatal(err)
	}
	rec = domaintest.Request(e.http, "GET", "/v1/profiles/"+pid, nil, nil)
	if rec.Code != 200 {
		t.Fatalf("existing profile after access removal = %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/profiles", map[string]any{"protocol": "awg", "route": "direct"}, map[string]string{"Idempotency-Key": "no-group-after"})
	if rec.Code != 409 {
		t.Fatalf("new profile after access removal = %d %s", rec.Code, rec.Body.String())
	}

	// admin_only is never opened by a group, even for an administrator-created group.
	adminNode := e.addNode("group-admin-only", "healthy", store.NodeCapability{Protocol: "awg", Direct: true})
	adminNode.AdminOnly = true
	adminNode.Revision++
	if err := e.env.Store.UpdateNode(ctx, adminNode, 1); err != nil {
		t.Fatal(err)
	}
	if err := e.env.Store.ReplaceAccessGroupNodes(ctx, group.ID, []string{adminNode.ID}, now); err != nil {
		t.Fatal(err)
	}
	if err := e.env.Store.AddUserAccessGroups(ctx, e.user.ID, []string{group.ID}, now); err != nil {
		t.Fatal(err)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/profiles", map[string]any{"protocol": "awg", "route": "direct", "node_id": adminNode.ID}, map[string]string{"Idempotency-Key": "admin-only-group"})
	if rec.Code != 403 || domaintest.Decode(t, rec)["error"].(map[string]any)["code"] != "ADMIN_ONLY" {
		t.Fatalf("admin-only in group = %d %s", rec.Code, rec.Body.String())
	}

	// Multiple groups are additive: union of their nodes is selectable.
	other := e.addNode("group-other", "healthy", store.NodeCapability{Protocol: "awg", Direct: true, MaxCredentials: 10})
	second := &store.AccessGroup{ID: "grp-profile-b", Name: "Profile B", Revision: 1, CreatedAt: now, UpdatedAt: now}
	if err := e.env.Store.CreateAccessGroup(ctx, second); err != nil {
		t.Fatal(err)
	}
	if err := e.env.Store.ReplaceAccessGroupNodes(ctx, second.ID, []string{other.ID}, now); err != nil {
		t.Fatal(err)
	}
	if err := e.env.Store.AddUserAccessGroups(ctx, e.user.ID, []string{second.ID}, now); err != nil {
		t.Fatal(err)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/profiles", map[string]any{"protocol": "awg", "route": "direct", "node_id": other.ID}, map[string]string{"Idempotency-Key": "union-node"})
	if rec.Code != 202 {
		t.Fatalf("union group node = %d %s", rec.Code, rec.Body.String())
	}
}
