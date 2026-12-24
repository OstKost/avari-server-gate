package telegrambot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
)

type deepLinkCPRequest struct {
	Path string
	TG   string
	Body map[string]any
}

type deepLinkFakeCP struct {
	mu       sync.Mutex
	key      string
	requests []deepLinkCPRequest
	loginErr bool
	server   *httptest.Server
}

func startDeepLinkFakeCP(t *testing.T, key string) *deepLinkFakeCP {
	t.Helper()
	f := &deepLinkFakeCP{key: key}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(botAPIKeyHeader) != f.key {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":"UNAUTHENTICATED","message":"bad key"}}`))
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.requests = append(f.requests, deepLinkCPRequest{Path: r.URL.Path, TG: r.Header.Get(telegramUserIDHeader), Body: body})
		loginErr := f.loginErr
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/bot/telegram/link/claim":
			_, _ = w.Write([]byte(`{"linked":true,"user_id":"u-1","login":"alice","role":"user","telegram_user_id":"4242"}`))
		case "/v1/bot/telegram/login/claim":
			if loginErr {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":{"code":"ACCOUNT_NOT_LINKED","message":"not linked"}}`))
				return
			}
			_, _ = w.Write([]byte(`{"approved":true,"account":{"user_id":"u-1","login":"alice","role":"admin","telegram_user_id":"4242"}}`))
		case "/v1/bot/telegram/login/cancel":
			_, _ = w.Write([]byte(`{"cancelled":true}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"code":"NOT_FOUND","message":"not found"}}`))
		}
	}))
	t.Cleanup(f.server.Close)
	return f
}

func (f *deepLinkFakeCP) snapshot() []deepLinkCPRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]deepLinkCPRequest(nil), f.requests...)
}

func deepLinkTestConfig(t *testing.T) (Config, *fakeTelegram, *deepLinkFakeCP, *Bot) {
	t.Helper()
	fakeTG, apiBase := startFakeTelegram(t)
	cp := startDeepLinkFakeCP(t, deriveBotAPIKey(testToken))
	cfg := testConfig(apiBase)
	cfg.ControlPlaneURL = cp.server.URL
	bot := newTestBot(t, cfg, nil)
	return cfg, fakeTG, cp, bot
}

func callbackUpdate(updateID int64, userID, chatID, messageID int64, chatType, data string) update {
	return update{UpdateID: updateID, CallbackQuery: &callbackQuery{
		ID:   "cb-" + strconv.FormatInt(updateID, 10),
		From: &telegramUser{ID: userID},
		Message: &message{
			MessageID: messageID,
			Chat: struct {
				ID   int64  `json:"id"`
				Type string `json:"type"`
			}{ID: chatID, Type: chatType},
		},
		Data: data,
	}}
}

func TestDeepLinkLinkClaimInBot(t *testing.T) {
	_, fakeTG, cp, bot := deepLinkTestConfig(t)
	now := bot.now().Unix()
	token := strings.Repeat("a", 32)
	bot.handleUpdate(context.Background(), messageUpdate(1, 4242, "private", "/start link_"+token, now))
	text := lastSentText(t, fakeTG)
	for _, want := range []string{"Telegram привязан", "alice", "пользователь"} {
		if !strings.Contains(text, want) {
			t.Fatalf("link reply missing %q: %q", want, text)
		}
	}
	calls := cp.snapshot()
	if len(calls) != 1 || calls[0].Path != "/v1/bot/telegram/link/claim" || calls[0].TG != "4242" || calls[0].Body["token"] != token {
		t.Fatalf("CP link claim call = %#v", calls)
	}
	// Невалидный токен не уходит в CP.
	before := len(cp.snapshot())
	bot.handleUpdate(context.Background(), messageUpdate(2, 4242, "private", "/start link_short", now))
	if !strings.Contains(lastSentText(t, fakeTG), "некорректна") || len(cp.snapshot()) != before {
		t.Fatalf("short token reply = %q, CP calls = %d", lastSentText(t, fakeTG), len(cp.snapshot()))
	}
}

func TestDeepLinkLoginPromptConfirmAndCancel(t *testing.T) {
	_, fakeTG, cp, bot := deepLinkTestConfig(t)
	now := bot.now().Unix()
	token := strings.Repeat("b", 32)
	bot.handleUpdate(context.Background(), messageUpdate(1, 4242, "private", "/start login_"+token, now))
	sent := callsByMethod(fakeTG.snapshot(), "sendMessage")
	if len(sent) != 1 {
		t.Fatalf("login prompt not sent: %#v", sent)
	}
	rows := sent[0].Fields["reply_markup"].(map[string]any)["inline_keyboard"].([]any)
	row := rows[0].([]any)
	if len(row) != 2 || row[0].(map[string]any)["callback_data"] != "login:ok:"+token || row[1].(map[string]any)["callback_data"] != "login:no:"+token {
		t.Fatalf("login keyboard = %#v", rows)
	}
	if len(cp.snapshot()) != 0 {
		t.Fatal("CP must not be called before confirmation")
	}

	bot.handleUpdate(context.Background(), callbackUpdate(2, 4242, 4242, 10, "private", "login:ok:"+token))
	edited := callsByMethod(fakeTG.snapshot(), "editMessageText")
	if len(edited) != 1 {
		t.Fatalf("editMessageText calls = %#v", edited)
	}
	text, _ := edited[0].Fields["text"].(string)
	for _, want := range []string{"Вход подтверждён", "alice", "администратор"} {
		if !strings.Contains(text, want) {
			t.Fatalf("confirm edit missing %q: %q", want, text)
		}
	}
	if answers := callsByMethod(fakeTG.snapshot(), "answerCallbackQuery"); len(answers) != 1 || answers[0].Fields["text"] != "Вход подтверждён" {
		t.Fatalf("answerCallbackQuery = %#v", answers)
	}
	cpCalls := cp.snapshot()
	if len(cpCalls) != 1 || cpCalls[0].Path != "/v1/bot/telegram/login/claim" || cpCalls[0].Body["token"] != token || cpCalls[0].TG != "4242" {
		t.Fatalf("CP login claim = %#v", cpCalls)
	}

	// Отмена.
	bot.handleUpdate(context.Background(), callbackUpdate(3, 4242, 4242, 11, "private", "login:no:"+token))
	cpCalls = cp.snapshot()
	if len(cpCalls) != 2 || cpCalls[1].Path != "/v1/bot/telegram/login/cancel" {
		t.Fatalf("CP login cancel = %#v", cpCalls)
	}
	edited = callsByMethod(fakeTG.snapshot(), "editMessageText")
	text, _ = edited[len(edited)-1].Fields["text"].(string)
	if !strings.Contains(text, "отменён") {
		t.Fatalf("cancel edit = %q", text)
	}

	// Ошибка CP при подтверждении.
	cp.mu.Lock()
	cp.loginErr = true
	cp.mu.Unlock()
	bot.handleUpdate(context.Background(), callbackUpdate(4, 4242, 4242, 12, "private", "login:ok:"+token))
	edited = callsByMethod(fakeTG.snapshot(), "editMessageText")
	text, _ = edited[len(edited)-1].Fields["text"].(string)
	if !strings.Contains(text, "Не удалось подтвердить вход") || !strings.Contains(text, "не привязан") {
		t.Fatalf("login failure edit = %q", text)
	}

	// Чужой/групповой callback отклоняется без вызова CP.
	before := len(cp.snapshot())
	bot.handleUpdate(context.Background(), callbackUpdate(5, 4242, -100, 12, "group", "login:ok:"+token))
	if len(cp.snapshot()) != before {
		t.Fatal("group callback reached CP")
	}
	if strings.Contains(strings.Join([]string{lastSentText(t, fakeTG)}, " "), token) {
		t.Fatal("unexpected token in message text")
	}
}
