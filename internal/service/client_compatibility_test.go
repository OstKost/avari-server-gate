package service

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func TestHysteriaHookPreservesConfig(t *testing.T) {
	dir := t.TempDir()
	cert := filepath.Join(dir, "cert")
	key := filepath.Join(dir, "key")
	path := filepath.Join(dir, "config.yaml")
	for _, p := range []string{cert, key} {
		if err := os.WriteFile(p, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	initial := "listen: :443\ntls:\n  cert: " + cert + "\n  key: " + key + "\n  sniGuard: strict\nauth:\n  type: password\n  password: old\nmasquerade:\n  type: proxy\n  proxy:\n    url: https://example.test\n    rewriteHost: true\nextra: keep\n"
	if err := os.WriteFile(path, []byte(initial), 0600); err != nil {
		t.Fatal(err)
	}
	c := &SystemHysteriaController{ConfigPath: path}
	cfg := &HysteriaConfig{Port: 443, AuthType: "http", AuthURL: SlaveHysteriaAuthURL, CertPath: cert, KeyPath: key}
	if err := c.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if err := c.SaveConfig(&HysteriaConfig{Port: 443}); err != nil {
		t.Fatal(err)
	}
	got, err := c.GetConfig()
	if err != nil || got.AuthType != "http" || got.AuthURL != SlaveHysteriaAuthURL || got.MasqueradeURL != "https://example.test" {
		t.Fatalf("config: %+v %v", got, err)
	}
	doc := readHysteriaYAML(t, path)
	auth := doc["auth"].(map[string]any)
	if auth["type"] != "http" || auth["url"] != nil || auth["http"].(map[string]any)["url"] != SlaveHysteriaAuthURL {
		t.Fatalf("HTTP auth was not written canonically: %#v", auth)
	}
	tlsConfig := doc["tls"].(map[string]any)
	if tlsConfig["cert"] != cert || tlsConfig["key"] != key || tlsConfig["sniGuard"] != "strict" {
		t.Fatalf("TLS config was overwritten: %#v", tlsConfig)
	}
	masquerade := doc["masquerade"].(map[string]any)["proxy"].(map[string]any)
	if masquerade["url"] != "https://example.test" || masquerade["rewriteHost"] != true || doc["extra"] != "keep" {
		t.Fatalf("unrelated config was overwritten: %#v", doc)
	}
	if err := c.SaveConfig(&HysteriaConfig{Port: 443, AuthType: "http", AuthURL: "http://outside.test"}); err == nil {
		t.Fatal("unsafe hook accepted")
	}
}

func TestHysteriaInitialHTTPAuthUsesCanonicalSchema(t *testing.T) {
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "server.crt"), filepath.Join(dir, "server.key")
	for _, path := range []string{cert, key} {
		if err := os.WriteFile(path, []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	configPath := filepath.Join(dir, "config.yaml")
	controller := &SystemHysteriaController{ConfigPath: configPath}
	if err := controller.SaveConfig(&HysteriaConfig{Port: 7443, AuthType: "http", AuthURL: SlaveHysteriaAuthURL, CertPath: cert, KeyPath: key}); err != nil {
		t.Fatal(err)
	}
	doc := readHysteriaYAML(t, configPath)
	auth := doc["auth"].(map[string]any)
	if auth["type"] != "http" || auth["url"] != nil || auth["http"].(map[string]any)["url"] != SlaveHysteriaAuthURL {
		t.Fatalf("initial HTTP auth is not canonical: %#v", auth)
	}
	if doc["listen"] != ":7443" {
		t.Fatalf("listen changed: %#v", doc["listen"])
	}
	tlsConfig := doc["tls"].(map[string]any)
	if tlsConfig["cert"] != cert || tlsConfig["key"] != key {
		t.Fatalf("initial TLS config mismatch: %#v", tlsConfig)
	}
}

func TestHysteriaReapplyMigratesLegacyHTTPAuthAndPreservesFields(t *testing.T) {
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "legacy.crt"), filepath.Join(dir, "legacy.key")
	for _, path := range []string{cert, key} {
		if err := os.WriteFile(path, []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	configPath := filepath.Join(dir, "config.yaml")
	legacy := fmt.Sprintf("listen: :8443\ntls:\n  cert: %q\n  key: %q\n  sniGuard: strict\nauth:\n  type: http\n  url: %q\nmasquerade:\n  type: proxy\n  proxy:\n    url: https://masquerade.example.test\n    rewriteHost: false\nextra: keep\n", cert, key, SlaveHysteriaAuthURL)
	if err := os.WriteFile(configPath, []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	controller := &SystemHysteriaController{ConfigPath: configPath}
	legacyRead, err := controller.GetConfig()
	if err != nil || legacyRead.AuthType != "http" || legacyRead.AuthURL != SlaveHysteriaAuthURL {
		t.Fatalf("legacy auth.url was not readable: config=%+v err=%v", legacyRead, err)
	}
	if err := controller.SaveConfig(&HysteriaConfig{Port: 7443}); err != nil {
		t.Fatal(err)
	}
	got, err := controller.GetConfig()
	if err != nil {
		t.Fatal(err)
	}
	if got.AuthType != "http" || got.AuthURL != SlaveHysteriaAuthURL || got.Port != 7443 || got.CertPath != cert || got.KeyPath != key || got.MasqueradeURL != "https://masquerade.example.test" {
		t.Fatalf("legacy reapply lost settings: %+v", got)
	}
	doc := readHysteriaYAML(t, configPath)
	auth := doc["auth"].(map[string]any)
	if auth["type"] != "http" || auth["url"] != nil || auth["http"].(map[string]any)["url"] != SlaveHysteriaAuthURL {
		t.Fatalf("legacy HTTP auth did not migrate to canonical form: %#v", auth)
	}
	tlsConfig := doc["tls"].(map[string]any)
	if tlsConfig["cert"] != cert || tlsConfig["key"] != key || tlsConfig["sniGuard"] != "strict" {
		t.Fatalf("TLS fields changed: %#v", tlsConfig)
	}
	proxy := doc["masquerade"].(map[string]any)["proxy"].(map[string]any)
	if proxy["url"] != "https://masquerade.example.test" || proxy["rewriteHost"] != false || doc["extra"] != "keep" {
		t.Fatalf("other fields changed: %#v", doc)
	}
}

func TestHysteriaPasswordAuthRemainsPasswordOnReapply(t *testing.T) {
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "server.crt"), filepath.Join(dir, "server.key")
	for _, path := range []string{cert, key} {
		if err := os.WriteFile(path, []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	configPath := filepath.Join(dir, "config.yaml")
	controller := &SystemHysteriaController{ConfigPath: configPath}
	if err := controller.SaveConfig(&HysteriaConfig{Port: 443, Password: "single-secret", CertPath: cert, KeyPath: key}); err != nil {
		t.Fatal(err)
	}
	if err := controller.SaveConfig(&HysteriaConfig{Port: 443}); err != nil {
		t.Fatal(err)
	}
	doc := readHysteriaYAML(t, configPath)
	auth := doc["auth"].(map[string]any)
	if auth["type"] != "password" || auth["password"] != "single-secret" || auth["http"] != nil {
		t.Fatalf("single-password auth changed: %#v", auth)
	}
}

func readHysteriaYAML(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}
func TestVlessClientsPreserveAndRollback(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "xray")
	ctl := filepath.Join(dir, "systemctl")
	path := filepath.Join(dir, "config.json")
	for _, p := range []string{binary, ctl} {
		if err := os.WriteFile(p, []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	c := &SystemVlessController{ConfigPath: path, BinaryPath: binary, ServiceName: "xray"}
	cfg := &VlessConfig{Port: 443}
	if err := c.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	alice, err := c.AddVlessClient("alice")
	if err != nil {
		t.Fatal(err)
	}
	again, err := c.AddVlessClient("alice")
	if err != nil || alice.UUID != again.UUID {
		t.Fatal("idempotency failed")
	}
	bob, err := c.AddVlessClient("bob")
	if err != nil || alice.UUID == bob.UUID {
		t.Fatal("distinct UUIDs required")
	}
	data, _ := os.ReadFile(path)
	var root map[string]any
	_ = json.Unmarshal(data, &root)
	in := root["inbounds"].([]any)[0].(map[string]any)
	clients := in["settings"].(map[string]any)["clients"].([]any)
	if len(clients) != 3 {
		t.Fatalf("legacy client lost: %d", len(clients))
	}
	if err := c.DeleteVlessClient("alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.GetVlessClient("bob"); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(path)
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nexit 1\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := c.AddVlessClient("charlie"); err == nil {
		t.Fatal("validation failure accepted")
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("failed validation changed config")
	}
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ctl, []byte("#!/bin/sh\nexit 1\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := c.AddVlessClient("charlie"); err == nil {
		t.Fatal("restart failure accepted")
	}
	after, _ = os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("restart failure did not restore config")
	}
}

func TestEmptyVlessConfigWithRealXray(t *testing.T) {
	binary := os.Getenv("TEST_REAL_XRAY")
	if binary == "" {
		t.Skip("no verified Xray supplied")
	}
	path := filepath.Join(t.TempDir(), "config.json")
	c := &SystemVlessController{BinaryPath: binary, ConfigPath: path}
	cfg := &VlessConfig{Port: 24443, SNI: "www.example.com", EmptyClients: true}
	if err := c.SaveConfig(cfg); err != nil {
		t.Fatalf("real Xray rejected empty-client configuration: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		t.Fatal(err)
	}
	clients := root["inbounds"].([]any)[0].(map[string]any)["settings"].(map[string]any)["clients"].([]any)
	if len(clients) != 0 {
		t.Fatal("unexpected default credential")
	}
	if _, err := c.ExportClient("alice", "example.test"); err == nil {
		t.Fatal("empty default client exported")
	}
	dir := t.TempDir()
	systemctl := filepath.Join(dir, "systemctl")
	if err := os.WriteFile(systemctl, []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	c.ServiceName = "xray"
	first, err := c.AddVlessClient("alice")
	if err != nil {
		t.Fatalf("real Xray rejected alice config: %v", err)
	}
	second, err := c.AddVlessClient("bob")
	if err != nil || first.UUID == second.UUID {
		t.Fatalf("real Xray rejected second client: %v", err)
	}
	if err := c.DeleteVlessClient("alice"); err != nil {
		t.Fatalf("real Xray rejected client removal: %v", err)
	}
	if _, err := c.GetVlessClient("bob"); err != nil {
		t.Fatal(err)
	}
}

// TestVlessRealityClientTrafficAndRevocation is opt-in because it launches real
// Xray processes. It proves an actual proxied HTTP request, beyond -test config
// validation; no external hosts, system services, or persistent files are used.
func TestVlessRealityClientTrafficAndRevocation(t *testing.T) {
	binary := os.Getenv("TEST_REAL_XRAY")
	if binary == "" {
		t.Skip("set TEST_REAL_XRAY to run local Xray client/server integration")
	}
	if _, err := exec.LookPath(binary); err != nil {
		t.Fatalf("TEST_REAL_XRAY unavailable: %v", err)
	}
	port := freeLoopbackPort(t)
	serverDir := t.TempDir()
	configPath := filepath.Join(serverDir, "server.json")
	serverCtl := filepath.Join(serverDir, "systemctl")
	// Controller operations update only this temporary config. The test owns
	// server startup and shutdown directly, so every subprocess has a Wait.
	if err := os.WriteFile(serverCtl, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", serverDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	server := &SystemVlessController{BinaryPath: binary, ConfigPath: configPath, ServiceName: "local-test-xray", ServicePath: filepath.Join(serverDir, "unused.service")}
	// Reality needs a distinct TLS 1.3 destination. The proxied HTTP target
	// below is a separate local service reached after the Reality handshake.
	realityTarget := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "local-reality-destination")
	}))
	realityTarget.TLS = &tls.Config{MinVersion: tls.VersionTLS13}
	realityTarget.StartTLS()
	defer realityTarget.Close()
	realityAddr := strings.TrimPrefix(realityTarget.URL, "https://")
	cfg := &VlessConfig{Port: port, SNI: "www.example.com", Dest: realityAddr, EmptyClients: true}
	if err := server.SaveConfig(cfg); err != nil {
		t.Fatalf("write synthetic server config: %v", err)
	}
	first, err := server.AddVlessClient("alice")
	if err != nil {
		t.Fatalf("add first client: %v", err)
	}
	second, err := server.AddVlessClient("bob")
	if err != nil || first.UUID == second.UUID {
		t.Fatalf("add distinct second client: %v", err)
	}
	// This generated test config has no routing section; make the synthetic
	// server's default outbound explicit so the HTTP target reaches freedom.
	configData, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var serverConfig map[string]any
	if err := json.Unmarshal(configData, &serverConfig); err != nil {
		t.Fatal(err)
	}
	serverConfig["routing"] = map[string]any{"rules": []any{map[string]any{
		"type": "field", "network": "tcp", "outboundTag": "direct",
	}}}
	serverConfig["outbounds"] = []any{map[string]any{
		"protocol": "freedom", "tag": "direct",
		"settings": map[string]any{"finalRules": []any{map[string]any{
			"action": "allow", "ip": []string{"127.0.0.1/32"},
		}}},
	}}
	configData, err = json.Marshal(serverConfig)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, configData, 0600); err != nil {
		t.Fatal(err)
	}
	serverProcess := startXrayServer(t, binary, configPath, port)
	t.Cleanup(func() { stopXrayServer(t, serverProcess) })

	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "local-vless-target")
	}))
	defer target.Close()
	targetURL := target.URL
	probe := func(name string, client *VlessClient) error {
		return runVlessClientProbe(t, binary, name, port, client, targetURL)
	}
	if err := probe("alice", first); err != nil {
		t.Fatalf("first real Xray client session failed: %v; server log: %s", err, serverProcess.output())
	}
	if err := probe("bob", second); err != nil {
		t.Fatalf("second real Xray client session failed: %v; server log: %s", err, serverProcess.output())
	}
	stopXrayServer(t, serverProcess)
	if err := server.DeleteVlessClient("alice"); err != nil {
		t.Fatalf("revoke first client: %v", err)
	}
	serverProcess = startXrayServer(t, binary, configPath, port)
	if err := probe("bob-after-revoke", second); err != nil {
		t.Fatalf("remaining client failed after independent revocation: %v", err)
	}
	if err := probe("alice-after-revoke", first); err == nil {
		t.Fatal("revoked client still established a proxied HTTP session")
	}
}

// TestVlessRealityAvariGateCoreCompatibility is opt-in. It starts a real Xray
// server from Gate's generated configuration and a real AvariGate mbox sidecar
// client, then fetches a local HTTP target through the VLESS Reality tunnel.
// TEST_REAL_XRAY_DEST selects the REALITY target/SNI (default www.microsoft.com,
// which negotiates X25519MLKEM768 with Xray 26.11.9).
func TestVlessRealityAvariGateCoreCompatibility(t *testing.T) {
	xrayBinary := os.Getenv("TEST_REAL_XRAY")
	if xrayBinary == "" {
		t.Skip("set TEST_REAL_XRAY to run real Xray server integration")
	}
	coreBinary := os.Getenv("TEST_AVARIGATE_CORE_BIN")
	if coreBinary == "" {
		t.Skip("set TEST_AVARIGATE_CORE_BIN to run the AvariGate core compatibility test")
	}
	if _, err := exec.LookPath(xrayBinary); err != nil {
		t.Fatalf("TEST_REAL_XRAY unavailable: %v", err)
	}
	if _, err := exec.LookPath(coreBinary); err != nil {
		t.Fatalf("TEST_AVARIGATE_CORE_BIN unavailable: %v", err)
	}
	destHost := strings.TrimSpace(os.Getenv("TEST_REAL_XRAY_DEST"))
	if destHost == "" {
		destHost = "www.microsoft.com"
	}
	if strings.ContainsAny(destHost, "/: ") {
		t.Fatalf("TEST_REAL_XRAY_DEST must be a host name, got %q", destHost)
	}
	port := freeLoopbackPort(t)
	serverDir := t.TempDir()
	configPath := filepath.Join(serverDir, "server.json")
	serverCtl := filepath.Join(serverDir, "systemctl")
	if err := os.WriteFile(serverCtl, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", serverDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	server := &SystemVlessController{
		BinaryPath:  xrayBinary,
		ConfigPath:  configPath,
		ServiceName: "local-test-xray",
		ServicePath: filepath.Join(serverDir, "unused.service"),
	}
	cfg := &VlessConfig{Port: port, SNI: destHost, Dest: net.JoinHostPort(destHost, "443"), EmptyClients: true}
	if err := server.SaveConfig(cfg); err != nil {
		t.Fatalf("write Gate VLESS server config: %v", err)
	}
	client, err := server.AddVlessClient("compat")
	if err != nil {
		t.Fatalf("add VLESS client: %v", err)
	}
	configData, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var serverConfig map[string]any
	if err := json.Unmarshal(configData, &serverConfig); err != nil {
		t.Fatal(err)
	}
	serverConfig["routing"] = map[string]any{"rules": []any{map[string]any{
		"type": "field", "network": "tcp", "outboundTag": "direct",
	}}}
	serverConfig["outbounds"] = []any{map[string]any{
		"protocol": "freedom", "tag": "direct",
		"settings": map[string]any{"finalRules": []any{map[string]any{
			"action": "allow", "ip": []string{"127.0.0.1/32"},
		}}},
	}}
	configData, err = json.Marshal(serverConfig)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, configData, 0600); err != nil {
		t.Fatal(err)
	}
	serverProcess := startXrayServer(t, xrayBinary, configPath, port)
	t.Cleanup(func() { stopXrayServer(t, serverProcess) })

	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "avari-core-vless-ok")
	}))
	defer target.Close()

	clientPort := freeLoopbackPort(t)
	clientConfig := map[string]any{
		"log": map[string]any{"level": "info"},
		"inbounds": []any{map[string]any{
			"type": "mixed", "tag": "mixed-in", "listen": "127.0.0.1", "listen_port": clientPort,
		}},
		"outbounds": []any{map[string]any{
			"type": "vless", "tag": "avari-core",
			"server": "127.0.0.1", "server_port": port,
			"uuid": client.UUID, "flow": DefaultVlessFlow, "packet_encoding": "xudp",
			"tls": map[string]any{
				"enabled": true, "server_name": client.SNI,
				"utls": map[string]any{"enabled": true, "fingerprint": client.Fingerprint},
				"reality": map[string]any{
					"enabled": true, "public_key": client.PublicKey, "short_id": client.ShortID,
				},
			},
		}},
		"route": map[string]any{"final": "avari-core"},
	}
	clientData, err := json.Marshal(clientConfig)
	if err != nil {
		t.Fatal(err)
	}
	clientPath := filepath.Join(serverDir, "client.json")
	if err := os.WriteFile(clientPath, clientData, 0600); err != nil {
		t.Fatal(err)
	}
	clientProcess := startAvariGateCore(t, coreBinary, clientPath, clientPort)
	t.Cleanup(func() { stopXrayServer(t, clientProcess) })

	proxyURL, err := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", clientPort))
	if err != nil {
		t.Fatal(err)
	}
	transport := &http.Transport{Proxy: http.ProxyURL(proxyURL)}
	defer transport.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := (&http.Client{Transport: transport, Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("AvariGate core VLESS session failed: %v; server log: %s; client log: %s", err, serverProcess.output(), clientProcess.output())
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read proxied response: %v; server log: %s; client log: %s", err, serverProcess.output(), clientProcess.output())
	}
	if resp.StatusCode != 200 || string(body) != "avari-core-vless-ok" {
		t.Fatalf("target response status=%d body=%q; server log: %s; client log: %s", resp.StatusCode, body, serverProcess.output(), clientProcess.output())
	}
}

func freeLoopbackPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	return p
}

type xrayServerProcess struct {
	cmd          *exec.Cmd
	cancel       context.CancelFunc
	outputBuffer safeLogBuffer
	done         chan error
}

func (p *xrayServerProcess) output() string { return p.outputBuffer.String() }

type safeLogBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (b *safeLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *safeLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func startXrayServer(t *testing.T, binary, config string, port int) *xrayServerProcess {
	t.Helper()
	return startLocalProcess(t, "Xray server", binary, config, port)
}

func startAvariGateCore(t *testing.T, binary, config string, port int) *xrayServerProcess {
	t.Helper()
	return startLocalProcess(t, "AvariGate core", binary, config, port)
}

func startLocalProcess(t *testing.T, label, binary, config string, port int) *xrayServerProcess {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	cmd := exec.CommandContext(ctx, binary, "run", "-c", config)
	proc := &xrayServerProcess{cmd: cmd, cancel: cancel, done: make(chan error, 1)}
	cmd.Stdout, cmd.Stderr = &proc.outputBuffer, &proc.outputBuffer
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatalf("start %s: %v", label, err)
	}
	go func() { proc.done <- cmd.Wait() }()
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-proc.done:
			cancel()
			t.Fatalf("%s exited before listening: %v; stdout/stderr: %s", label, err, proc.output())
		default:
		}
		if waitPort(port, 100*time.Millisecond) {
			return proc
		}
		time.Sleep(25 * time.Millisecond)
	}
	_ = cmd.Process.Kill()
	select {
	case <-proc.done:
	case <-time.After(2 * time.Second):
	}
	cancel()
	t.Fatalf("%s failed to listen before timeout; stdout/stderr: %s", label, proc.output())
	return nil
}

func stopXrayServer(t *testing.T, proc *xrayServerProcess) {
	t.Helper()
	if proc == nil || proc.cmd.Process == nil {
		return
	}
	_ = proc.cmd.Process.Kill()
	select {
	case <-proc.done:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for Xray server process (pid %d), stdout/stderr: %s", proc.cmd.Process.Pid, proc.output())
	}
	proc.cancel()
}

func waitPort(port int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 100*time.Millisecond)
		if err == nil {
			_ = c.Close()
			return true
		}
		time.Sleep(25 * time.Millisecond)
	}
	return false
}

func runVlessClientProbe(t *testing.T, binary, tag string, serverPort int, client *VlessClient, target string) error {
	t.Helper()
	dir := t.TempDir()
	port := freeLoopbackPort(t)
	if client == nil {
		return fmt.Errorf("missing client credentials")
	}
	// Xray's local SOCKS inbound sends requests over a Reality VLESS outbound.
	cfg := map[string]any{
		"log": map[string]any{"loglevel": "warning"},
		"inbounds": []any{map[string]any{
			"listen": "127.0.0.1", "port": port, "protocol": "socks",
			"settings": map[string]any{"udp": false},
		}},
		"outbounds": []any{map[string]any{
			"tag": tag, "protocol": "vless",
			"settings": map[string]any{"vnext": []any{map[string]any{
				"address": "127.0.0.1", "port": serverPort,
				"users": []any{map[string]any{"id": client.UUID, "encryption": "none", "flow": DefaultVlessFlow}},
			}}},
			"streamSettings": map[string]any{
				"network": "tcp", "security": "reality",
				"realitySettings": map[string]any{"serverName": client.SNI, "fingerprint": "chrome", "publicKey": client.PublicKey, "shortId": client.ShortID},
			},
		}},
	}
	data, _ := json.Marshal(cfg)
	path := filepath.Join(dir, "client.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		return err
	}
	cmd := exec.Command(binary, "run", "-c", path)
	var clientLog safeLogBuffer
	cmd.Stdout, cmd.Stderr = &clientLog, &clientLog
	if err := cmd.Start(); err != nil {
		return err
	}
	defer func() { _ = cmd.Process.Kill(); _, _ = cmd.Process.Wait() }()
	if !waitPort(port, 3*time.Second) {
		return fmt.Errorf("Xray client SOCKS listener failed")
	}
	proxy := fmt.Sprintf("socks5h://127.0.0.1:%d", port)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	transport := &http.Transport{Proxy: func(*http.Request) (*url.URL, error) { return url.Parse(proxy) }}
	defer transport.CloseIdleConnections()
	resp, err := (&http.Client{Transport: transport, Timeout: 4 * time.Second}).Do(req)
	if err != nil {
		return fmt.Errorf("%w; client log: %s", err, clientLog.String())
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode != 200 || string(body) != "local-vless-target" {
		return fmt.Errorf("target response status=%d body=%q", resp.StatusCode, body)
	}
	return nil
}
