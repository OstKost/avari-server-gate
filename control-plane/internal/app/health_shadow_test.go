package app

import (
	"context"
	"testing"
	"time"

	"avari-control-plane/internal/store"
)

func TestHealthShadowReportIsAdminOnlyAndComparesCoarseOutages(t *testing.T) {
	e, user, admin := setupAvailabilityEnv(t)
	ctx := context.Background()
	id := e.mustNodeBySlug("narsil").ID
	for _, sample := range []struct {
		age                    time.Duration
		source, legacy, status string
	}{
		{73 * time.Hour, "auto", "healthy", "unhealthy"},
		{24 * time.Hour, "manual", "healthy", "unhealthy"},
		{12 * time.Hour, "auto", "healthy", "attention"},
		{4 * time.Hour, "auto", "healthy", "unhealthy"},
		{1 * time.Hour, "auto", "healthy", "unknown"},
	} {
		if err := e.st.RecordHealthMatrixSample(ctx, store.HealthMatrixSample{
			NodeID: id, Source: sample.source, LegacyHealth: sample.legacy, Status: sample.status,
			CheckedAt: e.now.Add(-sample.age), Reason: "EXAMPLE", ChecksJSON: "[]",
		}); err != nil {
			t.Fatal(err)
		}
	}
	path := "/v1/admin/health/shadow-report"
	if got := e.request("GET", path, nil, user.Access, nil); got.Code != 403 {
		t.Fatal(got.Code, got.Body.String())
	}
	report := e.request("GET", path, nil, admin.Access, nil)
	if report.Code != 200 {
		t.Fatal(report.Code, report.Body.String())
	}
	body := decodeBody(t, report)
	if body["enabled"] != false || body["window_hours"] != float64(72) || body["samples"] != float64(3) ||
		body["changed_samples"] != float64(1) || body["insufficient_samples"] != float64(1) ||
		body["outage_changed_samples"] != float64(1) || len(body["nodes_without_samples"].([]any)) == 0 {
		t.Fatalf("unexpected report: %v", body)
	}
	for _, raw := range body["groups"].([]any) {
		group := raw.(map[string]any)
		if group["matrix_health"] == "attention" && (group["coarse_health"] != "healthy" || group["comparison"] != "same") {
			t.Fatal(group)
		}
	}
}
