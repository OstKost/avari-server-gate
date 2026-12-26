package app

import (
	"bytes"
	"os"
	"testing"
	"time"
)

func assertCodeNotInDBFiles(t *testing.T, dbPath string, code string) {
	t.Helper()
	for _, p := range []string{dbPath, dbPath + "-wal"} {
		data, err := os.ReadFile(p)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte(code)) {
			t.Fatalf("plaintext recovery code stored in DB file %s", p)
		}
	}
}

func TestPasswordRecoveryTelegramPollOutbox(t *testing.T) {
	e := newEnv(t)
	e.cfg.TelegramBot.Delivery = "poll"
	u := e.seedUser("polluser", "EXAMPLE_ONLY_Password_123", "user", "active", "777000222")
	old := e.login("polluser", "EXAMPLE_ONLY_Password_123")

	rec := e.request("POST", "/v1/auth/password/forgot", map[string]any{"login": "polluser", "channel": "telegram_bot"}, "", nil)
	if rec.Code != 202 {
		t.Fatalf("forgot: %d %s", rec.Code, rec.Body.String())
	}
	if len(e.notifier.codes) != 0 {
		t.Fatalf("poll mode must not call direct notifier: %+v", e.notifier)
	}

	headers := map[string]string{botAPIKeyHeader: deriveBotAPIKey(e.cfg.TelegramBotToken)}
	// Без ключа бота служебный endpoint недоступен.
	rec = e.request("POST", "/v1/bot/recovery/claim", nil, "", nil)
	if rec.Code != 401 {
		t.Fatalf("claim without bot key: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.request("POST", "/v1/bot/recovery/claim", nil, "", headers)
	if rec.Code != 200 {
		t.Fatalf("claim: %d %s", rec.Code, rec.Body.String())
	}
	item, _ := decodeBody(t, rec)["item"].(map[string]any)
	if item == nil {
		t.Fatalf("no recovery item: %s", rec.Body.String())
	}
	id, _ := item["id"].(string)
	code, _ := item["code"].(string)
	if id == "" || len(code) != 10 || item["telegram_user_id"] != "777000222" {
		t.Fatalf("unexpected recovery item: %#v", item)
	}
	containsSecretLeak(e, code)
	assertCodeNotInDBFiles(t, e.dbPath, code)

	// Lease: повторный claim сразу не выдаёт тот же код, а после истечения lease — выдаёт.
	rec = e.request("POST", "/v1/bot/recovery/claim", nil, "", headers)
	if decodeBody(t, rec)["item"] != nil {
		t.Fatalf("leased item claimed twice: %s", rec.Body.String())
	}
	e.advance(61 * time.Second)
	rec = e.request("POST", "/v1/bot/recovery/claim", nil, "", headers)
	item2, _ := decodeBody(t, rec)["item"].(map[string]any)
	if item2 == nil || item2["id"] != id || item2["code"] != code {
		t.Fatalf("lease expiry must return same item: %#v", item2)
	}
	// Ошибка доставки возвращает запись в pending.
	rec = e.request("POST", "/v1/bot/recovery/"+id+"/failed", nil, "", headers)
	if rec.Code != 204 {
		t.Fatalf("failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.request("POST", "/v1/bot/recovery/claim", nil, "", headers)
	item3, _ := decodeBody(t, rec)["item"].(map[string]any)
	if item3 == nil || item3["id"] != id {
		t.Fatalf("failed item was not requeued: %s", rec.Body.String())
	}
	rec = e.request("POST", "/v1/bot/recovery/"+id+"/sent", nil, "", headers)
	if rec.Code != 204 {
		t.Fatalf("sent: %d %s", rec.Code, rec.Body.String())
	}
	// Повторный ack идемпотентен, новых записей нет.
	if rec := e.request("POST", "/v1/bot/recovery/"+id+"/sent", nil, "", headers); rec.Code != 204 {
		t.Fatalf("idempotent sent: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.request("POST", "/v1/bot/recovery/claim", nil, "", headers)
	if decodeBody(t, rec)["item"] != nil {
		t.Fatalf("sent item claimed again: %s", rec.Body.String())
	}

	// Код из outbox работает как обычный OTP и отзывает сессии.
	rec = e.request("POST", "/v1/auth/password/reset", map[string]any{"login": u.Login, "code": code, "new_password": "EXAMPLE_ONLY_NewPassword_456"}, "", nil)
	if rec.Code != 200 {
		t.Fatalf("reset: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.request("GET", "/v1/me", nil, old.Access, nil); rec.Code != 401 {
		t.Fatalf("old session not revoked: %d", rec.Code)
	}
	if rec := e.request("POST", "/v1/auth/login", map[string]any{"login": "polluser", "password": "EXAMPLE_ONLY_NewPassword_456"}, "", nil); rec.Code != 200 {
		t.Fatalf("new password login: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.request("POST", "/v1/auth/password/reset", map[string]any{"login": u.Login, "code": code, "new_password": "EXAMPLE_ONLY_NewPassword_789"}, "", nil)
	if rec.Code != 401 || errCode(decodeBody(t, rec)) != "INVALID_CODE" {
		t.Fatalf("reused code: %d %s", rec.Code, rec.Body.String())
	}
	assertCodeNotInDBFiles(t, e.dbPath, code)
}
