package bot

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
)

func (s *Service) requireBotAvailabilityService(w http.ResponseWriter, r *http.Request) bool {
	if !s.authenticateBotAPIKey(w, r) {
		return false
	}
	if ok, retry := s.AllowRate("bot:availability", 20000, time.Minute); !ok {
		httpapi.WriteError(w, r, httpapi.RateError(retry))
		return false
	}
	return true
}

func (s *Service) handleBotAvailabilityNotificationClaim(w http.ResponseWriter, r *http.Request) {
	if !s.requireBotAvailabilityService(w, r) {
		return
	}
	ctx := r.Context()
	now := s.Now()
	item, err := s.DB().ClaimTelegramUserNotification(ctx, now, availabilityNotificationClaimLease)
	if errors.Is(err, store.ErrNotFound) {
		httpapi.SetNoStore(w)
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"item": nil})
		return
	}
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	payload := json.RawMessage(item.PayloadJSON)
	if !json.Valid(payload) {
		payload = json.RawMessage(`{}`)
	}
	ttlSeconds := int(math.Ceil(item.ExpiresAt.Sub(now).Seconds()))
	if ttlSeconds < 1 {
		ttlSeconds = 1
	}
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"item": map[string]any{
		"id":                item.ID,
		"event_id":          item.EventID,
		"telegram_user_id":  item.RecipientTelegramID,
		"kind":              item.Kind,
		"affected_profiles": item.AffectedProfiles,
		"payload":           payload,
		"expires_at":        shared.FmtTS(item.ExpiresAt),
		"ttl_seconds":       ttlSeconds,
	}})
}

func (s *Service) handleBotAvailabilityNotificationSent(w http.ResponseWriter, r *http.Request) {
	if !s.requireBotAvailabilityService(w, r) {
		return
	}
	ok, err := s.DB().AckTelegramUserNotification(r.Context(), r.PathValue("notification_id"), s.Now())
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

func (s *Service) handleBotAvailabilityNotificationFailed(w http.ResponseWriter, r *http.Request) {
	if !s.requireBotAvailabilityService(w, r) {
		return
	}
	ok, err := s.DB().FailTelegramUserNotification(r.Context(), r.PathValue("notification_id"), s.Now(), defaultAvailabilityNotificationTries)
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

func (s *Service) handleBotAvailabilityFeedback(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.authenticateBotRequest(w, r)
	if !ok {
		return
	}
	if ok, retry := s.AllowRate("bot:availfb:"+strconv.FormatInt(caller.TelegramUserID, 10), 60, time.Minute); !ok {
		httpapi.WriteError(w, r, httpapi.RateError(retry))
		return
	}
	var req struct {
		EventID string `json:"event_id"`
		Kind    string `json:"kind"`
		Vote    string `json:"vote"`
	}
	if _, e := httpapi.DecodeJSONBody(r, &req, false); e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	req.EventID = strings.TrimSpace(req.EventID)
	req.Kind = strings.TrimSpace(req.Kind)
	req.Vote = strings.TrimSpace(req.Vote)
	if !availabilityCallbackIDRe.MatchString(req.EventID) ||
		(req.Kind != shared.AdminNotifNodeUnavailable && req.Kind != shared.AdminNotifNodeRecovered) ||
		(req.Vote != availabilityFeedbackVoteWorks && req.Vote != availabilityFeedbackVoteNotWorks) {
		httpapi.WriteError(w, r, httpapi.BadRequest("invalid availability feedback"))
		return
	}
	ctx := r.Context()
	now := s.Now()
	user, err := s.DB().GetUserByTelegramID(ctx, strconv.FormatInt(caller.TelegramUserID, 10))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "FEEDBACK_NOT_ALLOWED", "Feedback is not allowed for this notification"))
			return
		}
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if user.Status != "active" {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "FEEDBACK_NOT_ALLOWED", "Feedback is not allowed for this notification"))
		return
	}
	notif, err := s.DB().GetTelegramUserNotificationForFeedback(ctx, req.EventID, req.Kind, user.ID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "FEEDBACK_NOT_ALLOWED", "Feedback is not allowed for this notification"))
			return
		}
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if notif.AffectedProfiles <= 0 {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "FEEDBACK_NOT_ALLOWED", "Feedback is not allowed for this notification"))
		return
	}
	if err := s.DB().UpsertAvailabilityFeedback(ctx, req.EventID, user.ID, req.Kind, req.Vote, now); err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	works, notWorks, err := s.DB().AvailabilityFeedbackCounts(ctx, req.EventID, req.Kind)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{
		"recorded":  true,
		"works":     works,
		"not_works": notWorks,
	})
}
