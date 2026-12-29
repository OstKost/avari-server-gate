package app

import (
	"strconv"
	"strings"
	"testing"

	"avari-control-plane/internal/store"
)

const testBotAdminID = int64(132058094)

func (e *testEnv) enableBotAdmin(ids ...int64) string {
	e.t.Helper()
	e.cfg.TelegramBot.AllowedUserIDs = ids
	return deriveBotAPIKey(e.cfg.TelegramBotToken)
}

func botAdminHeaders(key string, tgID int64) map[string]string {
	headers := map[string]string{botAPIKeyHeader: key}
	if tgID != 0 {
		headers[telegramUserIDHeader] = strconv.FormatInt(tgID, 10)
	}
	return headers
}

func TestBotAdminAuthAndAllowlist(t *testing.T) {
	e := newEnv(t)
	key := e.enableBotAdmin(testBotAdminID)

	rec := e.request("GET", "/v1/bot/admin/status", nil, "", nil)
	if rec.Code != 401 || errCode(decodeBody(t, rec)) != "UNAUTHENTICATED" {
		t.Fatalf("missing bot key: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.request("GET", "/v1/bot/admin/status", nil, "", botAdminHeaders("wrong-key", testBotAdminID))
	if rec.Code != 401 {
		t.Fatalf("wrong bot key: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.request("GET", "/v1/bot/admin/status", nil, "", botAdminHeaders(key, 0))
	if rec.Code != 400 || errCode(decodeBody(t, rec)) != "VALIDATION_ERROR" {
		t.Fatalf("missing telegram id: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.request("GET", "/v1/bot/admin/status", nil, "", botAdminHeaders(key, 100000001))
	if rec.Code != 403 || errCode(decodeBody(t, rec)) != "BOT_ADMIN_FORBIDDEN" {
		t.Fatalf("non-allowlisted telegram id: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.request("GET", "/v1/bot/admin/status", nil, "", botAdminHeaders(key, testBotAdminID))
	if rec.Code != 200 {
		t.Fatalf("allowed telegram id: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(e.logBuf.String(), key) {
		t.Fatal("bot API key leaked to logs")
	}
}

func TestBotAdminStatusAndPendingRegistrations(t *testing.T) {
	e := newEnv(t)
	key := e.enableBotAdmin(testBotAdminID)
	e.addNode("alpha", "Alpha", "NL", false, "healthy", capDirect("awg", 10))
	e.addNode("beta", "Beta", "DE", false, "unhealthy", capDirect("awg", 10))
	_, reg1 := e.register("pending_one", "EXAMPLE_ONLY_Password_123")
	_, reg2 := e.register("pending_two", "EXAMPLE_ONLY_Password_123")

	rec := e.request("GET", "/v1/bot/admin/status", nil, "", botAdminHeaders(key, testBotAdminID))
	if rec.Code != 200 {
		t.Fatalf("status: %d %s", rec.Code, rec.Body.String())
	}
	status := decodeBody(t, rec)
	if status["status"] != "ok" || status["pending_registrations"].(float64) != 2 {
		t.Fatalf("status body: %#v", status)
	}
	nodes := status["nodes"].(map[string]any)
	if nodes["healthy"].(float64) != 1 || nodes["unhealthy"].(float64) != 1 || nodes["total"].(float64) != 2 {
		t.Fatalf("node counters: %#v", nodes)
	}

	rec = e.request("GET", "/v1/bot/admin/registrations", nil, "", botAdminHeaders(key, testBotAdminID))
	if rec.Code != 200 {
		t.Fatalf("registrations: %d %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if body["pending_total"].(float64) != 2 {
		t.Fatalf("pending_total: %#v", body)
	}
	items := body["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("items: %#v", items)
	}
	seen := map[string]bool{}
	for _, raw := range items {
		item := raw.(map[string]any)
		seen[item["registration_id"].(string)] = true
		if item["status"] != "pending" {
			t.Fatalf("item status: %#v", item)
		}
	}
	if !seen[reg1] || !seen[reg2] {
		t.Fatalf("registration ids missing: %#v", seen)
	}
	if strings.Contains(rec.Body.String(), "password") || strings.Contains(rec.Body.String(), "EXAMPLE_ONLY_Password_123") {
		t.Fatalf("registration list leaked secrets: %s", rec.Body.String())
	}
}

func TestBotAdminApproveRegistration(t *testing.T) {
	e := newEnv(t)
	key := e.enableBotAdmin(testBotAdminID)
	e.addNode("alpha", "Alpha", "NL", false, "healthy", capDirect("awg", 10))
	userID, regID := e.register("bot_approve", "EXAMPLE_ONLY_Password_123")

	rec := e.request("POST", "/v1/bot/admin/registrations/"+regID+"/approve", map[string]any{"note": "ok from bot", "group_ids": []string{e.testGroupID()}}, "", botAdminHeaders(key, testBotAdminID))
	if rec.Code != 202 {
		t.Fatalf("approve: %d %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	reg := body["registration"].(map[string]any)
	if reg["status"] != "approved" || reg["decided_by"] != "telegram:132058094" || reg["reason"] != "ok from bot" {
		t.Fatalf("approve response: %#v", body)
	}
	bootstrap := body["bootstrap"].(map[string]any)
	if bootstrap["status"] != "provisioning" || body["operation_id"] == nil {
		t.Fatalf("bootstrap: %#v", body)
	}
	user, err := e.st.GetUserByID(t.Context(), userID)
	if err != nil || user.Status != "active" {
		t.Fatalf("user not active: %+v %v", user, err)
	}
	events, _, err := e.st.ListAudit(t.Context(), store.AuditFilter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ev := range events {
		if ev.Action == "registration.approve" && ev.ActorID == "telegram:132058094" && ev.ActorRole == "admin" {
			found = true
		}
	}
	if !found {
		t.Fatalf("approve audit with telegram actor not found: %#v", events)
	}
	rec = e.request("POST", "/v1/bot/admin/registrations/"+regID+"/approve", map[string]any{}, "", botAdminHeaders(key, testBotAdminID))
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "REGISTRATION_ALREADY_DECIDED" {
		t.Fatalf("second approve: %d %s", rec.Code, rec.Body.String())
	}
}

func TestBotAdminRejectRegistrationAndValidation(t *testing.T) {
	e := newEnv(t)
	key := e.enableBotAdmin(testBotAdminID)
	userID, regID := e.register("bot_reject", "EXAMPLE_ONLY_Password_123")

	rec := e.request("POST", "/v1/bot/admin/registrations/"+regID+"/reject", map[string]any{"reason": "  "}, "", botAdminHeaders(key, testBotAdminID))
	if rec.Code != 400 || errCode(decodeBody(t, rec)) != "VALIDATION_ERROR" {
		t.Fatalf("reject without reason: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.request("POST", "/v1/bot/admin/registrations/"+regID+"/reject", map[string]any{"reason": "нет мест"}, "", botAdminHeaders(key, testBotAdminID))
	if rec.Code != 200 {
		t.Fatalf("reject: %d %s", rec.Code, rec.Body.String())
	}
	reg := decodeBody(t, rec)["registration"].(map[string]any)
	if reg["status"] != "rejected" || reg["reason"] != "нет мест" || reg["decided_by"] != "telegram:132058094" {
		t.Fatalf("reject response: %#v", reg)
	}
	user, err := e.st.GetUserByID(t.Context(), userID)
	if err != nil || user.Status != "rejected" {
		t.Fatalf("user not rejected: %+v %v", user, err)
	}
	rec = e.request("POST", "/v1/bot/admin/registrations/"+regID+"/reject", map[string]any{"reason": "again"}, "", botAdminHeaders(key, testBotAdminID))
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "REGISTRATION_ALREADY_DECIDED" {
		t.Fatalf("second reject: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.request("POST", "/v1/bot/admin/registrations/does-not-exist/approve", map[string]any{}, "", botAdminHeaders(key, testBotAdminID))
	if rec.Code != 404 || errCode(decodeBody(t, rec)) != "REGISTRATION_NOT_FOUND" {
		t.Fatalf("unknown registration: %d %s", rec.Code, rec.Body.String())
	}
}
