package app

import (
	"net/http"
	"sort"

	"avari-control-plane/internal/store"
)

// handleGetMyUsage отдаёт трафик текущего пользователя за текущий период
// в разрезе профилей. Источник — агрегаты usage_daily, те же, что использует
// биллинг, поэтому итог совпадает с explanation.traffic_bytes.
func (a *App) handleGetMyUsage(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok || !a.requireActive(w, r, ac) {
		return
	}
	ctx := r.Context()
	now := a.now()
	period := billingPeriodFor(now)
	rows, err := a.Store.UsageProfileTotalsForUser(ctx, ac.User.ID, period+"-01", billingDateFor(now))
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	bytesByProfile := map[string]int64{}
	for _, row := range rows {
		bytesByProfile[row.ProfileID] += row.Bytes
	}
	cursor := ""
	for {
		profiles, next, err := a.Store.ListProfiles(ctx, store.ProfileFilter{
			UserID: ac.User.ID, Cursor: cursor, Limit: 100,
		})
		if err != nil {
			a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
			return
		}
		for i := range profiles {
			if _, seen := bytesByProfile[profiles[i].ID]; !seen {
				bytesByProfile[profiles[i].ID] = 0
			}
		}
		if next == "" {
			break
		}
		cursor = next
	}
	ids := make([]string, 0, len(bytesByProfile))
	for id := range bytesByProfile {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	profiles := make([]map[string]any, 0, len(ids))
	var total int64
	for _, id := range ids {
		bytes := bytesByProfile[id]
		total += bytes
		profiles = append(profiles, map[string]any{
			"profile_id":    id,
			"traffic_bytes": bytes,
		})
	}
	setNoStore(w)
	writeJSON(w, http.StatusOK, map[string]any{
		"period":       period,
		"generated_at": fmtTS(now),
		"total_bytes":  total,
		"profiles":     profiles,
	})
}
