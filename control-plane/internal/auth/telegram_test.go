package auth

import (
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
	// отсутствует query_id
	noQuery := SignInitData(bot, 100000001, "example_user", now, "")
	if _, err := ValidateInitData(noQuery, bot, now, 15*time.Minute); err != ErrInvalidInitData {
		t.Fatalf("missing query_id accepted: %v", err)
	}
	// отсутствует hash
	if _, err := ValidateInitData("auth_date=1800000000&user=%7B%22id%22%3A1%7D&query_id=x", bot, now, 15*time.Minute); err != ErrInvalidInitData {
		t.Fatalf("missing hash accepted: %v", err)
	}
}
