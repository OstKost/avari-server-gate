package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"avari-control-plane/internal/cpsec"
	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
)

const (
	stepUpCodeDigits         = 6
	StepUpMaxAttempts        = 5
	StepUpResendAfterSeconds = 30
	TelegramStepUpAADPrefix  = "telegram_step_up:"
	stepUpSummaryMaxRunes    = 200
	StepUpOtpRequestsPerMin  = 5
	StepUpBotMessagesRate    = 240
	StepUpBotConfirmRate     = 60
)

func (s *Service) StepUpCodeHash(challengeID, code string) string {
	mac := hmac.New(sha256.New, s.Cfg.JWTKey)
	_, _ = mac.Write([]byte("step_up_otp\x00"))
	_, _ = mac.Write([]byte(challengeID))
	_, _ = mac.Write([]byte{0})
	_, _ = mac.Write([]byte(code))
	return hex.EncodeToString(mac.Sum(nil))
}

func sanitizeStepUpSummary(value string) string {
	value = strings.TrimSpace(value)
	var b strings.Builder
	count := 0
	lastSpace := false
	for _, r := range value {
		if count >= stepUpSummaryMaxRunes {
			break
		}
		if r == '\n' || r == '\r' || r == '\t' {
			r = ' '
		}
		if unicode.IsControl(r) {
			continue
		}
		if unicode.IsSpace(r) {
			if lastSpace {
				continue
			}
			r = ' '
			lastSpace = true
		} else {
			lastSpace = false
		}
		b.WriteRune(r)
		count++
	}
	return strings.TrimSpace(b.String())
}

func sanitizeStepUpCode(raw string) string {
	raw = strings.TrimSpace(raw)
	var b strings.Builder
	for _, r := range raw {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	if utf8.RuneCountInString(raw) != utf8.RuneCountInString(b.String()) {
		return ""
	}
	return b.String()
}

func (s *Service) telegramStepUpConfigured() bool {
	if strings.TrimSpace(s.Cfg.TelegramBotToken) == "" {
		return false
	}
	if s.Cfg.TelegramBot.Delivery == "poll" && s.Cipher == nil {
		return false
	}
	return true
}

func (s *Service) NotifyStepUpFailure(ctx context.Context, ch *store.StepUpChallenge, now time.Time) {
	if ch == nil || (ch.MessageChatID == "" || ch.MessageID == "") {
		if ch != nil && s.Cfg.TelegramBot.Delivery == "poll" {
			_ = s.DB().DeleteStepUpOutboxByChallenge(ctx, ch.ID)
		}
		return
	}
	if s.Cfg.TelegramBot.Delivery == "poll" {
		_ = s.DB().DeleteStepUpOutboxByChallenge(ctx, ch.ID)
		s.enqueueTelegramMessageAction(ctx, ch.MessageChatID, ch.MessageID, "fail", now)
		return
	}
	chatID, err1 := shared.ParseTelegramID(ch.MessageChatID)
	msgID, err2 := strconv.ParseInt(strings.TrimSpace(ch.MessageID), 10, 64)
	if err1 != nil || err2 != nil || msgID <= 0 {
		return
	}
	if err := s.Notifier.EditMessageFailure(ctx, chatID, msgID); err != nil {
		s.Log.Warn("step-up failure message update failed", "challenge_id", ch.ID)
	}
}

func (s *Service) notifyStepUpSuccess(ctx context.Context, ch *store.StepUpChallenge, now time.Time) {
	if ch == nil || ch.MessageChatID == "" || ch.MessageID == "" {
		if ch != nil && s.Cfg.TelegramBot.Delivery == "poll" {
			_ = s.DB().DeleteStepUpOutboxByChallenge(ctx, ch.ID)
		}
		return
	}
	if s.Cfg.TelegramBot.Delivery == "poll" {
		s.enqueueTelegramMessageAction(ctx, ch.MessageChatID, ch.MessageID, "delete", now)
		return
	}
	chatID, err1 := shared.ParseTelegramID(ch.MessageChatID)
	msgID, err2 := strconv.ParseInt(strings.TrimSpace(ch.MessageID), 10, 64)
	if err1 != nil || err2 != nil || msgID <= 0 {
		return
	}
	if err := s.Notifier.DeleteMessage(ctx, chatID, msgID); err != nil {
		if ferr := s.Notifier.EditMessageConfirmed(ctx, chatID, msgID); ferr != nil {
			s.Log.Warn("step-up confirmation message cleanup failed", "challenge_id", ch.ID)
		}
	}
}

func (s *Service) enqueueTelegramMessageAction(ctx context.Context, chatID, messageID, action string, now time.Time) {
	if strings.TrimSpace(chatID) == "" || strings.TrimSpace(messageID) == "" {
		return
	}
	item := &store.TelegramMessageAction{
		ID:        shared.NewID(),
		ChatID:    chatID,
		MessageID: messageID,
		Action:    action,
		Status:    "pending",
		CreatedAt: now,
	}
	if err := s.DB().CreateTelegramMessageAction(ctx, item); err != nil {
		s.Log.Warn("telegram message action enqueue failed", "action", action, "error", err.Error())
	}
}

func (s *Service) ExpireStepUpChallenges(ctx context.Context, now time.Time) error {
	expired, err := s.DB().ExpireStepUpChallenges(ctx, now)
	if err != nil {
		return err
	}
	for i := range expired {
		s.NotifyStepUpFailure(ctx, &expired[i], now)
	}
	return nil
}

// ExpireStepUpOnce выполняет один проход очистки просроченных подтверждений.
func (s *Service) ExpireStepUpOnce(ctx context.Context) error {
	return s.ExpireStepUpChallenges(ctx, s.Now())
}

func (s *Service) handleStepUpOtpRequest(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.RequireActive(w, r, ac) {
		return
	}
	if ac.User.TelegramUserID == nil || strings.TrimSpace(*ac.User.TelegramUserID) == "" {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusConflict, "TELEGRAM_NOT_LINKED", "Telegram account is not linked"))
		return
	}
	if !s.telegramStepUpConfigured() {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusServiceUnavailable, "TELEGRAM_DELIVERY_FAILED", "Telegram confirmation is not configured"))
		return
	}
	if ok, retry := s.AllowRate("stepup:otp:user:"+ac.User.ID, StepUpOtpRequestsPerMin, time.Minute); !ok {
		httpapi.WriteError(w, r, httpapi.RateError(retry))
		return
	}
	var req struct {
		Summary string `json:"summary"`
	}
	if _, e := httpapi.DecodeJSONBody(r, &req, true); e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	summary := sanitizeStepUpSummary(req.Summary)
	if summary == "" {
		summary = "Подтверждение действия в Avari Keys"
	}
	tgID, err := shared.ParseTelegramID(*ac.User.TelegramUserID)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusConflict, "TELEGRAM_NOT_LINKED", "Telegram account is not linked"))
		return
	}
	code, err := cpsec.RandomDigits(stepUpCodeDigits)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	ctx := r.Context()
	now := s.Now()
	challengeID := shared.NewID()
	ttl := s.Cfg.StepUpOTPTTL()
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	// Новая заявка отменяет предыдущую ожидающую заявку этой сессии.
	old, err := s.DB().ListPendingStepUpChallenges(ctx, ac.User.ID, ac.Session.ID)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	for i := range old {
		cancelled, cerr := s.DB().CancelStepUpChallenge(ctx, old[i].ID, "superseded", now)
		if cerr != nil {
			s.Log.Warn("step-up supersede failed", "challenge_id", old[i].ID)
			continue
		}
		if cancelled {
			s.NotifyStepUpFailure(ctx, &old[i], now)
		}
	}
	ch := &store.StepUpChallenge{
		ID:             challengeID,
		UserID:         ac.User.ID,
		SessionID:      ac.Session.ID,
		TelegramUserID: strconv.FormatInt(tgID, 10),
		Summary:        summary,
		CodeHash:       s.StepUpCodeHash(challengeID, code),
		Status:         "pending",
		CreatedAt:      now,
		ExpiresAt:      now.Add(ttl),
	}
	delivery := s.Cfg.TelegramBot.Delivery
	if delivery == "" {
		delivery = "direct"
	}
	if delivery == "poll" {
		var ciphertext []byte
		ciphertext, err = s.Cipher.EncryptData(TelegramStepUpAADPrefix+challengeID, []byte(code))
		if err != nil {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusServiceUnavailable, "TELEGRAM_DELIVERY_FAILED", "Telegram confirmation is not available"))
			return
		}
		outbox := &store.StepUpOutbox{
			ID:             challengeID,
			ChallengeID:    challengeID,
			UserID:         ac.User.ID,
			TelegramUserID: strconv.FormatInt(tgID, 10),
			Summary:        summary,
			CodeCiphertext: ciphertext,
			Status:         "pending",
			CreatedAt:      now,
			ExpiresAt:      ch.ExpiresAt,
		}
		if err := s.DB().WithTx(ctx, func(tx store.Store) error {
			if err := tx.CreateStepUpChallenge(ctx, ch); err != nil {
				return err
			}
			return tx.CreateStepUpOutbox(ctx, outbox)
		}); err != nil {
			s.Log.Warn("step-up enqueue failed", "user_id", ac.User.ID, "error", err.Error())
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusServiceUnavailable, "TELEGRAM_DELIVERY_FAILED", "Could not queue Telegram confirmation"))
			return
		}
	} else {
		if err := s.DB().CreateStepUpChallenge(ctx, ch); err != nil {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
			return
		}
		msgID, sendErr := s.Notifier.SendStepUpCode(ctx, tgID, code, ttl, summary, challengeID)
		if sendErr != nil {
			_, _ = s.DB().FailStepUpChallenge(ctx, challengeID, "delivery_failed", now)
			s.Log.Warn("step-up delivery failed", "user_id", ac.User.ID, "error", sendErr.Error())
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusServiceUnavailable, "TELEGRAM_DELIVERY_FAILED", "Could not deliver Telegram confirmation"))
			return
		}
		if err := s.DB().UpdateStepUpMessage(ctx, challengeID, strconv.FormatInt(tgID, 10), strconv.FormatInt(msgID, 10)); err != nil {
			s.Log.Warn("step-up message id store failed", "challenge_id", challengeID)
		}
	}
	s.Audit(ctx, r, ac, "auth.step_up_request", "step_up_challenge", challengeID, "", "success", shared.AuditMeta{"method": "telegram", "delivery": delivery})
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusCreated, map[string]any{
		"challenge_id":         challengeID,
		"expires_at":           shared.FmtTS(ch.ExpiresAt),
		"resend_after_seconds": StepUpResendAfterSeconds,
		"bot_username":         strings.TrimPrefix(strings.TrimSpace(s.Cfg.TelegramBot.Username), "@"),
		"delivery":             delivery,
	})
}

func (s *Service) loadOwnedStepUpChallenge(w http.ResponseWriter, r *http.Request, ac *shared.AuthContext, challengeID string) (*store.StepUpChallenge, bool) {
	ch, err := s.DB().GetStepUpChallenge(r.Context(), challengeID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			httpapi.WriteError(w, r, httpapi.ErrNotFound("NOT_FOUND"))
			return nil, false
		}
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return nil, false
	}
	if ch.UserID != ac.User.ID || ch.SessionID != ac.Session.ID {
		httpapi.WriteError(w, r, httpapi.ErrNotFound("NOT_FOUND"))
		return nil, false
	}
	return ch, true
}

func (s *Service) handleStepUpOtpStatus(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.RequireActive(w, r, ac) {
		return
	}
	ch, ok := s.loadOwnedStepUpChallenge(w, r, ac, r.PathValue("challenge_id"))
	if !ok {
		return
	}
	now := s.Now()
	if ch.Status == "pending" && !ch.ExpiresAt.After(now) {
		_ = s.ExpireStepUpChallenges(r.Context(), now)
		ch, ok = s.loadOwnedStepUpChallenge(w, r, ac, ch.ID)
		if !ok {
			return
		}
	}
	resp := map[string]any{
		"challenge_id": ch.ID,
		"status":       ch.Status,
		"expires_at":   shared.FmtTS(ch.ExpiresAt),
	}
	if ch.FailureReason != "" {
		resp["failure_reason"] = ch.FailureReason
	}
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, resp)
}

func (s *Service) handleStepUpOtpCancel(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.RequireActive(w, r, ac) {
		return
	}
	ch, ok := s.loadOwnedStepUpChallenge(w, r, ac, r.PathValue("challenge_id"))
	if !ok {
		return
	}
	now := s.Now()
	if ch.Status == "pending" || ch.Status == "confirmed" {
		cancelled, err := s.DB().CancelStepUpChallenge(r.Context(), ch.ID, "cancelled", now)
		if err != nil {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
			return
		}
		if cancelled {
			s.NotifyStepUpFailure(r.Context(), ch, now)
			s.Audit(r.Context(), r, ac, "auth.step_up_cancel", "step_up_challenge", ch.ID, "", "success", nil)
		}
	}
	httpapi.SetNoStore(w)
	w.WriteHeader(http.StatusNoContent)
}

// --- Bot API: доставка подтверждений и управление сообщениями ---
