package diagnostics

import (
	"context"
	"errors"
	"net/http"
	"strconv"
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
	mu      sync.Mutex
	pending chan healthRecheck
	latest  map[string]healthRecheck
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

func (s *Service) RunHealthRechecks(ctx context.Context) {
	cleanup := time.NewTicker(time.Hour)
	defer cleanup.Stop()
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case <-cleanup.C:
			if err := s.pruneMatrixHistory(ctx); err != nil && ctx.Err() == nil {
				s.Log.Error("health matrix retention failed", "error", err.Error())
			}
		case job := <-s.rechecks.pending:
			s.rechecks.update(job, "running")
			status := "failed"
			node, err := s.DB().GetNodeWithCapabilities(ctx, job.NodeID)
			if err == nil && node.Node.Enabled {
				timeout, cancel := context.WithTimeout(ctx, time.Minute)
				err := s.recordMatrixObservation(timeout, *node, "manual")
				cancel()
				if err == nil {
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
	recheck := s.rechecks.current(id)
	days := 1
	if raw := r.URL.Query().Get("days"); raw != "" {
		days, _ = strconv.Atoi(raw)
		if days != 1 && days != 7 && days != 30 {
			httpapi.WriteError(w, r, httpapi.ErrF(400, "VALIDATION_ERROR", "days must be 1, 7 or 30"))
			return
		}
	}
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
	sample, err := s.DB().LatestHealthMatrixSample(ctx, id)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		healthError(w, r, err)
		return
	}
	observation := s.matrixObservation(sample, diag)
	summary := s.matrixNode(*node, diag, observation, now)
	if summary.Resources == nil && sample != nil {
		summary.Resources = resourceSnapshot(sampleHost(sample), now)
	}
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
	hours, err := s.DB().ListHealthMatrixHours(ctx, id, firstHour(now, days))
	if err != nil {
		healthError(w, r, err)
		return
	}
	incidents, err := s.DB().ListHealthMatrixIncidents(ctx, id, now.Add(-90*24*time.Hour))
	if err != nil {
		healthError(w, r, err)
		return
	}
	availability, err := s.DB().ListHealthMatrixAvailability(ctx, id, now.Add(-24*time.Hour))
	if err != nil {
		healthError(w, r, err)
		return
	}
	if len(availability) > 0 {
		summary.Availability24h = fromAvailability(availability[0])
	}
	host := s.hostSample(id, now)
	if host == nil {
		host = sampleHost(sample)
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{
		"node": summary, "checks": s.matrixChecks(observation), "cascades": cascades, "host": host,
		"history": hours, "incidents": incidents,
		"recheck": recheck,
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
