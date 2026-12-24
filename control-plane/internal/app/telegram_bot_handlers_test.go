package app

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

func (e *testEnv) botOnlyHeaders(tgID int64) map[string]string {
	e.t.Helper()
	return map[string]string{
		botAPIKeyHeader:      deriveBotAPIKey(e.cfg.TelegramBotToken),
		telegramUserIDHeader: strconv.FormatInt(tgID, 10),
	}
}

func TestDeepLinkTelegramLinkTicket(t *testing.T) {
	e := newEnv(t)
	e.cfg.TelegramBot.Username = "AvariKeysBot"
	u := e.seedUser("deeplink_user", "EXAMPLE_ONLY_Password_123", "user", "active", "")
	s := e.login("deeplink_user", "EXAMPLE_ONLY_Password_123")

	rec := e.request("POST", "/v1/me/telegram/link-token", map[string]any{}, s.Access, nil)
	if rec.Code != 201 {
		t.Fatalf("link-token: %d %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	deepLink, _ := body["deep_link"].(string)
	token, _ := body["token"].(string)
	if !strings.HasPrefix(deepLink, "https://t.me/AvariKeysBot?start=link_") || !strings.Contains(deepLink, token) || token == "" {
		t.Fatalf("deep link response: %#v", body)
	}
	// Токен в БД не хранится в открытом виде.
	if got, _ := e.st.GetUserByTelegramID(t.Context(), "132058094"); got != nil {
		t.Fatal("telegram id linked before claim")
	}

	const tgID = int64(132058094)
	rec = e.request("POST", "/v1/bot/telegram/link/claim", map[string]any{"token": token}, "", e.botOnlyHeaders(tgID))
	if rec.Code != 200 {
		t.Fatalf("claim: %d %s", rec.Code, rec.Body.String())
	}
	claim := decodeBody(t, rec)
	if claim["linked"] != true || claim["login"] != "deeplink_user" || claim["telegram_user_id"] != "132058094" {
		t.Fatalf("claim body: %#v", claim)
	}
	linked, err := e.st.GetUserByTelegramID(t.Context(), "132058094")
	if err != nil || linked.ID != u.ID {
		t.Fatalf("telegram not linked: %+v %v", linked, err)
	}
	// Повторный claim того же токена невозможен.
	rec = e.request("POST", "/v1/bot/telegram/link/claim", map[string]any{"token": token}, "", e.botOnlyHeaders(tgID))
	if rec.Code != 404 || errCode(decodeBody(t, rec)) != "LINK_TOKEN_INVALID" {
		t.Fatalf("token reuse: %d %s", rec.Code, rec.Body.String())
	}

	// Другой аккаунт не может привязать уже занятый Telegram ID.
	e.seedUser("deeplink_other", "EXAMPLE_ONLY_Password_123", "user", "active", "")
	other := e.login("deeplink_other", "EXAMPLE_ONLY_Password_123")
	rec = e.request("POST", "/v1/me/telegram/link-token", map[string]any{}, other.Access, nil)
	if rec.Code != 201 {
		t.Fatalf("second link-token: %d %s", rec.Code, rec.Body.String())
	}
	otherToken := decodeBody(t, rec)["token"].(string)
	rec = e.request("POST", "/v1/bot/telegram/link/claim", map[string]any{"token": otherToken}, "", e.botOnlyHeaders(tgID))
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "TELEGRAM_ALREADY_LINKED" {
		t.Fatalf("already linked conflict: %d %s", rec.Code, rec.Body.String())
	}
	if !hasString(e.auditActions(), "telegram.link_token_created") || countString(e.auditActions(), "auth.telegram_link") != 1 {
		t.Fatalf("audit actions: %v", e.auditActions())
	}
}

func TestDeepLinkTelegramLoginFlow(t *testing.T) {
	e := newEnv(t)
	e.cfg.TelegramBot.Username = "AvariKeysBot"
	e.seedUser("bot_login_user", "EXAMPLE_ONLY_Password_123", "admin", "active", "132058094")
	const tgID = int64(132058094)

	rec := e.request("POST", "/v1/auth/telegram/bot/start", map[string]any{}, "", nil)
	if rec.Code != 201 {
		t.Fatalf("bot login start: %d %s", rec.Code, rec.Body.String())
	}
	start := decodeBody(t, rec)
	deepLink := start["deep_link"].(string)
	pollToken := start["poll_token"].(string)
	if !strings.HasPrefix(deepLink, "https://t.me/AvariKeysBot?start=login_") || pollToken == "" {
		t.Fatalf("start response: %#v", start)
	}
	token := strings.TrimPrefix(deepLink, "https://t.me/AvariKeysBot?start=login_")
	if token == "" || strings.Contains(pollToken, token) {
		t.Fatalf("token/poll token not separated: %#v", start)
	}

	rec = e.request("POST", "/v1/auth/telegram/bot/exchange", map[string]any{"poll_token": pollToken}, "", nil)
	if rec.Code != 202 || decodeBody(t, rec)["status"] != "pending" {
		t.Fatalf("exchange pending: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.request("POST", "/v1/bot/telegram/login/claim", map[string]any{"token": token}, "", e.botOnlyHeaders(tgID))
	if rec.Code != 200 {
		t.Fatalf("login claim: %d %s", rec.Code, rec.Body.String())
	}
	claim := decodeBody(t, rec)
	account := claim["account"].(map[string]any)
	if claim["approved"] != true || account["login"] != "bot_login_user" || account["role"] != "admin" {
		t.Fatalf("claim body: %#v", claim)
	}
	// Идемпотентный повтор claim тем же Telegram ID.
	rec = e.request("POST", "/v1/bot/telegram/login/claim", map[string]any{"token": token}, "", e.botOnlyHeaders(tgID))
	if rec.Code != 200 {
		t.Fatalf("idempotent claim: %d %s", rec.Code, rec.Body.String())
	}

	rec = e.request("POST", "/v1/auth/telegram/bot/exchange", map[string]any{"poll_token": pollToken}, "", nil)
	if rec.Code != 200 {
		t.Fatalf("exchange approved: %d %s", rec.Code, rec.Body.String())
	}
	sessionBody := decodeBody(t, rec)
	if sessionBody["access_token"] == "" || sessionBody["csrf_token"] == "" || sessionBody["user"].(map[string]any)["login"] != "bot_login_user" {
		t.Fatalf("session response: %#v", sessionBody)
	}
	var refresh, csrf string
	for _, c := range rec.Result().Cookies() {
		switch c.Name {
		case refreshCookieName:
			refresh = c.Value
		case csrfCookieName:
			csrf = c.Value
		}
	}
	if refresh == "" || csrf == "" {
		t.Fatal("refresh/csrf cookies not set")
	}
	rec = e.request("POST", "/v1/auth/telegram/bot/exchange", map[string]any{"poll_token": pollToken}, "", nil)
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "LOGIN_REQUEST_CONSUMED" {
		t.Fatalf("exchange reuse: %d %s", rec.Code, rec.Body.String())
	}
	if !hasString(e.auditActions(), "auth.telegram_bot_login") || !hasString(e.auditActions(), "auth.telegram_bot_login_approved") {
		t.Fatalf("audit actions: %v", e.auditActions())
	}
}

func TestDeepLinkTelegramLoginRejections(t *testing.T) {
	e := newEnv(t)
	e.cfg.TelegramBot.Username = "AvariKeysBot"
	e.seedUser("linked_user", "EXAMPLE_ONLY_Password_123", "user", "active", "555000111")

	// Непривязанный Telegram ID не может подтвердить вход.
	rec := e.request("POST", "/v1/auth/telegram/bot/start", map[string]any{}, "", nil)
	start := decodeBody(t, rec)
	token := strings.TrimPrefix(start["deep_link"].(string), "https://t.me/AvariKeysBot?start=login_")
	pollToken := start["poll_token"].(string)
	rec = e.request("POST", "/v1/bot/telegram/login/claim", map[string]any{"token": token}, "", e.botOnlyHeaders(999000111))
	if rec.Code != 403 || errCode(decodeBody(t, rec)) != "ACCOUNT_NOT_LINKED" {
		t.Fatalf("unlinked claim: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.request("POST", "/v1/auth/telegram/bot/exchange", map[string]any{"poll_token": pollToken}, "", nil)
	if rec.Code != 202 {
		t.Fatalf("denied claim must not approve request: %d %s", rec.Code, rec.Body.String())
	}

	// Отмена запроса.
	rec = e.request("POST", "/v1/bot/telegram/login/cancel", map[string]any{"token": token}, "", e.botOnlyHeaders(555000111))
	if rec.Code != 200 || decodeBody(t, rec)["cancelled"] != true {
		t.Fatalf("cancel: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.request("POST", "/v1/auth/telegram/bot/exchange", map[string]any{"poll_token": pollToken}, "", nil)
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "LOGIN_REQUEST_CANCELLED" {
		t.Fatalf("exchange cancelled: %d %s", rec.Code, rec.Body.String())
	}

	// Истечение TTL.
	rec = e.request("POST", "/v1/auth/telegram/bot/start", map[string]any{}, "", nil)
	start = decodeBody(t, rec)
	token = strings.TrimPrefix(start["deep_link"].(string), "https://t.me/AvariKeysBot?start=login_")
	pollToken = start["poll_token"].(string)
	e.advance(11 * time.Minute)
	rec = e.request("POST", "/v1/auth/telegram/bot/exchange", map[string]any{"poll_token": pollToken}, "", nil)
	if rec.Code != 410 || errCode(decodeBody(t, rec)) != "LOGIN_REQUEST_EXPIRED" {
		t.Fatalf("exchange expired: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.request("POST", "/v1/bot/telegram/login/claim", map[string]any{"token": token}, "", e.botOnlyHeaders(555000111))
	if rec.Code != 410 || errCode(decodeBody(t, rec)) != "LOGIN_REQUEST_EXPIRED" {
		t.Fatalf("claim expired: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.request("POST", "/v1/auth/telegram/bot/exchange", map[string]any{"poll_token": "invalid-token"}, "", nil)
	if rec.Code != 404 || errCode(decodeBody(t, rec)) != "LOGIN_REQUEST_INVALID" {
		t.Fatalf("exchange invalid: %d %s", rec.Code, rec.Body.String())
	}
}
