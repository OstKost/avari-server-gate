package app

import "testing"

func adminServiceHeaders(e *testEnv) map[string]string {
	return map[string]string{botAPIKeyHeader: deriveBotAPIKey(e.cfg.TelegramBotToken)}
}

func claimAdminNotification(t *testing.T, e *testEnv) (map[string]any, string) {
	t.Helper()
	rec := e.request("POST", "/v1/bot/admin/notifications/claim", nil, "", adminServiceHeaders(e))
	if rec.Code != 200 {
		t.Fatalf("claim admin notification: %d %s", rec.Code, rec.Body.String())
	}
	item, _ := decodeBody(t, rec)["item"].(map[string]any)
	if item == nil {
		t.Fatalf("no admin notification: %s", rec.Body.String())
	}
	id, _ := item["id"].(string)
	return item, id
}

func TestAdminNotificationsRegistrationAndRecoveryOTP(t *testing.T) {
	e := newEnv(t)
	e.cfg.TelegramBot.AllowedUserIDs = []int64{132058094}
	e.cfg.TelegramBot.Delivery = "poll"
	serviceHeaders := adminServiceHeaders(e)
	adminHeaders := map[string]string{
		botAPIKeyHeader:      deriveBotAPIKey(e.cfg.TelegramBotToken),
		telegramUserIDHeader: "132058094",
	}

	// Новая регистрация → уведомление админу с данными заявки.
	rec := e.request("POST", "/v1/auth/register", map[string]any{
		"login": "notify_new", "password": "EXAMPLE_ONLY_Pass_123", "note": "нужен доступ",
		"telegram_username": "notify_user", "telegram_user_id": "555000111",
	}, "", nil)
	if rec.Code != 201 {
		t.Fatalf("register: %d %s", rec.Code, rec.Body.String())
	}
	regBody := decodeBody(t, rec)
	newUserID := regBody["user_id"].(string)
	regID := regBody["registration"].(map[string]any)["registration_id"].(string)
	item, notifID := claimAdminNotification(t, e)
	if item["kind"] != "registration_new" || item["login"] != "notify_new" ||
		item["registration_id"] != regID || item["telegram_user_id"] != "132058094" {
		t.Fatalf("registration notification: %#v", item)
	}
	payload, _ := item["payload"].(map[string]any)
	if payload["note"] != "нужен доступ" || payload["telegram_username"] != "notify_user" {
		t.Fatalf("registration payload: %#v", payload)
	}
	if rec := e.request("POST", "/v1/bot/admin/notifications/"+notifID+"/sent", nil, "", serviceHeaders); rec.Code != 204 {
		t.Fatalf("ack registration notification: %d %s", rec.Code, rec.Body.String())
	}

	// Запрос сброса через канал admin → уведомление с кнопкой выдачи OTP.
	rec = e.request("POST", "/v1/auth/password/forgot", map[string]any{"login": "notify_new", "channel": "admin"}, "", nil)
	if rec.Code != 202 {
		t.Fatalf("forgot admin: %d %s", rec.Code, rec.Body.String())
	}
	item, notifID = claimAdminNotification(t, e)
	if item["kind"] != "password_reset_request" || item["user_id"] != newUserID || item["login"] != "notify_new" {
		t.Fatalf("password reset request notification: %#v", item)
	}
	if rec := e.request("POST", "/v1/bot/admin/notifications/"+notifID+"/sent", nil, "", serviceHeaders); rec.Code != 204 {
		t.Fatalf("ack reset request notification: %d", rec.Code)
	}
	// Бот по кнопке выдаёт OTP через admin bot API.
	rec = e.request("POST", "/v1/bot/admin/users/"+newUserID+"/reset-code", nil, "", adminHeaders)
	if rec.Code != 201 {
		t.Fatalf("bot issue reset code: %d %s", rec.Code, rec.Body.String())
	}
	botCode := decodeBody(t, rec)["code"].(string)
	if len(botCode) != 12 {
		t.Fatalf("bot reset code length: %q", botCode)
	}
	// Выданный код работает для смены пароля.
	rec = e.request("POST", "/v1/auth/password/reset", map[string]any{
		"login": "notify_new", "code": botCode, "new_password": "EXAMPLE_ONLY_NewPass_456",
	}, "", nil)
	if rec.Code != 200 {
		t.Fatalf("reset with bot code: %d %s", rec.Code, rec.Body.String())
	}

	// Выдача reset-code через web-админку тоже уведомляет админа (код зашифрован в outbox).
	admin := e.adminSession("admin_notify", "EXAMPLE_ONLY_AdminPassword_123")
	e.stepUp(&admin, "EXAMPLE_ONLY_AdminPassword_123")
	rec = e.request("POST", "/v1/admin/users/"+newUserID+"/reset-code", map[string]any{"confirm": true}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 201 {
		t.Fatalf("web reset-code: %d %s", rec.Code, rec.Body.String())
	}
	webCode := decodeBody(t, rec)["code"].(string)
	containsSecretLeak(e, webCode)
	assertCodeNotInDBFiles(t, e.dbPath, webCode)
	item, notifID = claimAdminNotification(t, e)
	if item["kind"] != "password_reset_otp" || item["code"] != webCode || item["login"] != "notify_new" {
		t.Fatalf("password reset OTP notification: %#v", item)
	}
	if rec := e.request("POST", "/v1/bot/admin/notifications/"+notifID+"/sent", nil, "", serviceHeaders); rec.Code != 204 {
		t.Fatalf("ack OTP notification: %d", rec.Code)
	}
	// После ack повторно уведомление не выдаётся.
	item, _ = func() (map[string]any, string) {
		rec := e.request("POST", "/v1/bot/admin/notifications/claim", nil, "", serviceHeaders)
		v, _ := decodeBody(t, rec)["item"].(map[string]any)
		return v, ""
	}()
	if item != nil {
		t.Fatalf("unexpected extra notification: %#v", item)
	}

	// Пользовательский OTP через Telegram-бота → информационное уведомление админу.
	u := e.seedUser("notify_tg", "EXAMPLE_ONLY_Pass_789", "user", "active", "777000333")
	rec = e.request("POST", "/v1/auth/password/forgot", map[string]any{"login": u.Login, "channel": "telegram_bot"}, "", nil)
	if rec.Code != 202 {
		t.Fatalf("forgot telegram: %d %s", rec.Code, rec.Body.String())
	}
	item, notifID = claimAdminNotification(t, e)
	if item["kind"] != "recovery_otp_sent" || item["login"] != "notify_tg" {
		t.Fatalf("recovery otp sent notification: %#v", item)
	}
	payload, _ = item["payload"].(map[string]any)
	if payload["telegram_user_id"] != "777000333" {
		t.Fatalf("recovery otp payload: %#v", payload)
	}
	if rec := e.request("POST", "/v1/bot/admin/notifications/"+notifID+"/sent", nil, "", serviceHeaders); rec.Code != 204 {
		t.Fatalf("ack recovery otp notification: %d", rec.Code)
	}
}
