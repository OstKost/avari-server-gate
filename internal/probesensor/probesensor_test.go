package probesensor

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
)

func TestLoadTokenFilePermissions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "token")
	if err := os.WriteFile(path, []byte("EXAMPLE_SENSOR_TOKEN_0123456789\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	token, err := LoadTokenFile(path)
	if err != nil {
		t.Fatalf("LoadTokenFile(0600) error: %v", err)
	}
	if token != "EXAMPLE_SENSOR_TOKEN_0123456789" {
		t.Fatalf("token = %q", token)
	}

	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadTokenFile(path); err == nil || !strings.Contains(err.Error(), "0600") {
		t.Fatalf("expected permission error for 0644, got %v", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("short\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadTokenFile(path); err == nil {
		t.Fatal("expected short token error")
	}

	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadTokenFile(link); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("expected symlink rejection, got %v", err)
	}
}

func doRequest(t *testing.T, h http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHealthzAndAuth(t *testing.T) {
	s := NewServer("EXAMPLE_SENSOR_TOKEN_0123456789")
	h := s.Handler()

	rec := doRequest(t, h, http.MethodGet, "/healthz", "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok"`) {
		t.Fatalf("healthz: %d %s", rec.Code, rec.Body.String())
	}

	body := Request{IP: "127.0.0.1", Ports: []int{443}}
	for name, token := range map[string]string{"missing": "", "wrong": "wrong-token"} {
		rec = doRequest(t, h, http.MethodPost, "/probe", token, body)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s token status = %d, want 401", name, rec.Code)
		}
	}
}

func TestProtocolProbesRequireExactOwnedTarget(t *testing.T) {
	const token = "EXAMPLE_SENSOR_TOKEN_0123456789"
	s := NewServer(token)
	s.Targets = map[netip.Addr]AllowedNode{
		netip.MustParseAddr("192.0.2.12"): {
			Domain:  "node.example.com",
			Targets: []ProbeTarget{{Protocol: "mieru", Transport: "tcp", Port: 38543}},
		},
	}
	dialed := 0
	s.DialContext = func(_ context.Context, network, addr string) (net.Conn, error) {
		dialed++
		if network != "tcp" || addr != "192.0.2.12:38543" {
			t.Fatalf("unexpected dial: %s %s", network, addr)
		}
		a, b := net.Pipe()
		_ = b.Close()
		return a, nil
	}
	req := Request{IP: "192.0.2.12", Domain: "node.example.com", ContractVersion: 2,
		Targets: []ProbeTarget{{Protocol: "mieru", Transport: "tcp", Port: 38543}}}
	h := s.Handler()
	for _, invalid := range []Request{
		{IP: "192.0.2.13", Domain: req.Domain, ContractVersion: 2, Targets: req.Targets},
		{IP: req.IP, Domain: "other.example.com", ContractVersion: 2, Targets: req.Targets},
		{IP: req.IP, Domain: req.Domain, ContractVersion: 2, Targets: []ProbeTarget{{Protocol: "mieru", Transport: "tcp", Port: 28443}}},
		{IP: req.IP, Domain: req.Domain, ContractVersion: 2, Targets: []ProbeTarget{{Protocol: "hy2", Transport: "tcp", Port: 38543}}},
	} {
		got := doRequest(t, h, http.MethodPost, "/probe", token, invalid)
		if got.Code != 403 {
			t.Fatalf("unexpected status for %+v: %d %s", invalid, got.Code, got.Body.String())
		}
	}
	if dialed != 0 {
		t.Fatal("forbidden request reached the dialer")
	}
	req.Targets = append(req.Targets, req.Targets[0])
	got := doRequest(t, h, http.MethodPost, "/probe", token, req)
	var parsed Response
	if got.Code != 200 || json.Unmarshal(got.Body.Bytes(), &parsed) != nil || len(parsed.Checks) != 1 || dialed != 1 {
		t.Fatalf("allowlisted request: %d %s, dials=%d", got.Code, got.Body.String(), dialed)
	}
	if c := parsed.Checks[0]; c.Target != "192.0.2.12:38543" || c.Protocol != "mieru" || c.Outcome != "ok" {
		t.Fatalf("unexpected check: %+v", c)
	}
}

func TestQUICProbeRecognizesInitialOnLoopback(t *testing.T) {
	tlsServer := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	certificates := tlsServer.TLS.Certificates
	tlsServer.Close()
	listener, err := quic.ListenAddr("127.0.0.1:0", &tls.Config{
		Certificates: certificates, NextProtos: []string{"h3"}, MinVersion: tls.VersionTLS13,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	got, err := probeQUIC(ctx, listener.Addr().String(), "example.com")
	if err != nil || got != "quic_initial" {
		t.Fatalf("QUIC observation = %q, %v", got, err)
	}
}

func TestProbeTCPChecks(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	openPort := ln.Addr().(*net.TCPAddr).Port

	closedLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedPort := closedLn.Addr().(*net.TCPAddr).Port
	_ = closedLn.Close()

	s := NewServer("EXAMPLE_SENSOR_TOKEN_0123456789")
	s.AllowedPorts = map[int]bool{openPort: true, closedPort: true}
	h := s.Handler()
	rec := doRequest(t, h, http.MethodPost, "/probe", s.Token, Request{
		NodeID: "n1", Slug: "alpha", IP: "127.0.0.1", Domain: "alpha.example.invalid",
		Protocols: []string{"mieru", "hy2"}, Ports: []int{openPort, closedPort, openPort}, TimeoutMS: 500,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("probe: %d %s", rec.Code, rec.Body.String())
	}
	var resp Response
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Checks) != 2 {
		t.Fatalf("checks = %+v, want 2 deduped", resp.Checks)
	}
	okCheck := resp.Checks[0]
	if okCheck.Layer != "tcp" || okCheck.Target != fmt.Sprintf("127.0.0.1:%d", openPort) || okCheck.Outcome != "ok" {
		t.Fatalf("open port check = %+v", okCheck)
	}
	if okCheck.CheckedAt.IsZero() || okCheck.LatencyMS < 0 {
		t.Fatalf("open port check metadata = %+v", okCheck)
	}
	refused := resp.Checks[1]
	if refused.Outcome != "refused" {
		t.Fatalf("closed port outcome = %q, check=%+v", refused.Outcome, refused)
	}
}

func TestProbeTimeoutAndClamp(t *testing.T) {
	s := NewServer("EXAMPLE_SENSOR_TOKEN_0123456789")
	if got := s.timeoutFor(999999); got != time.Duration(MaxTimeoutMS)*time.Millisecond {
		t.Fatalf("timeoutFor huge = %v, want max", got)
	}
	if got := s.timeoutFor(0); got != time.Duration(DefaultTimeoutMS)*time.Millisecond {
		t.Fatalf("timeoutFor zero = %v, want default", got)
	}

	var deadlineRemaining time.Duration
	s.AllowedPorts = map[int]bool{443: true}
	s.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if network != "tcp" {
			t.Errorf("network = %q, want tcp", network)
		}
		if dl, ok := ctx.Deadline(); ok {
			deadlineRemaining = time.Until(dl)
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	h := s.Handler()
	rec := doRequest(t, h, http.MethodPost, "/probe", s.Token, Request{
		IP: "192.0.2.10", Ports: []int{443}, Protocols: []string{"vless"}, TimeoutMS: 1,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("probe: %d %s", rec.Code, rec.Body.String())
	}
	var resp Response
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Checks) != 1 || resp.Checks[0].Outcome != "timeout" || resp.Checks[0].Protocol != "vless" {
		t.Fatalf("timeout check = %+v", resp.Checks)
	}
	if deadlineRemaining <= 0 || deadlineRemaining > 500*time.Millisecond {
		t.Fatalf("request deadline remaining = %v, want small timeout", deadlineRemaining)
	}
}

func TestProbeValidation(t *testing.T) {
	s := NewServer("EXAMPLE_SENSOR_TOKEN_0123456789")
	h := s.Handler()
	cases := []struct {
		name string
		body any
		want int
	}{
		{name: "missing ports", body: Request{IP: "192.0.2.10"}, want: http.StatusBadRequest},
		{name: "port not allowed", body: Request{IP: "192.0.2.10", Ports: []int{22}}, want: http.StatusBadRequest},
		{name: "invalid port range", body: Request{IP: "192.0.2.10", Ports: []int{70000}}, want: http.StatusBadRequest},
		{name: "invalid ip", body: Request{IP: "not-an-ip", Ports: []int{443}}, want: http.StatusBadRequest},
		{name: "unknown field", body: map[string]any{"ip": "192.0.2.10", "ports": []int{443}, "shell": "id"}, want: http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := doRequest(t, h, http.MethodPost, "/probe", s.Token, tc.body)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}

func TestProtocolForPort(t *testing.T) {
	if got := ProtocolForPort(28443, []string{"mieru"}); got != "mieru" {
		t.Fatalf("mieru mapping = %q", got)
	}
	if got := ProtocolForPort(443, []string{"mieru", "hy2", "awg"}); got != "" {
		t.Fatalf("unknown mapping = %q, want empty", got)
	}
	if got := ProtocolForPort(443, []string{"vless"}); got != "vless" {
		t.Fatalf("single protocol mapping = %q, want vless", got)
	}
	if got := ProtocolForPort(28443, []string{"", "mieru"}); got != "mieru" {
		t.Fatalf("blank protocol mapping = %q, want mieru", got)
	}
	if got := ProtocolForPort(8443, []string{"hy2", "hysteria2"}); got != "" {
		t.Fatalf("ambiguous alias mapping = %q, want empty", got)
	}
}

func TestClassifyDialError(t *testing.T) {
	if got := classifyDialError(nil); got != "ok" {
		t.Fatalf("nil = %q", got)
	}
	if got := classifyDialError(context.DeadlineExceeded); got != "timeout" {
		t.Fatalf("deadline = %q", got)
	}
	if got := classifyDialError(errors.New("dial tcp: connection refused")); got != "refused" {
		t.Fatalf("refused = %q", got)
	}
}
