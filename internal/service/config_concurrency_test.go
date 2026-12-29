package service

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"avari-server-gate/internal/domain"
)

type concurrentLegacyMita struct {
	installed     bool
	systemdActive bool
	proxyRunning  bool
	entered       chan struct{}
	release       chan struct{}
}

func (m *concurrentLegacyMita) IsInstalled() bool { return m.installed }
func (m *concurrentLegacyMita) GetVersion() (string, error) {
	return "3.38.0", nil
}
func (m *concurrentLegacyMita) IsSystemdActive() bool { return m.systemdActive }
func (m *concurrentLegacyMita) GetMitaStatus() (bool, bool, error) {
	return true, m.proxyRunning, nil
}
func (m *concurrentLegacyMita) ReplaceConfig(string) error {
	select {
	case m.entered <- struct{}{}:
	default:
	}
	<-m.release
	return nil
}
func (m *concurrentLegacyMita) Start() error { m.proxyRunning = true; return nil }
func (m *concurrentLegacyMita) Stop() error  { m.proxyRunning = false; return nil }
func (m *concurrentLegacyMita) Reload() error {
	return nil
}
func (m *concurrentLegacyMita) Restart() error { m.proxyRunning = true; return nil }
func (m *concurrentLegacyMita) StartSystemd() error {
	m.systemdActive = true
	return nil
}
func (m *concurrentLegacyMita) StopSystemd() error {
	m.systemdActive = false
	return nil
}

type observedCredentialRunner struct {
	replaced chan struct{}
}

func (r *observedCredentialRunner) Run(_ context.Context, _ string, name string, args ...string) (string, error) {
	if name == "mita" && len(args) >= 2 && args[0] == "replace" && args[1] == "config" {
		select {
		case <-r.replaced:
		default:
			close(r.replaced)
		}
	}
	return "", nil
}

func readJSONUsers(t *testing.T, path string) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Users []struct {
			Name           string `json:"name"`
			Password       string `json:"password"`
			HashedPassword string `json:"hashedPassword"`
		} `json:"users"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("decode %s: %v (%s)", path, err, raw)
	}
	users := make(map[string]string, len(doc.Users))
	for _, u := range doc.Users {
		if u.Name == "legacy-user" {
			if u.HashedPassword == "" || strings.Contains(string(raw), "LegacyPass123") {
				t.Fatalf("legacy user password was not stored as a hash: %s", raw)
			}
			users[u.Name] = "hashed"
			continue
		}
		users[u.Name] = u.Password
	}
	return users
}

func TestConcurrentLegacyAndCredentialMieruMutationPreservesBoth(t *testing.T) {
	dir := t.TempDir()
	confPath := filepath.Join(dir, "server_config.json")
	initial := `{
  "portBindings": [{"port": 28443, "protocol": "TCP"}],
  "users": [{"name": "bootstrap@node", "password": "boot"}],
  "loggingLevel": "INFO",
  "mtu": 1400
}`
	if err := os.WriteFile(confPath, []byte(initial), 0600); err != nil {
		t.Fatal(err)
	}
	mita := &concurrentLegacyMita{
		installed:     true,
		systemdActive: true,
		proxyRunning:  true,
		entered:       make(chan struct{}, 1),
		release:       make(chan struct{}),
	}
	cfgMgr := domain.NewConfigManager(confPath)
	admin := NewAdminService(cfgMgr, mita, NewInstallerService(mita), &LogsService{}, "test", "test")
	admin.configPath = confPath

	runner := &observedCredentialRunner{replaced: make(chan struct{})}
	adapter := &MieruCredentialAdapter{Path: confPath, Port: 28443, Domain: "node.example.test", runner: runner}
	rec := credentialRecord{Credential: Credential{
		CredentialID:  testCredUUID(901),
		Protocol:      CredentialProtocolMieru,
		Route:         CredentialRouteDirect,
		Kind:          CredentialKindManaged,
		State:         CredentialStateActive,
		Revision:      1,
		SecretVersion: 1,
		Spec:          CredentialSpec{Username: "cred-user"},
	}, Secret: credentialSecret{Password: "cred-pass"}}

	legacyDone := make(chan error, 1)
	go func() {
		_, err := admin.AddUser(context.Background(), "legacy-user", "LegacyPass123", nil, nil)
		legacyDone <- err
	}()
	select {
	case <-mita.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("legacy mutation did not reach mita replace")
	}

	attempted := make(chan struct{})
	credDone := make(chan error, 1)
	go func() {
		close(attempted)
		credDone <- adapter.Apply(context.Background(), rec, nil)
	}()
	<-attempted

	// Without a shared lock the credential writer reaches its runtime replace
	// while the legacy mutation is paused before persistence. With the shared
	// lock it must stay blocked until the legacy mutation releases the config.
	credentialProgressedBeforeRelease := false
	select {
	case <-runner.replaced:
		credentialProgressedBeforeRelease = true
	case <-time.After(2 * time.Second):
	}
	close(mita.release)

	if err := <-legacyDone; err != nil {
		t.Fatalf("legacy AddUser: %v", err)
	}
	if err := <-credDone; err != nil {
		t.Fatalf("credential Apply: %v", err)
	}
	if credentialProgressedBeforeRelease {
		t.Fatal("credential mutation was not blocked while legacy mutation held the config lock")
	}

	users := readJSONUsers(t, confPath)
	if users["bootstrap@node"] != "boot" || users["legacy-user"] != "hashed" || users["cred-user"] != "cred-pass" {
		t.Fatalf("concurrent writers lost an update: %+v", users)
	}
	if raw, err := os.ReadFile(confPath); err != nil || !strings.Contains(string(raw), "legacy-user") || !strings.Contains(string(raw), "cred-user") {
		t.Fatalf("final config does not contain both writers: %v %s", err, raw)
	}
}
