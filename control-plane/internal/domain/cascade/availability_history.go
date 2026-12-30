package cascade

import (
	"context"
	"net/http"
	"time"

	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
)

const quarter = 15 * time.Minute

// RecordAvailability persists one availability snapshot. It is the narrow
// dependency used by the availability background worker.
func (s *Service) RecordAvailability(ctx context.Context, slot int64) error {
	return s.recordAvailability(ctx, slot)
}

func (s *Service) recordAvailability(ctx context.Context, slot int64) error {
	return s.DB().WithTx(ctx, func(tx store.Store) error {
		nodes, err := tx.ListNodes(ctx)
		if err != nil {
			return err
		}
		health := make(map[string]string, len(nodes))
		if s.Cfg.Diagnostics.HealthMatrixCutover {
			samples, err := tx.ListLatestAutoHealthMatrixSamples(ctx)
			if err != nil {
				return err
			}
			byNode := make(map[string]*store.HealthMatrixSample, len(samples))
			for i := range samples {
				byNode[samples[i].NodeID] = &samples[i]
			}
			now := s.Now()
			for _, n := range nodes {
				health[n.ID], _ = s.MatrixHealth(n, byNode[n.ID], now)
			}
		} else {
			diagnostics, err := tx.ListNodeDiagnostics(ctx)
			if err != nil {
				return err
			}
			byID := map[string]*store.NodeDiagnostic{}
			for i := range diagnostics {
				byID[diagnostics[i].NodeID] = &diagnostics[i]
			}
			for _, n := range nodes {
				health[n.ID] = shared.EffectiveHealthFor(n, byID[n.ID])
			}
		}
		for _, audience := range []string{"user", "admin"} {
			p := store.AvailabilityPoint{Slot: slot}
			for _, n := range nodes {
				if !n.Enabled || (n.AdminOnly && audience != "admin") {
					continue
				}
				switch health[n.ID] {
				case "healthy":
					p.Healthy++
				case "degraded":
					p.Degraded++
				case "unhealthy":
					p.Unhealthy++
				default:
					p.Unknown++
				}
			}
			if err := tx.SaveAvailability(ctx, audience, p); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Service) handleAvailabilityHistory(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok || !s.Guard.RequireActive(w, r, ac) {
		return
	}
	audience := "user"
	if ac.User.Role == "admin" {
		audience = "admin"
	}
	days := int64(1)
	switch r.URL.Query().Get("days") {
	case "", "1":
	case "7":
		days = 7
	case "30":
		days = 30
	default:
		httpapi.WriteError(w, r, httpapi.ErrF(400, "INVALID_ARGUMENT", "days must be 1, 7 or 30"))
		return
	}
	slot := s.Now().Truncate(quarter).Unix()
	items, err := s.DB().AvailabilityHistory(r.Context(), audience, slot-days*86400)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"slot": slot, "items": items})
}
