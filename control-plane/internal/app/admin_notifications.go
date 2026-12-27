package app

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"
	"time"

	"avari-control-plane/internal/cpsec"
	"avari-control-plane/internal/store"
)

const (
	adminNotifRegistrationNew        = "registration_new"
	adminNotifPasswordResetRequest   = "password_reset_request"
	adminNotifPasswordResetOTP       = "password_reset_otp"
	adminNotifRecoveryOTPSent        = "recovery_otp_sent"
	adminNotifNodeUnavailable        = "node_unavailable"
	adminNotifNodeRecovered          = "node_recovered"
	adminNotificationAADPrefix       = "telegram_admin_notification:"
	defaultAdminNotificationLifetime = 24 * time.Hour
)

type adminNotificationInput struct {
	Kind              string
	UserID            string
	RegistrationID    string
	RecoveryRequestID string
	Login             string
	Payload           any
	Code              string
	TTL               time.Duration
}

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
func (a *App) enqueueAdminNotification(ctx context.Context, in adminNotificationInput) bool {
	recipients := a.Cfg.TelegramBot.AllowedUserIDs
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
		ttl = defaultAdminNotificationLifetime
	}
	now := a.now()
	enqueued := false
	for _, recipient := range recipients {
		id := newID()
		var ciphertext []byte
		if in.Code != "" {
			if a.Cipher == nil {
				a.Log.Warn("admin notification enqueue failed: token cipher is not configured", "kind", in.Kind)
				return false
			}
			var err error
			ciphertext, err = a.Cipher.EncryptData(adminNotificationAADPrefix+id, []byte(in.Code))
			if err != nil {
				a.Log.Warn("admin notification enqueue failed: encrypt", "kind", in.Kind)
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
		if err := a.Store.CreateAdminNotification(ctx, item); err != nil {
			a.Log.Warn("admin notification enqueue failed", "kind", in.Kind, "recipient", recipient, "error", err.Error())
			continue
		}
		enqueued = true
	}
	return enqueued
}

func (a *App) issuePasswordResetCode(ctx context.Context, user *store.User, now time.Time) (string, time.Time, error) {
	code, err := cpsec.RandomCode(12)
	if err != nil {
		return "", time.Time{}, err
	}
	ttl := time.Duration(a.Cfg.Settings.AdminCodeTTLMinutes) * time.Minute
	oc := &store.OneTimeCode{
		ID:        newID(),
		UserID:    user.ID,
		Purpose:   "password_reset",
		CodeHash:  cpsec.HashToken("password_reset:"+user.ID, code),
		ExpiresAt: now.Add(ttl),
		CreatedAt: now,
	}
	if err := a.Store.WithTx(ctx, func(tx store.Store) error {
		if err := tx.InvalidateOneTimeCodes(ctx, user.ID, "password_reset", now); err != nil {
			return err
		}
		return tx.CreateOneTimeCode(ctx, oc)
	}); err != nil {
		return "", time.Time{}, err
	}
	return code, oc.ExpiresAt, nil
}

func (a *App) handleBotAdminNotificationClaim(w http.ResponseWriter, r *http.Request) {
	if !a.requireBotService(w, r) {
		return
	}
	ctx := r.Context()
	now := a.now()
	item, err := a.Store.ClaimAdminNotification(ctx, now, time.Minute)
	if errors.Is(err, store.ErrNotFound) {
		setNoStore(w)
		writeJSON(w, http.StatusOK, map[string]any{"item": nil})
		return
	}
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	var code string
	if len(item.CodeCiphertext) > 0 {
		if a.Cipher == nil {
			a.writeError(w, r, errf(http.StatusServiceUnavailable, "ADMIN_NOTIFICATIONS_UNAVAILABLE", "Admin notifications are not configured"))
			return
		}
		plain, err := a.Cipher.DecryptData(adminNotificationAADPrefix+item.ID, item.CodeCiphertext)
		if err != nil {
			a.Log.Warn("admin notification decrypt failed", "notification_id", item.ID)
			_, _ = a.Store.FailAdminNotification(ctx, item.ID, now, 1)
			a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
			return
		}
		code = string(plain)
	}
	payload := json.RawMessage(item.PayloadJSON)
	if !json.Valid(payload) {
		payload = json.RawMessage(`{}`)
	}
	ttlSeconds := int(math.Ceil(item.ExpiresAt.Sub(now).Seconds()))
	if ttlSeconds < 1 {
		ttlSeconds = 1
	}
	resp := map[string]any{
		"id":               item.ID,
		"telegram_user_id": item.RecipientTelegramID,
		"kind":             item.Kind,
		"login":            item.Login,
		"payload":          payload,
		"expires_at":       fmtTS(item.ExpiresAt),
		"ttl_seconds":      ttlSeconds,
	}
	if item.UserID != nil {
		resp["user_id"] = *item.UserID
	}
	if item.RegistrationID != nil {
		resp["registration_id"] = *item.RegistrationID
	}
	if item.RecoveryRequestID != nil {
		resp["recovery_request_id"] = *item.RecoveryRequestID
	}
	if code != "" {
		resp["code"] = code
	}
	setNoStore(w)
	writeJSON(w, http.StatusOK, map[string]any{"item": resp})
}

func (a *App) handleBotAdminNotificationSent(w http.ResponseWriter, r *http.Request) {
	if !a.requireBotService(w, r) {
		return
	}
	id := r.PathValue("notification_id")
	ok, err := a.Store.AckAdminNotification(r.Context(), id, a.now())
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if !ok {
		a.writeError(w, r, errf(http.StatusNotFound, "NOTIFICATION_NOT_FOUND", "Notification not found"))
		return
	}
	setNoStore(w)
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) handleBotAdminNotificationFailed(w http.ResponseWriter, r *http.Request) {
	if !a.requireBotService(w, r) {
		return
	}
	id := r.PathValue("notification_id")
	ok, err := a.Store.FailAdminNotification(r.Context(), id, a.now(), 5)
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if !ok {
		a.writeError(w, r, errf(http.StatusNotFound, "NOTIFICATION_NOT_FOUND", "Notification not found"))
		return
	}
	setNoStore(w)
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) handleBotAdminIssueResetCode(w http.ResponseWriter, r *http.Request) {
	caller, ok := a.requireBotAdmin(w, r)
	if !ok {
		return
	}
	userID := r.PathValue("user_id")
	ctx := r.Context()
	now := a.now()
	user, err := a.Store.GetUserByID(ctx, userID)
	if err != nil {
		a.writeError(w, r, errNotFound("USER_NOT_FOUND"))
		return
	}
	code, expiresAt, err := a.issuePasswordResetCode(ctx, user, now)
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	_ = a.Store.ResolvePendingRecoveryRequests(ctx, user.ID, now)
	a.audit(ctx, r, caller.Actor, "admin.user.recovery_code_issued", "user", user.ID, "", "success", auditMeta{"reason": "bot: password reset request"})
	setNoStore(w)
	writeJSON(w, http.StatusCreated, map[string]any{
		"user_id":    user.ID,
		"login":      user.Login,
		"code":       code,
		"expires_at": fmtTS(expiresAt),
	})
}
