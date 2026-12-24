package telegrambot

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"
)

const (
	adminUsageApprove = "Использование: /approve <ID> [комментарий]"
	adminUsageReject  = "Использование: /reject <ID> <причина>"
)

func (b *Bot) handleAdminCommand(ctx context.Context, msg *message, command, args string) {
	if msg == nil || msg.From == nil || msg.From.ID <= 0 || msg.Chat.Type != "private" {
		return
	}
	userID := msg.From.ID
	if !b.cfg.adminAllowed(userID) {
		b.sendAdminText(ctx, msg.Chat.ID, "Команда доступна только администратору Avari Keys.")
		b.logger.Printf("telegram admin command denied command=%s user_id=%d", command, userID)
		return
	}
	if b.controlPlaneURL == "" || b.controlPlaneKey == "" {
		b.sendAdminText(ctx, msg.Chat.ID, "Админские команды не настроены: не задан control_plane_url.")
		return
	}
	switch command {
	case "status":
		progress := b.startProgress(ctx, msg.Chat.ID, "typing")
		defer progress.Stop()
		b.sendAdminText(ctx, msg.Chat.ID, b.adminStatusText(ctx, userID))
	case "requests":
		progress := b.startProgress(ctx, msg.Chat.ID, "typing")
		defer progress.Stop()
		b.sendAdminText(ctx, msg.Chat.ID, b.adminRequestsText(ctx, userID))
	case "approve":
		b.handleAdminApprove(ctx, msg, args)
	case "reject":
		b.handleAdminReject(ctx, msg, args)
	}
}

func (b *Bot) adminStatusText(ctx context.Context, userID int64) string {
	status, err := b.adminStatus(ctx, userID)
	if err != nil {
		return "❌ Не удалось получить статус: " + cpErrorMessage(err)
	}
	return fmt.Sprintf("Control Plane: доступен\nПроверено: %s\nОжидают одобрения: %d\nУзлы: healthy %d · unhealthy %d · unknown %d (всего %d)",
		formatCPTime(status.CheckedAt),
		status.PendingRegistrations,
		status.Nodes.Healthy,
		status.Nodes.Unhealthy,
		status.Nodes.Unknown,
		status.Nodes.Total,
	)
}

func (b *Bot) adminRequestsText(ctx context.Context, userID int64) string {
	list, err := b.adminListRegistrations(ctx, userID)
	if err != nil {
		return "❌ Не удалось получить заявки: " + cpErrorMessage(err)
	}
	if len(list.Items) == 0 {
		return "Нет заявок, ожидающих одобрения."
	}
	var text strings.Builder
	fmt.Fprintf(&text, "Заявки на регистрацию: ожидают %d.\n", list.PendingTotal)
	for i := range list.Items {
		item := &list.Items[i]
		fmt.Fprintf(&text, "\n%d. %s\nID: %s\nСоздана: %s",
			i+1,
			sanitizeAdminText(item.Login, 64),
			item.RegistrationID,
			formatCPTime(item.SubmittedAt),
		)
		if item.TelegramUsername != nil && strings.TrimSpace(*item.TelegramUsername) != "" {
			fmt.Fprintf(&text, "\nTelegram: @%s", sanitizeAdminText(*item.TelegramUsername, 64))
		}
		if item.TelegramUserID != nil && strings.TrimSpace(*item.TelegramUserID) != "" {
			fmt.Fprintf(&text, " (ID %s)", sanitizeAdminText(*item.TelegramUserID, 32))
		}
		if item.Note != nil && strings.TrimSpace(*item.Note) != "" {
			fmt.Fprintf(&text, "\nКомментарий: %s", sanitizeAdminText(*item.Note, 160))
		}
	}
	if remaining := list.PendingTotal - len(list.Items); remaining > 0 {
		fmt.Fprintf(&text, "\n\n… и ещё %d заявок.", remaining)
	}
	text.WriteString("\n\nОдобрить: /approve <ID>\nОтклонить: /reject <ID> <причина>")
	return text.String()
}

func (b *Bot) handleAdminApprove(ctx context.Context, msg *message, args string) {
	userID := msg.From.ID
	prefix, note := splitFirstArg(args)
	if prefix == "" {
		b.sendAdminText(ctx, msg.Chat.ID, adminUsageApprove)
		return
	}
	if len([]byte(note)) > 500 {
		b.sendAdminText(ctx, msg.Chat.ID, "Комментарий слишком длинный (максимум 500 байт).")
		return
	}
	progress := b.startProgress(ctx, msg.Chat.ID, "typing")
	defer progress.Stop()
	regID, errText := b.resolvePendingRegistrationID(ctx, userID, prefix)
	if errText != "" {
		b.sendAdminText(ctx, msg.Chat.ID, "❌ "+errText)
		return
	}
	res, err := b.adminApproveRegistration(ctx, userID, regID, note)
	if err != nil {
		b.sendAdminText(ctx, msg.Chat.ID, "❌ Не удалось одобрить заявку: "+cpErrorMessage(err))
		return
	}
	text := "✅ Заявка одобрена.\nЛогин: " + sanitizeAdminText(res.Registration.Login, 64) +
		"\nID: " + res.Registration.RegistrationID
	if label := bootstrapStatusLabel(res.Bootstrap.Status); label != "" {
		text += "\nBootstrap: " + label
	}
	if res.Bootstrap.Reason != nil && strings.TrimSpace(*res.Bootstrap.Reason) != "" {
		text += " (" + sanitizeAdminText(*res.Bootstrap.Reason, 120) + ")"
	}
	b.sendAdminText(ctx, msg.Chat.ID, text)
}

func (b *Bot) handleAdminReject(ctx context.Context, msg *message, args string) {
	userID := msg.From.ID
	prefix, reason := splitFirstArg(args)
	if prefix == "" || reason == "" {
		b.sendAdminText(ctx, msg.Chat.ID, adminUsageReject)
		return
	}
	if len([]byte(reason)) > 500 {
		b.sendAdminText(ctx, msg.Chat.ID, "Причина слишком длинная (максимум 500 байт).")
		return
	}
	progress := b.startProgress(ctx, msg.Chat.ID, "typing")
	defer progress.Stop()
	regID, errText := b.resolvePendingRegistrationID(ctx, userID, prefix)
	if errText != "" {
		b.sendAdminText(ctx, msg.Chat.ID, "❌ "+errText)
		return
	}
	reg, err := b.adminRejectRegistration(ctx, userID, regID, reason)
	if err != nil {
		b.sendAdminText(ctx, msg.Chat.ID, "❌ Не удалось отклонить заявку: "+cpErrorMessage(err))
		return
	}
	text := "✅ Заявка отклонена.\nЛогин: " + sanitizeAdminText(reg.Login, 64) +
		"\nID: " + reg.RegistrationID +
		"\nПричина: " + sanitizeAdminText(reason, 160)
	b.sendAdminText(ctx, msg.Chat.ID, text)
}

func (b *Bot) resolvePendingRegistrationID(ctx context.Context, userID int64, prefix string) (string, string) {
	prefix = strings.TrimSpace(prefix)
	if len(prefix) < 4 {
		return "", "Укажите ID заявки (минимум 4 символа)."
	}
	// Full UUIDs are sent to CP directly so it can distinguish not-found from
	// already-decided pending requests.
	if len(prefix) >= 32 {
		return prefix, ""
	}
	list, err := b.adminListRegistrations(ctx, userID)
	if err != nil {
		return "", cpErrorMessage(err)
	}
	var matches []*cpRegistration
	lowerPrefix := strings.ToLower(prefix)
	for i := range list.Items {
		item := &list.Items[i]
		idLower := strings.ToLower(item.RegistrationID)
		if idLower == lowerPrefix {
			return item.RegistrationID, ""
		}
		if strings.HasPrefix(idLower, lowerPrefix) {
			matches = append(matches, item)
		}
	}
	switch len(matches) {
	case 0:
		return "", "Заявка не найдена среди ожидающих одобрения."
	case 1:
		return matches[0].RegistrationID, ""
	default:
		ids := make([]string, 0, 3)
		for _, item := range matches {
			ids = append(ids, item.RegistrationID)
			if len(ids) == 3 {
				break
			}
		}
		return "", "Найдено несколько заявок с таким префиксом (" + strings.Join(ids, ", ") + "). Укажите более длинный ID."
	}
}

func (b *Bot) sendAdminText(ctx context.Context, chatID int64, text string) {
	if err := b.sendMessage(ctx, map[string]any{
		"chat_id":                  chatID,
		"text":                     text,
		"disable_web_page_preview": true,
	}); err != nil {
		b.logger.Printf("telegram sendMessage failed: %v", err)
	}
}

func splitFirstArg(args string) (first, rest string) {
	trimmed := strings.TrimSpace(args)
	if trimmed == "" {
		return "", ""
	}
	if index := strings.IndexAny(trimmed, " \t\r\n"); index >= 0 {
		return trimmed[:index], strings.TrimSpace(trimmed[index:])
	}
	return trimmed, ""
}

func bootstrapStatusLabel(status string) string {
	switch status {
	case "not_started":
		return "не запускался"
	case "awaiting_node":
		return "ожидает доступный узел"
	case "provisioning":
		return "создаётся"
	case "ready":
		return "готов"
	case "failed":
		return "ошибка"
	default:
		return sanitizeAdminText(status, 64)
	}
}

func formatCPTime(value string) string {
	if strings.TrimSpace(value) == "" {
		return "—"
	}
	if t, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return t.UTC().Format("02.01.2006 15:04 UTC")
	}
	return sanitizeAdminText(value, 40)
}

func sanitizeAdminText(value string, maxRunes int) string {
	value = strings.TrimSpace(value)
	var out strings.Builder
	count := 0
	for _, r := range value {
		if count >= maxRunes {
			break
		}
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			r = ' '
		}
		out.WriteRune(r)
		count++
	}
	return strings.TrimSpace(out.String())
}
