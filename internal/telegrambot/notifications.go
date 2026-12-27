package telegrambot

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var adminCallbackIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

type cpAdminNotification struct {
	ID                string         `json:"id"`
	TelegramUserID    string         `json:"telegram_user_id"`
	Kind              string         `json:"kind"`
	UserID            string         `json:"user_id"`
	RegistrationID    string         `json:"registration_id"`
	RecoveryRequestID string         `json:"recovery_request_id"`
	Login             string         `json:"login"`
	Code              string         `json:"code"`
	Payload           map[string]any `json:"payload"`
	ExpiresAt         string         `json:"expires_at"`
	TTLSeconds        int            `json:"ttl_seconds"`
}

type cpAdminNotificationClaim struct {
	Item *cpAdminNotification `json:"item"`
}

type cpIssueResetCodeResponse struct {
	UserID    string `json:"user_id"`
	Login     string `json:"login"`
	Code      string `json:"code"`
	ExpiresAt string `json:"expires_at"`
}

func (b *Bot) claimAdminNotification(ctx context.Context) (*cpAdminNotification, error) {
	var out cpAdminNotificationClaim
	if err := b.cpServiceRequest(ctx, http.MethodPost, "/v1/bot/admin/notifications/claim", nil, &out); err != nil {
		return nil, err
	}
	return out.Item, nil
}

func (b *Bot) ackAdminNotification(ctx context.Context, id string) error {
	return b.cpServiceRequest(ctx, http.MethodPost, "/v1/bot/admin/notifications/"+url.PathEscape(id)+"/sent", nil, nil)
}

func (b *Bot) failAdminNotification(ctx context.Context, id string) error {
	return b.cpServiceRequest(ctx, http.MethodPost, "/v1/bot/admin/notifications/"+url.PathEscape(id)+"/failed", nil, nil)
}

func (b *Bot) adminIssueResetCode(ctx context.Context, telegramUserID int64, userID string) (*cpIssueResetCodeResponse, error) {
	var out cpIssueResetCodeResponse
	path := "/v1/bot/admin/users/" + url.PathEscape(userID) + "/reset-code"
	if err := b.cpRequest(ctx, http.MethodPost, path, telegramUserID, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func payloadString(payload map[string]any, key string) string {
	if payload == nil {
		return ""
	}
	value, _ := payload[key].(string)
	return strings.TrimSpace(value)
}

func copyButton(label, value string) inlineButton {
	return inlineButton{Text: label, CopyText: &copyTextButton{Text: value}}
}

func adminNodeBlockTypeLabel(blockType string) string {
	switch strings.ToLower(strings.TrimSpace(blockType)) {
	case "ip":
		return "IP-блокировка"
	case "dpi":
		return "DPI-блокировка"
	case "tspu":
		return "ТСПУ (РФ)"
	case "service":
		return "Сервис/Gate недоступен"
	case "none":
		return "без блокировки"
	default:
		return sanitizeAdminText(blockType, 40)
	}
}

func buildAdminNotificationMessage(item *cpAdminNotification) (string, inlineKeyboard, error) {
	login := sanitizeAdminText(item.Login, 64)
	var lines []string
	var rows [][]inlineButton
	switch item.Kind {
	case "registration_new":
		lines = append(lines, "🆕 Новая заявка на регистрацию", "Логин: "+login)
		if username := sanitizeAdminText(payloadString(item.Payload, "telegram_username"), 64); username != "" {
			lines = append(lines, "Telegram: @"+username)
		}
		if tgID := sanitizeAdminText(payloadString(item.Payload, "telegram_user_id"), 32); tgID != "" {
			lines = append(lines, "Telegram ID: "+tgID)
		}
		if note := sanitizeAdminText(payloadString(item.Payload, "note"), 160); note != "" {
			lines = append(lines, "Комментарий: "+note)
		}
		if item.RegistrationID != "" {
			lines = append(lines, "ID заявки: "+sanitizeAdminText(item.RegistrationID, 64))
		}
		if adminCallbackIDRe.MatchString(item.RegistrationID) {
			rows = append(rows, []inlineButton{{Text: "✅ Одобрить", CallbackData: "reg:ok:" + item.RegistrationID}})
		}
		var copyRow []inlineButton
		if login != "" {
			copyRow = append(copyRow, copyButton("📋 Копировать логин", login))
		}
		if item.RegistrationID != "" {
			copyRow = append(copyRow, copyButton("📋 Копировать ID", item.RegistrationID))
		}
		if len(copyRow) > 0 {
			rows = append(rows, copyRow)
		}
	case "password_reset_request":
		lines = append(lines, "🔐 Запрос сброса пароля", "Логин: "+login)
		if item.UserID != "" {
			lines = append(lines, "ID пользователя: "+sanitizeAdminText(item.UserID, 64))
		}
		if adminCallbackIDRe.MatchString(item.UserID) {
			rows = append(rows, []inlineButton{{Text: "🔑 Выдать OTP", CallbackData: "pwd:otp:" + item.UserID}})
		}
		if login != "" {
			rows = append(rows, []inlineButton{copyButton("📋 Копировать логин", login)})
		}
	case "password_reset_otp":
		code := sanitizeAdminText(item.Code, 32)
		if code == "" {
			return "", inlineKeyboard{}, errors.New("password reset notification has no code")
		}
		lines = append(lines, "🔑 OTP для сброса пароля", "Пользователь: "+login)
		if item.UserID != "" {
			lines = append(lines, "ID: "+sanitizeAdminText(item.UserID, 64))
		}
		lines = append(lines, "Код: "+code)
		if item.ExpiresAt != "" {
			lines = append(lines, "Действует до: "+formatCPTime(item.ExpiresAt))
		}
		var row []inlineButton
		row = append(row, copyButton("📋 Копировать код", code))
		if login != "" {
			row = append(row, copyButton("📋 Копировать логин", login))
		}
		rows = append(rows, row)
	case "recovery_otp_sent":
		lines = append(lines, "🔔 Запрос восстановления пароля", "Пользователь: "+login)
		if tgID := sanitizeAdminText(payloadString(item.Payload, "telegram_user_id"), 32); tgID != "" {
			lines = append(lines, "Telegram ID: "+tgID)
		}
		lines = append(lines, "Канал: Telegram-бот — OTP отправлен пользователю.")
		if login != "" {
			rows = append(rows, []inlineButton{copyButton("📋 Копировать логин", login)})
		}
	case "node_unavailable", "node_recovered":
		name := sanitizeAdminText(payloadString(item.Payload, "display_name"), 64)
		if name == "" {
			name = sanitizeAdminText(payloadString(item.Payload, "slug"), 64)
		}
		if name == "" {
			name = "узел"
		}
		slug := sanitizeAdminText(payloadString(item.Payload, "slug"), 64)
		nodeID := sanitizeAdminText(payloadString(item.Payload, "node_id"), 64)
		blockType := payloadString(item.Payload, "block_type")
		summary := sanitizeAdminText(payloadString(item.Payload, "summary"), 240)
		checkedAt := payloadString(item.Payload, "checked_at")
		if item.Kind == "node_recovered" {
			lines = append(lines, "✅ Сервер снова доступен: "+name)
		} else {
			lines = append(lines, "⚠️ Сервер недоступен: "+name)
			if blockType != "" {
				lines = append(lines, "Тип: "+adminNodeBlockTypeLabel(blockType))
			}
		}
		if summary != "" {
			lines = append(lines, "Сводка: "+summary)
		}
		if slug != "" {
			lines = append(lines, "Узел: "+slug)
		}
		if nodeID != "" {
			lines = append(lines, "ID: "+nodeID)
		}
		if checkedAt != "" {
			lines = append(lines, "Проверено: "+formatCPTime(checkedAt))
		}
		if slug != "" {
			rows = append(rows, []inlineButton{copyButton("📋 Копировать узел", slug)})
		}
	case "cabinet_first_visit", "tma_first_visit":
		if item.Kind == "tma_first_visit" {
			lines = append(lines, "📱 Пользователь впервые открыл Telegram Mini App")
		} else {
			lines = append(lines, "💻 Пользователь впервые вошёл в веб-кабинет")
		}
		lines = append(lines, "Логин: "+login)
		if item.UserID != "" {
			lines = append(lines, "ID пользователя: "+sanitizeAdminText(item.UserID, 64))
		}
		if username := sanitizeAdminText(payloadString(item.Payload, "telegram_username"), 64); username != "" {
			lines = append(lines, "Telegram: @"+username)
		}
		if tgID := sanitizeAdminText(payloadString(item.Payload, "telegram_user_id"), 32); tgID != "" {
			lines = append(lines, "Telegram ID: "+tgID)
		}
		if login != "" {
			rows = append(rows, []inlineButton{copyButton("📋 Копировать логин", login)})
		}
	default:
		return "", inlineKeyboard{}, errors.New("unknown admin notification kind")
	}
	return strings.Join(lines, "\n"), inlineKeyboard{InlineKeyboard: rows}, nil
}

func (b *Bot) deliverPendingAdminNotifications(ctx context.Context) {
	for i := 0; i < maxRecoveryDeliveriesPerTick; i++ {
		if ctx.Err() != nil {
			return
		}
		item, err := b.claimAdminNotification(ctx)
		if err != nil {
			if ctx.Err() == nil {
				b.logger.Printf("control plane admin notification claim failed: %s", cpErrorMessage(err))
			}
			return
		}
		if item == nil || strings.TrimSpace(item.ID) == "" {
			return
		}
		chatID, err := strconv.ParseInt(strings.TrimSpace(item.TelegramUserID), 10, 64)
		if err != nil || chatID <= 0 {
			b.logger.Printf("telegram admin notification invalid recipient notification_id=%s", item.ID)
			if failErr := b.failAdminNotification(ctx, item.ID); failErr != nil && ctx.Err() == nil {
				b.logger.Printf("control plane admin notification failure report failed notification_id=%s", item.ID)
			}
			return
		}
		text, markup, err := buildAdminNotificationMessage(item)
		if err != nil {
			b.logger.Printf("telegram admin notification build failed notification_id=%s kind=%s", item.ID, sanitizeAdminText(item.Kind, 40))
			if failErr := b.failAdminNotification(ctx, item.ID); failErr != nil && ctx.Err() == nil {
				b.logger.Printf("control plane admin notification failure report failed notification_id=%s", item.ID)
			}
			return
		}
		if err := b.sendMessage(ctx, map[string]any{
			"chat_id":                  chatID,
			"text":                     text,
			"disable_web_page_preview": true,
			"reply_markup":             markup,
		}); err != nil {
			b.logger.Printf("telegram admin notification send failed notification_id=%s", item.ID)
			if failErr := b.failAdminNotification(ctx, item.ID); failErr != nil && ctx.Err() == nil {
				b.logger.Printf("control plane admin notification failure report failed notification_id=%s", item.ID)
			}
			return
		}
		if err := b.ackAdminNotification(ctx, item.ID); err != nil {
			if ctx.Err() == nil {
				b.logger.Printf("control plane admin notification ack failed notification_id=%s", item.ID)
			}
			return
		}
		b.logger.Printf("telegram admin notification delivered notification_id=%s kind=%s", item.ID, sanitizeAdminText(item.Kind, 40))
	}
}

func (b *Bot) sendAdminResetCodeMessage(ctx context.Context, chatID int64, res *cpIssueResetCodeResponse) error {
	login := sanitizeAdminText(res.Login, 64)
	code := sanitizeAdminText(res.Code, 32)
	if code == "" {
		return errors.New("empty reset code")
	}
	lines := []string{"🔑 OTP для сброса пароля", "Пользователь: " + login, "ID: " + sanitizeAdminText(res.UserID, 64), "Код: " + code}
	if res.ExpiresAt != "" {
		lines = append(lines, "Действует до: "+formatCPTime(res.ExpiresAt))
	}
	var row []inlineButton
	row = append(row, copyButton("📋 Копировать код", code))
	if login != "" {
		row = append(row, copyButton("📋 Копировать логин", login))
	}
	return b.sendMessage(ctx, map[string]any{
		"chat_id":                  chatID,
		"text":                     strings.Join(lines, "\n"),
		"disable_web_page_preview": true,
		"reply_markup":             inlineKeyboard{InlineKeyboard: [][]inlineButton{row}},
	})
}

func (b *Bot) handleAdminNotificationCallback(ctx context.Context, cq *callbackQuery) bool {
	if cq == nil {
		return false
	}
	userID := cq.From.ID
	chatID := cq.Message.Chat.ID
	messageID := cq.Message.MessageID
	switch {
	case strings.HasPrefix(cq.Data, "reg:ok:"):
		regID := strings.TrimSpace(strings.TrimPrefix(cq.Data, "reg:ok:"))
		if !adminCallbackIDRe.MatchString(regID) {
			b.answerCallbackQuery(ctx, cq.ID, "Некорректное действие.")
			return true
		}
		if !b.cfg.adminAllowed(userID) {
			b.answerCallbackQuery(ctx, cq.ID, "Только для администратора.")
			return true
		}
		if b.controlPlaneURL == "" || b.controlPlaneKey == "" {
			b.answerCallbackQuery(ctx, cq.ID, "Control Plane не настроен.")
			return true
		}
		res, err := b.adminApproveRegistration(ctx, userID, regID, "")
		if err != nil {
			b.answerCallbackQuery(ctx, cq.ID, "Не удалось одобрить: "+cpErrorMessage(err))
			b.logger.Printf("telegram admin registration approve failed registration_id=%s user_id=%d", regID, userID)
			return true
		}
		b.answerCallbackQuery(ctx, cq.ID, "Заявка одобрена")
		text := strings.TrimSpace(cq.Message.Text)
		if text == "" {
			text = "Заявка на регистрацию"
		}
		status := "\n\n✅ Одобрено администратором"
		if label := bootstrapStatusLabel(res.Bootstrap.Status); label != "" {
			status += " · bootstrap: " + label
		}
		b.editMessageText(ctx, chatID, messageID, text+status)
		b.logger.Printf("telegram admin registration approved registration_id=%s user_id=%d", regID, userID)
		return true
	case strings.HasPrefix(cq.Data, "pwd:otp:"):
		targetUserID := strings.TrimSpace(strings.TrimPrefix(cq.Data, "pwd:otp:"))
		if !adminCallbackIDRe.MatchString(targetUserID) {
			b.answerCallbackQuery(ctx, cq.ID, "Некорректное действие.")
			return true
		}
		if !b.cfg.adminAllowed(userID) {
			b.answerCallbackQuery(ctx, cq.ID, "Только для администратора.")
			return true
		}
		if b.controlPlaneURL == "" || b.controlPlaneKey == "" {
			b.answerCallbackQuery(ctx, cq.ID, "Control Plane не настроен.")
			return true
		}
		res, err := b.adminIssueResetCode(ctx, userID, targetUserID)
		if err != nil {
			b.answerCallbackQuery(ctx, cq.ID, "Не удалось выдать OTP: "+cpErrorMessage(err))
			b.logger.Printf("telegram admin reset-code failed target_user_id=%s user_id=%d", targetUserID, userID)
			return true
		}
		b.answerCallbackQuery(ctx, cq.ID, "OTP выдан")
		text := strings.TrimSpace(cq.Message.Text)
		if text == "" {
			text = "Запрос сброса пароля"
		}
		b.editMessageText(ctx, chatID, messageID, text+"\n\n✅ OTP выдан, код отправлен отдельным сообщением.")
		if err := b.sendAdminResetCodeMessage(ctx, chatID, res); err != nil {
			b.logger.Printf("telegram admin reset-code send failed target_user_id=%s", targetUserID)
		} else {
			b.logger.Printf("telegram admin reset-code delivered target_user_id=%s user_id=%d", targetUserID, userID)
		}
		return true
	}
	return false
}
