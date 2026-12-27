package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"avari-control-plane/internal/store"
)

func TestProfileCreateIdempotencyCapacityAndQuota(t *testing.T) {
	e := newEnv(t)
	e.cfg.Settings.MaxPerProtocol = 10
	e.addNode("bree", "Bree", "NL", false, "healthy", capDirect("awg", 5))
	s := e.userSession("profuser", "EXAMPLE_ONLY_Password_123")
	key := newID()
	headers := map[string]string{"Authorization": "Bearer " + s.Access, "Idempotency-Key": key}
	body := map[string]any{"protocol": "awg", "route": "direct", "label": "Ноутбук"}
	rec := e.request("POST", "/v1/profiles", body, "", headers)
	if rec.Code != 202 {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	m := decodeBody(t, rec)
	profileID := m["profile"].(map[string]any)["profile_id"].(string)
	opID := m["operation_id"].(string)
	if m["profile"].(map[string]any)["status"] != "provisioning" {
		t.Fatalf("expected provisioning: %+v", m)
	}
	if tech := m["profile"].(map[string]any)["technical_name"]; tech != "br-awg-d-lt01" {
		t.Fatalf("expected short technical_name br-awg-d-lt01, got %v", tech)
	}
	// повтор с тем же ключом и телом → тот же результат
	rec = e.request("POST", "/v1/profiles", body, "", headers)
	if rec.Code != 202 {
		t.Fatalf("idempotent repeat: %d %s", rec.Code, rec.Body.String())
	}
	m2 := decodeBody(t, rec)
	if m2["operation_id"] != opID || m2["profile"].(map[string]any)["profile_id"] != profileID {
		t.Fatalf("idempotent repeat returned different result: %+v", m2)
	}
	// тот же ключ, другое тело → 409 IDEMPOTENCY_CONFLICT
	rec = e.request("POST", "/v1/profiles", map[string]any{"protocol": "awg", "route": "direct", "label": "Другое"}, "", headers)
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "IDEMPOTENCY_CONFLICT" {
		t.Fatalf("idempotency conflict: %d %s", rec.Code, rec.Body.String())
	}
	// без Idempotency-Key → 400
	rec = e.request("POST", "/v1/profiles", body, s.Access, nil)
	if rec.Code != 400 {
		t.Fatalf("missing idempotency key: %d %s", rec.Code, rec.Body.String())
	}
	// pending-профиль резервирует слот ёмкости узла (max 5)
	for i := 1; i < 5; i++ {
		rec = e.createProfile(s, "awg", "direct", nil)
		if rec.Code != 202 {
			t.Fatalf("profile %d: %d %s", i, rec.Code, rec.Body.String())
		}
		wantTech := "br-awg-d-pc01"
		if i > 1 {
			wantTech = "br-awg-d-pc0" + string(rune('0'+i))
		}
		if got := decodeBody(t, rec)["profile"].(map[string]any)["technical_name"]; got != wantTech {
			t.Fatalf("profile %d technical_name = %v, want %s", i, got, wantTech)
		}
	}
	// 6-й профиль: ёмкость узла 5 исчерпана (pending уже занимают слоты)
	rec = e.createProfile(s, "awg", "direct", nil)
	if rec.Code != 422 || errCode(decodeBody(t, rec)) != "NODE_CAPACITY_EXCEEDED" {
		t.Fatalf("capacity: %d %s", rec.Code, rec.Body.String())
	}
	// применяем все операции
	e.processOnce()
	// админ видит current_credentials = 5 и порог 80%
	admin := e.adminSession("root", "EXAMPLE_ONLY_AdminPassword_123")
	rec = e.request("GET", "/v1/admin/nodes", nil, admin.Access, nil)
	if rec.Code != 200 {
		t.Fatalf("admin nodes: %d %s", rec.Code, rec.Body.String())
	}
	items := decodeBody(t, rec)["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("expected 1 node, got %d", len(items))
	}
	caps := items[0].(map[string]any)["capabilities"].([]any)
	cap0 := caps[0].(map[string]any)
	if cap0["current_credentials"].(float64) != 5 || cap0["capacity_warning_percent"].(float64) != 80 {
		t.Fatalf("unexpected capability counters: %+v", cap0)
	}
	if _, has := cap0["capacity_warning"]; has {
		t.Fatalf("capacity_warning must be computed by client, not returned: %+v", cap0)
	}
	// секреты не возвращаются в списке
	rec = e.request("GET", "/v1/profiles", nil, s.Access, nil)
	if strings.Contains(rec.Body.String(), "payload") || strings.Contains(rec.Body.String(), "secret") {
		t.Fatal("profile list leaks secret fields")
	}
}

func TestQuotaPerProtocolAndFailedSlotRelease(t *testing.T) {
	e := newEnv(t)
	e.cfg.Settings.MaxPerProtocol = 15
	e.addNode("bree", "Bree", "NL", false, "healthy", capDirect("awg", 500))
	s := e.userSession("quotauser", "EXAMPLE_ONLY_Password_123")
	for i := 0; i < 15; i++ {
		rec := e.createProfile(s, "awg", "direct", nil)
		if rec.Code != 202 {
			t.Fatalf("create %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	// 16-й профиль того же протокола: лимит 15 (pending уже резервируют)
	rec := e.createProfile(s, "awg", "direct", nil)
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "PROFILE_QUOTA_EXCEEDED" {
		t.Fatalf("per-protocol quota: %d %s", rec.Code, rec.Body.String())
	}
	// процессор применяет все 15: все успешны
	for e.processOnce() > 0 {
	}
	// новый env: ошибка создания освобождает pending-слот
	e2 := newEnv(t)
	e2.cfg.Settings.MaxPerProtocol = 15
	e2.addNode("bree", "Bree", "NL", false, "healthy", capDirect("awg", 500))
	u2 := e2.userSession("quotauser2", "EXAMPLE_ONLY_Password_123")
	e2.fake.FailCreatePermanent = true
	for i := 0; i < 15; i++ {
		if rec := e2.createProfile(u2, "awg", "direct", nil); rec.Code != 202 {
			t.Fatalf("e2 create %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	for e2.processOnce() > 0 {
	}
	profiles, _, _ := e2.st.ListProfiles(context.Background(), store.ProfileFilter{UserID: u2.UserID, Status: "failed"})
	if len(profiles) != 15 {
		t.Fatalf("expected 15 failed profiles, got %d", len(profiles))
	}
	// слоты освобождены (failed не занимает квоту) → создание снова доступно
	e2.fake.FailCreatePermanent = false
	rec = e2.createProfile(u2, "awg", "direct", nil)
	if rec.Code != 202 {
		t.Fatalf("create after slot release: %d %s", rec.Code, rec.Body.String())
	}
	if count, _, _ := e2.st.CountUserProfiles(context.Background(), u2.UserID); count != 1 {
		t.Fatalf("expected 1 counted profile after release, got %d", count)
	}
}

func TestQuotaTotalAndAdminOverride(t *testing.T) {
	e := newEnv(t)
	e.cfg.Settings.MaxActiveProfiles = 40
	e.cfg.Settings.MaxPerProtocol = 15
	e.addNode("bree", "Bree", "NL", false, "healthy",
		capDirect("awg", 500), capDirect("hy2", 500), capDirect("mieru", 500))
	u := e.seedUser("fortyuser", "EXAMPLE_ONLY_Password_123", "user", "active", "")
	s := e.login("fortyuser", "EXAMPLE_ONLY_Password_123")
	for _, proto := range []string{"awg", "hy2"} {
		for i := 0; i < 15; i++ {
			if rec := e.createProfile(s, proto, "direct", nil); rec.Code != 202 {
				t.Fatalf("%s %d: %d %s", proto, i, rec.Code, rec.Body.String())
			}
		}
	}
	for i := 0; i < 10; i++ {
		if rec := e.createProfile(s, "mieru", "direct", nil); rec.Code != 202 {
			t.Fatalf("mieru %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	rec := e.createProfile(s, "mieru", "direct", nil)
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "PROFILE_QUOTA_EXCEEDED" {
		t.Fatalf("total quota 40: %d %s", rec.Code, rec.Body.String())
	}
	// admin override #1: user_override расширяет лимит
	admin := e.adminSession("root", "EXAMPLE_ONLY_AdminPassword_123")
	e.stepUp(&admin, "EXAMPLE_ONLY_AdminPassword_123")
	rec = e.request("PATCH", "/v1/admin/users/"+u.ID, map[string]any{
		"confirm": true, "expected_revision": 1,
		"quota_override": map[string]any{"max_active_profiles": 42, "max_per_protocol": 18},
	}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 200 {
		t.Fatalf("quota override patch: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.createProfile(s, "mieru", "direct", nil); rec.Code != 202 {
		t.Fatalf("create after override: %d %s", rec.Code, rec.Body.String())
	}
	// admin override #2: 41-й и 42-й профили разрешены, 43-й — нет
	if rec := e.createProfile(s, "mieru", "direct", nil); rec.Code != 202 {
		t.Fatalf("42nd profile: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.createProfile(s, "mieru", "direct", nil)
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "PROFILE_QUOTA_EXCEEDED" {
		t.Fatalf("43rd profile: %d %s", rec.Code, rec.Body.String())
	}
}

func TestProfileRotateRevokeSecretAndNoLeak(t *testing.T) {
	e := newEnv(t)
	e.addNode("bree", "Bree", "NL", false, "healthy", capDirect("awg", 100))
	owner := e.userSession("owner", "EXAMPLE_ONLY_Password_123")
	other := e.userSession("intruder", "EXAMPLE_ONLY_Password_123")
	profileID := e.createAndApply(owner, "awg", "direct")
	p := e.getProfileAs(owner.Access, profileID)
	if p["status"] != "active" {
		t.Fatalf("expected active after worker: %+v", p)
	}
	node := p["node"].(map[string]any)
	if node["display_name"] != "Bree" || p["country"] != "NL" {
		t.Fatalf("node display mismatch: %+v", p)
	}
	credID := p["credential_id"].(string)
	rev := int64(p["revision"].(float64))
	// IDOR: чужой существующий профиль → 403, несуществующий → 404 PROFILE_NOT_FOUND
	if rec := e.request("GET", "/v1/profiles/"+profileID, nil, other.Access, nil); rec.Code != 403 || errCode(decodeBody(t, rec)) != "FORBIDDEN" {
		t.Fatalf("foreign profile get: %d %s", rec.Code, rec.Body.String())
	}
	missingID := newID()
	if rec := e.request("GET", "/v1/profiles/"+missingID, nil, owner.Access, nil); rec.Code != 404 || errCode(decodeBody(t, rec)) != "PROFILE_NOT_FOUND" {
		t.Fatalf("missing profile get: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.request("POST", "/v1/profiles/"+missingID+"/secret", nil, owner.Access, nil); rec.Code != 404 || errCode(decodeBody(t, rec)) != "PROFILE_NOT_FOUND" {
		t.Fatalf("missing profile secret: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.request("POST", "/v1/profiles/"+missingID+"/rotate", map[string]any{"expected_revision": 1}, owner.Access, map[string]string{"Idempotency-Key": newID()}); rec.Code != 404 || errCode(decodeBody(t, rec)) != "PROFILE_NOT_FOUND" {
		t.Fatalf("missing profile rotate: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.request("POST", "/v1/profiles/"+missingID+"/revoke", map[string]any{"expected_revision": 1}, owner.Access, map[string]string{"Idempotency-Key": newID()}); rec.Code != 404 || errCode(decodeBody(t, rec)) != "PROFILE_NOT_FOUND" {
		t.Fatalf("missing profile revoke: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.request("POST", "/v1/profiles/"+profileID+"/rotate", map[string]any{"expected_revision": rev}, other.Access, map[string]string{"Idempotency-Key": newID()}); rec.Code != 403 || errCode(decodeBody(t, rec)) != "FORBIDDEN" {
		t.Fatalf("foreign profile rotate: %d %s", rec.Code, rec.Body.String())
	}
	// секрет только владельцу, Cache-Control: no-store
	rec := e.request("POST", "/v1/profiles/"+profileID+"/secret", nil, owner.Access, nil)
	if rec.Code != 200 {
		t.Fatalf("secret: %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Pragma") != "no-cache" {
		t.Fatalf("secret headers: %q %q", rec.Header().Get("Cache-Control"), rec.Header().Get("Pragma"))
	}
	sec := decodeBody(t, rec)
	payloadV1 := sec["payload"].(string)
	if !strings.HasPrefix(payloadV1, "FAKE_PROFILE_PAYLOAD_"+credID+"_v1") {
		t.Fatalf("unexpected secret payload: %q", payloadV1)
	}
	if rec := e.request("POST", "/v1/profiles/"+profileID+"/secret", nil, other.Access, nil); rec.Code != 403 {
		t.Fatalf("foreign secret: %d", rec.Code)
	}
	// секрет не попал в логи и в БД CP (credentials.spec/audit metadata)
	containsSecretLeak(e, payloadV1, "EXAMPLE_FAKE_GATE_TOKEN_bree")
	creds, _ := e.st.ListCredentials(context.Background())
	for _, c := range creds {
		if strings.Contains(c.SpecJSON, payloadV1) || strings.Contains(c.SpecJSON, "FAKE_PROFILE_PAYLOAD") {
			t.Fatal("secret stored in CP database")
		}
	}
	audits, _, _ := e.st.ListAudit(context.Background(), store.AuditFilter{Limit: 100})
	for _, a := range audits {
		if strings.Contains(a.MetadataJSON, payloadV1) || strings.Contains(a.MetadataJSON, "FAKE_PROFILE_PAYLOAD") {
			t.Fatal("secret leaked to audit")
		}
	}
	// operation get: владелец 200, чужой 403
	ops, _, _ := e.st.ListOperations(context.Background(), store.OperationFilter{Limit: 10})
	if len(ops) == 0 {
		t.Fatal("no operations")
	}
	opID := ops[0].ID
	if rec := e.request("GET", "/v1/operations/"+opID, nil, owner.Access, nil); rec.Code != 200 {
		t.Fatalf("owner operation: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.request("GET", "/v1/operations/"+opID, nil, other.Access, nil); rec.Code != 403 {
		t.Fatalf("foreign operation: %d", rec.Code)
	}

	// ротация: неверная ревизия
	rec = e.request("POST", "/v1/profiles/"+profileID+"/rotate", map[string]any{"expected_revision": rev + 99}, owner.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "REVISION_CONFLICT" {
		t.Fatalf("rotate revision conflict: %d %s", rec.Code, rec.Body.String())
	}
	rotKey := newID()
	rec = e.request("POST", "/v1/profiles/"+profileID+"/rotate", map[string]any{"expected_revision": rev}, owner.Access, map[string]string{"Idempotency-Key": rotKey})
	if rec.Code != 202 {
		t.Fatalf("rotate: %d %s", rec.Code, rec.Body.String())
	}
	rotOp := decodeBody(t, rec)["operation_id"].(string)
	// повтор с тем же ключом возвращает тот же operation_id
	rec = e.request("POST", "/v1/profiles/"+profileID+"/rotate", map[string]any{"expected_revision": rev}, owner.Access, map[string]string{"Idempotency-Key": rotKey})
	if rec.Code != 202 || decodeBody(t, rec)["operation_id"] != rotOp {
		t.Fatalf("idempotent rotate repeat: %d %s", rec.Code, rec.Body.String())
	}
	p = e.getProfileAs(owner.Access, profileID)
	if p["status"] != "rotation_pending" {
		t.Fatalf("expected rotation_pending: %v", p["status"])
	}
	// секрет во время rotation_pending не отдаётся
	rec = e.request("POST", "/v1/profiles/"+profileID+"/secret", nil, owner.Access, nil)
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "OPERATION_PENDING" {
		t.Fatalf("secret during rotation: %d %s", rec.Code, rec.Body.String())
	}
	e.processOnce()
	p = e.getProfileAs(owner.Access, profileID)
	if p["status"] != "active" {
		t.Fatalf("expected active after rotation: %v", p["status"])
	}
	rec = e.request("POST", "/v1/profiles/"+profileID+"/secret", nil, owner.Access, nil)
	payloadV2 := decodeBody(t, rec)["payload"].(string)
	if !strings.HasSuffix(payloadV2, "_v2") {
		t.Fatalf("expected rotated secret v2, got %q", payloadV2)
	}
	// отзыв
	rev = int64(p["revision"].(float64))
	rec = e.request("POST", "/v1/profiles/"+profileID+"/revoke", map[string]any{"expected_revision": rev, "reason": "device disposed"}, owner.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 202 {
		t.Fatalf("revoke: %d %s", rec.Code, rec.Body.String())
	}
	p = e.getProfileAs(owner.Access, profileID)
	if p["status"] != "revocation_pending" {
		t.Fatalf("expected revocation_pending: %v", p["status"])
	}
	rec = e.request("POST", "/v1/profiles/"+profileID+"/secret", nil, owner.Access, nil)
	if rec.Code != 409 {
		t.Fatalf("secret during revoke: %d %s", rec.Code, rec.Body.String())
	}
	e.processOnce()
	p = e.getProfileAs(owner.Access, profileID)
	if p["status"] != "revoked" {
		t.Fatalf("expected revoked: %v", p["status"])
	}
	rec = e.request("POST", "/v1/profiles/"+profileID+"/secret", nil, owner.Access, nil)
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "SECRET_UNAVAILABLE" {
		t.Fatalf("secret after revoke: %d %s", rec.Code, rec.Body.String())
	}
	// повторный отзыв/ротация отозванного профиля
	rev = int64(p["revision"].(float64))
	rec = e.request("POST", "/v1/profiles/"+profileID+"/revoke", map[string]any{"expected_revision": rev}, owner.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 409 {
		t.Fatalf("revoke revoked: %d", rec.Code)
	}
}

func TestOutboxLostReplyAndOfflineRotateRevoke(t *testing.T) {
	e := newEnv(t)
	e.addNode("bree", "Bree", "NL", false, "healthy", capDirect("awg", 100))
	owner := e.userSession("outboxuser", "EXAMPLE_ONLY_Password_123")

	// Lost reply на create: Gate применил, ответ потерян → observe/repeat без дублей
	e.fake.SetDropReplyNext(true)
	rec := e.createProfile(owner, "awg", "direct", nil)
	if rec.Code != 202 {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	profileID := decodeBody(t, rec)["profile"].(map[string]any)["profile_id"].(string)
	e.processOnce()
	p := e.getProfileAs(owner.Access, profileID)
	if p["status"] != "active" {
		t.Fatalf("lost reply create not recovered: %+v", p)
	}
	credID := p["credential_id"].(string)
	if cred, ok := e.fake.GetCredential(credID); !ok || cred.State != "active" {
		t.Fatalf("gate credential missing after lost reply: %+v", cred)
	}
	if len(e.fake.Credentials) != 1 {
		t.Fatalf("duplicate credentials on gate: %d", len(e.fake.Credentials))
	}
	// узел offline: ротация ставится в очередь (202), секрет скрыт
	e.fake.SetFail(true, 503)
	rev := int64(p["revision"].(float64))
	rec = e.request("POST", "/v1/profiles/"+profileID+"/rotate", map[string]any{"expected_revision": rev}, owner.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 202 {
		t.Fatalf("offline rotate: %d %s", rec.Code, rec.Body.String())
	}
	rotOpID := decodeBody(t, rec)["operation_id"].(string)
	p = e.getProfileAs(owner.Access, profileID)
	if p["status"] != "rotation_pending" {
		t.Fatalf("offline rotate status: %v", p["status"])
	}
	// профиль остаётся видимым в списке при offline-узле
	listRec := e.request("GET", "/v1/profiles", nil, owner.Access, nil)
	if listRec.Code != 200 || !strings.Contains(listRec.Body.String(), profileID) {
		t.Fatalf("profile hidden while offline: %d %s", listRec.Code, listRec.Body.String())
	}
	e.processOnce()
	op, _ := e.st.GetOperation(context.Background(), rotOpID)
	if op.State == "applied" || op.State == "failed" {
		t.Fatalf("offline op state: %s", op.State)
	}
	if op.State != "pending" && op.State != "unknown" {
		t.Fatalf("unexpected op state: %s", op.State)
	}
	// повторный немедленный ProcessOnce не должен брать операцию до next_attempt_at (backoff)
	if n := e.processOnce(); n != 0 {
		t.Fatalf("backoff violated: processed %d", n)
	}
	e.advance(2 * time.Minute)
	e.fake.SetFail(false, 0)
	e.processOnce()
	p = e.getProfileAs(owner.Access, profileID)
	if p["status"] != "active" {
		t.Fatalf("rotate after node recovery: %v", p["status"])
	}
	op, _ = e.st.GetOperation(context.Background(), rotOpID)
	if op.State != "applied" {
		t.Fatalf("rotate op not applied: %s %s", op.State, op.ErrorCode)
	}
	// потерянный ответ на rotate: observe applied, без двойной ротации
	e.fake.SetDropNext("rotate")
	rev = int64(p["revision"].(float64))
	rec = e.request("POST", "/v1/profiles/"+profileID+"/rotate", map[string]any{"expected_revision": rev}, owner.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 202 {
		t.Fatalf("lost reply rotate: %d %s", rec.Code, rec.Body.String())
	}
	e.processOnce()
	p = e.getProfileAs(owner.Access, profileID)
	if p["status"] != "active" {
		t.Fatalf("lost reply rotate status: %v", p["status"])
	}
	if cred, _ := e.fake.GetCredential(credID); cred.SecretVersion != 3 {
		t.Fatalf("expected secret_version 3 (no double rotation), got %d", cred.SecretVersion)
	}
	// offline revoke: 202 + очередь, секрет не отдаётся; после возврата узла revoked
	e.fake.SetFail(true, 503)
	rev = int64(p["revision"].(float64))
	rec = e.request("POST", "/v1/profiles/"+profileID+"/revoke", map[string]any{"expected_revision": rev, "reason": "offline revoke"}, owner.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 202 {
		t.Fatalf("offline revoke: %d %s", rec.Code, rec.Body.String())
	}
	revOpID := decodeBody(t, rec)["operation_id"].(string)
	p = e.getProfileAs(owner.Access, profileID)
	if p["status"] != "revocation_pending" {
		t.Fatalf("offline revoke status: %v", p["status"])
	}
	rec = e.request("POST", "/v1/profiles/"+profileID+"/secret", nil, owner.Access, nil)
	if rec.Code != 409 {
		t.Fatalf("secret while revocation_pending: %d %s", rec.Code, rec.Body.String())
	}
	e.processOnce()
	e.advance(2 * time.Minute)
	e.fake.SetFail(false, 0)
	e.processOnce()
	p = e.getProfileAs(owner.Access, profileID)
	if p["status"] != "revoked" {
		t.Fatalf("revoke after recovery: %v", p["status"])
	}
	op, _ = e.st.GetOperation(context.Background(), revOpID)
	if op.State != "applied" {
		t.Fatalf("revoke op: %s", op.State)
	}
	if cred, _ := e.fake.GetCredential(credID); cred.State != "revoked" {
		t.Fatalf("gate credential not revoked: %+v", cred)
	}
}

func TestSecretUnavailableAndRateLimit(t *testing.T) {
	e := newEnv(t)
	e.addNode("bree", "Bree", "NL", false, "healthy", capDirect("awg", 100))
	owner := e.userSession("secretuser", "EXAMPLE_ONLY_Password_123")
	profileID := e.createAndApply(owner, "awg", "direct")
	// узел недоступен → 503 NODE_UNAVAILABLE
	node, _ := e.st.GetNodeBySlug(context.Background(), "bree")
	_ = e.st.UpdateNodeHealth(context.Background(), node.ID, "unhealthy", false, e.now, "timeout")
	rec := e.request("POST", "/v1/profiles/"+profileID+"/secret", nil, owner.Access, nil)
	if rec.Code != 503 || errCode(decodeBody(t, rec)) != "NODE_UNAVAILABLE" {
		t.Fatalf("secret with unhealthy node: %d %s", rec.Code, rec.Body.String())
	}
	_ = e.st.UpdateNodeHealth(context.Background(), node.ID, "healthy", true, e.now, "")
	// rate limit на секрет (один запрос уже был выше для unhealthy-узла)
	e.cfg.Settings.SecretRequestsPerUserPerMin = 3
	for i := 0; i < 2; i++ {
		rec = e.request("POST", "/v1/profiles/"+profileID+"/secret", nil, owner.Access, nil)
		if rec.Code != 200 {
			t.Fatalf("secret %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	rec = e.request("POST", "/v1/profiles/"+profileID+"/secret", nil, owner.Access, nil)
	if rec.Code != 429 || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("secret rate limit: %d %s retry=%q", rec.Code, rec.Body.String(), rec.Header().Get("Retry-After"))
	}
	// provisioning профиль: секрет не отдаётся
	e2 := newEnv(t)
	e2.addNode("bree", "Bree", "NL", false, "healthy", capDirect("awg", 100))
	u2 := e2.userSession("pendingprof", "EXAMPLE_ONLY_Password_123")
	rec = e2.createProfile(u2, "awg", "direct", nil)
	pid := decodeBody(t, rec)["profile"].(map[string]any)["profile_id"].(string)
	rec = e2.request("POST", "/v1/profiles/"+pid+"/secret", nil, u2.Access, nil)
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "OPERATION_PENDING" {
		t.Fatalf("secret while provisioning: %d %s", rec.Code, rec.Body.String())
	}
}

func TestDefaultNodeCapacityConstants(t *testing.T) {
	if maxCredentialsFor("awg", store.NodeCapability{}) != 100 {
		t.Fatal("default AWG capacity must be 100")
	}
	if maxCredentialsFor("mieru", store.NodeCapability{}) != 500 || maxCredentialsFor("hy2", store.NodeCapability{}) != 500 {
		t.Fatal("default Mieru/Hy2 capacity must be 500")
	}
	if maxCredentialsFor("awg", store.NodeCapability{MaxCredentials: 7}) != 7 {
		t.Fatal("configured max_credentials must override default")
	}
}
