package telegrambot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestStepUpDeliveryMessageAndCallback(t *testing.T) {
	challengeID := "abcd1111-0000-7000-8000-000000000011"
	fakeTG, apiBase := startFakeTelegram(t)
	key := deriveBotAPIKey(testToken)
	var mu sync.Mutex
	claimed := 0
	acked := false
	confirmed := false
	cp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(botAPIKeyHeader) != key {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/bot/step-up/claim":
			if r.Header.Get(telegramUserIDHeader) != "" {
				t.Errorf("claim must not send telegram user header")
			}
			mu.Lock()
			claimed++
			first := claimed == 1
			mu.Unlock()
			if first {
				_ = json.NewEncoder(w).Encode(map[string]any{"item": map[string]any{
					"id": challengeID, "challenge_id": challengeID, "telegram_user_id": "4242",
					"summary": "Отозвать ключ «Ноутбук»", "code": "654321",
					"expires_at": "2026-12-26T12:10:00Z", "ttl_seconds": 600,
				}})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"item": nil})
		case "/v1/bot/step-up/" + challengeID + "/sent":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["message_id"] == nil {
				t.Errorf("sent ack without message_id: %v", body)
			}
			mu.Lock()
			acked = true
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case "/v1/bot/step-up/confirm":
			if r.Header.Get(telegramUserIDHeader) != "4242" {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["challenge_id"] != challengeID {
				t.Errorf("confirm challenge_id = %v", body)
			}
			mu.Lock()
			confirmed = true
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"confirmed": true})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(cp.Close)

	cfg := testConfig(apiBase)
	cfg.ControlPlaneURL = cp.URL
	bot := newTestBot(t, cfg, nil)

	bot.deliverPendingStepUp(context.Background())
	sent := callsByMethod(fakeTG.snapshot(), "sendMessage")
	if len(sent) != 1 {
		t.Fatalf("sendMessage calls = %d", len(sent))
	}
	text, _ := sent[0].Fields["text"].(string)
	if !strings.Contains(text, "654321") || !strings.Contains(text, "Отозвать ключ") {
		t.Fatalf("step-up text = %q", text)
	}
	markup, _ := sent[0].Fields["reply_markup"].(map[string]any)
	if markup == nil {
		t.Fatalf("missing reply_markup")
	}
	markupJSON, _ := json.Marshal(markup)
	if !strings.Contains(string(markupJSON), "stepup:ok:"+challengeID) || !strings.Contains(string(markupJSON), `"text":"654321"`) {
		t.Fatalf("markup = %s", markupJSON)
	}
	mu.Lock()
	gotAcked := acked
	mu.Unlock()
	if !gotAcked {
		t.Fatal("step-up sent ack not received")
	}

	cq := &callbackQuery{
		ID: "cb-1", From: &telegramUser{ID: 4242}, Data: "stepup:ok:" + challengeID,
		Message: &message{MessageID: 10, Text: text, Chat: struct {
			ID   int64  `json:"id"`
			Type string `json:"type"`
		}{ID: 4242, Type: "private"}},
	}
	bot.handleCallbackQuery(context.Background(), cq)
	mu.Lock()
	gotConfirmed := confirmed
	mu.Unlock()
	if !gotConfirmed {
		t.Fatal("step-up confirm not received")
	}
	calls := fakeTG.snapshot()
	if len(callsByMethod(calls, "deleteMessage")) != 1 {
		t.Fatalf("confirmed message must be deleted")
	}
	if len(callsByMethod(calls, "editMessageText")) != 0 {
		t.Fatalf("confirmed message must not be edited")
	}
}

func TestStepUpCallbackFailureReplacesMessage(t *testing.T) {
	challengeID := "abcd1111-0000-7000-8000-000000000012"
	fakeTG, apiBase := startFakeTelegram(t)
	cp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(botAPIKeyHeader) != deriveBotAPIKey(testToken) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusGone)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": "INVALID_CODE", "message": "expired"}})
	}))
	t.Cleanup(cp.Close)
	cfg := testConfig(apiBase)
	cfg.ControlPlaneURL = cp.URL
	bot := newTestBot(t, cfg, nil)
	cq := &callbackQuery{
		ID: "cb-2", From: &telegramUser{ID: 4242}, Data: "stepup:ok:" + challengeID,
		Message: &message{MessageID: 11, Chat: struct {
			ID   int64  `json:"id"`
			Type string `json:"type"`
		}{ID: 4242, Type: "private"}},
	}
	bot.handleCallbackQuery(context.Background(), cq)
	calls := fakeTG.snapshot()
	if len(callsByMethod(calls, "deleteMessage")) != 0 {
		t.Fatalf("failed callback must not delete message")
	}
	edited := callsByMethod(calls, "editMessageText")
	if len(edited) != 1 || !strings.Contains(edited[0].Fields["text"].(string), "Не удалось подтвердить") {
		t.Fatalf("failed callback editMessageText = %#v", edited)
	}
	if markup, _ := edited[0].Fields["reply_markup"].(map[string]any); markup != nil && !strings.Contains(stringifyJSON(markup), "inline_keyboard") {
		t.Fatalf("failed callback markup = %#v", markup)
	}
}

func TestStepUpMessageActionsProcessing(t *testing.T) {
	fakeTG, apiBase := startFakeTelegram(t)
	key := deriveBotAPIKey(testToken)
	type actionItem struct {
		ID        string `json:"id"`
		ChatID    string `json:"chat_id"`
		MessageID string `json:"message_id"`
		Action    string `json:"action"`
	}
	var mu sync.Mutex
	items := []actionItem{
		{ID: "a1", ChatID: "4242", MessageID: "77", Action: "delete"},
		{ID: "a2", ChatID: "4242", MessageID: "78", Action: "fail"},
	}
	done := map[string]int{}
	cp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(botAPIKeyHeader) != key {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/bot/message-actions/claim":
			mu.Lock()
			var item *actionItem
			if len(items) > 0 {
				it := items[0]
				items = items[1:]
				item = &it
			}
			mu.Unlock()
			if item == nil {
				_ = json.NewEncoder(w).Encode(map[string]any{"item": nil})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"item": item})
		case strings.HasPrefix(r.URL.Path, "/v1/bot/message-actions/") && strings.HasSuffix(r.URL.Path, "/done"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/bot/message-actions/"), "/done")
			mu.Lock()
			done[id]++
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(cp.Close)
	cfg := testConfig(apiBase)
	cfg.ControlPlaneURL = cp.URL
	bot := newTestBot(t, cfg, nil)
	bot.processPendingMessageActions(context.Background())
	calls := fakeTG.snapshot()
	if len(callsByMethod(calls, "deleteMessage")) != 1 {
		t.Fatalf("delete action not executed")
	}
	edited := callsByMethod(calls, "editMessageText")
	if len(edited) != 1 || !strings.Contains(edited[0].Fields["text"].(string), "Не удалось подтвердить") {
		t.Fatalf("fail action not executed: %#v", edited)
	}
	mu.Lock()
	defer mu.Unlock()
	if done["a1"] != 1 || done["a2"] != 1 {
		t.Fatalf("actions not acked: %#v", done)
	}
}
