package diagnostics

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"avari-control-plane/internal/gate/generated"
	"avari-control-plane/internal/store"
)

type sampledAvailability struct {
	Percent *float64 `json:"percent"`
	Samples int      `json:"samples"`
	Unknown int      `json:"unknown"`
}

func firstHour(now time.Time, days int) time.Time {
	return now.UTC().Truncate(time.Hour).Add(-time.Duration(days*24-1) * time.Hour)
}

func fromAvailability(row store.HealthMatrixAvailability) sampledAvailability {
	value := sampledAvailability{Samples: row.Measured, Unknown: row.Unknown}
	if row.Measured > 0 {
		percent := 100 * float64(row.Available) / float64(row.Measured)
		value.Percent = &percent
	}
	return value
}

func sampleHost(sample *store.HealthMatrixSample) *generated.HostHealth {
	if sample == nil || sample.ResourcesJSON == nil {
		return nil
	}
	var host generated.HostHealth
	if json.Unmarshal([]byte(*sample.ResourcesJSON), &host) != nil || host.CheckedAt.IsZero() {
		return nil
	}
	return &host
}

func (s *Service) recordMatrixObservation(ctx context.Context, node store.NodeWithCapabilities, source string) error {
	_, err, _ := s.matrixRuns.Do(node.Node.ID, func() (any, error) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case s.matrixSlots <- struct{}{}:
		}
		defer func() { <-s.matrixSlots }()
		now := s.Now()
		result, err := s.collectMatrix(ctx, node, now)
		if err != nil {
			return nil, err
		}
		baseline, err := s.DB().GetNodeDiagnostic(ctx, node.Node.ID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		view := s.matrixNode(node, baseline, result, now)
		counts := map[string]int{}
		for _, cap := range node.Capabilities {
			n, err := s.DB().CountNodeProfiles(ctx, node.Node.ID, cap.Protocol)
			if err != nil {
				counts = nil
				break
			}
			counts[cap.Protocol] = n
		}
		s.matrixCapacity(&view, node, counts)
		sample := store.HealthMatrixSample{NodeID: node.Node.ID, Source: source, CheckedAt: now,
			Status: string(view.Health.Status), LegacyHealth: view.LegacyHealth, Reason: view.Health.Reason, ChecksJSON: result.ResultsJSON}
		if host := s.hostSample(node.Node.ID, now); host != nil {
			data, err := json.Marshal(host)
			if err != nil {
				return nil, err
			}
			text := string(data)
			sample.ResourcesJSON = &text
			if view.Resources != nil && view.Resources.Fresh {
				sample.CPU, sample.Memory, sample.Disk = host.CpuPercent, host.MemoryPercent, host.DiskPercent
			}
		}
		return nil, s.DB().RecordHealthMatrixSample(ctx, sample)
	})
	return err
}

func (s *Service) pruneMatrixHistory(ctx context.Context) error {
	now := s.Now()
	return s.DB().PruneHealthMatrix(ctx, now.Add(-30*24*time.Hour), now.Add(-90*24*time.Hour))
}
