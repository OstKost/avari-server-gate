package auth

import (
	"net/http"

	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/httpapi"
)

// handleMarkMyVisit фиксирует первый вход пользователя в веб-кабинет или TMA.
// Повторные вызовы идемпотентны и не создают новых уведомлений; администраторы
// не уведомляются о собственных входах.
func (s *Service) handleMarkMyVisit(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.RequireActive(w, r, ac) {
		return
	}
	var req struct {
		Surface string `json:"surface"`
	}
	if _, e := httpapi.DecodeJSONBody(r, &req, false); e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	if req.Surface != "cabinet" && req.Surface != "tma" {
		httpapi.WriteError(w, r, httpapi.BadRequest("surface must be cabinet or tma"))
		return
	}
	ctx := r.Context()
	now := s.Now()
	first, err := s.DB().MarkUserFirstVisit(ctx, ac.User.ID, req.Surface, now)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if first {
		s.Audit(ctx, r, ac, "user.first_visit", "user", ac.User.ID, "", "success", shared.AuditMeta{"surface": req.Surface})
		if ac.User.Role != "admin" {
			kind := shared.AdminNotifCabinetFirstVisit
			if req.Surface == "tma" {
				kind = shared.AdminNotifTMAFirstVisit
			}
			s.enqueueAdminNotification(ctx, shared.AdminNotificationInput{
				Kind:   kind,
				UserID: ac.User.ID,
				Login:  ac.User.Login,
				Payload: map[string]any{
					"surface":           req.Surface,
					"telegram_user_id":  shared.StrPtrVal(ac.User.TelegramUserID),
					"telegram_username": shared.StrPtrVal(ac.User.TelegramUsername),
				},
				TTL: shared.DefaultAdminNotificationLifetime,
			})
		}
	}
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{
		"surface":     req.Surface,
		"first_visit": first,
	})
}
