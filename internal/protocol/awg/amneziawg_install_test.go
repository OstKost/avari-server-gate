package awg

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAWGInstallerCopiesSyncedAndVerified(t *testing.T) {
	packaged, err := os.ReadFile(filepath.Join("..", "..", "..", "packaging", "scripts", "install_amneziawg.sh"))
	if err != nil {
		t.Fatalf("read packaged installer: %v", err)
	}
	if !bytes.Equal(amneziaWGInstaller, packaged) {
		t.Fatal("embedded and packaged AmneziaWG installers differ")
	}
	sum := fmt.Sprintf("%x", sha256.Sum256(amneziaWGInstaller))
	if sum != amneziaWGInstallerSHA256 {
		t.Fatalf("embedded installer SHA-256 = %s, want %s", sum, amneziaWGInstallerSHA256)
	}
	for _, marker := range []string{"--skip-system-upgrade", "AVARI_SKIP_SYSTEM_UPGRADE", "AVARI_NO_AUTO_REBOOT"} {
		if !bytes.Contains(amneziaWGInstaller, []byte(marker)) {
			t.Errorf("installer is missing %s handling", marker)
		}
	}
}

func TestAWGInstallerArgsAndEnvironment(t *testing.T) {
	args := amneziaWGInstallerArgs("/tmp/install.sh", 51820, "3.1")
	joined := strings.Join(args, " ")
	for _, want := range []string{"--yes", "--no-tweaks", "--skip-system-upgrade", "--port=51820", "--protocol=3.1", "--route-all"} {
		if !strings.Contains(joined, want) {
			t.Errorf("installer args %q missing %q", joined, want)
		}
	}
	env := amneziaWGInstallerEnv([]string{
		"PATH=/usr/bin",
		"AVARI_NO_AUTO_REBOOT=0",
		"AVARI_SKIP_SYSTEM_UPGRADE=0",
		"AVARI_NO_AUTO_REBOOT=1",
	})
	counts := map[string]int{}
	for _, item := range env {
		switch item {
		case "AVARI_NO_AUTO_REBOOT=1", "AVARI_SKIP_SYSTEM_UPGRADE=1":
			counts[item]++
		case "AVARI_NO_AUTO_REBOOT=0", "AVARI_SKIP_SYSTEM_UPGRADE=0":
			t.Errorf("unsafe inherited installer environment survived: %q", item)
		}
	}
	for _, item := range []string{"AVARI_NO_AUTO_REBOOT=1", "AVARI_SKIP_SYSTEM_UPGRADE=1"} {
		if counts[item] != 1 {
			t.Errorf("installer environment has %d copies of %s, want 1", counts[item], item)
		}
	}
}

func TestRunInstallerProcessExitCodes(t *testing.T) {
	if err := runInstallerProcess(context.Background(), "sh", []string{"-c", "exit 75"}, nil); !errors.Is(err, errAWGInstallerRebootRequired) {
		t.Fatalf("exit 75 error = %v, want reboot-required sentinel", err)
	}
	if err := runInstallerProcess(context.Background(), "sh", []string{"-c", "exit 9"}, nil); !errors.Is(err, ErrAWGInstallFailed) {
		t.Fatalf("exit 9 error = %v, want ErrAWGInstallFailed", err)
	}
	if err := runInstallerProcess(context.Background(), "sh", []string{"-c", "exit 0"}, nil); err != nil {
		t.Fatalf("exit 0 error = %v", err)
	}
}

func awgInstallFixture(t *testing.T) *SystemAmneziaWGController {
	t.Helper()
	root := t.TempDir()
	awgDir := filepath.Join(root, "awg")
	if err := os.MkdirAll(awgDir, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(path, content string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(awgDir, "awgsetup_cfg.init"), "export AWG_PROTOCOL='3.1'\n", 0600)
	serverConfig := filepath.Join(root, "awg0.conf")
	write(serverConfig, "[Interface]\nListenPort = 51820\n", 0600)
	manage := filepath.Join(root, "manage_amneziawg.sh")
	write(manage, "#!/bin/sh\nexit 0\n", 0700)

	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(bin, "systemctl"), "#!/bin/sh\nif [ \"$1\" = is-active ]; then echo active; exit 0; fi\nexit 0\n", 0700)
	write(filepath.Join(bin, "ip"), "#!/bin/sh\nexit 0\n", 0700)
	write(filepath.Join(bin, "awg"), "#!/bin/sh\nif [ \"$1 $2 $3\" = \"show awg0 listen-port\" ]; then echo 51820; exit 0; fi\nexit 0\n", 0700)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	return &SystemAmneziaWGController{
		AwgDir:           awgDir,
		ServerConfigPath: serverConfig,
		ManageScriptPath: manage,
		InstallStatePath: filepath.Join(root, "state", "awg-install-state.json"),
	}
}

func cloneAWGInstallController(c *SystemAmneziaWGController) *SystemAmneziaWGController {
	return &SystemAmneziaWGController{
		AwgDir:           c.AwgDir,
		ServerConfigPath: c.ServerConfigPath,
		ManageScriptPath: c.ManageScriptPath,
		InstallStatePath: c.InstallStatePath,
	}
}

func TestAWGInstallPauseResumeAndRestart(t *testing.T) {
	ctrl := awgInstallFixture(t)
	attempts := 0
	verified := 0
	ctrl.installRunner = func(ctx context.Context, _ int, _ string) error {
		attempts++
		if attempts == 1 {
			return runInstallerProcess(ctx, "sh", []string{"-c", "exit 75"}, nil)
		}
		return nil
	}
	ctrl.verifyInstall = func(context.Context, int, string) error {
		verified++
		return nil
	}

	paused, err := ctrl.Install(51820, "3.1")
	if err != nil {
		t.Fatalf("paused install returned error: %v", err)
	}
	if paused == nil || paused.Success || paused.Phase != AWGInstallPhasePausedRebootRequired ||
		!paused.RebootRequired || !paused.ResumeAvailable || paused.NextAction == "" {
		t.Fatalf("unexpected paused result: %+v", paused)
	}
	if verified != 0 {
		t.Fatal("verification ran while installation was paused")
	}

	statePath := ctrl.installStatePath()
	info, err := os.Stat(statePath)
	if err != nil {
		t.Fatalf("stat install state: %v", err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("install state mode = %o, want 0600", info.Mode().Perm())
	}
	raw, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "PrivateKey") || strings.Contains(string(raw), "secret") {
		t.Fatalf("install state leaked sensitive content: %s", raw)
	}
	var persisted awgInstallState
	if err := json.Unmarshal(raw, &persisted); err != nil {
		t.Fatal(err)
	}
	if persisted.Phase != AWGInstallPhasePausedRebootRequired || persisted.Port != 51820 || persisted.Protocol != "3.1" {
		t.Fatalf("unexpected persisted state: %+v", persisted)
	}

	status, err := ctrl.GetStatus()
	if err != nil {
		t.Fatalf("GetStatus paused: %v", err)
	}
	if status.InstallPhase != AWGInstallPhasePausedRebootRequired || !status.RebootRequired || !status.ResumeAvailable || status.NextAction == "" {
		t.Fatalf("unexpected paused status: %+v", status)
	}

	// Simulate a Gate restart: a fresh controller reads the persisted pause,
	// and a repeated install resumes and reaches installed only after verify.
	restarted := cloneAWGInstallController(ctrl)
	restartedStatus, err := restarted.GetStatus()
	if err != nil {
		t.Fatalf("GetStatus after restart: %v", err)
	}
	if restartedStatus.InstallPhase != AWGInstallPhasePausedRebootRequired || !restartedStatus.RebootRequired {
		t.Fatalf("pause did not survive restart: %+v", restartedStatus)
	}
	restartedAttempts := 0
	restarted.installRunner = func(context.Context, int, string) error {
		restartedAttempts++
		return nil
	}
	restarted.verifyInstall = func(context.Context, int, string) error {
		verified++
		return nil
	}
	installed, err := restarted.Install(51820, "3.1")
	if err != nil {
		t.Fatalf("resumed install: %v", err)
	}
	if installed == nil || !installed.Success || installed.Phase != AWGInstallPhaseInstalled ||
		installed.RebootRequired || installed.ResumeAvailable {
		t.Fatalf("unexpected resumed result: %+v", installed)
	}
	if restartedAttempts != 1 || verified != 1 {
		t.Fatalf("resume attempts=%d verified=%d, want 1 and 1", restartedAttempts, verified)
	}

	after := cloneAWGInstallController(restarted)
	afterStatus, err := after.GetStatus()
	if err != nil {
		t.Fatal(err)
	}
	if afterStatus.InstallPhase != AWGInstallPhaseInstalled || afterStatus.RebootRequired || afterStatus.ResumeAvailable {
		t.Fatalf("installed state did not survive restart: %+v", afterStatus)
	}
}

func TestAWGInstallRejectsParallelCalls(t *testing.T) {
	ctrl := awgInstallFixture(t)
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	ctrl.installRunner = func(ctx context.Context, _ int, _ string) error {
		calls.Add(1)
		close(started)
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	ctrl.verifyInstall = func(context.Context, int, string) error { return nil }

	type outcome struct {
		result *AmneziaWGInstallResult
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		result, err := ctrl.Install(51820, "3.1")
		done <- outcome{result, err}
	}()
	<-started

	conflict, err := ctrl.Install(51820, "3.1")
	if !errors.Is(err, ErrAWGInstallInProgress) {
		t.Fatalf("second install error = %v, want ErrAWGInstallInProgress", err)
	}
	if conflict == nil || conflict.Phase != AWGInstallPhaseInstalling {
		t.Fatalf("unexpected conflict result: %+v", conflict)
	}

	other := cloneAWGInstallController(ctrl)
	other.installRunner = func(context.Context, int, string) error {
		t.Fatal("parallel installer started on another controller instance")
		return nil
	}
	// Use a matching verifier so only the lock guard prevents execution.
	other.verifyInstall = func(context.Context, int, string) error { return nil }
	if _, err := other.Install(51820, "3.1"); !errors.Is(err, ErrAWGInstallInProgress) {
		t.Fatalf("cross-instance install error = %v, want ErrAWGInstallInProgress", err)
	}

	status, err := ctrl.GetStatus()
	if err != nil {
		t.Fatal(err)
	}
	if status.InstallPhase != AWGInstallPhaseInstalling || status.NextAction == "" {
		t.Fatalf("status during install = %+v", status)
	}

	close(release)
	got := <-done
	if got.err != nil || got.result == nil || !got.result.Success || got.result.Phase != AWGInstallPhaseInstalled {
		t.Fatalf("first install result=%+v err=%v", got.result, got.err)
	}
	if calls.Load() != 1 {
		t.Fatalf("installer ran %d times, want 1", calls.Load())
	}
}

func TestAWGInstallFailureTimeoutAndVerification(t *testing.T) {
	t.Run("installer failure", func(t *testing.T) {
		ctrl := awgInstallFixture(t)
		verified := false
		ctrl.installRunner = func(context.Context, int, string) error {
			return errors.New("raw-secret-token-must-not-leak")
		}
		ctrl.verifyInstall = func(context.Context, int, string) error {
			verified = true
			return nil
		}
		result, err := ctrl.Install(51820, "3.1")
		if !errors.Is(err, ErrAWGInstallFailed) {
			t.Fatalf("error = %v, want ErrAWGInstallFailed", err)
		}
		if result == nil || result.Success || result.Phase != AWGInstallPhaseFailed || !result.ResumeAvailable {
			t.Fatalf("unexpected failure result: %+v", result)
		}
		if strings.Contains(result.Message, "raw-secret-token") || strings.Contains(err.Error(), "raw-secret-token") {
			t.Fatalf("failure leaked raw installer text: result=%q err=%v", result.Message, err)
		}
		if verified {
			t.Fatal("verification ran after installer failure")
		}
		state, readErr := ctrl.readInstallState()
		if readErr != nil || state.Phase != AWGInstallPhaseFailed || state.Reason != "installer_failed" {
			t.Fatalf("persisted state=%+v err=%v", state, readErr)
		}
	})

	t.Run("timeout", func(t *testing.T) {
		ctrl := awgInstallFixture(t)
		ctrl.InstallTimeout = 20 * time.Millisecond
		ctrl.installRunner = func(ctx context.Context, _ int, _ string) error {
			<-ctx.Done()
			return ctx.Err()
		}
		ctrl.verifyInstall = func(context.Context, int, string) error { return nil }
		result, err := ctrl.Install(51820, "3.1")
		if !errors.Is(err, ErrAWGInstallTimeout) {
			t.Fatalf("error = %v, want ErrAWGInstallTimeout", err)
		}
		if result == nil || result.Success || result.Phase != AWGInstallPhaseFailed || !result.ResumeAvailable {
			t.Fatalf("unexpected timeout result: %+v", result)
		}
		state, readErr := ctrl.readInstallState()
		if readErr != nil || state.Phase != AWGInstallPhaseFailed || state.Reason != "timeout" {
			t.Fatalf("persisted state=%+v err=%v", state, readErr)
		}
	})

	t.Run("verification failure", func(t *testing.T) {
		ctrl := awgInstallFixture(t)
		ctrl.installRunner = func(context.Context, int, string) error { return nil }
		ctrl.verifyInstall = func(context.Context, int, string) error {
			return errors.New("AWG port mismatch")
		}
		result, err := ctrl.Install(51820, "3.1")
		if !errors.Is(err, ErrAWGInstallVerification) {
			t.Fatalf("error = %v, want ErrAWGInstallVerification", err)
		}
		if result == nil || result.Success || result.Phase != AWGInstallPhaseFailed || !result.ResumeAvailable {
			t.Fatalf("unexpected verification failure result: %+v", result)
		}
		state, readErr := ctrl.readInstallState()
		if readErr != nil || state.Phase != AWGInstallPhaseFailed || state.Reason != "verification_failed" {
			t.Fatalf("persisted state=%+v err=%v", state, readErr)
		}
		status, statusErr := ctrl.GetStatus()
		if statusErr != nil {
			t.Fatal(statusErr)
		}
		if status.InstallPhase == AWGInstallPhaseInstalled {
			t.Fatalf("failed verification reported installed: %+v", status)
		}
	})
}

func TestAWGInstallVerificationChecksActualState(t *testing.T) {
	ctrl := awgInstallFixture(t)
	ctx := context.Background()
	if err := ctrl.verifyInstalledAWG(ctx, 51820, "3.1"); err != nil {
		t.Fatalf("valid state rejected: %v", err)
	}
	if err := ctrl.verifyInstalledAWG(ctx, 51821, "3.1"); err == nil || !strings.Contains(err.Error(), "port mismatch") {
		t.Fatalf("wrong port error = %v", err)
	}
	if err := ctrl.verifyInstalledAWG(ctx, 51820, "2.0"); err == nil || !strings.Contains(err.Error(), "protocol mismatch") {
		t.Fatalf("wrong protocol error = %v", err)
	}

	binDir := filepath.Join(filepath.Dir(ctrl.AwgDir), "bin")
	if err := os.WriteFile(filepath.Join(binDir, "systemctl"), []byte("#!/bin/sh\necho inactive\nexit 3\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := ctrl.verifyInstalledAWG(ctx, 51820, "3.1"); err == nil {
		t.Fatal("inactive awg-quick@awg0 passed verification")
	}
	if err := os.WriteFile(filepath.Join(binDir, "systemctl"), []byte("#!/bin/sh\nif [ \"$1\" = is-active ]; then echo active; exit 0; fi\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "ip"), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := ctrl.verifyInstalledAWG(ctx, 51820, "3.1"); err == nil || !strings.Contains(err.Error(), "interface awg0") {
		t.Fatalf("missing interface error = %v", err)
	}
}

func TestAWGInstallStateHandlesInterruptedAndCorruptFiles(t *testing.T) {
	ctrl := awgInstallFixture(t)
	statePath := ctrl.installStatePath()
	if err := os.MkdirAll(filepath.Dir(statePath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, []byte(`{"phase":"installing","message":"AmneziaWG installation is running."}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	status, err := ctrl.GetStatus()
	if err != nil {
		t.Fatalf("GetStatus interrupted: %v", err)
	}
	if status.InstallPhase != AWGInstallPhaseFailed || !status.ResumeAvailable || status.InstallMessage == "" {
		t.Fatalf("interrupted state not normalized: %+v", status)
	}

	if err := os.WriteFile(statePath, []byte("{not-json"), 0600); err != nil {
		t.Fatal(err)
	}
	status, err = ctrl.GetStatus()
	if err != nil {
		t.Fatalf("GetStatus corrupt: %v", err)
	}
	if status.InstallPhase != AWGInstallPhaseFailed || !status.ResumeAvailable {
		t.Fatalf("corrupt state not reported safely: %+v", status)
	}
	if _, err := ctrl.Install(51820, "3.1"); err == nil {
		t.Fatal("install proceeded with corrupt persisted state")
	}
}
