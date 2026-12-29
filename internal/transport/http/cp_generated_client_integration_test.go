package http

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestCPGeneratedClientAgainstRealGateHTTP(t *testing.T) {
	_, baseURL, token, _, _ := setupCredentialHTTPServer(t)
	parsed, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("parse Gate test URL: %v", err)
	}
	ip := net.ParseIP(parsed.Hostname())
	if ip == nil || !ip.IsLoopback() || parsed.Port() == "" {
		t.Fatalf("Gate test URL is not an ephemeral loopback address: host=%q port=%q", parsed.Hostname(), parsed.Port())
	}
	if token == "" {
		t.Fatal("Gate test bearer token is empty")
	}

	goBin, err := exec.LookPath("go")
	if err != nil {
		goBin = filepath.Join(runtime.GOROOT(), "bin", "go")
	}
	root := contractRepoRoot(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, goBin,
		"test", "-count=1", "-timeout=60s",
		"-tags", "gate_contract_integration",
		"-run", "^TestCPGeneratedClientAgainstRealGate$",
		"./internal/gate/generated",
	)
	cmd.Dir = filepath.Join(root, "control-plane")
	cmd.Env = append(cleanGateContractEnv(os.Environ()),
		"AVARI_GATE_HTTP_URL="+baseURL,
		"AVARI_GATE_HTTP_TOKEN="+token,
	)
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	if err := cmd.Run(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			t.Fatalf("CP generated client contract subprocess timed out: %s", strings.TrimSpace(output.String()))
		}
		t.Fatalf("CP generated client contract subprocess failed: %v\n%s", err, strings.TrimSpace(output.String()))
	}
	if strings.Contains(output.String(), token) {
		t.Fatal("CP generated client contract subprocess leaked bearer token in output")
	}
}

func TestCleanGateContractEnv(t *testing.T) {
	env := cleanGateContractEnv([]string{
		"PATH=/bin",
		"AVARI_GATE_HTTP_URL=http://old.invalid/v1",
		"AVARI_GATE_HTTP_TOKEN=old-token",
		"KEEP=value",
	})
	if strings.Contains(strings.Join(env, "\n"), "old.invalid") || strings.Contains(strings.Join(env, "\n"), "old-token") {
		t.Fatalf("stale Gate contract env was kept: %v", env)
	}
	if !strings.Contains(strings.Join(env, "\n"), "KEEP=value") || !strings.Contains(strings.Join(env, "\n"), "PATH=/bin") {
		t.Fatalf("unrelated env was dropped: %v", env)
	}
}

func contractRepoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate integration test source")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
	if _, err := os.Stat(filepath.Join(root, "control-plane", "go.mod")); err != nil {
		t.Fatalf("locate repository root: %v", err)
	}
	return root
}

func cleanGateContractEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		if name == "AVARI_GATE_HTTP_URL" || name == "AVARI_GATE_HTTP_TOKEN" {
			continue
		}
		out = append(out, entry)
	}
	return out
}
