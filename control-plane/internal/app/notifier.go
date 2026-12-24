package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

// TelegramBotNotifier отправляет OTP через Telegram Bot API. Токен передаётся
// только в URL запроса к api.telegram.org и никогда не логируется и не
// возвращается в тексте ошибок. Если токен не задан, уведомления отключены.
type TelegramBotNotifier struct {
	Token   string
	APIBase string
	Client  *http.Client
}

func NewTelegramBotNotifier(token string) *TelegramBotNotifier {
	return &TelegramBotNotifier{
		Token:   token,
		APIBase: "https://api.telegram.org",
		Client:  &http.Client{Timeout: 10 * time.Second},
	}
}

func (n *TelegramBotNotifier) SendRecoveryCode(ctx context.Context, tgID int64, code string, ttl time.Duration) error {
	if n == nil || n.Token == "" {
		return errors.New("telegram notifier is not configured")
	}
	base := n.APIBase
	if base == "" {
		base = "https://api.telegram.org"
	}
	text := fmt.Sprintf("Avari Control Plane: одноразовый код восстановления %s. Действует %d мин. Никому не сообщайте код.", code, int(ttl.Minutes()))
	payload, _ := json.Marshal(map[string]any{"chat_id": tgID, "text": text, "disable_web_page_preview": true})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/bot"+n.Token+"/sendMessage", bytes.NewReader(payload))
	if err != nil {
		return errors.New("telegram request build failed")
	}
	req.Header.Set("Content-Type", "application/json")
	client := n.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		// Не оборачиваем err: он может содержать URL с токеном.
		return fmt.Errorf("telegram send failed for chat %s", strconv.FormatInt(tgID, 10))
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("telegram send failed with status %d", resp.StatusCode)
	}
	return nil
}
