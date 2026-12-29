package bot

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"time"

	"avari-control-plane/internal/domain/admin"
	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
)

func (s *Service) handleBotAdminNotificationClaim(w http.ResponseWriter, r *http.Request) {
	if !s.requireBotService(w, r) {
		return
	}
	ctx := r.Context()
	now := s.Now()
	item, err := s.DB().ClaimAdminNotification(ctx, now, time.Minute)
	if errors.Is(err, store.ErrNotFound) {
		httpapi.SetNoStore(w)
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"item": nil})
		return
	}
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	var code string
	if len(item.CodeCiphertext) > 0 {
		if s.Cipher == nil {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusServiceUnavailable, "ADMIN_NOTIFICATIONS_UNAVAILABLE", "Admin notifications are not configured"))
			return
		}
		plain, err := s.Cipher.DecryptData(admin.AdminNotificationAADPrefix+item.ID, item.CodeCiphertext)
		if err != nil {
			s.Log.Warn("admin notification decrypt failed", "notification_id", item.ID)
			_, _ = s.DB().FailAdminNotification(ctx, item.ID, now, 1)
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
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
		"expires_at":       shared.FmtTS(item.ExpiresAt),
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
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"item": resp})
}

func (s *Service) handleBotAdminNotificationSent(w http.ResponseWriter, r *http.Request) {
	if !s.requireBotService(w, r) {
		return
	}
	id := r.PathValue("notification_id")
	ok, err := s.DB().AckAdminNotification(r.Context(), id, s.Now())
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if !ok {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusNotFound, "NOTIFICATION_NOT_FOUND", "Notification not found"))
		return
	}
	httpapi.SetNoStore(w)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) handleBotAdminNotificationFailed(w http.ResponseWriter, r *http.Request) {
	if !s.requireBotService(w, r) {
		return
	}
	id := r.PathValue("notification_id")
	ok, err := s.DB().FailAdminNotification(r.Context(), id, s.Now(), 5)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if !ok {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusNotFound, "NOTIFICATION_NOT_FOUND", "Notification not found"))
		return
	}
	httpapi.SetNoStore(w)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) handleBotAdminIssueResetCode(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.requireBotAdmin(w, r)
	if !ok {
		return
	}
	userID := r.PathValue("user_id")
	ctx := r.Context()
	now := s.Now()
	user, err := s.DB().GetUserByID(ctx, userID)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrNotFound("USER_NOT_FOUND"))
		return
	}
	code, expiresAt, err := s.Admin.IssuePasswordResetCode(ctx, user, now)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	_ = s.DB().ResolvePendingRecoveryRequests(ctx, user.ID, now)
	s.Audit(ctx, r, caller.Actor, "admin.user.recovery_code_issued", "user", user.ID, "", "success", shared.AuditMeta{"reason": "bot: password reset request"})
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusCreated, map[string]any{
		"user_id":    user.ID,
		"login":      user.Login,
		"code":       code,
		"expires_at": shared.FmtTS(expiresAt),
	})
}
