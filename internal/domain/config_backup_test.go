package domain

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"avari-server-gate/internal/platform/lock"
)

func validConfigCandidate() *RawConfig {
	return &RawConfig{rawMap: map[string]any{
		"portBindings": []any{map[string]any{"port": float64(28443), "protocol": "TCP"}},
		"users":        []any{},
		"loggingLevel": "INFO",
		"mtu":          float64(1400),
	}}
}

func TestEmptyConfigManagerPathFailsClosedWithoutSystemDefault(t *testing.T) {
	cm := NewConfigManager("")
	if cm.ConfigPath() != "" {
		t.Fatalf("empty ConfigManager path = %q, want empty", cm.ConfigPath())
	}
	if _, err := cm.Lock(context.Background()); !errors.Is(err, lock.ErrEmptyPath) {
		t.Fatalf("empty ConfigManager Lock = %v, want lock.ErrEmptyPath", err)
	}
}

func TestConfigBackupRestorePreservesBothFilesAndRemovesAbsentPB(t *testing.T) {
	dir := t.TempDir()
	confPath := filepath.Join(dir, "server_config.json")
	initialJSON := `{"portBindings":[{"port":28443,"protocol":"TCP"}],"users":[]}`
	if err := os.WriteFile(confPath, []byte(initialJSON), 0640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(confPath, 0640); err != nil {
		t.Fatal(err)
	}
	cm := NewConfigManager(confPath)

	backup, err := cm.BackupCurrentConfig()
	if err != nil {
		t.Fatalf("BackupCurrentConfig: %v", err)
	}
	if backup.JSONBackup == nil || !backup.JSONBackup.Existed || backup.JSONBackup.BackupPath == "" {
		t.Fatalf("JSON backup metadata = %+v", backup.JSONBackup)
	}
	if backup.PbBackup == nil || backup.PbBackup.Existed {
		t.Fatalf("absent native pb backup metadata = %+v", backup.PbBackup)
	}
	if _, err := os.Stat(backup.JSONBackup.BackupPath); err != nil {
		t.Fatalf("backup file missing: %v", err)
	}

	if err := os.WriteFile(confPath, []byte(`{"changed":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(confPath, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cm.NativePbPath(), []byte("unexpected"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := cm.RestoreBackup(backup); err != nil {
		t.Fatalf("RestoreBackup: %v", err)
	}
	restored, err := os.ReadFile(confPath)
	if err != nil || string(restored) != initialJSON {
		t.Fatalf("restored JSON = %q, %v; want %q", restored, err, initialJSON)
	}
	info, err := os.Lstat(confPath)
	if err != nil || info.Mode().Perm() != 0640 {
		t.Fatalf("restored JSON mode = %v, %v; want 0640", info, err)
	}
	if _, err := os.Lstat(cm.NativePbPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("previously absent native pb was not removed: %v", err)
	}

	// Now exercise the dual-file round trip: both JSON and native pb exist.
	cm = NewConfigManager(confPath)
	candidate := validConfigCandidate()
	if _, _, err := cm.SaveConfig(candidate, ""); err != nil {
		t.Fatalf("SaveConfig initial: %v", err)
	}
	if err := os.Chmod(cm.NativePbPath(), 0640); err != nil {
		t.Fatal(err)
	}
	jsonBefore, _ := os.ReadFile(confPath)
	pbBefore, _ := os.ReadFile(cm.NativePbPath())
	dual, err := cm.BackupCurrentConfig()
	if err != nil {
		t.Fatalf("dual BackupCurrentConfig: %v", err)
	}
	if !dual.JSONBackup.Existed || !dual.PbBackup.Existed {
		t.Fatalf("dual backup did not capture both files: %+v", dual)
	}
	if err := os.WriteFile(confPath, []byte(`{"changed":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cm.NativePbPath(), []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := cm.RestoreBackup(dual); err != nil {
		t.Fatalf("dual RestoreBackup: %v", err)
	}
	jsonAfter, _ := os.ReadFile(confPath)
	pbAfter, _ := os.ReadFile(cm.NativePbPath())
	if string(jsonAfter) != string(jsonBefore) || string(pbAfter) != string(pbBefore) {
		t.Fatalf("dual restore mismatch: json=%q/%q pb=%q/%q", jsonAfter, jsonBefore, pbAfter, pbBefore)
	}
	if info, err := os.Lstat(cm.NativePbPath()); err != nil || info.Mode().Perm() != 0640 {
		t.Fatalf("restored native pb mode = %v, %v; want 0640", info, err)
	}
}

func TestConfigBackupAndRestoreFailClosed(t *testing.T) {
	dir := t.TempDir()
	confPath := filepath.Join(dir, "server_config.json")
	if err := os.WriteFile(confPath, []byte(`{"portBindings":[]}`), 0600); err != nil {
		t.Fatal(err)
	}

	t.Run("backup dir creation failure", func(t *testing.T) {
		cm := NewConfigManager(confPath)
		blocked := filepath.Join(dir, "blocked-backup-dir")
		if err := os.WriteFile(blocked, []byte("not a directory"), 0600); err != nil {
			t.Fatal(err)
		}
		cm.backupDir = blocked
		if _, err := cm.BackupCurrentConfig(); err == nil || !strings.Contains(err.Error(), "create backup dir failed") {
			t.Fatalf("BackupCurrentConfig error = %v", err)
		}
	})

	t.Run("json read failure", func(t *testing.T) {
		dirSource := filepath.Join(dir, "json-source-is-dir")
		if err := os.MkdirAll(dirSource, 0700); err != nil {
			t.Fatal(err)
		}
		cm := NewConfigManager(filepath.Join(dirSource, "server_config.json"))
		cm.configPath = dirSource
		if _, err := cm.BackupCurrentConfig(); err == nil || !strings.Contains(err.Error(), "backup json config failed") {
			t.Fatalf("BackupCurrentConfig json error = %v", err)
		}
	})

	t.Run("native pb read failure", func(t *testing.T) {
		cm := NewConfigManager(confPath)
		pbDir := filepath.Join(dir, "pb-is-dir")
		if err := os.MkdirAll(pbDir, 0700); err != nil {
			t.Fatal(err)
		}
		cm.nativePbPath = pbDir
		if _, err := cm.BackupCurrentConfig(); err == nil || !strings.Contains(err.Error(), "backup native pb failed") {
			t.Fatalf("BackupCurrentConfig pb error = %v", err)
		}
	})

	t.Run("restore lock acquisition failure", func(t *testing.T) {
		cm := &ConfigManager{configPath: ""}
		if err := cm.RestoreBackup(nil); err == nil || !strings.Contains(err.Error(), "acquire config lock") {
			t.Fatalf("RestoreBackup lock error = %v", err)
		}
	})

	t.Run("locked restore handles nil and corrupt backups", func(t *testing.T) {
		cm := NewConfigManager(confPath)
		if err := cm.RestoreBackupLocked(nil); err != nil {
			t.Fatalf("nil bundle restore = %v", err)
		}
		missing := filepath.Join(dir, "missing-backup")
		jsonErr := cm.RestoreBackupLocked(&BackupBundle{
			JSONBackup: &FileBackup{OriginalPath: confPath, BackupPath: missing, Existed: true},
		})
		if jsonErr == nil || !strings.Contains(jsonErr.Error(), "restore JSON failed") || !errors.Is(jsonErr, os.ErrNotExist) {
			t.Fatalf("JSON restore error = %v", jsonErr)
		}
		pbErr := cm.RestoreBackupLocked(&BackupBundle{
			PbBackup: &FileBackup{OriginalPath: cm.NativePbPath(), BackupPath: missing, Existed: true},
		})
		if pbErr == nil || !strings.Contains(pbErr.Error(), "restore pb failed") || !errors.Is(pbErr, os.ErrNotExist) {
			t.Fatalf("pb restore error = %v", pbErr)
		}
	})
}

func TestConfigLockAndWithLockContracts(t *testing.T) {
	dir := t.TempDir()
	cm := NewConfigManager(filepath.Join(dir, "server_config.json"))

	held, err := cm.Lock(nil)
	if err != nil {
		t.Fatalf("Lock(nil): %v", err)
	}
	if err := held.Release(); err != nil {
		t.Fatalf("Release: %v", err)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := cm.Lock(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("Lock(canceled) = %v, want context.Canceled", err)
	}
	if err := cm.WithLock(context.Background(), nil); err != nil {
		t.Fatalf("WithLock(nil fn) = %v", err)
	}
	called := false
	if err := cm.WithLock(canceled, func() error {
		called = true
		return nil
	}); !errors.Is(err, context.Canceled) || called {
		t.Fatalf("WithLock(canceled) err=%v called=%v", err, called)
	}

	sentinel := errors.New("mutation failed")
	if err := cm.WithLock(context.Background(), func() error {
		waitCtx, waitCancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		defer waitCancel()
		if _, err := cm.Lock(waitCtx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("nested Lock while WithLock held = %v, want deadline exceeded", err)
		}
		return sentinel
	}); !errors.Is(err, sentinel) {
		t.Fatalf("WithLock error = %v, want sentinel", err)
	}
	after, err := cm.Lock(context.Background())
	if err != nil {
		t.Fatalf("Lock after failed WithLock = %v", err)
	}
	if err := after.Release(); err != nil {
		t.Fatalf("Release after failed WithLock: %v", err)
	}
}

func TestWriteNativePbPositiveAndFailures(t *testing.T) {
	dir := t.TempDir()
	confPath := filepath.Join(dir, "server_config.json")
	cm := NewConfigManager(confPath)
	candidate := validConfigCandidate()
	protoCfg, err := candidate.ToProto()
	if err != nil {
		t.Fatalf("ToProto: %v", err)
	}
	if err := cm.WriteNativePb(nil); err != nil {
		t.Fatalf("WriteNativePb(nil) = %v", err)
	}
	if _, err := os.Lstat(cm.NativePbPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("WriteNativePb(nil) created a file: %v", err)
	}
	if err := cm.WriteNativePb(protoCfg); err != nil {
		t.Fatalf("WriteNativePb: %v", err)
	}
	info, err := os.Lstat(cm.NativePbPath())
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		t.Fatalf("native pb info = %v, %v; want regular 0600", info, err)
	}
	loaded, err := cm.LoadConfig()
	if err != nil || loaded.GetPrimaryTCPPort() != 28443 || loaded.Validate() != nil {
		t.Fatalf("loaded native pb config port=%d err=%v validate=%v", loaded.GetPrimaryTCPPort(), err, loaded.Validate())
	}

	dirTarget := filepath.Join(dir, "pb-dir-target")
	if err := os.MkdirAll(dirTarget, 0700); err != nil {
		t.Fatal(err)
	}
	cm.SetNativePbPath(dirTarget)
	if err := cm.WriteNativePb(protoCfg); err == nil || !strings.Contains(err.Error(), "write native pb failed") {
		t.Fatalf("WriteNativePb over directory = %v", err)
	}
	bad := &ConfigManager{configPath: "", nativePbPath: filepath.Join(dir, "unused.pb")}
	if err := bad.WriteNativePb(protoCfg); err == nil || !strings.Contains(err.Error(), "acquire config lock") {
		t.Fatalf("WriteNativePb lock error = %v", err)
	}
}

func TestSaveConfigNegativePathsAndValidation(t *testing.T) {
	dir := t.TempDir()
	confPath := filepath.Join(dir, "server_config.json")
	cm := NewConfigManager(confPath)
	if _, _, err := cm.SaveConfig(validConfigCandidate(), ""); err != nil {
		t.Fatalf("initial SaveConfig: %v", err)
	}
	before, _ := os.ReadFile(confPath)

	invalid := &RawConfig{rawMap: map[string]any{
		"portBindings":       []any{map[string]any{"port": float64(28443), "protocol": "TCP"}},
		"users":              []any{},
		"unknown_future_key": "rejected",
	}}
	if _, _, err := cm.SaveConfigLocked(invalid, ""); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("invalid SaveConfigLocked = %v, want ErrValidationFailed", err)
	}
	after, _ := os.ReadFile(confPath)
	if string(after) != string(before) {
		t.Fatalf("validation failure changed config: %q != %q", after, before)
	}

	blocker := filepath.Join(dir, "backup-blocker")
	if err := os.WriteFile(blocker, []byte("file"), 0600); err != nil {
		t.Fatal(err)
	}
	cm.backupDir = blocker
	if _, _, err := cm.SaveConfigLocked(validConfigCandidate(), ""); err == nil || !strings.Contains(err.Error(), "backup failed before save") {
		t.Fatalf("backup failure = %v", err)
	}

	corrupt := NewConfigManager(filepath.Join(dir, "corrupt.json"))
	if err := os.WriteFile(corrupt.NativePbPath(), []byte{0xff, 0x00}, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := corrupt.SaveConfigLocked(validConfigCandidate(), ""); !errors.Is(err, ErrUnsupportedFormat) {
		t.Fatalf("corrupt current config save = %v, want ErrUnsupportedFormat", err)
	}

	blockedParent := filepath.Join(dir, "not-a-dir")
	if err := os.WriteFile(blockedParent, []byte("file"), 0600); err != nil {
		t.Fatal(err)
	}
	mkdirFail := NewConfigManager(filepath.Join(blockedParent, "server_config.json"))
	if _, _, err := mkdirFail.SaveConfig(validConfigCandidate(), ""); err == nil || !strings.Contains(err.Error(), "mkdir config dir failed") {
		t.Fatalf("mkdir failure = %v", err)
	}

	lockFail := &ConfigManager{configPath: ""}
	if _, _, err := lockFail.SaveConfig(validConfigCandidate(), ""); err == nil || !strings.Contains(err.Error(), "acquire config lock") {
		t.Fatalf("lock failure = %v", err)
	}
}

func TestLoadConfigInvalidInputsFailClosed(t *testing.T) {
	dir := t.TempDir()
	t.Run("empty json", func(t *testing.T) {
		path := filepath.Join(dir, "empty.json")
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := NewConfigManager(path).LoadConfig(); !errors.Is(err, ErrUnsupportedFormat) {
			t.Fatalf("empty LoadConfig = %v", err)
		}
	})
	t.Run("invalid schema json", func(t *testing.T) {
		path := filepath.Join(dir, "invalid.json")
		if err := os.WriteFile(path, []byte("{not-json"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := NewConfigManager(path).LoadConfig(); !errors.Is(err, ErrUnsupportedFormat) {
			t.Fatalf("invalid LoadConfig = %v", err)
		}
	})
	t.Run("json path is directory", func(t *testing.T) {
		path := filepath.Join(dir, "config-dir")
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		if _, err := NewConfigManager(path).LoadConfig(); err == nil {
			t.Fatal("directory config path loaded without error")
		}
	})
	t.Run("native pb path is directory", func(t *testing.T) {
		pbDir := filepath.Join(dir, "pb-dir")
		if err := os.MkdirAll(pbDir, 0700); err != nil {
			t.Fatal(err)
		}
		cm := NewConfigManager(filepath.Join(dir, "missing.json"))
		cm.SetNativePbPath(pbDir)
		if _, err := cm.LoadConfig(); err == nil {
			t.Fatal("directory native pb path loaded without error")
		}
	})
}

func TestComputeDiffReportsChangesAndTrailingLines(t *testing.T) {
	diff := ComputeDiff("same\nold", "same\nnew\nadded")
	for _, want := range []string{"--- current", "+++ proposed", " same", "-old", "+new", "+added"} {
		if !strings.Contains(diff, want) {
			t.Fatalf("diff missing %q:\n%s", want, diff)
		}
	}
	unchanged := ComputeDiff("same", "same")
	if unchanged != "--- current\n+++ proposed\n same" {
		t.Fatalf("unchanged diff = %q", unchanged)
	}
}
