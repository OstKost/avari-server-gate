package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestValidateInitData(t *testing.T) {
	bot := "EXAMPLE_FAKE_BOT_TOKEN"
	now := time.Unix(1_800_000_000, 0).UTC()
	valid := SignInitData(bot, 100000001, "example_user", now.Add(-time.Minute), "AAHfakEquery")
	got, err := ValidateInitData(valid, bot, now, 15*time.Minute)
	if err != nil {
		t.Fatalf("valid initData rejected: %v", err)
	}
	if got.User.ID != 100000001 || got.QueryID != "AAHfakEquery" {
		t.Fatalf("unexpected parsed initData: %+v", got)
	}
	// невалидная подпись / подмена
	tampered := strings.Replace(valid, "AAHfakEquery", "AAHfakeOTHER", 1)
	if _, err := ValidateInitData(tampered, bot, now, 15*time.Minute); err != ErrInvalidInitData {
		t.Fatalf("tampered initData accepted: %v", err)
	}
	// чужой bot token
	if _, err := ValidateInitData(valid, "OTHER_FAKE_BOT_TOKEN", now, 15*time.Minute); err != ErrInvalidInitData {
		t.Fatalf("wrong bot token accepted: %v", err)
	}
	// просроченный auth_date (16 минут)
	expired := SignInitData(bot, 100000001, "example_user", now.Add(-16*time.Minute), "AAHfakEquery2")
	if _, err := ValidateInitData(expired, bot, now, 15*time.Minute); err != ErrExpiredInitData {
		t.Fatalf("expired initData accepted: %v", err)
	}
	// будущий auth_date
	future := SignInitData(bot, 100000001, "example_user", now.Add(5*time.Minute), "AAHfakEquery3")
	if _, err := ValidateInitData(future, bot, now, 15*time.Minute); err != ErrExpiredInitData {
		t.Fatalf("future auth_date accepted: %v", err)
	}
	// query_id необязателен: Telegram может не присылать его (Main Mini App/меню)
	noQuery := SignInitData(bot, 100000001, "example_user", now, "")
	got, err = ValidateInitData(noQuery, bot, now, 15*time.Minute)
	if err != nil {
		t.Fatalf("initData without query_id rejected: %v", err)
	}
	if got.QueryID != "" || got.User.ID != 100000001 {
		t.Fatalf("unexpected parsed initData without query_id: %+v", got)
	}
	// дублирующийся query_id по-прежнему отклоняется
	dupQuery := noQuery + "&query_id=AAHdup"
	if _, err := ValidateInitData(dupQuery, bot, now, 15*time.Minute); err != ErrInvalidInitData {
		t.Fatalf("duplicate query_id accepted: %v", err)
	}
	// signature участвует в HMAC data-check-string для hash (Bot API 8.0+)
	sigBase := url.Values{}
	sigBase.Set("auth_date", strconv.FormatInt(now.Unix(), 10))
	sigBase.Set("user", `{"id":100000001,"username":"example_user"}`)
	sigBase.Set("signature", "EXAMPLE_SIGNATURE_VALUE")
	keys := []string{"auth_date", "signature", "user"}
	lines := make([]string, 0, len(keys))
	for _, k := range keys {
		lines = append(lines, k+"="+sigBase.Get(k))
	}
	secret := hmacSHA256Test([]byte("WebAppData"), []byte(bot))
	sigBase.Set("hash", hex.EncodeToString(hmacSHA256Test(secret, []byte(strings.Join(lines, "\n")))))
	if got, err := ValidateInitData(sigBase.Encode(), bot, now, 15*time.Minute); err != nil || got.User.ID != 100000001 {
		t.Fatalf("initData with signature rejected: %+v %v", got, err)
	}
	// отсутствует hash
	if _, err := ValidateInitData("auth_date=1800000000&user=%7B%22id%22%3A1%7D&query_id=x", bot, now, 15*time.Minute); err != ErrInvalidInitData {
		t.Fatalf("missing hash accepted: %v", err)
	}
}

func hmacSHA256Test(key, data []byte) []byte {
	h := hmac.New(sha256.New, key)
	h.Write(data)
	return h.Sum(nil)
}
