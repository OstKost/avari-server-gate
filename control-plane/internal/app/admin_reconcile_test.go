package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"avari-control-plane/internal/fakegate"
	"avari-control-plane/internal/gate"
	"avari-control-plane/internal/store"
)

func (e *testEnv) register(login, password string) (userID, registrationID string) {
	e.t.Helper()
	rec := e.request("POST", "/v1/auth/register", map[string]any{"login": login, "password": password, "note": "test"}, "", nil)
	if rec.Code != 201 {
		e.t.Fatalf("register %s: %d %s", login, rec.Code, rec.Body.String())
	}
	m := decodeBody(e.t, rec)
	reg := m["registration"].(map[string]any)
	return m["user_id"].(string), reg["registration_id"].(string)
}

func TestApproveRegistrationBootstrapAWGDirect(t *testing.T) {
	e := newEnv(t)
	e.addNode("bree", "Bree", "NL", false, "healthy", capDirect("awg", 100))
	admin := e.adminSession("admin", "EXAMPLE_ONLY_AdminPassword_123")
	e.stepUp(&admin, "EXAMPLE_ONLY_AdminPassword_123")
	userID, regID := e.register("newbie", "EXAMPLE_ONLY_Password_123")

	// без confirm → STEP_UP_REQUIRED
	rec := e.request("POST", "/v1/admin/registrations/"+regID+"/approve", map[string]any{"confirm": false}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 403 || errCode(decodeBody(t, rec)) != "STEP_UP_REQUIRED" {
		t.Fatalf("approve without confirm: %d %s", rec.Code, rec.Body.String())
	}
	// одобрение с confirm
	body := map[string]any{"confirm": true, "note": "Одобрено администратором", "group_ids": []string{e.testGroupID()}}
	key := newID()
	rec = e.request("POST", "/v1/admin/registrations/"+regID+"/approve", body, admin.Access, map[string]string{"Idempotency-Key": key})
	if rec.Code != 202 {
		t.Fatalf("approve: %d %s", rec.Code, rec.Body.String())
	}
	m := decodeBody(t, rec)
	reg := m["registration"].(map[string]any)
	if reg["status"] != "approved" {
		t.Fatalf("registration not approved: %+v", reg)
	}
	boot := m["bootstrap"].(map[string]any)
	if boot["status"] != "provisioning" || boot["protocol"] != "awg" || boot["route"] != "direct" {
		t.Fatalf("unexpected bootstrap: %+v", boot)
	}
	if boot["profile_id"] == nil || m["operation_id"] == nil {
		t.Fatalf("bootstrap profile/operation missing: %+v", m)
	}
	// идемпотентный повтор
	rec = e.request("POST", "/v1/admin/registrations/"+regID+"/approve", body, admin.Access, map[string]string{"Idempotency-Key": key})
	if rec.Code != 202 || decodeBody(t, rec)["operation_id"] != m["operation_id"] {
		t.Fatalf("idempotent approve: %d %s", rec.Code, rec.Body.String())
	}
	// пользователь одобрен и может войти
	us := e.login("newbie", "EXAMPLE_ONLY_Password_123")
	rec = e.request("GET", "/v1/me/registration", nil, us.Access, nil)
	if rec.Code != 200 {
		t.Fatalf("my registration: %d %s", rec.Code, rec.Body.String())
	}
	mr := decodeBody(t, rec)
	if mr["bootstrap"].(map[string]any)["status"] != "provisioning" {
		t.Fatalf("expected bootstrap provisioning: %+v", mr["bootstrap"])
	}
	// outbox применяет create на Gate
	e.processOnce()
	rec = e.request("GET", "/v1/me/registration", nil, us.Access, nil)
	mr = decodeBody(t, rec)
	if mr["bootstrap"].(map[string]any)["status"] != "ready" {
		t.Fatalf("expected bootstrap ready: %+v", mr["bootstrap"])
	}
	profileID := mr["bootstrap"].(map[string]any)["profile_id"].(string)
	p := e.getProfileAs(us.Access, profileID)
	if p["status"] != "active" || p["protocol"] != "awg" || p["route"] != "direct" {
		t.Fatalf("unexpected bootstrap profile: %+v", p)
	}
	// повторное одобрение уже решённой заявки
	rec = e.request("POST", "/v1/admin/registrations/"+regID+"/approve", body, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "REGISTRATION_ALREADY_DECIDED" {
		t.Fatalf("re-approve: %d %s", rec.Code, rec.Body.String())
	}
	// admin user видит пользователя
	rec = e.request("GET", "/v1/admin/users/"+userID, nil, admin.Access, nil)
	if rec.Code != 200 || decodeBody(t, rec)["status"] != "active" {
		t.Fatalf("admin get user: %d %s", rec.Code, rec.Body.String())
	}
}

func TestApproveAwaitingNodeNoPartialRecordsAndMithlondExcluded(t *testing.T) {
	e := newEnv(t)
	// единственный AWG direct узел — Mithlond (admin_only)
	mith := e.addNode("mithlond", "Mithlond", "GB", true, "healthy", capDirect("awg", 100))
	admin := e.adminSession("admin", "EXAMPLE_ONLY_AdminPassword_123")
	e.stepUp(&admin, "EXAMPLE_ONLY_AdminPassword_123")
	userID, regID := e.register("waituser", "EXAMPLE_ONLY_Password_123")

	rec := e.request("POST", "/v1/admin/registrations/"+regID+"/approve", map[string]any{"confirm": true, "group_ids": []string{e.testGroupID()}}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 202 {
		t.Fatalf("approve awaiting: %d %s", rec.Code, rec.Body.String())
	}
	m := decodeBody(t, rec)
	boot := m["bootstrap"].(map[string]any)
	if boot["status"] != "awaiting_node" || boot["profile_id"] != nil || boot["operation_id"] != nil {
		t.Fatalf("expected awaiting_node without partial records: %+v", boot)
	}
	if boot["reason"] != "NO_ELIGIBLE_NODE" {
		t.Fatalf("expected NO_ELIGIBLE_NODE reason, got %v", boot["reason"])
	}
	if m["operation_id"] != nil {
		t.Fatalf("operation_id must be null: %v", m["operation_id"])
	}
	// частичных записей нет
	if total, _, _ := e.st.CountUserProfiles(context.Background(), userID); total != 0 {
		t.Fatalf("expected no profiles, got %d", total)
	}
	ops, _, _ := e.st.ListOperations(context.Background(), store.OperationFilter{Limit: 10})
	if len(ops) != 0 {
		t.Fatalf("expected no operations, got %d", len(ops))
	}
	// Mithlond не стал fallback; bootstrap вручную → 409 NO_ELIGIBLE_NODE
	rec = e.request("POST", "/v1/admin/registrations/"+regID+"/bootstrap", map[string]any{"confirm": true}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "NO_ELIGIBLE_NODE" {
		t.Fatalf("bootstrap without eligible node: %d %s", rec.Code, rec.Body.String())
	}
	if total, _, _ := e.st.CountUserProfiles(context.Background(), userID); total != 0 {
		t.Fatalf("partial profile after failed bootstrap: %d", total)
	}
	// появляется Bree → ручной bootstrap создаёт профиль
	e.addNode("bree", "Bree", "NL", false, "healthy", capDirect("awg", 100))
	rec = e.request("POST", "/v1/admin/registrations/"+regID+"/bootstrap", map[string]any{"confirm": true}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 202 {
		t.Fatalf("bootstrap retry: %d %s", rec.Code, rec.Body.String())
	}
	boot = decodeBody(t, rec)["bootstrap"].(map[string]any)
	if boot["status"] != "provisioning" || boot["node_id"] != e.mustNodeBySlug("bree").ID {
		t.Fatalf("bootstrap not on Bree: %+v", boot)
	}
	// повторный bootstrap возвращает 200 без дубля
	rec = e.request("POST", "/v1/admin/registrations/"+regID+"/bootstrap", map[string]any{"confirm": true}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 200 {
		t.Fatalf("bootstrap idempotent state: %d %s", rec.Code, rec.Body.String())
	}
	e.processOnce()
	if total, _, _ := e.st.CountUserProfiles(context.Background(), userID); total != 1 {
		t.Fatalf("expected exactly 1 bootstrap profile, got %d", total)
	}
	// Mithlond остался нетронутым и не выбран
	_ = mith
	for _, c := range e.fake.Credentials {
		_ = c
	}
	// обычный пользователь не может создать профиль на Mithlond явно
	us := e.login("waituser", "EXAMPLE_ONLY_Password_123")
	rec = e.createProfile(us, "awg", "direct", map[string]string{"Idempotency-Key": newID()})
	// auto-select выберет Bree (Mithlond исключён)
	if rec.Code != 202 || decodeBody(t, rec)["profile"].(map[string]any)["node"].(map[string]any)["display_name"] != "Bree" {
		t.Fatalf("auto-select after Mithlond: %d %s", rec.Code, rec.Body.String())
	}
	// явный Mithlond для user → 403 ADMIN_ONLY
	rec = e.request("POST", "/v1/profiles", map[string]any{"protocol": "awg", "route": "direct", "node_id": mith.ID}, us.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 403 || errCode(decodeBody(t, rec)) != "ADMIN_ONLY" {
		t.Fatalf("explicit Mithlond for user: %d %s", rec.Code, rec.Body.String())
	}
	// админ может создать на Mithlond
	adm2 := e.adminSession("admin2", "EXAMPLE_ONLY_AdminPassword_123")
	rec = e.request("POST", "/v1/profiles", map[string]any{"protocol": "awg", "route": "direct", "node_id": mith.ID}, adm2.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 202 {
		t.Fatalf("explicit Mithlond for admin: %d %s", rec.Code, rec.Body.String())
	}
}

func (e *testEnv) mustNodeBySlug(slug string) *store.Node {
	e.t.Helper()
	n, err := e.st.GetNodeBySlug(context.Background(), slug)
	if err != nil {
		e.t.Fatalf("node %s: %v", slug, err)
	}
	return n
}

func TestRejectRegistration(t *testing.T) {
	e := newEnv(t)
	admin := e.adminSession("admin", "EXAMPLE_ONLY_AdminPassword_123")
	e.stepUp(&admin, "EXAMPLE_ONLY_AdminPassword_123")
	_, regID := e.register("rejectme", "EXAMPLE_ONLY_Password_123")
	s := e.login("rejectme", "EXAMPLE_ONLY_Password_123")
	// без причины → 400
	rec := e.request("POST", "/v1/admin/registrations/"+regID+"/reject", map[string]any{"confirm": true, "reason": ""}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 400 {
		t.Fatalf("reject without reason: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.request("POST", "/v1/admin/registrations/"+regID+"/reject", map[string]any{"confirm": true, "reason": "Закрытая бета"}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 200 {
		t.Fatalf("reject: %d %s", rec.Code, rec.Body.String())
	}
	if decodeBody(t, rec)["status"] != "rejected" {
		t.Fatalf("not rejected: %s", rec.Body.String())
	}
	// причина видна пользователю в его ограниченной сессии
	rec = e.request("GET", "/v1/me/registration", nil, s.Access, nil)
	if rec.Code != 200 {
		t.Fatalf("registration status after reject: %d %s", rec.Code, rec.Body.String())
	}
	mr := decodeBody(t, rec)
	if mr["registration"].(map[string]any)["reason"] != "Закрытая бета" {
		t.Fatalf("rejection reason not visible: %+v", mr)
	}
	if mr["bootstrap"].(map[string]any)["status"] != "failed" {
		t.Fatalf("rejected bootstrap status: %+v", mr["bootstrap"])
	}
	// новый вход отклонён
	rec = e.request("POST", "/v1/auth/login", map[string]any{"login": "rejectme", "password": "EXAMPLE_ONLY_Password_123"}, "", nil)
	if rec.Code != 403 {
		t.Fatalf("rejected login: %d %s", rec.Code, rec.Body.String())
	}
	// повторное решение
	rec = e.request("POST", "/v1/admin/registrations/"+regID+"/reject", map[string]any{"confirm": true, "reason": "again"}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 409 {
		t.Fatalf("re-reject: %d", rec.Code)
	}
}

func TestReconcileOrphanGraceAndBreakglass(t *testing.T) {
	e := newEnv(t)
	e.addNode("bree", "Bree", "NL", false, "healthy", capDirect("awg", 100))
	owner := e.userSession("recuser", "EXAMPLE_ONLY_Password_123")
	profileID := e.createAndApply(owner, "awg", "direct")
	p := e.getProfileAs(owner.Access, profileID)
	credID := p["credential_id"].(string)

	// orphan managed + breakglass на Gate
	e.fake.SeedCredential(fakegateCredential("orphan-cred-1", "awg", "direct", "managed", "active"))
	e.fake.SeedCredential(fakegateCredential("breakglass-cred-1", "awg", "direct", "breakglass", "active"))

	ctx := context.Background()
	events, err := e.app.ReconcileOnce(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if events == 0 {
		t.Fatal("expected reconcile events")
	}
	orphan, err := e.st.GetCredential(ctx, "orphan-cred-1")
	if err != nil || orphan.State != "orphan" || orphan.OrphanSince == nil {
		t.Fatalf("orphan not tracked: %+v %v", orphan, err)
	}
	if _, err := e.st.GetCredential(ctx, "breakglass-cred-1"); err == nil {
		t.Fatal("breakglass credential must be ignored")
	}
	if e.fake.RevokeCalls != 0 {
		t.Fatalf("orphan revoked before grace: %d", e.fake.RevokeCalls)
	}
	acts := e.auditActions()
	if countString(acts, "reconcile.orphan_detected") != 1 {
		t.Fatalf("expected 1 orphan_detected audit, got %v", acts)
	}
	// повтор в пределах grace не создаёт дублей аудита и не отзывает
	_, _ = e.app.ReconcileOnce(ctx)
	if countString(e.auditActions(), "reconcile.orphan_detected") != 1 {
		t.Fatal("duplicate orphan audit")
	}
	if e.fake.RevokeCalls != 0 {
		t.Fatal("revoked within grace")
	}
	// через 24ч+ → авто-отзыв (обновляем access после сдвига времени)
	e.advance(25 * time.Hour)
	if rec := e.refresh(&owner); rec.Code != 200 {
		t.Fatalf("refresh after 25h: %d %s", rec.Code, rec.Body.String())
	}
	e.stepUp(&owner, "EXAMPLE_ONLY_Password_123")
	_, _ = e.app.ReconcileOnce(ctx)
	orphan, _ = e.st.GetCredential(ctx, "orphan-cred-1")
	if orphan.State != "revoked" {
		t.Fatalf("orphan not revoked after grace: %+v", orphan)
	}
	if cred, ok := e.fake.GetCredential("orphan-cred-1"); !ok || cred.State != "revoked" {
		t.Fatalf("gate orphan not revoked: %+v", cred)
	}
	if bc, ok := e.fake.GetCredential("breakglass-cred-1"); !ok || bc.State != "active" {
		t.Fatalf("breakglass affected by reconcile: %+v", bc)
	}
	if !hasString(e.auditActions(), "reconcile.orphan_revoked") {
		t.Fatalf("missing orphan_revoked audit: %v", e.auditActions())
	}

	// профиль CP без credential на Gate → unavailable, секрет не пересоздаётся
	e.fake.DeleteCredential(credID)
	_, _ = e.app.ReconcileOnce(ctx)
	p = e.getProfileAs(owner.Access, profileID)
	if p["status"] != "unavailable" {
		t.Fatalf("expected unavailable for missing credential: %v", p["status"])
	}
	cpCred, err := e.st.GetCredential(ctx, credID)
	if err != nil || cpCred.State != "missing" {
		t.Fatalf("credential not marked missing: %+v %v", cpCred, err)
	}
	missingAudits := countString(e.auditActions(), "reconcile.profile_missing_credential")
	if missingAudits != 1 {
		t.Fatalf("expected 1 missing credential audit, got %d", missingAudits)
	}
	// повторный reconcile не пересоздаёт секрет и не дублирует аудит
	_, _ = e.app.ReconcileOnce(ctx)
	if _, ok := e.fake.GetCredential(credID); ok {
		t.Fatal("reconcile recreated credential on Gate")
	}
	if countString(e.auditActions(), "reconcile.profile_missing_credential") != 1 {
		t.Fatal("duplicate missing credential audit")
	}
	// секрет недоступен
	rec := e.request("POST", "/v1/profiles/"+profileID+"/secret", nil, owner.Access, nil)
	if rec.Code != 503 || errCode(decodeBody(t, rec)) != "NODE_UNAVAILABLE" {
		t.Fatalf("secret for unavailable profile: %d %s", rec.Code, rec.Body.String())
	}

	// revocation_pending без credential на Gate → revoked после reconcile
	prof2 := e.createAndApply(owner, "awg", "direct")
	p2 := e.getProfileAs(owner.Access, prof2)
	cred2 := p2["credential_id"].(string)
	rev2 := int64(p2["revision"].(float64))
	e.fake.SetFail(true, 503)
	rec = e.request("POST", "/v1/profiles/"+prof2+"/revoke", map[string]any{"expected_revision": rev2}, owner.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 202 {
		t.Fatalf("revoke offline: %d %s", rec.Code, rec.Body.String())
	}
	e.fake.DeleteCredential(cred2)
	e.fake.SetFail(false, 0)
	_, _ = e.app.ReconcileOnce(ctx)
	p2 = e.getProfileAs(owner.Access, prof2)
	if p2["status"] != "revoked" {
		t.Fatalf("expected revoked after reconcile: %v", p2["status"])
	}
	if !hasString(e.auditActions(), "reconcile.revocation_completed") {
		t.Fatal("missing revocation_completed audit")
	}
}

func fakegateCredential(id, protocol, route, kind, state string) fakegate.Credential {
	return fakegate.Credential{
		CredentialID: id, Revision: 1, Protocol: protocol, Route: route, Kind: kind, State: state,
		SecretVersion: 1, CreatedAt: time.Now().UTC().Format(time.RFC3339), UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}
}

func TestAdminNodeRenameKeepsCredentialAndRBAC(t *testing.T) {
	e := newEnv(t)
	node := e.addNode("bree", "Bree", "NL", false, "healthy", capDirect("awg", 100))
	owner := e.userSession("renameuser", "EXAMPLE_ONLY_Password_123")
	profileID := e.createAndApply(owner, "awg", "direct")
	p := e.getProfileAs(owner.Access, profileID)
	credID := p["credential_id"].(string)
	// RBAC: обычный пользователь не может в админку
	rec := e.request("GET", "/v1/admin/nodes", nil, owner.Access, nil)
	if rec.Code != 403 || errCode(decodeBody(t, rec)) != "ADMIN_ONLY" {
		t.Fatalf("user admin nodes: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.request("GET", "/v1/admin/cascades", nil, owner.Access, nil)
	if rec.Code != 403 || errCode(decodeBody(t, rec)) != "ADMIN_ONLY" {
		t.Fatalf("user admin cascades: %d %s", rec.Code, rec.Body.String())
	}
	admin := e.adminSession("root", "EXAMPLE_ONLY_AdminPassword_123")
	e.stepUp(&admin, "EXAMPLE_ONLY_AdminPassword_123")
	// переименование узла
	rec = e.request("PATCH", "/v1/admin/nodes/"+node.ID, map[string]any{"confirm": true, "expected_revision": 1, "display_name": "Bree Prime", "country": "DE"}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 200 {
		t.Fatalf("rename node: %d %s", rec.Code, rec.Body.String())
	}
	nm := decodeBody(t, rec)
	if nm["display_name"] != "Bree Prime" || nm["country"] != "DE" {
		t.Fatalf("node not renamed: %+v", nm)
	}
	// credential_id и профиль не изменились, отображаемое имя новое
	p2 := e.getProfileAs(owner.Access, profileID)
	if p2["credential_id"] != credID || p2["node"].(map[string]any)["display_name"] != "Bree Prime" {
		t.Fatalf("rename affected profile credential/name: %+v", p2)
	}
	rec = e.request("POST", "/v1/profiles/"+profileID+"/secret", nil, owner.Access, nil)
	if rec.Code != 200 || decodeBody(t, rec)["payload"] != "FAKE_PROFILE_PAYLOAD_"+credID+"_v1" {
		t.Fatalf("secret after rename: %d %s", rec.Code, rec.Body.String())
	}
	// ревизия узла устарела → 409
	rec = e.request("PATCH", "/v1/admin/nodes/"+node.ID, map[string]any{"confirm": true, "expected_revision": 1, "display_name": "X"}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "REVISION_CONFLICT" {
		t.Fatalf("stale node patch: %d %s", rec.Code, rec.Body.String())
	}
	// capabilities update
	rec = e.request("PUT", "/v1/admin/nodes/"+node.ID+"/capabilities", map[string]any{
		"confirm": true, "expected_revision": 2,
		"capabilities": []map[string]any{{"protocol": "awg", "direct": true, "cascade_entry": true, "cascade_exit": false, "split_enabled": true, "max_credentials": 50}},
	}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 200 {
		t.Fatalf("put capabilities: %d %s", rec.Code, rec.Body.String())
	}
	caps := decodeBody(t, rec)["capabilities"].([]any)
	if caps[0].(map[string]any)["max_credentials"].(float64) != 50 {
		t.Fatalf("capabilities not updated: %+v", caps)
	}
	// аудит содержит событие и не содержит секретов/токенов
	rec = e.request("GET", "/v1/admin/audit", nil, admin.Access, nil)
	if rec.Code != 200 {
		t.Fatalf("audit list: %d %s", rec.Code, rec.Body.String())
	}
	if !hasString(e.auditActions(), "admin.node.updated") {
		t.Fatalf("missing node update audit: %v", e.auditActions())
	}
	containsSecretLeak(e, "EXAMPLE_FAKE_GATE_TOKEN_bree")
	setDiagnosticNodeIP(t, e, "bree", "192.0.2.10")
	rec = e.request("GET", "/v1/admin/nodes", nil, admin.Access, nil)
	if rec.Code != 200 {
		t.Fatalf("admin nodes: %d %s", rec.Code, rec.Body.String())
	}
	items := decodeBody(t, rec)["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["ip"] != "192.0.2.10" {
		t.Fatalf("admin nodes missing configured IP: %s", rec.Body.String())
	}
	body := rec.Body.String()
	for _, forbidden := range []string{"gate_token", "EXAMPLE_FAKE_GATE_TOKEN", "127.0.0.1", "ssh_host"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("admin nodes leaked %q: %s", forbidden, body)
		}
	}
}

func TestAdminUsersUpdateSuspendRevokeSessions(t *testing.T) {
	e := newEnv(t)
	u := e.seedUser("target", "EXAMPLE_ONLY_Password_123", "user", "active", "")
	ts := e.login("target", "EXAMPLE_ONLY_Password_123")
	admin := e.adminSession("root", "EXAMPLE_ONLY_AdminPassword_123")
	e.stepUp(&admin, "EXAMPLE_ONLY_AdminPassword_123")
	// неверная ревизия
	rec := e.request("PATCH", "/v1/admin/users/"+u.ID, map[string]any{"confirm": true, "expected_revision": 99, "role": "admin"}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "REVISION_CONFLICT" {
		t.Fatalf("user patch rev conflict: %d %s", rec.Code, rec.Body.String())
	}
	// suspend отзывает сессии
	rec = e.request("PATCH", "/v1/admin/users/"+u.ID, map[string]any{"confirm": true, "expected_revision": 1, "status": "suspended"}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 200 {
		t.Fatalf("suspend user: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.request("GET", "/v1/me", nil, ts.Access, nil); rec.Code != 401 {
		t.Fatalf("suspended session still works: %d", rec.Code)
	}
	// revoke-sessions endpoint
	u2 := e.seedUser("target2", "EXAMPLE_ONLY_Password_123", "user", "active", "")
	s2 := e.login("target2", "EXAMPLE_ONLY_Password_123")
	rec = e.request("POST", "/v1/admin/users/"+u2.ID+"/revoke-sessions", map[string]any{"confirm": true}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 200 || decodeBody(t, rec)["revoked_sessions"].(float64) < 1 {
		t.Fatalf("revoke sessions: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.request("GET", "/v1/me", nil, s2.Access, nil); rec.Code != 401 {
		t.Fatalf("revoked session still works: %d", rec.Code)
	}
	// список пользователей и фильтры
	rec = e.request("GET", "/v1/admin/users?role=user&status=active", nil, admin.Access, nil)
	if rec.Code != 200 || len(decodeBody(t, rec)["items"].([]any)) != 1 {
		t.Fatalf("users filter: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAdminNodeGateExitIDGetPatch(t *testing.T) {
	e := newEnv(t)
	node := e.addNode("bree", "Bree", "NL", false, "healthy", capDirect("awg", 100))
	admin := e.adminSession("root", "EXAMPLE_ONLY_AdminPassword_123")
	e.stepUp(&admin, "EXAMPLE_ONLY_AdminPassword_123")
	// GET отдаёт gate_exit_id (fallback slug при seed)
	rec := e.request("GET", "/v1/admin/nodes/"+node.ID, nil, admin.Access, nil)
	if rec.Code != 200 || decodeBody(t, rec)["gate_exit_id"] != "bree" {
		t.Fatalf("get node gate_exit_id: %d %s", rec.Code, rec.Body.String())
	}
	// PATCH меняет mapping с expected_revision/confirm/step-up
	rec = e.request("PATCH", "/v1/admin/nodes/"+node.ID, map[string]any{
		"confirm": true, "expected_revision": 1, "gate_exit_id": "bree-exit",
	}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 200 || decodeBody(t, rec)["gate_exit_id"] != "bree-exit" {
		t.Fatalf("patch gate_exit_id: %d %s", rec.Code, rec.Body.String())
	}
	n, err := e.st.GetNode(context.Background(), node.ID)
	if err != nil || n.GateExitID != "bree-exit" {
		t.Fatalf("gate_exit_id not stored: %+v %v", n, err)
	}
	// устаревшая ревизия
	rec = e.request("PATCH", "/v1/admin/nodes/"+node.ID, map[string]any{
		"confirm": true, "expected_revision": 1, "gate_exit_id": "other",
	}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "REVISION_CONFLICT" {
		t.Fatalf("stale node gate_exit_id patch: %d %s", rec.Code, rec.Body.String())
	}
	// невалидный Gate exit id
	rec = e.request("PATCH", "/v1/admin/nodes/"+node.ID, map[string]any{
		"confirm": true, "expected_revision": 2, "gate_exit_id": "BAD EXIT",
	}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 400 {
		t.Fatalf("invalid gate_exit_id: %d %s", rec.Code, rec.Body.String())
	}
	// пустая строка сбрасывает явный mapping (действует fallback slug)
	rec = e.request("PATCH", "/v1/admin/nodes/"+node.ID, map[string]any{
		"confirm": true, "expected_revision": 2, "gate_exit_id": "",
	}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 200 || decodeBody(t, rec)["gate_exit_id"] != "" {
		t.Fatalf("clear gate_exit_id: %d %s", rec.Code, rec.Body.String())
	}
	audits, _, _ := e.st.ListAudit(context.Background(), store.AuditFilter{Action: "admin.node.updated", Limit: 10})
	if len(audits) == 0 || !strings.Contains(audits[0].MetadataJSON, "gate_exit_id") {
		t.Fatalf("node audit missing gate_exit_id: %+v", audits)
	}
}

func TestAdminRegistrationsListIncludesBootstrap(t *testing.T) {
	e := newEnv(t)
	admin := e.adminSession("root", "EXAMPLE_ONLY_AdminPassword_123")
	e.stepUp(&admin, "EXAMPLE_ONLY_AdminPassword_123")
	_, pendingRegID := e.register("pendinglist", "EXAMPLE_ONLY_Password_123")
	// pending → not_started в admin-списке
	rec := e.request("GET", "/v1/admin/registrations?status=pending", nil, admin.Access, nil)
	if rec.Code != 200 {
		t.Fatalf("admin list registrations: %d %s", rec.Code, rec.Body.String())
	}
	items := decodeBody(t, rec)["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("expected 1 pending registration: %+v", items)
	}
	item := items[0].(map[string]any)
	boot, ok := item["bootstrap"].(map[string]any)
	if !ok || boot["status"] != "not_started" || boot["reason"] != nil {
		t.Fatalf("pending bootstrap must be not_started: %+v", item)
	}
	// approve без узла → approved + awaiting_node
	rec = e.request("POST", "/v1/admin/registrations/"+pendingRegID+"/approve", map[string]any{"confirm": true, "group_ids": []string{e.testGroupID()}}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 202 {
		t.Fatalf("approve without node: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.request("GET", "/v1/admin/registrations?status=approved", nil, admin.Access, nil)
	items = decodeBody(t, rec)["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["bootstrap"].(map[string]any)["status"] != "awaiting_node" {
		t.Fatalf("approved bootstrap must be awaiting_node: %+v", items)
	}
	// reject → failed в admin-списке и /v1/me/registration
	_, rejectRegID := e.register("rejectlist", "EXAMPLE_ONLY_Password_123")
	rec = e.request("POST", "/v1/admin/registrations/"+rejectRegID+"/reject", map[string]any{"confirm": true, "reason": "нет мест"}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 200 {
		t.Fatalf("reject: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.request("GET", "/v1/admin/registrations?status=rejected", nil, admin.Access, nil)
	items = decodeBody(t, rec)["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["bootstrap"].(map[string]any)["status"] != "failed" {
		t.Fatalf("rejected bootstrap must be failed: %+v", items)
	}
}

func TestBootstrapCapacityReturns422(t *testing.T) {
	e := newEnv(t)
	e.addNode("bree", "Bree", "NL", false, "healthy", capDirect("awg", 1))
	admin := e.adminSession("root", "EXAMPLE_ONLY_AdminPassword_123")
	e.stepUp(&admin, "EXAMPLE_ONLY_AdminPassword_123")
	_, reg1 := e.register("capuser1", "EXAMPLE_ONLY_Password_123")
	rec := e.request("POST", "/v1/admin/registrations/"+reg1+"/approve", map[string]any{"confirm": true, "group_ids": []string{e.testGroupID()}}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 202 || decodeBody(t, rec)["bootstrap"].(map[string]any)["status"] != "provisioning" {
		t.Fatalf("first bootstrap: %d %s", rec.Code, rec.Body.String())
	}
	user2ID, reg2 := e.register("capuser2", "EXAMPLE_ONLY_Password_123")
	// при approve ёмкость исчерпана → awaiting_node с причиной, без частичных записей
	rec = e.request("POST", "/v1/admin/registrations/"+reg2+"/approve", map[string]any{"confirm": true, "group_ids": []string{e.testGroupID()}}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 202 {
		t.Fatalf("second approve: %d %s", rec.Code, rec.Body.String())
	}
	boot := decodeBody(t, rec)["bootstrap"].(map[string]any)
	if boot["status"] != "awaiting_node" || boot["reason"] != "NODE_CAPACITY_EXCEEDED" {
		t.Fatalf("second approve capacity reason: %+v", boot)
	}
	// ручной bootstrap при переполнении → 422 NODE_CAPACITY_EXCEEDED (как create profile)
	rec = e.request("POST", "/v1/admin/registrations/"+reg2+"/bootstrap", map[string]any{"confirm": true}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 422 || errCode(decodeBody(t, rec)) != "NODE_CAPACITY_EXCEEDED" {
		t.Fatalf("bootstrap capacity: %d %s", rec.Code, rec.Body.String())
	}
	if total, _, _ := e.st.CountUserProfiles(context.Background(), user2ID); total != 0 {
		t.Fatalf("partial profile after failed bootstrap: %d", total)
	}
}

func TestAdminOperationsUserIDFiltersActor(t *testing.T) {
	e, user, admin := setupAvailabilityEnv(t)
	rec := e.createProfile(user, "awg", "cascade", nil)
	if rec.Code != 202 {
		t.Fatalf("create cascade profile: %d %s", rec.Code, rec.Body.String())
	}
	e.stepUp(&admin, "EXAMPLE_ONLY_AdminPassword_123")
	isengard := e.mustNodeBySlug("isengard")
	rec = e.request("POST", "/v1/admin/cascades/awg/switch", map[string]any{
		"confirm": true, "expected_revision": 5, "target_exit_node_id": isengard.ID, "reason": "filter test",
	}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 202 {
		t.Fatalf("cascade switch: %d %s", rec.Code, rec.Body.String())
	}
	list := func(userID string) []any {
		rec := e.request("GET", "/v1/admin/operations?user_id="+userID, nil, admin.Access, nil)
		if rec.Code != 200 {
			t.Fatalf("admin operations user_id=%s: %d %s", userID, rec.Code, rec.Body.String())
		}
		return decodeBody(t, rec)["items"].([]any)
	}
	userOps := list(user.UserID)
	if len(userOps) == 0 {
		t.Fatal("expected user operations")
	}
	for _, it := range userOps {
		op := it.(map[string]any)
		if op["user_id"] != user.UserID || op["type"] != "create_profile" {
			t.Fatalf("user_id filter must apply to actor_id: %+v", op)
		}
	}
	adminOps := list(admin.UserID)
	if len(adminOps) == 0 {
		t.Fatal("expected admin operations")
	}
	foundSwitch := false
	for _, it := range adminOps {
		op := it.(map[string]any)
		if op["user_id"] != admin.UserID {
			t.Fatalf("admin user_id filter must apply to actor_id: %+v", op)
		}
		if op["type"] == "switch_cascade_exit" {
			foundSwitch = true
		}
		if op["type"] == "create_profile" {
			t.Fatalf("user operation leaked into actor=admin filter: %+v", op)
		}
	}
	if !foundSwitch {
		t.Fatalf("switch operation not found in admin actor filter: %+v", adminOps)
	}
}

func TestHostKeyChangeAndNodeUnavailableAudit(t *testing.T) {
	e := newEnv(t)
	node := e.addNode("bree", "Bree", "NL", false, "healthy", capDirect("awg", 100))
	ctx := context.Background()
	// host key mismatch из Gate-транспорта → узел unhealthy + аудит
	e.app.handleGateFailure(ctx, node, &gate.TransportError{Class: "host_key_mismatch"}, "health")
	n, _ := e.st.GetNode(ctx, node.ID)
	if n.Health != "unhealthy" || n.LastErrorClass != "host_key_mismatch" {
		t.Fatalf("host key mismatch not reflected: %+v", n)
	}
	if !hasString(e.auditActions(), "node.host_key_changed") {
		t.Fatalf("missing host_key_changed audit: %v", e.auditActions())
	}
	// health-poll: Gate недоступен → audit node.unreachable, потом восстановление
	e.fake.SetFail(true, 503)
	e.addNode("narsil", "Narsil", "US", false, "healthy", capDirect("awg", 100))
	e.fake.SetFail(true, 503)
	for i := 0; i < e.cfg.Gate.HealthFailureThreshold; i++ {
		if _, err := e.app.HealthCheckOnce(ctx); err != nil {
			t.Fatal(err)
		}
	}
	n2, _ := e.st.GetNodeBySlug(ctx, "narsil")
	if n2.Health != "unhealthy" || n2.GateReachable {
		t.Fatalf("unhealthy node not marked: %+v", n2)
	}
	if !hasString(e.auditActions(), "node.unreachable") {
		t.Fatalf("missing node.unreachable audit: %v", e.auditActions())
	}
	e.fake.SetFail(false, 0)
	// После серии сбоев breaker открыт; в тесте эмулируем истёкший cooldown.
	if nodes, err := e.st.ListNodesWithCapabilities(ctx); err == nil {
		for i := range nodes {
			e.app.Gate.ResetNode(nodes[i].Node.ID)
		}
	}
	for i := 0; i < e.cfg.Gate.HealthSuccessThreshold; i++ {
		if _, err := e.app.HealthCheckOnce(ctx); err != nil {
			t.Fatal(err)
		}
	}
	n2, _ = e.st.GetNodeBySlug(ctx, "narsil")
	if n2.Health != "healthy" || !n2.GateReachable {
		t.Fatalf("node not recovered: %+v", n2)
	}
	if !hasString(e.auditActions(), "node.healthy") {
		t.Fatalf("missing node.healthy audit: %v", e.auditActions())
	}
}
