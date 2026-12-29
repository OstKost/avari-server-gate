package http

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"avari-server-gate/internal/service"
)

func TestHTTPServerDirectProtocolCapabilitiesFollowRegisteredAdapters(t *testing.T) {
	dir := t.TempDir()
	cfg := service.DefaultCredentialNodeConfig()
	cfg.Domain = "node.example.test"
	svc := service.NewCredentialService(
		service.NewCredentialStore(filepath.Join(dir, "credentials.json")),
		service.NewSystemCredentialAdapters(cfg, nil),
	)
	token := "test-direct-protocol-token-123456"
	srv := NewServer(ServerConfig{TokenValue: token, CredentialSvc: svc}, nil)
	baseURL := newDependencyTestHTTPServer(t, srv)

	status, _, body := httpCall(t, baseURL, http.MethodGet, "/capabilities", token, "")
	if status != http.StatusOK {
		t.Fatalf("capabilities status=%d body=%s", status, body)
	}
	var caps map[string]int
	if err := json.Unmarshal(body, &caps); err != nil {
		t.Fatal(err)
	}
	if caps["qeli_direct"] != service.QeliDirectV1 || caps["trusttunnel_direct"] != service.TrustTunnelDirectV1 {
		t.Fatalf("direct protocol capabilities = %+v", caps)
	}
}
