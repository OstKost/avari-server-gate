package telegrambot

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestProfileConstantsFitTelegramLimits(t *testing.T) {
	if n := utf8.RuneCountInString(BotName); n == 0 || n > 64 {
		t.Fatalf("BotName length = %d", n)
	}
	if n := utf8.RuneCountInString(BotShortDescription); n == 0 || n > 120 {
		t.Fatalf("BotShortDescription length = %d", n)
	}
	if n := utf8.RuneCountInString(BotDescription); n == 0 || n > 512 {
		t.Fatalf("BotDescription length = %d", n)
	}
}

func TestSetupProfileAppliesFieldsCommandsMenuAndAvatar(t *testing.T) {
	fake, apiBase := startFakeTelegram(t)
	bot := newTestBot(t, testConfig(apiBase), nil)
	avatar := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F'}
	err := bot.SetupProfile(context.Background(), ProfileConfig{
		Name:             "Avari Keys Test",
		ShortDescription: "Коротко о боте",
		Description:      "Полное описание бота",
	}, avatar)
	if err != nil {
		t.Fatal(err)
	}
	calls := fake.snapshot()
	wantMethods := []string{
		"setMyName", "setMyShortDescription", "setMyDescription", "setMySettings",
		"setMyCommands", "setChatMenuButton", "setMyProfilePhoto",
	}
	if len(calls) != len(wantMethods) {
		got := make([]string, len(calls))
		for i, call := range calls {
			got[i] = call.Method
		}
		t.Fatalf("methods = %v", got)
	}
	for i, want := range wantMethods {
		if calls[i].Method != want {
			t.Fatalf("calls[%d] = %s, want %s", i, calls[i].Method, want)
		}
	}
	if calls[0].Fields["name"] != "Avari Keys Test" {
		t.Fatalf("setMyName = %#v", calls[0].Fields)
	}
	if calls[1].Fields["short_description"] != "Коротко о боте" || calls[2].Fields["description"] != "Полное описание бота" {
		t.Fatalf("descriptions = %#v / %#v", calls[1].Fields, calls[2].Fields)
	}
	settings := calls[3].Fields
	for _, key := range []string{
		"can_join_groups", "can_read_all_group_messages", "supports_inline_queries",
		"can_connect_to_business", "supports_guest_queries", "has_topics_enabled",
	} {
		if value, ok := settings[key].(bool); !ok || value {
			t.Fatalf("setting %s = %#v, want false", key, settings[key])
		}
	}
	commands := calls[4].Fields["commands"].([]any)
	if len(commands) != 3 {
		t.Fatalf("commands = %#v", commands)
	}
	menu := calls[5].Fields["menu_button"].(map[string]any)
	if menu["type"] != "web_app" || menu["text"] != "Открыть Avari Keys" || menu["web_app"].(map[string]any)["url"] != "https://cp.avari.dev/tma" {
		t.Fatalf("menu button = %#v", menu)
	}
	photo := calls[6]
	if photo.FileField != "avatar" || photo.FileName != "avatar.jpg" || photo.FileContentType != "image/jpeg" || photo.FileSize != len(avatar) {
		t.Fatalf("avatar upload = %+v", photo)
	}
	if value, _ := photo.Fields["photo"].(string); !strings.Contains(value, "attach://avatar") || !strings.Contains(value, `"type":"static"`) {
		t.Fatalf("avatar photo field = %#v", photo.Fields["photo"])
	}
}

func TestSetupProfileDefaultsAndRejectsInvalidAvatar(t *testing.T) {
	fake, apiBase := startFakeTelegram(t)
	bot := newTestBot(t, testConfig(apiBase), nil)
	if err := bot.SetupProfile(context.Background(), ProfileConfig{}, []byte("not a jpeg")); err == nil {
		t.Fatal("invalid avatar accepted")
	}
	if calls := fake.snapshot(); len(calls) != 0 {
		t.Fatalf("API called before avatar validation: %#v", calls)
	}
	if err := bot.SetupProfile(context.Background(), ProfileConfig{}, nil); err != nil {
		t.Fatal(err)
	}
	calls := fake.snapshot()
	if len(calls) != 6 {
		t.Fatalf("calls = %d: %#v", len(calls), calls)
	}
	if calls[0].Fields["name"] != BotName || calls[1].Fields["short_description"] != BotShortDescription || calls[2].Fields["description"] != BotDescription {
		t.Fatalf("defaults not applied: %#v %#v %#v", calls[0].Fields, calls[1].Fields, calls[2].Fields)
	}
}

func TestSetupProfileSanitizesTelegramError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"ok":false,"error_code":401,"description":"Unauthorized"}`))
	}))
	defer server.Close()
	bot := newTestBot(t, testConfig(server.URL), nil)
	err := bot.SetupProfile(context.Background(), ProfileConfig{}, nil)
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), testToken) {
		t.Fatal("token leaked in setup error")
	}
	if !strings.Contains(err.Error(), "setMyName failed") {
		t.Fatalf("error = %v", err)
	}
}
