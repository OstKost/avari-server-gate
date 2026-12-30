package diagnostics

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
)

type healthRecheck struct {
	ID          string    `json:"id"`
	NodeID      string    `json:"node_id"`
	Status      string    `json:"status"`
	RequestedAt time.Time `json:"requested_at"`
}

type healthRechecks struct {
	mu           sync.Mutex
	pending      chan healthRecheck
	latest       map[string]healthRecheck
	observations map[string]*store.NodeDiagnostic
}

func (q *healthRechecks) schedule(nodeID string, now time.Time) (healthRecheck, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if existing, ok := q.latest[nodeID]; ok {
		if existing.Status == "queued" || existing.Status == "running" {
			return existing, true
		}
	}
	for id, existing := range q.latest {
		if existing.Status != "queued" && existing.Status != "running" && now.Sub(existing.RequestedAt) > time.Hour {
			delete(q.latest, id)
			delete(q.observations, id)
		}
	}
	job := healthRecheck{ID: shared.NewID(), NodeID: nodeID, Status: "queued", RequestedAt: now}
	select {
	case q.pending <- job:
		q.latest[nodeID] = job
		return job, true
	default:
		return healthRecheck{}, false
	}
}

func (q *healthRechecks) current(nodeID string) *healthRecheck {
	q.mu.Lock()
	defer q.mu.Unlock()
	if job, ok := q.latest[nodeID]; ok {
		return &job
	}
	return nil
}

func (q *healthRechecks) update(job healthRecheck, status string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	job.Status = status
	q.latest[job.NodeID] = job
}

func (q *healthRechecks) observation(nodeID string, baseline *store.NodeDiagnostic) *store.NodeDiagnostic {
	q.mu.Lock()
	defer q.mu.Unlock()
	observed := q.observations[nodeID]
	if observed != nil && (baseline == nil || observed.CheckedAt.After(baseline.CheckedAt)) {
		return observed
	}
	return baseline
}

func (q *healthRechecks) record(observed *store.NodeDiagnostic) {
	q.mu.Lock()
	defer q.mu.Unlock()
	prev := q.observations[observed.NodeID]
	if prev == nil || !observed.CheckedAt.Before(prev.CheckedAt) {
		q.observations[observed.NodeID] = observed
	}
}

func (s *Service) RunHealthRechecks(ctx context.Context) {
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case job := <-s.rechecks.pending:
			s.rechecks.update(job, "running")
			status := "failed"
			node, err := s.DB().GetNodeWithCapabilities(ctx, job.NodeID)
			if err == nil && node.Node.Enabled {
				timeout, cancel := context.WithTimeout(ctx, time.Minute)
				observed, err := s.collectMatrix(timeout, *node, s.Now())
				cancel()
				if err == nil {
					s.rechecks.record(observed)
					status = "succeeded"
				}
			}
			s.rechecks.update(job, status)
		}
	}
}

func (s *Service) healthAdmin(w http.ResponseWriter, r *http.Request) (*shared.AuthContext, bool) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok || !s.Guard.RequireAdmin(w, r, ac) {
		return nil, false
	}
	w.Header().Set("Cache-Control", "no-store")
	return ac, true
}

func healthError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrNotFound) {
		httpapi.WriteError(w, r, httpapi.ErrNotFound("NODE_NOT_FOUND"))
		return
	}
	httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
}

func (s *Service) handleHealthMatrix(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.healthAdmin(w, r); !ok {
		return
	}
	now := s.Now()
	matrix, err := s.matrixNodes(r.Context(), now)
	if err != nil {
		healthError(w, r, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, matrix)
}

func (s *Service) handleHealthMatrixNode(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.healthAdmin(w, r); !ok {
		return
	}
	ctx := r.Context()
	id := r.PathValue("node_id")
	node, err := s.DB().GetNodeWithCapabilities(ctx, id)
	if err != nil {
		healthError(w, r, err)
		return
	}
	diag, err := s.DB().GetNodeDiagnostic(ctx, id)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		healthError(w, r, err)
		return
	}
	now := s.Now()
	summary := s.matrixNode(*node, diag, now)
	counts := map[string]int{}
	for _, cap := range node.Capabilities {
		count, err := s.DB().CountNodeProfiles(ctx, id, cap.Protocol)
		if err != nil {
			counts = nil
			break
		}
		counts[cap.Protocol] = count
	}
	cascades := s.matrixCascades(ctx, now, node)
	s.matrixCapacity(&summary, *node, counts)
	s.matrixModes(*node, &summary, cascades, now)
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{
		"node": summary, "checks": s.matrixChecks(s.matrixObservation(id, diag)), "cascades": cascades,
		"host":    s.hostSample(id, now),
		"recheck": s.rechecks.current(id),
	})
}

func (s *Service) handleHealthMatrixRecheck(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.healthAdmin(w, r)
	if !ok {
		return
	}
	id := r.PathValue("node_id")
	node, err := s.DB().GetNode(r.Context(), id)
	if err != nil {
		healthError(w, r, err)
		return
	}
	if !node.Enabled {
		httpapi.WriteError(w, r, httpapi.ErrF(409, "NODE_DISABLED", "Node is disabled"))
		return
	}
	job, queued := s.rechecks.schedule(id, s.Now())
	if !queued {
		w.Header().Set("Retry-After", "30")
		httpapi.WriteError(w, r, httpapi.ErrF(429, "HEALTH_RECHECK_QUEUE_FULL", "Recheck queue is full"))
		return
	}
	s.Audit(r.Context(), r, ac, "node.health_recheck_requested", "node", id, job.ID, "success", nil)
	httpapi.WriteJSON(w, http.StatusAccepted, job)
}
