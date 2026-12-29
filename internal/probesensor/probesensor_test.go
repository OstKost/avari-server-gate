package probesensor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
