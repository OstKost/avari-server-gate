package app

import (
	"context"
	"testing"
)

func TestMyUsageEndpoint(t *testing.T) {
	e := newEnv(t)
	e.addNode("bree", "Bree", "NL", false, "healthy", capDirect("awg", 100))
	alice := e.userSession("usage_alice", "EXAMPLE_ONLY_Password_123")
	bob := e.userSession("usage_bob", "EXAMPLE_ONLY_Password_123")
	p1 := e.createAndApply(alice, "awg", "direct")
	p2 := e.createAndApply(alice, "awg", "direct")
	p3 := e.createAndApply(alice, "awg", "direct")
	bobProfile := e.createAndApply(bob, "awg", "direct")

	day := billingDateFor(e.now)
	prevDay := billingDateFor(e.now.AddDate(0, -1, 0))
	ctx := context.Background()
	if err := e.st.AddUsageDaily(ctx, prevDay, p1, alice.UserID, e.mustNodeBySlug("bree").ID, "awg", "direct", 5000, 0, e.now); err != nil {
		t.Fatal(err)
	}
	if err := e.st.AddUsageDaily(ctx, day, p1, alice.UserID, e.mustNodeBySlug("bree").ID, "awg", "direct", 1000, 500, e.now); err != nil {
		t.Fatal(err)
	}
	if err := e.st.AddUsageDaily(ctx, day, p2, alice.UserID, e.mustNodeBySlug("bree").ID, "awg", "direct", 200, 0, e.now); err != nil {
		t.Fatal(err)
	}
	if err := e.st.AddUsageDaily(ctx, day, bobProfile, bob.UserID, e.mustNodeBySlug("bree").ID, "awg", "direct", 9999, 0, e.now); err != nil {
		t.Fatal(err)
	}

	rec := e.request("GET", "/v1/me/usage", nil, alice.Access, nil)
	if rec.Code != 200 {
		t.Fatalf("my usage: %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected no-store, got %q", rec.Header().Get("Cache-Control"))
	}
	m := decodeBody(t, rec)
	if m["period"] != billingPeriodFor(e.now) {
		t.Fatalf("period = %v", m["period"])
	}
	if m["total_bytes"].(float64) != 1700 {
		t.Fatalf("total_bytes = %v", m["total_bytes"])
	}
	profiles := m["profiles"].([]any)
	if len(profiles) != 3 {
		t.Fatalf("expected 3 profiles including zero-usage, got %+v", profiles)
	}
	got := map[string]float64{}
	for _, raw := range profiles {
		p := raw.(map[string]any)
		got[p["profile_id"].(string)] = p["traffic_bytes"].(float64)
	}
	if got[p1] != 1500 || got[p2] != 200 || got[p3] != 0 {
		t.Fatalf("unexpected profile traffic: %+v", got)
	}
	if _, leaked := got[bobProfile]; leaked {
		t.Fatalf("another user's profile leaked into usage: %+v", got)
	}

	// Итог совпадает с объяснением биллинга за тот же период.
	rec = e.request("GET", "/v1/me/billing", nil, alice.Access, nil)
	if rec.Code != 200 {
		t.Fatalf("my billing: %d %s", rec.Code, rec.Body.String())
	}
	explanation := decodeBody(t, rec)["explanation"].(map[string]any)
	if explanation["traffic_bytes"].(float64) != 1700 {
		t.Fatalf("billing explanation traffic_bytes = %v", explanation["traffic_bytes"])
	}

	rec = e.request("GET", "/v1/me/usage", nil, "", nil)
	if rec.Code != 401 {
		t.Fatalf("anonymous usage: %d %s", rec.Code, rec.Body.String())
	}
}
