package shared

import (
	"context"
	"sync"
	"time"

	"avari-control-plane/internal/store"
)

// NodeHealthUsable reports whether a node may participate in routing: fully
// healthy or partially available (degraded).
func NodeHealthUsable(health string) bool {
	return health == "healthy" || health == "degraded"
}

func EffectiveHealthFor(node store.Node, diag *store.NodeDiagnostic) string {
	health := node.Health
	if health == "" {
		health = "unknown"
	}
	if diag == nil {
		return health
	}
	switch diag.Verdict {
	case "blocked":
		return "unhealthy"
	case "degraded":
		return "degraded"
	case "available":
		if health == "unknown" || health == "degraded" {
			return "healthy"
		}
	}
	return health
}

func EffectiveCheckedAt(node store.Node, diag *store.NodeDiagnostic) *time.Time {
	at := node.LastCheckedAt
	if diag != nil && (at == nil || diag.CheckedAt.After(*at)) {
		t := diag.CheckedAt
		at = &t
	}
	return at
}

// ApplyEffectiveNodeList applies the final diagnostic status to a copy of the
// node list: user paths see only the result, without block_type.
func ApplyEffectiveNodeList(ctx context.Context, st store.Store, nodes []store.NodeWithCapabilities) []store.NodeWithCapabilities {
	diags, err := st.ListNodeDiagnostics(ctx)
	if err != nil || len(diags) == 0 {
		return nodes
	}
	byNode := make(map[string]*store.NodeDiagnostic, len(diags))
	for i := range diags {
		byNode[diags[i].NodeID] = &diags[i]
	}
	out := make([]store.NodeWithCapabilities, len(nodes))
	copy(out, nodes)
	for i := range out {
		d := byNode[out[i].Node.ID]
		if d == nil {
			continue
		}
		out[i].Node.Health = EffectiveHealthFor(out[i].Node, d)
		if at := EffectiveCheckedAt(out[i].Node, d); at != nil {
			out[i].Node.LastCheckedAt = at
		}
	}
	return out
}

func (r *Runtime) EffectiveNodeList(ctx context.Context, nodes []store.NodeWithCapabilities) []store.NodeWithCapabilities {
	return ApplyEffectiveNodeList(ctx, r.DB(), nodes)
}

type nodeHealthCounter struct {
	failures  int
	successes int
}

// HealthTracker хранит последовательные счётчики health-poll/Gate-сбоев по
// узлам. Он живёт в общем Runtime, поэтому health-loop и reconcile/outbox
// разделяют одну серию сбоев и восстановления.
type HealthTracker struct {
	mu       sync.Mutex
	counters map[string]*nodeHealthCounter
}

func NewHealthTracker() *HealthTracker {
	return &HealthTracker{counters: map[string]*nodeHealthCounter{}}
}

func (t *HealthTracker) counterLocked(nodeID string) *nodeHealthCounter {
	if t.counters == nil {
		t.counters = map[string]*nodeHealthCounter{}
	}
	c := t.counters[nodeID]
	if c == nil {
		c = &nodeHealthCounter{}
		t.counters[nodeID] = c
	}
	return c
}

func (t *HealthTracker) recordFailure(nodeID string) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	c := t.counterLocked(nodeID)
	c.failures++
	c.successes = 0
	return c.failures
}

func (t *HealthTracker) recordSuccess(nodeID string) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	c := t.counterLocked(nodeID)
	c.successes++
	c.failures = 0
	return c.successes
}

func (t *HealthTracker) reset(nodeID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.counters != nil {
		delete(t.counters, nodeID)
	}
}

func (d *Deps) healthFailureThreshold() int {
	n := 0
	if d.Cfg != nil {
		n = d.Cfg.Gate.HealthFailureThreshold
	}
	if n <= 0 {
		n = 3
	}
	return n
}

func (d *Deps) healthSuccessThreshold() int {
	n := 0
	if d.Cfg != nil {
		n = d.Cfg.Gate.HealthSuccessThreshold
	}
	if n <= 0 {
		n = 2
	}
	return n
}

// ApplyNodeHealthFailure учитывает последовательный сбой health-poll/Gate.
// Пока узел healthy, одиночные/кратковременные сбои не меняют health и
// gate_reachable; переход в unhealthy и аудит происходят только на N-м подряд
// сбое (или сразу при immediate=true, например host_key_mismatch).
// Возвращает true, если узел сейчас unhealthy (нужно почистить capabilities и
// пометить каскады unknown).
func (r *Runtime) ApplyNodeHealthFailure(ctx context.Context, node store.Node, class string, now time.Time, immediate, audit bool, action string) bool {
	if r.Health == nil {
		r.Health = NewHealthTracker()
	}
	if fresh, err := r.DB().GetNode(ctx, node.ID); err == nil {
		node = *fresh
	}
	prevState := node.Health
	failures := r.Health.recordFailure(node.ID)
	if !immediate && prevState == "healthy" && failures < r.healthFailureThreshold() {
		// Кратковременный промах: сохраняем healthy/gate_reachable и последнюю
		// ошибку, обновляем только время проверки.
		_ = r.DB().UpdateNodeHealth(ctx, node.ID, node.Health, node.GateReachable, now, node.LastErrorClass)
		return false
	}
	_ = r.DB().UpdateNodeHealth(ctx, node.ID, "unhealthy", false, now, class)
	if audit && prevState != "unhealthy" {
		meta := AuditMeta{"error_class": class, "slug": node.Slug}
		if action != "" {
			meta["action"] = action
		}
		r.AuditSystem(ctx, "node.unreachable", "node", node.ID, "", "failure", meta)
	}
	return true
}

// ApplyNodeHealthSuccess обрабатывает успешный health-poll. В healthy после
// N подряд успехов; до этого health/gate_reachable/baseline не меняются.
// Возвращает true, если узел healthy и можно синхронизировать каскады.
func (r *Runtime) ApplyNodeHealthSuccess(ctx context.Context, node store.Node, now time.Time) bool {
	if r.Health == nil {
		r.Health = NewHealthTracker()
	}
	if fresh, err := r.DB().GetNode(ctx, node.ID); err == nil {
		node = *fresh
	}
	prevState := node.Health
	if prevState != "healthy" {
		successes := r.Health.recordSuccess(node.ID)
		if successes < r.healthSuccessThreshold() {
			_ = r.DB().UpdateNodeHealth(ctx, node.ID, node.Health, node.GateReachable, now, node.LastErrorClass)
			return false
		}
	}
	r.Health.reset(node.ID)
	if err := r.DB().UpdateNodeHealth(ctx, node.ID, "healthy", true, now, ""); err != nil {
		r.Log.Error("update node health failed", "error", err.Error(), "node_id", node.ID)
	}
	if prevState != "healthy" {
		r.AuditSystem(ctx, "node.healthy", "node", node.ID, "", "success", AuditMeta{"slug": node.Slug})
	}
	return true
}
