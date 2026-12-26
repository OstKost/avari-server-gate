package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const stepUpFailureText = "❌ Не удалось подтвердить действие. Запросите новое подтверждение."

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

type telegramAPIResult struct {
	OK          bool   `json:"ok"`
	Description string `json:"description"`
	Result      struct {
		MessageID int64 `json:"message_id"`
	} `json:"result"`
}

func (n *TelegramBotNotifier) call(ctx context.Context, method string, payload any, out any) error {
	if n == nil || n.Token == "" {
		return errors.New("telegram notifier is not configured")
	}
	base := n.APIBase
	if base == "" {
		base = "https://api.telegram.org"
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return errors.New("telegram request encode failed")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/bot"+n.Token+"/"+method, bytes.NewReader(body))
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
		return errors.New("telegram request failed")
	}
	defer resp.Body.Close()
	var result telegramAPIResult
	_ = json.NewDecoder(resp.Body).Decode(&result)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || !result.OK {
		return fmt.Errorf("telegram request failed with status %d", resp.StatusCode)
	}
	if out != nil {
		if raw, err := json.Marshal(result.Result); err == nil {
			_ = json.Unmarshal(raw, out)
		}
	}
	return nil
}

func (n *TelegramBotNotifier) SendRecoveryCode(ctx context.Context, tgID int64, code string, ttl time.Duration) error {
	text := fmt.Sprintf("Avari Control Plane: одноразовый код восстановления %s. Действует %d мин. Никому не сообщайте код.", code, int(ttl.Minutes()))
	return n.call(ctx, "sendMessage", map[string]any{"chat_id": tgID, "text": text, "disable_web_page_preview": true}, nil)
}

func sanitizeTelegramText(value string, maxRunes int) string {
	value = strings.TrimSpace(value)
	var out strings.Builder
	count := 0
	for _, r := range value {
		if count >= maxRunes {
			break
		}
		if r == '\n' || r == '\r' || r == '\t' || r == '\u2028' || r == '\u2029' {
			r = ' '
		}
		out.WriteRune(r)
		count++
	}
	return strings.TrimSpace(out.String())
}

func (n *TelegramBotNotifier) SendStepUpCode(ctx context.Context, tgID int64, code string, ttl time.Duration, summary, challengeID string) (int64, error) {
	if n == nil || n.Token == "" {
		return 0, errors.New("telegram notifier is not configured")
	}
	summary = sanitizeTelegramText(summary, 200)
	if summary == "" {
		summary = "Подтверждение действия в Avari Keys"
	}
	minutes := int(math.Ceil(ttl.Minutes()))
	if minutes < 1 {
		minutes = 1
	}
	text := "🔐 Подтверждение действия Avari Keys\n\n" + summary + "\n\nКод: " + code +
		fmt.Sprintf("\nДействует %d мин. Никому не сообщайте код.\n\nЕсли вы не подтверждали действие, проигнорируйте сообщение.", minutes)
	keyboard := map[string]any{
		"inline_keyboard": [][]map[string]any{{
			{"text": "✅ Подтвердить", "callback_data": "stepup:ok:" + challengeID},
			{"text": "📋 Скопировать код", "copy_text": map[string]string{"text": code}},
		}},
	}
	var out struct {
		MessageID int64 `json:"message_id"`
	}
	if err := n.call(ctx, "sendMessage", map[string]any{
		"chat_id":                  tgID,
		"text":                     text,
		"disable_web_page_preview": true,
		"reply_markup":             keyboard,
	}, &out); err != nil {
		return 0, err
	}
	if out.MessageID <= 0 {
		return 0, errors.New("telegram returned invalid message id")
	}
	return out.MessageID, nil
}

func (n *TelegramBotNotifier) DeleteMessage(ctx context.Context, chatID, messageID int64) error {
	return n.call(ctx, "deleteMessage", map[string]any{
		"chat_id":    chatID,
		"message_id": messageID,
	}, nil)
}

func (n *TelegramBotNotifier) EditMessageFailure(ctx context.Context, chatID, messageID int64) error {
	return n.call(ctx, "editMessageText", map[string]any{
		"chat_id":                  chatID,
		"message_id":               messageID,
		"text":                     stepUpFailureText,
		"disable_web_page_preview": true,
		"reply_markup":             map[string]any{"inline_keyboard": [][]any{}},
	}, nil)
}

func (n *TelegramBotNotifier) EditMessageConfirmed(ctx context.Context, chatID, messageID int64) error {
	return n.call(ctx, "editMessageText", map[string]any{
		"chat_id":                  chatID,
		"message_id":               messageID,
		"text":                     "✅ Подтверждено. Вернитесь в Avari Keys.",
		"disable_web_page_preview": true,
		"reply_markup":             map[string]any{"inline_keyboard": [][]any{}},
	}, nil)
}

func parseTelegramID(value string) (int64, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil || id <= 0 {
		return 0, errors.New("invalid telegram id")
	}
	return id, nil
}

func (n *TelegramBotNotifier) SendBillingMessage(ctx context.Context, tgID int64, text string) error {
	if n == nil || n.Token == "" {
		return errors.New("telegram notifier is not configured")
	}
	text = sanitizeTelegramText(text, 500)
	if text == "" {
		return errors.New("empty billing message")
	}
	return n.call(ctx, "sendMessage", map[string]any{"chat_id": tgID, "text": text, "disable_web_page_preview": true}, nil)
}
