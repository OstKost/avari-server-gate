package telegrambot

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const maxRecoveryDeliveriesPerTick = 10

type cpRecoveryItem struct {
	ID             string `json:"id"`
	TelegramUserID string `json:"telegram_user_id"`
	Code           string `json:"code"`
	ExpiresAt      string `json:"expires_at"`
	TTLSeconds     int    `json:"ttl_seconds"`
}

type cpRecoveryClaim struct {
	Item *cpRecoveryItem `json:"item"`
}

func (b *Bot) claimRecovery(ctx context.Context) (*cpRecoveryItem, error) {
	var out cpRecoveryClaim
	if err := b.cpServiceRequest(ctx, http.MethodPost, "/v1/bot/recovery/claim", nil, &out); err != nil {
		return nil, err
	}
	return out.Item, nil
}

func (b *Bot) ackRecoverySent(ctx context.Context, id string) error {
	return b.cpServiceRequest(ctx, http.MethodPost, "/v1/bot/recovery/"+id+"/sent", nil, nil)
}

func (b *Bot) reportRecoveryFailed(ctx context.Context, id string) error {
	return b.cpServiceRequest(ctx, http.MethodPost, "/v1/bot/recovery/"+id+"/failed", nil, nil)
}

// runRecoveryLoop периодически забирает зашифрованные OTP восстановления из
// Control Plane и отправляет их через Telegram. Нужен для площадок, где CP не
// имеет прямого доступа к api.telegram.org (например, Moria).
func (b *Bot) runRecoveryLoop(ctx context.Context) {
	interval := b.cfg.recoveryPoll
	if interval <= 0 {
		interval = defaultRecoveryPollSeconds * time.Second
	}
	b.deliverPendingRecovery(ctx)
	b.deliverPendingAdminNotifications(ctx)
	b.deliverPendingMCPConfirmations(ctx)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			b.deliverPendingRecovery(ctx)
			b.deliverPendingAdminNotifications(ctx)
			b.deliverPendingMCPConfirmations(ctx)
		}
	}
}

func (b *Bot) deliverPendingRecovery(ctx context.Context) {
	for i := 0; i < maxRecoveryDeliveriesPerTick; i++ {
		if ctx.Err() != nil {
			return
		}
		item, err := b.claimRecovery(ctx)
		if err != nil {
			if ctx.Err() == nil {
				b.logger.Printf("control plane recovery claim failed: %s", cpErrorMessage(err))
			}
			return
		}
		if item == nil || strings.TrimSpace(item.ID) == "" {
			return
		}
		if err := b.deliverRecoveryItem(ctx, item); err != nil {
			b.logger.Printf("telegram recovery delivery failed notification_id=%s", item.ID)
			if failErr := b.reportRecoveryFailed(ctx, item.ID); failErr != nil && ctx.Err() == nil {
				b.logger.Printf("control plane recovery failure report failed notification_id=%s", item.ID)
			}
			return
		}
		if err := b.ackRecoverySent(ctx, item.ID); err != nil {
			if ctx.Err() == nil {
				b.logger.Printf("control plane recovery ack failed notification_id=%s", item.ID)
			}
			continue
		}
		b.logger.Printf("telegram recovery code delivered notification_id=%s", item.ID)
	}
}

func (b *Bot) deliverRecoveryItem(ctx context.Context, item *cpRecoveryItem) error {
	tgID, err := strconv.ParseInt(strings.TrimSpace(item.TelegramUserID), 10, 64)
	if err != nil || tgID <= 0 {
		return errors.New("invalid telegram user id")
	}
	code := strings.TrimSpace(item.Code)
	if code == "" {
		return errors.New("empty recovery code")
	}
	minutes := (item.TTLSeconds + 59) / 60
	if minutes < 1 {
		minutes = 1
	}
	text := fmt.Sprintf("Avari Control Plane: одноразовый код восстановления %s. Действует %d мин. Никому не сообщайте код.\n\nЕсли вы не запрашивали восстановление пароля, проигнорируйте это сообщение.", code, minutes)
	return b.sendMessage(ctx, map[string]any{
		"chat_id":                  tgID,
		"text":                     text,
		"disable_web_page_preview": true,
	})
}
