package cascade

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
)

const (
	defaultAvailabilityNotificationTTL   = 24 * time.Hour
	availabilityFeedbackWindow           = shared.AvailabilityFeedbackWindow
	availabilityFeedbackKindUnavailable  = shared.AdminNotifNodeUnavailable
	availabilityFeedbackKindRecovered    = shared.AdminNotifNodeRecovered
	availabilityFeedbackVoteWorks        = "works"
	availabilityFeedbackVoteNotWorks     = "not_works"
	availabilityNotificationClaimLease   = time.Minute
	defaultAvailabilityNotificationTries = 5
)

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
	if r.Role == "admin" {
		return true
	}
	if node.AdminOnly {
		return false
	}
	for _, id := range r.AccessNodeIDs {
		if id == node.ID {
			return true
		}
	}
	return false
}

// AvailabilityAffectedCounts сопоставляет событие узла с профилями
// пользователей. Для direct учитывается сам узел, для cascade — entry-узел
// профиля и активный Exit соответствующего протокола.
func (s *Service) AvailabilityAffectedCounts(ctx context.Context, node store.Node, recipients []store.AvailabilityRecipient) map[string]int {
	counts := map[string]int{}
	if len(recipients) == 0 {
		return counts
	}
	profiles, err := s.DB().ListNotificationProfiles(ctx)
	if err != nil {
		s.Log.Warn("availability notification profiles read failed", "node_id", node.ID, "error", err.Error())
		return counts
	}
	states, err := s.DB().ListCascadeStates(ctx)
	if err != nil {
		s.Log.Warn("availability notification cascade state read failed", "node_id", node.ID, "error", err.Error())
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

func (s *Service) enqueueUserAvailabilityItems(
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
		s.Log.Warn("availability notification payload encode failed", "node_id", node.ID)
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
			ID:                  shared.NewID(),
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
		if err := s.DB().CreateTelegramUserNotification(ctx, item); err != nil {
			s.Log.Warn("availability notification enqueue failed", "kind", kind, "user_id", r.UserID, "error", err.Error())
			continue
		}
		enqueued++
	}
	return enqueued
}

// EnqueueUserAvailabilityOutage создаёт эпизод события и ставит в очередь
// уведомления всем active-пользователям с привязанным Telegram. Если нет ни
// администраторов, ни получателей, событие не создаётся.
func (s *Service) EnqueueUserAvailabilityOutage(ctx context.Context, node store.Node, diag *store.NodeDiagnostic, now time.Time) (*store.AvailabilityEvent, int) {
	recipients, err := s.DB().ListAvailabilityNotificationRecipients(ctx)
	if err != nil {
		s.Log.Warn("availability notification recipients read failed", "node_id", node.ID, "error", err.Error())
		recipients = nil
	}
	if len(s.Cfg.TelegramBot.AllowedUserIDs) == 0 && len(recipients) == 0 {
		return nil, 0
	}
	event := &store.AvailabilityEvent{
		ID:          shared.NewID(),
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
	if err := s.DB().CreateAvailabilityEvent(ctx, event); err != nil {
		s.Log.Warn("availability event create failed", "node_id", node.ID, "error", err.Error())
		return nil, 0
	}
	affected := s.AvailabilityAffectedCounts(ctx, node, recipients)
	works, notWorks, err := s.DB().AvailabilityFeedbackCountsForNodeSince(ctx, node.ID, now.Add(-shared.AvailabilityFeedbackWindow))
	if err != nil {
		s.Log.Warn("availability feedback stats read failed", "node_id", node.ID, "error", err.Error())
	}
	enqueued := s.enqueueUserAvailabilityItems(ctx, event, node, availabilityFeedbackKindUnavailable, now, recipients, affected, works, notWorks)
	return event, enqueued
}

func (s *Service) EnqueueUserAvailabilityRecovery(ctx context.Context, node store.Node, now time.Time) (*store.AvailabilityEvent, int) {
	event, err := s.DB().GetOpenAvailabilityEvent(ctx, node.ID)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			s.Log.Warn("availability open event read failed", "node_id", node.ID, "error", err.Error())
		}
		return nil, 0
	}
	if _, err := s.DB().MarkAvailabilityEventRecovered(ctx, event.ID, now); err != nil {
		s.Log.Warn("availability event recover failed", "event_id", event.ID, "error", err.Error())
	}
	event.Status = "recovered"
	event.RecoveredAt = &now
	recipients, err := s.DB().ListAvailabilityNotificationRecipients(ctx)
	if err != nil {
		s.Log.Warn("availability notification recipients read failed", "node_id", node.ID, "error", err.Error())
		recipients = nil
	}
	affected := s.AvailabilityAffectedCounts(ctx, node, recipients)
	works, notWorks, err := s.DB().AvailabilityFeedbackCounts(ctx, event.ID, availabilityFeedbackKindUnavailable)
	if err != nil {
		s.Log.Warn("availability feedback stats read failed", "event_id", event.ID, "error", err.Error())
	}
	enqueued := s.enqueueUserAvailabilityItems(ctx, event, node, availabilityFeedbackKindRecovered, now, recipients, affected, works, notWorks)
	return event, enqueued
}

func (s *Service) handleGetMyAvailabilityNotifications(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok || !s.Guard.RequireActive(w, r, ac) {
		return
	}
	enabled, err := s.DB().GetAvailabilityNotificationsEnabled(r.Context(), ac.User.ID)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"enabled": enabled})
}

func (s *Service) handleUpdateMyAvailabilityNotifications(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok || !s.Guard.RequireActive(w, r, ac) {
		return
	}
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	if _, e := httpapi.DecodeJSONBody(r, &req, false); e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	if req.Enabled == nil {
		httpapi.WriteError(w, r, httpapi.BadRequest("enabled is required"))
		return
	}
	now := s.Now()
	if err := s.DB().SetAvailabilityNotificationsEnabled(r.Context(), ac.User.ID, *req.Enabled, now); err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	s.Audit(r.Context(), r, ac, "availability_notifications.updated", "user", ac.User.ID, "", "success", shared.AuditMeta{"enabled": *req.Enabled})
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"enabled": *req.Enabled})
}
