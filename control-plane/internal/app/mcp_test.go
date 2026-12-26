package app

import (
	"net/http"
	"strings"
	"testing"

	"avari-control-plane/internal/store"
)

func (e *testEnv) createMCPToken(access, name string) (id, raw string) {
	e.t.Helper()
	rec := e.request("POST", "/v1/me/mcp/tokens", map[string]any{"name": name}, access, nil)
	if rec.Code != http.StatusCreated {
		e.t.Fatalf("create mcp token: %d %s", rec.Code, rec.Body.String())
	}
	m := decodeBody(e.t, rec)
	return m["id"].(string), m["token"].(string)
}

func TestMCPTokensLifecycleAndScope(t *testing.T) {
	env := newEnv(t)
	env.cfg.MCP.Enabled = true
	env.seedUser("alice", "Password1", "user", "active", "")
	env.seedUser("bob", "Password1", "user", "active", "")
	sa := env.login("alice", "Password1")

	rec := env.request("POST", "/v1/me/mcp/tokens", map[string]any{"name": "  Claude  "}, sa.Access, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected no-store, got %q", rec.Header().Get("Cache-Control"))
	}
	created := decodeBody(t, rec)
	raw, _ := created["token"].(string)
	if !strings.HasPrefix(raw, "avm_") || len(raw) < 40 {
		t.Fatalf("unexpected token format")
	}
	if created["name"] != "Claude" {
		t.Fatalf("name not trimmed: %v", created["name"])
	}
	id := created["id"].(string)

	// Список не раскрывает сырой токен/хеш.
	listRec := env.request("GET", "/v1/me/mcp/tokens", nil, sa.Access, nil)
	if listRec.Code != http.StatusOK || strings.Contains(listRec.Body.String(), raw) || strings.Contains(listRec.Body.String(), "token_hash") {
		t.Fatalf("bad list: %d %s", listRec.Code, listRec.Body.String())
	}
	// Агентский токен действует только на /agent/v1.
	if rec := env.request("GET", "/agent/v1/me", nil, raw, nil); rec.Code != http.StatusOK {
		t.Fatalf("agent me: %d %s", rec.Code, rec.Body.String())
	}
	if rec := env.request("GET", "/v1/me", nil, raw, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("agent token must not work on /v1: %d", rec.Code)
	}
	// Чужой пользователь не видит/не отзывает токен.
	sb := env.login("bob", "Password1")
	if rec := env.request("DELETE", "/v1/me/mcp/tokens/"+id, nil, sb.Access, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("foreign revoke: %d %s", rec.Code, rec.Body.String())
	}
	// Отзыв: повтор идемпотентен, токен сразу 401.
	if rec := env.request("DELETE", "/v1/me/mcp/tokens/"+id, nil, sa.Access, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke: %d %s", rec.Code, rec.Body.String())
	}
	if rec := env.request("DELETE", "/v1/me/mcp/tokens/"+id, nil, sa.Access, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("repeat revoke: %d", rec.Code)
	}
	if rec := env.request("GET", "/agent/v1/me", nil, raw, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token must be 401: %d", rec.Code)
	}
	// Истечение TTL.
	id2, raw2 := env.createMCPToken(sa.Access, "short")
	_ = id2
	env.advance(91 * 24 * 3600e9)
	if rec := env.request("GET", "/agent/v1/me", nil, raw2, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expired token must be 401: %d", rec.Code)
	}
}

func TestMCPDisabledAndInvalidAuth(t *testing.T) {
	env := newEnv(t)
	env.seedUser("alice", "Password1", "user", "active", "")
	sa := env.login("alice", "Password1")
	if rec := env.request("GET", "/v1/me/mcp/tokens", nil, sa.Access, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("disabled must be 404: %d", rec.Code)
	}
	if rec := env.request("GET", "/agent/v1/me", nil, "avm_invalid", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("disabled agent must be 404: %d", rec.Code)
	}
	env.cfg.MCP.Enabled = true
	if rec := env.request("GET", "/agent/v1/me", nil, "avm_"+strings.Repeat("x", 43), nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad token must be 401: %d", rec.Code)
	}
	// Suspended пользователь не может создать токен, существующий перестаёт работать.
	_, raw := env.createMCPToken(sa.Access, "agent")
	u, _ := env.st.GetUserByLogin(t.Context(), "alice")
	u.Status = "suspended"
	if err := env.st.UpdateUser(t.Context(), u, u.Revision); err != nil {
		t.Fatal(err)
	}
	// Access token становится невалиден после смены статуса.
	if rec := env.request("GET", "/agent/v1/me", nil, raw, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("suspended user token must be 401: %d", rec.Code)
	}
}

func TestMCPCreateProfileActionApprove(t *testing.T) {
	env := newEnv(t)
	env.cfg.MCP.Enabled = true
	env.seedUser("alice", "Password1", "user", "active", "")
	env.seedUser("bob", "Password1", "user", "active", "")
	env.addNode("bree", "Bree", "NL", false, "healthy", capDirect("awg", 100))
	sa := env.login("alice", "Password1")
	_, raw := env.createMCPToken(sa.Access, "agent")

	// Read-only инструменты агента.
	if rec := env.request("GET", "/agent/v1/profiles", nil, raw, nil); rec.Code != http.StatusOK {
		t.Fatalf("agent profiles: %d %s", rec.Code, rec.Body.String())
	}
	if rec := env.request("GET", "/agent/v1/availability", nil, raw, nil); rec.Code != http.StatusOK {
		t.Fatalf("agent availability: %d %s", rec.Code, rec.Body.String())
	}

	// prepare_create_profile создаёт pending, но не профиль.
	rec := env.request("POST", "/agent/v1/actions/create-profile", map[string]any{
		"protocol": "awg", "route": "direct", "label": "Ноутбук", "request_id": "req-1",
	}, raw, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("prepare: %d %s", rec.Code, rec.Body.String())
	}
	action := decodeBody(t, rec)
	if action["status"] != "pending" || action["summary"] == "" {
		t.Fatalf("bad action: %v", action)
	}
	actionID := action["action_id"].(string)
	// Повтор с тем же request_id и params возвращает ту же заявку.
	rec2 := env.request("POST", "/agent/v1/actions/create-profile", map[string]any{
		"protocol": "awg", "route": "direct", "label": "Ноутбук", "request_id": "req-1",
	}, raw, nil)
	if rec2.Code != http.StatusOK || decodeBody(t, rec2)["action_id"] != actionID {
		t.Fatalf("idempotent prepare failed: %d %s", rec2.Code, rec2.Body.String())
	}
	// Тот же request_id с другими params — конфликт.
	rec3 := env.request("POST", "/agent/v1/actions/create-profile", map[string]any{
		"protocol": "hy2", "route": "direct", "label": "Ноутбук", "request_id": "req-1",
	}, raw, nil)
	if rec3.Code != http.StatusConflict {
		t.Fatalf("conflict expected: %d %s", rec3.Code, rec3.Body.String())
	}
	profiles, _, _ := env.st.ListProfiles(t.Context(), store.ProfileFilter{UserID: sa.UserID})
	if len(profiles) != 0 {
		t.Fatalf("prepare must not create profiles, got %d", len(profiles))
	}

	// Чужой не видит и не подтверждает заявку.
	sb := env.login("bob", "Password1")
	if rec := env.request("GET", "/agent/v1/actions/"+actionID, nil, raw, nil); rec.Code != http.StatusOK {
		t.Fatalf("get action: %d %s", rec.Code, rec.Body.String())
	}
	if rec := env.request("POST", "/v1/me/mcp/actions/"+actionID+"/approve", nil, sb.Access, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("foreign approve must be 404: %d", rec.Code)
	}
	// Список pending в Web ЛК.
	listRec := env.request("GET", "/v1/me/mcp/actions?status=pending", nil, sa.Access, nil)
	if listRec.Code != http.StatusOK || !strings.Contains(listRec.Body.String(), actionID) {
		t.Fatalf("list actions: %d %s", listRec.Code, listRec.Body.String())
	}

	// Подтверждение атомарно создаёт профиль и операцию.
	appr := env.request("POST", "/v1/me/mcp/actions/"+actionID+"/approve", nil, sa.Access, nil)
	if appr.Code != http.StatusOK {
		t.Fatalf("approve: %d %s", appr.Code, appr.Body.String())
	}
	approved := decodeBody(t, appr)
	if approved["status"] != "accepted" || approved["profile_id"] == "" || approved["operation_id"] == "" {
		t.Fatalf("bad approved action: %v", approved)
	}
	profileID := approved["profile_id"].(string)
	opID := approved["operation_id"].(string)
	got := env.getProfileAs(sa.Access, profileID)
	if got["label"] != "Ноутбук" || got["protocol"] != "awg" {
		t.Fatalf("unexpected profile: %v", got)
	}
	// Повторный approve идемпотентен и не создаёт второй профиль.
	if rec := env.request("POST", "/v1/me/mcp/actions/"+actionID+"/approve", nil, sa.Access, nil); rec.Code != http.StatusOK {
		t.Fatalf("repeat approve: %d %s", rec.Code, rec.Body.String())
	}
	profiles, _, _ = env.st.ListProfiles(t.Context(), store.ProfileFilter{UserID: sa.UserID})
	if len(profiles) != 1 {
		t.Fatalf("expected 1 profile, got %d", len(profiles))
	}
	// reject после accepted — конфликт.
	if rec := env.request("POST", "/v1/me/mcp/actions/"+actionID+"/reject", nil, sa.Access, nil); rec.Code != http.StatusConflict {
		t.Fatalf("reject after accept must be 409: %d", rec.Code)
	}
	// Агент видит результат и операцию.
	view := decodeBody(t, env.request("GET", "/agent/v1/actions/"+actionID, nil, raw, nil))
	if view["status"] != "accepted" || view["operation_id"] != opID {
		t.Fatalf("agent action view: %v", view)
	}
	opRec := env.request("GET", "/agent/v1/operations/"+opID, nil, raw, nil)
	if opRec.Code != http.StatusOK {
		t.Fatalf("agent operation: %d %s", opRec.Code, opRec.Body.String())
	}
	// Чужая операция неотличима от отсутствующей.
	if rec := env.request("GET", "/agent/v1/operations/"+opID, nil, raw, nil); rec.Code != http.StatusOK {
		t.Fatalf("own op: %d", rec.Code)
	}
	_, rawBob := env.createMCPToken(sb.Access, "bob-agent")
	if rec := env.request("GET", "/agent/v1/operations/"+opID, nil, rawBob, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("foreign op must be 404: %d", rec.Code)
	}
}

func TestMCPActionRejectExpireRevokeAndQuotaFail(t *testing.T) {
	env := newEnv(t)
	env.cfg.MCP.Enabled = true
	env.seedUser("alice", "Password1", "user", "active", "")
	env.addNode("bree", "Bree", "NL", false, "healthy", capDirect("awg", 100))
	sa := env.login("alice", "Password1")
	tokID, raw := env.createMCPToken(sa.Access, "agent")

	prep := func(label string) string {
		rec := env.request("POST", "/agent/v1/actions/create-profile", map[string]any{
			"protocol": "awg", "route": "direct", "label": label,
		}, raw, nil)
		if rec.Code != http.StatusCreated {
			t.Fatalf("prepare %s: %d %s", label, rec.Code, rec.Body.String())
		}
		return decodeBody(t, rec)["action_id"].(string)
	}

	// Reject.
	a1 := prep("Reject me")
	if rec := env.request("POST", "/v1/me/mcp/actions/"+a1+"/reject", nil, sa.Access, nil); rec.Code != http.StatusOK {
		t.Fatalf("reject: %d %s", rec.Code, rec.Body.String())
	}
	if rec := env.request("POST", "/v1/me/mcp/actions/"+a1+"/reject", nil, sa.Access, nil); rec.Code != http.StatusOK {
		t.Fatalf("repeat reject: %d", rec.Code)
	}
	if rec := env.request("POST", "/v1/me/mcp/actions/"+a1+"/approve", nil, sa.Access, nil); rec.Code != http.StatusConflict {
		t.Fatalf("approve rejected must be 409: %d", rec.Code)
	}

	// Expire.
	a2 := prep("Expire me")
	env.advance(11 * 60 * 1e9)
	if rec := env.request("POST", "/v1/me/mcp/actions/"+a2+"/approve", nil, sa.Access, nil); rec.Code != http.StatusGone {
		t.Fatalf("expired approve must be 410: %d %s", rec.Code, rec.Body.String())
	}
	view := decodeBody(t, env.request("GET", "/agent/v1/actions/"+a2, nil, raw, nil))
	if view["status"] != "expired" {
		t.Fatalf("expired view: %v", view)
	}

	// Revoke token cancels pending actions.
	a3 := prep("Revoke token")
	if rec := env.request("DELETE", "/v1/me/mcp/tokens/"+tokID, nil, sa.Access, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke: %d", rec.Code)
	}
	if rec := env.request("POST", "/v1/me/mcp/actions/"+a3+"/approve", nil, sa.Access, nil); rec.Code != http.StatusGone && rec.Code != http.StatusConflict {
		t.Fatalf("approve after token revoke must fail: %d %s", rec.Code, rec.Body.String())
	}
	profiles, _, _ := env.st.ListProfiles(t.Context(), store.ProfileFilter{UserID: sa.UserID})
	if len(profiles) != 0 {
		t.Fatalf("no profile should be created, got %d", len(profiles))
	}

	// Quota fail: заполняем квоту и подтверждаем заявку → failed + ошибка квоты.
	env2 := newEnv(t)
	env2.cfg.MCP.Enabled = true
	env2.cfg.Settings.MaxActiveProfiles = 1
	env2.cfg.Settings.MaxPerProtocol = 1
	env2.seedUser("alice", "Password1", "user", "active", "")
	env2.addNode("bree", "Bree", "NL", false, "healthy", capDirect("awg", 100))
	s2 := env2.login("alice", "Password1")
	_, raw2 := env2.createMCPToken(s2.Access, "agent")
	env2.createAndApply(s2, "awg", "direct")
	r := env2.request("POST", "/agent/v1/actions/create-profile", map[string]any{
		"protocol": "awg", "route": "direct", "label": "Second",
	}, raw2, nil)
	if r.Code != http.StatusCreated {
		t.Fatalf("prepare over quota: %d %s", r.Code, r.Body.String())
	}
	a4 := decodeBody(t, r)["action_id"].(string)
	ar := env2.request("POST", "/v1/me/mcp/actions/"+a4+"/approve", nil, s2.Access, nil)
	if ar.Code != http.StatusConflict || !strings.Contains(ar.Body.String(), "PROFILE_QUOTA_EXCEEDED") {
		t.Fatalf("quota approve: %d %s", ar.Code, ar.Body.String())
	}
	view4 := decodeBody(t, env2.request("GET", "/agent/v1/actions/"+a4, nil, raw2, nil))
	if view4["status"] != "failed" {
		t.Fatalf("action should be failed: %v", view4)
	}
	failedProfileID, _ := view4["profile_id"].(string)
	if failedProfileID != "" {
		t.Fatalf("failed action must not expose profile_id: %v", view4)
	}
}

func TestMCPPendingLimit(t *testing.T) {
	env := newEnv(t)
	env.cfg.MCP.Enabled = true
	env.cfg.MCP.MaxPending = 1
	env.seedUser("alice", "Password1", "user", "active", "")
	sa := env.login("alice", "Password1")
	_, raw := env.createMCPToken(sa.Access, "agent")
	body := map[string]any{"protocol": "awg", "route": "direct", "label": "One"}
	if rec := env.request("POST", "/agent/v1/actions/create-profile", body, raw, nil); rec.Code != http.StatusCreated {
		t.Fatalf("first prepare: %d %s", rec.Code, rec.Body.String())
	}
	if rec := env.request("POST", "/agent/v1/actions/create-profile", body, raw, nil); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "MCP_PENDING_LIMIT") {
		t.Fatalf("pending limit expected: %d %s", rec.Code, rec.Body.String())
	}
}

func TestMCPRateLimitAndAuditNoSecrets(t *testing.T) {
	env := newEnv(t)
	env.cfg.MCP.Enabled = true
	env.cfg.MCP.RatePerMinute = 2
	env.seedUser("alice", "Password1", "user", "active", "")
	sa := env.login("alice", "Password1")
	_, raw := env.createMCPToken(sa.Access, "agent")
	for i := 0; i < 2; i++ {
		if rec := env.request("GET", "/agent/v1/me", nil, raw, nil); rec.Code != http.StatusOK {
			t.Fatalf("call %d: %d", i, rec.Code)
		}
	}
	rec := env.request("GET", "/agent/v1/me", nil, raw, nil)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("rate limit expected: %d %s", rec.Code, rec.Header().Get("Retry-After"))
	}
	if strings.Contains(env.logBuf.String(), raw) || strings.Contains(env.logBuf.String(), "avm_") {
		t.Fatalf("token leaked into logs")
	}
	// В аудите нет сырого токена.
	events, _, err := env.st.ListAudit(t.Context(), store.AuditFilter{ActorID: sa.UserID, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range events {
		if strings.Contains(ev.MetadataJSON, raw) || strings.Contains(ev.MetadataJSON, "avm_") || strings.Contains(ev.MetadataJSON, "mcp_token\x00") {
			t.Fatalf("token leaked into audit: %+v", ev)
		}
	}
}

func TestMCPAdminOverviewAndRevoke(t *testing.T) {
	env := newEnv(t)
	env.cfg.MCP.Enabled = true
	env.seedUser("alice", "Password1", "user", "active", "")
	env.addNode("bree", "Bree", "NL", false, "healthy", capDirect("awg", 100))
	sa := env.login("alice", "Password1")
	tokID, raw := env.createMCPToken(sa.Access, "Claude Code")
	// Вызовы агента увеличивают call_count и попадают в статистику.
	if rec := env.request("GET", "/agent/v1/me", nil, raw, nil); rec.Code != http.StatusOK {
		t.Fatalf("agent me: %d", rec.Code)
	}
	rec := env.request("POST", "/agent/v1/actions/create-profile", map[string]any{
		"protocol": "awg", "route": "direct", "label": "Agent key",
	}, raw, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("prepare: %d %s", rec.Code, rec.Body.String())
	}
	aid := decodeBody(t, rec)["action_id"].(string)
	if rec := env.request("POST", "/v1/me/mcp/actions/"+aid+"/approve", nil, sa.Access, nil); rec.Code != http.StatusOK {
		t.Fatalf("approve: %d %s", rec.Code, rec.Body.String())
	}
	// Ещё одна pending-заявка, которую отменит админский отзыв токена.
	if rec := env.request("POST", "/agent/v1/actions/create-profile", map[string]any{
		"protocol": "awg", "route": "direct", "label": "Pending key",
	}, raw, nil); rec.Code != http.StatusCreated {
		t.Fatalf("second prepare: %d", rec.Code)
	}

	// User не имеет доступа к админской сводке.
	if rec := env.request("GET", "/v1/admin/mcp/overview", nil, sa.Access, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("user overview must be 403: %d", rec.Code)
	}
	admin := env.adminSession("root", "Password1")
	if _, err := env.st.ListAdminMCPTokens(t.Context(), env.now); err != nil {
		t.Fatalf("store ListAdminMCPTokens: %v", err)
	}
	if _, _, err := env.st.CountMCPUsageSince(t.Context(), env.now.Add(-24*3600e9)); err != nil {
		t.Fatalf("store CountMCPUsageSince: %v", err)
	}
	ov := env.request("GET", "/v1/admin/mcp/overview", nil, admin.Access, nil)
	if ov.Code != http.StatusOK {
		t.Fatalf("admin overview: %d %s log=%s", ov.Code, ov.Body.String(), env.logBuf.String())
	}
	body := decodeBody(t, ov)
	stats := body["stats"].(map[string]any)
	if stats["total_tokens"].(float64) != 1 || stats["active_tokens"].(float64) != 1 || stats["actions_total"].(float64) != 2 {
		t.Fatalf("unexpected stats: %v", stats)
	}
	if stats["actions_accepted"].(float64) != 1 || stats["actions_pending"].(float64) != 1 {
		t.Fatalf("unexpected action stats: %v", stats)
	}
	if stats["total_calls"].(float64) != 3 || stats["calls_24h"].(float64) != 3 {
		t.Fatalf("unexpected call stats: %v", stats)
	}
	items := body["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("expected 1 item, got %d", len(items))
	}
	item := items[0].(map[string]any)
	if item["login"] != "alice" || item["name"] != "Claude Code" || item["status"] != "active" || item["call_count"].(float64) != 3 {
		t.Fatalf("unexpected item: %v", item)
	}
	if strings.Contains(ov.Body.String(), raw) || strings.Contains(ov.Body.String(), "token_hash") {
		t.Fatalf("admin overview leaked token material")
	}

	// Отзыв требует confirm=true (step-up) и Idempotency-Key.
	if rec := env.request("POST", "/v1/admin/mcp/tokens/"+tokID+"/revoke", map[string]any{"confirm": false}, admin.Access, map[string]string{"Idempotency-Key": "mcp-admin-revoke-1"}); rec.Code != http.StatusForbidden {
		t.Fatalf("confirm=false must be 403: %d %s", rec.Code, rec.Body.String())
	}
	rev := env.request("POST", "/v1/admin/mcp/tokens/"+tokID+"/revoke", map[string]any{"confirm": true, "reason": "suspicious usage"}, admin.Access, map[string]string{"Idempotency-Key": "mcp-admin-revoke-1"})
	if rev.Code != http.StatusOK || !strings.Contains(rev.Body.String(), `"revoked":true`) {
		t.Fatalf("admin revoke: %d %s", rev.Code, rev.Body.String())
	}
	if rec := env.request("GET", "/agent/v1/me", nil, raw, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token must be 401: %d", rec.Code)
	}
	// Повторный отзыв того же токена идемпотентен, неизвестный id — 404.
	if rec := env.request("POST", "/v1/admin/mcp/tokens/"+tokID+"/revoke", map[string]any{"confirm": true}, admin.Access, map[string]string{"Idempotency-Key": "mcp-admin-revoke-2"}); rec.Code != http.StatusOK {
		t.Fatalf("repeat admin revoke must be 200: %d %s", rec.Code, rec.Body.String())
	}
	if rec := env.request("POST", "/v1/admin/mcp/tokens/00000000-0000-7000-8000-000000000000/revoke", map[string]any{"confirm": true}, admin.Access, map[string]string{"Idempotency-Key": "mcp-admin-revoke-3"}); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown token revoke must 404: %d %s", rec.Code, rec.Body.String())
	}
	// После отзыва pending-заявка истекла, токен revoked.
	ov2 := decodeBody(t, env.request("GET", "/v1/admin/mcp/overview", nil, admin.Access, nil))
	st2 := ov2["stats"].(map[string]any)
	if st2["revoked_tokens"].(float64) != 1 || st2["active_tokens"].(float64) != 0 || st2["actions_pending"].(float64) != 0 || st2["actions_expired"].(float64) != 1 {
		t.Fatalf("unexpected stats after revoke: %v", st2)
	}
}
