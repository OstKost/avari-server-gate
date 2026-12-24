package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

var (
	ErrInvalidInitData = errors.New("invalid init data")
	ErrExpiredInitData = errors.New("init data expired")
)

type TelegramUser struct {
	ID        int64  `json:"id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
}

type InitData struct {
	AuthDate  time.Time
	User      TelegramUser
	QueryID   string
	RawFields int
}

// ValidateInitData проверяет сырую строку Telegram WebApp initData.
// Алгоритм: secret_key = HMAC_SHA256(key="WebAppData", msg=bot_token);
// hash = HMAC_SHA256(key=secret_key, msg=data_check_string), где
// data_check_string = отсортированные по ключу пары key=value (кроме hash),
// соединённые "\n". Сравнение constant-time. initDataUnsafe не используется.
func ValidateInitData(raw, botToken string, now time.Time, maxAge time.Duration) (*InitData, error) {
	if raw == "" || botToken == "" {
		return nil, ErrInvalidInitData
	}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return nil, ErrInvalidInitData
	}
	// Защита от дублирующихся ключей: url.ParseQuery склеивает значения, но
	// для security-полей это недопустимо. query_id необязателен по документации
	// Telegram (отсутствует, например, при запуске Main Mini App / из меню),
	// поэтому повторяться он не должен, но его отсутствие допустимо.
	for _, key := range []string{"hash", "auth_date", "user"} {
		if len(values[key]) != 1 {
			return nil, ErrInvalidInitData
		}
	}
	if len(values["query_id"]) > 1 {
		return nil, ErrInvalidInitData
	}
	gotHash := values.Get("hash")
	if len(gotHash) != 64 {
		return nil, ErrInvalidInitData
	}
	var keys []string
	for k := range values {
		if k == "hash" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var sb strings.Builder
	for i, k := range keys {
		if i > 0 {
			sb.WriteByte('\n')
		}
		sb.WriteString(k)
		sb.WriteByte('=')
		sb.WriteString(values.Get(k))
	}
	secret := hmac.New(sha256.New, []byte("WebAppData"))
	secret.Write([]byte(botToken))
	secretKey := secret.Sum(nil)
	mac := hmac.New(sha256.New, secretKey)
	mac.Write([]byte(sb.String()))
	expected := hex.EncodeToString(mac.Sum(nil))
	if !subtleCompareHex(expected, gotHash) {
		return nil, ErrInvalidInitData
	}
	authUnix, err := strconv.ParseInt(values.Get("auth_date"), 10, 64)
	if err != nil || authUnix <= 0 {
		return nil, ErrInvalidInitData
	}
	authTime := time.Unix(authUnix, 0)
	if authTime.After(now.Add(60*time.Second)) || now.Sub(authTime) > maxAge {
		return nil, ErrExpiredInitData
	}
	var user TelegramUser
	if err := json.Unmarshal([]byte(values.Get("user")), &user); err != nil || user.ID == 0 {
		return nil, ErrInvalidInitData
	}
	queryID := values.Get("query_id")
	return &InitData{AuthDate: authTime, User: user, QueryID: queryID, RawFields: len(keys)}, nil
}

// SignInitData создаёт валидную строку initData для тестов/фикстур (botToken
// должен быть фиктивным тестовым значением).
func SignInitData(botToken string, userID int64, username string, authDate time.Time, queryID string) string {
	userJSON, _ := json.Marshal(TelegramUser{ID: userID, Username: username, FirstName: "Test"})
	vals := url.Values{}
	vals.Set("auth_date", strconv.FormatInt(authDate.Unix(), 10))
	vals.Set("query_id", queryID)
	vals.Set("user", string(userJSON))
	keys := make([]string, 0, len(vals))
	for k := range vals {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var lines []string
	for _, k := range keys {
		lines = append(lines, k+"="+vals.Get(k))
	}
	secret := hmac.New(sha256.New, []byte("WebAppData"))
	secret.Write([]byte(botToken))
	mac := hmac.New(sha256.New, secret.Sum(nil))
	mac.Write([]byte(strings.Join(lines, "\n")))
	vals.Set("hash", hex.EncodeToString(mac.Sum(nil)))
	return vals.Encode()
}

func subtleCompareHex(expected, got string) bool {
	if len(expected) != len(got) {
		return false
	}
	return hmac.Equal([]byte(expected), []byte(got))
}
