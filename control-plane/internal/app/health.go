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

type nodeHealthCounter struct {
	failures  int
	successes int
}

func (a *App) healthFailureThreshold() int {
	n := 0
	if a.Cfg != nil {
		n = a.Cfg.Gate.HealthFailureThreshold
	}
	if n <= 0 {
		n = 3
	}
	return n
}

func (a *App) healthSuccessThreshold() int {
	n := 0
	if a.Cfg != nil {
		n = a.Cfg.Gate.HealthSuccessThreshold
	}
	if n <= 0 {
		n = 2
	}
	return n
}

func (a *App) healthCounterLocked(nodeID string) *nodeHealthCounter {
	if a.healthCounters == nil {
		a.healthCounters = map[string]*nodeHealthCounter{}
	}
	c := a.healthCounters[nodeID]
	if c == nil {
		c = &nodeHealthCounter{}
		a.healthCounters[nodeID] = c
	}
	return c
}

func (a *App) recordHealthFailure(nodeID string) int {
	a.healthMu.Lock()
	defer a.healthMu.Unlock()
	c := a.healthCounterLocked(nodeID)
	c.failures++
	c.successes = 0
	return c.failures
}

func (a *App) recordHealthSuccess(nodeID string) int {
	a.healthMu.Lock()
	defer a.healthMu.Unlock()
	c := a.healthCounterLocked(nodeID)
	c.successes++
	c.failures = 0
	return c.successes
}

func (a *App) resetHealthCounter(nodeID string) {
	a.healthMu.Lock()
	defer a.healthMu.Unlock()
	if a.healthCounters != nil {
		delete(a.healthCounters, nodeID)
	}
}

// applyNodeHealthFailure учитывает последовательный сбой health-poll/Gate.
// Пока узел healthy, одиночные/кратковременные сбои не меняют health и
// gate_reachable; переход в unhealthy и аудит происходят только на N-м подряд
// сбое (или сразу при immediate=true, например host_key_mismatch).
// Возвращает true, если узел сейчас unhealthy (нужно пометить каскады unknown).
func (a *App) applyNodeHealthFailure(ctx context.Context, node store.Node, class string, now time.Time, immediate, audit bool, action string) bool {
	if fresh, err := a.Store.GetNode(ctx, node.ID); err == nil {
		node = *fresh
	}
	prevState := node.Health
	failures := a.recordHealthFailure(node.ID)
	if !immediate && prevState == "healthy" && failures < a.healthFailureThreshold() {
		// Кратковременный промах: сохраняем healthy/gate_reachable и последнюю
		// ошибку, обновляем только время проверки.
		_ = a.Store.UpdateNodeHealth(ctx, node.ID, node.Health, node.GateReachable, now, node.LastErrorClass)
		return false
	}
	a.clearGateCapabilities(node.ID)
	_ = a.Store.UpdateNodeHealth(ctx, node.ID, "unhealthy", false, now, class)
	if audit && prevState != "unhealthy" {
		meta := auditMeta{"error_class": class, "slug": node.Slug}
		if action != "" {
			meta["action"] = action
		}
		a.auditSystem(ctx, "node.unreachable", "node", node.ID, "", "failure", meta)
	}
	return true
}

// applyNodeHealthSuccess обрабатывает успешный health-poll. В healthy после
// N подряд успехов; до этого health/gate_reachable/baseline не меняются.
// Возвращает true, если узел healthy и можно синхронизировать каскады.
func (a *App) applyNodeHealthSuccess(ctx context.Context, node store.Node, now time.Time) bool {
	if fresh, err := a.Store.GetNode(ctx, node.ID); err == nil {
		node = *fresh
	}
	prevState := node.Health
	if prevState != "healthy" {
		successes := a.recordHealthSuccess(node.ID)
		if successes < a.healthSuccessThreshold() {
			_ = a.Store.UpdateNodeHealth(ctx, node.ID, node.Health, node.GateReachable, now, node.LastErrorClass)
			return false
		}
	}
	a.resetHealthCounter(node.ID)
	if err := a.Store.UpdateNodeHealth(ctx, node.ID, "healthy", true, now, ""); err != nil {
		a.Log.Error("update node health failed", "error", err.Error(), "node_id", node.ID)
	}
	if prevState != "healthy" {
		a.auditSystem(ctx, "node.healthy", "node", node.ID, "", "success", auditMeta{"slug": node.Slug})
	}
	return true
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
		if a.applyNodeHealthFailure(ctx, node, "token_unavailable", now, false, false, "") {
			a.markEntryCascadesUnknown(ctx, nw, "GATE_UNREACHABLE", now)
		}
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
		if gate.IsCircuitOpen(gerr) {
			// breaker открыт: не считаем отдельным сетевым отказом и не трогаем
			// счётчики последовательных сбоев/успехов; состояние узла сохраняем.
			_ = a.Store.UpdateNodeHealth(ctx, node.ID, node.Health, node.GateReachable, now, "circuit_open")
			a.markEntryCascadesUnknown(ctx, nw, "GATE_UNREACHABLE", now)
			return
		}
		class := gate.ErrorCode(gerr)
		if gate.IsHostKeyMismatch(gerr) {
			prevState, prevErr := node.Health, node.LastErrorClass
			a.applyNodeHealthFailure(ctx, node, "host_key_mismatch", now, true, false, "")
			if prevErr != "host_key_mismatch" || prevState != "unhealthy" {
				a.auditSystem(ctx, "node.host_key_changed", "node", node.ID, "", "failure", auditMeta{"error_class": "host_key_mismatch", "slug": node.Slug})
			}
			a.markEntryCascadesUnknown(ctx, nw, "GATE_UNREACHABLE", now)
			return
		}
		if a.applyNodeHealthFailure(ctx, node, class, now, false, true, "") {
			a.markEntryCascadesUnknown(ctx, nw, "GATE_UNREACHABLE", now)
		}
		return
	}
	a.recordGateCapabilities(node.ID, now, caps)
	if !a.applyNodeHealthSuccess(ctx, node, now) {
		return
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
