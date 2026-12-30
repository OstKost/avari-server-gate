package cascade

import (
	"context"
	"time"

	"avari-control-plane/internal/gate"
	"avari-control-plane/internal/store"
)

type matrixCascadeMetadata struct {
	at         time.Time
	manual     bool
	lastSwitch map[string]any
}

func (s *Service) recordMatrixCascade(protocol string, state gate.Cascade, nodes []store.Node, now time.Time) {
	record := matrixCascadeMetadata{at: now, manual: state.ManualExit != ""}
	if sw := state.LastSwitch; sw != nil {
		if at, err := time.Parse(time.RFC3339Nano, sw.At); err == nil {
			record.lastSwitch = map[string]any{
				"at": at, "manual": sw.Manual, "forced": sw.Forced,
			}
			if from := s.nodeForGateExit(nodes, sw.From); sw.From != "" && from != nil {
				record.lastSwitch["from_node_id"] = from.ID
			}
			if to := s.nodeForGateExit(nodes, sw.To); sw.To != "" && to != nil {
				record.lastSwitch["to_node_id"] = to.ID
			}
		}
	}
	s.gateCapsMu.Lock()
	defer s.gateCapsMu.Unlock()
	if s.matrixCascade == nil {
		s.matrixCascade = map[string]matrixCascadeMetadata{}
	}
	if !now.Before(s.matrixCascade[protocol].at) {
		s.matrixCascade[protocol] = record
	}
}

func (s *Service) MatrixCascadeViews(ctx context.Context, now time.Time) []map[string]any {
	views := s.cascadeProtocolViews(ctx, now, false)
	s.gateCapsMu.RLock()
	defer s.gateCapsMu.RUnlock()
	for _, view := range views {
		protocol, _ := view["protocol"].(string)
		if extra := s.matrixCascade[protocol]; !extra.at.IsZero() && now.Sub(extra.at) <= 3*s.HealthPollDelay() {
			view["manual_exit_selected"] = extra.manual
			view["last_switch"] = extra.lastSwitch
		}
	}
	return views
}

func (s *Service) MatrixAWGSplit(node store.NodeWithCapabilities, now time.Time) gate.AWGSplitStatus {
	if views := s.EntrySplitViews([]store.NodeWithCapabilities{node}, now); len(views) > 0 {
		return views[0].SplitStatus
	}
	return gate.AWGSplitStatus{State: "unknown"}
}
