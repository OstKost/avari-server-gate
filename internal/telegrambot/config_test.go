package telegrambot

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTokenFilePolicy(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "token")
	if err := os.WriteFile(path, []byte(testToken), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadToken(path); err == nil {
		t.Fatal("world-readable token accepted")
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	token, err := LoadToken(path)
	if err != nil || token != testToken {
		t.Fatalf("LoadToken = %q, %v", token, err)
	}
	link := filepath.Join(dir, "token-link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadToken(link); err == nil {
		t.Fatal("symlink token accepted")
	}
	if err := os.WriteFile(path, []byte("not-a-token"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadToken(path); err == nil || strings.Contains(err.Error(), "not-a-token") {
		t.Fatalf("invalid token error = %v", err)
	}
}

func TestLoadConfigDefaultsAndValidation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{
		"token_file": "/etc/avari-bot/bot-token",
		"start_url": "https://cp.avari.dev/tma",
		"web_lk_url": "https://cp.avari.dev/app",
		"profile": {
			"name": "Avari Keys",
			"short_description": "short",
			"description": "long",
			"avatar_file": "/etc/avari-bot/avatar.jpg"
		}
	}`)
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MenuButtonText != "Открыть Avari Keys" || cfg.PollTimeoutSeconds != 25 || cfg.MaxUpdateAgeSeconds != 600 || cfg.LoaderDelayMS != 700 {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.APIBase != "https://api.telegram.org" || cfg.loaderDelay.Milliseconds() != 700 {
		t.Fatalf("normalized config = %+v", cfg)
	}
	write(`{"token_file":"/etc/avari-bot/bot-token","start_url":"https://cp.avari.dev/tma","unknown":1}`)
	if _, err := LoadConfig(path); err == nil {
		t.Fatal("unknown field accepted")
	}
	write(`{"token_file":"relative","start_url":"https://cp.avari.dev/tma"}`)
	if _, err := LoadConfig(path); err == nil {
		t.Fatal("relative token_file accepted")
	}
	write(`{"token_file":"/etc/avari-bot/bot-token","start_url":"http://cp.avari.dev/tma"}`)
	if _, err := LoadConfig(path); err == nil {
		t.Fatal("http start_url accepted")
	}
	write(`{"token_file":"/etc/avari-bot/bot-token","start_url":"https://cp.avari.dev/tma","menu_button_text":"` + strings.Repeat("x", 65) + `"}`)
	if _, err := LoadConfig(path); err == nil {
		t.Fatal("overlong menu button accepted")
	}
	write(`{"token_file":"/etc/avari-bot/bot-token","start_url":"https://cp.avari.dev/tma","loader_delay_ms":10001}`)
	if _, err := LoadConfig(path); err == nil {
		t.Fatal("overlong loader delay accepted")
	}
	write(`{"token_file":"/etc/avari-bot/bot-token","start_url":"https://cp.avari.dev/tma","api_base":"http://example.com"}`)
	if _, err := LoadConfig(path); err == nil {
		t.Fatal("non-loopback http api_base accepted")
	}
	write(`{"token_file":"/etc/avari-bot/bot-token","start_url":"https://cp.avari.dev/tma","api_base":"http://127.0.0.1:9999"}`)
	if _, err := LoadConfig(path); err != nil {
		t.Fatalf("loopback http api_base rejected: %v", err)
	}
	write(`{"token_file":"/etc/avari-bot/bot-token","start_url":"https://cp.avari.dev/tma","profile":{"avatar_file":"avatar.png"}}`)
	if _, err := LoadConfig(path); err == nil {
		t.Fatal("non-JPEG avatar path accepted")
	}
	write(`{"token_file":"/etc/avari-bot/bot-token","start_url":"https://cp.avari.dev/tma","profile":{"short_description":"` + strings.Repeat("я", 121) + `"}}`)
	if _, err := LoadConfig(path); err == nil {
		t.Fatal("overlong short description accepted")
	}
}

func TestLoadAvatar(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "avatar.jpg")
	if err := os.WriteFile(good, []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10}, 0600); err != nil {
		t.Fatal(err)
	}
	data, err := LoadAvatar(good)
	if err != nil || len(data) != 6 {
		t.Fatalf("LoadAvatar = %d, %v", len(data), err)
	}
	bad := filepath.Join(dir, "bad.jpg")
	if err := os.WriteFile(bad, []byte("not a jpeg"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadAvatar(bad); err == nil {
		t.Fatal("non-JPEG accepted")
	}
}
