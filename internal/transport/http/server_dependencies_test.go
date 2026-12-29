package http

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"avari-server-gate/internal/domain"
	"avari-server-gate/internal/service"
)

func newDependencyTestHTTPServer(t *testing.T, srv *Server) string {
	t.Helper()
	ts := httptest.NewServer(srv.loggingAndLimitMiddleware(srv.authMiddleware(srv.mux)))
	t.Cleanup(ts.Close)
	return ts.URL + "/v1"
}

func TestHTTPServerUsesInjectedCredentialAndUsageDependencies(t *testing.T) {
	dir := t.TempDir()
	creds := service.NewCredentialService(service.NewCredentialStore(filepath.Join(dir, "credentials.json")), nil)
	usage := service.NewUsageCollector(filepath.Join(dir, "usage.json"), creds, nil, service.DefaultCredentialNodeConfig())
	token := "test-injected-dependencies-token-123456"
	srv := NewServer(ServerConfig{
		TokenValue:    token,
		CredentialSvc: creds,
		UsageCtl:      usage,
	}, nil)
	baseURL := newDependencyTestHTTPServer(t, srv)

	status, _, body := httpCall(t, baseURL, http.MethodGet, "/capabilities", token, "")
	if status != http.StatusOK || !json.Valid(body) {
		t.Fatalf("capabilities status=%d body=%s", status, body)
	}
	var caps map[string]int
	if err := json.Unmarshal(body, &caps); err != nil {
		t.Fatal(err)
	}
	if caps["credential_api"] == 0 || caps["usage_counters"] != service.UsageCountersV1 {
		t.Fatalf("injected dependencies absent from capabilities: %+v", caps)
	}
	if _, ok := caps["awg_cascade_modes"]; ok {
		t.Fatalf("unexpected awg_cascade_modes without AWG adapter: %+v", caps)
	}
	for _, key := range []string{"qeli_direct", "trusttunnel_direct"} {
		if _, ok := caps[key]; ok {
			t.Fatalf("unexpected %s without credential adapters: %+v", key, caps)
		}
	}

	status, headers, body := httpCall(t, baseURL, http.MethodGet, "/usage", token, "")
	if status != http.StatusOK || headers.Get("Cache-Control") != "no-store" {
		t.Fatalf("usage status=%d cache-control=%q body=%s", status, headers.Get("Cache-Control"), body)
	}
	var snap service.UsageSnapshot
	if err := json.Unmarshal(body, &snap); err != nil || snap.ContractVersion != 1 || snap.Generation == "" {
		t.Fatalf("usage snapshot = %+v, %v (%s)", snap, err, body)
	}

	status, headers, body = httpCall(t, baseURL, http.MethodGet, "/credentials", token, "")
	if status != http.StatusOK || headers.Get("Cache-Control") != "no-store" {
		t.Fatalf("credentials status=%d cache-control=%q body=%s", status, headers.Get("Cache-Control"), body)
	}
	var list service.CredentialListResponse
	if err := json.Unmarshal(body, &list); err != nil || len(list.Items) != 0 {
		t.Fatalf("credential list = %+v, %v (%s)", list, err, body)
	}
}

func TestHTTPServerMissingInjectedDependenciesFailClosed(t *testing.T) {
	token := "test-missing-dependencies-token-123456"
	srv := NewServer(ServerConfig{TokenValue: token}, nil)
	baseURL := newDependencyTestHTTPServer(t, srv)

	status, headers, body := httpCall(t, baseURL, http.MethodGet, "/credentials", token, "")
	if status != http.StatusInternalServerError {
		t.Fatalf("credentials without service status=%d body=%s", status, body)
	}
	if headers.Get("Cache-Control") != "no-store" {
		t.Fatalf("credentials error cache-control=%q", headers.Get("Cache-Control"))
	}
	var credErr struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &credErr); err != nil {
		t.Fatalf("decode credential error: %v (%s)", err, body)
	}
	if credErr.Error.Code != "INTERNAL_ERROR" || !strings.Contains(credErr.Error.Message, "Credential service is unavailable") {
		t.Fatalf("credential missing-service error = %+v", credErr.Error)
	}

	status, headers, body = httpCall(t, baseURL, http.MethodGet, "/usage", token, "")
	if status != http.StatusServiceUnavailable || headers.Get("Cache-Control") != "no-store" {
		t.Fatalf("usage without collector status=%d cache-control=%q body=%s", status, headers.Get("Cache-Control"), body)
	}
	var usageErr struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(body, &usageErr); err != nil || usageErr.Code != "USAGE_UNAVAILABLE" {
		t.Fatalf("usage missing-collector error = %+v, %v", usageErr, err)
	}

	status, _, body = httpCall(t, baseURL, http.MethodGet, "/capabilities", token, "")
	if status != http.StatusOK {
		t.Fatalf("capabilities status=%d body=%s", status, body)
	}
	var caps map[string]int
	if err := json.Unmarshal(body, &caps); err != nil {
		t.Fatal(err)
	}
	if _, ok := caps["usage_counters"]; ok {
		t.Fatalf("usage_counters advertised without collector: %+v", caps)
	}
	if _, ok := caps["awg_cascade_modes"]; ok {
		t.Fatalf("awg_cascade_modes advertised without credential service: %+v", caps)
	}
}

func TestHTTPServerInjectedUsageSnapshotFailureReturns503(t *testing.T) {
	dir := t.TempDir()
	brokenUsage := service.NewUsageCollector(filepath.Join(dir, "usage.json"), nil, nil, service.DefaultCredentialNodeConfig())
	token := "test-broken-usage-token-123456"
	srv := NewServer(ServerConfig{
		TokenValue: token,
		UsageCtl:   brokenUsage,
	}, nil)
	baseURL := newDependencyTestHTTPServer(t, srv)

	status, _, body := httpCall(t, baseURL, http.MethodGet, "/capabilities", token, "")
	if status != http.StatusOK {
		t.Fatalf("capabilities status=%d body=%s", status, body)
	}
	var caps map[string]int
	_ = json.Unmarshal(body, &caps)
	if caps["usage_counters"] != service.UsageCountersV1 {
		t.Fatalf("usage collector capability missing: %+v", caps)
	}

	status, headers, body := httpCall(t, baseURL, http.MethodGet, "/usage", token, "")
	if status != http.StatusServiceUnavailable || headers.Get("Cache-Control") != "no-store" {
		t.Fatalf("broken usage status=%d cache-control=%q body=%s", status, headers.Get("Cache-Control"), body)
	}
	var usageErr struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(body, &usageErr); err != nil || usageErr.Code != "USAGE_UNAVAILABLE" {
		t.Fatalf("broken usage error = %+v, %v", usageErr, err)
	}
}

func TestHTTPServerAdminCredentialFallbackAndTokenPathInjection(t *testing.T) {
	dir := t.TempDir()
	confPath := filepath.Join(dir, "server_config.json")
	if err := os.WriteFile(confPath, []byte(`{"portBindings":[{"port":28443,"protocol":"TCP"}],"users":[],"loggingLevel":"INFO","mtu":1400}`), 0600); err != nil {
		t.Fatal(err)
	}
	cfgMgr := domain.NewConfigManager(confPath)
	mita := &mockMitaCtrl{installed: true, version: "3.38.0", systemdActive: true, proxyRunning: true}
	creds := service.NewCredentialService(service.NewCredentialStore(filepath.Join(dir, "credentials.json")), nil)
	admin := service.NewAdminServiceWithDependencies(service.AdminDependencies{
		ConfigManager:     cfgMgr,
		MitaController:    mita,
		Installer:         service.NewInstallerService(mita),
		LogsService:       &service.LogsService{},
		CredentialService: creds,
		Version:           "test",
		Commit:            "test",
	})
	token := "test-token-file-injection-token-123456"
	tokenPath := filepath.Join(dir, "gate-token")
	if err := os.WriteFile(tokenPath, []byte(token+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(ServerConfig{TokenPath: tokenPath}, admin)
	baseURL := newDependencyTestHTTPServer(t, srv)

	status, _, body := httpCall(t, baseURL, http.MethodGet, "/credentials", token, "")
	if status != http.StatusOK {
		t.Fatalf("admin fallback credentials status=%d body=%s", status, body)
	}
	status, headers, body := httpCall(t, baseURL, http.MethodGet, "/credentials", "", "")
	if status != http.StatusUnauthorized {
		t.Fatalf("missing auth status=%d body=%s", status, body)
	}
	if headers.Get("WWW-Authenticate") == "" {
		t.Fatalf("credential 401 missing WWW-Authenticate: %s", body)
	}
	status, _, body = httpCall(t, baseURL, http.MethodGet, "/capabilities", "wrong-token", "")
	if status != http.StatusUnauthorized {
		t.Fatalf("wrong token status=%d body=%s", status, body)
	}
}

func TestNewServerDefaultsAndMissingTokenPath(t *testing.T) {
	srv := NewServer(ServerConfig{}, nil)
	if srv.cfg.Addr != "127.0.0.1:9081" {
		t.Fatalf("default addr = %q", srv.cfg.Addr)
	}
	if srv.cfg.TokenPath != "/etc/avari-server-gate/token" {
		t.Fatalf("default token path = %q", srv.cfg.TokenPath)
	}

	missingToken := filepath.Join(t.TempDir(), "missing-token")
	injected := NewServer(ServerConfig{TokenPath: missingToken}, nil)
	baseURL := newDependencyTestHTTPServer(t, injected)
	status, headers, body := httpCall(t, baseURL, http.MethodGet, "/credentials", "any", "")
	if status != http.StatusUnauthorized || headers.Get("WWW-Authenticate") == "" {
		t.Fatalf("missing token credential path status=%d headers=%v body=%s", status, headers, body)
	}
	status, _, body = httpCall(t, baseURL, http.MethodGet, "/capabilities", "any", "")
	if status != http.StatusUnauthorized {
		t.Fatalf("missing token normal path status=%d body=%s", status, body)
	}
}

func TestHTTPServerUsesInjectedSplitObserverWithoutDefaultConstruction(t *testing.T) {
	observer := service.NewAWGSplitObserverWithPaths("", "")
	srv := NewServer(ServerConfig{SplitObserver: observer}, nil)
	if srv.split != observer {
		t.Fatalf("server split observer = %p, want injected %p", srv.split, observer)
	}
	bare := NewServer(ServerConfig{}, nil)
	if bare.split != nil {
		t.Fatalf("server constructed a default split observer outside cmd: %p", bare.split)
	}
}
