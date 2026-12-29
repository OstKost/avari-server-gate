package bot

import (
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"avari-control-plane/internal/domain/auth"
	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
)

func (s *Service) requireBotStepUp(w http.ResponseWriter, r *http.Request, bucket string, limit int) bool {
	if !s.authenticateBotAPIKey(w, r) {
		return false
	}
	if ok, retry := s.AllowRate("bot:stepup:"+bucket, limit, time.Minute); !ok {
		httpapi.WriteError(w, r, httpapi.RateError(retry))
		return false
	}
	return true
}

func (s *Service) handleBotStepUpClaim(w http.ResponseWriter, r *http.Request) {
	if !s.requireBotStepUp(w, r, "claim", auth.StepUpBotMessagesRate) {
		return
	}
	if s.Cipher == nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusServiceUnavailable, "TELEGRAM_DELIVERY_FAILED", "Step-up outbox is not configured"))
		return
	}
	ctx := r.Context()
	now := s.Now()
	item, err := s.DB().ClaimStepUpOutbox(ctx, now, time.Minute)
	if errors.Is(err, store.ErrNotFound) {
		httpapi.SetNoStore(w)
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"item": nil})
		return
	}
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	plain, err := s.Cipher.DecryptData(auth.TelegramStepUpAADPrefix+item.ChallengeID, item.CodeCiphertext)
	if err != nil {
		s.Log.Warn("step-up outbox decrypt failed", "challenge_id", item.ChallengeID)
		_, _, _ = s.DB().FailStepUpOutbox(ctx, item.ID, now, 1)
		_, _ = s.DB().FailStepUpChallenge(ctx, item.ChallengeID, "delivery_failed", now)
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
			"id":               item.ChallengeID,
			"challenge_id":     item.ChallengeID,
			"telegram_user_id": item.TelegramUserID,
			"summary":          item.Summary,
			"code":             string(plain),
			"expires_at":       shared.FmtTS(item.ExpiresAt),
			"ttl_seconds":      ttlSeconds,
		},
	})
}

func (s *Service) handleBotStepUpSent(w http.ResponseWriter, r *http.Request) {
	if !s.requireBotStepUp(w, r, "ack", auth.StepUpBotMessagesRate) {
		return
	}
	id := r.PathValue("notification_id")
	var req struct {
		MessageID int64 `json:"message_id"`
	}
	if _, e := httpapi.DecodeJSONBody(r, &req, false); e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	if req.MessageID <= 0 {
		httpapi.WriteError(w, r, httpapi.BadRequest("message_id is required"))
		return
	}
	ctx := r.Context()
	now := s.Now()
	ok, err := s.DB().AckStepUpOutbox(ctx, id, strconv.FormatInt(req.MessageID, 10), now)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if !ok {
		httpapi.WriteError(w, r, httpapi.ErrNotFound("NOT_FOUND"))
		return
	}
	if ch, err := s.DB().GetStepUpChallenge(ctx, id); err == nil {
		_ = s.DB().UpdateStepUpMessage(ctx, ch.ID, ch.TelegramUserID, strconv.FormatInt(req.MessageID, 10))
		if ch.Status != "pending" && ch.Status != "confirmed" && ch.Status != "consumed" {
			ch.MessageChatID = ch.TelegramUserID
			ch.MessageID = strconv.FormatInt(req.MessageID, 10)
			s.Auth.NotifyStepUpFailure(ctx, ch, now)
		}
	}
	httpapi.SetNoStore(w)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) handleBotStepUpFailed(w http.ResponseWriter, r *http.Request) {
	if !s.requireBotStepUp(w, r, "ack", auth.StepUpBotMessagesRate) {
		return
	}
	id := r.PathValue("notification_id")
	ctx := r.Context()
	now := s.Now()
	final, ok, err := s.DB().FailStepUpOutbox(ctx, id, now, auth.StepUpMaxAttempts)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if !ok {
		httpapi.WriteError(w, r, httpapi.ErrNotFound("NOT_FOUND"))
		return
	}
	if final {
		_, _ = s.DB().FailStepUpChallenge(ctx, id, "delivery_failed", now)
	}
	httpapi.SetNoStore(w)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) handleBotStepUpConfirm(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.authenticateBotRequest(w, r)
	if !ok {
		return
	}
	if ok, retry := s.AllowRate("bot:stepup:confirm:"+strconv.FormatInt(caller.TelegramUserID, 10), auth.StepUpBotConfirmRate, time.Minute); !ok {
		httpapi.WriteError(w, r, httpapi.RateError(retry))
		return
	}
	var req struct {
		ChallengeID string `json:"challenge_id"`
	}
	if _, e := httpapi.DecodeJSONBody(r, &req, false); e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	req.ChallengeID = strings.TrimSpace(req.ChallengeID)
	if !botSecretTokenRe.MatchString(req.ChallengeID) {
		httpapi.WriteError(w, r, httpapi.ErrNotFound("NOT_FOUND"))
		return
	}
	ctx := r.Context()
	now := s.Now()
	ch, err := s.DB().GetStepUpChallenge(ctx, req.ChallengeID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			httpapi.WriteError(w, r, httpapi.ErrNotFound("NOT_FOUND"))
			return
		}
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	tgID := strconv.FormatInt(caller.TelegramUserID, 10)
	if ch.TelegramUserID != tgID {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "FORBIDDEN", "Confirmation belongs to another Telegram account"))
		return
	}
	user, err := s.DB().GetUserByID(ctx, ch.UserID)
	if err != nil || user.Status != "active" || user.TelegramUserID == nil || *user.TelegramUserID != tgID {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "FORBIDDEN", "Account is not active or Telegram is not linked"))
		return
	}
	switch ch.Status {
	case "confirmed", "consumed":
		httpapi.SetNoStore(w)
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"confirmed": true, "already": ch.Status == "consumed"})
		return
	case "pending":
		if !ch.ExpiresAt.After(now) {
			_ = s.Auth.ExpireStepUpChallenges(ctx, now)
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusGone, "INVALID_CODE", "Confirmation request expired"))
			return
		}
		confirmed, err := s.DB().ConfirmStepUpChallenge(ctx, ch.ID, now)
		if err != nil {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
			return
		}
		if !confirmed {
			updated, gerr := s.DB().GetStepUpChallenge(ctx, ch.ID)
			if gerr == nil && (updated.Status == "confirmed" || updated.Status == "consumed") {
				httpapi.SetNoStore(w)
				httpapi.WriteJSON(w, http.StatusOK, map[string]any{"confirmed": true, "already": updated.Status == "consumed"})
				return
			}
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusGone, "INVALID_CODE", "Confirmation request is not pending"))
			return
		}
		s.Audit(ctx, r, &shared.AuthContext{User: user}, "auth.step_up_telegram_confirm", "step_up_challenge", ch.ID, "", "success", shared.AuditMeta{"telegram_user_id": tgID})
		httpapi.SetNoStore(w)
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"confirmed": true, "already": false})
		return
	default:
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusGone, "INVALID_CODE", "Confirmation request is no longer valid"))
		return
	}
}

func (s *Service) handleBotMessageActionClaim(w http.ResponseWriter, r *http.Request) {
	if !s.requireBotStepUp(w, r, "actions", auth.StepUpBotMessagesRate) {
		return
	}
	item, err := s.DB().ClaimTelegramMessageAction(r.Context(), s.Now(), time.Minute)
	if errors.Is(err, store.ErrNotFound) {
		httpapi.SetNoStore(w)
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"item": nil})
		return
	}
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{
		"item": map[string]any{
			"id":         item.ID,
			"chat_id":    item.ChatID,
			"message_id": item.MessageID,
			"action":     item.Action,
		},
	})
}

func (s *Service) handleBotMessageActionDone(w http.ResponseWriter, r *http.Request) {
	if !s.requireBotStepUp(w, r, "actions", auth.StepUpBotMessagesRate) {
		return
	}
	ok, err := s.DB().AckTelegramMessageAction(r.Context(), r.PathValue("action_id"), s.Now())
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if !ok {
		httpapi.WriteError(w, r, httpapi.ErrNotFound("NOT_FOUND"))
		return
	}
	httpapi.SetNoStore(w)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) handleBotMessageActionFailed(w http.ResponseWriter, r *http.Request) {
	if !s.requireBotStepUp(w, r, "actions", auth.StepUpBotMessagesRate) {
		return
	}
	ok, err := s.DB().FailTelegramMessageAction(r.Context(), r.PathValue("action_id"), s.Now(), auth.StepUpMaxAttempts)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if !ok {
		httpapi.WriteError(w, r, httpapi.ErrNotFound("NOT_FOUND"))
		return
	}
	httpapi.SetNoStore(w)
	w.WriteHeader(http.StatusNoContent)
}
