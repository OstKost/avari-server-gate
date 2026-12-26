package telegrambot

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestDecodeMCPArtifactSafety(t *testing.T) {
	cfg := []byte("FAKE_CONFIG_PAYLOAD v1")
	qr := append([]byte("\x89PNG\r\n\x1a\n"), []byte("qr-bytes")...)
	sum := sha256.Sum256(cfg)
	good := &cpMCPArtifact{
		Filename:     "br-awg-d-lt01.conf",
		ContentType:  "text/plain",
		ConfigBase64: base64.StdEncoding.EncodeToString(cfg),
		QRPNGBase64:  base64.StdEncoding.EncodeToString(qr),
		QRAvailable:  true,
		Size:         len(cfg),
		SHA256:       hex.EncodeToString(sum[:]),
	}
	dec, err := decodeMCPArtifact(good)
	if err != nil || string(dec.config) != string(cfg) || string(dec.qr) != string(qr) {
		t.Fatalf("valid artifact rejected: %v", err)
	}
	bad := []*cpMCPArtifact{
		{},
		{Filename: "../etc/passwd", ConfigBase64: good.ConfigBase64},
		{Filename: "Bree-NL-AWG-Direct-Laptop.conf", ConfigBase64: good.ConfigBase64},
		{Filename: "br-awg-d-lt01-extra.conf", ConfigBase64: good.ConfigBase64},
		{Filename: "br-awg-c-unknown01.conf", ConfigBase64: good.ConfigBase64},
		{Filename: "rr-hy2-c-lt1000.conf", ConfigBase64: good.ConfigBase64},
		{Filename: "avari-11111111-1111-7111-8111-111111111111.conf", ConfigBase64: "!!!not-base64!!!"},
		{Filename: good.Filename, ConfigBase64: good.ConfigBase64, Size: 1},
		{Filename: good.Filename, ConfigBase64: good.ConfigBase64, SHA256: strings.Repeat("0", 64)},
		{Filename: good.Filename, ConfigBase64: good.ConfigBase64, QRAvailable: true, QRPNGBase64: base64.StdEncoding.EncodeToString([]byte("not-png"))},
	}
	for i, b := range bad {
		if _, err := decodeMCPArtifact(b); err == nil {
			t.Fatalf("bad artifact #%d accepted", i)
		}
	}
}

func TestMCPConfirmationDeliveryAndCallback(t *testing.T) {
	fakeTG, apiBase := startFakeTelegram(t)
	key := deriveBotAPIKey(testToken)
	var mu sync.Mutex
	claimed := 0
	decisions := []string{}
	cp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(botAPIKeyHeader) != key {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/bot/mcp/confirmations/claim":
			if r.Header.Get(telegramUserIDHeader) != "" {
				t.Errorf("claim must not send telegram user header")
			}
			mu.Lock()
			claimed++
			first := claimed == 1
			mu.Unlock()
			if first {
				_ = json.NewEncoder(w).Encode(map[string]any{"item": map[string]any{
					"action_id": "abcd1111-0000-7000-8000-000000000001", "telegram_user_id": "4242",
					"summary": "Создать профиль «Ноутбук» · AmneziaWG", "tool": "prepare_create_profile",
					"expires_at": "2026-12-26T12:00:00Z", "ttl_seconds": 600,
				}})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"item": nil})
		case "/v1/bot/mcp/confirmations/decision":
			if r.Header.Get(telegramUserIDHeader) != "4242" {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			decision, _ := body["decision"].(string)
			mu.Lock()
			decisions = append(decisions, decision)
			mu.Unlock()
			cfg := []byte("FAKE_CONFIG")
			qr := []byte("\x89PNG\r\n\x1a\nqr")
			sum := sha256.Sum256(cfg)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"action": map[string]any{"action_id": body["action_id"], "tool": "prepare_export_profile", "status": "accepted"},
				"artifact": map[string]any{
					"filename": "rv-hy2-c-lt01.yaml", "content_type": "text/plain",
					"config_base64": base64.StdEncoding.EncodeToString(cfg), "qr_png_base64": base64.StdEncoding.EncodeToString(qr),
					"qr_available": true, "size": len(cfg), "sha256": hex.EncodeToString(sum[:]),
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(cp.Close)

	cfg := testConfig(apiBase)
	cfg.ControlPlaneURL = cp.URL
	bot := newTestBot(t, cfg, nil)

	bot.deliverPendingMCPConfirmations(context.Background())
	sent := callsByMethod(fakeTG.snapshot(), "sendMessage")
	if len(sent) != 1 {
		t.Fatalf("sendMessage calls = %d", len(sent))
	}
	text, _ := sent[0].Fields["text"].(string)
	if !strings.Contains(text, "Запрос AI-агента") || !strings.Contains(text, "Ноутбук") {
		t.Fatalf("notification text = %q", text)
	}
	markup, _ := sent[0].Fields["reply_markup"].(map[string]any)
	rows, _ := markup["inline_keyboard"].([]any)
	if len(rows) != 1 {
		t.Fatalf("keyboard = %#v", markup)
	}
	buttons := rows[0].([]any)
	if len(buttons) != 2 {
		t.Fatalf("buttons = %#v", buttons)
	}
	first := buttons[0].(map[string]any)
	if first["callback_data"] != "mcp:abcd1111-0000-7000-8000-000000000001:a" {
		t.Fatalf("approve callback = %#v", first)
	}

	// Нажатие «Подтвердить»: ответ, редактирование сообщения, файл и QR.
	cq := &callbackQuery{
		ID: "cb-1", From: &telegramUser{ID: 4242}, Data: "mcp:abcd1111-0000-7000-8000-000000000001:a",
		Message: &message{MessageID: 10, Text: text, Chat: struct {
			ID   int64  `json:"id"`
			Type string `json:"type"`
		}{ID: 4242, Type: "private"}},
	}
	bot.handleCallbackQuery(context.Background(), cq)
	mu.Lock()
	gotDecisions := append([]string(nil), decisions...)
	mu.Unlock()
	if len(gotDecisions) != 1 || gotDecisions[0] != "approve" {
		t.Fatalf("decisions = %v", gotDecisions)
	}
	calls := fakeTG.snapshot()
	if len(callsByMethod(calls, "answerCallbackQuery")) == 0 || len(callsByMethod(calls, "editMessageText")) == 0 {
		t.Fatalf("callback was not answered/edited")
	}
	docs := callsByMethod(calls, "sendDocument")
	if len(docs) != 1 || docs[0].FileName != "rv-hy2-c-lt01.yaml" || docs[0].FileSize != len("FAKE_CONFIG") {
		t.Fatalf("sendDocument = %#v", docs)
	}
	photos := callsByMethod(calls, "sendPhoto")
	if len(photos) != 1 || photos[0].FileName != "qr.png" || photos[0].FileContentType != "image/png" {
		t.Fatalf("sendPhoto = %#v", photos)
	}
	// В логах/ответах нет секрета.
	for _, c := range docs {
		if strings.Contains(fakeToString(c.Fields), "FAKE_CONFIG") {
			t.Fatalf("config leaked into fields")
		}
	}
}

func fakeToString(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
