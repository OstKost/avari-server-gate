package app

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"avari-control-plane/internal/store"
)

func botServiceHeaders(token string) map[string]string {
	return map[string]string{"X-Avari-Bot-Key": deriveBotAPIKey(token)}
}

func botUserHeaders(token, tgID string) map[string]string {
	return map[string]string{
		"X-Avari-Bot-Key":    deriveBotAPIKey(token),
		"X-Telegram-User-Id": tgID,
	}
}

func (e *testEnv) seedTelegramUser(login, password, role, tgID string) (session, *store.User) {
	e.t.Helper()
	u := e.seedUser(login, password, role, "active", tgID)
	return e.login(login, password), u
}

func (e *testEnv) requestStepUpOTP(s session, summary string) (string, *httptest.ResponseRecorder) {
	e.t.Helper()
	rec := e.request("POST", "/v1/auth/step-up/otp", map[string]any{"summary": summary}, s.Access, nil)
	if rec.Code != 201 {
		e.t.Fatalf("request step-up OTP: %d %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(e.t, rec)
	id, _ := body["challenge_id"].(string)
	if id == "" {
		e.t.Fatalf("empty challenge_id: %v", body)
	}
	return id, rec
}

func (e *testEnv) verifyStepUpCode(s *session, challengeID, code string) *httptest.ResponseRecorder {
	e.t.Helper()
	rec := e.request("POST", "/v1/auth/step-up", map[string]any{
		"method": "telegram_otp", "challenge_id": challengeID, "code": code,
	}, s.Access, nil)
	if rec.Code == 200 {
		m := decodeBody(e.t, rec)
		s.Access = m["access_token"].(string)
	}
	return rec
}

func TestStepUpOTPDirectCodeFlowAndWindow(t *testing.T) {
	e := newEnv(t)
	e.cfg.MCP.Enabled = true
	e.cfg.TelegramBot.Username = "AvariKeysBot"
	e.addNode("bree", "Bree", "NL", false, "healthy", capDirect("awg", 100))
	s, u := e.seedTelegramUser("otp_user", "EXAMPLE_ONLY_Password_123", "user", "777000111")
	if u.TelegramUserID == nil || *u.TelegramUserID != "777000111" {
		t.Fatalf("telegram not seeded: %+v", u)
	}
	profileID := e.createAndApply(s, "awg", "direct")
	e.advance(11 * time.Minute)

	// Просмотр секрета, создание MCP-токена, passkey и привязка Telegram не требуют свежего step-up.
	rec := e.request("POST", "/v1/profiles/"+profileID+"/secret", nil, s.Access, nil)
	if rec.Code != 200 {
		t.Fatalf("secret without fresh step-up must be allowed: %d %s", rec.Code, rec.Body.String())
	}
	rev1 := int64(e.getProfileAs(s.Access, profileID)["revision"].(float64))
	if rec := e.request("POST", "/v1/me/mcp/tokens", map[string]any{"name": "agent"}, s.Access, nil); rec.Code != 201 {
		t.Fatalf("mcp token create without fresh step-up must be allowed: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.request("POST", "/v1/auth/passkey/register/options", map[string]any{"label": "Security key"}, s.Access, nil); rec.Code != 200 {
		t.Fatalf("passkey register options without fresh step-up must be allowed: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.request("POST", "/v1/me/telegram/link-code", map[string]any{}, s.Access, nil); rec.Code != 201 {
		t.Fatalf("telegram link code without fresh step-up must be allowed: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.request("POST", "/v1/me/telegram/link-token", map[string]any{}, s.Access, nil); rec.Code != 201 {
		t.Fatalf("telegram deep link without fresh step-up must be allowed: %d %s", rec.Code, rec.Body.String())
	}
	// Ротация и отзыв ключа требуют свежего step-up.
	if rec := e.request("POST", "/v1/profiles/"+profileID+"/rotate", map[string]any{"expected_revision": rev1}, s.Access, map[string]string{"Idempotency-Key": newID()}); rec.Code != 403 || errCode(decodeBody(t, rec)) != "STEP_UP_REQUIRED" {
		t.Fatalf("rotate without fresh step-up: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.request("POST", "/v1/profiles/"+profileID+"/revoke", map[string]any{"expected_revision": rev1}, s.Access, map[string]string{"Idempotency-Key": newID()}); rec.Code != 403 || errCode(decodeBody(t, rec)) != "STEP_UP_REQUIRED" {
		t.Fatalf("revoke without fresh step-up: %d %s", rec.Code, rec.Body.String())
	}

	challengeID, _ := e.requestStepUpOTP(s, "Отзыв ключа")
	if len(e.notifier.stepUpCodes) != 1 {
		t.Fatalf("expected direct telegram step-up message, got %d", len(e.notifier.stepUpCodes))
	}
	code := e.notifier.stepUpCodes[0]
	if len(code) != 6 {
		t.Fatalf("code = %q, want 6 digits", code)
	}
	if e.notifier.stepUpSummaries[0] != "Отзыв ключа" {
		t.Fatalf("summary = %q", e.notifier.stepUpSummaries[0])
	}
	if e.notifier.stepUpChallenges[0] != challengeID {
		t.Fatalf("message challenge id mismatch")
	}

	// Неверный код сохраняет сообщение активным.
	wrong := "000000"
	if wrong == code {
		wrong = "999999"
	}
	rec = e.verifyStepUpCode(&s, challengeID, wrong)
	if rec.Code != 401 || errCode(decodeBody(t, rec)) != "INVALID_CODE" {
		t.Fatalf("wrong code: %d %s", rec.Code, rec.Body.String())
	}
	if len(e.notifier.failedMessages) != 0 || len(e.notifier.deletedMessages) != 0 {
		t.Fatalf("message must stay active after one wrong attempt")
	}
	statusRec := e.request("GET", "/v1/auth/step-up/otp/"+challengeID, nil, s.Access, nil)
	if statusRec.Code != 200 || decodeBody(t, statusRec)["status"] != "pending" {
		t.Fatalf("status after wrong code: %d %s", statusRec.Code, statusRec.Body.String())
	}

	rec = e.verifyStepUpCode(&s, challengeID, code)
	if rec.Code != 200 {
		t.Fatalf("correct code: %d %s", rec.Code, rec.Body.String())
	}
	if len(e.notifier.deletedMessages) != 1 {
		t.Fatalf("message must be deleted on success, deleted=%v", e.notifier.deletedMessages)
	}
	if !strings.HasSuffix(e.notifier.deletedMessages[0], ":1") {
		t.Fatalf("deleted message = %v", e.notifier.deletedMessages)
	}
	statusRec = e.request("GET", "/v1/auth/step-up/otp/"+challengeID, nil, s.Access, nil)
	if statusRec.Code != 200 || decodeBody(t, statusRec)["status"] != "consumed" {
		t.Fatalf("status after success: %d %s", statusRec.Code, statusRec.Body.String())
	}

	// Свежий step-up открывает ротацию и отзыв.
	if rec := e.request("POST", "/v1/profiles/"+profileID+"/rotate", map[string]any{"expected_revision": rev1}, s.Access, map[string]string{"Idempotency-Key": newID()}); rec.Code != 202 {
		t.Fatalf("rotate with fresh step-up: %d %s", rec.Code, rec.Body.String())
	}
	e.processOnce()
	rev1 = int64(e.getProfileAs(s.Access, profileID)["revision"].(float64))
	if rec := e.request("POST", "/v1/profiles/"+profileID+"/revoke", map[string]any{"expected_revision": rev1}, s.Access, map[string]string{"Idempotency-Key": newID()}); rec.Code != 202 {
		t.Fatalf("revoke with fresh step-up: %d %s", rec.Code, rec.Body.String())
	}
	e.processOnce()

	// Внутри 10-минутного окна отзыв проходит без нового подтверждения.
	profile2 := e.createAndApply(s, "awg", "direct")
	rev2 := int64(e.getProfileAs(s.Access, profile2)["revision"].(float64))
	e.advance(9 * time.Minute)
	if rec := e.request("POST", "/v1/profiles/"+profile2+"/revoke", map[string]any{"expected_revision": rev2}, s.Access, map[string]string{"Idempotency-Key": newID()}); rec.Code != 202 {
		t.Fatalf("revoke at 9m inside 10m window: %d %s", rec.Code, rec.Body.String())
	}
	e.processOnce()

	// После 10 минут отзыв снова требует step-up.
	profile3 := e.createAndApply(s, "awg", "direct")
	rev3 := int64(e.getProfileAs(s.Access, profile3)["revision"].(float64))
	e.advance(2 * time.Minute)
	rec = e.request("POST", "/v1/profiles/"+profile3+"/revoke", map[string]any{"expected_revision": rev3}, s.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 403 || errCode(decodeBody(t, rec)) != "STEP_UP_REQUIRED" {
		t.Fatalf("revoke after 10m must require step-up: %d %s", rec.Code, rec.Body.String())
	}
}

func TestMCPActionStepUpForRotateAndRevoke(t *testing.T) {
	e := newEnv(t)
	e.cfg.MCP.Enabled = true
	e.addNode("bree", "Bree", "NL", false, "healthy", capDirect("awg", 100))
	e.seedUser("mcp_stepup", "EXAMPLE_ONLY_Password_123", "user", "active", "")
	s := e.login("mcp_stepup", "EXAMPLE_ONLY_Password_123")
	profileID := e.createAndApply(s, "awg", "direct")
	rec := e.request("POST", "/v1/me/mcp/tokens", map[string]any{"name": "agent"}, s.Access, nil)
	if rec.Code != 201 {
		t.Fatalf("create mcp token: %d %s", rec.Code, rec.Body.String())
	}
	raw := decodeBody(t, rec)["token"].(string)
	e.advance(11 * time.Minute)

	prepare := func(tool, body string) string {
		e.t.Helper()
		rec := e.request("POST", "/agent/v1/actions/"+tool, json.RawMessage(body), raw, nil)
		if rec.Code != 201 && rec.Code != 200 {
			e.t.Fatalf("prepare %s: %d %s", tool, rec.Code, rec.Body.String())
		}
		return decodeBody(e.t, rec)["action_id"].(string)
	}
	approve := func(actionID string) *httptest.ResponseRecorder {
		e.t.Helper()
		return e.request("POST", "/v1/me/mcp/actions/"+actionID+"/approve", nil, s.Access, nil)
	}

	// Ротация требует свежего step-up.
	rotID := prepare("rotate-profile", `{"profile_id":"`+profileID+`","reason":"test"}`)
	if rec := approve(rotID); rec.Code != 403 || errCode(decodeBody(t, rec)) != "STEP_UP_REQUIRED" {
		t.Fatalf("rotate action without fresh step-up: %d %s", rec.Code, rec.Body.String())
	}

	// Экспорт не требует свежего step-up.
	expID := prepare("export-profile", `{"profile_id":"`+profileID+`"}`)
	if rec := approve(expID); rec.Code != 200 {
		t.Fatalf("export action without fresh step-up must be allowed: %d %s", rec.Code, rec.Body.String())
	}

	// Отзыв требует свежего step-up.
	revID := prepare("revoke-profile", `{"profile_id":"`+profileID+`","reason":"test"}`)
	if rec := approve(revID); rec.Code != 403 || errCode(decodeBody(t, rec)) != "STEP_UP_REQUIRED" {
		t.Fatalf("revoke action without fresh step-up: %d %s", rec.Code, rec.Body.String())
	}
}

func TestStepUpOTPButtonConfirmAndWrongTelegram(t *testing.T) {
	e := newEnv(t)
	s, _ := e.seedTelegramUser("button_user", "EXAMPLE_ONLY_Password_123", "user", "777000222")
	challengeID, _ := e.requestStepUpOTP(s, "Отзыв ключа")
	headers := botUserHeaders(e.cfg.TelegramBotToken, "777000222")
	rec := e.request("POST", "/v1/bot/step-up/confirm", map[string]any{"challenge_id": challengeID}, "", headers)
	if rec.Code != 200 || decodeBody(t, rec)["confirmed"] != true {
		t.Fatalf("bot confirm: %d %s", rec.Code, rec.Body.String())
	}
	statusRec := e.request("GET", "/v1/auth/step-up/otp/"+challengeID, nil, s.Access, nil)
	if statusRec.Code != 200 || decodeBody(t, statusRec)["status"] != "confirmed" {
		t.Fatalf("status after button: %d %s", statusRec.Code, statusRec.Body.String())
	}
	rec = e.request("POST", "/v1/auth/step-up", map[string]any{"method": "telegram_confirm", "challenge_id": challengeID}, s.Access, nil)
	if rec.Code != 200 {
		t.Fatalf("telegram_confirm step-up: %d %s", rec.Code, rec.Body.String())
	}
	s.Access = decodeBody(t, rec)["access_token"].(string)

	// Кнопку нельзя подтвердить чужим Telegram ID.
	challengeID2, _ := e.requestStepUpOTP(s, "Второе действие")
	rec = e.request("POST", "/v1/bot/step-up/confirm", map[string]any{"challenge_id": challengeID2}, "", botUserHeaders(e.cfg.TelegramBotToken, "777000999"))
	if rec.Code != 403 {
		t.Fatalf("foreign telegram confirm: %d %s", rec.Code, rec.Body.String())
	}
}

func TestStepUpOTPSupersedeTimeoutAndAttempts(t *testing.T) {
	e := newEnv(t)
	s, _ := e.seedTelegramUser("cleanup_user", "EXAMPLE_ONLY_Password_123", "user", "777000333")
	firstID, _ := e.requestStepUpOTP(s, "Первое")
	secondID, _ := e.requestStepUpOTP(s, "Второе")
	if firstID == secondID {
		t.Fatal("second request must create a new challenge")
	}
	if len(e.notifier.failedMessages) != 1 {
		t.Fatalf("superseded message must be replaced with failure, got %v", e.notifier.failedMessages)
	}
	statusRec := e.request("GET", "/v1/auth/step-up/otp/"+firstID, nil, s.Access, nil)
	if statusRec.Code != 200 || decodeBody(t, statusRec)["status"] != "cancelled" {
		t.Fatalf("superseded challenge status: %d %s", statusRec.Code, statusRec.Body.String())
	}
	e.advance(11 * time.Minute)
	if err := e.app.ExpireStepUpOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(e.notifier.failedMessages) != 2 {
		t.Fatalf("timed out message must be replaced with failure, got %v", e.notifier.failedMessages)
	}
	statusRec = e.request("GET", "/v1/auth/step-up/otp/"+secondID, nil, s.Access, nil)
	if statusRec.Code != 200 || decodeBody(t, statusRec)["status"] != "expired" {
		t.Fatalf("expired challenge status: %d %s", statusRec.Code, statusRec.Body.String())
	}

	// 5 неверных попыток переводят заявку в failed и заменяют сообщение.
	thirdID, _ := e.requestStepUpOTP(s, "Третье")
	code := e.notifier.stepUpCodes[len(e.notifier.stepUpCodes)-1]
	wrong := "000000"
	if wrong == code {
		wrong = "999999"
	}
	for i := 0; i < stepUpMaxAttempts; i++ {
		rec := e.verifyStepUpCode(&s, thirdID, wrong)
		if rec.Code != 401 {
			t.Fatalf("wrong attempt %d: %d %s", i+1, rec.Code, rec.Body.String())
		}
	}
	if len(e.notifier.failedMessages) != 3 {
		t.Fatalf("exhausted attempts must replace message, got %v", e.notifier.failedMessages)
	}
	statusRec = e.request("GET", "/v1/auth/step-up/otp/"+thirdID, nil, s.Access, nil)
	if statusRec.Code != 200 || decodeBody(t, statusRec)["status"] != "failed" {
		t.Fatalf("failed challenge status: %d %s", statusRec.Code, statusRec.Body.String())
	}
}

func TestStepUpOTPPollDeliveryAndMessageActions(t *testing.T) {
	e := newEnv(t)
	e.cfg.TelegramBot.Delivery = "poll"
	s, _ := e.seedTelegramUser("poll_user", "EXAMPLE_ONLY_Password_123", "user", "777000444")
	challengeID, _ := e.requestStepUpOTP(s, "Экспорт ключа")
	if len(e.notifier.stepUpCodes) != 0 {
		t.Fatalf("poll mode must not send directly")
	}
	claimHeaders := botServiceHeaders(e.cfg.TelegramBotToken)
	rec := e.request("POST", "/v1/bot/step-up/claim", nil, "", claimHeaders)
	if rec.Code != 200 {
		t.Fatalf("claim: %d %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	item, _ := body["item"].(map[string]any)
	if item == nil || item["challenge_id"] != challengeID || item["code"] == "" {
		t.Fatalf("claim item: %v", body)
	}
	code := item["code"].(string)
	rec = e.request("POST", "/v1/bot/step-up/"+challengeID+"/sent", map[string]any{"message_id": 55}, "", claimHeaders)
	if rec.Code != 204 {
		t.Fatalf("ack sent: %d %s", rec.Code, rec.Body.String())
	}
	ch, err := e.st.GetStepUpChallenge(context.Background(), challengeID)
	if err != nil || ch.MessageID != "55" || ch.MessageChatID != "777000444" {
		t.Fatalf("stored message id: %+v %v", ch, err)
	}
	rec = e.verifyStepUpCode(&s, challengeID, code)
	if rec.Code != 200 {
		t.Fatalf("poll code verify: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.request("POST", "/v1/bot/message-actions/claim", nil, "", claimHeaders)
	if rec.Code != 200 {
		t.Fatalf("claim action: %d %s", rec.Code, rec.Body.String())
	}
	action, _ := decodeBody(t, rec)["item"].(map[string]any)
	if action == nil || action["action"] != "delete" || action["message_id"] != "55" || action["chat_id"] != "777000444" {
		t.Fatalf("message action: %v", decodeBody(t, rec))
	}
	actionID := action["id"].(string)
	rec = e.request("POST", "/v1/bot/message-actions/"+actionID+"/done", nil, "", claimHeaders)
	if rec.Code != 204 {
		t.Fatalf("ack action: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.request("POST", "/v1/bot/message-actions/claim", nil, "", claimHeaders)
	if decodeBody(t, rec)["item"] != nil {
		t.Fatalf("unexpected second action: %v", decodeBody(t, rec))
	}
}

func TestStepUpOTPRequiresLinkedTelegramAndCipher(t *testing.T) {
	e := newEnv(t)
	s, _ := e.seedTelegramUser("nolink_user", "EXAMPLE_ONLY_Password_123", "user", "")
	rec := e.request("POST", "/v1/auth/step-up/otp", nil, s.Access, nil)
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "TELEGRAM_NOT_LINKED" {
		t.Fatalf("unlinked telegram: %d %s", rec.Code, rec.Body.String())
	}
	// Код не попадает в БД/логи/аудит в открытом виде.
	s2, _ := e.seedTelegramUser("audit_user", "EXAMPLE_ONLY_Password_123", "user", "777000555")
	_, _ = e.requestStepUpOTP(s2, "Проверка аудита")
	code := e.notifier.stepUpCodes[len(e.notifier.stepUpCodes)-1]
	if strings.Contains(e.logBuf.String(), code) {
		t.Fatalf("step-up code leaked into logs")
	}
	events, _, err := e.st.ListAudit(context.Background(), store.AuditFilter{Action: "auth.step_up_request", Limit: 10})
	if err != nil || len(events) == 0 {
		t.Fatalf("missing step-up request audit: %v %v", events, err)
	}
	for _, ev := range events {
		if strings.Contains(ev.MetadataJSON, code) {
			t.Fatalf("step-up code leaked into audit")
		}
	}
	// Код в БД хранится только как keyed-hash.
	ch, err := e.st.GetStepUpChallenge(context.Background(), e.notifier.stepUpChallenges[len(e.notifier.stepUpChallenges)-1])
	if err != nil || ch.CodeHash == code || len(ch.CodeHash) != 64 {
		t.Fatalf("code hash storage: %+v %v", ch, err)
	}
	if ch.CodeHash != e.app.stepUpCodeHash(ch.ID, code) {
		t.Fatalf("code hash mismatch")
	}
}
