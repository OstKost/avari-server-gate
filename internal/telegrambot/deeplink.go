package telegrambot

import (
	"context"
	"strings"
)

func validDeepLinkToken(token string) bool {
	if len(token) < 20 || len(token) > 64 {
		return false
	}
	for i := 0; i < len(token); i++ {
		ch := token[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '-' {
			continue
		}
		return false
	}
	return true
}

func roleLabel(role string) string {
	if role == "admin" {
		return "администратор"
	}
	return "пользователь"
}

func (b *Bot) handleDeepLinkStart(ctx context.Context, msg *message, args string) bool {
	args = strings.TrimSpace(args)
	switch {
	case strings.HasPrefix(args, "link_"):
		b.handleLinkDeepLink(ctx, msg, strings.TrimSpace(strings.TrimPrefix(args, "link_")))
		return true
	case strings.HasPrefix(args, "login_"):
		b.handleLoginDeepLink(ctx, msg, strings.TrimSpace(strings.TrimPrefix(args, "login_")))
		return true
	}
	return false
}

func (b *Bot) handleLinkDeepLink(ctx context.Context, msg *message, token string) {
	send := func(text string, withButtons bool) {
		payload := map[string]any{
			"chat_id":                  msg.Chat.ID,
			"text":                     text,
			"disable_web_page_preview": true,
		}
		if withButtons {
			payload["reply_markup"] = b.replyButtons()
		}
		if err := b.sendMessage(ctx, payload); err != nil {
			b.logger.Printf("telegram link deep-link reply failed: %v", err)
		}
	}
	if !validDeepLinkToken(token) {
		send("Ссылка привязки некорректна. Получите новую ссылку в Web ЛК.", false)
		return
	}
	if b.controlPlaneURL == "" || b.controlPlaneKey == "" {
		send("Привязка Telegram через бота не настроена. Откройте Web ЛК и привяжите аккаунт в разделе «Профиль».", true)
		return
	}
	progress := b.startProgress(ctx, msg.Chat.ID, "typing")
	defer progress.Stop()
	result, err := b.claimTelegramLink(ctx, msg.From.ID, token)
	if err != nil {
		send("❌ Не удалось привязать Telegram.\n\n"+cpErrorMessage(err), false)
		return
	}
	send("✅ Telegram привязан к аккаунту "+sanitizeAdminText(result.Login, 64)+" ("+roleLabel(result.Role)+").\n\nОткройте Mini App кнопкой ниже.", true)
}

func (b *Bot) handleLoginDeepLink(ctx context.Context, msg *message, token string) {
	send := func(text string) {
		if err := b.sendMessage(ctx, map[string]any{
			"chat_id":                  msg.Chat.ID,
			"text":                     text,
			"disable_web_page_preview": true,
		}); err != nil {
			b.logger.Printf("telegram login deep-link reply failed: %v", err)
		}
	}
	if !validDeepLinkToken(token) {
		send("Ссылка входа некорректна. Начните вход снова.")
		return
	}
	if b.controlPlaneURL == "" || b.controlPlaneKey == "" {
		send("Вход через бота не настроен. Используйте логин и пароль или passkey.")
		return
	}
	keyboard := inlineKeyboard{InlineKeyboard: [][]inlineButton{{
		{Text: "Подтвердить вход", CallbackData: "login:ok:" + token},
		{Text: "Отмена", CallbackData: "login:no:" + token},
	}}}
	if err := b.sendMessage(ctx, map[string]any{
		"chat_id":                  msg.Chat.ID,
		"text":                     "Подтвердите вход в Avari Keys.\n\nНажмите «Подтвердить вход», чтобы разрешить вход в браузере. Если вы не начинали вход, нажмите «Отмена».",
		"disable_web_page_preview": true,
		"reply_markup":             keyboard,
	}); err != nil {
		b.logger.Printf("telegram login prompt failed: %v", err)
	}
}

func (b *Bot) handleCallbackQuery(ctx context.Context, cq *callbackQuery) {
	if cq == nil || cq.ID == "" || len(cq.ID) > 256 || cq.From == nil || cq.From.ID <= 0 || cq.Message == nil {
		return
	}
	if cq.Message.Chat.Type != "private" || cq.Message.Chat.ID == 0 || cq.Message.MessageID == 0 {
		b.answerCallbackQuery(ctx, cq.ID, "Некорректное действие.")
		return
	}
	userID := cq.From.ID
	chatID := cq.Message.Chat.ID
	messageID := cq.Message.MessageID
	switch {
	case strings.HasPrefix(cq.Data, "login:no:"):
		token := strings.TrimSpace(strings.TrimPrefix(cq.Data, "login:no:"))
		if !validDeepLinkToken(token) {
			b.answerCallbackQuery(ctx, cq.ID, "Некорректное действие.")
			return
		}
		if b.controlPlaneURL != "" && b.controlPlaneKey != "" {
			if err := b.cancelTelegramLogin(ctx, userID, token); err != nil {
				b.answerCallbackQuery(ctx, cq.ID, "Не удалось отменить вход")
				b.editMessageText(ctx, chatID, messageID, "⚠️ Не удалось отменить вход: "+cpErrorMessage(err))
				b.logger.Printf("telegram login cancel failed user_id=%d", userID)
				return
			}
		}
		b.answerCallbackQuery(ctx, cq.ID, "Вход отменён")
		b.editMessageText(ctx, chatID, messageID, "Вход в Avari Keys отменён. Браузер не получит сессию.")
		b.logger.Printf("telegram login cancelled user_id=%d", userID)
	case strings.HasPrefix(cq.Data, "login:ok:"):
		token := strings.TrimSpace(strings.TrimPrefix(cq.Data, "login:ok:"))
		if !validDeepLinkToken(token) {
			b.answerCallbackQuery(ctx, cq.ID, "Некорректное действие.")
			return
		}
		if b.controlPlaneURL == "" || b.controlPlaneKey == "" {
			b.answerCallbackQuery(ctx, cq.ID, "Вход через бота не настроен")
			b.editMessageText(ctx, chatID, messageID, "Вход через бота не настроен на этом сервере. Используйте логин и пароль или passkey.")
			return
		}
		result, err := b.claimTelegramLogin(ctx, userID, token)
		if err != nil {
			b.answerCallbackQuery(ctx, cq.ID, "Не удалось подтвердить вход")
			b.editMessageText(ctx, chatID, messageID, "❌ Не удалось подтвердить вход.\n\n"+cpErrorMessage(err))
			b.logger.Printf("telegram login claim failed user_id=%d", userID)
			return
		}
		login := sanitizeAdminText(result.Account.Login, 64)
		b.answerCallbackQuery(ctx, cq.ID, "Вход подтверждён")
		b.editMessageText(ctx, chatID, messageID, "✅ Вход подтверждён.\nАккаунт: "+login+" ("+roleLabel(result.Account.Role)+").\n\nВернитесь в браузер — вход выполнится автоматически.")
		b.logger.Printf("telegram login confirmed user_id=%d", userID)
	default:
		if b.handleAvailabilityCallback(ctx, cq) {
			return
		}
		if b.handleStepUpCallback(ctx, cq) {
			return
		}
		if b.handleMCPCallback(ctx, cq) {
			return
		}
		if b.handleAdminNotificationCallback(ctx, cq) {
			return
		}
		b.answerCallbackQuery(ctx, cq.ID, "Некорректное действие.")
	}
}
