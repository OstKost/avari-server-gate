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

type availabilityCPFake struct {
	t             *testing.T
	key           string
	mu            sync.Mutex
	notifications []map[string]any
	paths         []string
	feedbackCalls []map[string]any
	feedbackWorks int
	feedbackNotW  int
	feedbackTGID  string
	server        *httptest.Server
}

func startAvailabilityCP(t *testing.T, notifications ...map[string]any) *availabilityCPFake {
	t.Helper()
	f := &availabilityCPFake{t: t, key: deriveBotAPIKey(testToken), notifications: notifications}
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
		case r.Method == http.MethodPost && r.URL.Path == "/v1/bot/availability/notifications/claim":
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
		case r.Method == http.MethodPost && r.URL.Path == "/v1/bot/availability/feedback":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, "bad body", http.StatusBadRequest)
				return
			}
			f.mu.Lock()
			f.feedbackCalls = append(f.feedbackCalls, body)
			f.feedbackTGID = r.Header.Get(telegramUserIDHeader)
			if body["vote"] == "works" {
				f.feedbackWorks++
			} else {
				f.feedbackNotW++
			}
			works, notWorks := f.feedbackWorks, f.feedbackNotW
			f.mu.Unlock()
			writeJSON(http.StatusOK, map[string]any{"recorded": true, "works": works, "not_works": notWorks})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.server.Close)
	return f
}

func TestAvailabilityNotificationsDelivery(t *testing.T) {
	fakeTG, apiBase := startFakeTelegram(t)
	const eventID = "11111111-1111-7111-8111-111111111111"
	cp := startAvailabilityCP(t,
		map[string]any{
			"id": "n1", "event_id": eventID, "telegram_user_id": "555000111", "kind": "node_unavailable",
			"affected_profiles": 1,
			"payload": map[string]any{
				"display_name": "Alpha", "country": "DE", "reason": "Похоже на сетевую блокировку",
				"stats_works": 2, "stats_not_works": 1,
			},
		},
		map[string]any{
			"id": "n2", "event_id": eventID, "telegram_user_id": "555000222", "kind": "node_unavailable",
			"affected_profiles": 0,
			"payload": map[string]any{
				"display_name": "Alpha", "country": "DE", "reason": "Похоже на сетевую блокировку",
				"stats_works": 2, "stats_not_works": 1,
			},
		},
		map[string]any{
			"id": "n3", "event_id": eventID, "telegram_user_id": "555000111", "kind": "node_recovered",
			"affected_profiles": 2,
			"payload": map[string]any{
				"display_name": "Alpha", "country": "DE",
				"stats_works": 2, "stats_not_works": 1,
			},
		},
	)
	cfg := testConfig(apiBase)
	cfg.ControlPlaneURL = cp.server.URL
	var logs bytes.Buffer
	bot := newTestBot(t, cfg, log.New(&logs, "", 0))
	bot.deliverPendingUserNotifications(context.Background())

	sent := callsByMethod(fakeTG.snapshot(), "sendMessage")
	if len(sent) != 3 {
		t.Fatalf("sendMessage calls = %d, want 3", len(sent))
	}
	texts := make([]string, len(sent))
	for i, call := range sent {
		texts[i], _ = call.Fields["text"].(string)
	}
	if !strings.Contains(texts[0], "⚠️ Сервер Alpha 🇩🇪 недоступен") ||
		!strings.Contains(texts[0], "Затронут 1 ваш ключ.") ||
		!strings.Contains(texts[0], "Возможная причина: Похоже на сетевую блокировку.") ||
		!strings.Contains(texts[0], "По отзывам: работает у 2 из 3.") {
		t.Fatalf("affected outage text = %q", texts[0])
	}
	markup, _ := sent[0].Fields["reply_markup"].(map[string]any)
	markupJSON := stringifyJSON(markup)
	if !strings.Contains(markupJSON, "avail:"+eventID+":u:w") || !strings.Contains(markupJSON, "avail:"+eventID+":u:n") {
		t.Fatalf("affected outage markup = %#v", markup)
	}
	if !strings.Contains(texts[1], "У вас нет ключей на этом сервере.") {
		t.Fatalf("unaffected outage text = %q", texts[1])
	}
	if sent[1].Fields["reply_markup"] != nil {
		t.Fatalf("unaffected outage has buttons: %#v", sent[1].Fields["reply_markup"])
	}
	if !strings.Contains(texts[2], "✅ Сервер Alpha 🇩🇪 снова доступен") ||
		!strings.Contains(texts[2], "Затронуты 2 ваших ключа.") ||
		!strings.Contains(texts[2], "По отзывам: работает у 2 из 3.") {
		t.Fatalf("recovery text = %q", texts[2])
	}
	recoveryMarkup := stringifyJSON(sent[2].Fields["reply_markup"])
	if !strings.Contains(recoveryMarkup, "avail:"+eventID+":r:w") || !strings.Contains(recoveryMarkup, "avail:"+eventID+":r:n") {
		t.Fatalf("recovery markup = %#v", sent[2].Fields["reply_markup"])
	}
	if strings.Contains(logs.String(), "Похоже на сетевую блокировку") {
		t.Fatal("notification payload leaked into logs")
	}
	cp.mu.Lock()
	paths := append([]string(nil), cp.paths...)
	cp.mu.Unlock()
	if len(paths) != 7 { // 4 claims (3 items + empty) + 3 acks
		t.Fatalf("CP calls = %#v", paths)
	}
}

func TestAvailabilityFeedbackCallback(t *testing.T) {
	fakeTG, apiBase := startFakeTelegram(t)
	cp := startAvailabilityCP(t)
	cfg := testConfig(apiBase)
	cfg.ControlPlaneURL = cp.server.URL
	var logs bytes.Buffer
	bot := newTestBot(t, cfg, log.New(&logs, "", 0))
	const eventID = "11111111-1111-7111-8111-111111111111"
	cq := mustCallbackQuery(t, `{
		"id":"cb1","from":{"id":555000111},"data":"avail:`+eventID+`:u:w",
		"message":{"message_id":10,"text":"⚠️ Сервер Alpha 🇩🇪 недоступен\nЗатронут 1 ваш ключ.","chat":{"id":555000111,"type":"private"}}
	}`)
	bot.handleCallbackQuery(context.Background(), cq)

	cp.mu.Lock()
	if len(cp.feedbackCalls) != 1 || cp.feedbackTGID != "555000111" {
		cp.mu.Unlock()
		t.Fatalf("feedback calls=%#v tg=%q", cp.feedbackCalls, cp.feedbackTGID)
	}
	call := cp.feedbackCalls[0]
	cp.mu.Unlock()
	if call["event_id"] != eventID || call["kind"] != "node_unavailable" || call["vote"] != "works" {
		t.Fatalf("feedback payload = %#v", call)
	}
	calls := fakeTG.snapshot()
	if len(callsByMethod(calls, "answerCallbackQuery")) == 0 {
		t.Fatal("callback query was not answered")
	}
	edits := callsByMethod(calls, "editMessageText")
	if len(edits) != 1 {
		t.Fatalf("editMessageText calls = %d, want 1", len(edits))
	}
	text, _ := edits[0].Fields["text"].(string)
	if !strings.Contains(text, "Отмечено: работает.") || !strings.Contains(text, "По отзывам: работает у 1 из 1.") {
		t.Fatalf("edited feedback text = %q", text)
	}
}

func TestAvailabilityMessageFormatting(t *testing.T) {
	text, markup, err := buildUserNotificationMessage(&cpUserNotification{
		ID: "n1", EventID: "11111111-1111-7111-8111-111111111111",
		Kind: "node_unavailable", AffectedProfiles: 0,
		Payload: map[string]any{"display_name": "Bree", "country": "NL"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "Сервер Bree 🇳🇱 недоступен") || !strings.Contains(text, "У вас нет ключей") {
		t.Fatalf("text = %q", text)
	}
	if len(markup.InlineKeyboard) != 0 {
		t.Fatalf("unaffected markup = %#v", markup)
	}
	if flag := countryFlag("XX"); flag != "🌐" {
		t.Fatalf("unknown country flag = %q", flag)
	}
	if phrase := affectedProfilesPhrase(5); phrase != "Затронуты 5 ваших ключей." {
		t.Fatalf("phrase = %q", phrase)
	}
}
