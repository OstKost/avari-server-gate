package credential

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type qeliFakeUser struct {
	Password string
	Profile  string
	Revision string
}

type qeliFakeAPI struct {
	mu     sync.Mutex
	token  string
	users  map[string]*qeliFakeUser
	share  string
	nextRV int
}

func newQeliFakeAPI(token string) *qeliFakeAPI {
	return &qeliFakeAPI{token: token, users: map[string]*qeliFakeUser{}, share: "qeli://alice:secret@node.example.test:4553?proto=tcp#Main"}
}

func (q *qeliFakeAPI) nextRevision() string {
	q.nextRV++
	return "revision-" + string(rune('0'+q.nextRV))
}

func (q *qeliFakeAPI) handler(t *testing.T) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Helper()
		if r.Header.Get("Authorization") != "Bearer "+q.token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		q.mu.Lock()
		defer q.mu.Unlock()
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/users":
			var body struct {
				Username string   `json:"username"`
				Password string   `json:"password"`
				Profiles []string `json:"profiles"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, "bad json", http.StatusBadRequest)
				return
			}
			if _, exists := q.users[body.Username]; exists {
				http.Error(w, "duplicate", http.StatusConflict)
				return
			}
			profile := ""
			if len(body.Profiles) > 0 {
				profile = body.Profiles[0]
			}
			q.users[body.Username] = &qeliFakeUser{Password: body.Password, Profile: profile, Revision: q.nextRevision()}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case strings.HasPrefix(r.URL.Path, "/api/v1/users/"):
			name := strings.TrimPrefix(r.URL.Path, "/api/v1/users/")
			user, exists := q.users[name]
			switch r.Method {
			case http.MethodGet:
				if !exists {
					_ = json.NewEncoder(w).Encode(map[string]any{"ok": false})
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "revision": user.Revision})
			case http.MethodPut:
				if !exists {
					http.Error(w, "missing", http.StatusNotFound)
					return
				}
				var body struct {
					ExpectedRevision string   `json:"expected_revision"`
					Password         string   `json:"password"`
					Profiles         []string `json:"profiles"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					http.Error(w, "bad json", http.StatusBadRequest)
					return
				}
				if body.ExpectedRevision != user.Revision {
					http.Error(w, "revision conflict", http.StatusConflict)
					return
				}
				user.Password = body.Password
				if len(body.Profiles) > 0 {
					user.Profile = body.Profiles[0]
				}
				user.Revision = q.nextRevision()
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
			case http.MethodDelete:
				if !exists {
					http.Error(w, "missing", http.StatusNotFound)
					return
				}
				if r.Header.Get("X-Qeli-Revision") != user.Revision {
					http.Error(w, "revision conflict", http.StatusConflict)
					return
				}
				delete(q.users, name)
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
			}
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/share":
			var body struct {
				User    string `json:"user"`
				Profile string `json:"profile"`
				Host    string `json:"host"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, "bad json", http.StatusBadRequest)
				return
			}
			user, exists := q.users[body.User]
			if !exists || user.Profile != body.Profile || body.Host == "" {
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": false})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "uri": q.share})
		default:
			http.NotFound(w, r)
		}
	})
}

func writeQeliToken(t *testing.T, token string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "qeli-api.token")
	if err := os.WriteFile(path, []byte(token+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestQeliCredentialAdapterLifecycleViaIntegrationAPI(t *testing.T) {
	const token = "qeli-test-token"
	api := newQeliFakeAPI(token)
	server := httptest.NewServer(api.handler(t))
	defer server.Close()
	adapter := &QeliCredentialAdapter{
		APIURL: server.URL, TokenFile: writeQeliToken(t, token), Profile: "default",
		Port: 4553, Domain: "node.example.test", HTTPClient: server.Client(),
	}
	ctx := context.Background()
	rec := credentialRecord{
		Credential: Credential{CredentialID: testCredUUID(901), Protocol: CredentialProtocolQeli, Route: CredentialRouteDirect, Spec: CredentialSpec{Username: "alice"}},
		Secret:     credentialSecret{Password: "pass-1"},
	}
	if err := adapter.Apply(ctx, rec, nil); err != nil {
		t.Fatalf("apply: %v", err)
	}
	api.mu.Lock()
	user := api.users["alice"]
	api.mu.Unlock()
	if user == nil || user.Password != "pass-1" || user.Profile != "default" {
		t.Fatalf("created qeli user = %+v", user)
	}

	old := cloneCredentialRecord(rec)
	rec.Secret.Password = "pass-2"
	if err := adapter.Apply(ctx, rec, &old); err != nil {
		t.Fatalf("rotate: %v", err)
	}
	api.mu.Lock()
	user = api.users["alice"]
	api.mu.Unlock()
	if user == nil || user.Password != "pass-2" {
		t.Fatalf("rotated qeli user = %+v", user)
	}

	secret, err := adapter.RenderSecret(rec, ProfileFormatQeliURI)
	if err != nil || secret.Format != ProfileFormatQeliURI || !strings.HasPrefix(secret.Payload, "qeli://") {
		t.Fatalf("render secret = %+v, %v", secret, err)
	}
	if _, err := adapter.RenderSecret(rec, ProfileFormatTrustTunnelURI); !errors.Is(err, ErrCredentialInvalid) {
		t.Fatalf("wrong format error = %v", err)
	}
	if err := adapter.Remove(ctx, rec); err != nil {
		t.Fatalf("remove: %v", err)
	}
	api.mu.Lock()
	_, exists := api.users["alice"]
	api.mu.Unlock()
	if exists {
		t.Fatal("qeli user still exists after remove")
	}
	if err := adapter.Remove(ctx, rec); err != nil {
		t.Fatalf("idempotent remove: %v", err)
	}
}

func TestQeliCredentialAdapterFailsClosedWithoutTokenAndValidatesNames(t *testing.T) {
	adapter := &QeliCredentialAdapter{APIURL: "http://127.0.0.1:1", TokenFile: filepath.Join(t.TempDir(), "missing"), Profile: "default", Port: 4553, Domain: "node.example.test"}
	rec := credentialRecord{
		Credential: Credential{CredentialID: testCredUUID(902), Protocol: CredentialProtocolQeli, Route: CredentialRouteDirect, Spec: CredentialSpec{Username: "alice"}},
		Secret:     credentialSecret{Password: "pass"},
	}
	if err := adapter.Apply(context.Background(), rec, nil); !errors.Is(err, ErrCredentialApplyFailed) {
		t.Fatalf("missing token error = %v", err)
	}
	if _, err := normalizeCredentialSpec(CredentialProtocolQeli, CredentialRouteDirect, CredentialSpec{Username: "bad name"}); !errors.Is(err, ErrCredentialInvalidSpec) {
		t.Fatalf("invalid qeli username error = %v", err)
	}
	if _, err := normalizeCredentialSpec(CredentialProtocolTrustTunnel, CredentialRouteDirect, CredentialSpec{Username: "alice", Listener: "unused"}); !errors.Is(err, ErrCredentialInvalidSpec) {
		t.Fatalf("unexpected trusttunnel listener error = %v", err)
	}
	adapters := NewSystemCredentialAdapters(DefaultCredentialNodeConfig(), newFakeCredentialRunner())
	if _, ok := adapters.Lookup(CredentialProtocolQeli, CredentialRouteCascade); ok {
		t.Fatal("qeli cascade adapter must not be registered")
	}
	if _, ok := adapters.Lookup(CredentialProtocolTrustTunnel, CredentialRouteCascade); ok {
		t.Fatal("trusttunnel cascade adapter must not be registered")
	}
	for _, protocol := range []CredentialProtocol{CredentialProtocolQeli, CredentialProtocolTrustTunnel} {
		secret, err := generateCredentialSecret(protocol, "")
		if err != nil || secret.Password == "" {
			t.Fatalf("generate secret for %s = %+v, %v", protocol, secret, err)
		}
	}
}

type trustTunnelFakeRunner struct {
	mu           sync.Mutex
	calls        []string
	failRestart  bool
	exportOutput string
}

func (f *trustTunnelFakeRunner) Run(_ context.Context, _ string, name string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cmd := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, cmd)
	if name == "systemctl" {
		if f.failRestart {
			return "", errors.New("restart failed")
		}
		return "", nil
	}
	if name == "/opt/trusttunnel/trusttunnel_endpoint" {
		return f.exportOutput, nil
	}
	return "", nil
}

func (f *trustTunnelFakeRunner) setFailRestart(v bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failRestart = v
}

func (f *trustTunnelFakeRunner) callList() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func readTrustTunnelClients(t *testing.T, path string) []trustTunnelClient {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	clients, err := parseTrustTunnelCredentials(raw)
	if err != nil {
		t.Fatalf("parse credentials: %v\n%s", err, raw)
	}
	return clients
}

func TestTrustTunnelCredentialAdapterLifecycleRollbackAndExport(t *testing.T) {
	dir := t.TempDir()
	credPath := filepath.Join(dir, "credentials.toml")
	if err := os.WriteFile(credPath, []byte("[[client]]\nusername = \"bob\"\npassword = \"bob-pass\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	runner := &trustTunnelFakeRunner{exportOutput: "tt://?token=exported\n"}
	cfg := DefaultCredentialNodeConfig()
	cfg.Domain = "node.example.test"
	cfg.TrustTunnelDir = dir
	cfg.TrustTunnelEndpointBin = "/opt/trusttunnel/trusttunnel_endpoint"
	adapter := &TrustTunnelCredentialAdapter{cfg: cfg, runner: runner, fileOps: newTestCredentialFileOps().ops()}
	ctx := context.Background()
	rec := credentialRecord{
		Credential: Credential{CredentialID: testCredUUID(903), Protocol: CredentialProtocolTrustTunnel, Route: CredentialRouteDirect, Spec: CredentialSpec{Username: "alice"}},
		Secret:     credentialSecret{Password: "pass-1"},
	}
	if err := adapter.Apply(ctx, rec, nil); err != nil {
		t.Fatalf("apply: %v", err)
	}
	clients := readTrustTunnelClients(t, credPath)
	if len(clients) != 2 || clients[0].Username != "bob" || clients[1].Username != "alice" || clients[1].Password != "pass-1" {
		t.Fatalf("clients after apply = %+v", clients)
	}
	if got := filePerm(t, credPath); got != 0600 {
		t.Fatalf("credentials mode = %o", got)
	}
	if calls := runner.callList(); len(calls) != 1 || calls[0] != "systemctl restart avari-trusttunnel" {
		t.Fatalf("restart calls = %v", calls)
	}

	old := cloneCredentialRecord(rec)
	rec.Secret.Password = "pass-2"
	if err := adapter.Apply(ctx, rec, &old); err != nil {
		t.Fatalf("rotate: %v", err)
	}
	clients = readTrustTunnelClients(t, credPath)
	if len(clients) != 2 || clients[1].Password != "pass-2" {
		t.Fatalf("clients after rotate = %+v", clients)
	}

	// A failed restart rolls the file back and restarts with the previous one.
	runner.setFailRestart(true)
	beforeFail := cloneCredentialRecord(rec)
	rec.Secret.Password = "pass-3"
	if err := adapter.Apply(ctx, rec, &beforeFail); !errors.Is(err, ErrCredentialApplyFailed) {
		t.Fatalf("failed restart error = %v", err)
	}
	clients = readTrustTunnelClients(t, credPath)
	if len(clients) != 2 || clients[1].Password != "pass-2" {
		t.Fatalf("clients after failed restart = %+v", clients)
	}
	runner.setFailRestart(false)

	rec = beforeFail
	uri, err := adapter.RenderSecret(rec, ProfileFormatTrustTunnelURI)
	if err != nil || uri.Format != ProfileFormatTrustTunnelURI || uri.Payload != "tt://?token=exported\n" {
		t.Fatalf("render uri = %+v, %v", uri, err)
	}
	tomlSecret, err := adapter.RenderSecret(rec, ProfileFormatTrustTunnelTOML)
	if err != nil || tomlSecret.Format != ProfileFormatTrustTunnelTOML {
		t.Fatalf("render toml = %+v, %v", tomlSecret, err)
	}
	calls := runner.callList()
	last := calls[len(calls)-1]
	if !strings.Contains(last, "-c alice") || !strings.Contains(last, "-a node.example.test:8444") || !strings.Contains(last, "--format toml") {
		t.Fatalf("export call = %s", last)
	}
	if _, err := adapter.RenderSecret(rec, ProfileFormatQeliURI); !errors.Is(err, ErrCredentialInvalid) {
		t.Fatalf("wrong format error = %v", err)
	}

	if err := adapter.Remove(ctx, rec); err != nil {
		t.Fatalf("remove: %v", err)
	}
	clients = readTrustTunnelClients(t, credPath)
	if len(clients) != 1 || clients[0].Username != "bob" {
		t.Fatalf("clients after remove = %+v", clients)
	}
	beforeRemoveCalls := len(runner.callList())
	if err := adapter.Remove(ctx, rec); err != nil {
		t.Fatalf("idempotent remove: %v", err)
	}
	if len(runner.callList()) != beforeRemoveCalls {
		t.Fatal("idempotent remove unexpectedly restarted the service")
	}
}

func TestTrustTunnelCredentialAdapterStopsServiceWhenLastClientRemoved(t *testing.T) {
	dir := t.TempDir()
	credPath := filepath.Join(dir, "credentials.toml")
	runner := &trustTunnelFakeRunner{exportOutput: "tt://?token=x\n"}
	cfg := DefaultCredentialNodeConfig()
	cfg.Domain = "node.example.test"
	cfg.TrustTunnelDir = dir
	adapter := &TrustTunnelCredentialAdapter{cfg: cfg, runner: runner, fileOps: newTestCredentialFileOps().ops()}
	rec := credentialRecord{
		Credential: Credential{CredentialID: testCredUUID(905), Protocol: CredentialProtocolTrustTunnel, Route: CredentialRouteDirect, Spec: CredentialSpec{Username: "only"}},
		Secret:     credentialSecret{Password: "pass"},
	}
	ctx := context.Background()
	if err := adapter.Apply(ctx, rec, nil); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if err := adapter.Remove(ctx, rec); err != nil {
		t.Fatalf("remove last: %v", err)
	}
	calls := runner.callList()
	if len(calls) != 2 || calls[0] != "systemctl restart avari-trusttunnel" || calls[1] != "systemctl stop avari-trusttunnel" {
		t.Fatalf("calls = %v", calls)
	}
	if raw, err := os.ReadFile(credPath); err != nil || len(raw) != 0 {
		t.Fatalf("credentials after removing last client = %q, %v", raw, err)
	}
}

func TestTrustTunnelCredentialAdapterRejectsMalformedExistingFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "credentials.toml")
	if err := os.WriteFile(path, []byte("username = \"orphan\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := DefaultCredentialNodeConfig()
	cfg.TrustTunnelDir = dir
	adapter := &TrustTunnelCredentialAdapter{cfg: cfg, runner: &trustTunnelFakeRunner{}, fileOps: newTestCredentialFileOps().ops()}
	rec := credentialRecord{Credential: Credential{CredentialID: testCredUUID(904), Protocol: CredentialProtocolTrustTunnel, Route: CredentialRouteDirect, Spec: CredentialSpec{Username: "alice"}}, Secret: credentialSecret{Password: "pass"}}
	if err := adapter.Apply(context.Background(), rec, nil); !errors.Is(err, ErrCredentialApplyFailed) {
		t.Fatalf("malformed file error = %v", err)
	}
	raw, _ := os.ReadFile(path)
	if string(raw) != "username = \"orphan\"\n" {
		t.Fatalf("malformed file was modified: %q", raw)
	}
}
