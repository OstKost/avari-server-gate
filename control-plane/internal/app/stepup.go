package app

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"avari-control-plane/internal/cpsec"
	"avari-control-plane/internal/store"
)

const (
	stepUpCodeDigits         = 6
	stepUpMaxAttempts        = 5
	stepUpResendAfterSeconds = 30
	telegramStepUpAADPrefix  = "telegram_step_up:"
	stepUpSummaryMaxRunes    = 200
	stepUpOtpRequestsPerMin  = 5
	stepUpBotMessagesRate    = 240
	stepUpBotConfirmRate     = 60
)

var stepUpSensitiveMCPTools = map[string]bool{
	"prepare_rotate_profile": true,
	"prepare_revoke_profile": true,
	"prepare_export_profile": true,
}

func (a *App) stepUpCodeHash(challengeID, code string) string {
	mac := hmac.New(sha256.New, a.Cfg.JWTKey)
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

func (a *App) telegramStepUpConfigured() bool {
	if strings.TrimSpace(a.Cfg.TelegramBotToken) == "" {
		return false
	}
	if a.Cfg.TelegramBot.Delivery == "poll" && a.Cipher == nil {
		return false
	}
	return true
}

func (a *App) notifyStepUpFailure(ctx context.Context, ch *store.StepUpChallenge, now time.Time) {
	if ch == nil || (ch.MessageChatID == "" || ch.MessageID == "") {
		if ch != nil && a.Cfg.TelegramBot.Delivery == "poll" {
			_ = a.Store.DeleteStepUpOutboxByChallenge(ctx, ch.ID)
		}
		return
	}
	if a.Cfg.TelegramBot.Delivery == "poll" {
		_ = a.Store.DeleteStepUpOutboxByChallenge(ctx, ch.ID)
		a.enqueueTelegramMessageAction(ctx, ch.MessageChatID, ch.MessageID, "fail", now)
		return
	}
	chatID, err1 := parseTelegramID(ch.MessageChatID)
	msgID, err2 := strconv.ParseInt(strings.TrimSpace(ch.MessageID), 10, 64)
	if err1 != nil || err2 != nil || msgID <= 0 {
		return
	}
	if err := a.Notifier.EditMessageFailure(ctx, chatID, msgID); err != nil {
		a.Log.Warn("step-up failure message update failed", "challenge_id", ch.ID)
	}
}

func (a *App) notifyStepUpSuccess(ctx context.Context, ch *store.StepUpChallenge, now time.Time) {
	if ch == nil || ch.MessageChatID == "" || ch.MessageID == "" {
		if ch != nil && a.Cfg.TelegramBot.Delivery == "poll" {
			_ = a.Store.DeleteStepUpOutboxByChallenge(ctx, ch.ID)
		}
		return
	}
	if a.Cfg.TelegramBot.Delivery == "poll" {
		a.enqueueTelegramMessageAction(ctx, ch.MessageChatID, ch.MessageID, "delete", now)
		return
	}
	chatID, err1 := parseTelegramID(ch.MessageChatID)
	msgID, err2 := strconv.ParseInt(strings.TrimSpace(ch.MessageID), 10, 64)
	if err1 != nil || err2 != nil || msgID <= 0 {
		return
	}
	if err := a.Notifier.DeleteMessage(ctx, chatID, msgID); err != nil {
		if ferr := a.Notifier.EditMessageConfirmed(ctx, chatID, msgID); ferr != nil {
			a.Log.Warn("step-up confirmation message cleanup failed", "challenge_id", ch.ID)
		}
	}
}

func (a *App) enqueueTelegramMessageAction(ctx context.Context, chatID, messageID, action string, now time.Time) {
	if strings.TrimSpace(chatID) == "" || strings.TrimSpace(messageID) == "" {
		return
	}
	item := &store.TelegramMessageAction{
		ID:        newID(),
		ChatID:    chatID,
		MessageID: messageID,
		Action:    action,
		Status:    "pending",
		CreatedAt: now,
	}
	if err := a.Store.CreateTelegramMessageAction(ctx, item); err != nil {
		a.Log.Warn("telegram message action enqueue failed", "action", action, "error", err.Error())
	}
}

func (a *App) expireStepUpChallenges(ctx context.Context, now time.Time) error {
	expired, err := a.Store.ExpireStepUpChallenges(ctx, now)
	if err != nil {
		return err
	}
	for i := range expired {
		a.notifyStepUpFailure(ctx, &expired[i], now)
	}
	return nil
}

// ExpireStepUpOnce выполняет один проход очистки просроченных подтверждений.
func (a *App) ExpireStepUpOnce(ctx context.Context) error {
	return a.expireStepUpChallenges(ctx, a.now())
}

// RunStepUpLoop обновляет сообщения бота у просроченных подтверждений.
func (a *App) RunStepUpLoop(ctx context.Context) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := a.expireStepUpChallenges(ctx, a.now()); err != nil {
				a.Log.Error("step-up cleanup failed", "error", err.Error())
			}
		}
	}
}

func (a *App) handleStepUpOtpRequest(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireActive(w, r, ac) {
		return
	}
	if ac.User.TelegramUserID == nil || strings.TrimSpace(*ac.User.TelegramUserID) == "" {
		a.writeError(w, r, errf(http.StatusConflict, "TELEGRAM_NOT_LINKED", "Telegram account is not linked"))
		return
	}
	if !a.telegramStepUpConfigured() {
		a.writeError(w, r, errf(http.StatusServiceUnavailable, "TELEGRAM_DELIVERY_FAILED", "Telegram confirmation is not configured"))
		return
	}
	if ok, retry := a.allowRate("stepup:otp:user:"+ac.User.ID, stepUpOtpRequestsPerMin, time.Minute); !ok {
		a.writeError(w, r, rateError(retry))
		return
	}
	var req struct {
		Summary string `json:"summary"`
	}
	if _, e := decodeJSONBody(r, &req, true); e != nil {
		a.writeError(w, r, e)
		return
	}
	summary := sanitizeStepUpSummary(req.Summary)
	if summary == "" {
		summary = "Подтверждение действия в Avari Keys"
	}
	tgID, err := parseTelegramID(*ac.User.TelegramUserID)
	if err != nil {
		a.writeError(w, r, errf(http.StatusConflict, "TELEGRAM_NOT_LINKED", "Telegram account is not linked"))
		return
	}
	code, err := cpsec.RandomDigits(stepUpCodeDigits)
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	ctx := r.Context()
	now := a.now()
	challengeID := newID()
	ttl := a.Cfg.StepUpOTPTTL()
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	// Новая заявка отменяет предыдущую ожидающую заявку этой сессии.
	old, err := a.Store.ListPendingStepUpChallenges(ctx, ac.User.ID, ac.Session.ID)
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	for i := range old {
		cancelled, cerr := a.Store.CancelStepUpChallenge(ctx, old[i].ID, "superseded", now)
		if cerr != nil {
			a.Log.Warn("step-up supersede failed", "challenge_id", old[i].ID)
			continue
		}
		if cancelled {
			a.notifyStepUpFailure(ctx, &old[i], now)
		}
	}
	ch := &store.StepUpChallenge{
		ID:             challengeID,
		UserID:         ac.User.ID,
		SessionID:      ac.Session.ID,
		TelegramUserID: strconv.FormatInt(tgID, 10),
		Summary:        summary,
		CodeHash:       a.stepUpCodeHash(challengeID, code),
		Status:         "pending",
		CreatedAt:      now,
		ExpiresAt:      now.Add(ttl),
	}
	delivery := a.Cfg.TelegramBot.Delivery
	if delivery == "" {
		delivery = "direct"
	}
	if delivery == "poll" {
		var ciphertext []byte
		ciphertext, err = a.Cipher.EncryptData(telegramStepUpAADPrefix+challengeID, []byte(code))
		if err != nil {
			a.writeError(w, r, errf(http.StatusServiceUnavailable, "TELEGRAM_DELIVERY_FAILED", "Telegram confirmation is not available"))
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
		if err := a.Store.WithTx(ctx, func(tx store.Store) error {
			if err := tx.CreateStepUpChallenge(ctx, ch); err != nil {
				return err
			}
			return tx.CreateStepUpOutbox(ctx, outbox)
		}); err != nil {
			a.Log.Warn("step-up enqueue failed", "user_id", ac.User.ID, "error", err.Error())
			a.writeError(w, r, errf(http.StatusServiceUnavailable, "TELEGRAM_DELIVERY_FAILED", "Could not queue Telegram confirmation"))
			return
		}
	} else {
		if err := a.Store.CreateStepUpChallenge(ctx, ch); err != nil {
			a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
			return
		}
		msgID, sendErr := a.Notifier.SendStepUpCode(ctx, tgID, code, ttl, summary, challengeID)
		if sendErr != nil {
			_, _ = a.Store.FailStepUpChallenge(ctx, challengeID, "delivery_failed", now)
			a.Log.Warn("step-up delivery failed", "user_id", ac.User.ID, "error", sendErr.Error())
			a.writeError(w, r, errf(http.StatusServiceUnavailable, "TELEGRAM_DELIVERY_FAILED", "Could not deliver Telegram confirmation"))
			return
		}
		if err := a.Store.UpdateStepUpMessage(ctx, challengeID, strconv.FormatInt(tgID, 10), strconv.FormatInt(msgID, 10)); err != nil {
			a.Log.Warn("step-up message id store failed", "challenge_id", challengeID)
		}
	}
	a.audit(ctx, r, ac, "auth.step_up_request", "step_up_challenge", challengeID, "", "success", auditMeta{"method": "telegram", "delivery": delivery})
	setNoStore(w)
	writeJSON(w, http.StatusCreated, map[string]any{
		"challenge_id":         challengeID,
		"expires_at":           fmtTS(ch.ExpiresAt),
		"resend_after_seconds": stepUpResendAfterSeconds,
		"bot_username":         strings.TrimPrefix(strings.TrimSpace(a.Cfg.TelegramBot.Username), "@"),
		"delivery":             delivery,
	})
}

func (a *App) loadOwnedStepUpChallenge(w http.ResponseWriter, r *http.Request, ac *authContext, challengeID string) (*store.StepUpChallenge, bool) {
	ch, err := a.Store.GetStepUpChallenge(r.Context(), challengeID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			a.writeError(w, r, errNotFound("NOT_FOUND"))
			return nil, false
		}
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return nil, false
	}
	if ch.UserID != ac.User.ID || ch.SessionID != ac.Session.ID {
		a.writeError(w, r, errNotFound("NOT_FOUND"))
		return nil, false
	}
	return ch, true
}

func (a *App) handleStepUpOtpStatus(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireActive(w, r, ac) {
		return
	}
	ch, ok := a.loadOwnedStepUpChallenge(w, r, ac, r.PathValue("challenge_id"))
	if !ok {
		return
	}
	now := a.now()
	if ch.Status == "pending" && !ch.ExpiresAt.After(now) {
		_ = a.expireStepUpChallenges(r.Context(), now)
		ch, ok = a.loadOwnedStepUpChallenge(w, r, ac, ch.ID)
		if !ok {
			return
		}
	}
	resp := map[string]any{
		"challenge_id": ch.ID,
		"status":       ch.Status,
		"expires_at":   fmtTS(ch.ExpiresAt),
	}
	if ch.FailureReason != "" {
		resp["failure_reason"] = ch.FailureReason
	}
	setNoStore(w)
	writeJSON(w, http.StatusOK, resp)
}

func (a *App) handleStepUpOtpCancel(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireActive(w, r, ac) {
		return
	}
	ch, ok := a.loadOwnedStepUpChallenge(w, r, ac, r.PathValue("challenge_id"))
	if !ok {
		return
	}
	now := a.now()
	if ch.Status == "pending" || ch.Status == "confirmed" {
		cancelled, err := a.Store.CancelStepUpChallenge(r.Context(), ch.ID, "cancelled", now)
		if err != nil {
			a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
			return
		}
		if cancelled {
			a.notifyStepUpFailure(r.Context(), ch, now)
			a.audit(r.Context(), r, ac, "auth.step_up_cancel", "step_up_challenge", ch.ID, "", "success", nil)
		}
	}
	setNoStore(w)
	w.WriteHeader(http.StatusNoContent)
}

// --- Bot API: доставка подтверждений и управление сообщениями ---

func (a *App) requireBotStepUp(w http.ResponseWriter, r *http.Request, bucket string, limit int) bool {
	if !a.authenticateBotAPIKey(w, r) {
		return false
	}
	if ok, retry := a.allowRate("bot:stepup:"+bucket, limit, time.Minute); !ok {
		a.writeError(w, r, rateError(retry))
		return false
	}
	return true
}

func (a *App) handleBotStepUpClaim(w http.ResponseWriter, r *http.Request) {
	if !a.requireBotStepUp(w, r, "claim", stepUpBotMessagesRate) {
		return
	}
	if a.Cipher == nil {
		a.writeError(w, r, errf(http.StatusServiceUnavailable, "TELEGRAM_DELIVERY_FAILED", "Step-up outbox is not configured"))
		return
	}
	ctx := r.Context()
	now := a.now()
	item, err := a.Store.ClaimStepUpOutbox(ctx, now, time.Minute)
	if errors.Is(err, store.ErrNotFound) {
		setNoStore(w)
		writeJSON(w, http.StatusOK, map[string]any{"item": nil})
		return
	}
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	plain, err := a.Cipher.DecryptData(telegramStepUpAADPrefix+item.ChallengeID, item.CodeCiphertext)
	if err != nil {
		a.Log.Warn("step-up outbox decrypt failed", "challenge_id", item.ChallengeID)
		_, _, _ = a.Store.FailStepUpOutbox(ctx, item.ID, now, 1)
		_, _ = a.Store.FailStepUpChallenge(ctx, item.ChallengeID, "delivery_failed", now)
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
			"id":               item.ChallengeID,
			"challenge_id":     item.ChallengeID,
			"telegram_user_id": item.TelegramUserID,
			"summary":          item.Summary,
			"code":             string(plain),
			"expires_at":       fmtTS(item.ExpiresAt),
			"ttl_seconds":      ttlSeconds,
		},
	})
}

func (a *App) handleBotStepUpSent(w http.ResponseWriter, r *http.Request) {
	if !a.requireBotStepUp(w, r, "ack", stepUpBotMessagesRate) {
		return
	}
	id := r.PathValue("notification_id")
	var req struct {
		MessageID int64 `json:"message_id"`
	}
	if _, e := decodeJSONBody(r, &req, false); e != nil {
		a.writeError(w, r, e)
		return
	}
	if req.MessageID <= 0 {
		a.writeError(w, r, badRequest("message_id is required"))
		return
	}
	ctx := r.Context()
	now := a.now()
	ok, err := a.Store.AckStepUpOutbox(ctx, id, strconv.FormatInt(req.MessageID, 10), now)
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if !ok {
		a.writeError(w, r, errNotFound("NOT_FOUND"))
		return
	}
	if ch, err := a.Store.GetStepUpChallenge(ctx, id); err == nil {
		_ = a.Store.UpdateStepUpMessage(ctx, ch.ID, ch.TelegramUserID, strconv.FormatInt(req.MessageID, 10))
		if ch.Status != "pending" && ch.Status != "confirmed" && ch.Status != "consumed" {
			ch.MessageChatID = ch.TelegramUserID
			ch.MessageID = strconv.FormatInt(req.MessageID, 10)
			a.notifyStepUpFailure(ctx, ch, now)
		}
	}
	setNoStore(w)
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) handleBotStepUpFailed(w http.ResponseWriter, r *http.Request) {
	if !a.requireBotStepUp(w, r, "ack", stepUpBotMessagesRate) {
		return
	}
	id := r.PathValue("notification_id")
	ctx := r.Context()
	now := a.now()
	final, ok, err := a.Store.FailStepUpOutbox(ctx, id, now, stepUpMaxAttempts)
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if !ok {
		a.writeError(w, r, errNotFound("NOT_FOUND"))
		return
	}
	if final {
		_, _ = a.Store.FailStepUpChallenge(ctx, id, "delivery_failed", now)
	}
	setNoStore(w)
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) handleBotStepUpConfirm(w http.ResponseWriter, r *http.Request) {
	caller, ok := a.authenticateBotRequest(w, r)
	if !ok {
		return
	}
	if ok, retry := a.allowRate("bot:stepup:confirm:"+strconv.FormatInt(caller.TelegramUserID, 10), stepUpBotConfirmRate, time.Minute); !ok {
		a.writeError(w, r, rateError(retry))
		return
	}
	var req struct {
		ChallengeID string `json:"challenge_id"`
	}
	if _, e := decodeJSONBody(r, &req, false); e != nil {
		a.writeError(w, r, e)
		return
	}
	req.ChallengeID = strings.TrimSpace(req.ChallengeID)
	if !botSecretTokenRe.MatchString(req.ChallengeID) {
		a.writeError(w, r, errNotFound("NOT_FOUND"))
		return
	}
	ctx := r.Context()
	now := a.now()
	ch, err := a.Store.GetStepUpChallenge(ctx, req.ChallengeID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			a.writeError(w, r, errNotFound("NOT_FOUND"))
			return
		}
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	tgID := strconv.FormatInt(caller.TelegramUserID, 10)
	if ch.TelegramUserID != tgID {
		a.writeError(w, r, errf(http.StatusForbidden, "FORBIDDEN", "Confirmation belongs to another Telegram account"))
		return
	}
	user, err := a.Store.GetUserByID(ctx, ch.UserID)
	if err != nil || user.Status != "active" || user.TelegramUserID == nil || *user.TelegramUserID != tgID {
		a.writeError(w, r, errf(http.StatusForbidden, "FORBIDDEN", "Account is not active or Telegram is not linked"))
		return
	}
	switch ch.Status {
	case "confirmed", "consumed":
		setNoStore(w)
		writeJSON(w, http.StatusOK, map[string]any{"confirmed": true, "already": ch.Status == "consumed"})
		return
	case "pending":
		if !ch.ExpiresAt.After(now) {
			_ = a.expireStepUpChallenges(ctx, now)
			a.writeError(w, r, errf(http.StatusGone, "INVALID_CODE", "Confirmation request expired"))
			return
		}
		confirmed, err := a.Store.ConfirmStepUpChallenge(ctx, ch.ID, now)
		if err != nil {
			a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
			return
		}
		if !confirmed {
			updated, gerr := a.Store.GetStepUpChallenge(ctx, ch.ID)
			if gerr == nil && (updated.Status == "confirmed" || updated.Status == "consumed") {
				setNoStore(w)
				writeJSON(w, http.StatusOK, map[string]any{"confirmed": true, "already": updated.Status == "consumed"})
				return
			}
			a.writeError(w, r, errf(http.StatusGone, "INVALID_CODE", "Confirmation request is not pending"))
			return
		}
		a.audit(ctx, r, &authContext{User: user}, "auth.step_up_telegram_confirm", "step_up_challenge", ch.ID, "", "success", auditMeta{"telegram_user_id": tgID})
		setNoStore(w)
		writeJSON(w, http.StatusOK, map[string]any{"confirmed": true, "already": false})
		return
	default:
		a.writeError(w, r, errf(http.StatusGone, "INVALID_CODE", "Confirmation request is no longer valid"))
		return
	}
}

func (a *App) handleBotMessageActionClaim(w http.ResponseWriter, r *http.Request) {
	if !a.requireBotStepUp(w, r, "actions", stepUpBotMessagesRate) {
		return
	}
	item, err := a.Store.ClaimTelegramMessageAction(r.Context(), a.now(), time.Minute)
	if errors.Is(err, store.ErrNotFound) {
		setNoStore(w)
		writeJSON(w, http.StatusOK, map[string]any{"item": nil})
		return
	}
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	setNoStore(w)
	writeJSON(w, http.StatusOK, map[string]any{
		"item": map[string]any{
			"id":         item.ID,
			"chat_id":    item.ChatID,
			"message_id": item.MessageID,
			"action":     item.Action,
		},
	})
}

func (a *App) handleBotMessageActionDone(w http.ResponseWriter, r *http.Request) {
	if !a.requireBotStepUp(w, r, "actions", stepUpBotMessagesRate) {
		return
	}
	ok, err := a.Store.AckTelegramMessageAction(r.Context(), r.PathValue("action_id"), a.now())
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if !ok {
		a.writeError(w, r, errNotFound("NOT_FOUND"))
		return
	}
	setNoStore(w)
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) handleBotMessageActionFailed(w http.ResponseWriter, r *http.Request) {
	if !a.requireBotStepUp(w, r, "actions", stepUpBotMessagesRate) {
		return
	}
	ok, err := a.Store.FailTelegramMessageAction(r.Context(), r.PathValue("action_id"), a.now(), stepUpMaxAttempts)
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if !ok {
		a.writeError(w, r, errNotFound("NOT_FOUND"))
		return
	}
	setNoStore(w)
	w.WriteHeader(http.StatusNoContent)
}
