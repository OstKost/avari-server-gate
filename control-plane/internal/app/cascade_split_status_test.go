package app

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"avari-control-plane/internal/fakegate"
	"avari-control-plane/internal/store"
)

func addSplitNode(t *testing.T, e *testEnv, gateURL, slug, displayName string, split bool, caps ...store.NodeCapability) *store.Node {
	t.Helper()
	now := e.now
	n := &store.Node{
		ID: newID(), Slug: slug, DisplayName: displayName, Country: "DE", Enabled: true,
		GateURL: gateURL, GateExitID: slug, Health: "healthy", GateReachable: true,
		Revision: 1, TokenVersion: 1, CreatedAt: now, UpdatedAt: now, LastCheckedAt: &now,
	}
	for i := range caps {
		caps[i].NodeID = n.ID
	}
	node, err := e.app.SeedNode(context.Background(), n, "EXAMPLE_FAKE_GATE_TOKEN_"+slug, caps)
	if err != nil {
		t.Fatal(err)
	}
	return node
}

func splitAWGEntryCap(split bool) store.NodeCapability {
	return store.NodeCapability{
		Protocol: "awg", CascadeEntry: true, SplitEnabled: split,
		MaxCredentials: 100, CapacityWarningPercent: 80,
	}
}

func splitEntriesFromAdmin(t *testing.T, e *testEnv, adminToken string) (map[string]map[string]any, map[string]any) {
	t.Helper()
	rec := e.request("GET", "/v1/admin/cascades", nil, adminToken, nil)
	if rec.Code != 200 {
		t.Fatalf("admin cascades: %d %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	var awg map[string]any
	for _, raw := range body["protocols"].([]any) {
		view := raw.(map[string]any)
		if view["protocol"] == "awg" {
			awg = view
		} else if _, has := view["split_entries"]; has {
			t.Fatalf("split_entries returned for non-AWG protocol %v", view["protocol"])
		}
	}
	if awg == nil {
		t.Fatal("awg protocol view missing")
	}
	rawEntries, ok := awg["split_entries"].([]any)
	if !ok {
		t.Fatalf("awg split_entries missing: %+v", awg)
	}
	out := map[string]map[string]any{}
	for _, raw := range rawEntries {
		entry := raw.(map[string]any)
		id, _ := entry["node_id"].(string)
		status, _ := entry["split_status"].(map[string]any)
		if id == "" || status == nil {
			t.Fatalf("malformed split entry: %+v", entry)
		}
		out[id] = entry
	}
	return out, awg
}

func splitFakeStatus(now time.Time, state, sets, route, source, lastError string, loaded int, dataAt *time.Time) *fakegate.AWGSplitStatus {
	ts := now.Format(time.RFC3339Nano)
	status := &fakegate.AWGSplitStatus{
		State: state, SetsState: sets, CheckedAt: ts,
		LastAttemptAt: ts, LastAppliedAt: ts, Source: source,
		LoadedPrefixes: loaded, LastError: lastError,
		RouteState: route, RouteCheckedAt: ts,
	}
	if dataAt != nil {
		status.DataAt = dataAt.Format(time.RFC3339Nano)
	}
	return status
}

func TestAdminCascadeSplitStatusAllStatesPerEntry(t *testing.T) {
	e := newEnv(t)
	admin := e.adminSession("splitadmin", "EXAMPLE_ONLY_AdminPassword_123")
	secondGate := fakegate.New()
	secondSrv := httptest.NewServer(secondGate.Handler())
	t.Cleanup(secondSrv.Close)

	first := addSplitNode(t, e, e.gateSrv.URL, "rivendell", "Rivendell", true, splitAWGEntryCap(true))
	second := addSplitNode(t, e, secondSrv.URL, "lothlorien", "Lothlorien", false, splitAWGEntryCap(false))
	for _, fg := range []*fakegate.Server{e.fake, secondGate} {
		fg.SetCascade("awg", "bree", []string{"bree"}, 1, map[string]string{"bree": "healthy"})
	}

	states := []struct {
		state, sets, route, source, lastError string
		loaded                                int
	}{
		{state: "ok", sets: "ok", route: "ok", source: "ipdeny", loaded: 1200},
		{state: "degraded", sets: "ok", route: "drift", source: "bundled", lastError: "nft_apply_failed", loaded: 1000},
		{state: "stale", sets: "ok", route: "ok", source: "ipdeny", loaded: 1100},
		{state: "missing", sets: "missing", route: "unknown", source: "ipdeny", loaded: 1024},
		{state: "unknown", sets: "unknown", route: "unknown"},
	}
	ctx := context.Background()
	for i, want := range states {
		e.advance(time.Second)
		now := e.now
		dataAt := now.Add(-time.Hour)
		firstStatus := splitFakeStatus(now, want.state, want.sets, want.route, want.source, want.lastError, want.loaded, &dataAt)
		secondWant := states[(i+1)%len(states)]
		secondStatus := splitFakeStatus(now, secondWant.state, secondWant.sets, secondWant.route, secondWant.source, secondWant.lastError, secondWant.loaded, &dataAt)
		e.fake.SetCascadeSplitStatus("awg", firstStatus)
		secondGate.SetCascadeSplitStatus("awg", secondStatus)
		if _, err := e.app.HealthCheckOnce(ctx); err != nil {
			t.Fatal(err)
		}
		entries, _ := splitEntriesFromAdmin(t, e, admin.Access)
		if len(entries) != 2 {
			t.Fatalf("expected 2 entries, got %+v", entries)
		}
		gotFirst := entries[first.ID]
		gotSecond := entries[second.ID]
		if gotFirst["split_enabled"] != true || gotSecond["split_enabled"] != false {
			t.Fatalf("split_enabled settings mixed: first=%+v second=%+v", gotFirst, gotSecond)
		}
		s1 := gotFirst["split_status"].(map[string]any)
		s2 := gotSecond["split_status"].(map[string]any)
		if s1["state"] != want.state || s1["sets_state"] != want.sets || s1["route_state"] != want.route {
			t.Fatalf("first entry status = %+v, want %+v", s1, want)
		}
		if want.source != "" && s1["source"] != want.source {
			t.Fatalf("first entry source = %v, want %s", s1["source"], want.source)
		}
		if want.loaded > 0 && int(s1["loaded_prefixes"].(float64)) != want.loaded {
			t.Fatalf("first entry loaded_prefixes = %v, want %d", s1["loaded_prefixes"], want.loaded)
		}
		if want.lastError != "" && s1["last_error"] != want.lastError {
			t.Fatalf("first entry last_error = %v, want %s", s1["last_error"], want.lastError)
		}
		if _, has := s1["last_error"]; has && want.lastError == "" {
			t.Fatalf("unexpected last_error on first entry: %+v", s1)
		}
		if s2["state"] != secondWant.state || s2["sets_state"] != secondWant.sets || s2["route_state"] != secondWant.route {
			t.Fatalf("second entry status = %+v, want %+v", s2, secondWant)
		}
		if s2["state"] == want.state && want.state != secondWant.state {
			t.Fatalf("entry observations mixed: first=%+v second=%+v", s1, s2)
		}
	}

	// CP freshness is bounded independently of the status reported by Gate.
	e.advance(3 * time.Minute)
	entries, _ := splitEntriesFromAdmin(t, e, admin.Access)
	for id, entry := range entries {
		status := entry["split_status"].(map[string]any)
		if status["state"] != "unknown" || status["sets_state"] != "unknown" || status["route_state"] != "unknown" {
			t.Fatalf("stale observation for %s must be unknown: %+v", id, status)
		}
	}
}

func TestCascadeSplitStatusOldGateUnreachableAndPublicHidden(t *testing.T) {
	e := newEnv(t)
	admin := e.adminSession("splitadmin2", "EXAMPLE_ONLY_AdminPassword_123")
	node := addSplitNode(t, e, e.gateSrv.URL, "rivendell", "Rivendell", true, splitAWGEntryCap(true))
	e.fake.SetCascade("awg", "bree", []string{"bree"}, 1, map[string]string{"bree": "healthy"})
	ctx := context.Background()

	// Old Gate omits split_status completely.
	if _, err := e.app.HealthCheckOnce(ctx); err != nil {
		t.Fatal(err)
	}
	entries, _ := splitEntriesFromAdmin(t, e, admin.Access)
	old := entries[node.ID]["split_status"].(map[string]any)
	if old["state"] != "unknown" || old["sets_state"] != "unknown" || old["route_state"] != "unknown" {
		t.Fatalf("old Gate must yield unknown, not green: %+v", old)
	}
	if entries[node.ID]["split_enabled"] != true {
		t.Fatalf("split_enabled setting must stay visible separately: %+v", entries[node.ID])
	}

	// New Gate reports ok route and missing sets separately; public endpoints stay clean.
	dataAt := e.now.Add(-time.Hour)
	e.fake.SetCascadeSplitStatus("awg", splitFakeStatus(e.now, "ok", "ok", "ok", "ipdeny", "", 1200, &dataAt))
	if _, err := e.app.HealthCheckOnce(ctx); err != nil {
		t.Fatal(err)
	}
	publicRec := e.request("GET", "/v1/public/topology", nil, "", nil)
	if publicRec.Code != 200 {
		t.Fatalf("public topology: %d %s", publicRec.Code, publicRec.Body.String())
	}
	user := e.userSession("splituser", "EXAMPLE_ONLY_Password_123")
	availRec := e.request("GET", "/v1/availability", nil, user.Access, nil)
	if availRec.Code != 200 {
		t.Fatalf("availability: %d %s", availRec.Code, availRec.Body.String())
	}
	for name, body := range map[string]string{
		"public/topology": publicRec.Body.String(),
		"availability":    availRec.Body.String(),
	} {
		for _, forbidden := range []string{"split_status", "split_entries", "sets_state", "route_state", "last_error", "loaded_prefixes", "data_at"} {
			if strings.Contains(body, forbidden) {
				t.Fatalf("%s leaked internal split field %q: %s", name, forbidden, body)
			}
		}
	}

	// Unreachable Entry clears the previous green observation.
	e.fake.SetFail(true, 503)
	for i := 0; i < e.cfg.Gate.HealthFailureThreshold; i++ {
		if _, err := e.app.HealthCheckOnce(ctx); err != nil {
			t.Fatal(err)
		}
	}
	entries, _ = splitEntriesFromAdmin(t, e, admin.Access)
	unreachable := entries[node.ID]["split_status"].(map[string]any)
	if unreachable["state"] != "unknown" || unreachable["sets_state"] != "unknown" || unreachable["route_state"] != "unknown" {
		t.Fatalf("unreachable Gate must yield unknown: %+v", unreachable)
	}
}
