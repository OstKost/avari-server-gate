package app

import "net/http"

const (
	adminNotifCabinetFirstVisit = "cabinet_first_visit"
	adminNotifTMAFirstVisit     = "tma_first_visit"
)

// handleMarkMyVisit фиксирует первый вход пользователя в веб-кабинет или TMA.
// Повторные вызовы идемпотентны и не создают новых уведомлений; администраторы
// не уведомляются о собственных входах.
func (a *App) handleMarkMyVisit(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireActive(w, r, ac) {
		return
	}
	var req struct {
		Surface string `json:"surface"`
	}
	if _, e := decodeJSONBody(r, &req, false); e != nil {
		a.writeError(w, r, e)
		return
	}
	if req.Surface != "cabinet" && req.Surface != "tma" {
		a.writeError(w, r, badRequest("surface must be cabinet or tma"))
		return
	}
	ctx := r.Context()
	now := a.now()
	first, err := a.Store.MarkUserFirstVisit(ctx, ac.User.ID, req.Surface, now)
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if first {
		a.audit(ctx, r, ac, "user.first_visit", "user", ac.User.ID, "", "success", auditMeta{"surface": req.Surface})
		if ac.User.Role != "admin" {
			kind := adminNotifCabinetFirstVisit
			if req.Surface == "tma" {
				kind = adminNotifTMAFirstVisit
			}
			a.enqueueAdminNotification(ctx, adminNotificationInput{
				Kind:   kind,
				UserID: ac.User.ID,
				Login:  ac.User.Login,
				Payload: map[string]any{
					"surface":           req.Surface,
					"telegram_user_id":  strPtrVal(ac.User.TelegramUserID),
					"telegram_username": strPtrVal(ac.User.TelegramUsername),
				},
				TTL: defaultAdminNotificationLifetime,
			})
		}
	}
	setNoStore(w)
	writeJSON(w, http.StatusOK, map[string]any{
		"surface":     req.Surface,
		"first_visit": first,
	})
}
