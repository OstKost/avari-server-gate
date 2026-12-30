package app

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"avari-control-plane/internal/store"
)

func TestHealthMatrixAdminScopeAndReadOnlyRecheck(t *testing.T) {
	e, user, admin := setupAvailabilityEnv(t)
	e.addNode("dale", "Dale", "DE", false, "healthy", capDirect("mieru", 500))
	e.addNode("rohan", "Rohan", "DE", true, "healthy",
		capDirect("qeli", 500), capDirect("trusttunnel", 500))
	id := e.mustNodeBySlug("dale").ID
	path := "/v1/admin/nodes/" + id + "/health"
	for _, endpoint := range []string{"/v1/admin/health", path} {
		if got := e.request("GET", endpoint, nil, "", nil); got.Code != http.StatusUnauthorized {
			t.Fatalf("%s without session: %d", endpoint, got.Code)
		}
		if got := e.request("GET", endpoint, nil, user.Access, nil); got.Code != http.StatusForbidden {
			t.Fatalf("%s with user session: %d", endpoint, got.Code)
		}
	}
	if got := e.request("GET", path+"?days=31", nil, admin.Access, nil); got.Code != 400 {
		t.Fatal(got.Code, got.Body.String())
	}
	for _, period := range []string{"1", "7", "30"} {
		if got := e.request("GET", path+"?days="+period, nil, admin.Access, nil); got.Code != 200 {
			t.Fatal(got.Code, got.Body.String())
		}
	}
	list := e.request("GET", "/v1/admin/health", nil, admin.Access, nil)
	if list.Code != 200 || list.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(list.Code, list.Body.String())
	}
	for _, key := range []string{`"checks":`, `"ssh_host":`, `"gate_url":`} {
		if strings.Contains(list.Body.String(), key) {
			t.Fatalf("summary contains %s", key)
		}
	}
	byName := map[string]map[string]any{}
	for _, value := range decodeBody(t, list)["nodes"].([]any) {
		item := value.(map[string]any)
		byName[item["display_name"].(string)] = item
	}
	if p := byName["Dale"]["protocols"].([]any); len(p) != 1 || p[0].(map[string]any)["protocol"] != "mieru" {
		t.Fatalf("Dale protocols = %v", p)
	}
	if rohan := byName["Rohan"]; rohan["admin_only"] != true {
		t.Fatalf("Rohan access = %v", rohan)
	} else {
		for _, raw := range rohan["protocols"].([]any) {
			modes := raw.(map[string]any)["modes"].([]any)
			if len(modes) != 1 || modes[0] != "direct" {
				t.Fatalf("direct-only mode = %v", modes)
			}
		}
	}
	e.app.DiagnosticProber = &fakeDiagnosticProber{checks: []ProbeCheck{
		{Vantage: "control", VantageKind: "control", Layer: "tcp", Target: "192.0.2.10:28443", Outcome: "refused", CheckedAt: e.now},
	}}
	forbidden := e.request("POST", path+"/recheck", nil, user.Access, nil)
	if forbidden.Code != http.StatusForbidden {
		t.Fatal(forbidden.Code, forbidden.Body.String())
	}
	first := e.request("POST", path+"/recheck", nil, admin.Access, nil)
	second := e.request("POST", path+"/recheck", nil, admin.Access, nil)
	if first.Code != 202 || second.Code != 202 {
		t.Fatal(first.Code, first.Body.String(), second.Code, second.Body.String())
	}
	if decodeBody(t, first)["id"] != decodeBody(t, second)["id"] {
		t.Fatal("duplicate request scheduled a second job")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.app.RunHealthRechecks(ctx)
	}()
	defer func() {
		cancel()
		<-done
	}()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		detail := e.request("GET", path, nil, admin.Access, nil)
		if detail.Code != 200 {
			t.Fatal(detail.Code, detail.Body.String())
		}
		body := decodeBody(t, detail)
		state := body["recheck"].(map[string]any)["status"]
		if state == "succeeded" {
			checks := body["checks"].([]any)
			if len(checks) == 0 || checks[0].(map[string]any)["port"] != float64(28443) {
				t.Fatalf("missing measured port: %v", checks)
			}
			break
		}
		if state == "failed" {
			t.Fatal(detail.Body.String())
		}
		select {
		case <-ctx.Done():
			t.Fatal("recheck deadline exceeded")
		case <-ticker.C:
		}
	}
	if _, err := e.st.GetNodeDiagnostic(ctx, id); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("recheck changed legacy routing input: %v", err)
	}
}
