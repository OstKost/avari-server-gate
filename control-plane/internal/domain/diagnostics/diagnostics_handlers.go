package diagnostics

import (
	"errors"
	"net/http"
	"time"

	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
)

func (s *Service) handleAdminGetNodeDiagnostics(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireAdmin(w, r, ac) {
		return
	}
	ctx := r.Context()
	node, err := s.DB().GetNode(ctx, r.PathValue("node_id"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			httpapi.WriteError(w, r, httpapi.ErrNotFound("NODE_NOT_FOUND"))
			return
		}
		httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	s.writeNodeDiagnostics(w, r, node)
}

func (s *Service) handleAdminRecheckNodeDiagnostics(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireAdmin(w, r, ac) {
		return
	}
	ctx := r.Context()
	nodeID := r.PathValue("node_id")
	node, err := s.DB().GetNode(ctx, nodeID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			httpapi.WriteError(w, r, httpapi.ErrNotFound("NODE_NOT_FOUND"))
			return
		}
		httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	diag, err := s.RunNodeDiagnostics(ctx, nodeID, "manual", true)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			httpapi.WriteError(w, r, httpapi.ErrNotFound("NODE_NOT_FOUND"))
			return
		}
		s.Log.Error("manual node diagnostics failed", "error", err.Error(), "node_id", nodeID)
		httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if fresh, gerr := s.DB().GetNode(ctx, nodeID); gerr == nil {
		node = fresh
	}
	s.Audit(ctx, r, ac, "node.diagnostics_recheck", "node", nodeID, "", "success", shared.AuditMeta{
		"slug": node.Slug, "verdict": diag.Verdict, "block_type": diag.BlockType, "confidence": diag.Confidence,
	})
	s.writeNodeDiagnostics(w, r, node)
}

func (s *Service) writeNodeDiagnostics(w http.ResponseWriter, r *http.Request, node *store.Node) {
	ctx := r.Context()
	diag, err := s.DB().GetNodeDiagnostic(ctx, node.ID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	runs, err := s.DB().ListNodeDiagnosticRuns(ctx, node.ID, 20)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	history := make([]diagnosticView, 0, len(runs))
	for _, run := range runs {
		history = append(history, s.diagnosticRunView(*node, run))
	}
	var diagView diagnosticView
	if diag == nil {
		diagView = s.diagnosticView(*node, nil)
	} else {
		diagView = s.diagnosticView(*node, diag)
	}
	works, notWorks, _ := s.DB().AvailabilityFeedbackCountsForNodeSince(ctx, node.ID, s.Now().Add(-shared.AvailabilityFeedbackWindow))
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{
		"node_id":    node.ID,
		"diagnostic": diagView,
		"history":    history,
		"feedback": map[string]any{
			"works":       works,
			"not_works":   notWorks,
			"window_days": int(shared.AvailabilityFeedbackWindow / (24 * time.Hour)),
		},
	})
}
