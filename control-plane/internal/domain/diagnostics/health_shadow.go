package diagnostics

import (
	"net/http"
	"time"

	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
)

const shadowWindow = 72 * time.Hour

type shadowComparison struct {
	store.HealthMatrixComparison
	CoarseHealth    string `json:"coarse_health"`
	Comparison      string `json:"comparison"`
	OutageDisagrees bool   `json:"outage_disagrees"`
}

// coarseHealth is the proposed presentation projection after review. Callers
// must apply existing audience filters before publishing any projection.
func coarseHealth(matrix string) string {
	switch healthStatus(matrix) {
	case healthHealthy, healthAttention:
		return "healthy"
	case healthDegraded, healthUnhealthy:
		return matrix
	default:
		return "unknown"
	}
}

func compareMatrix(row store.HealthMatrixComparison) shadowComparison {
	coarse := coarseHealth(row.MatrixHealth)
	out := shadowComparison{HealthMatrixComparison: row, CoarseHealth: coarse, Comparison: "same"}
	switch {
	case row.LegacyHealth == "unknown" || row.LegacyHealth == "" || coarse == "unknown":
		out.Comparison = "insufficient"
	case row.LegacyHealth != coarse:
		out.Comparison = "changed"
		out.OutageDisagrees = (row.LegacyHealth == "unhealthy") != (coarse == "unhealthy")
	}
	return out
}

func (s *Service) handleHealthMatrixShadow(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.healthAdmin(w, r); !ok {
		return
	}
	ctx := r.Context()
	now := s.Now()
	since := now.Add(-shadowWindow)
	rows, err := s.DB().CompareHealthMatrix(ctx, since, now)
	if err != nil {
		healthError(w, r, err)
		return
	}
	nodes, err := s.DB().ListNodes(ctx)
	if err != nil {
		healthError(w, r, err)
		return
	}
	report := make([]shadowComparison, 0, len(rows))
	seen := map[string]bool{}
	total, changed, insufficient, outage := 0, 0, 0, 0
	for _, row := range rows {
		item := compareMatrix(row)
		report = append(report, item)
		seen[row.NodeID] = true
		total += row.Samples
		switch item.Comparison {
		case "changed":
			changed += row.Samples
		case "insufficient":
			insufficient += row.Samples
		}
		if item.OutageDisagrees {
			outage += row.Samples
		}
	}
	missing := []string{}
	for _, node := range nodes {
		if node.Enabled && !seen[node.ID] {
			missing = append(missing, node.ID)
		}
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{
		"enabled": s.Cfg.Diagnostics.HealthMatrixShadow, "window_hours": int(shadowWindow / time.Hour),
		"from": since, "to": now, "samples": total, "changed_samples": changed, "insufficient_samples": insufficient,
		"outage_changed_samples": outage, "nodes_without_samples": missing, "groups": report,
	})
}
