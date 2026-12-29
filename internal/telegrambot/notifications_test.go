package telegrambot

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type adminNotifyCPFake struct {
	t             *testing.T
	key           string
	mu            sync.Mutex
	notifications []map[string]any
	paths         []string
	approvedID    string
	issuedUserID  string
	server        *httptest.Server
}

func startAdminNotifyCP(t *testing.T, notifications ...map[string]any) *adminNotifyCPFake {
	t.Helper()
	f := &adminNotifyCPFake{t: t, key: deriveBotAPIKey(testToken), notifications: notifications}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(botAPIKeyHeader) != f.key {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		f.mu.Lock()
		f.paths = append(f.paths, r.Method+" "+r.URL.Path)
		f.mu.Unlock()
		writeJSON := func(status int, body any) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(body)
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/bot/admin/groups":
			writeJSON(http.StatusOK, map[string]any{"items": []map[string]any{
				{"group_id": "grp-notify", "name": "Базовый доступ", "node_count": 1, "member_count": 0},
			}})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/bot/admin/notifications/claim":
			if r.Header.Get(telegramUserIDHeader) != "" {
				f.t.Errorf("service claim must not send X-Telegram-User-Id")
			}
			f.mu.Lock()
			var item map[string]any
			if len(f.notifications) > 0 {
				item = f.notifications[0]
				f.notifications = f.notifications[1:]
			}
			f.mu.Unlock()
			writeJSON(http.StatusOK, map[string]any{"item": item})
		case r.Method == http.MethodPost && (strings.HasSuffix(r.URL.Path, "/sent") || strings.HasSuffix(r.URL.Path, "/failed")):
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/v1/bot/admin/registrations/") && strings.HasSuffix(r.URL.Path, "/approve"):
			if r.Header.Get(telegramUserIDHeader) != "132058094" {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/bot/admin/registrations/"), "/approve")
			f.mu.Lock()
			f.approvedID = id
			f.mu.Unlock()
			writeJSON(http.StatusAccepted, map[string]any{
				"registration": map[string]any{"registration_id": id, "user_id": "u1", "login": "alice", "status": "approved"},
				"bootstrap":    map[string]any{"status": "provisioning"},
				"operation_id": "op-1",
			})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/v1/bot/admin/users/") && strings.HasSuffix(r.URL.Path, "/reset-code"):
			if r.Header.Get(telegramUserIDHeader) != "132058094" {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/bot/admin/users/"), "/reset-code")
			f.mu.Lock()
			f.issuedUserID = id
			f.mu.Unlock()
			writeJSON(http.StatusCreated, map[string]any{
				"user_id":    id,
				"login":      "bob",
				"code":       "RESETCODE1234",
				"expires_at": "2026-12-25T07:00:00Z",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.server.Close)
	return f
}

func (f *adminNotifyCPFake) snapshotPaths() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.paths...)
}

func mustCallbackQuery(t *testing.T, raw string) *callbackQuery {
	t.Helper()
	var cq callbackQuery
	if err := json.Unmarshal([]byte(raw), &cq); err != nil {
		t.Fatal(err)
	}
	return &cq
}

func TestAdminNotificationsDelivery(t *testing.T) {
	fakeTG, apiBase := startFakeTelegram(t)
	cp := startAdminNotifyCP(t,
		map[string]any{
			"id": "n1", "telegram_user_id": "132058094", "kind": "registration_new",
			"user_id": "u1", "registration_id": "11111111-1111-7111-8111-111111111111",
			"login": "alice", "payload": map[string]any{"note": "нужен доступ", "telegram_username": "alice_tg"},
		},
		map[string]any{
			"id": "n2", "telegram_user_id": "132058094", "kind": "password_reset_request",
			"user_id": "22222222-2222-7222-8222-222222222222", "login": "bob",
		},
		map[string]any{
			"id": "n3", "telegram_user_id": "132058094", "kind": "password_reset_otp",
			"user_id": "22222222-2222-7222-8222-222222222222", "login": "bob",
			"code": "ABCDE12345", "expires_at": "2026-12-25T07:00:00Z",
		},
		map[string]any{
			"id": "n4", "telegram_user_id": "132058094", "kind": "recovery_otp_sent",
			"user_id": "33333333-3333-7333-8333-333333333333", "login": "carol",
			"payload": map[string]any{"telegram_user_id": "777000333"},
		},
		map[string]any{
			"id": "n5", "telegram_user_id": "132058094", "kind": "cabinet_first_visit",
			"user_id": "44444444-4444-7444-8444-444444444444", "login": "dave",
			"payload": map[string]any{"surface": "cabinet", "telegram_user_id": "777000444", "telegram_username": "dave_tg"},
		},
		map[string]any{
			"id": "n6", "telegram_user_id": "132058094", "kind": "tma_first_visit",
			"user_id": "44444444-4444-7444-8444-444444444444", "login": "dave",
			"payload": map[string]any{"surface": "tma", "telegram_user_id": "777000444", "telegram_username": "dave_tg"},
		},
		map[string]any{
			"id": "n7", "telegram_user_id": "132058094", "kind": "node_unavailable",
			"payload": map[string]any{
				"node_id": "55555555-5555-7555-8555-555555555555", "slug": "bree", "display_name": "Bree",
				"block_type": "tspu", "summary": "Протокол/TLS заблокирован из РФ, но проходит с внешней точки — ТСПУ",
				"checked_at": "2026-12-27T10:00:00Z",
			},
		},
		map[string]any{
			"id": "n8", "telegram_user_id": "132058094", "kind": "node_recovered",
			"payload": map[string]any{
				"node_id": "55555555-5555-7555-8555-555555555555", "slug": "bree", "display_name": "Bree",
				"block_type": "none", "summary": "Узел доступен", "checked_at": "2026-12-27T11:00:00Z",
			},
		},
	)
	cfg := testConfig(apiBase)
	cfg.ControlPlaneURL = cp.server.URL
	cfg.Admin = &AdminConfig{AllowedUserIDs: []int64{132058094}}
	var logs bytes.Buffer
	bot := newTestBot(t, cfg, log.New(&logs, "", 0))
	bot.deliverPendingAdminNotifications(context.Background())

	sent := callsByMethod(fakeTG.snapshot(), "sendMessage")
	if len(sent) != 8 {
		t.Fatalf("sendMessage calls = %d", len(sent))
	}
	texts := make([]string, len(sent))
	for i, call := range sent {
		if call.Fields["chat_id"].(float64) != 132058094 {
			t.Fatalf("chat_id[%d] = %v", i, call.Fields["chat_id"])
		}
		texts[i], _ = call.Fields["text"].(string)
	}
	if !strings.Contains(texts[0], "Новая заявка") || !strings.Contains(texts[0], "alice") || !strings.Contains(texts[0], "нужен доступ") {
		t.Fatalf("registration notification text = %q", texts[0])
	}
	if markup, _ := sent[0].Fields["reply_markup"].(map[string]any); !strings.Contains(stringifyJSON(markup), "reg:ok:11111111-1111-7111-8111-111111111111") || !strings.Contains(stringifyJSON(markup), "copy_text") {
		t.Fatalf("registration notification markup = %#v", markup)
	}
	if !strings.Contains(texts[1], "Запрос сброса пароля") || !strings.Contains(stringifyJSON(sent[1].Fields["reply_markup"]), "pwd:otp:22222222-2222-7222-8222-222222222222") {
		t.Fatalf("reset request notification = %q / %#v", texts[1], sent[1].Fields["reply_markup"])
	}
	if !strings.Contains(texts[2], "ABCDE12345") || !strings.Contains(stringifyJSON(sent[2].Fields["reply_markup"]), "ABCDE12345") {
		t.Fatalf("reset OTP notification = %q / %#v", texts[2], sent[2].Fields["reply_markup"])
	}
	if !strings.Contains(texts[3], "carol") || !strings.Contains(texts[3], "OTP отправлен пользователю") {
		t.Fatalf("user OTP notification = %q", texts[3])
	}
	if !strings.Contains(texts[4], "впервые вошёл в веб-кабинет") || !strings.Contains(texts[4], "dave") ||
		!strings.Contains(texts[4], "@dave_tg") || !strings.Contains(texts[4], "777000444") ||
		!strings.Contains(stringifyJSON(sent[4].Fields["reply_markup"]), "Копировать логин") {
		t.Fatalf("cabinet first visit notification = %q / %#v", texts[4], sent[4].Fields["reply_markup"])
	}
	if !strings.Contains(texts[5], "впервые открыл Telegram Mini App") || !strings.Contains(texts[5], "dave") {
		t.Fatalf("tma first visit notification = %q", texts[5])
	}
	if !strings.Contains(texts[6], "Сервер недоступен: Bree") || !strings.Contains(texts[6], "ТСПУ (РФ)") ||
		!strings.Contains(texts[6], "Проверено:") || !strings.Contains(stringifyJSON(sent[6].Fields["reply_markup"]), "Копировать узел") {
		t.Fatalf("node unavailable notification = %q / %#v", texts[6], sent[6].Fields["reply_markup"])
	}
	if !strings.Contains(texts[7], "Сервер снова доступен: Bree") || strings.Contains(texts[7], "ТСПУ") {
		t.Fatalf("node recovered notification = %q", texts[7])
	}
	if strings.Contains(logs.String(), "ABCDE12345") {
		t.Fatal("admin OTP code leaked into bot logs")
	}
	paths := cp.snapshotPaths()
	if len(paths) != 17 { // 9 claims (8 items + empty) + 8 acks
		t.Fatalf("CP calls = %#v", paths)
	}
	wantAcks := []string{
		"POST /v1/bot/admin/notifications/n1/sent",
		"POST /v1/bot/admin/notifications/n2/sent",
		"POST /v1/bot/admin/notifications/n3/sent",
		"POST /v1/bot/admin/notifications/n4/sent",
		"POST /v1/bot/admin/notifications/n5/sent",
		"POST /v1/bot/admin/notifications/n6/sent",
		"POST /v1/bot/admin/notifications/n7/sent",
		"POST /v1/bot/admin/notifications/n8/sent",
	}
	for _, want := range wantAcks {
		found := false
		for _, p := range paths {
			if p == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing ack %q in %#v", want, paths)
		}
	}
}

func stringifyJSON(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

func TestAdminNotificationCallbacks(t *testing.T) {
	fakeTG, apiBase := startFakeTelegram(t)
	cp := startAdminNotifyCP(t)
	cfg := testConfig(apiBase)
	cfg.ControlPlaneURL = cp.server.URL
	cfg.Admin = &AdminConfig{AllowedUserIDs: []int64{132058094}}
	var logs bytes.Buffer
	bot := newTestBot(t, cfg, log.New(&logs, "", 0))

	approve := mustCallbackQuery(t, `{
		"id":"cb1","from":{"id":132058094},"data":"reg:ok:11111111-1111-7111-8111-111111111111",
		"message":{"message_id":10,"text":"🆕 Новая заявка на регистрацию\nЛогин: alice","chat":{"id":132058094,"type":"private"}}
	}`)
	bot.handleCallbackQuery(context.Background(), approve)
	if text := lastSentText(t, fakeTG); !strings.Contains(text, "Выберите одну или несколько групп") {
		t.Fatalf("approval picker text = %q", text)
	}
	goData := lastCallbackData(t, fakeTG)
	if !strings.HasPrefix(goData, "reg:go:") {
		t.Fatalf("approval confirm callback = %q", goData)
	}
	sendAdminCallback(bot, 132058094, "reg:opt:"+strings.TrimPrefix(goData, "reg:go:")+":0")
	sendAdminCallback(bot, 132058094, goData)
	cp.mu.Lock()
	approved := cp.approvedID
	cp.mu.Unlock()
	if approved != "11111111-1111-7111-8111-111111111111" {
		t.Fatalf("approved id = %q", approved)
	}
	calls := fakeTG.snapshot()
	if ans := callsByMethod(calls, "answerCallbackQuery"); len(ans) == 0 || ans[len(ans)-1].Fields["text"] != "Заявка одобрена" {
		t.Fatalf("approve answerCallbackQuery = %#v", ans)
	}
	edited := callsByMethod(calls, "editMessageText")
	if len(edited) == 0 || !strings.Contains(edited[len(edited)-1].Fields["text"].(string), "одобрена") {
		t.Fatalf("approve editMessageText = %#v", edited)
	}

	issue := mustCallbackQuery(t, `{
		"id":"cb2","from":{"id":132058094},"data":"pwd:otp:22222222-2222-7222-8222-222222222222",
		"message":{"message_id":11,"text":"🔐 Запрос сброса пароля\nЛогин: bob","chat":{"id":132058094,"type":"private"}}
	}`)
	bot.handleCallbackQuery(context.Background(), issue)
	cp.mu.Lock()
	issued := cp.issuedUserID
	cp.mu.Unlock()
	if issued != "22222222-2222-7222-8222-222222222222" {
		t.Fatalf("issued user id = %q", issued)
	}
	calls = fakeTG.snapshot()
	sent := callsByMethod(calls, "sendMessage")
	if len(sent) == 0 {
		t.Fatal("no reset code message sent")
	}
	last := sent[len(sent)-1]
	text, _ := last.Fields["text"].(string)
	markup := stringifyJSON(last.Fields["reply_markup"])
	if !strings.Contains(text, "RESETCODE1234") || !strings.Contains(markup, "Копировать код") || !strings.Contains(markup, "RESETCODE1234") {
		t.Fatalf("reset code message = %q / %#v", text, last.Fields["reply_markup"])
	}
	if strings.Contains(logs.String(), "RESETCODE1234") {
		t.Fatal("admin reset code leaked into bot logs")
	}

	// Не-администратор не может нажать кнопку одобрения.
	before := len(cp.snapshotPaths())
	nonAdmin := mustCallbackQuery(t, `{
		"id":"cb3","from":{"id":4242},"data":"reg:ok:11111111-1111-7111-8111-111111111111",
		"message":{"message_id":12,"text":"x","chat":{"id":4242,"type":"private"}}
	}`)
	bot.handleCallbackQuery(context.Background(), nonAdmin)
	if len(cp.snapshotPaths()) != before {
		t.Fatal("non-admin callback reached Control Plane")
	}
	if logs.Len() == 0 {
		t.Fatal("expected sanitized callback logs")
	}
}
