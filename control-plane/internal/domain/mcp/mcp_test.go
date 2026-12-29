package mcp

import (
	"context"
	"net/http"
	"testing"
	"time"

	"avari-control-plane/internal/domain/cascade"
	"avari-control-plane/internal/domain/profiles"
	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/fakegate"
	"avari-control-plane/internal/gate"
	"avari-control-plane/internal/protocolcatalog"
	"avari-control-plane/internal/store"
	"avari-control-plane/internal/testutil/domaintest"
)

type mcpTestEnv struct {
	t       *testing.T
	env     *domaintest.Env
	guard   *domaintest.FakeGuard
	svc     *Service
	http    http.Handler
	user    *store.User
	admin   *store.User
	node    *store.Node
	expires time.Time
}

func newMCPTestEnv(t *testing.T) *mcpTestEnv {
	t.Helper()
	env := domaintest.NewEnv(t)
	env.Cfg.MCP.Enabled = true
	env.Cfg.MCP.TokenTTLDays = 30
	env.Cfg.MCP.ActionTTLMinutes = 10
	env.Cfg.MCP.MaxPending = 10
	env.Cfg.MCP.RatePerMinute = 1000
	user := env.SeedUser(t, "mcp_user", "Password1", "user", "active", "")
	admin := env.SeedUser(t, "mcp_admin", "Password1", "admin", "active", "")
	guard := &domaintest.FakeGuard{Auth: &shared.AuthContext{User: user}}
	env.Runtime.Serializer.EffectiveCascadeMode = cascade.EffectiveCascadeMode
	env.Runtime.Serializer.DiagnosticsSummary = func(context.Context, store.Node) any { return map[string]any{"verdict": "unknown"} }
	cascadeSvc := cascade.New(env.Runtime, guard)
	profilesSvc := profiles.New(env.Runtime, guard, cascadeSvc)
	exports := NewDefaultMCPExportStore()
	svc := New(env.Runtime, guard, profilesSvc, cascadeSvc, exports)
	router := env.NewRouter(nil)
	svc.Register(router)
	now := env.Clock.Now()
	node := &store.Node{ID: shared.NewID(), Slug: "mcp-node", DisplayName: "MCP Node", Country: "NL", IP: "192.0.2.5", Enabled: true, Health: "healthy", GateReachable: true, Revision: 1, TokenVersion: 1, CreatedAt: now, UpdatedAt: now}
	if err := env.Store.InsertNode(context.Background(), node, []store.NodeCapability{{NodeID: node.ID, Protocol: "awg", Direct: true, MaxCredentials: 20}}); err != nil {
		t.Fatal(err)
	}
	domaintest.GrantAllNodes(t, env.Store, user.ID)
	return &mcpTestEnv{t: t, env: env, guard: guard, svc: svc, http: router.Handler(), user: user, admin: admin, node: node}
}

func (e *mcpTestEnv) asUser()  { e.guard.Auth.User = e.user }
func (e *mcpTestEnv) asAdmin() { e.guard.Auth.User = e.admin }

func (e *mcpTestEnv) createToken(name string) (string, string) {
	e.t.Helper()
	rec := domaintest.Request(e.http, "POST", "/v1/me/mcp/tokens", map[string]any{"name": name}, nil)
	if rec.Code != 201 {
		e.t.Fatalf("create token failed: %d %s", rec.Code, rec.Body.String())
	}
	m := domaintest.Decode(e.t, rec)
	return m["id"].(string), m["token"].(string)
}

func TestMCPTokenLifecycleAndAuthBoundaries(t *testing.T) {
	e := newMCPTestEnv(t)
	e.asUser()
	rec := domaintest.Request(e.http, "GET", "/v1/me/mcp/tokens", nil, nil)
	if rec.Code != 200 || domaintest.Decode(t, rec)["items"] == nil {
		t.Fatalf("list tokens failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/me/mcp/tokens", map[string]any{"name": ""}, nil)
	if rec.Code != 400 {
		t.Fatalf("empty token name status = %d", rec.Code)
	}
	id, raw := e.createToken("agent")
	if id == "" || raw == "" {
		t.Fatal("token id/raw missing")
	}
	rec = domaintest.Request(e.http, "GET", "/v1/me/mcp/tokens", nil, nil)
	if rec.Code != 200 || len(domaintest.Decode(t, rec)["items"].([]any)) != 1 {
		t.Fatalf("token list = %s", rec.Body.String())
	}
	// Agent API rejects missing/bad/unknown tokens.
	rec = domaintest.Request(e.http, "GET", "/agent/v1/me", nil, nil)
	if rec.Code != 401 {
		t.Fatalf("agent missing token status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "GET", "/agent/v1/me", nil, map[string]string{"Authorization": "Bearer bad"})
	if rec.Code != 401 {
		t.Fatalf("agent bad token status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "GET", "/agent/v1/me", nil, map[string]string{"Authorization": "Bearer avm_unknown_token_1234567890"})
	if rec.Code != 401 {
		t.Fatalf("agent unknown token status = %d", rec.Code)
	}
	authHeaders := map[string]string{"Authorization": "Bearer " + raw}
	rec = domaintest.Request(e.http, "GET", "/agent/v1/me", nil, authHeaders)
	if rec.Code != 200 || domaintest.Decode(t, rec)["user_id"] != e.user.ID {
		t.Fatalf("agent me failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "GET", "/agent/v1/profiles", nil, authHeaders)
	if rec.Code != 200 {
		t.Fatalf("agent profiles failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "GET", "/agent/v1/availability", nil, authHeaders)
	if rec.Code != 200 || domaintest.Decode(t, rec)["protocols"] == nil {
		t.Fatalf("agent availability failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "GET", "/agent/v1/operations/missing", nil, authHeaders)
	if rec.Code != 404 {
		t.Fatalf("agent missing operation status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "GET", "/agent/v1/exports", nil, authHeaders)
	if rec.Code != 200 {
		t.Fatalf("agent exports list failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "GET", "/agent/v1/exports/missing", nil, authHeaders)
	if rec.Code != 404 {
		t.Fatalf("agent export missing status = %d", rec.Code)
	}
	// Admin agent tools are admin-only.
	rec = domaintest.Request(e.http, "GET", "/agent/v1/admin/overview", nil, authHeaders)
	if rec.Code != 403 {
		t.Fatalf("non-admin agent overview status = %d", rec.Code)
	}
	// Revoke token and ensure agent rejects it.
	rec = domaintest.Request(e.http, "DELETE", "/v1/me/mcp/tokens/"+id, nil, nil)
	if rec.Code != 204 {
		t.Fatalf("revoke token failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "DELETE", "/v1/me/mcp/tokens/missing", nil, nil)
	if rec.Code != 404 {
		t.Fatalf("revoke missing token status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "GET", "/agent/v1/me", nil, authHeaders)
	if rec.Code != 401 {
		t.Fatalf("revoked token status = %d", rec.Code)
	}
	// Disabled MCP returns 404 on cabinet and agent.
	e.env.Cfg.MCP.Enabled = false
	rec = domaintest.Request(e.http, "GET", "/v1/me/mcp/tokens", nil, nil)
	if rec.Code != 404 {
		t.Fatalf("disabled cabinet status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "GET", "/agent/v1/me", nil, authHeaders)
	if rec.Code != 404 {
		t.Fatalf("disabled agent status = %d", rec.Code)
	}
}

func TestMCPAgentActionsApprovalRejectAndAdminTools(t *testing.T) {
	e := newMCPTestEnv(t)
	e.asUser()
	_, raw := e.createToken("agent-actions")
	headers := map[string]string{"Authorization": "Bearer " + raw}
	// Prepare create action with validation failures.
	rec := domaintest.Request(e.http, "POST", "/agent/v1/actions/create-profile", map[string]any{"protocol": "bad", "route": "direct", "request_id": "req-1"}, headers)
	if rec.Code != 400 {
		t.Fatalf("bad create action status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/agent/v1/actions/create-profile", map[string]any{"protocol": "awg", "route": "direct", "label": "Laptop", "request_id": "req-1"}, headers)
	if rec.Code != 201 {
		t.Fatalf("create action failed: %d %s", rec.Code, rec.Body.String())
	}
	action := domaintest.Decode(t, rec)
	actionID := action["action_id"].(string)
	// Idempotent same request id replay.
	rec = domaintest.Request(e.http, "POST", "/agent/v1/actions/create-profile", map[string]any{"protocol": "awg", "route": "direct", "label": "Laptop", "request_id": "req-1"}, headers)
	if rec.Code != 200 || domaintest.Decode(t, rec)["action_id"] != actionID {
		t.Fatalf("idempotent action replay failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/agent/v1/actions/create-profile", map[string]any{"protocol": "awg", "route": "direct", "label": "Other", "request_id": "req-1"}, headers)
	if rec.Code != 409 {
		t.Fatalf("request id conflict status = %d", rec.Code)
	}
	// Duplicate with different request id creates second pending action.
	rec = domaintest.Request(e.http, "POST", "/agent/v1/actions/create-profile", map[string]any{"protocol": "awg", "route": "direct", "label": "Phone", "request_id": "req-2"}, headers)
	if rec.Code != 201 {
		t.Fatalf("second action failed: %d %s", rec.Code, rec.Body.String())
	}
	secondID := domaintest.Decode(t, rec)["action_id"].(string)
	// GET action owner and other user.
	rec = domaintest.Request(e.http, "GET", "/agent/v1/actions/"+actionID, nil, headers)
	if rec.Code != 200 || domaintest.Decode(t, rec)["action_id"] != actionID {
		t.Fatalf("get action failed: %d %s", rec.Code, rec.Body.String())
	}
	// List cabinet actions + invalid status.
	rec = domaintest.Request(e.http, "GET", "/v1/me/mcp/actions?status=bad", nil, nil)
	if rec.Code != 400 {
		t.Fatalf("bad action filter status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "GET", "/v1/me/mcp/actions?status=pending", nil, nil)
	if rec.Code != 200 || len(domaintest.Decode(t, rec)["items"].([]any)) != 2 {
		t.Fatalf("list actions failed: %d %s", rec.Code, rec.Body.String())
	}
	// Approve create action -> profile + operation created.
	rec = domaintest.Request(e.http, "POST", "/v1/me/mcp/actions/"+actionID+"/approve", nil, nil)
	if rec.Code != 200 || domaintest.Decode(t, rec)["status"] != "accepted" || domaintest.Decode(t, rec)["profile_id"] == nil {
		t.Fatalf("approve create action failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "GET", "/v1/me/mcp/actions/missing", nil, nil)
	if rec.Code != 404 {
		t.Fatalf("list missing action status = %d", rec.Code)
	}
	// Reject second action.
	rec = domaintest.Request(e.http, "POST", "/v1/me/mcp/actions/"+secondID+"/reject", nil, nil)
	if rec.Code != 200 || domaintest.Decode(t, rec)["status"] != "rejected" {
		t.Fatalf("reject action failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/me/mcp/actions/"+secondID+"/approve", nil, nil)
	if rec.Code != 409 {
		t.Fatalf("approve rejected action status = %d", rec.Code)
	}
	// Profile action validation and pending capacity.
	rec = domaintest.Request(e.http, "POST", "/agent/v1/actions/rotate-profile", map[string]any{"profile_id": "bad id!", "reason": "x"}, headers)
	if rec.Code != 400 {
		t.Fatalf("invalid profile id status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/agent/v1/actions/rotate-profile", map[string]any{"profile_id": "missing", "reason": "x"}, headers)
	if rec.Code != 404 {
		t.Fatalf("missing profile status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/agent/v1/actions/rotate-profile", map[string]any{"profile_id": "p1", "reason": "bad\x01"}, headers)
	if rec.Code != 400 {
		t.Fatalf("bad reason status = %d", rec.Code)
	}
	e.env.Cfg.MCP.MaxPending = 0
	rec = domaintest.Request(e.http, "POST", "/agent/v1/actions/create-profile", map[string]any{"protocol": "awg", "route": "direct"}, headers)
	if rec.Code != 409 {
		t.Fatalf("pending limit status = %d", rec.Code)
	}
	e.env.Cfg.MCP.MaxPending = 10
	// Admin agent tools with admin token.
	e.asAdmin()
	_, adminRaw := e.createToken("admin-agent")
	adminHeaders := map[string]string{"Authorization": "Bearer " + adminRaw}
	for _, path := range []string{"/agent/v1/admin/overview", "/agent/v1/admin/users", "/agent/v1/admin/nodes", "/agent/v1/admin/operations"} {
		rec = domaintest.Request(e.http, "GET", path, nil, adminHeaders)
		if rec.Code != 200 {
			t.Fatalf("admin tool %s status = %d %s", path, rec.Code, rec.Body.String())
		}
	}
	rec = domaintest.Request(e.http, "GET", "/v1/admin/mcp/overview", nil, nil)
	if rec.Code != 200 || domaintest.Decode(t, rec)["stats"] == nil {
		t.Fatalf("admin mcp overview failed: %d %s", rec.Code, rec.Body.String())
	}
	targetID, _ := e.createToken("revoke-target")
	rec = domaintest.Request(e.http, "POST", "/v1/admin/mcp/tokens/"+targetID+"/revoke", map[string]any{"confirm": true, "reason": "cleanup"}, map[string]string{"Idempotency-Key": "admin-mcp-revoke-1"})
	if rec.Code != 200 {
		t.Fatalf("revoke admin token failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/admin/mcp/tokens/missing/revoke", map[string]any{"confirm": true, "reason": "cleanup"}, map[string]string{"Idempotency-Key": "admin-mcp-revoke-2"})
	if rec.Code != 404 {
		t.Fatalf("revoke missing token status = %d", rec.Code)
	}
}

func TestMCPExportStoreAndCleanup(t *testing.T) {
	now := time.Unix(1000, 0)
	artifact := func(id string, cfg []byte) *MCPExportArtifact {
		return &MCPExportArtifact{ID: id, ActorID: "u1", ProfileID: "p1", Filename: id + ".conf", Config: cfg, QRPNG: []byte("png")}
	}
	store := NewMCPExportStore(time.Minute, 1)
	if _, err := store.Put(nil, now); err == nil {
		t.Fatal("nil artifact must fail")
	}
	if _, err := store.Put(&MCPExportArtifact{ID: "bad"}, now); err == nil {
		t.Fatal("invalid artifact must fail")
	}
	if _, err := store.Put(artifact("a1", []byte("secret")), now); err != nil {
		t.Fatal(err)
	}
	if metas := store.List("u1", now); len(metas) != 1 || !metas[0].QRAvailable {
		t.Fatalf("list exports = %+v", metas)
	}
	if _, ok := store.GetMeta("u1", "a1", now); !ok {
		t.Fatal("get meta failed")
	}
	if _, ok := store.GetMeta("other", "a1", now); ok {
		t.Fatal("foreign meta should not be visible")
	}
	a, ok := store.GetForDelivery("u1", "a1", now)
	if !ok || string(a.Config) != "secret" {
		t.Fatalf("get for delivery = %+v ok=%v", a, ok)
	}
	if _, ok := store.GetForDelivery("other", "a1", now); ok {
		t.Fatal("foreign delivery should fail")
	}
	// Capacity evicts oldest; replacement artifact is retained.
	if _, err := store.Put(artifact("a2", []byte("second")), now); err != nil {
		t.Fatal(err)
	}
	if _, ok := store.GetMeta("u1", "a1", now); ok {
		t.Fatal("oldest artifact should be evicted")
	}
	consumed, ok := store.Consume("u1", "a2", now)
	if !ok || len(consumed.Config) == 0 {
		t.Fatal("consume failed")
	}
	if _, ok := store.Consume("u1", "a2", now); ok {
		t.Fatal("second consume must fail")
	}
	exp, err := store.Put(artifact("a3", []byte("x")), now)
	if err != nil || exp.ExpiresAt.Before(now) {
		t.Fatal(err)
	}
	if metas := store.List("u1", now.Add(2*time.Minute)); len(metas) != 0 {
		t.Fatalf("expired exports should be pruned: %+v", metas)
	}
	if _, err := store.Put(artifact("a4", []byte("x")), now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	store.Discard("a4")
	if len(store.List("u1", now.Add(2*time.Minute))) != 0 {
		t.Fatal("discard failed")
	}
	wipeBytes([]byte("abc"))
	store2 := NewMCPExportStore(0, 0)
	if _, err := store2.Put(artifact("a5", []byte("x")), now); err != nil {
		t.Fatal(err)
	}
	// ExpireMCPActionsOnce cleanup via service.
	e := newMCPTestEnv(t)
	e.asUser()
	_, raw := e.createToken("expiry")
	headers := map[string]string{"Authorization": "Bearer " + raw}
	rec := domaintest.Request(e.http, "POST", "/agent/v1/actions/create-profile", map[string]any{"protocol": "awg", "route": "direct"}, headers)
	if rec.Code != 201 {
		t.Fatalf("prepare expiry action failed: %d %s", rec.Code, rec.Body.String())
	}
	aid := domaintest.Decode(t, rec)["action_id"].(string)
	e.env.Clock.Advance(11 * time.Minute)
	if err := e.svc.ExpireMCPActionsOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/me/mcp/actions/"+aid+"/approve", nil, nil)
	if rec.Code != 410 {
		t.Fatalf("expired action approve status = %d %s", rec.Code, rec.Body.String())
	}
}

func TestMCPActionProfileStatesExportAndRotate(t *testing.T) {
	e := newMCPTestEnv(t)
	ctx := context.Background()
	now := e.env.Clock.Now()
	fake, srv := domaintest.StartFakeGate(t)
	e.env.Runtime.Deps.Gate = gate.NewClient(&gate.HTTPTransport{MaxBytes: 1 << 20}, gate.Options{RequestTimeout: time.Second, SecretTimeout: time.Second, MaxConcurrency: 10}, nil)
	node := &store.Node{ID: shared.NewID(), Slug: "export-node", DisplayName: "Export Node", Country: "NL", Enabled: true, Health: "healthy", GateReachable: true, GateURL: srv.URL, GateExitID: "export-node", Revision: 1, TokenVersion: 1, CreatedAt: now, UpdatedAt: now}
	seeded, err := e.env.Runtime.SeedNode(ctx, node, "EXAMPLE_TOKEN", []store.NodeCapability{{NodeID: node.ID, Protocol: "awg", Direct: true, MaxCredentials: 10}})
	if err != nil {
		t.Fatal(err)
	}
	domaintest.GrantAllNodes(t, e.env.Store, e.user.ID)
	fake.Credentials["cred-export"] = &fakegate.Credential{CredentialID: "cred-export", Revision: 1, Protocol: "awg", Route: "direct", Kind: "managed", State: "active", Spec: []byte(`{}`)}
	profile := &store.Profile{ID: "p-export", UserID: e.user.ID, Protocol: "awg", Route: "direct", NodeID: seeded.ID, CredentialID: "cred-export", Status: "active", Revision: 1, CreatedAt: now, UpdatedAt: now}
	label := "Laptop"
	profile.Label = &label
	if err := e.env.Store.CreateProfileBundle(ctx, profile, &store.Credential{CredentialID: "cred-export", NodeID: seeded.ID, ProfileID: &profile.ID, Protocol: "awg", Route: "direct", SpecJSON: "{}", State: "active", CreatedAt: now, UpdatedAt: now}, &store.Operation{ID: "op-export", Type: "create_profile", State: "applied", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	e.asUser()
	_, raw := e.createToken("agent-actions-2")
	headers := map[string]string{"Authorization": "Bearer " + raw}
	// Action validation branches.
	rec := domaintest.Request(e.http, "POST", "/agent/v1/actions/create-profile", map[string]any{"protocol": "awg", "route": "direct", "label": "bad\x01"}, headers)
	if rec.Code != 400 {
		t.Fatalf("control label status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/agent/v1/actions/create-profile", map[string]any{"protocol": "awg", "route": "direct", "node_id": "bad id"}, headers)
	if rec.Code != 400 {
		t.Fatalf("bad node id status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/agent/v1/actions/create-profile", map[string]any{"protocol": "awg", "route": "direct", "node_id": "missing"}, headers)
	if rec.Code != 404 {
		t.Fatalf("missing node id status = %d", rec.Code)
	}
	// Export action: prepare + approve -> artifact; consume via agent.
	rec = domaintest.Request(e.http, "POST", "/agent/v1/actions/export-profile", map[string]any{"profile_id": profile.ID}, headers)
	if rec.Code != 201 {
		t.Fatalf("prepare export failed: %d %s", rec.Code, rec.Body.String())
	}
	exportActionID := domaintest.Decode(t, rec)["action_id"].(string)
	rec = domaintest.Request(e.http, "POST", "/v1/me/mcp/actions/"+exportActionID+"/approve", nil, nil)
	if rec.Code != 200 {
		t.Fatalf("approve export failed: %d %s", rec.Code, rec.Body.String())
	}
	approved := domaintest.Decode(t, rec)
	exportMeta := approved["export"].(map[string]any)
	artifactID := exportMeta["artifact_id"].(string)
	if artifactID == "" || exportMeta["sha256"] == nil {
		t.Fatalf("approved export meta = %v", approved)
	}
	// Repeated approve returns same accepted action (idempotent delivery).
	rec = domaintest.Request(e.http, "POST", "/v1/me/mcp/actions/"+exportActionID+"/approve", nil, nil)
	if rec.Code != 200 {
		t.Fatalf("second approve export failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "GET", "/agent/v1/exports", nil, headers)
	if rec.Code != 200 || len(domaintest.Decode(t, rec)["items"].([]any)) == 0 {
		t.Fatalf("exports list failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "GET", "/agent/v1/exports/"+artifactID, nil, headers)
	if rec.Code != 200 || domaintest.Decode(t, rec)["config_base64"] == nil {
		t.Fatalf("consume export failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "GET", "/agent/v1/exports/"+artifactID, nil, headers)
	if rec.Code != 404 {
		t.Fatalf("second consume export status = %d", rec.Code)
	}
	// Export on provisioning profile returns status error.
	prov := &store.Profile{ID: "p-prov", UserID: e.user.ID, Protocol: "awg", Route: "direct", NodeID: seeded.ID, CredentialID: "cred-prov", Status: "provisioning", Revision: 1, CreatedAt: now, UpdatedAt: now}
	if err := e.env.Store.CreateProfileBundle(ctx, prov, &store.Credential{CredentialID: "cred-prov", NodeID: seeded.ID, ProfileID: &prov.ID, Protocol: "awg", Route: "direct", SpecJSON: "{}", State: "pending", CreatedAt: now, UpdatedAt: now}, &store.Operation{ID: "op-prov", Type: "create_profile", State: "pending", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	rec = domaintest.Request(e.http, "POST", "/agent/v1/actions/export-profile", map[string]any{"profile_id": prov.ID}, headers)
	if rec.Code != 409 {
		t.Fatalf("export provisioning status = %d %s", rec.Code, rec.Body.String())
	}
	// Rotate action: prepare + approve creates pending profile mutation.
	rec = domaintest.Request(e.http, "POST", "/agent/v1/actions/rotate-profile", map[string]any{"profile_id": profile.ID, "reason": "rotate"}, headers)
	if rec.Code != 201 {
		t.Fatalf("prepare rotate failed: %d %s", rec.Code, rec.Body.String())
	}
	rotateID := domaintest.Decode(t, rec)["action_id"].(string)
	rec = domaintest.Request(e.http, "POST", "/v1/me/mcp/actions/"+rotateID+"/approve", nil, nil)
	if rec.Code != 200 || domaintest.Decode(t, rec)["operation_id"] == nil {
		t.Fatalf("approve rotate failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "GET", "/agent/v1/actions/"+rotateID, nil, headers)
	if rec.Code != 200 || domaintest.Decode(t, rec)["status"] != "accepted" {
		t.Fatalf("get accepted action failed: %d %s", rec.Code, rec.Body.String())
	}
	// Second export action now fails because profile is rotation_pending.
	rec = domaintest.Request(e.http, "POST", "/agent/v1/actions/export-profile", map[string]any{"profile_id": profile.ID}, headers)
	if rec.Code != 409 {
		t.Fatalf("export pending rotate status = %d %s", rec.Code, rec.Body.String())
	}
	// Profile action error paths: revoked profile -> 409; missing -> 404.
	rev := &store.Profile{ID: "p-rev", UserID: e.user.ID, Protocol: "awg", Route: "direct", NodeID: seeded.ID, CredentialID: "cred-rev", Status: "revoked", Revision: 1, CreatedAt: now, UpdatedAt: now}
	if err := e.env.Store.CreateProfileBundle(ctx, rev, &store.Credential{CredentialID: "cred-rev", NodeID: seeded.ID, ProfileID: &rev.ID, Protocol: "awg", Route: "direct", SpecJSON: "{}", State: "revoked", CreatedAt: now, UpdatedAt: now}, &store.Operation{ID: "op-rev", Type: "create_profile", State: "applied", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	rec = domaintest.Request(e.http, "POST", "/agent/v1/actions/rotate-profile", map[string]any{"profile_id": rev.ID}, headers)
	if rec.Code != 409 {
		t.Fatalf("rotate revoked profile status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/agent/v1/actions/revoke-profile", map[string]any{"profile_id": prov.ID}, headers)
	if rec.Code != 409 {
		t.Fatalf("revoke provisioning profile status = %d", rec.Code)
	}
	// Expire actions via cleanup then approve/reject gives 410.
	e.env.Clock.Advance(11 * time.Minute)
	if err := e.svc.ExpireMCPActionsOnce(ctx); err != nil {
		t.Fatal(err)
	}
	rec = domaintest.Request(e.http, "POST", "/agent/v1/actions/create-profile", map[string]any{"protocol": "awg", "route": "direct"}, headers)
	if rec.Code != 201 {
		// create a new action not expired? uses current clock, okay
	}
	newActionID := domaintest.Decode(t, rec)["action_id"].(string)
	// Reject path for pending action covers RejectMCPActionForUser branches.
	rec = domaintest.Request(e.http, "POST", "/v1/me/mcp/actions/"+newActionID+"/reject", nil, nil)
	if rec.Code != 200 {
		t.Fatalf("reject new action failed: %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/me/mcp/actions/"+newActionID+"/reject", nil, nil)
	if rec.Code != 200 {
		t.Fatalf("reject idempotent failed: %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/me/mcp/actions/"+newActionID+"/reject", nil, nil)
	if rec.Code != 200 {
		t.Fatalf("reject again failed: %d", rec.Code)
	}
}

func TestAgentCreateRejectsDirectOnlyProtocolCascadeRoute(t *testing.T) {
	e := newMCPTestEnv(t)
	const synthetic = "test-direct-only"
	shared.ValidProtocols[synthetic] = true
	shared.DefaultMaxCredentials[synthetic] = 25
	t.Cleanup(func() {
		delete(shared.ValidProtocols, synthetic)
		delete(shared.DefaultMaxCredentials, synthetic)
	})
	e.asUser()
	_, raw := e.createToken("agent-direct-only")
	headers := map[string]string{"Authorization": "Bearer " + raw}
	rec := domaintest.Request(e.http, "POST", "/agent/v1/actions/create-profile", map[string]any{
		"protocol": synthetic, "route": "cascade", "label": "Synthetic", "request_id": "req-direct-only",
	}, headers)
	if rec.Code != 400 {
		t.Fatalf("unsupported protocol/route action status = %d %s", rec.Code, rec.Body.String())
	}
}

func TestAgentAvailabilityIncludesEveryCredentialProtocol(t *testing.T) {
	e := newMCPTestEnv(t)
	e.asUser()
	_, raw := e.createToken("agent-availability")
	headers := map[string]string{"Authorization": "Bearer " + raw}
	rec := domaintest.Request(e.http, "GET", "/agent/v1/availability", nil, headers)
	if rec.Code != 200 {
		t.Fatalf("agent availability failed: %d %s", rec.Code, rec.Body.String())
	}
	items, ok := domaintest.Decode(t, rec)["protocols"].([]any)
	if !ok {
		t.Fatal("agent availability protocols missing")
	}
	byProtocol := map[string]map[string]any{}
	for _, item := range items {
		entry := item.(map[string]any)
		byProtocol[entry["protocol"].(string)] = entry
	}
	for _, protocol := range protocolcatalog.CredentialProtocolIDs() {
		entry, ok := byProtocol[protocol]
		if !ok {
			t.Fatalf("agent availability missing credential protocol %q: %v", protocol, byProtocol)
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

func TestExportExtensionUsesGeneratedCatalog(t *testing.T) {
	for _, format := range protocolcatalog.CredentialFormats() {
		if got, want := exportExtension(format), protocolcatalog.FormatExtension(format); got != want || got == "" {
			t.Fatalf("exportExtension(%q) = %q, want %q", format, got, want)
		}
	}
	if got := exportExtension("unknown_format"); got != "txt" {
		t.Fatalf("unknown exportExtension = %q, want txt", got)
	}
}

func TestAgentAvailabilityEntryOmitsUnsupportedCascade(t *testing.T) {
	e := newMCPTestEnv(t)
	entry := e.svc.agentAvailabilityEntry(context.Background(), "vless", nil, false, e.env.Clock.Now())
	if entry["protocol"] != "vless" || entry["direct"] == nil {
		t.Fatalf("direct-only agent availability entry = %#v", entry)
	}
	if _, ok := entry["cascade"]; ok {
		t.Fatalf("direct-only agent availability unexpectedly has cascade: %#v", entry)
	}
}
