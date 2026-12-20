package http

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"avari-server-gate/internal/domain"
	"avari-server-gate/internal/service"
)

type mockMitaCtrl struct {
	installed     bool
	version       string
	systemdActive bool
	proxyRunning  bool
}

func (m *mockMitaCtrl) IsInstalled() bool                  { return m.installed }
func (m *mockMitaCtrl) GetVersion() (string, error)        { return m.version, nil }
func (m *mockMitaCtrl) IsSystemdActive() bool              { return m.systemdActive }
func (m *mockMitaCtrl) GetMitaStatus() (bool, bool, error) { return true, m.proxyRunning, nil }
func (m *mockMitaCtrl) ReplaceConfig(string) error         { return nil }
func (m *mockMitaCtrl) Start() error                       { m.proxyRunning = true; return nil }
func (m *mockMitaCtrl) Stop() error                        { m.proxyRunning = false; return nil }
func (m *mockMitaCtrl) Reload() error                      { return nil }
func (m *mockMitaCtrl) Restart() error                     { m.proxyRunning = true; return nil }
func (m *mockMitaCtrl) StartSystemd() error                { m.systemdActive = true; return nil }
func (m *mockMitaCtrl) StopSystemd() error                 { m.systemdActive = false; return nil }

func setupTestServer(t *testing.T) (*Server, *Client, string) {
	tmpDir := t.TempDir()
	confPath := filepath.Join(tmpDir, "server_config.json")
	initial := `{
    "portBindings": [{"port": 28443, "protocol": "TCP"}],
    "users": [{"name": "admin@test", "hashedPassword": "abcd"}],
    "loggingLevel": "INFO",
    "mtu": 1400
}`
	_ = os.WriteFile(confPath, []byte(initial), 0600)

	cfgMgr := domain.NewConfigManager(confPath)
	ctrl := &mockMitaCtrl{installed: true, version: "3.38.0", systemdActive: true, proxyRunning: true}
	installer := service.NewInstallerService(ctrl)
	logsSvc := &service.LogsService{}
	adminSvc := service.NewAdminService(cfgMgr, ctrl, installer, logsSvc, "1.0.0", "test")

	token := "test-secret-token-1234567890abcdef"
	srv := NewServer(ServerConfig{
		Addr:       "127.0.0.1:0",
		TokenValue: token,
	}, adminSvc)

	// Use httptest.Server for actual network calls
	ts := httptest.NewServer(srv.loggingAndLimitMiddleware(srv.authMiddleware(srv.mux)))
	t.Cleanup(ts.Close)

	client := NewClient(ts.URL+"/v1", token)
	return srv, client, token
}

func TestAuthMiddleware(t *testing.T) {
	_, client, _ := setupTestServer(t)
	ctx := context.Background()

	// 1. Success with valid token
	status, err := client.GetStatus(ctx)
	if err != nil {
		t.Fatalf("expected success with valid token: %v", err)
	}
	if !status.Mita.Installed {
		t.Errorf("expected mita installed")
	}

	// 2. Failure with invalid token
	badClient := NewClient(client.BaseURL, "invalid-token")
	_, err = badClient.GetStatus(ctx)
	if err == nil {
		t.Fatalf("expected error with invalid token, got nil")
	}

	// 3. Failure with empty token
	noTokenClient := NewClient(client.BaseURL, "")
	_, err = noTokenClient.GetStatus(ctx)
	if err == nil {
		t.Fatalf("expected error with empty token, got nil")
	}
}

func TestHTTP_ConfigAndConflict(t *testing.T) {
	_, client, _ := setupTestServer(t)
	ctx := context.Background()

	// GET config
	cfg, err := client.GetConfig(ctx)
	if err != nil {
		t.Fatalf("GetConfig: %v", err)
	}
	if cfg.Revision == "" {
		t.Fatalf("expected non-empty revision")
	}

	// Preview config
	preview, err := client.PreviewConfig(ctx, map[string]any{
		"portBindings": []any{map[string]any{"port": float64(30000), "protocol": "TCP"}},
	})
	if err != nil {
		t.Fatalf("PreviewConfig: %v", err)
	}
	if !preview.Valid || preview.Diff == "" {
		t.Errorf("preview invalid or empty diff: %+v", preview)
	}

	// Apply config with correct revision
	candMap := map[string]any{
		"portBindings": []any{map[string]any{"port": float64(30000), "protocol": "TCP"}},
		"users":        []any{map[string]any{"name": "admin@test", "hashedPassword": "abcd"}},
		"loggingLevel": "INFO",
		"mtu":          float64(1400),
	}
	applyRes, err := client.ApplyConfig(ctx, cfg.Revision, candMap)
	if err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	if !applyRes.Success || applyRes.Revision == "" {
		t.Errorf("unexpected apply result: %+v", applyRes)
	}

	// Conflict: apply again with stale revision
	_, err = client.ApplyConfig(ctx, cfg.Revision, candMap)
	if err == nil {
		t.Fatalf("expected conflict 409 error with stale revision, got nil")
	}
}

func TestHTTP_UserLifecycleAndExport(t *testing.T) {
	_, client, _ := setupTestServer(t)
	ctx := context.Background()

	// Add user
	rev, err := client.AddUser(ctx, "newuser@mieru.io", "StrongSecretPass!")
	if err != nil {
		t.Fatalf("AddUser: %v", err)
	}
	if rev == "" {
		t.Errorf("expected non-empty revision")
	}

	// List users
	users, err := client.ListUsers(ctx)
	if err != nil {
		t.Fatalf("ListUsers: %v", err)
	}
	if len(users) != 2 {
		t.Errorf("expected 2 users, got %d", len(users))
	}

	// Export profile with correct password
	profile, err := client.ExportProfile(ctx, "newuser@mieru.io", "StrongSecretPass!", "31.58.213.192", 28443)
	if err != nil {
		t.Fatalf("ExportProfile failed: %v", err)
	}
	if profile.Username != "newuser@mieru.io" || profile.Password != "StrongSecretPass!" || profile.Server != "31.58.213.192" {
		t.Errorf("unexpected profile: %+v", profile)
	}

	// Export profile with wrong password must fail with 401
	_, err = client.ExportProfile(ctx, "newuser@mieru.io", "WrongPassword", "31.58.213.192", 28443)
	if err == nil {
		t.Fatalf("expected export to fail with wrong password, got nil")
	}

	// Reset password
	_, err = client.ResetUserPassword(ctx, "newuser@mieru.io", "UpdatedPass999")
	if err != nil {
		t.Fatalf("ResetUserPassword: %v", err)
	}

	// Export with updated pass
	_, err = client.ExportProfile(ctx, "newuser@mieru.io", "UpdatedPass999", "31.58.213.192", 28443)
	if err != nil {
		t.Fatalf("ExportProfile with updated pass failed: %v", err)
	}

	// Export bundle
	bundle, err := client.ExportBundle(ctx, "newuser@mieru.io", "UpdatedPass999", "31.58.213.192", 28443)
	if err != nil {
		t.Fatalf("ExportBundle failed: %v", err)
	}
	if len(bundle.Profiles) == 0 {
		t.Fatalf("expected at least 1 profile in bundle")
	}

	// Delete user
	_, err = client.DeleteUser(ctx, "newuser@mieru.io")
	if err != nil {
		t.Fatalf("DeleteUser: %v", err)
	}

	usersAfter, _ := client.ListUsers(ctx)
	if len(usersAfter) != 1 {
		t.Errorf("expected 1 user left, got %d", len(usersAfter))
	}
}

func TestHTTP_ServiceControlAndLogs(t *testing.T) {
	_, client, _ := setupTestServer(t)
	ctx := context.Background()

	// Control service
	res, err := client.ControlService(ctx, "stop")
	if err != nil {
		t.Fatalf("ControlService stop: %v", err)
	}
	if res.MitaRunning {
		t.Errorf("expected mita_running false")
	}

	res, err = client.ControlService(ctx, "start")
	if err != nil {
		t.Fatalf("ControlService start: %v", err)
	}
	if !res.MitaRunning {
		t.Errorf("expected mita_running true")
	}

	// Logs
	logs, err := client.GetLogs(ctx, 50)
	if err != nil {
		t.Fatalf("GetLogs: %v", err)
	}
	if len(logs) == 0 {
		t.Errorf("expected at least log message")
	}
}

type testHysteriaCtrl struct {
	installed bool
	cfg       *service.HysteriaConfig
}

func (m *testHysteriaCtrl) IsInstalled() bool           { return m.installed }
func (m *testHysteriaCtrl) GetVersion() (string, error) { return "v2.5.0", nil }
func (m *testHysteriaCtrl) IsSystemdActive() bool       { return m.installed }
func (m *testHysteriaCtrl) GetStatus() (*service.HysteriaStatus, error) {
	return &service.HysteriaStatus{Installed: m.installed, Version: "v2.5.0", Port: 8443}, nil
}
func (m *testHysteriaCtrl) GetConfig() (*service.HysteriaConfig, error) {
	if m.cfg != nil {
		return m.cfg, nil
	}
	return &service.HysteriaConfig{Port: 8443, Password: "test"}, nil
}
func (m *testHysteriaCtrl) SaveConfig(cfg *service.HysteriaConfig) error {
	m.cfg = cfg
	return nil
}
func (m *testHysteriaCtrl) Start() error   { return nil }
func (m *testHysteriaCtrl) Stop() error    { return nil }
func (m *testHysteriaCtrl) Restart() error { return nil }
func (m *testHysteriaCtrl) Install(string) (string, error) {
	m.installed = true
	return "v2.5.0", nil
}
func (m *testHysteriaCtrl) ExportClient(serverIP string) (*service.HysteriaClientExport, error) {
	return &service.HysteriaClientExport{
		URI:        "hysteria2://test@127.0.0.1:8443/?insecure=1&sni=bing.com#Hysteria2",
		ConfigYAML: "server: 127.0.0.1:8443",
		ServerIP:   serverIP,
		Port:       8443,
		SNI:        "bing.com",
		Password:   "test",
	}, nil
}

type testAmneziaWGCtrl struct {
	installed      bool
	clients        map[string]*service.AmneziaWGClient
	installResult  *service.AmneziaWGInstallResult
	installErr     error
	statusOverride *service.AmneziaWGStatus
}

func (m *testAmneziaWGCtrl) IsInstalled() bool     { return m.installed }
func (m *testAmneziaWGCtrl) IsSystemdActive() bool { return m.installed }
func (m *testAmneziaWGCtrl) GetStatus() (*service.AmneziaWGStatus, error) {
	if m.statusOverride != nil {
		return m.statusOverride, nil
	}
	var list []string
	for k := range m.clients {
		list = append(list, k)
	}
	return &service.AmneziaWGStatus{
		Installed:    m.installed,
		Interface:    "awg0",
		Port:         51820,
		Protocol:     "3.1",
		ClientsCount: len(list),
		Clients:      list,
	}, nil
}
func (m *testAmneziaWGCtrl) Install(port int, protocol string) (*service.AmneziaWGInstallResult, error) {
	if m.installErr != nil {
		return m.installResult, m.installErr
	}
	if m.installResult != nil {
		return m.installResult, nil
	}
	m.installed = true
	return &service.AmneziaWGInstallResult{
		Success: true,
		Message: "Installed",
		Phase:   service.AWGInstallPhaseInstalled,
	}, nil
}
func (m *testAmneziaWGCtrl) AddClient(name string) (*service.AmneziaWGClient, error) {
	c := &service.AmneziaWGClient{Name: name, ConfigContent: "[Interface]\nPrivateKey = abcd"}
	m.clients[name] = c
	return c, nil
}
func (m *testAmneziaWGCtrl) GetClient(name string) (*service.AmneziaWGClient, error) {
	if c, ok := m.clients[name]; ok {
		return c, nil
	}
	return nil, service.ErrAWGClientNotFound
}
func (m *testAmneziaWGCtrl) DeleteClient(name string) error {
	if _, ok := m.clients[name]; !ok {
		return service.ErrAWGClientNotFound
	}
	delete(m.clients, name)
	return nil
}
func (m *testAmneziaWGCtrl) ListClients() ([]string, error) {
	var list []string
	for k := range m.clients {
		list = append(list, k)
	}
	return list, nil
}
func (m *testAmneziaWGCtrl) Start() error   { return nil }
func (m *testAmneziaWGCtrl) Stop() error    { return nil }
func (m *testAmneziaWGCtrl) Restart() error { return nil }

type testVlessCtrl struct {
	installed     bool
	systemdActive bool
	cfg           *service.VlessConfig
}

func (m *testVlessCtrl) IsInstalled() bool     { return m.installed }
func (m *testVlessCtrl) IsSystemdActive() bool { return m.systemdActive }
func (m *testVlessCtrl) GetStatus() (*service.VlessStatus, error) {
	return &service.VlessStatus{
		Installed:     m.installed,
		Version:       "1.8.24",
		SystemdActive: m.systemdActive,
		Port:          443,
		SNI:           "dl.google.com",
		Configured:    m.cfg != nil,
		PublicKey:     "test-reality-pubkey",
	}, nil
}
func (m *testVlessCtrl) Install() error {
	m.installed = true
	return nil
}
func (m *testVlessCtrl) GetConfig() (*service.VlessConfig, error) {
	if m.cfg != nil {
		return m.cfg, nil
	}
	return &service.VlessConfig{
		Port:        443,
		UUID:        "test-uuid-9999",
		PrivateKey:  "test-privkey",
		PublicKey:   "test-reality-pubkey",
		ShortID:     "0123456789abcdef",
		SNI:         "dl.google.com",
		Flow:        "xtls-rprx-vision",
		Fingerprint: "chrome",
	}, nil
}
func (m *testVlessCtrl) SaveConfig(cfg *service.VlessConfig) error {
	m.cfg = cfg
	return nil
}
func (m *testVlessCtrl) Start() error {
	m.systemdActive = true
	return nil
}
func (m *testVlessCtrl) Stop() error {
	m.systemdActive = false
	return nil
}
func (m *testVlessCtrl) Restart() error {
	m.systemdActive = true
	return nil
}
func (m *testVlessCtrl) GenerateKeys() (string, string, string, error) {
	return "test-privkey", "test-reality-pubkey", "0123456789abcdef", nil
}
func (m *testVlessCtrl) ExportClient(username, serverHost string) (*service.VlessClientExport, error) {
	return &service.VlessClientExport{
		URI:         "vless://test-uuid-9999@" + serverHost + ":443?security=reality&encryption=none&pbk=test-reality-pubkey&fp=chrome&sni=dl.google.com&sid=0123456789abcdef&flow=xtls-rprx-vision#" + username,
		ConfigJSON:  `{"protocol_type":"vless"}`,
		ServerHost:  serverHost,
		Port:        443,
		UUID:        "test-uuid-9999",
		PublicKey:   "test-reality-pubkey",
		ShortID:     "0123456789abcdef",
		SNI:         "dl.google.com",
		Flow:        "xtls-rprx-vision",
		Fingerprint: "chrome",
	}, nil
}

func TestHTTP_ProtocolsLifecycle(t *testing.T) {
	srv, client, _ := setupTestServer(t)
	ctx := context.Background()

	hyMock := &testHysteriaCtrl{}
	awgMock := &testAmneziaWGCtrl{clients: make(map[string]*service.AmneziaWGClient)}
	vlessMock := &testVlessCtrl{}
	srv.adminSvc.SetHysteriaController(hyMock)
	srv.adminSvc.SetAmneziaWGController(awgMock)
	srv.adminSvc.SetVlessController(vlessMock)

	// 1. Install Hysteria
	ver, err := client.InstallHysteria(ctx, "")
	if err != nil {
		t.Fatalf("InstallHysteria: %v", err)
	}
	if ver != "v2.5.0" {
		t.Errorf("expected version v2.5.0, got %s", ver)
	}

	// 2. Configure Hysteria
	err = client.SaveHysteriaConfig(ctx, &service.HysteriaConfig{
		Port:          8443,
		Password:      "test_pass_888",
		MasqueradeURL: "https://bing.com",
	})
	if err != nil {
		t.Fatalf("SaveHysteriaConfig: %v", err)
	}

	// 3. Export Hysteria
	exp, err := client.ExportHysteria(ctx)
	if err != nil {
		t.Fatalf("ExportHysteria: %v", err)
	}
	if exp.Port != 8443 || exp.URI == "" {
		t.Errorf("unexpected export: %+v", exp)
	}

	// 4. Install AmneziaWG
	awgRes, err := client.InstallAmneziaWG(ctx, 51820, "3.1")
	if err != nil {
		t.Fatalf("InstallAmneziaWG: %v", err)
	}
	if !awgRes.Success || awgRes.Message == "" || awgRes.Phase != service.AWGInstallPhaseInstalled {
		t.Errorf("unexpected install result: %+v", awgRes)
	}

	// 5. Add AmneziaWG client
	cl, err := client.AddAmneziaWGClient(ctx, "tablet")
	if err != nil {
		t.Fatalf("AddAmneziaWGClient: %v", err)
	}
	if cl.Name != "tablet" {
		t.Errorf("unexpected client name: %s", cl.Name)
	}

	// 6. List and get AmneziaWG client
	clients, err := client.ListAmneziaWGClients(ctx)
	if err != nil {
		t.Fatalf("ListAmneziaWGClients: %v", err)
	}
	if len(clients) != 1 || clients[0] != "tablet" {
		t.Errorf("unexpected clients list: %+v", clients)
	}

	clGet, err := client.GetAmneziaWGClient(ctx, "tablet")
	if err != nil {
		t.Fatalf("GetAmneziaWGClient: %v", err)
	}
	if clGet.ConfigContent == "" {
		t.Errorf("expected config content")
	}

	if err := client.DeleteAmneziaWGClient(ctx, "tablet"); err != nil {
		t.Fatalf("DeleteAmneziaWGClient: %v", err)
	}
	if _, err := client.GetAmneziaWGClient(ctx, "tablet"); err == nil {
		t.Fatal("deleted AmneziaWG client is still available")
	}

	// 7. Install VLESS
	vlessMsg, err := client.InstallVless(ctx)
	if err != nil {
		t.Fatalf("InstallVless: %v", err)
	}
	if vlessMsg == "" || !vlessMock.installed {
		t.Errorf("expected vless installed")
	}

	// 8. Get VLESS status
	vst, err := client.GetVlessStatus(ctx)
	if err != nil {
		t.Fatalf("GetVlessStatus: %v", err)
	}
	if !vst.Installed {
		t.Errorf("expected vless status installed")
	}

	// 9. Save VLESS config
	err = client.SaveVlessConfig(ctx, &service.VlessConfig{
		Port: 443,
		SNI:  "dl.google.com",
	})
	if err != nil {
		t.Fatalf("SaveVlessConfig: %v", err)
	}

	// 10. Get VLESS config
	vcfg, err := client.GetVlessConfig(ctx)
	if err != nil {
		t.Fatalf("GetVlessConfig: %v", err)
	}
	if vcfg.Port != 443 {
		t.Errorf("expected vless port 443, got %d", vcfg.Port)
	}

	// 11. Service control
	if err := client.ControlVless(ctx, "restart"); err != nil {
		t.Fatalf("ControlVless failed: %v", err)
	}

	// 12. Export VLESS
	vexi, err := client.ExportVless(ctx, "alice", "198.51.100.1")
	if err != nil {
		t.Fatalf("ExportVless failed: %v", err)
	}
	if vexi.Port != 443 || vexi.ServerHost != "198.51.100.1" || !strings.Contains(vexi.URI, "vless://") {
		t.Errorf("unexpected vless export: %+v", vexi)
	}
}

func TestAWGExportNoStore(t *testing.T) {
	srv, _, _ := setupTestServer(t)
	srv.adminSvc.SetAmneziaWGController(&testAmneziaWGCtrl{clients: make(map[string]*service.AmneziaWGClient)})
	for _, method := range []string{"POST", "GET"} {
		r := httptest.NewRequest(method, "/v1/amneziawg/clients", strings.NewReader(`{"name":"tablet"}`))
		w := httptest.NewRecorder()
		if method == "POST" {
			srv.handleAddAmneziaWGClient(w, r)
		} else {
			r.SetPathValue("name", "tablet")
			srv.handleGetAmneziaWGClient(w, r)
		}
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s export status %d or missing no-store", method, w.Code)
		}
	}
}
