package vless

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

func newVlessUnitFixture(t *testing.T, ops *unitFileOpsRecorder, unitMode, dropInMode os.FileMode, existing bool) (*SystemVlessController, string, string) {
	t.Helper()
	dir := t.TempDir()
	binary := filepath.Join(dir, "xray")
	unitPath := filepath.Join(dir, "xray.service")
	dropInPath := filepath.Join(unitPath+".d", "90-avari.conf")
	if existing {
		writeTestFileWithMode(t, unitPath, "old xray unit\n", unitMode)
		writeTestFileWithMode(t, dropInPath, "old drop-in\n", dropInMode)
	}
	fakeBinDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(fakeBinDir, 0700); err != nil {
		t.Fatal(err)
	}
	fakeBash := `#!/bin/sh
printf '#!/bin/sh\nexit 0\n' > "$FAKE_XRAY_TARGET"
chmod 755 "$FAKE_XRAY_TARGET"
exit 0
`
	if err := os.WriteFile(filepath.Join(fakeBinDir, "bash"), []byte(fakeBash), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_XRAY_TARGET", binary)
	t.Setenv("PATH", fakeBinDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctrl := &SystemVlessController{
		BinaryPath:       binary,
		ConfigPath:       filepath.Join(dir, "config.json"),
		LegacyConfigPath: filepath.Join(dir, "legacy.json"),
		ServicePath:      unitPath,
		ServiceName:      "xray",
		Runner:           &systemdUnitTestRunner{version: "Xray 26.11.9 (Xray, Penetrates Everything.) deadbeef"},
		FileOps:          ops.ops(),
	}
	return ctrl, unitPath, dropInPath
}

func TestVlessInstallPreservesExistingUnitAndDropInModes(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "xray")
	unitPath := filepath.Join(dir, "xray.service")
	dropInPath := filepath.Join(unitPath+".d", "90-avari.conf")
	writeTestFileWithMode(t, unitPath, "old xray unit\n", 0600)
	writeTestFileWithMode(t, dropInPath, "old drop-in\n", 0000)

	fakeBinDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(fakeBinDir, 0700); err != nil {
		t.Fatal(err)
	}
	fakeBash := `#!/bin/sh
printf '#!/bin/sh\nexit 0\n' > "$FAKE_XRAY_TARGET"
chmod 755 "$FAKE_XRAY_TARGET"
exit 0
`
	if err := os.WriteFile(filepath.Join(fakeBinDir, "bash"), []byte(fakeBash), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_XRAY_TARGET", binary)
	t.Setenv("PATH", fakeBinDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	ctrl := &SystemVlessController{
		BinaryPath:       binary,
		ConfigPath:       filepath.Join(dir, "config.json"),
		LegacyConfigPath: filepath.Join(dir, "legacy.json"),
		ServicePath:      unitPath,
		ServiceName:      "xray",
		Runner:           &systemdUnitTestRunner{version: "Xray 26.11.9 (Xray, Penetrates Everything.) deadbeef"},
	}
	if err := ctrl.Install(); err != nil {
		t.Fatalf("Install: %v", err)
	}
	unitInfo, err := os.Lstat(unitPath)
	if err != nil {
		t.Fatal(err)
	}
	if unitInfo.Mode().Perm() != 0600 {
		t.Fatalf("existing VLESS unit mode = %o, want preserved 0600", unitInfo.Mode().Perm())
	}
	dropInfo, err := os.Lstat(dropInPath)
	if err != nil {
		t.Fatal(err)
	}
	if dropInfo.Mode().Perm() != 0000 {
		t.Fatalf("existing VLESS drop-in mode = %o, want preserved 0000", dropInfo.Mode().Perm())
	}
}

func TestVlessInstallUnitOwnershipDefaultsAndFailure(t *testing.T) {
	t.Run("preserves owner on existing unit and drop-in", func(t *testing.T) {
		ops := &unitFileOpsRecorder{}
		ctrl, unitPath, dropInPath := newVlessUnitFixture(t, ops, 0600, 0640, true)
		unitUID, unitGID := fileOwnerForTest(t, unitPath)
		dropUID, dropGID := fileOwnerForTest(t, dropInPath)
		if err := ctrl.Install(); err != nil {
			t.Fatalf("Install: %v", err)
		}
		if info, err := os.Lstat(unitPath); err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("unit info = %v, %v; want 0600", info, err)
		}
		if info, err := os.Lstat(dropInPath); err != nil || info.Mode().Perm() != 0640 {
			t.Fatalf("drop-in info = %v, %v; want 0640", info, err)
		}
		unitRaw, _ := os.ReadFile(unitPath)
		dropRaw, _ := os.ReadFile(dropInPath)
		if !strings.Contains(string(unitRaw), "Description=Xray Service") || !strings.Contains(string(dropRaw), "ExecStart=") {
			t.Fatalf("unit/drop-in content not updated: %q / %q", unitRaw, dropRaw)
		}
		calls := ops.callList()
		if len(calls) != 2 {
			t.Fatalf("chown calls = %+v, want unit and drop-in", calls)
		}
		if calls[0].uid != unitUID || calls[0].gid != unitGID || calls[1].uid != dropUID || calls[1].gid != dropGID {
			t.Fatalf("chown calls = %+v, want %d:%d then %d:%d", calls, unitUID, unitGID, dropUID, dropGID)
		}
	})

	t.Run("new unit and drop-in default 0644 without chown", func(t *testing.T) {
		ops := &unitFileOpsRecorder{}
		ctrl, unitPath, dropInPath := newVlessUnitFixture(t, ops, 0, 0, false)
		if err := ctrl.Install(); err != nil {
			t.Fatalf("Install: %v", err)
		}
		for _, path := range []string{unitPath, dropInPath} {
			info, err := os.Lstat(path)
			if err != nil || info.Mode().Perm() != 0644 {
				t.Fatalf("%s info = %v, %v; want 0644", path, info, err)
			}
		}
		if calls := ops.callList(); len(calls) != 0 {
			t.Fatalf("new unit/drop-in unexpectedly invoked chown: %+v", calls)
		}
	})

	t.Run("unit chown failure leaves originals intact", func(t *testing.T) {
		ops := &unitFileOpsRecorder{failAt: 1}
		ctrl, unitPath, dropInPath := newVlessUnitFixture(t, ops, 0600, 0640, true)
		unitBefore, _ := os.ReadFile(unitPath)
		dropBefore, _ := os.ReadFile(dropInPath)
		if err := ctrl.Install(); err == nil {
			t.Fatal("Install succeeded despite unit chown failure")
		}
		unitAfter, _ := os.ReadFile(unitPath)
		dropAfter, _ := os.ReadFile(dropInPath)
		if string(unitAfter) != string(unitBefore) || string(dropAfter) != string(dropBefore) {
			t.Fatalf("unit failure changed originals: %q/%q -> %q/%q", unitBefore, dropBefore, unitAfter, dropAfter)
		}
		if info, err := os.Lstat(unitPath); err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("failed unit mode = %v, %v; want 0600", info, err)
		}
		if info, err := os.Lstat(dropInPath); err != nil || info.Mode().Perm() != 0640 {
			t.Fatalf("untouched drop-in mode = %v, %v; want 0640", info, err)
		}
		assertNoAtomicTempFiles(t, filepath.Dir(unitPath))
	})

	t.Run("drop-in chown failure leaves original drop-in intact", func(t *testing.T) {
		ops := &unitFileOpsRecorder{failAt: 2}
		ctrl, unitPath, dropInPath := newVlessUnitFixture(t, ops, 0600, 0640, true)
		dropBefore, _ := os.ReadFile(dropInPath)
		if err := ctrl.Install(); err == nil {
			t.Fatal("Install succeeded despite drop-in chown failure")
		}
		dropAfter, _ := os.ReadFile(dropInPath)
		if string(dropAfter) != string(dropBefore) {
			t.Fatalf("drop-in failure changed original: %q != %q", dropAfter, dropBefore)
		}
		if info, err := os.Lstat(dropInPath); err != nil || info.Mode().Perm() != 0640 {
			t.Fatalf("failed drop-in mode = %v, %v; want 0640", info, err)
		}
		if calls := ops.callList(); len(calls) != 2 {
			t.Fatalf("drop-in failure chown calls = %+v, want 2 attempts", calls)
		}
		assertNoAtomicTempFiles(t, filepath.Join(filepath.Dir(unitPath), "xray.service.d"))
	})
}
