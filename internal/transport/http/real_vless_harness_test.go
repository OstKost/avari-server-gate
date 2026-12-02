package http

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"avari-server-gate/internal/domain"
	"avari-server-gate/internal/service"
	"gopkg.in/yaml.v3"
)

// TestOptInVlessLoopbackHTTPHarness is an external, opt-in API harness used by
// apps/backend's Master integration test. Every API/config/token/runtime path
// is under t.TempDir, and the HTTP and Xray listeners bind loopback only.
func TestOptInVlessLoopbackHTTPHarness(t *testing.T) {
	if os.Getenv("TEST_GATE_XRAY_HARNESS") != "1" {
		t.Skip("set TEST_GATE_XRAY_HARNESS=1 to serve the isolated Gate/Xray harness")
	}
	binary := os.Getenv("TEST_REAL_XRAY")
	if binary == "" {
		t.Fatal("TEST_REAL_XRAY must point to a verified Xray binary")
	}
	if _, err := exec.LookPath(binary); err != nil {
		t.Fatalf("TEST_REAL_XRAY unavailable: %v", err)
	}
	tempDir := t.TempDir()
	serverPort := harnessFreeLoopbackPort(t)
	realityTarget := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "local-reality-destination")
	}))
	realityTarget.TLS = &tls.Config{MinVersion: tls.VersionTLS13}
	realityTarget.StartTLS()
	defer realityTarget.Close()
	realityAddr := strings.TrimPrefix(realityTarget.URL, "https://")
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "local-vless-target")
	}))
	defer target.Close()

	configPath := filepath.Join(tempDir, "xray.json")
	ctl := &service.SystemVlessController{BinaryPath: binary, ConfigPath: configPath, ServiceName: "avari-test-xray"}
	if err := ctl.SaveConfig(&service.VlessConfig{Port: serverPort, SNI: "www.example.com", Dest: realityAddr, EmptyClients: true}); err != nil {
		t.Fatalf("create temporary Reality config: %v", err)
	}
	configData, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var xrayConfig map[string]any
	if err := json.Unmarshal(configData, &xrayConfig); err != nil {
		t.Fatal(err)
	}
	inbounds := xrayConfig["inbounds"].([]any)
	inbound := inbounds[0].(map[string]any)
	inbound["listen"] = "127.0.0.1"
	xrayConfig["routing"] = map[string]any{"rules": []any{map[string]any{"type": "field", "network": "tcp", "outboundTag": "direct"}}}
	xrayConfig["outbounds"] = []any{map[string]any{"protocol": "freedom", "tag": "direct", "settings": map[string]any{"finalRules": []any{map[string]any{"action": "allow", "ip": []string{"127.0.0.1/32"}}}}}}
	configData, err = json.Marshal(xrayConfig)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, configData, 0600); err != nil {
		t.Fatal(err)
	}

	manager := newLoopbackXrayManager(binary, configPath, serverPort)
	managerAddr := manager.listen(t)
	writeSystemctlShim(t, tempDir, managerAddr)
	t.Setenv("PATH", tempDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	manager.start(t)
	t.Cleanup(func() { manager.close(t) })

	initial, err := ctl.ListVlessClients()
	if err != nil || len(initial) != 0 {
		t.Fatalf("initial clients = %v, err=%v", initial, err)
	}

	confPath := filepath.Join(tempDir, "gate-config.json")
	if err := os.WriteFile(confPath, []byte(`{"portBindings":[],"users":[],"loggingLevel":"INFO","mtu":1400}`), 0600); err != nil {
		t.Fatal(err)
	}
	mita := &mockMitaCtrl{installed: true, version: "test", systemdActive: true, proxyRunning: true}
	admin := service.NewAdminService(domain.NewConfigManager(confPath), mita, service.NewInstallerService(mita), &service.LogsService{}, "test", "test")
	admin.SetVlessController(ctl)
	tokenPath := filepath.Join(tempDir, "gate-token")
	token, err := GenerateOrReadToken(tokenPath)
	if err != nil {
		t.Fatal(err)
	}
	gate := NewServer(ServerConfig{Addr: "127.0.0.1:0", TokenPath: tokenPath}, admin)
	serveDone := make(chan error, 1)
	go func() { serveDone <- gate.Start() }()
	baseURL := waitForGateHarness(t, gate, token)

	ready := struct {
		URL       string `json:"url"`
		TokenFile string `json:"token_file"`
		Port      int    `json:"port"`
		TargetURL string `json:"target_url"`
	}{URL: baseURL, TokenFile: tokenPath, Port: serverPort, TargetURL: target.URL}
	readyJSON, _ := json.Marshal(ready)
	fmt.Printf("GATE_HARNESS_READY %s\n", readyJSON)
	signalCtx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	<-signalCtx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if err := gate.Shutdown(shutdownCtx); err != nil {
		t.Errorf("shutdown Gate HTTP server: %v", err)
	}
	select {
	case err := <-serveDone:
		if err != nil && err != http.ErrServerClosed {
			t.Errorf("Gate HTTP server exited: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("Gate HTTP server did not stop in time")
	}
}

// TestOptInHysteriaLoopbackHTTPHarness serves the same authenticated Gate API
// with a temporary SystemHysteriaController and bounded local process manager.
// The Master test applies the config through PUT /v1/hysteria/config.
func TestOptInHysteriaLoopbackHTTPHarness(t *testing.T) {
	if os.Getenv("TEST_GATE_HYSTERIA_HARNESS") != "1" {
		t.Skip("set TEST_GATE_HYSTERIA_HARNESS=1 to serve the isolated Hysteria Gate harness")
	}
	binary := os.Getenv("TEST_REAL_HYSTERIA")
	if binary == "" {
		t.Fatal("TEST_REAL_HYSTERIA must point to a verified Hysteria binary")
	}
	if _, err := exec.LookPath(binary); err != nil {
		t.Fatalf("TEST_REAL_HYSTERIA unavailable: %v", err)
	}
	tempDir := t.TempDir()
	port := harnessFreeUDPPort(t)
	certPath, keyPath := filepath.Join(tempDir, "server.crt"), filepath.Join(tempDir, "server.key")
	if err := service.GenerateSelfSignedCert(certPath, keyPath, "hysteria.test"); err != nil {
		t.Fatalf("generate synthetic Hysteria TLS certificate: %v", err)
	}
	configPath := filepath.Join(tempDir, "hysteria.yaml")
	controller := &service.SystemHysteriaController{BinaryPath: binary, ConfigPath: configPath}
	manager := newLoopbackHysteriaManager(binary, configPath, port)
	managerURL := manager.listen(t)
	writeSystemctlShim(t, tempDir, managerURL)
	t.Setenv("PATH", tempDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Cleanup(func() { manager.close(t) })

	gateConfigPath := filepath.Join(tempDir, "gate-config.json")
	if err := os.WriteFile(gateConfigPath, []byte(`{"portBindings":[],"users":[],"loggingLevel":"INFO","mtu":1400}`), 0600); err != nil {
		t.Fatal(err)
	}
	mita := &mockMitaCtrl{installed: true, version: "test", systemdActive: true, proxyRunning: true}
	admin := service.NewAdminService(domain.NewConfigManager(gateConfigPath), mita, service.NewInstallerService(mita), &service.LogsService{}, "test", "test")
	admin.SetHysteriaController(controller)
	tokenPath := filepath.Join(tempDir, "gate-token")
	if _, err := GenerateOrReadToken(tokenPath); err != nil {
		t.Fatal(err)
	}
	gate := NewServer(ServerConfig{Addr: "127.0.0.1:0", TokenPath: tokenPath}, admin)
	serveDone := make(chan error, 1)
	go func() { serveDone <- gate.Start() }()
	baseURL := waitForGateHarness(t, gate, mustReadHarnessToken(t, tokenPath))
	ready := struct {
		URL       string `json:"url"`
		TokenFile string `json:"token_file"`
		Port      int    `json:"port"`
		CertPath  string `json:"cert_path"`
		KeyPath   string `json:"key_path"`
	}{URL: baseURL, TokenFile: tokenPath, Port: port, CertPath: certPath, KeyPath: keyPath}
	readyJSON, _ := json.Marshal(ready)
	fmt.Printf("GATE_HYSTERIA_HARNESS_READY %s\n", readyJSON)
	signalCtx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	<-signalCtx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if err := gate.Shutdown(shutdownCtx); err != nil {
		t.Errorf("shutdown Gate HTTP server: %v", err)
	}
	select {
	case err := <-serveDone:
		if err != nil && err != http.ErrServerClosed {
			t.Errorf("Gate HTTP server exited: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("Gate HTTP server did not stop in time")
	}
}

func mustReadHarnessToken(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(data))
}

func waitForGateHarness(t *testing.T, gate *Server, token string) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		addr := gate.Addr()
		if addr != "" {
			url := "http://" + addr + "/v1/vless/status"
			req, _ := http.NewRequest(http.MethodGet, url, nil)
			req.Header.Set("Authorization", "Bearer "+token)
			resp, err := (&http.Client{Timeout: 250 * time.Millisecond}).Do(req)
			if err == nil {
				_ = resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					return "http://" + addr + "/v1"
				}
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("Gate server did not become ready")
	return ""
}

type loopbackXrayManager struct {
	binary, config string
	port           int
	mu             sync.Mutex
	server         *http.Server
	serveDone      chan error
	listener       net.Listener
	ctx            context.Context
	cancel         context.CancelFunc
	proc           *harnessXrayProcess
}

func newLoopbackXrayManager(binary, config string, port int) *loopbackXrayManager {
	ctx, cancel := context.WithCancel(context.Background())
	return &loopbackXrayManager{binary: binary, config: config, port: port, ctx: ctx, cancel: cancel}
}

func (m *loopbackXrayManager) listen(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	m.listener = ln
	mux := http.NewServeMux()
	for _, action := range []string{"start", "restart", "stop"} {
		action := action
		mux.HandleFunc("POST /xray/"+action, func(w http.ResponseWriter, _ *http.Request) {
			var err error
			switch action {
			case "start":
				err = m.startProcess()
			case "restart":
				err = m.restartProcess()
			case "stop":
				err = m.stopProcess()
			}
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		})
	}
	m.server = &http.Server{Handler: mux, ReadHeaderTimeout: time.Second}
	m.serveDone = make(chan error, 1)
	go func() { m.serveDone <- m.server.Serve(ln) }()
	return "http://" + ln.Addr().String()
}

type loopbackHysteriaManager struct {
	binary, config string
	port           int
	mu             sync.Mutex
	server         *http.Server
	listener       net.Listener
	serveDone      chan error
	ctx            context.Context
	cancel         context.CancelFunc
	proc           *harnessHysteriaProcess
}

type harnessHysteriaProcess struct {
	cmd    *exec.Cmd
	cancel context.CancelFunc
	done   chan error
	logs   synchronizedHarnessLogs
}

func (p *harnessHysteriaProcess) output() string { return p.logs.String() }

func newLoopbackHysteriaManager(binary, config string, port int) *loopbackHysteriaManager {
	ctx, cancel := context.WithCancel(context.Background())
	return &loopbackHysteriaManager{binary: binary, config: config, port: port, ctx: ctx, cancel: cancel}
}

func (m *loopbackHysteriaManager) listen(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	m.listener = ln
	mux := http.NewServeMux()
	for _, action := range []string{"start", "restart", "stop"} {
		action := action
		mux.HandleFunc("POST /hysteria/"+action, func(w http.ResponseWriter, _ *http.Request) {
			var err error
			switch action {
			case "start":
				err = m.startProcess()
			case "restart":
				err = m.restartProcess()
			case "stop":
				err = m.stopProcess()
			}
			if err != nil {
				fmt.Fprintf(os.Stderr, "HYSTERIA_TEST_MANAGER_ERROR action=%s error=%v\n", action, err)
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		})
	}
	m.server = &http.Server{Handler: mux, ReadHeaderTimeout: time.Second}
	m.serveDone = make(chan error, 1)
	go func() { m.serveDone <- m.server.Serve(ln) }()
	return "http://" + ln.Addr().String()
}

func (m *loopbackHysteriaManager) startProcess() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.proc != nil {
		return nil
	}
	if err := m.loopbackConfig(); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(m.ctx)
	cmd := exec.CommandContext(ctx, m.binary, "server", "-c", m.config)
	proc := &harnessHysteriaProcess{cmd: cmd, cancel: cancel, done: make(chan error, 1)}
	cmd.Stdout, cmd.Stderr = &proc.logs, &proc.logs
	if err := cmd.Start(); err != nil {
		cancel()
		return err
	}
	go func() { proc.done <- cmd.Wait() }()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-proc.done:
			cancel()
			return fmt.Errorf("Hysteria exited before serving UDP: %v; output: %s", err, proc.output())
		default:
		}
		if harnessUDPPortBusy(m.port) {
			m.proc = proc
			return nil
		}
		time.Sleep(25 * time.Millisecond)
	}
	_ = cmd.Process.Kill()
	select {
	case <-proc.done:
	case <-time.After(2 * time.Second):
	}
	cancel()
	return fmt.Errorf("Hysteria did not bind UDP port within 5s; output: %s", proc.output())
}

func (m *loopbackHysteriaManager) loopbackConfig() error {
	data, err := os.ReadFile(m.config)
	if err != nil {
		return err
	}
	var config map[string]any
	if err := yaml.Unmarshal(data, &config); err != nil {
		return err
	}
	config["listen"] = net.JoinHostPort("127.0.0.1", fmt.Sprint(m.port))
	data, err = yaml.Marshal(config)
	if err != nil {
		return err
	}
	return os.WriteFile(m.config, data, 0600)
}

func harnessUDPPortBusy(port int) bool {
	conn, err := net.ListenPacket("udp", net.JoinHostPort("127.0.0.1", fmt.Sprint(port)))
	if err != nil {
		return strings.Contains(strings.ToLower(err.Error()), "address already in use")
	}
	_ = conn.Close()
	return false
}

func (m *loopbackHysteriaManager) restartProcess() error {
	if err := m.stopProcess(); err != nil {
		return err
	}
	return m.startProcess()
}

func (m *loopbackHysteriaManager) stopProcess() error {
	m.mu.Lock()
	proc := m.proc
	m.proc = nil
	m.mu.Unlock()
	if proc == nil {
		return nil
	}
	_ = proc.cmd.Process.Kill()
	select {
	case <-proc.done:
		proc.cancel()
		return nil
	case <-time.After(3 * time.Second):
		proc.cancel()
		return fmt.Errorf("timed out waiting for Hysteria PID %d; output: %s", proc.cmd.Process.Pid, proc.output())
	}
}

func (m *loopbackHysteriaManager) close(t *testing.T) {
	t.Helper()
	m.cancel()
	if err := m.stopProcess(); err != nil {
		t.Errorf("stop test Hysteria server: %v", err)
	}
	if m.server != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = m.server.Shutdown(ctx)
		select {
		case err := <-m.serveDone:
			if err != nil && err != http.ErrServerClosed {
				t.Errorf("stop Hysteria process manager: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Error("Hysteria process manager did not stop in time")
		}
	}
	if m.listener != nil {
		_ = m.listener.Close()
	}
}

func harnessFreeUDPPort(t *testing.T) int {
	t.Helper()
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := conn.LocalAddr().(*net.UDPAddr).Port
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	return port
}

func (m *loopbackXrayManager) start(t *testing.T) {
	t.Helper()
	if err := m.startProcess(); err != nil {
		t.Fatalf("start test Xray server: %v", err)
	}
}

func (m *loopbackXrayManager) startProcess() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.proc != nil {
		return nil
	}
	proc, err := startXrayProcess(m.ctx, m.binary, m.config, m.port)
	if err != nil {
		return err
	}
	m.proc = proc
	return nil
}

func (m *loopbackXrayManager) restartProcess() error {
	if err := m.stopProcess(); err != nil {
		return err
	}
	return m.startProcess()
}

func (m *loopbackXrayManager) stopProcess() error {
	m.mu.Lock()
	proc := m.proc
	m.proc = nil
	m.mu.Unlock()
	if proc == nil {
		return nil
	}
	return stopXrayProcess(proc)
}

func (m *loopbackXrayManager) close(t *testing.T) {
	t.Helper()
	m.cancel()
	if err := m.stopProcess(); err != nil {
		t.Errorf("stop test Xray server: %v", err)
	}
	if m.server != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = m.server.Shutdown(ctx)
		select {
		case err := <-m.serveDone:
			if err != nil && err != http.ErrServerClosed {
				t.Errorf("stop test Xray process manager: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Error("test Xray process manager did not stop in time")
		}
	}
	if m.listener != nil {
		_ = m.listener.Close()
	}
}

type harnessXrayProcess struct {
	cmd    *exec.Cmd
	cancel context.CancelFunc
	done   chan error
	logs   synchronizedHarnessLogs
}

type synchronizedHarnessLogs struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (b *synchronizedHarnessLogs) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *synchronizedHarnessLogs) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (p *harnessXrayProcess) output() string { return p.logs.String() }

func startXrayProcess(parent context.Context, binary, config string, port int) (*harnessXrayProcess, error) {
	ctx, cancel := context.WithCancel(parent)
	cmd := exec.CommandContext(ctx, binary, "run", "-c", config)
	proc := &harnessXrayProcess{cmd: cmd, cancel: cancel, done: make(chan error, 1)}
	cmd.Stdout, cmd.Stderr = &proc.logs, &proc.logs
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	go func() { proc.done <- cmd.Wait() }()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-proc.done:
			cancel()
			return nil, fmt.Errorf("Xray exited before listening: %v; output: %s", err, proc.output())
		default:
		}
		if harnessWaitPort(port, 100*time.Millisecond) {
			return proc, nil
		}
		time.Sleep(25 * time.Millisecond)
	}
	_ = cmd.Process.Kill()
	select {
	case <-proc.done:
	case <-time.After(2 * time.Second):
	}
	cancel()
	return nil, fmt.Errorf("Xray did not listen within 5s; output: %s", proc.output())
}

func stopXrayProcess(proc *harnessXrayProcess) error {
	if proc == nil || proc.cmd.Process == nil {
		return nil
	}
	_ = proc.cmd.Process.Kill()
	select {
	case <-proc.done:
		proc.cancel()
		return nil
	case <-time.After(3 * time.Second):
		proc.cancel()
		return fmt.Errorf("timed out waiting for Xray PID %d; output: %s", proc.cmd.Process.Pid, proc.output())
	}
}

func writeSystemctlShim(t *testing.T, dir, managerURL string) {
	t.Helper()
	path := filepath.Join(dir, "systemctl")
	script := "#!/bin/sh\ncase \"$1\" in\n  is-active) echo active; exit 0 ;;\n  start|restart|stop) service=xray; [ \"$2\" = hysteria-server ] && service=hysteria; exec curl --fail --silent --show-error --max-time 8 -X POST \"" + managerURL + "/$service/$1\" ;;\n  *) exit 0 ;;\nesac\n"
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
}

func harnessFreeLoopbackPort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port
}

func harnessWaitPort(port int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", fmt.Sprint(port)), 100*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false
}
