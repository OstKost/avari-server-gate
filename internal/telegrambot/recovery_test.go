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

type recoveryCPFake struct {
	t       *testing.T
	key     string
	mu      sync.Mutex
	pending []cpRecoveryItem
	paths   []string
	server  *httptest.Server
}

func startRecoveryCP(t *testing.T, items ...cpRecoveryItem) *recoveryCPFake {
	t.Helper()
	f := &recoveryCPFake{t: t, key: deriveBotAPIKey(testToken), pending: append([]cpRecoveryItem(nil), items...)}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(botAPIKeyHeader) != f.key {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.Header.Get(telegramUserIDHeader) != "" {
			f.t.Errorf("service recovery request must not send X-Telegram-User-Id")
		}
		f.mu.Lock()
		f.paths = append(f.paths, r.Method+" "+r.URL.Path)
		var item *cpRecoveryItem
		if r.Method == http.MethodPost && r.URL.Path == "/v1/bot/recovery/claim" {
			if len(f.pending) > 0 {
				next := f.pending[0]
				f.pending = f.pending[1:]
				item = &next
			}
		}
		f.mu.Unlock()
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/bot/recovery/claim":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"item": item})
		case r.Method == http.MethodPost && (strings.HasSuffix(r.URL.Path, "/sent") || strings.HasSuffix(r.URL.Path, "/failed")):
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.server.Close)
	return f
}

func (f *recoveryCPFake) snapshotPaths() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.paths...)
}

func TestRecoveryLoopDeliversCodeAndAcks(t *testing.T) {
	fakeTG, apiBase := startFakeTelegram(t)
	cp := startRecoveryCP(t, cpRecoveryItem{
		ID:             "rec-1",
		TelegramUserID: "132058094",
		Code:           "ABCDE23456",
		TTLSeconds:     600,
	})
	cfg := testConfig(apiBase)
	cfg.ControlPlaneURL = cp.server.URL
	var logs bytes.Buffer
	bot := newTestBot(t, cfg, log.New(&logs, "", 0))

	bot.deliverPendingRecovery(context.Background())

	sent := callsByMethod(fakeTG.snapshot(), "sendMessage")
	if len(sent) != 1 {
		t.Fatalf("sendMessage calls = %d", len(sent))
	}
	if got := sent[0].Fields["chat_id"].(float64); got != 132058094 {
		t.Fatalf("chat_id = %v", got)
	}
	text, _ := sent[0].Fields["text"].(string)
	if !strings.Contains(text, "ABCDE23456") || !strings.Contains(text, "10 мин") {
		t.Fatalf("recovery text = %q", text)
	}
	if strings.Contains(logs.String(), "ABCDE23456") {
		t.Fatal("recovery code leaked into bot logs")
	}
	paths := cp.snapshotPaths()
	if len(paths) != 3 || paths[0] != "POST /v1/bot/recovery/claim" ||
		paths[1] != "POST /v1/bot/recovery/rec-1/sent" ||
		paths[2] != "POST /v1/bot/recovery/claim" {
		t.Fatalf("CP calls = %#v", paths)
	}
	if logs.Len() == 0 || !strings.Contains(logs.String(), "notification_id=rec-1") {
		t.Fatalf("delivery audit log missing: %q", logs.String())
	}
}

func TestRecoveryLoopReportsFailedDelivery(t *testing.T) {
	fakeTG, apiBase := startFakeTelegram(t)
	cp := startRecoveryCP(t, cpRecoveryItem{
		ID:             "rec-bad",
		TelegramUserID: "not-a-number",
		Code:           "ABCDE23456",
		TTLSeconds:     600,
	})
	cfg := testConfig(apiBase)
	cfg.ControlPlaneURL = cp.server.URL
	var logs bytes.Buffer
	bot := newTestBot(t, cfg, log.New(&logs, "", 0))

	bot.deliverPendingRecovery(context.Background())

	if calls := callsByMethod(fakeTG.snapshot(), "sendMessage"); len(calls) != 0 {
		t.Fatalf("invalid target must not receive message: %#v", calls)
	}
	paths := cp.snapshotPaths()
	if len(paths) != 2 || paths[1] != "POST /v1/bot/recovery/rec-bad/failed" {
		t.Fatalf("CP calls = %#v", paths)
	}
	if strings.Contains(logs.String(), "ABCDE23456") {
		t.Fatal("recovery code leaked into bot logs")
	}
}
