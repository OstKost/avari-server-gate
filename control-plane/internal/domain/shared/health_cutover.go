package shared

import (
	"context"
	"fmt"
	"time"

	"avari-control-plane/internal/config"
	"avari-control-plane/internal/store"
)

const HealthReviewWindow = 72 * time.Hour

type HealthCutoverStore interface {
	store.HealthMatrixStore
	store.SettingsStore
}

func ValidateHealthCutover(ctx context.Context, cfg config.DiagnosticsConfig, st HealthCutoverStore, nodes []store.Node, now time.Time) error {
	if !cfg.HealthMatrixCutover {
		return nil
	}
	start := cfg.HealthMatrixReviewFrom
	if !cfg.Enabled || !cfg.HealthMatrixShadow || start == nil || start.Add(HealthReviewWindow).After(now) {
		return fmt.Errorf("health_matrix_cutover requires diagnostics, shadow collection and a completed 72-hour health_matrix_review_from window")
	}
	const reviewKey = "health_matrix_verified_review_from"
	reviewedFrom := start.UTC().Format(time.RFC3339Nano)
	verified, _, err := st.GetSetting(ctx, reviewKey)
	if err != nil {
		return fmt.Errorf("read health matrix review approval: %w", err)
	}
	if verified == reviewedFrom {
		return nil
	}
	end := start.Add(HealthReviewWindow)
	rows, err := st.CompareHealthMatrix(ctx, *start, end)
	if err != nil {
		return fmt.Errorf("verify health matrix review: %w", err)
	}
	counts := map[string]int{}
	first, last := map[string]time.Time{}, map[string]time.Time{}
	for _, row := range rows {
		counts[row.NodeID] += row.Samples
		if first[row.NodeID].IsZero() || row.FirstSample.Before(first[row.NodeID]) {
			first[row.NodeID] = row.FirstSample
		}
		if row.LastSample.After(last[row.NodeID]) {
			last[row.NodeID] = row.LastSample
		}
	}
	tolerance := healthSampleLifetime(cfg)
	minimumSamples := int(HealthReviewWindow/max(2*time.Minute, tolerance/3)) * 3 / 4
	for _, node := range nodes {
		if node.Enabled && (counts[node.ID] < minimumSamples || first[node.ID].IsZero() || first[node.ID].After(start.Add(tolerance)) || last[node.ID].Before(end.Add(-tolerance))) {
			return fmt.Errorf("health_matrix_cutover lacks review coverage for node %s", node.ID)
		}
	}
	if err := st.SetSetting(ctx, reviewKey, reviewedFrom, now); err != nil {
		return fmt.Errorf("save health matrix review approval: %w", err)
	}
	return nil
}

func healthSampleLifetime(cfg config.DiagnosticsConfig) time.Duration {
	interval := cfg.IntervalSeconds
	if interval <= 0 {
		interval = 120
	}
	return 3 * time.Duration(interval) * time.Second
}

func CoarseHealth(matrix string) string {
	switch matrix {
	case "healthy", "attention":
		return "healthy"
	case "degraded", "unhealthy":
		return matrix
	default:
		return "unknown"
	}
}

func (d *Deps) MatrixHealth(node store.Node, sample *store.HealthMatrixSample, now time.Time) (string, *time.Time) {
	if !node.Enabled || sample == nil || sample.CheckedAt.After(now) || now.Sub(sample.CheckedAt) > healthSampleLifetime(d.Cfg.Diagnostics) {
		return "unknown", nil
	}
	return CoarseHealth(sample.Status), &sample.CheckedAt
}

func (d *Deps) PresentationNodes(ctx context.Context, nodes []store.NodeWithCapabilities) []store.NodeWithCapabilities {
	if !d.Cfg.Diagnostics.HealthMatrixCutover {
		return ApplyEffectiveNodeList(ctx, d.DB(), nodes)
	}
	samples, _ := d.DB().ListLatestAutoHealthMatrixSamples(ctx)
	byID := make(map[string]*store.HealthMatrixSample, len(samples))
	for i := range samples {
		byID[samples[i].NodeID] = &samples[i]
	}
	result := append([]store.NodeWithCapabilities{}, nodes...)
	now := d.Now()
	for i := range result {
		n := &result[i].Node
		n.Health, n.LastCheckedAt = d.MatrixHealth(*n, byID[n.ID], now)
	}
	return result
}

// PresentationCascade keeps the working single-exit warning separate from degradation.
func PresentationCascade(view map[string]any) {
	reason, _ := view["reason"].(map[string]any)
	if view["available"] != true || reason["code"] != "SINGLE_EXIT_NO_RESERVE" {
		return
	}
	active, _ := view["active_exit"].(map[string]any)
	if active["egress_health"] == "unhealthy" {
		return
	}
	view["degraded"] = false
	pool, _ := view["exit_pool"].(map[string]any)
	if pool != nil {
		pool["degraded"] = false
	}
}
