package bot

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strconv"
	"time"

	"avari-control-plane/internal/cpsec"
	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
)

const telegramRecoveryAADPrefix = "telegram_recovery:"

// enqueueTelegramRecovery создаёт OTP восстановления пароля и кладёт его
// зашифрованным в outbox для avari-bot (режим telegram_bot.delivery=poll).
// Plaintext-код в БД, логах и аудите не сохраняется.
func (s *Service) EnqueueTelegramRecovery(ctx context.Context, user *store.User, tgID int64, now time.Time) bool {
	code, err := cpsec.RandomCode(10)
	if err != nil {
		s.Log.Warn("telegram recovery code generation failed", "user_id", user.ID)
		return false
	}
	if s.Cipher == nil {
		s.Log.Warn("telegram recovery enqueue failed: token cipher is not configured", "user_id", user.ID)
		return false
	}
	id := shared.NewID()
	ct, err := s.Cipher.EncryptData(telegramRecoveryAADPrefix+id, []byte(code))
	if err != nil {
		s.Log.Warn("telegram recovery enqueue failed: encrypt", "user_id", user.ID)
		return false
	}
	ttl := time.Duration(s.Cfg.Settings.OTPTTLMinutes) * time.Minute
	oc := &store.OneTimeCode{
		ID:        shared.NewID(),
		UserID:    user.ID,
		Purpose:   "password_reset",
		CodeHash:  cpsec.HashToken("password_reset:"+user.ID, code),
		ExpiresAt: now.Add(ttl),
		CreatedAt: now,
	}
	item := &store.RecoveryOutbox{
		ID:             id,
		UserID:         user.ID,
		TelegramUserID: strconv.FormatInt(tgID, 10),
		CodeCiphertext: ct,
		Status:         "pending",
		CreatedAt:      now,
		ExpiresAt:      now.Add(ttl),
	}
	if err := s.DB().WithTx(ctx, func(tx store.Store) error {
		if err := tx.InvalidateOneTimeCodes(ctx, user.ID, "password_reset", now); err != nil {
			return err
		}
		if err := tx.CreateOneTimeCode(ctx, oc); err != nil {
			return err
		}
		return tx.CreateRecoveryOutbox(ctx, item)
	}); err != nil {
		s.Log.Warn("telegram recovery enqueue failed", "user_id", user.ID, "error", err.Error())
		return false
	}
	return true
}

func (s *Service) requireBotService(w http.ResponseWriter, r *http.Request) bool {
	if !s.authenticateBotAPIKey(w, r) {
		return false
	}
	if ok, retry := s.AllowRate("bot:recovery", 180, time.Minute); !ok {
		httpapi.WriteError(w, r, httpapi.RateError(retry))
		return false
	}
	return true
}

func (s *Service) handleBotRecoveryClaim(w http.ResponseWriter, r *http.Request) {
	if !s.requireBotService(w, r) {
		return
	}
	if s.Cipher == nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusServiceUnavailable, "RECOVERY_OUTBOX_UNAVAILABLE", "Recovery outbox is not configured"))
		return
	}
	ctx := r.Context()
	now := s.Now()
	item, err := s.DB().ClaimRecoveryOutbox(ctx, now, time.Minute)
	if errors.Is(err, store.ErrNotFound) {
		httpapi.SetNoStore(w)
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"item": nil})
		return
	}
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	plain, err := s.Cipher.DecryptData(telegramRecoveryAADPrefix+item.ID, item.CodeCiphertext)
	if err != nil {
		s.Log.Warn("telegram recovery decrypt failed", "notification_id", item.ID)
		_, _ = s.DB().FailRecoveryOutbox(ctx, item.ID, now, 1)
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	ttlSeconds := int(math.Ceil(item.ExpiresAt.Sub(now).Seconds()))
	if ttlSeconds < 1 {
		ttlSeconds = 1
	}
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{
		"item": map[string]any{
			"id":               item.ID,
			"telegram_user_id": item.TelegramUserID,
			"code":             string(plain),
			"expires_at":       shared.FmtTS(item.ExpiresAt),
			"ttl_seconds":      ttlSeconds,
		},
	})
}

func (s *Service) handleBotRecoverySent(w http.ResponseWriter, r *http.Request) {
	if !s.requireBotService(w, r) {
		return
	}
	id := r.PathValue("notification_id")
	ok, err := s.DB().AckRecoveryOutbox(r.Context(), id, s.Now())
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if !ok {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusNotFound, "RECOVERY_NOT_FOUND", "Recovery notification not found"))
		return
	}
	httpapi.SetNoStore(w)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) handleBotRecoveryFailed(w http.ResponseWriter, r *http.Request) {
	if !s.requireBotService(w, r) {
		return
	}
	id := r.PathValue("notification_id")
	ok, err := s.DB().FailRecoveryOutbox(r.Context(), id, s.Now(), 5)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if !ok {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusNotFound, "RECOVERY_NOT_FOUND", "Recovery notification not found"))
		return
	}
	httpapi.SetNoStore(w)
	w.WriteHeader(http.StatusNoContent)
}
