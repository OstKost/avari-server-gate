package telegrambot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Bot answers Avari Keys user commands and configures its Menu Button.
type Bot struct {
	cfg        Config
	token      string
	logger     *log.Logger
	httpClient *http.Client
	now        func() time.Time

	username string
	selfID   int64

	controlPlaneURL string
	controlPlaneKey string

	stickerMu     sync.Mutex
	stickerFileID string

	approvalMu         sync.Mutex
	approvalSelections map[string]*approvalSelection
}

// New validates the configuration and token and returns a bot. The logger is
// only used for sanitized operational messages; it never receives the token.
func New(cfg Config, token string, logger *log.Logger) (*Bot, error) {
	if err := cfg.normalize(); err != nil {
		return nil, err
	}
	if !tokenPattern.MatchString(token) {
		return nil, errors.New("invalid bot token format")
	}
	if logger == nil {
		logger = log.New(io.Discard, "", 0)
	}
	cpKey := ""
	if cfg.ControlPlaneURL != "" {
		cpKey = deriveBotAPIKey(token)
	}
	return &Bot{
		cfg:             cfg,
		token:           token,
		logger:          logger,
		httpClient:      &http.Client{},
		now:             time.Now,
		controlPlaneURL: cfg.ControlPlaneURL,
		controlPlaneKey: cpKey,
	}, nil
}

// Run configures the command list and Menu Button, then performs outbound
// long polling until ctx is cancelled or a fatal Telegram error occurs.
func (b *Bot) Run(ctx context.Context) error {
	me, err := b.getMe(ctx)
	if err != nil {
		return fmt.Errorf("telegram getMe failed: %w", err)
	}
	if !me.IsBot || me.Username == "" {
		return errors.New("telegram getMe returned an invalid bot identity")
	}
	b.username = me.Username
	b.selfID = me.ID
	if err := b.applyRuntimeConfig(ctx); err != nil {
		return err
	}
	if b.controlPlaneURL != "" && b.controlPlaneKey != "" {
		go b.runRecoveryLoop(ctx)
		go b.runStepUpLoop(ctx)
		go b.runAvailabilityLoop(ctx)
	}
	b.logger.Printf("avari-bot started username=@%s start_url=%s", me.Username, b.cfg.StartURL)

	var offset int64
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return nil
		}
		updates, err := b.getUpdates(ctx, offset)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			var apiErr *APIError
			if errors.As(err, &apiErr) {
				if apiErr.Code == http.StatusUnauthorized || apiErr.Code == http.StatusNotFound {
					return fmt.Errorf("telegram rejected the bot token: %w", apiErr)
				}
				if apiErr.Code == http.StatusConflict {
					b.logger.Printf("telegram getUpdates conflict (webhook or another poller is active); retrying")
				} else {
					b.logger.Printf("telegram poll failed: %v", apiErr)
				}
				if apiErr.RetryAfter > 0 {
					if !sleepContext(ctx, time.Duration(apiErr.RetryAfter)*time.Second) {
						return nil
					}
					continue
				}
			} else {
				b.logger.Printf("telegram poll failed: %v", err)
			}
			if !sleepContext(ctx, backoff) {
				return nil
			}
			if backoff < 30*time.Second {
				backoff *= 2
				if backoff > 30*time.Second {
					backoff = 30 * time.Second
				}
			}
			continue
		}
		backoff = time.Second
		for _, item := range updates {
			if item.UpdateID >= offset {
				offset = item.UpdateID + 1
			}
			b.handleUpdate(ctx, item)
		}
	}
}

func (b *Bot) handleUpdate(ctx context.Context, item update) {
	if item.CallbackQuery != nil {
		b.handleCallbackQuery(ctx, item.CallbackQuery)
		return
	}
	msg := item.Message
	if msg == nil || msg.Chat.ID == 0 || msg.Chat.Type != "private" {
		return
	}
	if msg.Date > 0 && b.now().Sub(time.Unix(msg.Date, 0)) > b.cfg.maxUpdateAge {
		return
	}
	if msg.From == nil || msg.From.ID <= 0 {
		return
	}
	if b.selfID != 0 && msg.From.ID == b.selfID {
		return
	}
	text := strings.TrimSpace(msg.Text)
	if text == "" {
		return
	}
	command, mention, args, isCommand := parseCommand(msg.Text)
	isAdmin := b.cfg.adminAllowed(msg.From.ID)
	if isCommand {
		if mention != "" && !strings.EqualFold(mention, b.username) {
			return
		}
		if command == "start" && b.handleDeepLinkStart(ctx, msg, args) {
			b.logger.Printf("telegram deep link handled user_id=%d", msg.From.ID)
			return
		}
		switch command {
		case "status", "requests", "approve", "reject":
			b.handleAdminCommand(ctx, msg, command, args)
			b.logger.Printf("telegram admin command handled command=%s user_id=%d", command, msg.From.ID)
			return
		}
		kind := "unknown"
		switch command {
		case "start", "app":
			kind = "start"
		case "help":
			kind = "help"
		case "url":
			kind = "url"
		}
		b.sendReply(ctx, msg.Chat.ID, kind, isAdmin)
		b.logger.Printf("telegram command handled command=%s user_id=%d", command, msg.From.ID)
		return
	}
	b.sendReply(ctx, msg.Chat.ID, "unknown", isAdmin)
	b.logger.Printf("telegram message handled kind=unknown user_id=%d", msg.From.ID)
}

func (b *Bot) sendReply(ctx context.Context, chatID int64, kind string, isAdmin bool) {
	var text string
	switch kind {
	case "start":
		text = b.startMessageText()
	case "help":
		text = b.helpMessageText(isAdmin)
	case "url":
		text = b.urlMessageText()
	default:
		text = b.unknownMessageText()
	}
	progress := b.startProgress(ctx, chatID, "typing")
	defer progress.Stop()
	if err := b.sendMessage(ctx, map[string]any{
		"chat_id":                  chatID,
		"text":                     text,
		"disable_web_page_preview": true,
		"reply_markup":             b.replyButtons(),
	}); err != nil {
		b.logger.Printf("telegram sendMessage failed: %v", err)
	}
}

func parseCommand(text string) (command, mention, args string, ok bool) {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "/") {
		return "", "", "", false
	}
	trimmed = strings.TrimPrefix(trimmed, "/")
	token := trimmed
	if index := strings.IndexAny(trimmed, " \t\r\n"); index >= 0 {
		token = trimmed[:index]
		args = strings.TrimSpace(trimmed[index:])
	}
	if token == "" {
		return "", "", "", false
	}
	if index := strings.IndexByte(token, '@'); index >= 0 {
		mention = token[index+1:]
		token = token[:index]
	}
	command = strings.ToLower(token)
	if command == "" {
		return "", "", "", false
	}
	return command, mention, args, true
}

func (b *Bot) hasFallback() bool {
	return b.cfg.FallbackStartURL != "" && b.cfg.FallbackStartURL != b.cfg.StartURL
}

func (b *Bot) startMessageText() string {
	text := "Привет! Это Avari Keys.\n\n" +
		"Здесь открывается личный кабинет и Mini App для управления VPN-доступом.\n\n" +
		"Нажмите «Открыть Avari Keys» ниже. Если Telegram ещё не привязан к аккаунту — " +
		"привяжите его в разделе «Профиль» в Web ЛК."
	if b.hasFallback() {
		text += " Если основной адрес не откроется, используйте резервную ссылку."
	}
	return text
}

func (b *Bot) helpMessageText(isAdmin bool) string {
	text := "Что умеет бот:\n" +
		"• /start — открыть Avari Keys\n" +
		"• /help — эта справка\n" +
		"• /url — ссылка на Mini App\n\n" +
		"Привязка Telegram — в разделе «Профиль» Web ЛК, после этого Mini App открывается с вашим аккаунтом."
	if isAdmin {
		text += "\n\nАдминистрирование:\n" +
			"• /status — состояние Control Plane\n" +
			"• /requests — заявки на регистрацию\n" +
			"• /approve <ID> [комментарий] — одобрить заявку\n" +
			"• /reject <ID> <причина> — отклонить заявку"
	}
	return text
}

func (b *Bot) urlMessageText() string {
	text := "Ссылка на Mini App:\n" + b.cfg.StartURL
	if b.hasFallback() {
		text += "\n\nРезервная ссылка:\n" + b.cfg.FallbackStartURL
	}
	return text
}

func (b *Bot) unknownMessageText() string {
	return "Не понял команду. Откройте Mini App кнопкой ниже или напишите /help."
}

func (b *Bot) replyButtons() inlineKeyboard {
	rows := [][]inlineButton{{{
		Text:   "Открыть Avari Keys",
		WebApp: &webAppInfo{URL: b.cfg.StartURL},
	}}}
	var secondary []inlineButton
	if b.cfg.WebLKURL != "" && b.cfg.WebLKURL != b.cfg.StartURL {
		secondary = append(secondary, inlineButton{Text: "Личный кабинет", URL: b.cfg.WebLKURL})
	}
	if b.hasFallback() && b.cfg.FallbackStartURL != b.cfg.WebLKURL {
		secondary = append(secondary, inlineButton{Text: "Резервная ссылка", URL: b.cfg.FallbackStartURL})
	}
	if len(secondary) > 0 {
		rows = append(rows, secondary)
	}
	return inlineKeyboard{InlineKeyboard: rows}
}

func (b *Bot) getMe(ctx context.Context) (botUser, error) {
	var out botUser
	if err := b.callJSON(ctx, "getMe", map[string]any{}, &out, defaultRequestTime); err != nil {
		return botUser{}, err
	}
	return out, nil
}

func (b *Bot) getUpdates(ctx context.Context, offset int64) ([]update, error) {
	payload := map[string]any{
		"timeout":         b.cfg.PollTimeoutSeconds,
		"allowed_updates": []string{"message", "callback_query"},
	}
	if offset > 0 {
		payload["offset"] = offset
	}
	var out []update
	if err := b.callJSON(ctx, "getUpdates", payload, &out, b.cfg.pollTimeout+defaultRequestTime); err != nil {
		return nil, err
	}
	return out, nil
}

func (b *Bot) sendMessage(ctx context.Context, payload map[string]any) error {
	return b.callJSON(ctx, "sendMessage", payload, nil, defaultRequestTime)
}

func (b *Bot) sendMessageWithID(ctx context.Context, payload map[string]any) (int64, error) {
	var out sentMessage
	if err := b.callJSON(ctx, "sendMessage", payload, &out, defaultRequestTime); err != nil {
		return 0, err
	}
	if out.MessageID <= 0 {
		return 0, errors.New("telegram returned an invalid message id")
	}
	return out.MessageID, nil
}

func (b *Bot) sendChatAction(ctx context.Context, chatID int64, action string) error {
	return b.callJSON(ctx, "sendChatAction", map[string]any{
		"chat_id": chatID,
		"action":  action,
	}, nil, defaultRequestTime)
}

func (b *Bot) deleteMessage(ctx context.Context, chatID, messageID int64) error {
	return b.callJSON(ctx, "deleteMessage", map[string]any{
		"chat_id":    chatID,
		"message_id": messageID,
	}, nil, defaultRequestTime)
}

func (b *Bot) answerCallbackQuery(ctx context.Context, callbackID, text string) {
	payload := map[string]any{
		"callback_query_id": callbackID,
		"text":              sanitizeAdminText(text, 200),
	}
	if err := b.callJSON(ctx, "answerCallbackQuery", payload, nil, defaultRequestTime); err != nil {
		b.logger.Printf("telegram answerCallbackQuery failed: %v", err)
	}
}

func (b *Bot) editMessageTextErr(ctx context.Context, chatID, messageID int64, text string) error {
	payload := map[string]any{
		"chat_id":                  chatID,
		"message_id":               messageID,
		"text":                     text,
		"disable_web_page_preview": true,
		"reply_markup":             inlineKeyboard{InlineKeyboard: [][]inlineButton{}},
	}
	return b.callJSON(ctx, "editMessageText", payload, nil, defaultRequestTime)
}

func (b *Bot) editMessageText(ctx context.Context, chatID, messageID int64, text string) {
	if err := b.editMessageTextErr(ctx, chatID, messageID, text); err != nil {
		b.logger.Printf("telegram editMessageText failed: %v", err)
	}
}

func sleepContext(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
