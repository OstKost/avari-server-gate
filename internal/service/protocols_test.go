package service

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

type mockHysteriaCtrl struct {
	installed     bool
	systemdActive bool
	cfg           *HysteriaConfig
}

func (m *mockHysteriaCtrl) IsInstalled() bool           { return m.installed }
func (m *mockHysteriaCtrl) GetVersion() (string, error) { return "v2.5.0", nil }
func (m *mockHysteriaCtrl) IsSystemdActive() bool       { return m.systemdActive }
func (m *mockHysteriaCtrl) GetStatus() (*HysteriaStatus, error) {
	return &HysteriaStatus{
		Installed:     m.installed,
		Version:       "v2.5.0",
		SystemdActive: m.systemdActive,
		Port:          8443,
		Configured:    m.cfg != nil,
	}, nil
}
func (m *mockHysteriaCtrl) GetConfig() (*HysteriaConfig, error) {
	if m.cfg != nil {
		return m.cfg, nil
	}
	return &HysteriaConfig{Port: 8443, Password: "test", MasqueradeURL: "https://bing.com"}, nil
}
func (m *mockHysteriaCtrl) SaveConfig(cfg *HysteriaConfig) error {
	m.cfg = cfg
	return nil
}
func (m *mockHysteriaCtrl) Start() error {
	m.systemdActive = true
	return nil
}
func (m *mockHysteriaCtrl) Stop() error {
	m.systemdActive = false
	return nil
}
func (m *mockHysteriaCtrl) Restart() error {
	m.systemdActive = true
	return nil
}
func (m *mockHysteriaCtrl) Install(string) (string, error) {
	m.installed = true
	return "v2.5.0", nil
}
func (m *mockHysteriaCtrl) ExportClient(serverIP string) (*HysteriaClientExport, error) {
	return &HysteriaClientExport{
		URI:        "hysteria2://test@127.0.0.1:8443/?insecure=1&sni=bing.com#Hysteria2",
		ConfigYAML: "server: 127.0.0.1:8443",
		ServerIP:   serverIP,
		Port:       8443,
		SNI:        "bing.com",
		Password:   "test",
	}, nil
}

type mockAmneziaWGCtrl struct {
	installed     bool
	systemdActive bool
	clients       map[string]*AmneziaWGClient
}

func (m *mockAmneziaWGCtrl) IsInstalled() bool     { return m.installed }
func (m *mockAmneziaWGCtrl) IsSystemdActive() bool { return m.systemdActive }
func (m *mockAmneziaWGCtrl) GetStatus() (*AmneziaWGStatus, error) {
	var list []string
	for k := range m.clients {
		list = append(list, k)
	}
	return &AmneziaWGStatus{
		Installed:     m.installed,
		SystemdActive: m.systemdActive,
		Interface:     "awg0",
		Port:          51820,
		Protocol:      "3.1",
		ClientsCount:  len(list),
		Clients:       list,
	}, nil
}
func (m *mockAmneziaWGCtrl) Install(port int, protocol string) (*AmneziaWGInstallResult, error) {
	m.installed = true
	return &AmneziaWGInstallResult{
		Success: true,
		Message: "Installed",
		Phase:   AWGInstallPhaseInstalled,
	}, nil
}
func (m *mockAmneziaWGCtrl) AddClient(name string) (*AmneziaWGClient, error) {
	c := &AmneziaWGClient{Name: name, ConfigContent: "[Interface]\nPrivateKey = abcd"}
	m.clients[name] = c
	return c, nil
}
func (m *mockAmneziaWGCtrl) GetClient(name string) (*AmneziaWGClient, error) {
	if c, ok := m.clients[name]; ok {
		return c, nil
	}
	return nil, ErrAWGClientNotFound
}
func (m *mockAmneziaWGCtrl) DeleteClient(name string) error {
	if _, ok := m.clients[name]; !ok {
		return ErrAWGClientNotFound
	}
	delete(m.clients, name)
	return nil
}
func (m *mockAmneziaWGCtrl) ListClients() ([]string, error) {
	var list []string
	for k := range m.clients {
		list = append(list, k)
	}
	return list, nil
}
func (m *mockAmneziaWGCtrl) Start() error {
	m.systemdActive = true
	return nil
}
func (m *mockAmneziaWGCtrl) Stop() error {
	m.systemdActive = false
	return nil
}
func (m *mockAmneziaWGCtrl) Restart() error {
	m.systemdActive = true
	return nil
}

func TestHysteriaCertGeneration(t *testing.T) {
	tmpDir := t.TempDir()
	certPath := filepath.Join(tmpDir, "server.crt")
	keyPath := filepath.Join(tmpDir, "server.key")

	err := GenerateSelfSignedCert(certPath, keyPath, "example.com")
	if err != nil {
		t.Fatalf("GenerateSelfSignedCert: %v", err)
	}

	if _, err := os.Stat(certPath); err != nil {
		t.Errorf("cert file not created: %v", err)
	}
	if _, err := os.Stat(keyPath); err != nil {
		t.Errorf("key file not created: %v", err)
	}
}

func TestAdminService_HysteriaAndAmneziaWG(t *testing.T) {
	svc, _, _ := setupTestAdmin(t)
	ctx := context.Background()

	hyMock := &mockHysteriaCtrl{installed: false}
	awgMock := &mockAmneziaWGCtrl{installed: false, clients: make(map[string]*AmneziaWGClient)}

	svc.SetHysteriaController(hyMock)
	svc.SetAmneziaWGController(awgMock)

	// Check status
	status, err := svc.GetStatus(ctx)
	if err != nil {
		t.Fatalf("GetStatus: %v", err)
	}
	if status.Hysteria.Installed || status.AmneziaWG.Installed {
		t.Errorf("expected protocols not installed initially")
	}

	// Install Hysteria
	ver, err := svc.InstallHysteria(ctx, "")
	if err != nil {
		t.Fatalf("InstallHysteria: %v", err)
	}
	if ver != "v2.5.0" || !hyMock.installed {
		t.Errorf("expected hysteria installed: ver=%s", ver)
	}

	// Configure Hysteria
	err = svc.SaveHysteriaConfig(ctx, &HysteriaConfig{
		Port:          8443,
		Password:      "Secret_Pass_123",
		MasqueradeURL: "https://bing.com",
	})
	if err != nil {
		t.Fatalf("SaveHysteriaConfig: %v", err)
	}

	// Export Hysteria
	export, err := svc.ExportHysteriaClient(ctx)
	if err != nil {
		t.Fatalf("ExportHysteriaClient: %v", err)
	}
	if export.Port != 8443 || export.URI == "" {
		t.Errorf("unexpected hysteria export: %+v", export)
	}

	// Install AmneziaWG
	_, err = svc.InstallAmneziaWG(ctx, 51820, "3.1")
	if err != nil {
		t.Fatalf("InstallAmneziaWG: %v", err)
	}
	if !awgMock.installed {
		t.Errorf("expected awg installed")
	}

	// Add AmneziaWG client
	client, err := svc.AddAmneziaWGClient(ctx, "phone-user")
	if err != nil {
		t.Fatalf("AddAmneziaWGClient: %v", err)
	}
	if client.Name != "phone-user" || client.ConfigContent == "" {
		t.Errorf("unexpected awg client: %+v", client)
	}

	// Check updated status
	status2, err := svc.GetStatus(ctx)
	if err != nil {
		t.Fatalf("GetStatus after install: %v", err)
	}
	if !status2.Hysteria.Installed || !status2.AmneziaWG.Installed {
		t.Errorf("expected both protocols installed in status: %+v", status2)
	}
	if status2.AmneziaWG.ClientsCount != 1 {
		t.Errorf("expected 1 awg client, got %d", status2.AmneziaWG.ClientsCount)
	}
}
