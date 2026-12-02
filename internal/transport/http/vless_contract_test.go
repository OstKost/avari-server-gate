package http

import (
	"avari-server-gate/internal/service"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestVlessClientHTTPContract(t *testing.T) {
	srv, client, token := setupTestServer(t)
	dir := t.TempDir()
	xray := filepath.Join(dir, "xray")
	systemctl := filepath.Join(dir, "systemctl")
	for _, path := range []string{xray, systemctl} {
		if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	ctrl := &service.SystemVlessController{BinaryPath: xray, ConfigPath: filepath.Join(dir, "config.json"), ServiceName: "xray"}
	if err := ctrl.SaveConfig(&service.VlessConfig{Port: 443}); err != nil {
		t.Fatal(err)
	}
	srv.adminSvc.SetVlessController(ctrl)
	call := func(method, path, body, auth string) (int, []byte) {
		req, _ := http.NewRequest(method, client.BaseURL+path, strings.NewReader(body))
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, data
	}
	status, _ := call("GET", "/vless/clients", "", "")
	if status != 401 {
		t.Fatalf("unauthenticated: %d", status)
	}
	status, first := call("POST", "/vless/clients", `{"name":"alice"}`, token)
	if status != 201 || bytes.Contains(first, []byte("private_key")) {
		t.Fatalf("unexpected create status %d", status)
	}
	var p service.VlessClient
	if json.Unmarshal(first, &p) != nil || p.UUID == "" || p.PublicKey == "" {
		t.Fatal("profile incomplete")
	}
	status, again := call("GET", "/vless/clients/alice", "", token)
	if status != 200 || !bytes.Equal(bytes.TrimSpace(first), bytes.TrimSpace(again)) {
		t.Fatal("profile changed")
	}
	status, _ = call("DELETE", "/vless/clients/alice", "", token)
	if status != 204 {
		t.Fatalf("delete: %d", status)
	}
	status, _ = call("DELETE", "/vless/clients/alice", "", token)
	if status != 404 {
		t.Fatalf("missing delete: %d", status)
	}
}

func TestCapabilitiesRequireAuth(t *testing.T) {
	_, client, token := setupTestServer(t)
	req, _ := http.NewRequest("GET", client.BaseURL+"/capabilities", nil)
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 401 {
		t.Fatalf("unauthenticated status %d", response.StatusCode)
	}
	req, _ = http.NewRequest("GET", client.BaseURL+"/capabilities", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	response, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var v map[string]int
	if response.StatusCode != 200 || json.NewDecoder(response.Body).Decode(&v) != nil || v["hysteria_http_auth"] != 1 || v["vless_clients"] != 1 {
		t.Fatalf("unexpected capabilities: %v", v)
	}
}

func TestCreateEmptyVlessConfigHTTP(t *testing.T) {
	srv, client, token := setupTestServer(t)
	dir := t.TempDir()
	xray := filepath.Join(dir, "xray")
	systemctl := filepath.Join(dir, "systemctl")
	for _, path := range []string{xray, systemctl} {
		if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	ctrl := &service.SystemVlessController{BinaryPath: xray, ConfigPath: filepath.Join(dir, "config.json"), ServiceName: "xray"}
	srv.adminSvc.SetVlessController(ctrl)
	req, _ := http.NewRequest("PUT", client.BaseURL+"/vless/config", strings.NewReader(`{"port":24443,"sni":"www.example.test","empty_clients":true}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatalf("create status %d", response.StatusCode)
	}
	names, err := ctrl.ListVlessClients()
	if err != nil || len(names) != 0 {
		t.Fatalf("unexpected initial clients: %v, %v", names, err)
	}
}

func TestVlessMigrationDisabledAndAuthenticated(t *testing.T) {
	_, client, token := setupTestServer(t)
	call := func(path, body, auth string) int {
		req, _ := http.NewRequest("POST", client.BaseURL+path, strings.NewReader(body))
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		response, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		return response.StatusCode
	}
	if code := call("/vless/migrations/prepare", `{"source":"avari-keys-legacy"}`, ""); code != 401 {
		t.Fatalf("prepare without token: %d", code)
	}
	if code := call("/vless/migrations/prepare", `{"source":"/tmp/other.json"}`, token); code != 400 {
		t.Fatalf("unsupported source: %d", code)
	}
	if code := call("/vless/migrations/commit", `{"plan_id":"example"}`, token); code != 503 {
		t.Fatalf("commit should be disabled: %d", code)
	}
}

func TestDisabledMigrationCommitHasNoSideEffectsAcrossConcurrentCallsAndRestart(t *testing.T) {
	srv, client, token := setupTestServer(t)
	dir := t.TempDir()
	xray := filepath.Join(dir, "xray")
	systemctl := filepath.Join(dir, "systemctl")
	logPath := filepath.Join(dir, "calls")
	config := filepath.Join(dir, "gate.json")
	if err := os.WriteFile(xray, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(systemctl, []byte("#!/bin/sh\necho called >> \"$SYSTEMCTL_LOG\"\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("SYSTEMCTL_LOG", logPath)
	ctrl := &service.SystemVlessController{BinaryPath: xray, ConfigPath: config, ServiceName: "xray"}
	if err := ctrl.SaveConfig(&service.VlessConfig{Port: 24443, EmptyClients: true}); err != nil {
		t.Fatal(err)
	}
	srv.adminSvc.SetVlessController(ctrl)
	before, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	call := func(base string) {
		req, _ := http.NewRequest("POST", base+"/vless/migrations/commit", strings.NewReader(`{"plan_id":"stale"}`))
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Error(err)
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != 503 {
			t.Errorf("unexpected status %d", resp.StatusCode)
		}
	}
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); call(client.BaseURL) }()
	}
	wg.Wait()
	restarted := NewServer(ServerConfig{Addr: "127.0.0.1:0", TokenValue: token}, srv.adminSvc)
	server := httptest.NewServer(restarted.loggingAndLimitMiddleware(restarted.authMiddleware(restarted.mux)))
	defer server.Close()
	call(server.URL + "/v1")
	after, err := os.ReadFile(config)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("disabled commit changed configuration")
	}
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Fatal("disabled commit invoked systemctl")
	}
}
