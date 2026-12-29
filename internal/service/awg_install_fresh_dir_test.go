package service

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	filelock "avari-server-gate/internal/platform/lock"
)

func TestAWGInstallFreshDirectoryIsPreparedAndLockHeldDuringInstaller(t *testing.T) {
	root := t.TempDir()
	serverConfig := filepath.Join(root, "fresh", "etc", "amnezia", "amneziawg", "awg0.conf")
	if _, err := os.Stat(filepath.Dir(serverConfig)); !os.IsNotExist(err) {
		t.Fatalf("test setup expected missing config directory, got %v", err)
	}
	ctrl := &SystemAmneziaWGController{
		AwgDir:           filepath.Join(root, "awg"),
		ServerConfigPath: serverConfig,
		ManageScriptPath: filepath.Join(root, "manage"),
		InstallStatePath: filepath.Join(root, "state", "awg-install-state.json"),
	}
	installerCalled := false
	lockHeldDuringInstaller := false
	ctrl.installRunner = func(_ context.Context, port int, protocol string) error {
		installerCalled = true
		if port != 51820 || protocol != "3.1" {
			return fmt.Errorf("installer args port=%d protocol=%q", port, protocol)
		}
		info, err := os.Lstat(filepath.Dir(serverConfig))
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("config parent was not safely prepared: %v", err)
		}
		if info.Mode().Perm() != 0700 {
			return fmt.Errorf("config parent mode = %o, want 0700", info.Mode().Perm())
		}
		probe, err := filelock.TryAcquire(serverConfig)
		if err == nil {
			_ = probe.Release()
			return errors.New("canonical config lock was not held during installer")
		}
		if !errors.Is(err, filelock.ErrBusy) {
			return fmt.Errorf("canonical config lock probe = %v, want ErrBusy", err)
		}
		lockHeldDuringInstaller = true
		return os.WriteFile(serverConfig, []byte("[Interface]\nListenPort = 51820\n"), 0600)
	}
	ctrl.verifyInstall = func(context.Context, int, string) error { return nil }

	result, err := ctrl.Install(51820, "3.1")
	if err != nil {
		t.Fatalf("fresh Install failed: %v", err)
	}
	if !installerCalled || !lockHeldDuringInstaller {
		t.Fatalf("installerCalled=%v lockHeldDuringInstaller=%v", installerCalled, lockHeldDuringInstaller)
	}
	if result == nil || !result.Success || result.Phase != AWGInstallPhaseInstalled {
		t.Fatalf("fresh Install result = %+v", result)
	}
	after, err := filelock.TryAcquire(serverConfig)
	if err != nil {
		t.Fatalf("canonical config lock was not released after install: %v", err)
	}
	_ = after.Release()
}

func TestAWGInstallHoldsCanonicalLockUntilInstallerCompletes(t *testing.T) {
	dir := t.TempDir()
	serverConfig := filepath.Join(dir, "awg0.conf")
	ctrl := &SystemAmneziaWGController{
		AwgDir:           dir,
		ServerConfigPath: serverConfig,
		ManageScriptPath: filepath.Join(dir, "manage"),
		InstallStatePath: filepath.Join(dir, "state", "awg-install-state.json"),
	}
	installerEntered := make(chan struct{})
	releaseInstaller := make(chan struct{})
	serverPriv := base64.StdEncoding.EncodeToString(bytesRepeat(7, 32))
	ctrl.installRunner = func(context.Context, int, string) error {
		close(installerEntered)
		<-releaseInstaller
		return os.WriteFile(serverConfig, []byte("[Interface]\nPrivateKey = "+serverPriv+
			"\nAddress = 10.66.66.1/24\nListenPort = 51820\nJc = 4\n\n"), 0600)
	}
	ctrl.verifyInstall = func(context.Context, int, string) error { return nil }

	installDone := make(chan error, 1)
	go func() {
		_, err := ctrl.Install(51820, "3.1")
		installDone <- err
	}()
	select {
	case <-installerEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("installer did not start")
	}

	probe, probeErr := filelock.TryAcquire(serverConfig)
	if probeErr == nil {
		_ = probe.Release()
	}

	runner := newSignalingAWGRunner()
	cfg := DefaultCredentialNodeConfig()
	cfg.Domain = "node.example.test"
	cfg.AWGConfigPath = serverConfig
	adapter, ok := NewSystemCredentialAdapters(cfg, runner).Lookup(CredentialProtocolAWG, CredentialRouteDirect)
	if !ok {
		t.Fatal("AWG direct adapter missing")
	}
	secret, err := generateCredentialSecret(CredentialProtocolAWG, "10.66.66.32")
	if err != nil {
		t.Fatal(err)
	}
	rec := credentialRecord{Credential: Credential{
		CredentialID:  testCredUUID(903),
		Protocol:      CredentialProtocolAWG,
		Route:         CredentialRouteDirect,
		Kind:          CredentialKindManaged,
		State:         CredentialStateActive,
		Revision:      1,
		SecretVersion: 1,
		Spec:          CredentialSpec{Username: "cred-awg", ClientIP: "10.66.66.32"},
	}, Secret: secret}
	attempted := make(chan struct{})
	credDone := make(chan error, 1)
	go func() {
		close(attempted)
		credDone <- adapter.Apply(context.Background(), rec, nil)
	}()
	<-attempted
	close(releaseInstaller)

	select {
	case err := <-installDone:
		if err != nil {
			t.Fatalf("install with concurrent credential writer: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("install deadlocked")
	}
	select {
	case err := <-credDone:
		if err != nil {
			t.Fatalf("credential Apply after install release: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("credential Apply deadlocked")
	}
	if probeErr == nil {
		t.Fatal("installer did not hold the canonical config lock for the full installer mutation")
	}
	raw, err := os.ReadFile(serverConfig)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "#_Name = cred-awg") {
		t.Fatalf("credential update missing after install:\n%s", raw)
	}
	after, err := filelock.TryAcquire(serverConfig)
	if err != nil {
		t.Fatalf("canonical config lock was not released after install: %v", err)
	}
	_ = after.Release()
}

func TestAWGInstallReleasesCanonicalLockOnInstallerFailure(t *testing.T) {
	dir := t.TempDir()
	serverConfig := filepath.Join(dir, "awg0.conf")
	ctrl := &SystemAmneziaWGController{
		AwgDir:           dir,
		ServerConfigPath: serverConfig,
		ManageScriptPath: filepath.Join(dir, "manage"),
		InstallStatePath: filepath.Join(dir, "state", "awg-install-state.json"),
	}
	lockWasHeld := false
	ctrl.installRunner = func(context.Context, int, string) error {
		probe, err := filelock.TryAcquire(serverConfig)
		if err == nil {
			_ = probe.Release()
			return errors.New("canonical config lock was not held during failing installer")
		}
		if errors.Is(err, filelock.ErrBusy) {
			lockWasHeld = true
		}
		return errors.New("synthetic installer failure")
	}
	ctrl.verifyInstall = func(context.Context, int, string) error { return nil }

	_, err := ctrl.Install(51820, "3.1")
	if !errors.Is(err, ErrAWGInstallFailed) {
		t.Fatalf("failing Install error = %v, want ErrAWGInstallFailed", err)
	}
	if !lockWasHeld {
		t.Fatal("canonical config lock was not held during installer failure")
	}
	after, err := filelock.TryAcquire(serverConfig)
	if err != nil {
		t.Fatalf("canonical config lock was not released after failure: %v", err)
	}
	_ = after.Release()
}
