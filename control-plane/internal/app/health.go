package app

import (
	"context"
	"hash/fnv"
	"time"

	"avari-control-plane/internal/gate"
	"avari-control-plane/internal/store"
)

// HealthCheckOnce опрашивает все включённые узлы: capabilities/status и (для
// cascade_entry) состояние каскадов с Gate. Ошибки не роняют CP: узел
// помечается unhealthy/unknown, смена host key — отдельный аудит.
func (a *App) HealthCheckOnce(ctx context.Context) (int, error) {
	nodes, err := a.Store.ListNodesWithCapabilities(ctx)
	if err != nil {
		return 0, err
	}
	now := a.now()
	checked := 0
	for i := range nodes {
		nw := nodes[i]
		if !nw.Node.Enabled {
			continue
		}
		checked++
		a.checkNodeHealth(ctx, nw, now)
	}
	return checked, nil
}

func (a *App) checkNodeHealth(ctx context.Context, nw store.NodeWithCapabilities, now time.Time) {
	node := nw.Node
	entryProtocols := map[string]bool{}
	for _, c := range nw.Capabilities {
		if c.CascadeEntry {
			entryProtocols[c.Protocol] = true
		}
	}
	var split *gate.AWGSplitStatus
	if entryProtocols["awg"] {
		started := a.now()
		defer func() { a.recordEntrySplit(node.ID, started, a.now(), split) }()
	}
	ep, err := a.Endpoint(ctx, &node)
	if err != nil {
		a.clearGateCapabilities(node.ID)
		_ = a.Store.UpdateNodeHealth(ctx, node.ID, "unhealthy", false, now, "token_unavailable")
		a.markEntryCascadesUnknown(ctx, nw, "GATE_UNREACHABLE", now)
		return
	}
	caps, capErr := a.Gate.Capabilities(ctx, ep)
	var statusErr error
	if capErr == nil {
		_, statusErr = a.Gate.Status(ctx, ep)
	}
	gerr := capErr
	if gerr == nil {
		gerr = statusErr
	}
	if gerr != nil {
		a.clearGateCapabilities(node.ID)
		if gate.IsCircuitOpen(gerr) {
			// breaker открыт: не спамим аудит, но фиксируем последнюю проверку
			_ = a.Store.UpdateNodeHealth(ctx, node.ID, node.Health, false, now, "circuit_open")
			a.markEntryCascadesUnknown(ctx, nw, "GATE_UNREACHABLE", now)
			return
		}
		class := gate.ErrorCode(gerr)
		prevState, prevErr := node.Health, node.LastErrorClass
		_ = a.Store.UpdateNodeHealth(ctx, node.ID, "unhealthy", false, now, class)
		if gate.IsHostKeyMismatch(gerr) {
			if prevErr != "host_key_mismatch" || prevState != "unhealthy" {
				a.auditSystem(ctx, "node.host_key_changed", "node", node.ID, "", "failure", auditMeta{"error_class": "host_key_mismatch", "slug": node.Slug})
			}
		} else if prevState != "unhealthy" || prevErr != class {
			a.auditSystem(ctx, "node.unreachable", "node", node.ID, "", "failure", auditMeta{"error_class": class, "slug": node.Slug})
		}
		a.markEntryCascadesUnknown(ctx, nw, "GATE_UNREACHABLE", now)
		return
	}
	a.recordGateCapabilities(node.ID, now, caps)
	prevState := node.Health
	if err := a.Store.UpdateNodeHealth(ctx, node.ID, "healthy", true, now, ""); err != nil {
		a.Log.Error("update node health failed", "error", err.Error(), "node_id", node.ID)
	}
	if prevState != "healthy" {
		a.auditSystem(ctx, "node.healthy", "node", node.ID, "", "success", auditMeta{"slug": node.Slug})
	}
	// Синхронизация каскадов для узлов Entry.
	if len(entryProtocols) > 0 {
		list, cerr := a.Gate.GetCascades(ctx, ep)
		if cerr != nil {
			for p := range entryProtocols {
				a.markCascadeUnknown(ctx, p, "GATE_UNREACHABLE", now)
			}
			return
		}
		seen := map[string]bool{}
		for _, c := range list.Cascades {
			if !entryProtocols[c.Protocol] {
				continue
			}
			seen[c.Protocol] = true
			if c.Protocol == "awg" {
				split = c.SplitStatus
			}
			if err := a.syncCascadeFromGate(ctx, c.Protocol, c, now); err != nil {
				a.Log.Error("sync cascade failed", "error", err.Error(), "protocol", c.Protocol)
			}
		}
		for p := range entryProtocols {
			if !seen[p] {
				a.markCascadeUnknown(ctx, p, "GATE_UNREACHABLE", now)
			}
		}
	}
}

func (a *App) markEntryCascadesUnknown(ctx context.Context, nw store.NodeWithCapabilities, reason string, now time.Time) {
	for _, c := range nw.Capabilities {
		if c.CascadeEntry {
			a.markCascadeUnknown(ctx, c.Protocol, reason, now)
		}
	}
}

func (a *App) healthPollDelay() time.Duration {
	interval := time.Duration(a.Cfg.Gate.HealthIntervalSeconds) * time.Second
	if interval <= 0 {
		interval = 30 * time.Second
	}
	return jitterDuration(interval, a.Cfg.Gate.PollJitterPercent, "health")
}

// RunHealthLoop — периодический health-poll с jitter.
func (a *App) RunHealthLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(a.healthPollDelay()):
		}
		if _, err := a.HealthCheckOnce(ctx); err != nil {
			a.Log.Error("health loop failed", "error", err.Error())
		}
	}
}

func jitterDuration(base time.Duration, percent int, key string) time.Duration {
	if percent <= 0 {
		return base
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(key))
	frac := float64(h.Sum64()%1000) / 1000.0
	// ±percent%
	mult := 1.0 + (frac*2-1)*float64(percent)/100.0
	if mult < 0.1 {
		mult = 0.1
	}
	return time.Duration(float64(base) * mult)
}

func (a *App) RunReconcileLoop(ctx context.Context) {
	interval := time.Duration(a.Cfg.Gate.ReconcileIntervalSecs) * time.Second
	if interval <= 0 {
		interval = 60 * time.Second
	}
	for {
		delay := jitterDuration(interval, a.Cfg.Gate.PollJitterPercent, "reconcile")
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		if _, err := a.ReconcileOnce(ctx); err != nil {
			a.Log.Error("reconcile loop failed", "error", err.Error())
		}
	}
}
