package app

import (
	"testing"
	"time"
)

func TestFirstVisitNotifications(t *testing.T) {
	e := newEnv(t)
	e.cfg.TelegramBot.AllowedUserIDs = []int64{132058094}
	user := e.seedUser("visit_user", "EXAMPLE_ONLY_Password_123", "user", "active", "777000111")
	sess := e.login("visit_user", "EXAMPLE_ONLY_Password_123")

	// Первый вход в веб-кабинет фиксируется и создаёт уведомление администраторам.
	rec := e.request("POST", "/v1/me/visits", map[string]any{"surface": "cabinet"}, sess.Access, nil)
	if rec.Code != 200 {
		t.Fatalf("cabinet visit: %d %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if body["surface"] != "cabinet" || body["first_visit"] != true {
		t.Fatalf("cabinet visit response: %#v", body)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("visit response Cache-Control = %q", cc)
	}
	item, notifID := claimAdminNotification(t, e)
	if item["kind"] != "cabinet_first_visit" || item["login"] != "visit_user" || item["user_id"] != user.ID {
		t.Fatalf("cabinet first visit notification: %#v", item)
	}
	payload, _ := item["payload"].(map[string]any)
	if payload["surface"] != "cabinet" || payload["telegram_user_id"] != "777000111" {
		t.Fatalf("cabinet visit payload: %#v", payload)
	}
	if rec := e.request("POST", "/v1/bot/admin/notifications/"+notifID+"/sent", nil, "", adminServiceHeaders(e)); rec.Code != 204 {
		t.Fatalf("ack cabinet visit notification: %d %s", rec.Code, rec.Body.String())
	}

	// Повторный вход не создаёт нового уведомления и не меняет время первого визита.
	e.advance(time.Minute)
	rec = e.request("POST", "/v1/me/visits", map[string]any{"surface": "cabinet"}, sess.Access, nil)
	if rec.Code != 200 || decodeBody(t, rec)["first_visit"] != false {
		t.Fatalf("repeat cabinet visit: %d %s", rec.Code, rec.Body.String())
	}
	stored, err := e.st.GetUserByID(t.Context(), user.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.CabinetFirstSeenAt == nil || !stored.CabinetFirstSeenAt.Equal(e.now.Add(-time.Minute)) {
		t.Fatalf("cabinet first seen at = %v", stored.CabinetFirstSeenAt)
	}

	// Первое открытие TMA — отдельное событие и отдельное уведомление.
	rec = e.request("POST", "/v1/me/visits", map[string]any{"surface": "tma"}, sess.Access, nil)
	if rec.Code != 200 || decodeBody(t, rec)["first_visit"] != true {
		t.Fatalf("tma visit: %d %s", rec.Code, rec.Body.String())
	}
	item, notifID = claimAdminNotification(t, e)
	if item["kind"] != "tma_first_visit" || item["login"] != "visit_user" {
		t.Fatalf("tma first visit notification: %#v", item)
	}
	if rec := e.request("POST", "/v1/bot/admin/notifications/"+notifID+"/sent", nil, "", adminServiceHeaders(e)); rec.Code != 204 {
		t.Fatalf("ack tma visit notification: %d", rec.Code)
	}
	rec = e.request("POST", "/v1/me/visits", map[string]any{"surface": "tma"}, sess.Access, nil)
	if rec.Code != 200 || decodeBody(t, rec)["first_visit"] != false {
		t.Fatalf("repeat tma visit: %d %s", rec.Code, rec.Body.String())
	}

	// Администратор отмечает свои визиты, но уведомления о них не создаются.
	admin := e.adminSession("visit_admin", "EXAMPLE_ONLY_AdminPassword_123")
	rec = e.request("POST", "/v1/me/visits", map[string]any{"surface": "cabinet"}, admin.Access, nil)
	if rec.Code != 200 || decodeBody(t, rec)["first_visit"] != true {
		t.Fatalf("admin cabinet visit: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.request("POST", "/v1/me/visits", map[string]any{"surface": "tma"}, admin.Access, nil)
	if rec.Code != 200 || decodeBody(t, rec)["first_visit"] != true {
		t.Fatalf("admin tma visit: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.request("POST", "/v1/bot/admin/notifications/claim", nil, "", adminServiceHeaders(e))
	if rec.Code != 200 || decodeBody(t, rec)["item"] != nil {
		t.Fatalf("unexpected notification after admin visits: %d %s", rec.Code, rec.Body.String())
	}

	// Pending-пользователь не может отметить вход; поверхность валидируется.
	pending := e.seedUser("pending_visit", "EXAMPLE_ONLY_Password_123", "user", "pending_approval", "")
	pendingSess := e.login("pending_visit", "EXAMPLE_ONLY_Password_123")
	rec = e.request("POST", "/v1/me/visits", map[string]any{"surface": "cabinet"}, pendingSess.Access, nil)
	if rec.Code != 403 || errCode(decodeBody(t, rec)) != "APPROVAL_REQUIRED" {
		t.Fatalf("pending user visit: %d %s", rec.Code, rec.Body.String())
	}
	if stored, err := e.st.GetUserByID(t.Context(), pending.ID); err != nil || stored.CabinetFirstSeenAt != nil {
		t.Fatalf("pending user first visit must not be marked: %#v %v", stored, err)
	}
	rec = e.request("POST", "/v1/me/visits", map[string]any{"surface": "unknown"}, sess.Access, nil)
	if rec.Code != 400 || errCode(decodeBody(t, rec)) != "VALIDATION_ERROR" {
		t.Fatalf("invalid surface: %d %s", rec.Code, rec.Body.String())
	}
}
