package app

import (
	"context"
	"net/http"
	"time"

	"avari-control-plane/internal/store"
)

const quarter = 15 * time.Minute

func (a *App) RunAvailabilityLoop(ctx context.Context) {
	for {
		next := time.Now().Truncate(quarter).Add(quarter)
		timer := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
			if err := a.recordAvailability(ctx, time.Now().Truncate(quarter).Unix()); err != nil {
				a.Log.Error("availability snapshot failed", "error", err)
			}
		}
	}
}

func (a *App) recordAvailability(ctx context.Context, slot int64) error {
	return a.Store.WithTx(ctx, func(tx store.Store) error {
		nodes, err := tx.ListNodes(ctx)
		if err != nil {
			return err
		}
		diagnostics, err := tx.ListNodeDiagnostics(ctx)
		if err != nil {
			return err
		}
		byID := map[string]*store.NodeDiagnostic{}
		for i := range diagnostics {
			byID[diagnostics[i].NodeID] = &diagnostics[i]
		}
		for _, audience := range []string{"user", "exclusive", "admin"} {
			p := store.AvailabilityPoint{Slot: slot}
			for _, n := range nodes {
				if !n.Enabled || (n.AdminOnly && audience != "admin") || (n.BillingExclusive && audience == "user") {
					continue
				}
				switch effectiveHealthFor(n, byID[n.ID]) {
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

func (a *App) handleAvailabilityHistory(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok || !a.requireActive(w, r, ac) {
		return
	}
	audience := "user"
	if ac.User.Role == "admin" {
		audience = "admin"
	} else if ac.User.BillingRole == "exclusive" {
		audience = "exclusive"
	}
	days := int64(1)
	switch r.URL.Query().Get("days") {
	case "", "1":
	case "7":
		days = 7
	case "30":
		days = 30
	default:
		a.writeError(w, r, errf(400, "INVALID_ARGUMENT", "days must be 1, 7 or 30"))
		return
	}
	slot := a.now().Truncate(quarter).Unix()
	items, err := a.Store.AvailabilityHistory(r.Context(), audience, slot-days*86400)
	if err != nil {
		a.writeError(w, r, errf(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"slot": slot, "items": items})
}
