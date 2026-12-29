package http

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"avari-server-gate/internal/service"
)

func TestUsageEndpointAndCapability(t *testing.T) {
	srv, old, token := setupTestServer(t)
	dir := t.TempDir()
	creds := service.NewCredentialService(service.NewCredentialStore(filepath.Join(dir, "credentials.json")), nil)
	col := service.NewUsageCollector(filepath.Join(dir, "usage.json"), creds, nil, service.DefaultCredentialNodeConfig())
	srv.cfg.UsageCtl = col
	status, _, body := httpCall(t, old.BaseURL, http.MethodGet, "/capabilities", token, "")
	if status != 200 || !json.Valid(body) {
		t.Fatalf("capabilities: %d %s", status, body)
	}
	var caps map[string]int
	_ = json.Unmarshal(body, &caps)
	if caps["usage_counters"] != 1 {
		t.Fatalf("usage_counters capability missing: %v", caps)
	}
	status, headers, body := httpCall(t, old.BaseURL, http.MethodGet, "/usage", token, "")
	if status != 200 {
		t.Fatalf("usage: %d %s", status, body)
	}
	if headers.Get("Cache-Control") != "no-store" {
		t.Fatalf("cache-control=%q", headers.Get("Cache-Control"))
	}
	var snap service.UsageSnapshot
	if err := json.Unmarshal(body, &snap); err != nil || snap.ContractVersion != 1 || snap.Generation == "" {
		t.Fatalf("usage body: %s err=%v", body, err)
	}
	status, _, _ = httpCall(t, old.BaseURL, http.MethodGet, "/usage", "", "")
	if status != 401 {
		t.Fatalf("usage without auth = %d", status)
	}
}
