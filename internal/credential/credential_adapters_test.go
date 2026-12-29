package credential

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
	if !runner.hasCall("mita start") {
		t.Fatal("mita start was not invoked after apply")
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
	if !runner.hasCall("env MITA_UDS_PATH=/run/avari-mieru-cascade/mita.sock mita start") {
		t.Fatalf("cascade apply did not start proxy: %v", runner.callList())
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
		if !strings.Contains(text, "type: http") || !strings.Contains(text, defaultCredentialHysteriaAuthURL) || strings.Contains(text, "fake-password") {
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
	initial := "[Interface]\nPrivateKey = " + serverPriv + "\nAddress = 10.66.66.1/24\nListenPort = 51820\nMTU = 1360\nJc = 4\nJmin = 40\nJmax = 70\nS1 = 10\nS2 = 20\n\n[Peer]\n#_Name = legacy\nPublicKey = " + base64.StdEncoding.EncodeToString(bytesRepeat(9, 32)) + "\nPresharedKey = " + base64.StdEncoding.EncodeToString(bytesRepeat(8, 32)) + "\nAllowedIPs = 10.66.66.11/32\n"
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
	for _, want := range []string{"PrivateKey = " + secret.PrivateKey, "Address = 10.66.66.32/32", "Endpoint = node.example.test:51820", "PresharedKey = " + secret.PresharedKey, "Jc = 4", "\nMTU = 1360\n", "\nAllowedIPs = 0.0.0.0/0, ::/0\n"} {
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
	if err != nil || !strings.Contains(profile.Payload, "Address = 10.66.66.128/32") || !strings.Contains(profile.Payload, "\nAllowedIPs = 0.0.0.0/0, ::/0\n") {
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

type testChownCall struct {
	path string
	uid  int
	gid  int
}

type testCredentialFileOps struct {
	mu    sync.Mutex
	ids   map[string][2]int
	calls []testChownCall
}

func newTestCredentialFileOps() *testCredentialFileOps {
	return &testCredentialFileOps{
		ids: map[string][2]int{},
	}
}

func (f *testCredentialFileOps) ops() *credentialFileOps {
	return &credentialFileOps{
		chown: func(path string, uid, gid int) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.calls = append(f.calls, testChownCall{path: path, uid: uid, gid: gid})
			return nil
		},
		lookupUserGroup: func(user, group string) (int, int, error) {
			if ids, ok := f.ids[user+":"+group]; ok {
				return ids[0], ids[1], nil
			}
			return 0, 0, errors.New("unknown service user/group")
		},
	}
}

func (f *testCredentialFileOps) chownCalls() []testChownCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]testChownCall{}, f.calls...)
}

func filePerm(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func fileOwnerUIDGID(t *testing.T, path string) (int, int) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	uid, gid, ok := credentialFileOwner(info)
	if !ok {
		t.Skip("file owner metadata is unavailable on this platform")
	}
	return uid, gid
}

func TestCredentialFileAtomicPreservesMetadataAndAppliesAdapterDefaults(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	hysteriaDir := filepath.Join(dir, "hysteria")
	if err := os.MkdirAll(hysteriaDir, 0750); err != nil {
		t.Fatal(err)
	}
	legacyYAML := "listen: :8443\ntls:\n  cert: /tmp/fake.crt\n  key: /tmp/fake.key\nauth:\n  type: password\n  password: \"fake-password\"\n"
	directPath := filepath.Join(hysteriaDir, "direct.yaml")
	if err := os.WriteFile(directPath, []byte(legacyYAML), 0640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(directPath, 0640); err != nil {
		t.Fatal(err)
	}
	ownerUID, ownerGID := fileOwnerUIDGID(t, directPath)
	ops := newTestCredentialFileOps()
	// Existing files must preserve metadata rather than use new-file defaults.
	ops.ids["root:avari-cert"] = [2]int{0, 9201}
	cfg := DefaultCredentialNodeConfig()
	cfg.Domain = "node.example.test"
	cfg.HysteriaDir = hysteriaDir
	cfg.HysteriaCertPath = filepath.Join(dir, "cert.pem")
	cfg.HysteriaKeyPath = filepath.Join(dir, "key.pem")
	runner := newFakeCredentialRunner()
	adapter := &HysteriaCredentialAdapter{cfg: cfg, Route: CredentialRouteDirect, runner: runner, fileOps: ops.ops()}
	rec := credentialRecord{Credential: Credential{CredentialID: testCredUUID(301), Protocol: CredentialProtocolHy2, Route: CredentialRouteDirect}, Secret: credentialSecret{Password: "hy2-token"}}
	if err := adapter.Apply(ctx, rec, nil); err != nil {
		t.Fatalf("apply over existing hysteria config: %v", err)
	}
	if got := filePerm(t, directPath); got != 0640 {
		t.Fatalf("existing hysteria mode = %o, want 0640", got)
	}
	_ = ownerUID
	calls := ops.chownCalls()
	if len(calls) == 0 || calls[0].uid != ownerUID || calls[0].gid != ownerGID {
		t.Fatalf("existing file chown calls = %+v, want owner %d:%d", calls, ownerUID, ownerGID)
	}
	// Create + remove must keep the file readable by the avari-cert group (mode 0640).
	if err := adapter.Remove(ctx, rec); err != nil {
		t.Fatalf("remove hysteria credential: %v", err)
	}
	if got := filePerm(t, directPath); got != 0640 || got&0040 == 0 || got&0004 != 0 {
		t.Fatalf("hysteria config mode after create/remove = %o, want group-readable 0640", got)
	}
	calls = ops.chownCalls()
	last := calls[len(calls)-1]
	if last.uid != ownerUID || last.gid != ownerGID {
		t.Fatalf("remove chown = %+v, want preserved owner %d:%d", last, ownerUID, ownerGID)
	}

	// A newly created Hysteria config gets root:avari-cert 0640.
	newDir := filepath.Join(dir, "hysteria-new")
	cfgNew := cfg
	cfgNew.HysteriaDir = newDir
	newRunner := newFakeCredentialRunner()
	newOps := newTestCredentialFileOps()
	newOps.ids["root:avari-cert"] = [2]int{0, 9201}
	newAdapter := &HysteriaCredentialAdapter{cfg: cfgNew, Route: CredentialRouteDirect, runner: newRunner, fileOps: newOps.ops()}
	if err := newAdapter.Apply(ctx, rec, nil); err != nil {
		t.Fatalf("create new hysteria config: %v", err)
	}
	newDirect := filepath.Join(newDir, "direct.yaml")
	if got := filePerm(t, newDirect); got != 0640 || got&0040 == 0 || got&0004 != 0 {
		t.Fatalf("new hysteria mode = %o, want 0640 group-readable", got)
	}
	newCalls := newOps.chownCalls()
	if len(newCalls) != 1 || newCalls[0].uid != 0 || newCalls[0].gid != 9201 {
		t.Fatalf("new hysteria chown = %+v, want root:avari-cert (0:9201)", newCalls)
	}

	// New Mieru direct config gets mita:mita 0600; cascade gets avari-mc:avari-mc 0600.
	mitaOps := newTestCredentialFileOps()
	mitaOps.ids["mita:mita"] = [2]int{9101, 9101}
	mitaOps.ids["avari-mc:avari-mc"] = [2]int{9102, 9102}
	mitaRunner := newFakeCredentialRunner()
	mitaPath := filepath.Join(dir, "mita", "server_config.json")
	mitaAdapter := &MieruCredentialAdapter{Path: mitaPath, Port: 28443, Domain: "node.example.test", runner: mitaRunner, fileOps: mitaOps.ops()}
	mitaRec := credentialRecord{Credential: Credential{CredentialID: testCredUUID(302), Protocol: CredentialProtocolMieru, Route: CredentialRouteDirect, Spec: CredentialSpec{Username: "u-mita"}}, Secret: credentialSecret{Password: "mita-pass"}}
	if err := mitaAdapter.Apply(ctx, mitaRec, nil); err != nil {
		t.Fatalf("create new mita config: %v", err)
	}
	if got := filePerm(t, mitaPath); got != 0600 {
		t.Fatalf("new mita mode = %o, want 0600", got)
	}
	mitaCalls := mitaOps.chownCalls()
	if len(mitaCalls) != 1 || mitaCalls[0].uid != 9101 || mitaCalls[0].gid != 9101 {
		t.Fatalf("new mita chown = %+v, want mita:mita (9101:9101)", mitaCalls)
	}
	cascadeRunner := newFakeCredentialRunner()
	cascadePath := filepath.Join(dir, "mieru-cascade", "server_config.json")
	cascadeAdapter := &MieruCredentialAdapter{Path: cascadePath, Port: 28500, Domain: "node.example.test", Cascade: true, CascadeSocket: "/run/avari-mieru-cascade/mita.sock", runner: cascadeRunner, fileOps: mitaOps.ops()}
	cascadeRec := credentialRecord{Credential: Credential{CredentialID: testCredUUID(303), Protocol: CredentialProtocolMieru, Route: CredentialRouteCascade, Spec: CredentialSpec{Username: "u-cascade"}}, Secret: credentialSecret{Password: "cascade-pass"}}
	if err := cascadeAdapter.Apply(ctx, cascadeRec, nil); err != nil {
		t.Fatalf("create new mieru cascade config: %v", err)
	}
	if got := filePerm(t, cascadePath); got != 0600 {
		t.Fatalf("new mieru cascade mode = %o, want 0600", got)
	}
	cascadeCalls := mitaOps.chownCalls()
	lastCascade := cascadeCalls[len(cascadeCalls)-1]
	if lastCascade.uid != 9102 || lastCascade.gid != 9102 {
		t.Fatalf("new mieru cascade chown = %+v, want avari-mc:avari-mc (9102:9102)", cascadeCalls)
	}

	// AWG new-file defaults are root:root 0600; existing AWG rewrites preserve mode.
	awgOps := newTestCredentialFileOps()
	awgOps.ids["root:root"] = [2]int{0, 0}
	awgNewPath := filepath.Join(dir, "awg-new", "awg0.conf")
	if err := writeCredentialFileAtomic(awgNewPath, []byte("[Interface]\n"), (&AWGCredentialAdapter{}).fileDefaults(), awgOps.ops()); err != nil {
		t.Fatalf("write new awg config: %v", err)
	}
	if got := filePerm(t, awgNewPath); got != 0600 {
		t.Fatalf("new awg mode = %o, want 0600", got)
	}
	awgCalls := awgOps.chownCalls()
	if len(awgCalls) != 1 || awgCalls[0].uid != 0 || awgCalls[0].gid != 0 {
		t.Fatalf("new awg chown = %+v, want root:root (0:0)", awgCalls)
	}

	// Metadata preserved across a failed apply rollback too.
	rollbackDir := filepath.Join(dir, "hysteria-rollback")
	if err := os.MkdirAll(rollbackDir, 0750); err != nil {
		t.Fatal(err)
	}
	rollbackPath := filepath.Join(rollbackDir, "direct.yaml")
	if err := os.WriteFile(rollbackPath, []byte(legacyYAML), 0640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(rollbackPath, 0640); err != nil {
		t.Fatal(err)
	}
	rollbackRunner := newFakeCredentialRunner()
	rollbackRunner.setFail("systemctl restart")
	rollbackCfg := cfg
	rollbackCfg.HysteriaDir = rollbackDir
	rollbackOps := newTestCredentialFileOps()
	rollbackAdapter := &HysteriaCredentialAdapter{cfg: rollbackCfg, Route: CredentialRouteDirect, runner: rollbackRunner, fileOps: rollbackOps.ops()}
	if err := rollbackAdapter.Apply(ctx, rec, nil); !errors.Is(err, ErrCredentialApplyFailed) {
		t.Fatalf("apply with failed restart = %v", err)
	}
	if got := filePerm(t, rollbackPath); got != 0640 {
		t.Fatalf("rollback hysteria mode = %o, want 0640", got)
	}
	raw, _ := os.ReadFile(rollbackPath)
	if string(raw) != legacyYAML {
		t.Fatalf("rollback hysteria content changed:\n%s", raw)
	}
	rbCalls := rollbackOps.chownCalls()
	rbUID, rbGID := fileOwnerUIDGID(t, rollbackPath)
	if len(rbCalls) < 2 {
		t.Fatalf("rollback chown calls = %+v, want apply and restore", rbCalls)
	}
	for _, call := range rbCalls {
		if call.uid != rbUID || call.gid != rbGID {
			t.Fatalf("rollback chown = %+v, want preserved owner %d:%d", call, rbUID, rbGID)
		}
	}
}

func TestCredentialNodeDomainValidationAndProfilesRefused(t *testing.T) {
	if got := DefaultCredentialNodeConfig().Domain; got != "" {
		t.Fatalf("default node domain = %q, want empty", got)
	}
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"angmar.avari.dev", "angmar.avari.dev", true},
		{" Angmar.Avari.Dev ", "angmar.avari.dev", true},
		{"203.0.113.14", "203.0.113.14", true},
		{"", "", false},
		{"localhost", "", false},
		{"LOCALHOST", "", false},
		{"node.localhost", "", false},
		{"127.0.0.1", "", false},
		{"::1", "", false},
		{"0.0.0.0", "", false},
		{"https://angmar.avari.dev", "", false},
		{"angmar.avari.dev:51820", "", false},
		{"angmar.avari.dev/path", "", false},
		{"angmar..avari.dev", "", false},
	}
	for _, tc := range cases {
		got, err := normalizeCredentialNodeDomain(tc.in)
		if tc.ok {
			if err != nil || got != tc.want {
				t.Fatalf("normalize %q = %q, %v; want %q", tc.in, got, err, tc.want)
			}
			continue
		}
		if !errors.Is(err, ErrCredentialNodeDomain) {
			t.Fatalf("normalize %q error = %v, want ErrCredentialNodeDomain", tc.in, err)
		}
	}

	dir := t.TempDir()
	awgPath := filepath.Join(dir, "awg0.conf")
	initial := "[Interface]\nPrivateKey = " + base64.StdEncoding.EncodeToString(bytesRepeat(7, 32)) +
		"\nAddress = 10.66.66.1/24\nListenPort = 51820\nMTU = 1280\n\n[Peer]\n#_Name = legacy\nPublicKey = " +
		base64.StdEncoding.EncodeToString(bytesRepeat(9, 32)) + "\nPresharedKey = " +
		base64.StdEncoding.EncodeToString(bytesRepeat(8, 32)) + "\nAllowedIPs = 10.66.66.11/32\n"
	if err := os.WriteFile(awgPath, []byte(initial), 0600); err != nil {
		t.Fatal(err)
	}
	awgSecret, err := generateCredentialSecret(CredentialProtocolAWG, "10.66.66.32")
	if err != nil {
		t.Fatal(err)
	}
	mieruRec := credentialRecord{Credential: Credential{CredentialID: testCredUUID(401), Protocol: CredentialProtocolMieru, Route: CredentialRouteDirect, Spec: CredentialSpec{Username: "u-domain"}}, Secret: credentialSecret{Password: "pass"}}
	hy2Rec := credentialRecord{Credential: Credential{CredentialID: testCredUUID(402), Protocol: CredentialProtocolHy2, Route: CredentialRouteDirect}, Secret: credentialSecret{Password: "pass"}}
	awgRec := credentialRecord{Credential: Credential{CredentialID: testCredUUID(403), Protocol: CredentialProtocolAWG, Route: CredentialRouteDirect, Spec: CredentialSpec{Username: "u-domain", ClientIP: "10.66.66.32"}}, Secret: awgSecret}

	for _, domain := range []string{"", "localhost", "127.0.0.1"} {
		mieru := &MieruCredentialAdapter{Path: filepath.Join(dir, "missing.json"), Port: 28443, Domain: domain}
		if resp, err := mieru.RenderSecret(mieruRec, ProfileFormatMieruJSON); !errors.Is(err, ErrCredentialNodeDomain) || resp != nil {
			t.Fatalf("mieru domain %q: resp=%+v err=%v", domain, resp, err)
		}
		cfg := DefaultCredentialNodeConfig()
		cfg.Domain = domain
		cfg.AWGConfigPath = awgPath
		adapters := NewSystemCredentialAdapters(cfg, newFakeCredentialRunner())
		hy2, _ := adapters.Lookup(CredentialProtocolHy2, CredentialRouteDirect)
		for _, format := range []ProfileFormat{ProfileFormatHysteria2URI, ProfileFormatHysteria2YAML} {
			if resp, err := hy2.RenderSecret(hy2Rec, format); !errors.Is(err, ErrCredentialNodeDomain) || resp != nil {
				t.Fatalf("hy2 domain %q format %s: resp=%+v err=%v", domain, format, resp, err)
			}
		}
		awg, _ := adapters.Lookup(CredentialProtocolAWG, CredentialRouteDirect)
		if resp, err := awg.RenderSecret(awgRec, ProfileFormatAWGConf); !errors.Is(err, ErrCredentialNodeDomain) || resp != nil {
			t.Fatalf("awg domain %q: resp=%+v err=%v", domain, resp, err)
		}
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
