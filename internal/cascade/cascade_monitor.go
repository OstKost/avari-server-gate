package cascade

import (
	"context"
	"sync"
	"time"
)

// CascadeMonitor periodically runs ProbeAndFailover according to each
// cascade's versioned health policy interval. It is independent from
// Collector and Node availability: probes and sticky failover remain local.
type CascadeMonitor struct {
	ctrl *CascadeController
	now  func() time.Time
	mu   sync.Mutex
	last map[CascadeProtocol]time.Time
}

type CascadeMonitorResult struct {
	Protocol CascadeProtocol
	Checked  bool
	Err      error
}

func NewCascadeMonitor(ctrl *CascadeController) *CascadeMonitor {
	return &CascadeMonitor{
		ctrl: ctrl,
		now:  time.Now,
		last: make(map[CascadeProtocol]time.Time),
	}
}

func (m *CascadeMonitor) currentTime() time.Time {
	if m != nil && m.now != nil {
		return m.now().UTC()
	}
	return time.Now().UTC()
}

// Step checks all configured protocols that are due according to their health
// interval. One protocol failure never prevents other protocols from running.
func (m *CascadeMonitor) Step(ctx context.Context) ([]CascadeMonitorResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if m == nil || m.ctrl == nil {
		return nil, ErrCascadeActuationUnavailable
	}
	state, err := m.ctrl.List()
	if err != nil {
		return nil, err
	}
	now := m.currentTime()
	var results []CascadeMonitorResult
	for _, cascade := range state.Cascades {
		if !cascade.Protocol.Valid() {
			continue
		}
		interval := time.Duration(cascade.HealthPolicy.IntervalSeconds) * time.Second
		if interval <= 0 {
			interval = time.Duration(DefaultCascadeHealthPolicy().IntervalSeconds) * time.Second
		}
		m.mu.Lock()
		last, seen := m.last[cascade.Protocol]
		due := !seen || now.Sub(last) >= interval
		if due {
			m.last[cascade.Protocol] = now
		}
		m.mu.Unlock()
		if !due {
			continue
		}
		var checkErr error
		if cascade.Protocol == CascadeProtocolAmneziaWG {
			checkErr = m.ctrl.monitorAWGCycle(ctx)
		} else {
			_, checkErr = m.ctrl.ProbeAndFailover(ctx, cascade.Protocol)
		}
		results = append(results, CascadeMonitorResult{Protocol: cascade.Protocol, Checked: true, Err: checkErr})
	}
	return results, nil
}

// Run executes Step once per second until ctx is cancelled.
func (m *CascadeMonitor) Run(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		_, _ = m.Step(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
