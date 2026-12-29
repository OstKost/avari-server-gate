package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type vlessClientTestController struct {
	*mockVlessCtrl
	clients map[string]*VlessClient
	err     error
}

func (c *vlessClientTestController) ListVlessClients() ([]string, error) {
	if c.err != nil {
		return nil, c.err
	}
	var names []string
	for name := range c.clients {
		names = append(names, name)
	}
	return names, nil
}

func (c *vlessClientTestController) GetVlessClient(name string) (*VlessClient, error) {
	if c.err != nil {
		return nil, c.err
	}
	client, ok := c.clients[name]
	if !ok {
		return nil, ErrVlessClientNotFound
	}
	return client, nil
}

func (c *vlessClientTestController) AddVlessClient(name string) (*VlessClient, error) {
	if c.err != nil {
		return nil, c.err
	}
	client := &VlessClient{Name: name, UUID: "test-uuid"}
	c.clients[name] = client
	return client, nil
}

func (c *vlessClientTestController) DeleteVlessClient(name string) error {
	if c.err != nil {
		return c.err
	}
	if _, ok := c.clients[name]; !ok {
		return ErrVlessClientNotFound
	}
	delete(c.clients, name)
	return nil
}

func TestAdminFacadeDependenciesAndLogs(t *testing.T) {
	svc, _, _ := setupTestAdmin(t)
	ctx := context.Background()

	if svc.CredentialService() != nil || svc.CascadeController() != nil {
		t.Fatal("optional dependencies should start nil")
	}
	cascadeCtrl := &CascadeController{}
	credStore := NewCredentialStore(filepath.Join(t.TempDir(), "credentials.json"))
	credSvc := NewCredentialService(credStore, nil)
	svc.SetCascadeController(cascadeCtrl)
	if svc.CascadeController() != cascadeCtrl {
		t.Fatal("SetCascadeController did not retain controller")
	}
	svc.mu.Lock()
	svc.credentialSvc = credSvc
	svc.mu.Unlock()
	if svc.CredentialService() != credSvc {
		t.Fatal("CredentialService accessor mismatch")
	}

	logs, err := svc.GetLogs(ctx, 5)
	if err != nil || len(logs) != 1 || !strings.Contains(logs[0], "journalctl") {
		t.Fatalf("GetLogs without journalctl = %v, %v", logs, err)
	}

	if _, err := svc.InstallMita(ctx, filepath.Join(t.TempDir(), "missing.deb")); err == nil {
		t.Fatal("InstallMita accepted missing deb")
	}

	minimal := NewAdminServiceWithDependencies(AdminDependencies{})
	if minimal.version != "1.0.0" || minimal.commit != "dev" || minimal.configPath != "" {
		t.Fatalf("minimal defaults = %+v", minimal)
	}
}

func TestAdminHysteriaFacade(t *testing.T) {
	svc, _, _ := setupTestAdmin(t)
	ctx := context.Background()
	hy := &mockHysteriaCtrl{installed: true, cfg: &HysteriaConfig{Port: 8443, Password: "test", MasqueradeURL: "https://bing.com"}}
	svc.SetHysteriaController(hy)

	cfg, err := svc.GetHysteriaConfig(ctx)
	if err != nil || cfg.Port != 8443 {
		t.Fatalf("GetHysteriaConfig = %+v, %v", cfg, err)
	}
	for _, action := range []string{"start", "stop", "restart"} {
		if err := svc.ControlHysteriaService(ctx, action); err != nil {
			t.Fatalf("ControlHysteriaService(%s): %v", action, err)
		}
	}
	if err := svc.ControlHysteriaService(ctx, "invalid"); err == nil {
		t.Fatal("invalid hysteria action accepted")
	}
	svc.SetHysteriaController(nil)
	if _, err := svc.GetHysteriaConfig(ctx); err == nil {
		t.Fatal("nil hysteria controller returned config")
	}
	if err := svc.SaveHysteriaConfig(ctx, &HysteriaConfig{}); err == nil {
		t.Fatal("nil hysteria controller saved config")
	}
	if err := svc.ControlHysteriaService(ctx, "start"); err == nil {
		t.Fatal("nil hysteria controller accepted action")
	}
	if _, err := svc.ExportHysteriaClient(ctx); err == nil {
		t.Fatal("nil hysteria controller exported client")
	}
}

func TestAdminAmneziaWGFacade(t *testing.T) {
	svc, _, _ := setupTestAdmin(t)
	ctx := context.Background()
	awg := &mockAmneziaWGCtrl{installed: true, clients: map[string]*AmneziaWGClient{"alice": {Name: "alice", ConfigContent: "[Interface]\nPrivateKey = test"}}}
	svc.SetAmneziaWGController(awg)

	status, err := svc.GetAmneziaWGStatus(ctx)
	if err != nil || !status.Installed || status.ClientsCount != 1 {
		t.Fatalf("GetAmneziaWGStatus = %+v, %v", status, err)
	}
	client, err := svc.GetAmneziaWGClient(ctx, "alice")
	if err != nil || client.Name != "alice" {
		t.Fatalf("GetAmneziaWGClient = %+v, %v", client, err)
	}
	names, err := svc.ListAmneziaWGClients(ctx)
	if err != nil || len(names) != 1 || names[0] != "alice" {
		t.Fatalf("ListAmneziaWGClients = %v, %v", names, err)
	}
	for _, action := range []string{"start", "stop", "restart"} {
		if err := svc.ControlAmneziaWGService(ctx, action); err != nil {
			t.Fatalf("ControlAmneziaWGService(%s): %v", action, err)
		}
	}
	if err := svc.ControlAmneziaWGService(ctx, "invalid"); err == nil {
		t.Fatal("invalid AWG action accepted")
	}
	if err := svc.DeleteAmneziaWGClient(ctx, "alice"); err != nil {
		t.Fatalf("DeleteAmneziaWGClient: %v", err)
	}
	if _, err := svc.GetAmneziaWGClient(ctx, "alice"); !errors.Is(err, ErrAWGClientNotFound) {
		t.Fatalf("deleted client error = %v", err)
	}

	svc.SetAmneziaWGController(nil)
	if _, err := svc.InstallAmneziaWG(ctx, 51820, "3.1"); err == nil {
		t.Fatal("nil AWG controller installed")
	}
	if _, err := svc.GetAmneziaWGStatus(ctx); err == nil {
		t.Fatal("nil AWG controller returned status")
	}
	if _, err := svc.AddAmneziaWGClient(ctx, "bob"); err == nil {
		t.Fatal("nil AWG controller added client")
	}
	if _, err := svc.GetAmneziaWGClient(ctx, "bob"); err == nil {
		t.Fatal("nil AWG controller returned client")
	}
	if err := svc.DeleteAmneziaWGClient(ctx, "bob"); err == nil {
		t.Fatal("nil AWG controller deleted client")
	}
	if _, err := svc.ListAmneziaWGClients(ctx); err == nil {
		t.Fatal("nil AWG controller listed clients")
	}
	if err := svc.ControlAmneziaWGService(ctx, "start"); err == nil {
		t.Fatal("nil AWG controller accepted action")
	}
}

func TestAdminVlessClientFacadeAndMigrationErrors(t *testing.T) {
	svc, _, _ := setupTestAdmin(t)
	ctx := context.Background()

	ctrl := &vlessClientTestController{
		mockVlessCtrl: &mockVlessCtrl{installed: true, cfg: &VlessConfig{Port: 443}},
		clients:       map[string]*VlessClient{},
	}
	svc.SetVlessController(ctrl)
	added, err := svc.AddVlessClient(ctx, "alice")
	if err != nil || added.Name != "alice" {
		t.Fatalf("AddVlessClient = %+v, %v", added, err)
	}
	if got, err := svc.GetVlessClient(ctx, "alice"); err != nil || got.UUID != "test-uuid" {
		t.Fatalf("GetVlessClient = %+v, %v", got, err)
	}
	if names, err := svc.ListVlessClients(ctx); err != nil || len(names) != 1 || names[0] != "alice" {
		t.Fatalf("ListVlessClients = %v, %v", names, err)
	}
	if err := svc.DeleteVlessClient(ctx, "alice"); err != nil {
		t.Fatalf("DeleteVlessClient: %v", err)
	}
	if _, err := svc.GetVlessClient(ctx, "alice"); !errors.Is(err, ErrVlessClientNotFound) {
		t.Fatalf("deleted client error = %v", err)
	}

	status, err := svc.GetVlessStatus(ctx)
	if err != nil || !status.Installed {
		t.Fatalf("GetVlessStatus = %+v, %v", status, err)
	}
	cfg, err := svc.GetVlessConfig(ctx)
	if err != nil || cfg.Port != 443 {
		t.Fatalf("GetVlessConfig = %+v, %v", cfg, err)
	}
	if err := svc.ControlVlessService(ctx, "stop"); err != nil {
		t.Fatalf("ControlVlessService stop: %v", err)
	}
	if err := svc.ControlVlessService(ctx, "invalid"); err == nil {
		t.Fatal("invalid VLESS action accepted")
	}

	// Controllers without the optional client interface fail closed.
	base := &mockVlessCtrl{installed: true}
	svc.SetVlessController(base)
	if _, err := svc.ListVlessClients(ctx); err == nil {
		t.Fatal("client listing succeeded on unsupported controller")
	}
	if _, err := svc.GetVlessClient(ctx, "alice"); err == nil {
		t.Fatal("client get succeeded on unsupported controller")
	}
	if _, err := svc.AddVlessClient(ctx, "alice"); err == nil {
		t.Fatal("client add succeeded on unsupported controller")
	}
	if err := svc.DeleteVlessClient(ctx, "alice"); err == nil {
		t.Fatal("client delete succeeded on unsupported controller")
	}

	if _, err := svc.PrepareVlessMigration(ctx, "/tmp/other.json"); !errors.Is(err, ErrMigrationSource) {
		t.Fatalf("unsupported migration source = %v", err)
	}
	if _, err := svc.PrepareVlessMigration(ctx, "avari-keys-legacy"); err == nil {
		t.Fatal("migration preparation succeeded without concrete VLESS controller")
	}

	svc.SetVlessController(nil)
	if _, err := svc.InstallVless(ctx); err == nil {
		t.Fatal("nil VLESS controller installed")
	}
	if _, err := svc.GetVlessStatus(ctx); err == nil {
		t.Fatal("nil VLESS controller returned status")
	}
	if _, err := svc.GetVlessConfig(ctx); err == nil {
		t.Fatal("nil VLESS controller returned config")
	}
	if err := svc.SaveVlessConfig(ctx, &VlessConfig{}); err == nil {
		t.Fatal("nil VLESS controller saved config")
	}
	if err := svc.ControlVlessService(ctx, "start"); err == nil {
		t.Fatal("nil VLESS controller accepted action")
	}
	if _, err := svc.ExportVlessClient(ctx, "bob", ""); err == nil {
		t.Fatal("nil VLESS controller exported client")
	}
}

func TestAdminBundleIncludesConfiguredProtocols(t *testing.T) {
	svc, _, _ := setupTestAdmin(t)
	ctx := context.Background()
	if _, err := svc.AddUser(ctx, "bundle@local", "BundlePass123!", nil, nil); err != nil {
		t.Fatalf("AddUser: %v", err)
	}
	hy := &mockHysteriaCtrl{installed: true, cfg: &HysteriaConfig{Port: 8443, Password: "test", MasqueradeURL: "https://bing.com"}}
	awg := &mockAmneziaWGCtrl{installed: true, clients: map[string]*AmneziaWGClient{"bundle@local": {Name: "bundle@local", ConfigContent: "[Interface]\nPrivateKey = test"}}}
	svc.SetHysteriaController(hy)
	svc.SetAmneziaWGController(awg)
	svc.SetVlessController(&mockVlessCtrl{installed: true})

	bundle, err := svc.ExportMultiProtocolBundle(ctx, "bundle@local", "BundlePass123!", "203.0.113.1", 28443)
	if err != nil {
		t.Fatalf("ExportMultiProtocolBundle: %v", err)
	}
	seen := map[string]bool{}
	for _, profile := range bundle.Profiles {
		protocol, _ := profile.Profile["protocol_type"].(string)
		seen[protocol] = true
	}
	for _, protocol := range []string{"mieru", "hysteria2", "amnezia_wg", "vless"} {
		if !seen[protocol] {
			t.Fatalf("bundle missing protocol %s: %+v", protocol, seen)
		}
	}
}

func TestLogsSanitizeAndRead(t *testing.T) {
	authLine := "Authorization: Bearer secret-token"
	sanitizedAuth := SanitizeLogLine(authLine)
	if strings.Contains(sanitizedAuth, "secret-token") || !strings.Contains(sanitizedAuth, "[REDACTED]") {
		t.Fatalf("authorization header survived sanitization: %q", sanitizedAuth)
	}
	secretLine := "password=supersecret " + strings.Repeat("a", 64)
	sanitizedSecret := SanitizeLogLine(secretLine)
	if strings.Contains(sanitizedSecret, "supersecret") || strings.Contains(sanitizedSecret, strings.Repeat("a", 64)) {
		t.Fatalf("secret survived sanitization: %q", sanitizedSecret)
	}
	if !strings.Contains(sanitizedSecret, "[REDACTED]") || !strings.Contains(sanitizedSecret, "[HASH_REDACTED]") {
		t.Fatalf("sanitized line lacks markers: %q", sanitizedSecret)
	}

	dir := t.TempDir()
	okScript := filepath.Join(dir, "journalctl-ok")
	if err := os.WriteFile(okScript, []byte("#!/bin/sh\necho 'line one token=abcdef123456'\necho 'Authorization: Bearer abcdef123456'\n"), 0755); err != nil {
		t.Fatal(err)
	}
	failScript := filepath.Join(dir, "journalctl-fail")
	if err := os.WriteFile(failScript, []byte("#!/bin/sh\nexit 1\n"), 0755); err != nil {
		t.Fatal(err)
	}

	logs, err := (&LogsService{JournalctlPath: okScript}).GetRecentLogs(0)
	if err != nil || len(logs) != 2 {
		t.Fatalf("GetRecentLogs success = %v, %v", logs, err)
	}
	for _, entry := range logs {
		if strings.Contains(entry, "abcdef123456") {
			t.Fatalf("journals leaked token: %q", entry)
		}
	}
	logs, err = (&LogsService{JournalctlPath: failScript}).GetRecentLogs(10000)
	if err != nil || len(logs) != 1 || !strings.Contains(logs[0], "No systemd logs") {
		t.Fatalf("GetRecentLogs failure = %v, %v", logs, err)
	}
	if NewLogsService() == nil {
		t.Fatal("NewLogsService returned nil")
	}
}

func TestFacadeWrappersForwardSafely(t *testing.T) {
	dir := t.TempDir()
	if err := ValidateCredentialNodeDomain("node.example.test"); err != nil {
		t.Fatalf("ValidateCredentialNodeDomain: %v", err)
	}
	if err := ValidateCredentialNodeDomain(""); err == nil {
		t.Fatal("empty credential node domain accepted")
	}
	cfg := DefaultCredentialNodeConfig()
	if NewSystemCredentialService(cfg, nil) == nil {
		t.Fatal("NewSystemCredentialService returned nil")
	}
	credStore := NewCredentialStore(filepath.Join(dir, "credentials.json"))
	credSvc := NewCredentialService(credStore, nil)
	if NewUsageCollector(filepath.Join(dir, "usage.json"), credSvc, nil, cfg) == nil {
		t.Fatal("NewUsageCollector returned nil")
	}

	store := NewCascadeStore(filepath.Join(dir, "cascades.json"))
	if store == nil {
		t.Fatal("NewCascadeStore returned nil")
	}
	ctrl := NewCascadeController(store, nil)
	if ctrl == nil || NewCascadeMonitor(ctrl) == nil {
		t.Fatal("cascade facade constructors returned nil")
	}
	if NewSystemCascadeProbe() == nil || NewSystemCascadeActuator() == nil {
		t.Fatal("system cascade constructors returned nil")
	}
	if NewAWGSplitObserver() == nil || NewAWGSplitObserverWithPaths(filepath.Join(dir, "status.json"), filepath.Join(dir, "actuator.json")) == nil {
		t.Fatal("AWG split observer constructors returned nil")
	}
	if DefaultCascadeHealthPolicy().IntervalSeconds == 0 || DefaultCascadeSplitPolicy().Version == 0 {
		t.Fatal("default cascade policies missing version")
	}
	if _, err := EvaluateCascadeSplit(DefaultCascadeSplitPolicy(), CascadeDestination{Domain: "example.test"}); err != nil {
		t.Fatalf("EvaluateCascadeSplit: %v", err)
	}

	journal := filepath.Join(dir, "migration.json")
	entry := MigrationJournal{PlanID: "plan", Phase: "prepared"}
	if err := WriteMigrationJournal(journal, entry); err != nil {
		t.Fatalf("WriteMigrationJournal: %v", err)
	}
	got, err := ReadMigrationJournal(journal)
	if err != nil || got.PlanID != entry.PlanID || got.Phase != entry.Phase {
		t.Fatalf("ReadMigrationJournal = %+v, %v", got, err)
	}
	if ConfiguredAWGInstallTimeout() <= 0 {
		t.Fatal("ConfiguredAWGInstallTimeout must be positive")
	}

	sample := filepath.Join(dir, "sample.deb")
	if err := os.WriteFile(sample, []byte("sample"), 0600); err != nil {
		t.Fatal(err)
	}
	sum := "8c8d3c5e9d2b8db6b6c7f1f2d9b3c5f9b1e7a5d3c9f3a1b7d5e9c3f1a7b5d9e3"
	if match, _, err := VerifyFileSHA256(sample, sum); err != nil || match {
		t.Fatalf("VerifyFileSHA256 = %v, %v", match, err)
	}
	if NewSystemMitaController() == nil || NewSystemHysteriaController() == nil || NewSystemAmneziaWGController() == nil || NewSystemVlessController() == nil {
		t.Fatal("system protocol controller constructor returned nil")
	}
	priv, pub, shortID, err := GenerateVlessKeys()
	if err != nil || priv == "" || pub == "" || shortID == "" {
		t.Fatalf("GenerateVlessKeys = %q %q %q %v", priv, pub, shortID, err)
	}
	derived, err := DerivePublicKeyFromPrivate(priv)
	if err != nil || derived != pub {
		t.Fatalf("DerivePublicKeyFromPrivate = %q, %v", derived, err)
	}
	if uuid, err := GenerateUUID(); err != nil || uuid == "" {
		t.Fatalf("GenerateUUID = %q, %v", uuid, err)
	}
	if _, err := ArchiveRecoveredNoopJournal(context.Background(), filepath.Join(dir, "legacy.json"), filepath.Join(dir, "gate.json"), "plan", "sha", "sha"); err == nil {
		t.Fatal("ArchiveRecoveredNoopJournal succeeded without a journal")
	}
}
