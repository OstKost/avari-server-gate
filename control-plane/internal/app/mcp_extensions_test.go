package app

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"avari-control-plane/internal/store"
)

func (e *testEnv) botHeaders(tgID string) map[string]string {
	h := map[string]string{"X-Avari-Bot-Key": deriveBotAPIKey(e.cfg.TelegramBotToken)}
	if tgID != "" {
		h["X-Telegram-User-Id"] = tgID
	}
	return h
}

func TestMCPProfileActionsRotateRevokeExport(t *testing.T) {
	env := newEnv(t)
	env.cfg.MCP.Enabled = true
	env.seedUser("alice", "Password1", "user", "active", "")
	env.addNode("bree", "Bree", "NL", false, "healthy", capDirect("awg", 100))
	sa := env.login("alice", "Password1")
	_, raw := env.createMCPToken(sa.Access, "agent")

	// Два активных профиля: один для ротации, второй для отзыва/экспорта.
	pid1 := env.createAndApply(sa, "awg", "direct")
	pid2 := env.createAndApply(sa, "awg", "direct")

	prepare := func(tool, body string) map[string]any {
		rec := env.request("POST", "/agent/v1/actions/"+tool, json.RawMessage(body), raw, nil)
		if rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
			t.Fatalf("prepare %s: %d %s", tool, rec.Code, rec.Body.String())
		}
		return decodeBody(t, rec)
	}
	approve := func(actionID string) map[string]any {
		rec := env.request("POST", "/v1/me/mcp/actions/"+actionID+"/approve", nil, sa.Access, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("approve %s: %d %s", actionID, rec.Code, rec.Body.String())
		}
		return decodeBody(t, rec)
	}

	// ROTATE
	rot := prepare("rotate-profile", `{"profile_id":"`+pid1+`","reason":"lost phone","request_id":"rot-1"}`)
	if rot["status"] != "pending" || !strings.Contains(rot["summary"].(string), "ротация") {
		t.Fatalf("rotate prepare: %v", rot)
	}
	// Идемпотентность request_id.
	rotAgain := prepare("rotate-profile", `{"profile_id":"`+pid1+`","reason":"lost phone","request_id":"rot-1"}`)
	if rotAgain["action_id"] != rot["action_id"] {
		t.Fatalf("rotate idempotency failed: %v vs %v", rotAgain, rot)
	}
	rotAppr := approve(rot["action_id"].(string))
	if rotAppr["status"] != "accepted" || rotAppr["operation_id"] == "" {
		t.Fatalf("rotate approve: %v", rotAppr)
	}
	p1, _ := env.st.GetProfile(t.Context(), pid1)
	if p1.Status != "rotation_pending" {
		t.Fatalf("profile status after rotate = %s", p1.Status)
	}
	op, err := env.st.GetOperation(t.Context(), rotAppr["operation_id"].(string))
	if err != nil || op.Type != "rotate_profile" {
		t.Fatalf("rotate operation: %+v %v", op, err)
	}

	// REVOKE (после processOnce, чтобы не было pending-операции).
	env.processOnce()
	rev := prepare("revoke-profile", `{"profile_id":"`+pid2+`","reason":"sold laptop"}`)
	if !strings.Contains(rev["summary"].(string), "Отозвать") || !strings.Contains(rev["summary"].(string), "sold laptop") {
		t.Fatalf("revoke summary: %v", rev)
	}
	revAppr := approve(rev["action_id"].(string))
	if revAppr["status"] != "accepted" || revAppr["operation_id"] == "" {
		t.Fatalf("revoke approve: %v", revAppr)
	}
	p2, _ := env.st.GetProfile(t.Context(), pid2)
	if p2.Status != "revocation_pending" {
		t.Fatalf("profile status after revoke = %s", p2.Status)
	}
	// Чужой профиль для агента неотличим от отсутствующего.
	if rec := env.request("POST", "/agent/v1/actions/revoke-profile", map[string]any{"profile_id": "00000000-0000-7000-8000-000000000000"}, raw, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("foreign profile prepare must be 404: %d %s", rec.Code, rec.Body.String())
	}

	// EXPORT на активном профиле: создадим третий.
	pid3 := env.createAndApply(sa, "awg", "direct")
	exp := prepare("export-profile", `{"profile_id":"`+pid3+`","request_id":"exp-1"}`)
	if exp["status"] != "pending" {
		t.Fatalf("export prepare: %v", exp)
	}
	// До подтверждения артефактов нет.
	list := env.request("GET", "/agent/v1/exports", nil, raw, nil)
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), `"items":[]`) {
		t.Fatalf("exports before approve: %d %s", list.Code, list.Body.String())
	}
	expAppr := approve(exp["action_id"].(string))
	if expAppr["status"] != "accepted" || expAppr["export"] == nil {
		t.Fatalf("export approve: %v", expAppr)
	}
	if _, hasConfig := expAppr["config_base64"]; hasConfig {
		t.Fatalf("action JSON must not include secret payload")
	}
	exportMeta := expAppr["export"].(map[string]any)
	artifactID := exportMeta["artifact_id"].(string)
	if exportMeta["filename"] == "" || exportMeta["sha256"] == "" || exportMeta["qr_available"] != true {
		t.Fatalf("export metadata: %v", exportMeta)
	}
	// Список ресурсов.
	list = env.request("GET", "/agent/v1/exports", nil, raw, nil)
	if !strings.Contains(list.Body.String(), artifactID) {
		t.Fatalf("exports list missing artifact: %s", list.Body.String())
	}
	// Чужой токен не может прочитать артефакт.
	env.seedUser("bob", "Password1", "user", "active", "")
	sb := env.login("bob", "Password1")
	_, rawBob := env.createMCPToken(sb.Access, "bob-agent")
	if rec := env.request("GET", "/agent/v1/exports/"+artifactID, nil, rawBob, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("foreign export must be 404: %d %s", rec.Code, rec.Body.String())
	}
	// Одноразовое чтение владельцем.
	cons := env.request("GET", "/agent/v1/exports/"+artifactID, nil, raw, nil)
	if cons.Code != http.StatusOK {
		t.Fatalf("consume export: %d %s", cons.Code, cons.Body.String())
	}
	cm := decodeBody(t, cons)
	cfg, err := base64.StdEncoding.DecodeString(cm["config_base64"].(string))
	if err != nil || !strings.HasPrefix(string(cfg), "FAKE_PROFILE_PAYLOAD_") {
		t.Fatalf("bad config payload: %q err=%v", string(cfg), err)
	}
	qr, err := base64.StdEncoding.DecodeString(cm["qr_png_base64"].(string))
	if err != nil || len(qr) < 24 || string(qr[:8]) != "\x89PNG\r\n\x1a\n" || binary.BigEndian.Uint32(qr[16:20]) < 1024 {
		t.Fatalf("bad qr png: err=%v len=%d", err, len(qr))
	}
	// Повторное чтение — 404.
	if rec := env.request("GET", "/agent/v1/exports/"+artifactID, nil, raw, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("second consume must be 404: %d", rec.Code)
	}
	// Секрета нет в логах и аудите.
	containsSecretLeak(env, string(cfg), cm["config_base64"].(string))
	events, _, _ := env.st.ListAudit(t.Context(), store.AuditFilter{ActorID: sa.UserID, Limit: 200})
	for _, ev := range events {
		if strings.Contains(ev.MetadataJSON, string(cfg)) || strings.Contains(ev.MetadataJSON, cm["config_base64"].(string)) {
			t.Fatalf("export secret leaked into audit: %+v", ev)
		}
	}
}

func TestMCPAdminAgentTools(t *testing.T) {
	env := newEnv(t)
	env.cfg.MCP.Enabled = true
	env.seedUser("alice", "Password1", "user", "active", "")
	env.addNode("bree", "Bree", "NL", false, "healthy", capDirect("awg", 100))
	sa := env.login("alice", "Password1")
	_, rawUser := env.createMCPToken(sa.Access, "user-agent")
	// Один вызов пользователя, чтобы появилась статистика tool_usage.
	if rec := env.request("GET", "/agent/v1/me", nil, rawUser, nil); rec.Code != http.StatusOK {
		t.Fatalf("user agent me: %d", rec.Code)
	}
	admin := env.adminSession("root", "Password1")
	_, rawAdmin := env.createMCPToken(admin.Access, "admin-agent")
	for _, path := range []string{"/agent/v1/admin/overview", "/agent/v1/admin/users?role=user&status=active&limit=5", "/agent/v1/admin/nodes", "/agent/v1/admin/operations?status=pending&limit=5"} {
		if rec := env.request("GET", path, nil, rawAdmin, nil); rec.Code != http.StatusOK {
			t.Fatalf("admin agent %s: %d %s", path, rec.Code, rec.Body.String())
		}
	}
	ov := decodeBody(t, env.request("GET", "/agent/v1/admin/overview", nil, rawAdmin, nil))
	if ov["tool_usage"] == nil || ov["stats"] == nil {
		t.Fatalf("admin overview missing metrics: %v", ov)
	}
	if !strings.Contains(env.request("GET", "/agent/v1/admin/users", nil, rawAdmin, nil).Body.String(), "alice") {
		t.Fatalf("admin users list missing alice")
	}
	if !strings.Contains(env.request("GET", "/agent/v1/admin/nodes", nil, rawAdmin, nil).Body.String(), "bree") {
		t.Fatalf("admin nodes list missing bree")
	}
	// Non-admin token получает 403 на admin endpoints.
	for _, path := range []string{"/agent/v1/admin/overview", "/agent/v1/admin/users", "/agent/v1/admin/nodes", "/agent/v1/admin/operations"} {
		if rec := env.request("GET", path, nil, rawUser, nil); rec.Code != http.StatusForbidden {
			t.Fatalf("non-admin %s must be 403: %d %s", path, rec.Code, rec.Body.String())
		}
	}
	// Обычный админский overview также содержит tool_usage.
	aov := decodeBody(t, env.request("GET", "/v1/admin/mcp/overview", nil, admin.Access, nil))
	if aov["tool_usage"] == nil {
		t.Fatalf("admin page overview missing tool_usage")
	}
}

func TestBotMCPConfirmationsApproveRejectAndExport(t *testing.T) {
	env := newEnv(t)
	env.cfg.MCP.Enabled = true
	env.seedUser("alice", "Password1", "user", "active", "12345")
	env.addNode("bree", "Bree", "NL", false, "healthy", capDirect("awg", 100))
	sa := env.login("alice", "Password1")
	_, raw := env.createMCPToken(sa.Access, "agent")
	pid1 := env.createAndApply(sa, "awg", "direct")

	// Prepare rotate → claim для Telegram → decision approve.
	prep := env.request("POST", "/agent/v1/actions/rotate-profile", map[string]any{"profile_id": pid1, "reason": "tg test"}, raw, nil)
	if prep.Code != http.StatusCreated {
		t.Fatalf("prepare: %d %s", prep.Code, prep.Body.String())
	}
	aid := decodeBody(t, prep)["action_id"].(string)
	claim := env.request("POST", "/v1/bot/mcp/confirmations/claim", map[string]any{}, "", env.botHeaders(""))
	if claim.Code != http.StatusOK {
		t.Fatalf("claim: %d %s", claim.Code, claim.Body.String())
	}
	item := decodeBody(t, claim)["item"].(map[string]any)
	if item["action_id"] != aid || item["telegram_user_id"] != "12345" || !strings.Contains(item["summary"].(string), "ротация") {
		t.Fatalf("claim item: %v", item)
	}
	// Повторный claim не выдаёт ту же заявку.
	claim2 := decodeBody(t, env.request("POST", "/v1/bot/mcp/confirmations/claim", map[string]any{}, "", env.botHeaders("")))
	if claim2["item"] != nil {
		t.Fatalf("second claim must be empty: %v", claim2)
	}
	// Чужой Telegram ID не может подтвердить.
	if rec := env.request("POST", "/v1/bot/mcp/confirmations/decision", map[string]any{"action_id": aid, "decision": "approve"}, "", env.botHeaders("99999")); rec.Code != http.StatusForbidden {
		t.Fatalf("foreign telegram decision must be 403: %d %s", rec.Code, rec.Body.String())
	}
	dec := env.request("POST", "/v1/bot/mcp/confirmations/decision", map[string]any{"action_id": aid, "decision": "approve"}, "", env.botHeaders("12345"))
	if dec.Code != http.StatusOK {
		t.Fatalf("decision: %d %s", dec.Code, dec.Body.String())
	}
	dm := decodeBody(t, dec)
	if dm["action"].(map[string]any)["status"] != "accepted" {
		t.Fatalf("decision response: %v", dm)
	}
	p1, _ := env.st.GetProfile(t.Context(), pid1)
	if p1.Status != "rotation_pending" {
		t.Fatalf("profile after tg approve: %s", p1.Status)
	}
	// Без сервисного ключа claim запрещён.
	if rec := env.request("POST", "/v1/bot/mcp/confirmations/claim", map[string]any{}, "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("claim without bot key must be 401: %d", rec.Code)
	}

	// Export approve через Telegram возвращает artifact с base64 config/QR.
	env.processOnce()
	pid2 := env.createAndApply(sa, "awg", "direct")
	expPrep := env.request("POST", "/agent/v1/actions/export-profile", map[string]any{"profile_id": pid2}, raw, nil)
	if expPrep.Code != http.StatusCreated {
		t.Fatalf("export prep: %d %s", expPrep.Code, expPrep.Body.String())
	}
	eid := decodeBody(t, expPrep)["action_id"].(string)
	claim3 := decodeBody(t, env.request("POST", "/v1/bot/mcp/confirmations/claim", map[string]any{}, "", env.botHeaders("")))
	if claim3["item"].(map[string]any)["action_id"] != eid {
		t.Fatalf("export claim wrong: %v", claim3)
	}
	expDec := env.request("POST", "/v1/bot/mcp/confirmations/decision", map[string]any{"action_id": eid, "decision": "approve"}, "", env.botHeaders("12345"))
	if expDec.Code != http.StatusOK {
		t.Fatalf("export decision: %d %s", expDec.Code, expDec.Body.String())
	}
	edm := decodeBody(t, expDec)
	artifact, ok := edm["artifact"].(map[string]any)
	if !ok || artifact["config_base64"] == "" || artifact["qr_png_base64"] == "" {
		t.Fatalf("export decision missing artifact: %v", edm)
	}
	filename := artifact["filename"].(string)
	base := strings.TrimSuffix(filename, ".conf")
	if filename == base || len(base) > 15 || !strings.Contains(base, "-awg-d-") || artifact["qr_available"] != true {
		t.Fatalf("bad export artifact metadata: %v", artifact)
	}
	// Артефакт остаётся доступен для MCP resources (бот не потребляет).
	if rec := env.request("GET", "/agent/v1/exports/"+eid, nil, raw, nil); rec.Code != http.StatusOK {
		t.Fatalf("artifact should remain for MCP resource: %d %s", rec.Code, rec.Body.String())
	}

	// Reject через Telegram.
	pid3 := env.createAndApply(sa, "awg", "direct")
	revPrep := env.request("POST", "/agent/v1/actions/revoke-profile", map[string]any{"profile_id": pid3}, raw, nil)
	rid := decodeBody(t, revPrep)["action_id"].(string)
	_ = env.request("POST", "/v1/bot/mcp/confirmations/claim", map[string]any{}, "", env.botHeaders(""))
	rej := env.request("POST", "/v1/bot/mcp/confirmations/decision", map[string]any{"action_id": rid, "decision": "reject"}, "", env.botHeaders("12345"))
	if rej.Code != http.StatusOK || decodeBody(t, rej)["action"].(map[string]any)["status"] != "rejected" {
		t.Fatalf("reject: %d %s", rej.Code, rej.Body.String())
	}
	p3, _ := env.st.GetProfile(t.Context(), pid3)
	if p3.Status != "active" {
		t.Fatalf("rejected revoke must not change profile: %s", p3.Status)
	}
}
