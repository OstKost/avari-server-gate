package hysteria

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type hysteriaTestRunner struct {
	outputs map[string]string
	calls   []string
}

func (r *hysteriaTestRunner) Run(_ context.Context, _ string, name string, args ...string) (string, error) {
	key := name + " " + strings.Join(args, " ")
	r.calls = append(r.calls, key)
	if out, ok := r.outputs[key]; ok {
		return out, nil
	}
	if name == "systemctl" {
		return "", nil
	}
	return "", fmt.Errorf("unexpected command %s", key)
}

func TestHysteriaControllerStatusConfigAndService(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "hysteria")
	cert := filepath.Join(dir, "server.crt")
	key := filepath.Join(dir, "server.key")
	configPath := filepath.Join(dir, "config.yaml")
	for _, path := range []string{binary, cert, key} {
		if err := os.WriteFile(path, []byte("test"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	runner := &hysteriaTestRunner{outputs: map[string]string{
		binary + " version":                   "Version: v2.5.0\nbuild: test",
		"systemctl is-active hysteria-server": "active",
	}}
	ctrl := &SystemHysteriaController{
		BinaryPath:  binary,
		ConfigPath:  configPath,
		ServicePath: filepath.Join(dir, "hysteria-server.service"),
		Runner:      runner,
	}
	if err := ctrl.SaveConfig(&HysteriaConfig{
		Port: 8443, Password: "secret", MasqueradeURL: "https://bing.com",
		CertPath: cert, KeyPath: key,
	}); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	status, err := ctrl.GetStatus()
	if err != nil || !status.Installed || !status.SystemdActive || !status.Configured || !status.HasCert {
		t.Fatalf("GetStatus = %+v, %v", status, err)
	}
	if status.Version != "Version: v2.5.0" || status.Port != 8443 || status.MasqueradeURL != "https://bing.com" {
		t.Fatalf("unexpected status = %+v", status)
	}
	if err := ctrl.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := ctrl.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if err := ctrl.Restart(); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	exported, err := ctrl.ExportClient("203.0.113.1")
	if err != nil || exported.Port != 8443 || exported.ServerIP != "203.0.113.1" || !strings.Contains(exported.URI, "hysteria2://secret@") {
		t.Fatalf("ExportClient = %+v, %v", exported, err)
	}
	def, err := ctrl.ExportClient("")
	if err != nil || def.ServerIP != "127.0.0.1" {
		t.Fatalf("ExportClient default = %+v, %v", def, err)
	}
}

func TestHysteriaInstallExistingAndHTTPAuthExportRejected(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "hysteria")
	cert := filepath.Join(dir, "server.crt")
	key := filepath.Join(dir, "server.key")
	configPath := filepath.Join(dir, "config.yaml")
	for _, path := range []string{binary, cert, key} {
		if err := os.WriteFile(path, []byte("test"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	runner := &hysteriaTestRunner{outputs: map[string]string{
		binary + " version": "Version: v2.5.0",
	}}
	ctrl := &SystemHysteriaController{
		BinaryPath:  binary,
		ConfigPath:  configPath,
		ServicePath: filepath.Join(dir, "hysteria-server.service"),
		Runner:      runner,
	}
	version, err := ctrl.Install("")
	if err != nil || version != "Version: v2.5.0" {
		t.Fatalf("Install existing = %q, %v", version, err)
	}
	if err := ctrl.SaveConfig(&HysteriaConfig{
		Port: 8443, AuthType: "http", AuthURL: SlaveHysteriaAuthURL,
		CertPath: cert, KeyPath: key,
	}); err != nil {
		t.Fatalf("SaveConfig HTTP auth: %v", err)
	}
	if _, err := ctrl.ExportClient("203.0.113.1"); err == nil {
		t.Fatal("HTTP auth config exported a static client")
	}
}

func TestHysteriaGenerateSelfSignedCertificateForIP(t *testing.T) {
	dir := t.TempDir()
	certPath := filepath.Join(dir, "nested", "cert.pem")
	keyPath := filepath.Join(dir, "nested", "key.pem")
	if err := GenerateSelfSignedCert(certPath, keyPath, "127.0.0.1"); err != nil {
		t.Fatalf("GenerateSelfSignedCert: %v", err)
	}
	for _, path := range []string{certPath, keyPath} {
		info, err := os.Stat(path)
		if err != nil || info.Size() == 0 {
			t.Fatalf("certificate artifact %s = %v, %v", path, info, err)
		}
	}
}
