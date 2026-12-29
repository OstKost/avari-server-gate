package billing

import (
	"net/http"
	"sort"

	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
)

// handleGetMyUsage отдаёт трафик текущего пользователя за текущий период
// в разрезе профилей. Источник — агрегаты usage_daily, те же, что использует
// биллинг, поэтому итог совпадает с explanation.traffic_bytes.
func (s *Service) handleGetMyUsage(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok || !s.Guard.RequireActive(w, r, ac) {
		return
	}
	ctx := r.Context()
	now := s.Now()
	period := PeriodFor(now)
	rows, err := s.DB().UsageProfileTotalsForUser(ctx, ac.User.ID, period+"-01", DateFor(now))
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	bytesByProfile := map[string]int64{}
	for _, row := range rows {
		bytesByProfile[row.ProfileID] += row.Bytes
	}
	cursor := ""
	for {
		profiles, next, err := s.DB().ListProfiles(ctx, store.ProfileFilter{
			UserID: ac.User.ID, Cursor: cursor, Limit: 100,
		})
		if err != nil {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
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
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{
		"period":       period,
		"generated_at": shared.FmtTS(now),
		"total_bytes":  total,
		"profiles":     profiles,
	})
}
