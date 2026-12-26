package app

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strconv"
	"time"

	"avari-control-plane/internal/cpsec"
	"avari-control-plane/internal/store"
)

const telegramRecoveryAADPrefix = "telegram_recovery:"

// enqueueTelegramRecovery создаёт OTP восстановления пароля и кладёт его
// зашифрованным в outbox для avari-bot (режим telegram_bot.delivery=poll).
// Plaintext-код в БД, логах и аудите не сохраняется.
func (a *App) enqueueTelegramRecovery(ctx context.Context, user *store.User, tgID int64, now time.Time) bool {
	code, err := cpsec.RandomCode(10)
	if err != nil {
		a.Log.Warn("telegram recovery code generation failed", "user_id", user.ID)
		return false
	}
	if a.Cipher == nil {
		a.Log.Warn("telegram recovery enqueue failed: token cipher is not configured", "user_id", user.ID)
		return false
	}
	id := newID()
	ct, err := a.Cipher.EncryptData(telegramRecoveryAADPrefix+id, []byte(code))
	if err != nil {
		a.Log.Warn("telegram recovery enqueue failed: encrypt", "user_id", user.ID)
		return false
	}
	ttl := time.Duration(a.Cfg.Settings.OTPTTLMinutes) * time.Minute
	oc := &store.OneTimeCode{
		ID:        newID(),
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
	if err := a.Store.WithTx(ctx, func(tx store.Store) error {
		if err := tx.InvalidateOneTimeCodes(ctx, user.ID, "password_reset", now); err != nil {
			return err
		}
		if err := tx.CreateOneTimeCode(ctx, oc); err != nil {
			return err
		}
		return tx.CreateRecoveryOutbox(ctx, item)
	}); err != nil {
		a.Log.Warn("telegram recovery enqueue failed", "user_id", user.ID, "error", err.Error())
		return false
	}
	return true
}

func (a *App) requireBotService(w http.ResponseWriter, r *http.Request) bool {
	if !a.authenticateBotAPIKey(w, r) {
		return false
	}
	if ok, retry := a.allowRate("bot:recovery", 180, time.Minute); !ok {
		a.writeError(w, r, rateError(retry))
		return false
	}
	return true
}

func (a *App) handleBotRecoveryClaim(w http.ResponseWriter, r *http.Request) {
	if !a.requireBotService(w, r) {
		return
	}
	if a.Cipher == nil {
		a.writeError(w, r, errf(http.StatusServiceUnavailable, "RECOVERY_OUTBOX_UNAVAILABLE", "Recovery outbox is not configured"))
		return
	}
	ctx := r.Context()
	now := a.now()
	item, err := a.Store.ClaimRecoveryOutbox(ctx, now, time.Minute)
	if errors.Is(err, store.ErrNotFound) {
		setNoStore(w)
		writeJSON(w, http.StatusOK, map[string]any{"item": nil})
		return
	}
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	plain, err := a.Cipher.DecryptData(telegramRecoveryAADPrefix+item.ID, item.CodeCiphertext)
	if err != nil {
		a.Log.Warn("telegram recovery decrypt failed", "notification_id", item.ID)
		_, _ = a.Store.FailRecoveryOutbox(ctx, item.ID, now, 1)
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	ttlSeconds := int(math.Ceil(item.ExpiresAt.Sub(now).Seconds()))
	if ttlSeconds < 1 {
		ttlSeconds = 1
	}
	setNoStore(w)
	writeJSON(w, http.StatusOK, map[string]any{
		"item": map[string]any{
			"id":               item.ID,
			"telegram_user_id": item.TelegramUserID,
			"code":             string(plain),
			"expires_at":       fmtTS(item.ExpiresAt),
			"ttl_seconds":      ttlSeconds,
		},
	})
}

func (a *App) handleBotRecoverySent(w http.ResponseWriter, r *http.Request) {
	if !a.requireBotService(w, r) {
		return
	}
	id := r.PathValue("notification_id")
	ok, err := a.Store.AckRecoveryOutbox(r.Context(), id, a.now())
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if !ok {
		a.writeError(w, r, errf(http.StatusNotFound, "RECOVERY_NOT_FOUND", "Recovery notification not found"))
		return
	}
	setNoStore(w)
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) handleBotRecoveryFailed(w http.ResponseWriter, r *http.Request) {
	if !a.requireBotService(w, r) {
		return
	}
	id := r.PathValue("notification_id")
	ok, err := a.Store.FailRecoveryOutbox(r.Context(), id, a.now(), 5)
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if !ok {
		a.writeError(w, r, errf(http.StatusNotFound, "RECOVERY_NOT_FOUND", "Recovery notification not found"))
		return
	}
	setNoStore(w)
	w.WriteHeader(http.StatusNoContent)
}
