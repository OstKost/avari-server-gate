package telegrambot

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const approvalSelectionTTL = 15 * time.Minute

type approvalSelection struct {
	regID     string
	note      string
	userID    int64
	chatID    int64
	messageID int64
	groups    []cpAccessGroup
	selected  map[string]bool
	expiresAt time.Time
}

func newApprovalToken() string {
	buf := make([]byte, 9)
	if _, err := rand.Read(buf); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return base64.RawURLEncoding.EncodeToString(buf)
}

func (b *Bot) pruneApprovalSelections(now time.Time) {
	for token, sel := range b.approvalSelections {
		if now.After(sel.expiresAt) {
			delete(b.approvalSelections, token)
		}
	}
}

func (b *Bot) getApprovalSelection(token string) *approvalSelection {
	now := b.now()
	b.approvalMu.Lock()
	defer b.approvalMu.Unlock()
	b.pruneApprovalSelections(now)
	return b.approvalSelections[token]
}

func (b *Bot) dropApprovalSelection(token string) {
	b.approvalMu.Lock()
	delete(b.approvalSelections, token)
	b.approvalMu.Unlock()
}

func approvalPickerText(regID string, groups []cpAccessGroup, selected map[string]bool) string {
	count := 0
	for _, g := range groups {
		if selected[g.GroupID] {
			count++
		}
	}
	return fmt.Sprintf("Одобрение заявки %s\n\nВыберите одну или несколько групп доступа. Пользователь получит только серверы этих групп. Выбрано: %d.",
		sanitizeAdminText(regID, 64), count)
}

func approvalPickerKeyboard(token, regID string, groups []cpAccessGroup, selected map[string]bool) inlineKeyboard {
	rows := make([][]inlineButton, 0, len(groups)+2)
	for i, g := range groups {
		mark := "▢"
		if selected[g.GroupID] {
			mark = "✓"
		}
		label := fmt.Sprintf("%s %s (%d)", mark, sanitizeAdminText(g.Name, 48), g.NodeCount)
		rows = append(rows, []inlineButton{{Text: label, CallbackData: fmt.Sprintf("reg:opt:%s:%d", token, i)}})
	}
	rows = append(rows, []inlineButton{
		{Text: "✅ Одобрить", CallbackData: "reg:go:" + token},
		{Text: "Отмена", CallbackData: "reg:no:" + token},
	})
	return inlineKeyboard{InlineKeyboard: rows}
}

func (b *Bot) editApprovalPicker(ctx context.Context, sel *approvalSelection, token string) {
	text := approvalPickerText(sel.regID, sel.groups, sel.selected)
	payload := map[string]any{
		"chat_id":                  sel.chatID,
		"message_id":               sel.messageID,
		"text":                     text,
		"disable_web_page_preview": true,
		"reply_markup":             approvalPickerKeyboard(token, sel.regID, sel.groups, sel.selected),
	}
	if err := b.callJSON(ctx, "editMessageText", payload, nil, defaultRequestTime); err != nil {
		b.logger.Printf("telegram approval picker edit failed registration_id=%s", sanitizeAdminText(sel.regID, 64))
	}
}

func (b *Bot) beginApprovalPicker(ctx context.Context, userID, chatID int64, regID, note string) {
	if b.controlPlaneURL == "" || b.controlPlaneKey == "" {
		b.sendAdminText(ctx, chatID, "Control Plane не настроен.")
		return
	}
	groups, err := b.adminListGroups(ctx, userID)
	if err != nil {
		b.sendAdminText(ctx, chatID, "❌ Не удалось получить группы: "+cpErrorMessage(err))
		return
	}
	if len(groups) == 0 {
		b.sendAdminText(ctx, chatID, "Сначала создайте хотя бы одну группу доступа в админке: она определяет, какие серверы получит пользователь.")
		return
	}
	token := newApprovalToken()
	sel := &approvalSelection{
		regID: regID, note: note, userID: userID, chatID: chatID,
		groups: groups, selected: map[string]bool{}, expiresAt: b.now().Add(approvalSelectionTTL),
	}
	text := approvalPickerText(regID, groups, sel.selected)
	msgID, err := b.sendMessageWithID(ctx, map[string]any{
		"chat_id":                  chatID,
		"text":                     text,
		"disable_web_page_preview": true,
		"reply_markup":             approvalPickerKeyboard(token, regID, groups, sel.selected),
	})
	if err != nil {
		b.sendAdminText(ctx, chatID, "❌ Не удалось показать выбор групп.")
		return
	}
	sel.messageID = msgID
	b.approvalMu.Lock()
	if b.approvalSelections == nil {
		b.approvalSelections = map[string]*approvalSelection{}
	}
	b.pruneApprovalSelections(b.now())
	b.approvalSelections[token] = sel
	b.approvalMu.Unlock()
}

func (b *Bot) handleRegistrationApprovalCallback(ctx context.Context, cq *callbackQuery) bool {
	if cq == nil || cq.From == nil || cq.Message == nil {
		return false
	}
	data := strings.TrimSpace(cq.Data)
	if !strings.HasPrefix(data, "reg:") {
		return false
	}
	userID := cq.From.ID
	if !b.cfg.adminAllowed(userID) {
		b.answerCallbackQuery(ctx, cq.ID, "Только для администратора.")
		return true
	}
	if strings.HasPrefix(data, "reg:ok:") {
		regID := strings.TrimSpace(strings.TrimPrefix(data, "reg:ok:"))
		if !adminCallbackIDRe.MatchString(regID) {
			b.answerCallbackQuery(ctx, cq.ID, "Некорректное действие.")
			return true
		}
		b.answerCallbackQuery(ctx, cq.ID, "Выберите группу доступа")
		b.beginApprovalPicker(ctx, userID, cq.Message.Chat.ID, regID, "")
		return true
	}
	parts := strings.Split(data, ":")
	if len(parts) < 3 {
		b.answerCallbackQuery(ctx, cq.ID, "Некорректное действие.")
		return true
	}
	token := parts[2]
	sel := b.getApprovalSelection(token)
	if sel == nil || sel.userID != userID || sel.chatID != cq.Message.Chat.ID {
		b.answerCallbackQuery(ctx, cq.ID, "Выбор устарел. Откройте заявку заново.")
		return true
	}
	switch parts[1] {
	case "opt":
		if len(parts) != 4 {
			b.answerCallbackQuery(ctx, cq.ID, "Некорректное действие.")
			return true
		}
		idx, err := strconv.Atoi(parts[3])
		if err != nil || idx < 0 || idx >= len(sel.groups) {
			b.answerCallbackQuery(ctx, cq.ID, "Некорректное действие.")
			return true
		}
		id := sel.groups[idx].GroupID
		sel.selected[id] = !sel.selected[id]
		b.answerCallbackQuery(ctx, cq.ID, "Выбор обновлён")
		b.editApprovalPicker(ctx, sel, token)
		return true
	case "no":
		b.dropApprovalSelection(token)
		b.answerCallbackQuery(ctx, cq.ID, "Отменено")
		b.editMessageText(ctx, sel.chatID, sel.messageID, "Одобрение отменено.")
		return true
	case "go":
		ids := make([]string, 0, len(sel.groups))
		for _, g := range sel.groups {
			if sel.selected[g.GroupID] {
				ids = append(ids, g.GroupID)
			}
		}
		if len(ids) == 0 {
			b.answerCallbackQuery(ctx, cq.ID, "Выберите хотя бы одну группу")
			return true
		}
		b.dropApprovalSelection(token)
		res, err := b.adminApproveRegistration(ctx, userID, sel.regID, sel.note, ids)
		if err != nil {
			b.answerCallbackQuery(ctx, cq.ID, "Не удалось одобрить: "+cpErrorMessage(err))
			b.logger.Printf("telegram admin registration approve failed registration_id=%s user_id=%d", sanitizeAdminText(sel.regID, 64), userID)
			return true
		}
		b.answerCallbackQuery(ctx, cq.ID, "Заявка одобрена")
		text := "✅ Заявка " + sanitizeAdminText(sel.regID, 64) + " одобрена. Групп: " + strconv.Itoa(len(ids))
		if label := bootstrapStatusLabel(res.Bootstrap.Status); label != "" {
			text += "\nBootstrap: " + label
		}
		b.editMessageText(ctx, sel.chatID, sel.messageID, text)
		b.logger.Printf("telegram admin registration approved registration_id=%s user_id=%d", sanitizeAdminText(sel.regID, 64), userID)
		return true
	}
	b.answerCallbackQuery(ctx, cq.ID, "Некорректное действие.")
	return true
}
