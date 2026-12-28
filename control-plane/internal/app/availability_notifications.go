package app

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"avari-control-plane/internal/store"
)

const (
	defaultAvailabilityNotificationTTL   = 24 * time.Hour
	availabilityFeedbackWindow           = 30 * 24 * time.Hour
	availabilityFeedbackKindUnavailable  = adminNotifNodeUnavailable
	availabilityFeedbackKindRecovered    = adminNotifNodeRecovered
	availabilityFeedbackVoteWorks        = "works"
	availabilityFeedbackVoteNotWorks     = "not_works"
	availabilityNotificationClaimLease   = time.Minute
	defaultAvailabilityNotificationTries = 5
)

var availabilityCallbackIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

func availabilityUserReason(blockType string) string {
	switch strings.ToLower(strings.TrimSpace(blockType)) {
	case "ip":
		return "Похоже на сетевую блокировку"
	case "dpi", "tspu":
		return "Возможны ограничения со стороны сети или провайдера"
	case "service":
		return "Технический сбой на сервере"
	default:
		return ""
	}
}

func availabilityRecipientCanSeeNode(node store.Node, r store.AvailabilityRecipient) bool {
	if node.AdminOnly && r.Role != "admin" {
		return false
	}
	if node.BillingExclusive && r.Role != "admin" && r.BillingRole != "exclusive" {
		return false
	}
	return true
}

// availabilityAffectedCounts сопоставляет событие узла с профилями
// пользователей. Для direct учитывается сам узел, для cascade — entry-узел
// профиля и активный Exit соответствующего протокола.
func (a *App) availabilityAffectedCounts(ctx context.Context, node store.Node, recipients []store.AvailabilityRecipient) map[string]int {
	counts := map[string]int{}
	if len(recipients) == 0 {
		return counts
	}
	profiles, err := a.Store.ListNotificationProfiles(ctx)
	if err != nil {
		a.Log.Warn("availability notification profiles read failed", "node_id", node.ID, "error", err.Error())
		return counts
	}
	states, err := a.Store.ListCascadeStates(ctx)
	if err != nil {
		a.Log.Warn("availability notification cascade state read failed", "node_id", node.ID, "error", err.Error())
	}
	activeExit := map[string]string{}
	for i := range states {
		if states[i].ActiveExitNodeID != nil {
			activeExit[states[i].Protocol] = *states[i].ActiveExitNodeID
		}
	}
	recipientSet := make(map[string]bool, len(recipients))
	for i := range recipients {
		recipientSet[recipients[i].UserID] = true
	}
	for i := range profiles {
		p := profiles[i]
		if !recipientSet[p.UserID] {
			continue
		}
		affected := p.NodeID == node.ID
		if !affected && p.Route == "cascade" && activeExit[p.Protocol] == node.ID {
			affected = true
		}
		if affected {
			counts[p.UserID]++
		}
	}
	return counts
}

func (a *App) enqueueUserAvailabilityItems(
	ctx context.Context,
	event *store.AvailabilityEvent,
	node store.Node,
	kind string,
	now time.Time,
	recipients []store.AvailabilityRecipient,
	affected map[string]int,
	statsWorks, statsNotWorks int,
) int {
	payload := map[string]any{
		"display_name":    node.DisplayName,
		"country":         node.Country,
		"stats_works":     statsWorks,
		"stats_not_works": statsNotWorks,
	}
	if kind == availabilityFeedbackKindUnavailable {
		if reason := availabilityUserReason(event.BlockType); reason != "" {
			payload["reason"] = reason
		}
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		a.Log.Warn("availability notification payload encode failed", "node_id", node.ID)
		return 0
	}
	enqueued := 0
	for i := range recipients {
		r := recipients[i]
		if !availabilityRecipientCanSeeNode(node, r) {
			continue
		}
		count := affected[r.UserID]
		if count < 0 {
			count = 0
		}
		_, err := strconv.ParseInt(strings.TrimSpace(r.TelegramUserID), 10, 64)
		if err != nil {
			continue
		}
		item := &store.TelegramUserNotification{
			ID:                  newID(),
			EventID:             event.ID,
			UserID:              r.UserID,
			RecipientTelegramID: strings.TrimSpace(r.TelegramUserID),
			Kind:                kind,
			AffectedProfiles:    count,
			PayloadJSON:         string(raw),
			Status:              "pending",
			CreatedAt:           now,
			ExpiresAt:           now.Add(defaultAvailabilityNotificationTTL),
		}
		if err := a.Store.CreateTelegramUserNotification(ctx, item); err != nil {
			a.Log.Warn("availability notification enqueue failed", "kind", kind, "user_id", r.UserID, "error", err.Error())
			continue
		}
		enqueued++
	}
	return enqueued
}

// enqueueUserAvailabilityOutage создаёт эпизод события и ставит в очередь
// уведомления всем active-пользователям с привязанным Telegram. Если нет ни
// администраторов, ни получателей, событие не создаётся.
func (a *App) enqueueUserAvailabilityOutage(ctx context.Context, node store.Node, diag *store.NodeDiagnostic, now time.Time) (*store.AvailabilityEvent, int) {
	recipients, err := a.Store.ListAvailabilityNotificationRecipients(ctx)
	if err != nil {
		a.Log.Warn("availability notification recipients read failed", "node_id", node.ID, "error", err.Error())
		recipients = nil
	}
	if len(a.Cfg.TelegramBot.AllowedUserIDs) == 0 && len(recipients) == 0 {
		return nil, 0
	}
	event := &store.AvailabilityEvent{
		ID:          newID(),
		NodeID:      node.ID,
		NodeSlug:    node.Slug,
		DisplayName: node.DisplayName,
		Country:     node.Country,
		BlockType:   diag.BlockType,
		Status:      "open",
		StartedAt:   now,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := a.Store.CreateAvailabilityEvent(ctx, event); err != nil {
		a.Log.Warn("availability event create failed", "node_id", node.ID, "error", err.Error())
		return nil, 0
	}
	affected := a.availabilityAffectedCounts(ctx, node, recipients)
	works, notWorks, err := a.Store.AvailabilityFeedbackCountsForNodeSince(ctx, node.ID, now.Add(-availabilityFeedbackWindow))
	if err != nil {
		a.Log.Warn("availability feedback stats read failed", "node_id", node.ID, "error", err.Error())
	}
	enqueued := a.enqueueUserAvailabilityItems(ctx, event, node, availabilityFeedbackKindUnavailable, now, recipients, affected, works, notWorks)
	return event, enqueued
}

func (a *App) enqueueUserAvailabilityRecovery(ctx context.Context, node store.Node, now time.Time) (*store.AvailabilityEvent, int) {
	event, err := a.Store.GetOpenAvailabilityEvent(ctx, node.ID)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			a.Log.Warn("availability open event read failed", "node_id", node.ID, "error", err.Error())
		}
		return nil, 0
	}
	if _, err := a.Store.MarkAvailabilityEventRecovered(ctx, event.ID, now); err != nil {
		a.Log.Warn("availability event recover failed", "event_id", event.ID, "error", err.Error())
	}
	event.Status = "recovered"
	event.RecoveredAt = &now
	recipients, err := a.Store.ListAvailabilityNotificationRecipients(ctx)
	if err != nil {
		a.Log.Warn("availability notification recipients read failed", "node_id", node.ID, "error", err.Error())
		recipients = nil
	}
	affected := a.availabilityAffectedCounts(ctx, node, recipients)
	works, notWorks, err := a.Store.AvailabilityFeedbackCounts(ctx, event.ID, availabilityFeedbackKindUnavailable)
	if err != nil {
		a.Log.Warn("availability feedback stats read failed", "event_id", event.ID, "error", err.Error())
	}
	enqueued := a.enqueueUserAvailabilityItems(ctx, event, node, availabilityFeedbackKindRecovered, now, recipients, affected, works, notWorks)
	return event, enqueued
}

func (a *App) requireBotAvailabilityService(w http.ResponseWriter, r *http.Request) bool {
	if !a.authenticateBotAPIKey(w, r) {
		return false
	}
	if ok, retry := a.allowRate("bot:availability", 20000, time.Minute); !ok {
		a.writeError(w, r, rateError(retry))
		return false
	}
	return true
}

func (a *App) handleBotAvailabilityNotificationClaim(w http.ResponseWriter, r *http.Request) {
	if !a.requireBotAvailabilityService(w, r) {
		return
	}
	ctx := r.Context()
	now := a.now()
	item, err := a.Store.ClaimTelegramUserNotification(ctx, now, availabilityNotificationClaimLease)
	if errors.Is(err, store.ErrNotFound) {
		setNoStore(w)
		writeJSON(w, http.StatusOK, map[string]any{"item": nil})
		return
	}
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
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
	setNoStore(w)
	writeJSON(w, http.StatusOK, map[string]any{"item": map[string]any{
		"id":                item.ID,
		"event_id":          item.EventID,
		"telegram_user_id":  item.RecipientTelegramID,
		"kind":              item.Kind,
		"affected_profiles": item.AffectedProfiles,
		"payload":           payload,
		"expires_at":        fmtTS(item.ExpiresAt),
		"ttl_seconds":       ttlSeconds,
	}})
}

func (a *App) handleBotAvailabilityNotificationSent(w http.ResponseWriter, r *http.Request) {
	if !a.requireBotAvailabilityService(w, r) {
		return
	}
	ok, err := a.Store.AckTelegramUserNotification(r.Context(), r.PathValue("notification_id"), a.now())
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

func (a *App) handleBotAvailabilityNotificationFailed(w http.ResponseWriter, r *http.Request) {
	if !a.requireBotAvailabilityService(w, r) {
		return
	}
	ok, err := a.Store.FailTelegramUserNotification(r.Context(), r.PathValue("notification_id"), a.now(), defaultAvailabilityNotificationTries)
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

func (a *App) handleBotAvailabilityFeedback(w http.ResponseWriter, r *http.Request) {
	caller, ok := a.authenticateBotRequest(w, r)
	if !ok {
		return
	}
	if ok, retry := a.allowRate("bot:availfb:"+strconv.FormatInt(caller.TelegramUserID, 10), 60, time.Minute); !ok {
		a.writeError(w, r, rateError(retry))
		return
	}
	var req struct {
		EventID string `json:"event_id"`
		Kind    string `json:"kind"`
		Vote    string `json:"vote"`
	}
	if _, e := decodeJSONBody(r, &req, false); e != nil {
		a.writeError(w, r, e)
		return
	}
	req.EventID = strings.TrimSpace(req.EventID)
	req.Kind = strings.TrimSpace(req.Kind)
	req.Vote = strings.TrimSpace(req.Vote)
	if !availabilityCallbackIDRe.MatchString(req.EventID) ||
		(req.Kind != availabilityFeedbackKindUnavailable && req.Kind != availabilityFeedbackKindRecovered) ||
		(req.Vote != availabilityFeedbackVoteWorks && req.Vote != availabilityFeedbackVoteNotWorks) {
		a.writeError(w, r, badRequest("invalid availability feedback"))
		return
	}
	ctx := r.Context()
	now := a.now()
	user, err := a.Store.GetUserByTelegramID(ctx, strconv.FormatInt(caller.TelegramUserID, 10))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			a.writeError(w, r, errf(http.StatusForbidden, "FEEDBACK_NOT_ALLOWED", "Feedback is not allowed for this notification"))
			return
		}
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if user.Status != "active" {
		a.writeError(w, r, errf(http.StatusForbidden, "FEEDBACK_NOT_ALLOWED", "Feedback is not allowed for this notification"))
		return
	}
	notif, err := a.Store.GetTelegramUserNotificationForFeedback(ctx, req.EventID, req.Kind, user.ID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			a.writeError(w, r, errf(http.StatusForbidden, "FEEDBACK_NOT_ALLOWED", "Feedback is not allowed for this notification"))
			return
		}
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if notif.AffectedProfiles <= 0 {
		a.writeError(w, r, errf(http.StatusForbidden, "FEEDBACK_NOT_ALLOWED", "Feedback is not allowed for this notification"))
		return
	}
	if err := a.Store.UpsertAvailabilityFeedback(ctx, req.EventID, user.ID, req.Kind, req.Vote, now); err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	works, notWorks, err := a.Store.AvailabilityFeedbackCounts(ctx, req.EventID, req.Kind)
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	setNoStore(w)
	writeJSON(w, http.StatusOK, map[string]any{
		"recorded":  true,
		"works":     works,
		"not_works": notWorks,
	})
}

func (a *App) handleGetMyAvailabilityNotifications(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok || !a.requireActive(w, r, ac) {
		return
	}
	enabled, err := a.Store.GetAvailabilityNotificationsEnabled(r.Context(), ac.User.ID)
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	setNoStore(w)
	writeJSON(w, http.StatusOK, map[string]any{"enabled": enabled})
}

func (a *App) handleUpdateMyAvailabilityNotifications(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok || !a.requireActive(w, r, ac) {
		return
	}
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	if _, e := decodeJSONBody(r, &req, false); e != nil {
		a.writeError(w, r, e)
		return
	}
	if req.Enabled == nil {
		a.writeError(w, r, badRequest("enabled is required"))
		return
	}
	now := a.now()
	if err := a.Store.SetAvailabilityNotificationsEnabled(r.Context(), ac.User.ID, *req.Enabled, now); err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	a.audit(r.Context(), r, ac, "availability_notifications.updated", "user", ac.User.ID, "", "success", auditMeta{"enabled": *req.Enabled})
	setNoStore(w)
	writeJSON(w, http.StatusOK, map[string]any{"enabled": *req.Enabled})
}
