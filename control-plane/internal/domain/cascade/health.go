package cascade

import (
	"context"
	"time"

	"avari-control-plane/internal/background"
	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/gate"
	"avari-control-plane/internal/store"
)

// HealthCheckOnce опрашивает все включённые узлы: capabilities/status и (для
// cascade_entry) состояние каскадов с Gate. Ошибки не роняют CP: узел
// помечается unhealthy/unknown, смена host key — отдельный аудит.
func (s *Service) HealthCheckOnce(ctx context.Context) (int, error) {
	nodes, err := s.DB().ListNodesWithCapabilities(ctx)
	if err != nil {
		return 0, err
	}
	now := s.Now()
	checked := 0
	for i := range nodes {
		nw := nodes[i]
		if !nw.Node.Enabled {
			continue
		}
		checked++
		s.CheckNodeHealth(ctx, nw, now)
	}
	return checked, nil
}

func (s *Service) CheckNodeHealth(ctx context.Context, nw store.NodeWithCapabilities, now time.Time) {
	node := nw.Node
	entryProtocols := map[string]bool{}
	for _, c := range nw.Capabilities {
		if c.CascadeEntry {
			entryProtocols[c.Protocol] = true
		}
	}
	var split *gate.AWGSplitStatus
	if entryProtocols["awg"] {
		started := s.Now()
		defer func() { s.RecordEntrySplit(node.ID, started, s.Now(), split) }()
	}
	ep, err := s.Endpoint(ctx, &node)
	if err != nil {
		if s.ApplyNodeHealthFailure(ctx, node, "token_unavailable", now, true, false, "") {
			s.ClearGateCapabilities(node.ID)
			s.MarkEntryCascadesUnknown(ctx, nw, "GATE_UNREACHABLE", now)
		}
		return
	}
	caps, capErr := s.Gate.Capabilities(ctx, ep)
	var status map[string]any
	var probe gate.StatusProbe
	var statusErr error
	if capErr == nil {
		status, probe, statusErr = s.Gate.StatusWithProbe(ctx, ep)
	}
	gerr := capErr
	if gerr == nil {
		gerr = statusErr
	}
	if gerr != nil {
		if gate.IsCircuitOpen(gerr) {
			// breaker открыт: не считаем отдельным сетевым отказом и не трогаем
			// счётчики последовательных сбоев/успехов; состояние узла сохраняем.
			_ = s.DB().UpdateNodeHealth(ctx, node.ID, node.Health, node.GateReachable, now, "circuit_open")
			s.MarkEntryCascadesUnknown(ctx, nw, "GATE_UNREACHABLE", now)
			return
		}
		class := gate.ErrorCode(gerr)
		if gate.IsHostKeyMismatch(gerr) {
			prevState, prevErr := node.Health, node.LastErrorClass
			s.ApplyNodeHealthFailure(ctx, node, "host_key_mismatch", now, true, false, "")
			s.ClearGateCapabilities(node.ID)
			if prevErr != "host_key_mismatch" || prevState != "unhealthy" {
				s.AuditSystem(ctx, "node.host_key_changed", "node", node.ID, "", "failure", shared.AuditMeta{"error_class": "host_key_mismatch", "slug": node.Slug})
			}
			s.MarkEntryCascadesUnknown(ctx, nw, "GATE_UNREACHABLE", now)
			return
		}
		if s.ApplyNodeHealthFailure(ctx, node, class, now, false, true, "") {
			s.ClearGateCapabilities(node.ID)
			s.MarkEntryCascadesUnknown(ctx, nw, "GATE_UNREACHABLE", now)
		}
		return
	}
	s.recordGateObservation(node.ID, now, caps, status, probe)
	if !s.ApplyNodeHealthSuccess(ctx, node, now) {
		return
	}
	// Синхронизация каскадов для узлов Entry.
	if len(entryProtocols) > 0 {
		list, cerr := s.Gate.GetCascades(ctx, ep)
		if cerr != nil {
			for p := range entryProtocols {
				s.MarkCascadeUnknown(ctx, p, "GATE_UNREACHABLE", now)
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
			if err := s.SyncCascadeFromGate(ctx, c.Protocol, c, now); err != nil {
				s.Log.Error("sync cascade failed", "error", err.Error(), "protocol", c.Protocol)
			}
		}
		for p := range entryProtocols {
			if !seen[p] {
				s.MarkCascadeUnknown(ctx, p, "GATE_UNREACHABLE", now)
			}
		}
	}
}

func (s *Service) MarkEntryCascadesUnknown(ctx context.Context, nw store.NodeWithCapabilities, reason string, now time.Time) {
	for _, c := range nw.Capabilities {
		if c.CascadeEntry {
			s.MarkCascadeUnknown(ctx, c.Protocol, reason, now)
		}
	}
}

func (s *Service) HealthPollDelay() time.Duration {
	interval := time.Duration(s.Cfg.Gate.HealthIntervalSeconds) * time.Second
	if interval <= 0 {
		interval = 30 * time.Second
	}
	return background.JitterDuration(interval, s.Cfg.Gate.PollJitterPercent, "health")
}
