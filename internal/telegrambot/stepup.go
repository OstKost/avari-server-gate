package telegrambot

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	stepUpFailureMessageText = "❌ Не удалось подтвердить действие. Запросите новое подтверждение."
	stepUpConfirmedText      = "✅ Подтверждено. Вернитесь в Avari Keys."
)

type cpStepUpItem struct {
	ID             string `json:"id"`
	ChallengeID    string `json:"challenge_id"`
	TelegramUserID string `json:"telegram_user_id"`
	Summary        string `json:"summary"`
	Code           string `json:"code"`
	ExpiresAt      string `json:"expires_at"`
	TTLSeconds     int    `json:"ttl_seconds"`
}

type cpStepUpClaim struct {
	Item *cpStepUpItem `json:"item"`
}

type cpMessageActionItem struct {
	ID        string `json:"id"`
	ChatID    string `json:"chat_id"`
	MessageID string `json:"message_id"`
	Action    string `json:"action"`
}

type cpMessageActionClaim struct {
	Item *cpMessageActionItem `json:"item"`
}

func (b *Bot) claimStepUpOutbox(ctx context.Context) (*cpStepUpItem, error) {
	var out cpStepUpClaim
	if err := b.cpServiceRequest(ctx, http.MethodPost, "/v1/bot/step-up/claim", nil, &out); err != nil {
		return nil, err
	}
	return out.Item, nil
}

func (b *Bot) ackStepUpSent(ctx context.Context, id string, messageID int64) error {
	return b.cpServiceRequest(ctx, http.MethodPost, "/v1/bot/step-up/"+url.PathEscape(id)+"/sent",
		map[string]any{"message_id": messageID}, nil)
}

func (b *Bot) reportStepUpFailed(ctx context.Context, id string) error {
	return b.cpServiceRequest(ctx, http.MethodPost, "/v1/bot/step-up/"+url.PathEscape(id)+"/failed", nil, nil)
}

func (b *Bot) confirmStepUp(ctx context.Context, telegramUserID int64, challengeID string) error {
	return b.cpRequest(ctx, http.MethodPost, "/v1/bot/step-up/confirm", telegramUserID,
		map[string]any{"challenge_id": challengeID}, nil)
}

func (b *Bot) claimMessageAction(ctx context.Context) (*cpMessageActionItem, error) {
	var out cpMessageActionClaim
	if err := b.cpServiceRequest(ctx, http.MethodPost, "/v1/bot/message-actions/claim", nil, &out); err != nil {
		return nil, err
	}
	return out.Item, nil
}

func (b *Bot) ackMessageActionDone(ctx context.Context, id string) error {
	return b.cpServiceRequest(ctx, http.MethodPost, "/v1/bot/message-actions/"+url.PathEscape(id)+"/done", nil, nil)
}

func (b *Bot) failMessageAction(ctx context.Context, id string) error {
	return b.cpServiceRequest(ctx, http.MethodPost, "/v1/bot/message-actions/"+url.PathEscape(id)+"/failed", nil, nil)
}

func buildStepUpMessage(summary, code string, ttlSeconds int) string {
	summary = sanitizeAdminText(summary, 200)
	if summary == "" {
		summary = "Подтверждение действия в Avari Keys"
	}
	minutes := (ttlSeconds + 59) / 60
	if minutes < 1 {
		minutes = 1
	}
	return "🔐 Подтверждение действия Avari Keys\n\n" + summary + "\n\nКод: " + code +
		fmt.Sprintf("\nДействует %d мин. Никому не сообщайте код.\n\nЕсли вы не подтверждали действие, проигнорируйте сообщение.", minutes)
}

func validStepUpCode(code string) bool {
	if len(code) < 4 || len(code) > 12 {
		return false
	}
	for i := 0; i < len(code); i++ {
		if code[i] < '0' || code[i] > '9' {
			return false
		}
	}
	return true
}

func (b *Bot) sendStepUpMessage(ctx context.Context, item *cpStepUpItem) (int64, error) {
	tgID, err := strconv.ParseInt(strings.TrimSpace(item.TelegramUserID), 10, 64)
	if err != nil || tgID <= 0 {
		return 0, errors.New("invalid telegram user id")
	}
	code := strings.TrimSpace(item.Code)
	if !validStepUpCode(code) {
		return 0, errors.New("invalid step-up code")
	}
	challengeID := strings.TrimSpace(item.ChallengeID)
	if challengeID == "" {
		challengeID = strings.TrimSpace(item.ID)
	}
	if challengeID == "" || !adminCallbackIDRe.MatchString(challengeID) {
		return 0, errors.New("invalid step-up challenge id")
	}
	text := buildStepUpMessage(item.Summary, code, item.TTLSeconds)
	markup := inlineKeyboard{InlineKeyboard: [][]inlineButton{{
		{Text: "✅ Подтвердить", CallbackData: "stepup:ok:" + challengeID},
		{Text: "📋 Скопировать код", CopyText: &copyTextButton{Text: code}},
	}}}
	return b.sendMessageWithID(ctx, map[string]any{
		"chat_id":                  tgID,
		"text":                     text,
		"disable_web_page_preview": true,
		"reply_markup":             markup,
	})
}

func (b *Bot) deliverPendingStepUp(ctx context.Context) {
	for i := 0; i < maxRecoveryDeliveriesPerTick; i++ {
		if ctx.Err() != nil {
			return
		}
		item, err := b.claimStepUpOutbox(ctx)
		if err != nil {
			if ctx.Err() == nil {
				b.logger.Printf("control plane step-up claim failed: %s", cpErrorMessage(err))
			}
			return
		}
		if item == nil {
			return
		}
		challengeID := strings.TrimSpace(item.ChallengeID)
		if challengeID == "" {
			challengeID = strings.TrimSpace(item.ID)
		}
		if challengeID == "" {
			return
		}
		msgID, err := b.sendStepUpMessage(ctx, item)
		if err != nil {
			b.logger.Printf("telegram step-up delivery failed challenge_id=%s", sanitizeAdminText(challengeID, 64))
			if failErr := b.reportStepUpFailed(ctx, challengeID); failErr != nil && ctx.Err() == nil {
				b.logger.Printf("control plane step-up failure report failed challenge_id=%s", sanitizeAdminText(challengeID, 64))
			}
			return
		}
		if err := b.ackStepUpSent(ctx, challengeID, msgID); err != nil {
			if ctx.Err() == nil {
				b.logger.Printf("control plane step-up ack failed challenge_id=%s", sanitizeAdminText(challengeID, 64))
			}
			continue
		}
		b.logger.Printf("telegram step-up delivered challenge_id=%s", sanitizeAdminText(challengeID, 64))
	}
}

func (b *Bot) processPendingMessageActions(ctx context.Context) {
	for i := 0; i < maxRecoveryDeliveriesPerTick; i++ {
		if ctx.Err() != nil {
			return
		}
		item, err := b.claimMessageAction(ctx)
		if err != nil {
			if ctx.Err() == nil {
				b.logger.Printf("control plane message action claim failed: %s", cpErrorMessage(err))
			}
			return
		}
		if item == nil || strings.TrimSpace(item.ID) == "" {
			return
		}
		chatID, err1 := strconv.ParseInt(strings.TrimSpace(item.ChatID), 10, 64)
		messageID, err2 := strconv.ParseInt(strings.TrimSpace(item.MessageID), 10, 64)
		var opErr error
		switch {
		case err1 != nil || err2 != nil || chatID <= 0 || messageID <= 0:
			opErr = errors.New("invalid message reference")
		case item.Action == "delete":
			opErr = b.deleteMessage(ctx, chatID, messageID)
		case item.Action == "fail":
			opErr = b.editMessageTextErr(ctx, chatID, messageID, stepUpFailureMessageText)
		default:
			opErr = errors.New("unknown message action")
		}
		if opErr != nil {
			b.logger.Printf("telegram message action failed action=%s", sanitizeAdminText(item.Action, 16))
			if failErr := b.failMessageAction(ctx, item.ID); failErr != nil && ctx.Err() == nil {
				b.logger.Printf("control plane message action failure report failed")
			}
			continue
		}
		if err := b.ackMessageActionDone(ctx, item.ID); err != nil && ctx.Err() == nil {
			b.logger.Printf("control plane message action ack failed")
		}
	}
}

func (b *Bot) runStepUpLoop(ctx context.Context) {
	interval := b.cfg.stepUpPoll
	if interval <= 0 {
		interval = defaultStepUpPollSeconds * time.Second
	}
	b.deliverPendingStepUp(ctx)
	b.processPendingMessageActions(ctx)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			b.deliverPendingStepUp(ctx)
			b.processPendingMessageActions(ctx)
		}
	}
}

func (b *Bot) handleStepUpCallback(ctx context.Context, cq *callbackQuery) bool {
	if cq == nil || !strings.HasPrefix(cq.Data, "stepup:") {
		return false
	}
	if !strings.HasPrefix(cq.Data, "stepup:ok:") {
		b.answerCallbackQuery(ctx, cq.ID, "Некорректное действие.")
		return true
	}
	challengeID := strings.TrimSpace(strings.TrimPrefix(cq.Data, "stepup:ok:"))
	if !adminCallbackIDRe.MatchString(challengeID) {
		b.answerCallbackQuery(ctx, cq.ID, "Некорректное действие.")
		return true
	}
	chatID := cq.Message.Chat.ID
	messageID := cq.Message.MessageID
	if b.controlPlaneURL == "" || b.controlPlaneKey == "" {
		b.answerCallbackQuery(ctx, cq.ID, "Подтверждение не настроено")
		_ = b.editMessageTextErr(ctx, chatID, messageID, stepUpFailureMessageText)
		return true
	}
	if err := b.confirmStepUp(ctx, cq.From.ID, challengeID); err != nil {
		b.answerCallbackQuery(ctx, cq.ID, "Не удалось подтвердить")
		_ = b.editMessageTextErr(ctx, chatID, messageID, stepUpFailureMessageText)
		b.logger.Printf("telegram step-up confirm failed user_id=%d", cq.From.ID)
		return true
	}
	b.answerCallbackQuery(ctx, cq.ID, "Подтверждено")
	if err := b.deleteMessage(ctx, chatID, messageID); err != nil {
		if eerr := b.editMessageTextErr(ctx, chatID, messageID, stepUpConfirmedText); eerr != nil {
			b.logger.Printf("telegram step-up message cleanup failed user_id=%d", cq.From.ID)
		}
	}
	b.logger.Printf("telegram step-up confirmed user_id=%d", cq.From.ID)
	return true
}
