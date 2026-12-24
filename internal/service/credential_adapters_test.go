package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
)

type fakeCredentialRunner struct {
	mu      sync.Mutex
	calls   []string
	failOn  string
	awgLive map[string]bool
}

func newFakeCredentialRunner() *fakeCredentialRunner {
	return &fakeCredentialRunner{awgLive: make(map[string]bool)}
}

func (f *fakeCredentialRunner) Run(_ context.Context, stdin, name string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cmd := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, cmd)
	if f.failOn != "" && strings.Contains(cmd, f.failOn) {
		return "", errors.New("synthetic command failure")
	}
	switch name {
	case "mita", "env", "systemctl":
		return "", nil
	case "awg":
		if len(args) >= 1 && args[0] == "set" {
			peerIdx := -1
			for i, a := range args {
				if a == "peer" && i+1 < len(args) {
					peerIdx = i + 1
					break
				}
			}
			if peerIdx < 0 {
				return "", errors.New("invalid awg set")
			}
			pub := args[peerIdx]
			removed := false
			for _, a := range args[peerIdx+1:] {
				if a == "remove" {
					removed = true
				}
			}
			if removed {
				delete(f.awgLive, pub)
			} else {
				f.awgLive[pub] = true
			}
			return "", nil
		}
		if len(args) >= 2 && args[0] == "show" && args[1] == "peers" {
			keys := make([]string, 0, len(f.awgLive))
			for key := range f.awgLive {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			return strings.Join(keys, "\n"), nil
		}
	}
	return "", nil
}

func (f *fakeCredentialRunner) setFail(substr string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failOn = substr
}

func (f *fakeCredentialRunner) callList() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.calls...)
}

func (f *fakeCredentialRunner) hasCall(substr string) bool {
	for _, c := range f.callList() {
		if strings.Contains(c, substr) {
			return true
		}
	}
	return false
}

func TestMieruDirectAdapterLifecycleAndRollback(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "server_config.json")
	initial := `{
  "portBindings": [{"port": 28443, "protocol": "TCP"}],
  "users": [
    {"name": "bootstrap@node", "password": "boot-fake"},
    {"name": "svc-rivendell", "password": "svc-fake"}
  ],
  "loggingLevel": "INFO",
  "mtu": 1400
}`
	if err := os.WriteFile(path, []byte(initial), 0600); err != nil {
		t.Fatal(err)
	}
	runner := newFakeCredentialRunner()
	adapter := &MieruCredentialAdapter{Path: path, Port: 28443, Domain: "node.example.test", runner: runner}
	ctx := context.Background()
	rec := credentialRecord{Credential: Credential{
		CredentialID: testCredUUID(201), Protocol: CredentialProtocolMieru, Route: CredentialRouteDirect,
		Kind: CredentialKindManaged, State: CredentialStateActive, Revision: 1, SecretVersion: 1,
		Spec: CredentialSpec{Username: "u-alice"},
	}, Secret: credentialSecret{Password: "pass-1"}}

	if err := adapter.Apply(ctx, rec, nil); err != nil {
		t.Fatalf("apply: %v", err)
	}
	users := readMieruUsers(t, path)
	if users["u-alice"] != "pass-1" || users["bootstrap@node"] != "boot-fake" || users["svc-rivendell"] != "svc-fake" {
		t.Fatalf("users after apply = %+v", users)
	}
	if !runner.hasCall("mita replace config " + path) {
		t.Fatal("mita replace config was not invoked")
	}

	old := cloneCredentialRecord(rec)
	rec.Secret.Password = "pass-2"
	rec.Revision = 2
	rec.SecretVersion = 2
	if err := adapter.Apply(ctx, rec, &old); err != nil {
		t.Fatalf("rotate apply: %v", err)
	}
	users = readMieruUsers(t, path)
	if users["u-alice"] != "pass-2" || users["bootstrap@node"] != "boot-fake" {
		t.Fatalf("users after rotate = %+v", users)
	}

	// Failure during mita replace config rolls back the file to the old password.
	runner.setFail("mita replace config")
	rec.Secret.Password = "pass-3"
	rec.Revision = 3
	rec.SecretVersion = 3
	if err := adapter.Apply(ctx, rec, &old); !errors.Is(err, ErrCredentialApplyFailed) {
		t.Fatalf("failed apply = %v", err)
	}
	users = readMieruUsers(t, path)
	if users["u-alice"] != "pass-2" {
		t.Fatalf("failed apply did not roll back: %+v", users)
	}
	runner.setFail("")

	if err := adapter.Remove(ctx, rec); err != nil {
		t.Fatalf("remove: %v", err)
	}
	users = readMieruUsers(t, path)
	if _, ok := users["u-alice"]; ok {
		t.Fatalf("revoked user remains: %+v", users)
	}
	if users["bootstrap@node"] != "boot-fake" || users["svc-rivendell"] != "svc-fake" {
		t.Fatalf("remove damaged other users: %+v", users)
	}
	// Removing an already absent user is idempotent.
	if err := adapter.Remove(ctx, rec); err != nil {
		t.Fatalf("idempotent remove: %v", err)
	}
	// Remove failure restores the user.
	rec.Secret.Password = "pass-4"
	if err := adapter.Apply(ctx, rec, nil); err != nil {
		t.Fatal(err)
	}
	runner.setFail("mita replace config")
	if err := adapter.Remove(ctx, rec); !errors.Is(err, ErrCredentialApplyFailed) {
		t.Fatalf("failed remove = %v", err)
	}
	if readMieruUsers(t, path)["u-alice"] != "pass-4" {
		t.Fatal("failed remove did not restore user")
	}
	runner.setFail("")
}

func readMieruUsers(t *testing.T, path string) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Users []struct {
			Name     string `json:"name"`
			Password string `json:"password"`
		} `json:"users"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	out := make(map[string]string, len(doc.Users))
	for _, u := range doc.Users {
		out[u.Name] = u.Password
	}
	return out
}

func TestMieruCascadeAdapterIndependentUsers(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mieru-cascade", "server_config.json")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"portBindings":[{"port":28500,"protocol":"TCP"}],"users":[{"name":"bootstrap@node","password":"boot"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	runner := newFakeCredentialRunner()
	adapter := &MieruCredentialAdapter{Path: path, Port: 28500, Domain: "entry.example.test", Cascade: true, CascadeSocket: "/run/avari-mieru-cascade/mita.sock", runner: runner}
	ctx := context.Background()
	c1 := credentialRecord{Credential: Credential{CredentialID: testCredUUID(202), Protocol: CredentialProtocolMieru, Route: CredentialRouteCascade, Spec: CredentialSpec{Username: "u-c1"}}, Secret: credentialSecret{Password: "c1-pass"}}
	c2 := credentialRecord{Credential: Credential{CredentialID: testCredUUID(203), Protocol: CredentialProtocolMieru, Route: CredentialRouteCascade, Spec: CredentialSpec{Username: "u-c2"}}, Secret: credentialSecret{Password: "c2-pass"}}
	if err := adapter.Apply(ctx, c1, nil); err != nil {
		t.Fatal(err)
	}
	if err := adapter.Apply(ctx, c2, nil); err != nil {
		t.Fatal(err)
	}
	if !runner.hasCall("env MITA_UDS_PATH=/run/avari-mieru-cascade/mita.sock mita replace config " + path) {
		t.Fatalf("cascade apply did not use cascade socket: %v", runner.callList())
	}
	if err := adapter.Remove(ctx, c1); err != nil {
		t.Fatal(err)
	}
	users := readMieruUsers(t, path)
	if _, ok := users["u-c1"]; ok || users["u-c2"] != "c2-pass" || users["bootstrap@node"] != "boot" {
		t.Fatalf("cascade removal affected other users: %+v", users)
	}
	sec, err := adapter.RenderSecret(c2, ProfileFormatMieruJSON)
	if err != nil || !strings.Contains(sec.Payload, "entry.example.test") || !strings.Contains(sec.Payload, "28500") || !strings.Contains(sec.Payload, "c2-pass") {
		t.Fatalf("cascade profile = %+v, %v", sec, err)
	}
}

func TestHysteriaHTTPAuthAdapterMigrationAndRollback(t *testing.T) {
	dir := t.TempDir()
	certDir := filepath.Join(dir, "tls")
	if err := os.MkdirAll(certDir, 0700); err != nil {
		t.Fatal(err)
	}
	cfg := DefaultCredentialNodeConfig()
	cfg.Domain = "node.example.test"
	cfg.HysteriaDir = filepath.Join(dir, "hysteria")
	cfg.HysteriaCertPath = filepath.Join(certDir, "fullchain.pem")
	cfg.HysteriaKeyPath = filepath.Join(certDir, "key.pem")
	if err := os.MkdirAll(cfg.HysteriaDir, 0750); err != nil {
		t.Fatal(err)
	}
	legacyYAML := "listen: :8443\ntls:\n  cert: /tmp/fake.crt\n  key: /tmp/fake.key\nauth:\n  type: password\n  password: \"fake-password\"\n"
	for _, name := range []string{"direct.yaml", "cascade-target.yaml", "service.yaml"} {
		if err := os.WriteFile(filepath.Join(cfg.HysteriaDir, name), []byte(legacyYAML), 0640); err != nil {
			t.Fatal(err)
		}
	}
	runner := newFakeCredentialRunner()
	adapters := NewSystemCredentialAdapters(cfg, runner)
	adapter, ok := adapters.Lookup(CredentialProtocolHy2, CredentialRouteDirect)
	if !ok {
		t.Fatal("hy2 direct adapter missing")
	}
	ctx := context.Background()
	rec := credentialRecord{Credential: Credential{CredentialID: testCredUUID(204), Protocol: CredentialProtocolHy2, Route: CredentialRouteDirect, Spec: CredentialSpec{}}, Secret: credentialSecret{Password: "hy2-token-1"}}
	if err := adapter.Apply(ctx, rec, nil); err != nil {
		t.Fatalf("hy2 apply: %v", err)
	}
	for _, name := range []string{"direct.yaml", "cascade-target.yaml", "service.yaml"} {
		raw, _ := os.ReadFile(filepath.Join(cfg.HysteriaDir, name))
		text := string(raw)
		if !strings.Contains(text, "type: http") || !strings.Contains(text, SlaveHysteriaAuthURL) || strings.Contains(text, "fake-password") {
			t.Fatalf("%s not migrated to HTTP auth:\n%s", name, text)
		}
	}
	if !runner.hasCall("systemctl restart avari-hysteria-direct") {
		t.Fatalf("direct unit restart missing: %v", runner.callList())
	}
	// URI and YAML formats.
	uri, err := adapter.RenderSecret(rec, ProfileFormatHysteria2URI)
	if err != nil || uri.Format != ProfileFormatHysteria2URI || !strings.Contains(uri.Payload, "hy2://hy2-token-1@node.example.test:8443/") {
		t.Fatalf("hy2 uri = %+v, %v", uri, err)
	}
	yml, err := adapter.RenderSecret(rec, ProfileFormatHysteria2YAML)
	if err != nil || yml.Format != ProfileFormatHysteria2YAML || !strings.Contains(yml.Payload, "auth: \"hy2-token-1\"") {
		t.Fatalf("hy2 yaml = %+v, %v", yml, err)
	}
	if _, err := adapter.RenderSecret(rec, ProfileFormatAWGConf); !errors.Is(err, ErrCredentialInvalid) {
		t.Fatalf("incompatible hy2 format = %v", err)
	}

	// Restart failure restores previous configs exactly.
	freshDir := t.TempDir()
	cfg2 := cfg
	cfg2.HysteriaDir = freshDir
	for _, name := range []string{"direct.yaml", "cascade-target.yaml", "service.yaml"} {
		if err := os.WriteFile(filepath.Join(freshDir, name), []byte(legacyYAML), 0640); err != nil {
			t.Fatal(err)
		}
	}
	runner2 := newFakeCredentialRunner()
	runner2.setFail("systemctl restart")
	adapter2, _ := NewSystemCredentialAdapters(cfg2, runner2).Lookup(CredentialProtocolHy2, CredentialRouteDirect)
	if err := adapter2.Apply(ctx, rec, nil); !errors.Is(err, ErrCredentialApplyFailed) {
		t.Fatalf("hy2 apply with failed restart = %v", err)
	}
	for _, name := range []string{"direct.yaml", "cascade-target.yaml", "service.yaml"} {
		raw, _ := os.ReadFile(filepath.Join(freshDir, name))
		if string(raw) != legacyYAML {
			t.Fatalf("%s was not rolled back:\n%s", name, raw)
		}
	}
}

func TestAWGAdapterDirectLifecycleRollbackAndProfile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "awg0.conf")
	serverPriv := base64.StdEncoding.EncodeToString(bytesRepeat(7, 32))
	initial := "[Interface]\nPrivateKey = " + serverPriv + "\nAddress = 10.66.66.1/24\nListenPort = 51820\nMTU = 1280\nJc = 4\nJmin = 40\nJmax = 70\nS1 = 10\nS2 = 20\n\n[Peer]\n#_Name = legacy\nPublicKey = " + base64.StdEncoding.EncodeToString(bytesRepeat(9, 32)) + "\nPresharedKey = " + base64.StdEncoding.EncodeToString(bytesRepeat(8, 32)) + "\nAllowedIPs = 10.66.66.11/32\n"
	if err := os.WriteFile(path, []byte(initial), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := DefaultCredentialNodeConfig()
	cfg.Domain = "node.example.test"
	cfg.AWGConfigPath = path
	runner := newFakeCredentialRunner()
	adapter, _ := NewSystemCredentialAdapters(cfg, runner).Lookup(CredentialProtocolAWG, CredentialRouteDirect)
	ctx := context.Background()
	secret, err := generateCredentialSecret(CredentialProtocolAWG, "10.66.66.32")
	if err != nil {
		t.Fatal(err)
	}
	pub1, _ := awgPublicKey(secret.PrivateKey)
	rec := credentialRecord{Credential: Credential{
		CredentialID: testCredUUID(205), Protocol: CredentialProtocolAWG, Route: CredentialRouteDirect,
		Kind: CredentialKindManaged, State: CredentialStateActive, Revision: 1, SecretVersion: 1,
		Spec: CredentialSpec{Username: "u-awg1", ClientIP: "10.66.66.32"},
	}, Secret: secret}
	if err := adapter.Apply(ctx, rec, nil); err != nil {
		t.Fatalf("awg apply: %v", err)
	}
	raw, _ := os.ReadFile(path)
	text := string(raw)
	if !strings.Contains(text, "#_Name = u-awg1") || !strings.Contains(text, "PublicKey = "+pub1) || !strings.Contains(text, "AllowedIPs = 10.66.66.32/32") {
		t.Fatalf("peer not applied to config:\n%s", text)
	}
	if !strings.Contains(text, "#_Name = legacy") {
		t.Fatal("apply damaged unrelated peer")
	}
	if !runner.awgLive[pub1] {
		t.Fatal("awg set did not add peer to runtime")
	}
	// Preshared key must not appear in command argv.
	for _, call := range runner.callList() {
		if strings.Contains(call, secret.PresharedKey) || strings.Contains(call, secret.PrivateKey) {
			t.Fatalf("secret leaked into argv: %s", call)
		}
	}
	profile, err := adapter.RenderSecret(rec, ProfileFormatAWGConf)
	if err != nil {
		t.Fatalf("awg profile: %v", err)
	}
	for _, want := range []string{"PrivateKey = " + secret.PrivateKey, "Address = 10.66.66.32/32", "Endpoint = node.example.test:51820", "PresharedKey = " + secret.PresharedKey, "Jc = 4", "AllowedIPs = 0.0.0.0/0"} {
		if !strings.Contains(profile.Payload, want) {
			t.Fatalf("awg profile missing %q:\n%s", want, profile.Payload)
		}
	}
	if _, err := adapter.RenderSecret(rec, ProfileFormatMieruJSON); !errors.Is(err, ErrCredentialInvalid) {
		t.Fatalf("incompatible awg format = %v", err)
	}

	// Rotation replaces the peer key and removes the old runtime peer.
	old := cloneCredentialRecord(rec)
	secret2, _ := generateCredentialSecret(CredentialProtocolAWG, "10.66.66.32")
	pub2, _ := awgPublicKey(secret2.PrivateKey)
	rec.Secret = secret2
	rec.Revision = 2
	rec.SecretVersion = 2
	if err := adapter.Apply(ctx, rec, &old); err != nil {
		t.Fatalf("awg rotate: %v", err)
	}
	raw, _ = os.ReadFile(path)
	if strings.Contains(string(raw), pub1) || !strings.Contains(string(raw), pub2) {
		t.Fatalf("rotate did not replace peer:\n%s", raw)
	}
	if runner.awgLive[pub1] || !runner.awgLive[pub2] {
		t.Fatalf("runtime peers after rotate = %+v", runner.awgLive)
	}

	// Apply failure restores previous config and runtime.
	runner.setFail("awg set")
	secret3, _ := generateCredentialSecret(CredentialProtocolAWG, "10.66.66.32")
	rec.Secret = secret3
	rec.Revision = 3
	rec.SecretVersion = 3
	if err := adapter.Apply(ctx, rec, &old); !errors.Is(err, ErrCredentialApplyFailed) {
		t.Fatalf("awg failed rotate = %v", err)
	}
	raw, _ = os.ReadFile(path)
	if !strings.Contains(string(raw), pub2) || strings.Contains(string(raw), pub3Of(secret3)) {
		t.Fatalf("failed rotate did not restore config:\n%s", raw)
	}
	runner.setFail("")

	// Revoke removes peer from config and runtime and confirms absence.
	rec.Secret = secret2
	if err := adapter.Remove(ctx, rec); err != nil {
		t.Fatalf("awg remove: %v", err)
	}
	raw, _ = os.ReadFile(path)
	if strings.Contains(string(raw), "#_Name = u-awg1") || strings.Contains(string(raw), pub2) {
		t.Fatalf("revoked peer remains in config:\n%s", raw)
	}
	if runner.awgLive[pub2] {
		t.Fatal("revoked peer remains in runtime")
	}
	if !strings.Contains(string(raw), "#_Name = legacy") {
		t.Fatal("remove damaged unrelated peer")
	}
	// Remove failure restores config.
	rec.Secret = secret
	if err := adapter.Apply(ctx, rec, nil); err != nil {
		t.Fatal(err)
	}
	runner.setFail("remove")
	if err := adapter.Remove(ctx, rec); !errors.Is(err, ErrCredentialApplyFailed) {
		t.Fatalf("awg failed remove = %v", err)
	}
	raw, _ = os.ReadFile(path)
	if !strings.Contains(string(raw), "#_Name = u-awg1") {
		t.Fatalf("failed remove did not restore config:\n%s", raw)
	}
	runner.setFail("")
}

func TestAWGAdapterCascadePoolLifecycle(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "awg0.conf")
	initial := "[Interface]\nPrivateKey = " + base64.StdEncoding.EncodeToString(bytesRepeat(7, 32)) +
		"\nAddress = 10.66.66.1/24\nListenPort = 51820\nJc = 4\n\n" +
		"[Peer]\n#_Name = legacy-200\nPublicKey = " + base64.StdEncoding.EncodeToString(bytesRepeat(9, 32)) +
		"\nPresharedKey = " + base64.StdEncoding.EncodeToString(bytesRepeat(8, 32)) + "\nAllowedIPs = 10.66.66.200/32\n"
	if err := os.WriteFile(path, []byte(initial), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := DefaultCredentialNodeConfig()
	cfg.Domain = "entry.example.test"
	cfg.AWGConfigPath = path
	runner := newFakeCredentialRunner()
	adapter, ok := NewSystemCredentialAdapters(cfg, runner).Lookup(CredentialProtocolAWG, CredentialRouteCascade)
	if !ok {
		t.Fatal("awg cascade adapter missing")
	}
	ctx := context.Background()
	secret, err := generateCredentialSecret(CredentialProtocolAWG, "10.66.66.128")
	if err != nil {
		t.Fatal(err)
	}
	pub, _ := awgPublicKey(secret.PrivateKey)
	rec := credentialRecord{Credential: Credential{
		CredentialID: testCredUUID(206), Protocol: CredentialProtocolAWG, Route: CredentialRouteCascade,
		Kind: CredentialKindManaged, State: CredentialStateActive, Revision: 1, SecretVersion: 1,
		Spec: CredentialSpec{Username: "u-casc1", ClientIP: "10.66.66.128"},
	}, Secret: secret}
	if err := adapter.Apply(ctx, rec, nil); err != nil {
		t.Fatalf("apply cascade awg: %v", err)
	}
	raw, _ := os.ReadFile(path)
	text := string(raw)
	if !strings.Contains(text, "#_Name = u-casc1") || !strings.Contains(text, "AllowedIPs = 10.66.66.128/32") {
		t.Fatalf("cascade peer not applied:\n%s", text)
	}
	if !strings.Contains(text, "#_Name = legacy-200") {
		t.Fatal("adding cascade peer damaged legacy .200 peer")
	}
	if !runner.awgLive[pub] {
		t.Fatal("cascade peer missing from runtime")
	}
	profile, err := adapter.RenderSecret(rec, ProfileFormatAWGConf)
	if err != nil || !strings.Contains(profile.Payload, "Address = 10.66.66.128/32") {
		t.Fatalf("cascade profile = %+v, %v", profile, err)
	}
	if err := adapter.Remove(ctx, rec); err != nil {
		t.Fatalf("remove cascade awg: %v", err)
	}
	raw, _ = os.ReadFile(path)
	if strings.Contains(string(raw), "#_Name = u-casc1") || runner.awgLive[pub] {
		t.Fatal("cascade peer not removed from config/runtime")
	}
	if !strings.Contains(string(raw), "#_Name = legacy-200") {
		t.Fatal("removing cascade peer damaged legacy .200 peer")
	}
}

func pub3Of(secret credentialSecret) string {
	pub, _ := awgPublicKey(secret.PrivateKey)
	return pub
}

func bytesRepeat(b byte, n int) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = b
	}
	return out
}
