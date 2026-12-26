package telegrambot

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

const maxMCPArtifactBytes = 64 << 10

// mcpArtifactFilenameRe допускает новое короткое техническое имя профиля
// ({node}-{proto}-{route}-{dev}{nn}, ≤15 ASCII-символов) и старое имя avari-*
// для артефактов, созданных до перехода.
var mcpArtifactFilenameRe = regexp.MustCompile(`^(?:avari-[A-Za-z0-9-]{8,64}|[a-z0-9]{2}-(?:awg|hy2|mi)-[dc]-(?:ph|lt|pc|tb|rt|tv)[0-9]{2,3})\.(conf|json|yaml|uri|txt)$`)

type cpMCPConfirmationItem struct {
	ActionID       string `json:"action_id"`
	TelegramUserID string `json:"telegram_user_id"`
	Summary        string `json:"summary"`
	Tool           string `json:"tool"`
	ExpiresAt      string `json:"expires_at"`
	TTLSeconds     int    `json:"ttl_seconds"`
}

type cpMCPConfirmationClaim struct {
	Item *cpMCPConfirmationItem `json:"item"`
}

type cpMCPAction struct {
	ActionID    string `json:"action_id"`
	Tool        string `json:"tool"`
	Status      string `json:"status"`
	Summary     string `json:"summary"`
	ProfileID   string `json:"profile_id"`
	OperationID string `json:"operation_id"`
}

type cpMCPArtifact struct {
	Filename     string `json:"filename"`
	ContentType  string `json:"content_type"`
	ConfigBase64 string `json:"config_base64"`
	QRPNGBase64  string `json:"qr_png_base64"`
	QRAvailable  bool   `json:"qr_available"`
	Size         int    `json:"size"`
	SHA256       string `json:"sha256"`
	ExpiresAt    string `json:"expires_at"`
}

type cpMCPDecisionResponse struct {
	Action   cpMCPAction    `json:"action"`
	Artifact *cpMCPArtifact `json:"artifact"`
}

func (b *Bot) claimMCPConfirmation(ctx context.Context) (*cpMCPConfirmationItem, error) {
	var out cpMCPConfirmationClaim
	if err := b.cpServiceRequest(ctx, http.MethodPost, "/v1/bot/mcp/confirmations/claim", nil, &out); err != nil {
		return nil, err
	}
	return out.Item, nil
}

func (b *Bot) decideMCPConfirmation(ctx context.Context, telegramUserID int64, actionID, decision string) (*cpMCPDecisionResponse, error) {
	var out cpMCPDecisionResponse
	if err := b.cpRequest(ctx, http.MethodPost, "/v1/bot/mcp/confirmations/decision", telegramUserID, map[string]any{
		"action_id": actionID,
		"decision":  decision,
	}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// deliverPendingMCPConfirmations забирает новые pending-заявки MCP-агентов и
// отправляет привязанному Telegram-пользователю сообщение с inline-кнопками.
// CP помечает заявку notified при claim, поэтому дублей при одном боте нет.
func (b *Bot) deliverPendingMCPConfirmations(ctx context.Context) {
	for i := 0; i < maxRecoveryDeliveriesPerTick; i++ {
		if ctx.Err() != nil {
			return
		}
		item, err := b.claimMCPConfirmation(ctx)
		if err != nil {
			if ctx.Err() == nil {
				b.logger.Printf("control plane mcp confirmation claim failed: %s", cpErrorMessage(err))
			}
			return
		}
		if item == nil || strings.TrimSpace(item.ActionID) == "" {
			return
		}
		chatID, err := strconv.ParseInt(strings.TrimSpace(item.TelegramUserID), 10, 64)
		if err != nil || chatID <= 0 {
			b.logger.Printf("telegram mcp confirmation invalid recipient action_id=%s", sanitizeAdminText(item.ActionID, 64))
			continue
		}
		summary := sanitizeAdminText(item.Summary, 500)
		if summary == "" {
			summary = "Запрос AI-агента"
		}
		text := "🔐 Запрос AI-агента на изменение ключей\n\n" + summary
		if item.ExpiresAt != "" {
			text += "\n\nДействует до: " + formatCPTime(item.ExpiresAt)
		}
		text += "\n\nПодтвердите или отклоните действие. Без подтверждения ничего не изменится."
		row := []inlineButton{
			{Text: "✅ Подтвердить", CallbackData: "mcp:" + item.ActionID + ":a"},
			{Text: "❌ Отклонить", CallbackData: "mcp:" + item.ActionID + ":r"},
		}
		if err := b.sendMessage(ctx, map[string]any{
			"chat_id":                  chatID,
			"text":                     text,
			"disable_web_page_preview": true,
			"reply_markup":             inlineKeyboard{InlineKeyboard: [][]inlineButton{row}},
		}); err != nil {
			b.logger.Printf("telegram mcp confirmation send failed action_id=%s", sanitizeAdminText(item.ActionID, 64))
			continue
		}
		b.logger.Printf("telegram mcp confirmation delivered action_id=%s", sanitizeAdminText(item.ActionID, 64))
	}
}

func (b *Bot) handleMCPCallback(ctx context.Context, cq *callbackQuery) bool {
	if cq == nil || !strings.HasPrefix(cq.Data, "mcp:") {
		return false
	}
	userID := cq.From.ID
	chatID := cq.Message.Chat.ID
	messageID := cq.Message.MessageID
	parts := strings.Split(cq.Data, ":")
	if len(parts) != 3 || !adminCallbackIDRe.MatchString(parts[1]) {
		b.answerCallbackQuery(ctx, cq.ID, "Некорректное действие.")
		return true
	}
	actionID := parts[1]
	decision := ""
	switch parts[2] {
	case "a":
		decision = "approve"
	case "r":
		decision = "reject"
	default:
		b.answerCallbackQuery(ctx, cq.ID, "Некорректное действие.")
		return true
	}
	if b.controlPlaneURL == "" || b.controlPlaneKey == "" {
		b.answerCallbackQuery(ctx, cq.ID, "Control Plane не настроен.")
		return true
	}
	res, err := b.decideMCPConfirmation(ctx, userID, actionID, decision)
	if err != nil {
		b.answerCallbackQuery(ctx, cq.ID, "Не удалось выполнить действие")
		b.editMessageText(ctx, chatID, messageID, callbackMessageText(cq.Message.Text)+"\n\n⚠️ "+cpErrorMessage(err))
		b.logger.Printf("telegram mcp confirmation decision failed action_id=%s user_id=%d", sanitizeAdminText(actionID, 64), userID)
		return true
	}
	if decision == "reject" {
		b.answerCallbackQuery(ctx, cq.ID, "Отклонено")
		b.editMessageText(ctx, chatID, messageID, callbackMessageText(cq.Message.Text)+"\n\n❌ Отклонено")
		b.logger.Printf("telegram mcp confirmation rejected action_id=%s user_id=%d", sanitizeAdminText(actionID, 64), userID)
		return true
	}
	if res.Artifact != nil {
		b.answerCallbackQuery(ctx, cq.ID, "Подтверждено")
		b.editMessageText(ctx, chatID, messageID, callbackMessageText(cq.Message.Text)+"\n\n✅ Подтверждено. Файл конфигурации и QR отправлены следующим сообщением. Никому не пересылайте их.")
		b.deliverMCPArtifact(ctx, chatID, res.Artifact)
		b.logger.Printf("telegram mcp export approved action_id=%s user_id=%d", sanitizeAdminText(actionID, 64), userID)
		return true
	}
	b.answerCallbackQuery(ctx, cq.ID, "Подтверждено")
	text := callbackMessageText(cq.Message.Text) + "\n\n✅ Подтверждено."
	if res.Action.OperationID != "" {
		text += "\nОперация: " + sanitizeAdminText(res.Action.OperationID, 64)
	}
	b.editMessageText(ctx, chatID, messageID, text)
	b.logger.Printf("telegram mcp confirmation approved action_id=%s user_id=%d", sanitizeAdminText(actionID, 64), userID)
	return true
}

func callbackMessageText(original string) string {
	text := strings.TrimSpace(original)
	if text == "" {
		text = "Запрос AI-агента"
	}
	return text
}

func decodeStrictBase64(value string, maxBytes int) ([]byte, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, errors.New("empty base64")
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(value)
	if err != nil || len(raw) == 0 || len(raw) > maxBytes {
		return nil, errors.New("invalid base64")
	}
	return raw, nil
}

type decodedMCPArtifact struct {
	filename string
	config   []byte
	qr       []byte
}

func decodeMCPArtifact(art *cpMCPArtifact) (*decodedMCPArtifact, error) {
	if art == nil {
		return nil, errors.New("missing artifact")
	}
	if !mcpArtifactFilenameRe.MatchString(art.Filename) {
		return nil, errors.New("invalid filename")
	}
	cfg, err := decodeStrictBase64(art.ConfigBase64, maxMCPArtifactBytes)
	if err != nil {
		return nil, err
	}
	if art.Size > 0 && len(cfg) != art.Size {
		return nil, errors.New("size mismatch")
	}
	if strings.TrimSpace(art.SHA256) != "" {
		sum := sha256.Sum256(cfg)
		if !strings.EqualFold(hex.EncodeToString(sum[:]), strings.TrimSpace(art.SHA256)) {
			return nil, errors.New("sha256 mismatch")
		}
	}
	out := &decodedMCPArtifact{filename: art.Filename, config: cfg}
	if art.QRAvailable && strings.TrimSpace(art.QRPNGBase64) != "" {
		qr, err := decodeStrictBase64(art.QRPNGBase64, maxMCPArtifactBytes)
		if err != nil || len(qr) < 8 || string(qr[:8]) != "\x89PNG\r\n\x1a\n" {
			return nil, errors.New("invalid qr")
		}
		out.qr = qr
	}
	return out, nil
}

func (b *Bot) deliverMCPArtifact(ctx context.Context, chatID int64, art *cpMCPArtifact) {
	decoded, err := decodeMCPArtifact(art)
	if err != nil {
		b.logger.Printf("telegram mcp artifact rejected reason=invalid_artifact")
		_ = b.sendMessage(ctx, map[string]any{
			"chat_id": chatID, "text": "⚠️ Не удалось безопасно доставить файл конфигурации. Скачайте его в веб-кабинете в разделе «Мои ключи».",
		})
		return
	}
	fields := map[string]string{
		"chat_id": strconv.FormatInt(chatID, 10),
		"caption": "Конфигурация VPN. Никому не пересылайте этот файл.",
	}
	if err := b.callMultipart(ctx, "sendDocument", fields, uploadFile{
		Field: "document", Filename: decoded.filename, ContentType: "application/octet-stream", Data: decoded.config,
	}, nil, defaultRequestTime); err != nil {
		b.logger.Printf("telegram mcp artifact document send failed")
		_ = b.sendMessage(ctx, map[string]any{
			"chat_id": chatID, "text": "⚠️ Не удалось отправить файл конфигурации. Скачайте его в веб-кабинете в разделе «Мои ключи».",
		})
		return
	}
	if len(decoded.qr) > 0 {
		qrFields := map[string]string{
			"chat_id": strconv.FormatInt(chatID, 10),
			"caption": "QR-код конфигурации VPN",
		}
		if err := b.callMultipart(ctx, "sendPhoto", qrFields, uploadFile{
			Field: "photo", Filename: "qr.png", ContentType: "image/png", Data: decoded.qr,
		}, nil, defaultRequestTime); err != nil {
			b.logger.Printf("telegram mcp artifact qr send failed")
			_ = b.sendMessage(ctx, map[string]any{
				"chat_id": chatID, "text": "QR-код не отправлен; файл конфигурации доставлен, откройте его в веб-кабинете для скачивания QR.",
			})
		}
	}
	for i := range decoded.config {
		decoded.config[i] = 0
	}
	for i := range decoded.qr {
		decoded.qr[i] = 0
	}
}
