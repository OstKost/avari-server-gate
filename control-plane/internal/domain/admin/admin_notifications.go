package admin

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"avari-control-plane/internal/cpsec"
	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/store"
)

const AdminNotificationAADPrefix = "telegram_admin_notification:"

func optionalStringPtr(value string) *string {
	if value == "" {
		return nil
	}
	v := value
	return &v
}

// enqueueAdminNotification ставит уведомление каждому администратору из
// telegram_bot.allowed_user_ids в зашифрованный/локальный outbox avari-bot.
// Возвращает true, если хотя бы одно уведомление поставлено в очередь.
func (s *Service) EnqueueAdminNotification(ctx context.Context, in shared.AdminNotificationInput) bool {
	recipients := s.Cfg.TelegramBot.AllowedUserIDs
	if len(recipients) == 0 {
		return false
	}
	payloadJSON := "{}"
	if in.Payload != nil {
		if raw, err := json.Marshal(in.Payload); err == nil {
			payloadJSON = string(raw)
		}
	}
	ttl := in.TTL
	if ttl <= 0 {
		ttl = shared.DefaultAdminNotificationLifetime
	}
	now := s.Now()
	enqueued := false
	for _, recipient := range recipients {
		id := shared.NewID()
		var ciphertext []byte
		if in.Code != "" {
			if s.Cipher == nil {
				s.Log.Warn("admin notification enqueue failed: token cipher is not configured", "kind", in.Kind)
				return false
			}
			var err error
			ciphertext, err = s.Cipher.EncryptData(AdminNotificationAADPrefix+id, []byte(in.Code))
			if err != nil {
				s.Log.Warn("admin notification enqueue failed: encrypt", "kind", in.Kind)
				continue
			}
		}
		item := &store.AdminNotification{
			ID:                  id,
			RecipientTelegramID: strconv.FormatInt(recipient, 10),
			Kind:                in.Kind,
			UserID:              optionalStringPtr(in.UserID),
			RegistrationID:      optionalStringPtr(in.RegistrationID),
			RecoveryRequestID:   optionalStringPtr(in.RecoveryRequestID),
			Login:               in.Login,
			PayloadJSON:         payloadJSON,
			CodeCiphertext:      ciphertext,
			Status:              "pending",
			CreatedAt:           now,
			ExpiresAt:           now.Add(ttl),
		}
		if err := s.DB().CreateAdminNotification(ctx, item); err != nil {
			s.Log.Warn("admin notification enqueue failed", "kind", in.Kind, "recipient", recipient, "error", err.Error())
			continue
		}
		enqueued = true
	}
	return enqueued
}

func (s *Service) IssuePasswordResetCode(ctx context.Context, user *store.User, now time.Time) (string, time.Time, error) {
	code, err := cpsec.RandomCode(12)
	if err != nil {
		return "", time.Time{}, err
	}
	ttl := time.Duration(s.Cfg.Settings.AdminCodeTTLMinutes) * time.Minute
	oc := &store.OneTimeCode{
		ID:        shared.NewID(),
		UserID:    user.ID,
		Purpose:   "password_reset",
		CodeHash:  cpsec.HashToken("password_reset:"+user.ID, code),
		ExpiresAt: now.Add(ttl),
		CreatedAt: now,
	}
	if err := s.DB().WithTx(ctx, func(tx store.Store) error {
		if err := tx.InvalidateOneTimeCodes(ctx, user.ID, "password_reset", now); err != nil {
			return err
		}
		return tx.CreateOneTimeCode(ctx, oc)
	}); err != nil {
		return "", time.Time{}, err
	}
	return code, oc.ExpiresAt, nil
}
