package app

import (
	"errors"
	"net/http"
	"time"

	"avari-control-plane/internal/store"
)

func (a *App) handleAdminGetNodeDiagnostics(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireAdmin(w, r, ac) {
		return
	}
	ctx := r.Context()
	node, err := a.Store.GetNode(ctx, r.PathValue("node_id"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			a.writeError(w, r, errNotFound("NODE_NOT_FOUND"))
			return
		}
		a.writeError(w, r, errf(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	a.writeNodeDiagnostics(w, r, node)
}

func (a *App) handleAdminRecheckNodeDiagnostics(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireAdmin(w, r, ac) {
		return
	}
	ctx := r.Context()
	nodeID := r.PathValue("node_id")
	node, err := a.Store.GetNode(ctx, nodeID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			a.writeError(w, r, errNotFound("NODE_NOT_FOUND"))
			return
		}
		a.writeError(w, r, errf(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	diag, err := a.RunNodeDiagnostics(ctx, nodeID, "manual", true)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			a.writeError(w, r, errNotFound("NODE_NOT_FOUND"))
			return
		}
		a.Log.Error("manual node diagnostics failed", "error", err.Error(), "node_id", nodeID)
		a.writeError(w, r, errf(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if fresh, gerr := a.Store.GetNode(ctx, nodeID); gerr == nil {
		node = fresh
	}
	a.audit(ctx, r, ac, "node.diagnostics_recheck", "node", nodeID, "", "success", auditMeta{
		"slug": node.Slug, "verdict": diag.Verdict, "block_type": diag.BlockType, "confidence": diag.Confidence,
	})
	a.writeNodeDiagnostics(w, r, node)
}

func (a *App) writeNodeDiagnostics(w http.ResponseWriter, r *http.Request, node *store.Node) {
	ctx := r.Context()
	diag, err := a.Store.GetNodeDiagnostic(ctx, node.ID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		a.writeError(w, r, errf(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	runs, err := a.Store.ListNodeDiagnosticRuns(ctx, node.ID, 20)
	if err != nil {
		a.writeError(w, r, errf(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	history := make([]diagnosticView, 0, len(runs))
	for _, run := range runs {
		history = append(history, a.diagnosticRunView(*node, run))
	}
	var diagView diagnosticView
	if diag == nil {
		diagView = a.diagnosticView(*node, nil)
	} else {
		diagView = a.diagnosticView(*node, diag)
	}
	works, notWorks, _ := a.Store.AvailabilityFeedbackCountsForNodeSince(ctx, node.ID, a.now().Add(-availabilityFeedbackWindow))
	writeJSON(w, http.StatusOK, map[string]any{
		"node_id":    node.ID,
		"diagnostic": diagView,
		"history":    history,
		"feedback": map[string]any{
			"works":       works,
			"not_works":   notWorks,
			"window_days": int(availabilityFeedbackWindow / (24 * time.Hour)),
		},
	})
}
