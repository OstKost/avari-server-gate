package admin

import (
	"context"
	"net/http"
	"testing"
	"time"

	"avari-control-plane/internal/domain/profiles"
	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
	"avari-control-plane/internal/testutil/domaintest"
)

type fakeProfiles struct {
	profile *store.Profile
	op      *store.Operation
	err     *httpapi.Error
	calls   int
}

func (f *fakeProfiles) CreateProfileTx(context.Context, store.Store, *store.User, profiles.CreateProfileInput, string, time.Time) (*store.Profile, *store.Operation, *httpapi.Error) {
	f.calls++
	return f.profile, f.op, f.err
}

type adminTestEnv struct {
	t        *testing.T
	env      *domaintest.Env
	guard    *domaintest.FakeGuard
	svc      *Service
	profiles *fakeProfiles
	http     http.Handler
	admin    *store.User
	user     *store.User
}

func newAdminTestEnv(t *testing.T) *adminTestEnv {
	t.Helper()
	env := domaintest.NewEnv(t)
	env.Cfg.TelegramBot.AllowedUserIDs = []int64{1001, 1002}
	admin := env.SeedUser(t, "root", "Password1", "admin", "active", "1001")
	user := env.SeedUser(t, "member", "Password1", "user", "active", "555000111")
	guard := &domaintest.FakeGuard{Auth: &shared.AuthContext{User: admin}}
	fp := &fakeProfiles{}
	svc := New(env.Runtime, guard, fp)
	env.Runtime.Serializer.DiagnosticsSummary = func(context.Context, store.Node) any {
		return map[string]any{"verdict": "unknown", "effective_health": "unknown"}
	}
	router := env.NewRouter(nil)
	svc.Register(router)
	return &adminTestEnv{t: t, env: env, guard: guard, svc: svc, profiles: fp, http: router.Handler(), admin: admin, user: user}
}

func (e *adminTestEnv) pendingRegistration(login string) *store.Registration {
	e.t.Helper()
	now := e.env.Clock.Now()
	u := &store.User{ID: shared.NewID(), Login: login, PasswordHash: "x", Role: "user", Status: "pending_approval", Revision: 1, CreatedAt: now, UpdatedAt: now}
	note := "please"
	reg := &store.Registration{ID: shared.NewID(), UserID: u.ID, Login: login, Note: &note, Status: "pending", SubmittedAt: now, BootstrapStatus: "not_started"}
	if err := e.env.Store.RegisterUser(context.Background(), u, reg); err != nil {
		e.t.Fatal(err)
	}
	return reg
}

func (e *adminTestEnv) addNode(slug string, health string, caps ...store.NodeCapability) *store.Node {
	e.t.Helper()
	now := e.env.Clock.Now()
	n := &store.Node{ID: shared.NewID(), Slug: slug, DisplayName: slug, Country: "NL", IP: "192.0.2.5", Enabled: true, Health: health, GateReachable: health == "healthy", Revision: 1, TokenVersion: 1, CreatedAt: now, UpdatedAt: now}
	for i := range caps {
		caps[i].NodeID = n.ID
	}
	if err := e.env.Store.InsertNode(context.Background(), n, caps); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func TestAdminNotificationsAndPasswordResetCode(t *testing.T) {
	e := newAdminTestEnv(t)
	ctx := context.Background()
	_ = ctx
	now := e.env.Clock.Now()
	// Enqueue with cipher, without recipients, and without cipher for code.
	ok := e.svc.EnqueueAdminNotification(ctx, shared.AdminNotificationInput{
		Kind: shared.AdminNotifRegistrationNew, UserID: e.user.ID, Login: e.user.Login,
		Payload: map[string]any{"note": "x"}, TTL: time.Hour,
	})
	if !ok {
		t.Fatal("enqueue registration notification failed")
	}
	if !e.svc.EnqueueAdminNotification(ctx, shared.AdminNotificationInput{Kind: shared.AdminNotifPasswordResetRequest, UserID: e.user.ID, Login: e.user.Login}) {
		t.Fatal("enqueue default ttl notification failed")
	}
	code, expires, err := e.svc.IssuePasswordResetCode(ctx, e.user, now)
	if err != nil || code == "" || !expires.After(now) {
		t.Fatalf("IssuePasswordResetCode = %q %v %v", code, expires, err)
	}
	if ok := e.svc.EnqueueAdminNotification(ctx, shared.AdminNotificationInput{Kind: shared.AdminNotifPasswordResetOTP, UserID: e.user.ID, Login: e.user.Login, Code: code}); !ok {
		t.Fatal("enqueue encrypted code failed")
	}
	// Missing recipients branch.
	e.env.Cfg.TelegramBot.AllowedUserIDs = nil
	if e.svc.EnqueueAdminNotification(ctx, shared.AdminNotificationInput{Kind: "x"}) {
		t.Fatal("no recipients should return false")
	}
	// Missing cipher branch.
	e.env.Cfg.TelegramBot.AllowedUserIDs = []int64{1001}
	e.env.Runtime.Deps.Cipher = nil
	if e.svc.EnqueueAdminNotification(ctx, shared.AdminNotificationInput{Kind: "x", Code: "secret"}) {
		t.Fatal("missing cipher must return false")
	}
	e.env.Runtime.Deps.Cipher = e.env.Cipher
	// Old code invalidated on second issue.
	code2, _, err := e.svc.IssuePasswordResetCode(ctx, e.user, now.Add(time.Second))
	if err != nil || code2 == code {
		t.Fatalf("second reset code should differ: %q %q %v", code, code2, err)
	}
}

func TestAdminRegistrationsAndBootstrap(t *testing.T) {
	e := newAdminTestEnv(t)
	ctx := context.Background()
	_ = ctx
	reg := e.pendingRegistration("pending_one")
	reg2 := e.pendingRegistration("pending_two")
	nowGroups := e.env.Clock.Now()
	if err := e.env.Store.CreateAccessGroup(ctx, &store.AccessGroup{ID: "grp-test-approve", Name: "Test approval", Revision: 1, CreatedAt: nowGroups, UpdatedAt: nowGroups}); err != nil {
		t.Fatal(err)
	}

	// Non-admin forbidden and filters.
	e.guard.Auth.User = e.user
	if rec := domaintest.Request(e.http, "GET", "/v1/admin/registrations", nil, nil); rec.Code != 403 {
		t.Fatalf("non-admin registrations status = %d", rec.Code)
	}
	e.guard.Auth.User = e.admin
	rec := domaintest.Request(e.http, "GET", "/v1/admin/registrations?status=bad", nil, nil)
	if rec.Code != 400 {
		t.Fatalf("bad status filter = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "GET", "/v1/admin/registrations?status=pending&q=pending", nil, nil)
	if rec.Code != 200 || len(domaintest.Decode(t, rec)["items"].([]any)) == 0 {
		t.Fatalf("list registrations failed: %d %s", rec.Code, rec.Body.String())
	}
	// Approve with no eligible node -> awaiting_node (fake not needed).
	rec = domaintest.Request(e.http, "POST", "/v1/admin/registrations/"+reg.ID+"/approve", map[string]any{"confirm": false, "note": "ok", "group_ids": []string{"grp-test-approve"}}, map[string]string{"Idempotency-Key": "approve-key-1"})
	if rec.Code != 403 {
		t.Fatalf("approve without step-up status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/admin/registrations/"+reg.ID+"/approve", map[string]any{"confirm": true, "note": "ok", "group_ids": []string{"grp-test-approve"}}, map[string]string{"Idempotency-Key": "approve-key-2"})
	if rec.Code != 202 || domaintest.Decode(t, rec)["bootstrap"].(map[string]any)["status"] != "awaiting_node" {
		t.Fatalf("approve awaiting node failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/admin/registrations/"+reg.ID+"/approve", map[string]any{"confirm": true, "note": "ok", "group_ids": []string{"grp-test-approve"}}, map[string]string{"Idempotency-Key": "approve-key-3"})
	if rec.Code != 409 {
		t.Fatalf("approve already decided status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/admin/registrations/missing/approve", map[string]any{"confirm": true, "group_ids": []string{"grp-test-approve"}}, map[string]string{"Idempotency-Key": "approve-key-4"})
	if rec.Code != 404 {
		t.Fatalf("approve missing status = %d", rec.Code)
	}
	// Approval with node and profile creator success -> provisioning.
	approveNode := e.addNode("awg-direct", "healthy", store.NodeCapability{Protocol: "awg", Direct: true, MaxCredentials: 10})
	if err := e.env.Store.ReplaceAccessGroupNodes(ctx, "grp-test-approve", []string{approveNode.ID}, e.env.Clock.Now()); err != nil {
		t.Fatal(err)
	}
	p := &store.Profile{ID: "boot-profile", UserID: reg2.UserID, Protocol: "awg", Route: "direct", Status: "provisioning", Revision: 1, CreatedAt: e.env.Clock.Now(), UpdatedAt: e.env.Clock.Now()}
	e.profiles.profile = p
	e.profiles.op = &store.Operation{ID: "boot-op", Type: "create_profile", State: "pending", CreatedAt: e.env.Clock.Now(), UpdatedAt: e.env.Clock.Now()}
	rec = domaintest.Request(e.http, "POST", "/v1/admin/registrations/"+reg2.ID+"/approve", map[string]any{"confirm": true, "group_ids": []string{"grp-test-approve"}}, map[string]string{"Idempotency-Key": "approve-key-5"})
	if rec.Code != 202 || e.profiles.calls != 1 {
		t.Fatalf("approve with profile failed: %d %s calls=%d", rec.Code, rec.Body.String(), e.profiles.calls)
	}
	// Bootstrap already existing returns 200.
	rec = domaintest.Request(e.http, "POST", "/v1/admin/registrations/"+reg2.ID+"/bootstrap", map[string]any{"confirm": true, "reason": "retry"}, map[string]string{"Idempotency-Key": "bootstrap-key-1"})
	if rec.Code != 200 {
		t.Fatalf("bootstrap existing status = %d %s", rec.Code, rec.Body.String())
	}
	// Bootstrap pending/not approved fails.
	reg3 := e.pendingRegistration("pending_three")
	rec = domaintest.Request(e.http, "POST", "/v1/admin/registrations/"+reg3.ID+"/bootstrap", map[string]any{"confirm": true, "reason": "retry"}, map[string]string{"Idempotency-Key": "bootstrap-key-2"})
	if rec.Code != 409 {
		t.Fatalf("bootstrap unapproved status = %d", rec.Code)
	}
	// Reject validations and success.
	rec = domaintest.Request(e.http, "POST", "/v1/admin/registrations/"+reg3.ID+"/reject", map[string]any{"confirm": true, "reason": ""}, map[string]string{"Idempotency-Key": "reject-key-1"})
	if rec.Code != 400 {
		t.Fatalf("reject empty reason status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/admin/registrations/"+reg3.ID+"/reject", map[string]any{"confirm": true, "reason": "bad"}, map[string]string{"Idempotency-Key": "reject-key-2"})
	if rec.Code != 200 || domaintest.Decode(t, rec)["status"] != "rejected" {
		t.Fatalf("reject failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/admin/registrations/"+reg3.ID+"/reject", map[string]any{"confirm": true, "reason": "bad"}, map[string]string{"Idempotency-Key": "reject-key-3"})
	if rec.Code != 409 {
		t.Fatalf("reject already decided status = %d", rec.Code)
	}
}

func TestAdminUsersAndSessions(t *testing.T) {
	e := newAdminTestEnv(t)
	ctx := context.Background()
	_ = ctx
	rec := domaintest.Request(e.http, "GET", "/v1/admin/users?role=bad", nil, nil)
	if rec.Code != 400 {
		t.Fatalf("bad role filter = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "GET", "/v1/admin/users?role=user&status=active&q=member", nil, nil)
	if rec.Code != 200 || len(domaintest.Decode(t, rec)["items"].([]any)) == 0 {
		t.Fatalf("list users failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "GET", "/v1/admin/users/"+e.user.ID, nil, nil)
	if rec.Code != 200 || domaintest.Decode(t, rec)["login"] != "member" {
		t.Fatalf("get user failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "GET", "/v1/admin/users/missing", nil, nil)
	if rec.Code != 404 {
		t.Fatalf("missing user status = %d", rec.Code)
	}
	// Update validations.
	rec = domaintest.Request(e.http, "PATCH", "/v1/admin/users/"+e.user.ID, map[string]any{"confirm": true, "expected_revision": 1, "role": "bad"}, map[string]string{"Idempotency-Key": "user-upd-1"})
	if rec.Code != 400 {
		t.Fatalf("bad role update status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "PATCH", "/v1/admin/users/"+e.user.ID, map[string]any{"confirm": true, "expected_revision": 1, "status": "bad"}, map[string]string{"Idempotency-Key": "user-upd-2"})
	if rec.Code != 400 {
		t.Fatalf("bad status update status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "PATCH", "/v1/admin/users/"+e.user.ID, map[string]any{"confirm": true, "expected_revision": 1, "billing_role": "bad"}, map[string]string{"Idempotency-Key": "user-upd-3"})
	if rec.Code != 400 {
		t.Fatalf("bad billing role status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "PATCH", "/v1/admin/users/"+e.user.ID, map[string]any{"confirm": true, "expected_revision": 1, "quota_override": map[string]any{"max_active_profiles": 0}}, map[string]string{"Idempotency-Key": "user-upd-4"})
	if rec.Code != 400 {
		t.Fatalf("bad quota status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "PATCH", "/v1/admin/users/"+e.user.ID, map[string]any{"confirm": true, "expected_revision": 99, "role": "admin"}, map[string]string{"Idempotency-Key": "user-upd-5"})
	if rec.Code != 409 {
		t.Fatalf("revision conflict status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "PATCH", "/v1/admin/users/"+e.user.ID, map[string]any{
		"confirm": true, "expected_revision": 1, "role": "user", "billing_role": "premium", "status": "active",
		"quota_override": map[string]any{"max_active_profiles": 5, "max_per_protocol": 3},
	}, map[string]string{"Idempotency-Key": "user-upd-6"})
	if rec.Code != 200 || domaintest.Decode(t, rec)["billing_role"] != "premium" {
		t.Fatalf("update user failed: %d %s", rec.Code, rec.Body.String())
	}
	// Reset code requires idempotency key and returns no-store plaintext once.
	rec = domaintest.Request(e.http, "POST", "/v1/admin/users/"+e.user.ID+"/reset-code", map[string]any{"confirm": true, "reason": "help"}, nil)
	if rec.Code != 400 {
		t.Fatalf("reset code missing idempotency status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/admin/users/"+e.user.ID+"/reset-code", map[string]any{"confirm": true, "reason": "help"}, map[string]string{"Idempotency-Key": "reset-key-1"})
	if rec.Code != 201 || domaintest.Decode(t, rec)["code"] == nil {
		t.Fatalf("reset code failed: %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("reset code must be no-store")
	}
	rec = domaintest.Request(e.http, "POST", "/v1/admin/users/missing/reset-code", map[string]any{"confirm": true, "reason": "help"}, map[string]string{"Idempotency-Key": "reset-key-2"})
	if rec.Code != 404 {
		t.Fatalf("reset missing user status = %d", rec.Code)
	}
	// Revoke sessions.
	rec = domaintest.Request(e.http, "POST", "/v1/admin/users/"+e.user.ID+"/revoke-sessions", map[string]any{"confirm": true, "reason": "bye"}, map[string]string{"Idempotency-Key": "revoke-key-1"})
	if rec.Code != 200 {
		t.Fatalf("revoke sessions failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/admin/users/missing/revoke-sessions", map[string]any{"confirm": true}, map[string]string{"Idempotency-Key": "revoke-key-2"})
	if rec.Code != 404 {
		t.Fatalf("revoke missing sessions status = %d", rec.Code)
	}
}

func TestAdminNodesOperationsAuditAndNotificationsFeed(t *testing.T) {
	e := newAdminTestEnv(t)
	ctx := context.Background()
	now := e.env.Clock.Now()
	node := e.addNode("bree", "healthy", store.NodeCapability{Protocol: "awg", Direct: true, MaxCredentials: 10})
	// Forced update user status suspended to test session revocation branch.
	// Node list/get/update/capabilities.
	rec := domaintest.Request(e.http, "GET", "/v1/admin/nodes?q=bree", nil, nil)
	if rec.Code != 200 || len(domaintest.Decode(t, rec)["items"].([]any)) != 1 {
		t.Fatalf("list nodes failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "GET", "/v1/admin/nodes/"+node.ID, nil, nil)
	if rec.Code != 200 || domaintest.Decode(t, rec)["ip"] != "192.0.2.5" {
		t.Fatalf("get node failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "GET", "/v1/admin/nodes/missing", nil, nil)
	if rec.Code != 404 {
		t.Fatalf("missing node status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "PATCH", "/v1/admin/nodes/"+node.ID, map[string]any{"confirm": true, "expected_revision": 1, "display_name": ""}, map[string]string{"Idempotency-Key": "node-upd-1"})
	if rec.Code != 400 {
		t.Fatalf("invalid node display status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "PATCH", "/v1/admin/nodes/"+node.ID, map[string]any{"confirm": true, "expected_revision": 1, "country": "N"}, map[string]string{"Idempotency-Key": "node-upd-2"})
	if rec.Code != 400 {
		t.Fatalf("invalid country status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "PATCH", "/v1/admin/nodes/"+node.ID, map[string]any{"confirm": true, "expected_revision": 1, "gate_exit_id": "BAD EXIT"}, map[string]string{"Idempotency-Key": "node-upd-3"})
	if rec.Code != 400 {
		t.Fatalf("invalid gate exit status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "PATCH", "/v1/admin/nodes/"+node.ID, map[string]any{"confirm": true, "expected_revision": 1, "monthly_cost_lmt": -1}, map[string]string{"Idempotency-Key": "node-upd-4"})
	if rec.Code != 400 {
		t.Fatalf("invalid cost status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "PATCH", "/v1/admin/nodes/"+node.ID, map[string]any{
		"confirm": true, "expected_revision": 1, "display_name": "Bree New", "country": "FI",
		"gate_exit_id": "bree-new", "enabled": true, "admin_only": false, "billing_exclusive": false, "monthly_cost_lmt": 100,
	}, map[string]string{"Idempotency-Key": "node-upd-5"})
	if rec.Code != 200 || domaintest.Decode(t, rec)["display_name"] != "Bree New" {
		t.Fatalf("update node failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "PATCH", "/v1/admin/nodes/"+node.ID, map[string]any{"confirm": true, "expected_revision": 1, "display_name": "Again"}, map[string]string{"Idempotency-Key": "node-upd-6"})
	if rec.Code != 409 {
		t.Fatalf("node revision conflict status = %d", rec.Code)
	}
	// Capabilities.
	rec = domaintest.Request(e.http, "PUT", "/v1/admin/nodes/"+node.ID+"/capabilities", map[string]any{"confirm": true, "expected_revision": 2, "capabilities": []any{}}, map[string]string{"Idempotency-Key": "node-cap-1"})
	if rec.Code != 400 {
		t.Fatalf("empty capabilities status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "PUT", "/v1/admin/nodes/"+node.ID+"/capabilities", map[string]any{"confirm": true, "expected_revision": 2, "capabilities": []any{map[string]any{"protocol": "bad"}}}, map[string]string{"Idempotency-Key": "node-cap-2"})
	if rec.Code != 400 {
		t.Fatalf("bad capabilities status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "PUT", "/v1/admin/nodes/"+node.ID+"/capabilities", map[string]any{"confirm": true, "expected_revision": 2, "capabilities": []any{
		map[string]any{"protocol": "awg", "direct": true, "cascade_entry": true, "split_enabled": true, "max_credentials": 20},
		map[string]any{"protocol": "mieru", "direct": true, "max_credentials": 20},
	}}, map[string]string{"Idempotency-Key": "node-cap-3"})
	if rec.Code != 200 {
		t.Fatalf("put capabilities failed: %d %s", rec.Code, rec.Body.String())
	}
	// Operations & audit.
	if err := e.env.Store.InsertAudit(ctx, &store.AuditEvent{ID: "a1", At: now, Action: "x", TargetType: "user", TargetID: e.user.ID, Result: "success"}); err != nil {
		t.Fatal(err)
	}
	rec = domaintest.Request(e.http, "GET", "/v1/admin/operations?status=bad", nil, nil)
	if rec.Code != 400 {
		t.Fatalf("bad operations filter status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "GET", "/v1/admin/operations?status=pending", nil, nil)
	if rec.Code != 200 {
		t.Fatalf("operations failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "GET", "/v1/admin/audit?from=bad", nil, nil)
	if rec.Code != 400 {
		t.Fatalf("bad audit from status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "GET", "/v1/admin/audit?to=bad", nil, nil)
	if rec.Code != 400 {
		t.Fatalf("bad audit to status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "GET", "/v1/admin/audit?action=x", nil, nil)
	if rec.Code != 200 || len(domaintest.Decode(t, rec)["items"].([]any)) == 0 {
		t.Fatalf("audit failed: %d %s", rec.Code, rec.Body.String())
	}
	// Notification feeds (user and admin).
	e.svc.EnqueueAdminNotification(ctx, shared.AdminNotificationInput{Kind: shared.AdminNotifRegistrationNew, Login: "x"})
	e.guard.Auth.User = e.admin
	rec = domaintest.Request(e.http, "GET", "/v1/admin/notifications", nil, nil)
	if rec.Code != 200 || domaintest.Decode(t, rec)["counters"] == nil {
		t.Fatalf("admin notifications failed: %d %s", rec.Code, rec.Body.String())
	}
	e.guard.Auth.User = e.user
	rec = domaintest.Request(e.http, "GET", "/v1/me/notifications", nil, nil)
	if rec.Code != 200 || domaintest.Decode(t, rec)["items"] == nil {
		t.Fatalf("my notifications failed: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAdminOperationTypeFilters(t *testing.T) {
	e := newAdminTestEnv(t)
	ctx := context.Background()
	now := e.env.Clock.Now()
	for i, typ := range []string{"approve_registration", "gate_bootstrap", "create_profile", "rotate_profile", "revoke_profile", "switch_cascade_exit"} {
		op := &store.Operation{ID: shared.NewID(), Type: typ, State: "pending", CreatedAt: now.Add(time.Duration(i) * time.Second), UpdatedAt: now}
		if err := e.env.Store.CreateOperation(ctx, op); err != nil {
			t.Fatal(err)
		}
	}
	for _, typ := range []string{"approve_registration", "gate_bootstrap", "create_profile", "rotate_profile", "revoke_profile", "switch_cascade_exit"} {
		rec := domaintest.Request(e.http, "GET", "/v1/admin/operations?type="+typ, nil, nil)
		if rec.Code != 200 {
			t.Fatalf("valid operation type %q status = %d %s", typ, rec.Code, rec.Body.String())
		}
		if body := domaintest.Decode(t, rec); len(body["items"].([]any)) != 1 {
			t.Fatalf("type %q returned %v", typ, body["items"])
		}
	}
	rec := domaintest.Request(e.http, "GET", "/v1/admin/operations?type=approve_registration", nil, nil)
	if rec.Code != 200 || len(domaintest.Decode(t, rec)["items"].([]any)) != 1 {
		t.Fatalf("approve_registration filter failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "GET", "/v1/admin/operations?type=gate_bootstrap", nil, nil)
	if rec.Code != 200 || len(domaintest.Decode(t, rec)["items"].([]any)) != 1 {
		t.Fatalf("gate_bootstrap filter failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "GET", "/v1/admin/operations?type=bad_type", nil, nil)
	if rec.Code != 400 {
		t.Fatalf("invalid operation type status = %d", rec.Code)
	}
	// Audit action filter remains exact-match on persisted action strings.
	if err := e.env.Store.InsertAudit(ctx, &store.AuditEvent{ID: shared.NewID(), At: now, Action: "admin.billing.settings_updated", TargetType: "billing", TargetID: "settings", Result: "success"}); err != nil {
		t.Fatal(err)
	}
	rec = domaintest.Request(e.http, "GET", "/v1/admin/audit?action=admin.billing.settings_updated", nil, nil)
	if rec.Code != 200 || len(domaintest.Decode(t, rec)["items"].([]any)) != 1 {
		t.Fatalf("audit action filter failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "GET", "/v1/admin/audit?action=admin.billingcalc.settings_updated", nil, nil)
	if rec.Code != 200 || len(domaintest.Decode(t, rec)["items"].([]any)) != 0 {
		t.Fatalf("drifted audit action filter should be empty: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAccessGroupsCRUDAndApprovalMembership(t *testing.T) {
	e := newAdminTestEnv(t)
	ctx := context.Background()
	node := e.addNode("grp-node", "healthy", store.NodeCapability{Protocol: "awg", Direct: true, MaxCredentials: 10})
	reg := e.pendingRegistration("grouped")

	// Approval requires at least one existing group.
	rec := domaintest.Request(e.http, "POST", "/v1/admin/registrations/"+reg.ID+"/approve", map[string]any{"confirm": true}, map[string]string{"Idempotency-Key": "grp-approve-0"})
	if rec.Code != 400 || domaintest.Decode(t, rec)["error"].(map[string]any)["code"] != "GROUP_REQUIRED" {
		t.Fatalf("approve without group = %d %s", rec.Code, rec.Body.String())
	}

	// Admin-only nodes cannot be assigned to a group.
	adminNode := e.addNode("grp-admin-node", "healthy", store.NodeCapability{Protocol: "awg", Direct: true})
	adminNode.AdminOnly = true
	adminNode.Revision++
	if err := e.env.Store.UpdateNode(ctx, adminNode, 1); err != nil {
		t.Fatal(err)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/admin/groups", map[string]any{"confirm": true, "name": "Bad", "node_ids": []string{adminNode.ID}}, map[string]string{"Idempotency-Key": "grp-create-bad"})
	if rec.Code != 400 || domaintest.Decode(t, rec)["error"].(map[string]any)["code"] != "ADMIN_ONLY_NODE" {
		t.Fatalf("admin-only node in group = %d %s", rec.Code, rec.Body.String())
	}

	// Create, update and assign groups.
	rec = domaintest.Request(e.http, "POST", "/v1/admin/groups", map[string]any{
		"confirm": true, "name": "Команда", "description": "Основной доступ", "node_ids": []string{node.ID}, "user_ids": []string{},
	}, map[string]string{"Idempotency-Key": "grp-create-1"})
	if rec.Code != 201 {
		t.Fatalf("create group = %d %s", rec.Code, rec.Body.String())
	}
	created := domaintest.Decode(t, rec)
	groupID := created["group_id"].(string)
	if created["node_count"].(float64) != 1 || created["revision"].(float64) != 1 {
		t.Fatalf("created group = %#v", created)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/admin/groups", map[string]any{"confirm": true, "name": "команда"}, map[string]string{"Idempotency-Key": "grp-create-dup"})
	if rec.Code != 409 {
		t.Fatalf("duplicate group name = %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "PUT", "/v1/admin/users/"+e.user.ID+"/groups", map[string]any{"confirm": true, "group_ids": []string{groupID}}, map[string]string{"Idempotency-Key": "grp-user-1"})
	if rec.Code != 200 {
		t.Fatalf("assign user group = %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "GET", "/v1/admin/groups", nil, nil)
	if rec.Code != 200 || len(domaintest.Decode(t, rec)["items"].([]any)) != 1 {
		t.Fatalf("list groups = %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "PATCH", "/v1/admin/groups/"+groupID, map[string]any{"confirm": true, "expected_revision": 1, "description": "Обновлено", "user_ids": []string{}}, map[string]string{"Idempotency-Key": "grp-update-1"})
	if rec.Code != 200 || domaintest.Decode(t, rec)["revision"].(float64) != 2 {
		t.Fatalf("update group = %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "PATCH", "/v1/admin/groups/"+groupID, map[string]any{"confirm": true, "expected_revision": 1, "description": "stale"}, map[string]string{"Idempotency-Key": "grp-update-stale"})
	if rec.Code != 409 {
		t.Fatalf("stale group revision = %d %s", rec.Code, rec.Body.String())
	}

	// Approval with group adds membership and provisions on a group node.
	e.profiles.profile = &store.Profile{ID: "grp-profile", UserID: reg.UserID, Protocol: "awg", Route: "direct", Status: "provisioning", Revision: 1, CreatedAt: e.env.Clock.Now(), UpdatedAt: e.env.Clock.Now()}
	e.profiles.op = &store.Operation{ID: "grp-op", Type: "create_profile", State: "pending", CreatedAt: e.env.Clock.Now(), UpdatedAt: e.env.Clock.Now()}
	rec = domaintest.Request(e.http, "POST", "/v1/admin/registrations/"+reg.ID+"/approve", map[string]any{"confirm": true, "group_ids": []string{groupID}}, map[string]string{"Idempotency-Key": "grp-approve-1"})
	if rec.Code != 202 || domaintest.Decode(t, rec)["bootstrap"].(map[string]any)["status"] != "provisioning" {
		t.Fatalf("approve with group = %d %s", rec.Code, rec.Body.String())
	}
	groups, err := e.env.Store.ListAccessGroups(ctx)
	if err != nil || len(groups) != 1 || len(groups[0].UserIDs) != 1 || groups[0].UserIDs[0] != reg.UserID {
		t.Fatalf("approval membership = %+v, %v", groups, err)
	}

	// Delete removes only the group; the user's existing profile remains.
	rec = domaintest.Request(e.http, "DELETE", "/v1/admin/groups/"+groupID, map[string]any{"confirm": true, "expected_revision": 2}, map[string]string{"Idempotency-Key": "grp-delete-1"})
	if rec.Code != 200 {
		t.Fatalf("delete group = %d %s", rec.Code, rec.Body.String())
	}
	ids, err := e.env.Store.ListUserAccessNodeIDs(ctx, reg.UserID)
	if err != nil || len(ids) != 0 {
		t.Fatalf("access after group delete = %v, %v", ids, err)
	}
	// Group deletion is limited to memberships/node links; profiles are not
	// part of the group aggregate and are not revoked.
}
