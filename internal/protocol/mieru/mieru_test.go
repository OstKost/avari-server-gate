package mieru

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"avari-server-gate/internal/platform/sys"
)

type mitaTestCall struct {
	name string
	args []string
}

func TestSystemMitaControllerCommands(t *testing.T) {
	var calls []mitaTestCall
	var fail map[string]error
	var outputs map[string]string
	runner := sys.RunnerFunc(func(_ context.Context, _ string, name string, args ...string) (string, error) {
		key := name + " " + strings.Join(args, " ")
		calls = append(calls, mitaTestCall{name: name, args: append([]string{}, args...)})
		if err := fail[key]; err != nil {
			return outputs[key], err
		}
		return outputs[key], nil
	})
	ctrl := &SystemMitaController{
		MitaPath:      "/usr/bin/mita",
		SystemctlPath: "/bin/systemctl",
		Runner:        runner,
	}

	outputs = map[string]string{
		"/usr/bin/mita version":         "mita version 3.38.0\nextra line",
		"/usr/bin/mita status":          "Status: RUNNING",
		"/bin/systemctl is-active mita": "active",
	}
	if !ctrl.IsInstalled() {
		t.Fatal("IsInstalled = false with successful version command")
	}
	version, err := ctrl.GetVersion()
	if err != nil || version != "mita version 3.38.0" {
		t.Fatalf("GetVersion = %q, %v", version, err)
	}
	if !ctrl.IsSystemdActive() {
		t.Fatal("IsSystemdActive = false with active output")
	}
	daemon, proxy, err := ctrl.GetMitaStatus()
	if err != nil || !daemon || !proxy {
		t.Fatalf("GetMitaStatus RUNNING = %v, %v, %v", daemon, proxy, err)
	}

	outputs["/usr/bin/mita status"] = "Status: STOPPED"
	daemon, proxy, err = ctrl.GetMitaStatus()
	if err != nil || !daemon || proxy {
		t.Fatalf("GetMitaStatus stopped proxy = %v, %v, %v", daemon, proxy, err)
	}

	fail = map[string]error{
		"/usr/bin/mita status": errors.New("connection refused"),
	}
	daemon, proxy, err = ctrl.GetMitaStatus()
	if err != nil || daemon || proxy {
		t.Fatalf("GetMitaStatus refused = %v, %v, %v", daemon, proxy, err)
	}
	fail["/usr/bin/mita status"] = errors.New("proxy is not running")
	daemon, proxy, err = ctrl.GetMitaStatus()
	if err != nil || !daemon || proxy {
		t.Fatalf("GetMitaStatus proxy stopped = %v, %v, %v", daemon, proxy, err)
	}
	fail["/usr/bin/mita status"] = errors.New("daemon failure")
	if _, _, err := ctrl.GetMitaStatus(); err == nil {
		t.Fatal("GetMitaStatus ignored generic error")
	}

	fail = map[string]error{}
	for _, call := range []func() error{
		func() error { return ctrl.ReplaceConfig("/tmp/server.json") },
		ctrl.Start,
		ctrl.Stop,
		ctrl.Reload,
		ctrl.StartSystemd,
		ctrl.StopSystemd,
	} {
		if err := call(); err != nil {
			t.Fatalf("command failed: %v", err)
		}
	}
	if err := ctrl.Restart(); err != nil {
		t.Fatalf("Restart active: %v", err)
	}
	fail["/bin/systemctl is-active mita"] = errors.New("inactive")
	if err := ctrl.Restart(); err != nil {
		t.Fatalf("Restart inactive: %v", err)
	}
	if len(calls) == 0 {
		t.Fatal("no commands recorded")
	}

	noSystemd := &SystemMitaController{MitaPath: "/usr/bin/mita", Runner: runner}
	if noSystemd.IsSystemdActive() {
		t.Fatal("empty systemctl path reported active")
	}
	if err := noSystemd.StartSystemd(); err == nil {
		t.Fatal("StartSystemd without systemctl accepted")
	}
	if err := noSystemd.StopSystemd(); err == nil {
		t.Fatal("StopSystemd without systemctl accepted")
	}
	if NewSystemMitaController() == nil {
		t.Fatal("NewSystemMitaController returned nil")
	}
}

func TestSystemMitaControllerInstalledAbsent(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	ctrl := &SystemMitaController{
		MitaPath: "/missing/mita",
		Runner: sys.RunnerFunc(func(context.Context, string, string, ...string) (string, error) {
			return "", errors.New("not found")
		}),
	}
	if ctrl.IsInstalled() {
		t.Fatal("IsInstalled = true without binary or runner success")
	}
}

func TestMieruInstallerVerificationAndPreflight(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mita.deb")
	content := []byte("synthetic package bytes")
	if err := os.WriteFile(path, content, 0600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(content)
	match, actual, err := VerifyFileSHA256(path, strings.ToUpper(hex.EncodeToString(sum[:])))
	if err != nil || !match || actual != hex.EncodeToString(sum[:]) {
		t.Fatalf("VerifyFileSHA256 = %v, %q, %v", match, actual, err)
	}
	match, _, err = VerifyFileSHA256(path, strings.Repeat("0", 64))
	if err != nil || match {
		t.Fatalf("VerifyFileSHA256 mismatch = %v, %v", match, err)
	}
	if _, _, err := VerifyFileSHA256(filepath.Join(dir, "missing.deb"), strings.Repeat("0", 64)); err == nil {
		t.Fatal("VerifyFileSHA256 accepted missing file")
	}

	ctrl := &fakeMitaController{}
	installer := NewInstallerService(ctrl)
	preflight, err := installer.PreflightCheck()
	if err != nil || preflight["os"] != runtime.GOOS || preflight["arch"] != runtime.GOARCH {
		t.Fatalf("PreflightCheck = %+v, %v", preflight, err)
	}
	if _, err := installer.InstallDeb(path); err == nil {
		t.Fatal("InstallDeb unexpectedly accepted a package with a mismatched checksum")
	}
}

type fakeMitaController struct{}

func (fakeMitaController) IsInstalled() bool           { return false }
func (fakeMitaController) GetVersion() (string, error) { return "", nil }
func (fakeMitaController) IsSystemdActive() bool       { return false }
func (fakeMitaController) GetMitaStatus() (bool, bool, error) {
	return false, false, nil
}
func (fakeMitaController) ReplaceConfig(string) error { return nil }
func (fakeMitaController) Start() error               { return nil }
func (fakeMitaController) Stop() error                { return nil }
func (fakeMitaController) Reload() error              { return nil }
func (fakeMitaController) Restart() error             { return nil }
func (fakeMitaController) StartSystemd() error        { return nil }
func (fakeMitaController) StopSystemd() error         { return nil }
