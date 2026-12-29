package hysteria

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"avari-server-gate/internal/platform/sys"
)

type systemdUnitTestRunner struct {
	version string
	calls   []string
}

func (r *systemdUnitTestRunner) Run(_ context.Context, _ string, name string, args ...string) (string, error) {
	r.calls = append(r.calls, name+" "+strings.Join(args, " "))
	if len(args) > 0 && args[0] == "version" {
		return r.version, nil
	}
	if name == "systemctl" {
		return "", nil
	}
	return "", fmt.Errorf("unexpected command %s %v", name, args)
}

func writeTestFileWithMode(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

type unitChownCall struct {
	uid, gid int
}

type unitFileOpsRecorder struct {
	mu     sync.Mutex
	calls  []unitChownCall
	failAt int
}

func (r *unitFileOpsRecorder) ops() *sys.FileOps {
	return &sys.FileOps{
		Chown: func(_ string, uid, gid int) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.calls = append(r.calls, unitChownCall{uid: uid, gid: gid})
			if r.failAt > 0 && len(r.calls) == r.failAt {
				return errors.New("synthetic chown failure")
			}
			return nil
		},
	}
}

func (r *unitFileOpsRecorder) callList() []unitChownCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]unitChownCall{}, r.calls...)
}

func fileOwnerForTest(t *testing.T, path string) (int, int) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	uid, gid, ok := sys.FileOwner(info)
	if !ok {
		t.Fatal("platform did not expose file ownership")
	}
	return uid, gid
}

func assertNoAtomicTempFiles(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".avari-credential-") {
			t.Fatalf("failed write left temp file %s", entry.Name())
		}
	}
}

func newHysteriaUnitFixture(t *testing.T, ops *unitFileOpsRecorder, existing bool, mode os.FileMode) (*SystemHysteriaController, string, string, string) {
	t.Helper()
	dir := t.TempDir()
	sourceBin := filepath.Join(dir, "source-hysteria")
	if err := os.WriteFile(sourceBin, []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	targetBin := filepath.Join(dir, "hysteria")
	servicePath := filepath.Join(dir, "hysteria-server.service")
	if existing {
		writeTestFileWithMode(t, servicePath, "old hysteria unit\n", mode)
	}
	ctrl := &SystemHysteriaController{
		BinaryPath:  targetBin,
		ConfigPath:  filepath.Join(dir, "config.yaml"),
		ServicePath: servicePath,
		Runner:      &systemdUnitTestRunner{version: "Version: v2.5.0"},
		FileOps:     ops.ops(),
	}
	return ctrl, sourceBin, servicePath, dir
}

func TestHysteriaInstallPreservesExistingUnitMode(t *testing.T) {
	dir := t.TempDir()
	sourceBin := filepath.Join(dir, "source-hysteria")
	if err := os.WriteFile(sourceBin, []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	targetBin := filepath.Join(dir, "hysteria")
	servicePath := filepath.Join(dir, "hysteria-server.service")
	writeTestFileWithMode(t, servicePath, "old hysteria unit\n", 0600)
	ctrl := &SystemHysteriaController{
		BinaryPath:  targetBin,
		ConfigPath:  filepath.Join(dir, "config.yaml"),
		ServicePath: servicePath,
		Runner:      &systemdUnitTestRunner{version: "Version: v2.5.0"},
	}
	if _, err := ctrl.Install(sourceBin); err != nil {
		t.Fatalf("Install: %v", err)
	}
	info, err := os.Lstat(servicePath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("existing Hysteria unit mode = %o, want preserved 0600", info.Mode().Perm())
	}
}

func TestHysteriaInstallUnitOwnershipDefaultsAndFailure(t *testing.T) {
	t.Run("preserves owner via injected ops", func(t *testing.T) {
		ops := &unitFileOpsRecorder{}
		ctrl, sourceBin, servicePath, _ := newHysteriaUnitFixture(t, ops, true, 0600)
		uid, gid := fileOwnerForTest(t, servicePath)
		if _, err := ctrl.Install(sourceBin); err != nil {
			t.Fatalf("Install: %v", err)
		}
		info, err := os.Lstat(servicePath)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("unit info = %v, %v; want mode 0600", info, err)
		}
		raw, _ := os.ReadFile(servicePath)
		if !strings.Contains(string(raw), "Hysteria 2 Server Service") {
			t.Fatalf("unit content not updated: %q", raw)
		}
		calls := ops.callList()
		if len(calls) != 1 || calls[0].uid != uid || calls[0].gid != gid {
			t.Fatalf("unit chown calls = %+v, want preserved owner %d:%d", calls, uid, gid)
		}
	})

	t.Run("preserves zero mode", func(t *testing.T) {
		ops := &unitFileOpsRecorder{}
		ctrl, sourceBin, servicePath, _ := newHysteriaUnitFixture(t, ops, true, 0000)
		if _, err := ctrl.Install(sourceBin); err != nil {
			t.Fatalf("Install: %v", err)
		}
		info, err := os.Lstat(servicePath)
		if err != nil || info.Mode().Perm() != 0000 {
			t.Fatalf("unit info = %v, %v; want preserved mode 0000", info, err)
		}
		if err := os.Chmod(servicePath, 0600); err != nil {
			t.Fatal(err)
		}
		raw, _ := os.ReadFile(servicePath)
		if !strings.Contains(string(raw), "Hysteria 2 Server Service") {
			t.Fatalf("zero-mode unit content not updated: %q", raw)
		}
	})

	t.Run("new unit defaults 0644 without chown", func(t *testing.T) {
		ops := &unitFileOpsRecorder{}
		ctrl, sourceBin, servicePath, _ := newHysteriaUnitFixture(t, ops, false, 0)
		if _, err := ctrl.Install(sourceBin); err != nil {
			t.Fatalf("Install: %v", err)
		}
		info, err := os.Lstat(servicePath)
		if err != nil || info.Mode().Perm() != 0644 {
			t.Fatalf("new unit info = %v, %v; want 0644", info, err)
		}
		if calls := ops.callList(); len(calls) != 0 {
			t.Fatalf("new unit unexpectedly invoked chown: %+v", calls)
		}
	})

	t.Run("chown failure leaves original intact", func(t *testing.T) {
		ops := &unitFileOpsRecorder{failAt: 1}
		ctrl, sourceBin, servicePath, dir := newHysteriaUnitFixture(t, ops, true, 0600)
		before, err := os.ReadFile(servicePath)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = ctrl.Install(sourceBin)
		info, err := os.Lstat(servicePath)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("failed unit write changed mode: %v, %v", info, err)
		}
		after, err := os.ReadFile(servicePath)
		if err != nil || string(after) != string(before) {
			t.Fatalf("failed unit write changed original: %q != %q (%v)", after, before, err)
		}
		assertNoAtomicTempFiles(t, dir)
	})
}
