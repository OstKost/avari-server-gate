package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"avari-control-plane/internal/domain/shared"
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

func TestHealthCutoverPresentationAndVisibility(t *testing.T) {
	e, user, admin := setupAvailabilityEnv(t)
	ctx := context.Background()
	narsil := e.mustNodeBySlug("narsil")
	e.addNode("direct-only", "Direct-only", "DE", false, "healthy", capDirect("qeli", 50))
	e.addNode("rohan", "Rohan", "DE", true, "healthy", capDirect("qeli", 50))
	for slug, status := range map[string]string{
		"narsil": "degraded", "bree": "healthy", "isengard": "unhealthy",
		"rivendell": "healthy", "direct-only": "attention", "rohan": "unhealthy",
	} {
		insertHealthSample(t, e, e.mustNodeBySlug(slug).ID, "auto", status, e.now)
	}
	insertHealthSample(t, e, narsil.ID, "manual", "unhealthy", e.now.Add(time.Second))
	nodeState := func() string {
		data := e.availability(user.Access, "awg")["direct"].(map[string]any)
		for _, raw := range data["nodes"].([]any) {
			node := raw.(map[string]any)
			if node["node_id"] == narsil.ID {
				return node["health"].(string)
			}
		}
		t.Fatal("Narsil missing")
		return ""
	}
	if got := nodeState(); got != "healthy" {
		t.Fatal(got)
	}
	e.cfg.Diagnostics.HealthMatrixCutover = true
	if got := nodeState(); got != "degraded" {
		t.Fatal(got)
	}
	cascade := e.availability(user.Access, "awg")["cascade"].(map[string]any)
	if cascade["available"] != true || cascade["degraded"] != false || cascade["reason"].(map[string]any)["code"] != "SINGLE_EXIT_NO_RESERVE" {
		t.Fatalf("reserve warning turned into failure: %v", cascade)
	}
	if _, ok := e.availability(user.Access, "qeli")["cascade"]; ok {
		t.Fatal("invented cascade")
	}
	path := "/v1/admin/nodes/" + narsil.ID
	got := decodeBody(t, e.request("GET", path, nil, admin.Access, nil))
	if got["presentation_health"] != "degraded" || got["health"].(map[string]any)["state"] != "healthy" {
		t.Fatal(got)
	}
	res := e.request("GET", "/v1/admin/notifications", nil, admin.Access, nil)
	if res.Code != 200 || !strings.Contains(res.Body.String(), "admin_nodes_problem") {
		t.Fatalf("admin notifications did not use matrix projection: %s", res.Body.String())
	}
	for _, request := range []struct{ path, token string }{{"/v1/public/topology", ""}, {"/v1/availability", user.Access}} {
		res := e.request("GET", request.path, nil, request.token, nil)
		for _, hidden := range []string{"Rohan", "presentation_health", "checks", "legacy_health", "confidence"} {
			if strings.Contains(res.Body.String(), hidden) {
				t.Fatalf("%s exposed %s", request.path, hidden)
			}
		}
		if request.token == "" && strings.Contains(res.Body.String(), "Narsil") {
			t.Fatal("public topology exposes node")
		}
	}
	if err := e.st.ReplaceAccessGroupNodes(ctx, "grp-test-all", []string{narsil.ID}, e.now); err != nil {
		t.Fatal(err)
	}
	groupScoped := e.request("GET", "/v1/availability", nil, user.Access, nil)
	if groupScoped.Code != 200 || strings.Contains(groupScoped.Body.String(), "Bree") || strings.Contains(groupScoped.Body.String(), "Direct-only") {
		t.Fatal(groupScoped.Body.String())
	}
	stored, err := e.st.GetNode(ctx, narsil.ID)
	if err != nil || stored.Health != "healthy" {
		t.Fatalf("routing input changed: %v %v", stored, err)
	}
	routing := applyEffectiveNodeList(ctx, e.st, []store.NodeWithCapabilities{{Node: *stored}})
	if routing[0].Node.Health != "healthy" {
		t.Fatal("presentation affected routing eligibility")
	}
	e.advance(7 * time.Minute)
	if got := nodeState(); got != "unknown" {
		t.Fatalf("expired automatic observation: %s", got)
	}
	e.cfg.Diagnostics.HealthMatrixCutover = false
	if got := nodeState(); got != "healthy" {
		t.Fatal(got)
	}
}

func insertHealthSample(t *testing.T, e *testEnv, id, source, status string, at time.Time) {
	t.Helper()
	if err := e.st.RecordHealthMatrixSample(context.Background(), store.HealthMatrixSample{
		NodeID: id, Source: source, Status: status, LegacyHealth: "healthy",
		CheckedAt: at, Reason: "GATE_AND_CLIENT_PROBES_FAILED", ChecksJSON: "[]",
	}); err != nil {
		t.Fatal(err)
	}
}

func TestHealthCutoverNotificationHandoffAndRollback(t *testing.T) {
	e := newEnv(t)
	node := e.addNode("dale", "Dale", "DE", false, "healthy", capDirect("mieru", 50))
	_ = e.seedUser("health_test", "EXAMPLE_Pass_123", "user", "active", "555000111")
	triggerNodeOutage(t, e, node, true)
	check := func(want string) {
		t.Helper()
		item, id, _ := claimUserAvailabilityNotification(t, e)
		if want == "" {
			if item != nil {
				t.Fatalf("unexpected notification %v", item)
			}
			return
		}
		if item == nil || item["kind"] != want {
			t.Fatalf("want %s, got %v", want, item)
		}
		ackUserAvailabilityNotification(t, e, id)
	}
	check("node_unavailable")
	e.cfg.Diagnostics.HealthMatrixCutover = true
	step := func(status string, legacyFailure bool) {
		e.now = e.now.Add(3 * time.Minute)
		insertHealthSample(t, e, node.ID, "auto", status, e.now)
		triggerNodeOutage(t, e, node, legacyFailure)
	}
	step("attention", true)
	check("")
	step("unhealthy", false)
	check("")
	step("unknown", false)
	check("")
	step("attention", true)
	check("node_recovered")
	e.cfg.Diagnostics.HealthMatrixCutover = false
	triggerNodeOutage(t, e, node, true)
	check("")
	triggerNodeOutage(t, e, node, false)
	check("")
}

func TestHealthCutoverReviewRequiresRecordedCoverage(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	node := e.addNode("review", "Review", "DE", false, "healthy", capDirect("mieru", 50))
	nodes := []store.Node{*node}
	cfg := e.cfg.Diagnostics
	cfg.HealthMatrixCutover, cfg.HealthMatrixShadow = true, true
	cfg.IntervalSeconds = 120
	start := e.now.Add(-72 * time.Hour)
	cfg.HealthMatrixReviewFrom = &start
	if err := shared.ValidateHealthCutover(ctx, cfg, e.st, nodes, e.now.Add(-time.Second)); err == nil {
		t.Fatal("enabled before 72 hours")
	}
	insertHealthSample(t, e, node.ID, "auto", "healthy", start)
	insertHealthSample(t, e, node.ID, "auto", "healthy", e.now)
	if err := shared.ValidateHealthCutover(ctx, cfg, e.st, nodes, e.now); err == nil {
		t.Fatal("accepted sparse coverage")
	}
	for at := start.Add(2 * time.Minute); at.Before(e.now); at = at.Add(2 * time.Minute) {
		insertHealthSample(t, e, node.ID, "auto", "healthy", at)
	}
	if err := shared.ValidateHealthCutover(ctx, cfg, e.st, nodes, e.now); err != nil {
		t.Fatal(err)
	}
	later := e.now.Add(31 * 24 * time.Hour)
	if err := e.st.PruneHealthMatrix(ctx, later.Add(-30*24*time.Hour), later.Add(-90*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := shared.ValidateHealthCutover(ctx, cfg, e.st, nodes, later); err != nil {
		t.Fatal(err)
	}
}

func TestHealthCutoverBotStatus(t *testing.T) {
	e := newEnv(t)
	key := e.enableBotAdmin(testBotAdminID)
	n := e.addNode("bree", "Bree", "DE", false, "healthy", capDirect("mieru", 50))
	insertHealthSample(t, e, n.ID, "auto", "degraded", e.now)
	for _, cutover := range []bool{false, true, false} {
		e.cfg.Diagnostics.HealthMatrixCutover = cutover
		res := e.request("GET", "/v1/bot/admin/status", nil, "", botAdminHeaders(key, testBotAdminID))
		if res.Code != 200 {
			t.Fatal(res.Body.String())
		}
		counts := decodeBody(t, res)["nodes"].(map[string]any)
		if cutover && (counts["degraded"] != float64(1) || counts["healthy"] != float64(0)) ||
			!cutover && (counts["degraded"] != nil || counts["healthy"] != float64(1)) {
			t.Fatalf("cutover=%v: %v", cutover, counts)
		}
	}
}
