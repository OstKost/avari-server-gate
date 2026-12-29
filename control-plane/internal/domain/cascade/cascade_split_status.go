package cascade

import (
	"time"

	"avari-control-plane/internal/gate"
	"avari-control-plane/internal/store"
)

type entrySplitObservation struct {
	startedAt time.Time
	polledAt  time.Time
	status    gate.AWGSplitStatus
}

type entrySplitView struct {
	NodeID       string              `json:"node_id"`
	SplitEnabled bool                `json:"split_enabled"`
	SplitStatus  gate.AWGSplitStatus `json:"split_status"`
}

func (s *Service) RecordEntrySplit(nodeID string, started, polled time.Time, status *gate.AWGSplitStatus) {
	s.splitMu.Lock()
	defer s.splitMu.Unlock()
	if s.splitObservations == nil {
		s.splitObservations = make(map[string]entrySplitObservation)
	}
	if started.Before(s.splitObservations[nodeID].startedAt) {
		return
	}
	if status == nil {
		s.splitObservations[nodeID] = entrySplitObservation{startedAt: started, polledAt: polled}
		return
	}
	s.splitObservations[nodeID] = entrySplitObservation{startedAt: started, polledAt: polled, status: *status}
}

func (s *Service) EntrySplitViews(nodes []store.NodeWithCapabilities, now time.Time) []entrySplitView {
	s.splitMu.RLock()
	defer s.splitMu.RUnlock()
	period := s.HealthPollDelay()
	views := []entrySplitView{}
	for _, nw := range nodes {
		if !nw.Node.Enabled {
			continue
		}
		for _, capability := range nw.Capabilities {
			if capability.Protocol == "awg" && capability.CascadeEntry {
				observation := s.splitObservations[nw.Node.ID]
				views = append(views, entrySplitView{
					NodeID:       nw.Node.ID,
					SplitEnabled: capability.SplitEnabled,
					SplitStatus:  observation.freshStatus(now, period),
				})
				break
			}
		}
	}
	return views
}

func (o entrySplitObservation) freshStatus(now time.Time, period time.Duration) gate.AWGSplitStatus {
	unknown := gate.AWGSplitStatus{State: "unknown", SetsState: "unknown", RouteState: "unknown"}
	s := o.status
	// Bound both the Control Plane poll age and the age reported by Gate.
	// Allow one poll interval of clock skew between the two machines.
	if s.CheckedAt == nil || s.CheckedAt.IsZero() || now.Sub(o.polledAt) > 2*period ||
		now.Sub(*s.CheckedAt) > 2*period || s.CheckedAt.Sub(now) > period {
		return unknown
	}
	switch s.State {
	case "unknown", "missing", "stale", "degraded", "ok":
	default:
		s.State = "unknown"
	}
	switch s.SetsState {
	case "unknown", "missing", "ok":
	default:
		s.SetsState = "unknown"
	}
	switch s.Source {
	case "ipdeny", "bundled", "cache":
	default:
		s.Source = ""
	}
	switch s.LastError {
	case "list_unavailable", "nft_table_unavailable", "nft_apply_failed", "io_failed":
	default:
		s.LastError = ""
	}
	if s.LoadedPrefixes < 0 {
		s.LoadedPrefixes = 0
	}
	if s.RouteCheckedAt == nil || s.RouteCheckedAt.IsZero() || (s.RouteState != "ok" && s.RouteState != "drift") {
		s.RouteState = "unknown"
	}
	return s
}
