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
	maxAvailabilityDeliveriesPerTick = 100
	availabilityKindUnavailable      = "node_unavailable"
	availabilityKindRecovered        = "node_recovered"
	availabilityVoteWorks            = "works"
	availabilityVoteNotWorks         = "not_works"
)

type cpUserNotification struct {
	ID               string         `json:"id"`
	EventID          string         `json:"event_id"`
	TelegramUserID   string         `json:"telegram_user_id"`
	Kind             string         `json:"kind"`
	AffectedProfiles int            `json:"affected_profiles"`
	Payload          map[string]any `json:"payload"`
	ExpiresAt        string         `json:"expires_at"`
	TTLSeconds       int            `json:"ttl_seconds"`
}

type cpUserNotificationClaim struct {
	Item *cpUserNotification `json:"item"`
}

type cpAvailabilityFeedbackResponse struct {
	Recorded bool `json:"recorded"`
	Works    int  `json:"works"`
	NotWorks int  `json:"not_works"`
}

func (b *Bot) claimUserNotification(ctx context.Context) (*cpUserNotification, error) {
	var out cpUserNotificationClaim
	if err := b.cpServiceRequest(ctx, http.MethodPost, "/v1/bot/availability/notifications/claim", nil, &out); err != nil {
		return nil, err
	}
	return out.Item, nil
}

func (b *Bot) ackUserNotification(ctx context.Context, id string) error {
	return b.cpServiceRequest(ctx, http.MethodPost, "/v1/bot/availability/notifications/"+url.PathEscape(id)+"/sent", nil, nil)
}

func (b *Bot) failUserNotification(ctx context.Context, id string) error {
	return b.cpServiceRequest(ctx, http.MethodPost, "/v1/bot/availability/notifications/"+url.PathEscape(id)+"/failed", nil, nil)
}

func (b *Bot) submitAvailabilityFeedback(ctx context.Context, telegramUserID int64, eventID, kind, vote string) (*cpAvailabilityFeedbackResponse, error) {
	var out cpAvailabilityFeedbackResponse
	if err := b.cpRequest(ctx, http.MethodPost, "/v1/bot/availability/feedback", telegramUserID, map[string]any{
		"event_id": eventID,
		"kind":     kind,
		"vote":     vote,
	}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (b *Bot) runAvailabilityLoop(ctx context.Context) {
	interval := b.cfg.availabilityPoll
	if interval <= 0 {
		interval = defaultAvailabilityPollSeconds * time.Second
	}
	b.deliverPendingUserNotifications(ctx)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			b.deliverPendingUserNotifications(ctx)
		}
	}
}

func (b *Bot) deliverPendingUserNotifications(ctx context.Context) {
	for i := 0; i < maxAvailabilityDeliveriesPerTick; i++ {
		if ctx.Err() != nil {
			return
		}
		item, err := b.claimUserNotification(ctx)
		if err != nil {
			if ctx.Err() == nil {
				b.logger.Printf("control plane availability notification claim failed: %s", cpErrorMessage(err))
			}
			return
		}
		if item == nil || strings.TrimSpace(item.ID) == "" {
			return
		}
		chatID, err := strconv.ParseInt(strings.TrimSpace(item.TelegramUserID), 10, 64)
		if err != nil || chatID <= 0 {
			b.logger.Printf("telegram availability notification invalid recipient notification_id=%s", sanitizeAdminText(item.ID, 64))
			_ = b.failUserNotification(ctx, item.ID)
			continue
		}
		text, markup, err := buildUserNotificationMessage(item)
		if err != nil {
			b.logger.Printf("telegram availability notification build failed notification_id=%s", sanitizeAdminText(item.ID, 64))
			_ = b.failUserNotification(ctx, item.ID)
			continue
		}
		payload := map[string]any{
			"chat_id":                  chatID,
			"text":                     text,
			"disable_web_page_preview": true,
		}
		if len(markup.InlineKeyboard) > 0 {
			payload["reply_markup"] = markup
		}
		if err := b.sendMessage(ctx, payload); err != nil {
			b.logger.Printf("telegram availability notification send failed notification_id=%s kind=%s",
				sanitizeAdminText(item.ID, 64), sanitizeAdminText(item.Kind, 32))
			_ = b.failUserNotification(ctx, item.ID)
			// Возвращаемся, чтобы при временной недоступности Telegram не
			// сжечь попытки у всей очереди за один тик.
			return
		}
		if err := b.ackUserNotification(ctx, item.ID); err != nil {
			if ctx.Err() == nil {
				b.logger.Printf("control plane availability notification ack failed notification_id=%s", sanitizeAdminText(item.ID, 64))
			}
			continue
		}
		b.logger.Printf("telegram availability notification delivered notification_id=%s kind=%s affected=%t",
			sanitizeAdminText(item.ID, 64), sanitizeAdminText(item.Kind, 32), item.AffectedProfiles > 0)
	}
}

func payloadInt(payload map[string]any, key string) int {
	if payload == nil {
		return 0
	}
	switch v := payload[key].(type) {
	case float64:
		if v < 0 {
			return 0
		}
		return int(v)
	case int:
		if v < 0 {
			return 0
		}
		return v
	case int64:
		if v < 0 {
			return 0
		}
		return int(v)
	default:
		return 0
	}
}

func countryFlag(country string) string {
	code := strings.ToUpper(strings.TrimSpace(country))
	if len(code) != 2 || code == "XX" {
		return "🌐"
	}
	for i := 0; i < len(code); i++ {
		if code[i] < 'A' || code[i] > 'Z' {
			return "🌐"
		}
	}
	return string([]rune{
		rune(0x1F1E6 + int(code[0]-'A')),
		rune(0x1F1E6 + int(code[1]-'A')),
	})
}

func affectedProfilesPhrase(n int) string {
	n100 := n % 100
	if n100 < 11 || n100 > 14 {
		switch n % 10 {
		case 1:
			return fmt.Sprintf("Затронут %d ваш ключ.", n)
		case 2, 3, 4:
			return fmt.Sprintf("Затронуты %d ваших ключа.", n)
		}
	}
	return fmt.Sprintf("Затронуты %d ваших ключей.", n)
}

func buildUserNotificationMessage(item *cpUserNotification) (string, inlineKeyboard, error) {
	if item == nil {
		return "", inlineKeyboard{}, errors.New("missing notification")
	}
	if item.Kind != availabilityKindUnavailable && item.Kind != availabilityKindRecovered {
		return "", inlineKeyboard{}, errors.New("unknown notification kind")
	}
	name := sanitizeAdminText(payloadString(item.Payload, "display_name"), 64)
	if name == "" {
		name = "Сервер"
	}
	serverLabel := name + " " + countryFlag(payloadString(item.Payload, "country"))
	var lines []string
	if item.Kind == availabilityKindRecovered {
		lines = append(lines, "✅ Сервер "+serverLabel+" снова доступен")
	} else {
		lines = append(lines, "⚠️ Сервер "+serverLabel+" недоступен")
	}
	affected := item.AffectedProfiles > 0
	if affected {
		lines = append(lines, affectedProfilesPhrase(item.AffectedProfiles))
	} else {
		lines = append(lines, "У вас нет ключей на этом сервере.")
	}
	if item.Kind == availabilityKindUnavailable {
		if reason := sanitizeAdminText(payloadString(item.Payload, "reason"), 120); reason != "" {
			reason = strings.TrimRight(reason, ".")
			lines = append(lines, "Возможная причина: "+reason+".")
		}
	}
	works := payloadInt(item.Payload, "stats_works")
	notWorks := payloadInt(item.Payload, "stats_not_works")
	if total := works + notWorks; total > 0 {
		lines = append(lines, fmt.Sprintf("По отзывам: работает у %d из %d.", works, total))
	}
	var markup inlineKeyboard
	if affected && adminCallbackIDRe.MatchString(strings.TrimSpace(item.EventID)) {
		kindCode := "u"
		firstText, secondText := "✅ Работает", "❌ Не работает"
		if item.Kind == availabilityKindRecovered {
			kindCode = "r"
			firstText, secondText = "✅ Всё работает", "❌ Всё ещё нет"
		}
		eventID := strings.TrimSpace(item.EventID)
		markup.InlineKeyboard = [][]inlineButton{{
			{Text: firstText, CallbackData: "avail:" + eventID + ":" + kindCode + ":w"},
			{Text: secondText, CallbackData: "avail:" + eventID + ":" + kindCode + ":n"},
		}}
	}
	return strings.Join(lines, "\n"), markup, nil
}

func (b *Bot) handleAvailabilityCallback(ctx context.Context, cq *callbackQuery) bool {
	if cq == nil || !strings.HasPrefix(cq.Data, "avail:") {
		return false
	}
	userID := cq.From.ID
	chatID := cq.Message.Chat.ID
	messageID := cq.Message.MessageID
	parts := strings.Split(cq.Data, ":")
	if len(parts) != 4 || !adminCallbackIDRe.MatchString(parts[1]) {
		b.answerCallbackQuery(ctx, cq.ID, "Некорректное действие.")
		return true
	}
	eventID := parts[1]
	kind := ""
	switch parts[2] {
	case "u":
		kind = availabilityKindUnavailable
	case "r":
		kind = availabilityKindRecovered
	default:
		b.answerCallbackQuery(ctx, cq.ID, "Некорректное действие.")
		return true
	}
	vote := ""
	voteLabel := ""
	switch parts[3] {
	case "w":
		vote = availabilityVoteWorks
		voteLabel = "✅ Отмечено: работает."
	case "n":
		vote = availabilityVoteNotWorks
		voteLabel = "❌ Отмечено: не работает."
	default:
		b.answerCallbackQuery(ctx, cq.ID, "Некорректное действие.")
		return true
	}
	if b.controlPlaneURL == "" || b.controlPlaneKey == "" {
		b.answerCallbackQuery(ctx, cq.ID, "Control Plane не настроен.")
		return true
	}
	res, err := b.submitAvailabilityFeedback(ctx, userID, eventID, kind, vote)
	if err != nil {
		b.answerCallbackQuery(ctx, cq.ID, "Не удалось сохранить ответ")
		b.logger.Printf("telegram availability feedback failed event_id=%s user_id=%d", sanitizeAdminText(eventID, 64), userID)
		return true
	}
	b.answerCallbackQuery(ctx, cq.ID, "Спасибо, учли")
	text := strings.TrimSpace(cq.Message.Text)
	if text == "" {
		text = "Сервер"
	}
	text += "\n\n" + voteLabel
	if total := res.Works + res.NotWorks; total > 0 {
		text += fmt.Sprintf("\nПо отзывам: работает у %d из %d.", res.Works, total)
	}
	b.editMessageText(ctx, chatID, messageID, text)
	b.logger.Printf("telegram availability feedback recorded event_id=%s user_id=%d", sanitizeAdminText(eventID, 64), userID)
	return true
}
