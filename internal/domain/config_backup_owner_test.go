package domain

import (
	"os"
	"path/filepath"
	"testing"

	"avari-server-gate/internal/platform/sys"
)

func TestDomainBackupCurrentConfigCarriesOwnerAndPrivateBackupMode(t *testing.T) {
	dir := t.TempDir()
	confPath := filepath.Join(dir, "server_config.json")
	if err := os.WriteFile(confPath, []byte(`{"portBindings":[],"users":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(confPath, 0400); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(confPath)
	if err != nil {
		t.Fatal(err)
	}
	uid, gid, ok := sys.FileOwner(info)
	if !ok {
		t.Fatal("platform did not expose file ownership")
	}
	cm := NewConfigManager(confPath)
	bundle, err := cm.BackupCurrentConfig()
	if err != nil {
		t.Fatalf("BackupCurrentConfig: %v", err)
	}
	if bundle.JSONBackup == nil || !bundle.JSONBackup.Existed {
		t.Fatalf("JSON backup = %+v", bundle.JSONBackup)
	}
	if !bundle.JSONBackup.HasOwner || bundle.JSONBackup.Uid != uid || bundle.JSONBackup.Gid != gid {
		t.Fatalf("JSON backup owner = %d:%d hasOwner=%v, want %d:%d",
			bundle.JSONBackup.Uid, bundle.JSONBackup.Gid, bundle.JSONBackup.HasOwner, uid, gid)
	}
	backupInfo, err := os.Lstat(bundle.JSONBackup.BackupPath)
	if err != nil {
		t.Fatal(err)
	}
	if backupInfo.Mode().Perm() != 0600 {
		t.Fatalf("domain backup file mode = %o, want private readable 0600", backupInfo.Mode().Perm())
	}
}

func TestDomainRestoreBackupPreservesZeroOwnerModeAndRollbackFailure(t *testing.T) {
	dir := t.TempDir()
	confPath := filepath.Join(dir, "server_config.json")
	if err := os.WriteFile(confPath, []byte("old-config"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(confPath, 0640); err != nil {
		t.Fatal(err)
	}
	backupPath := filepath.Join(dir, "server_config.json.bak.test")
	if err := os.WriteFile(backupPath, []byte("restored-config"), 0600); err != nil {
		t.Fatal(err)
	}
	var calls []struct{ uid, gid int }
	failChown := false
	cm := NewConfigManager(confPath)
	cm.FileOps = &sys.FileOps{
		Chown: func(_ string, uid, gid int) error {
			calls = append(calls, struct{ uid, gid int }{uid, gid})
			if failChown {
				return os.ErrPermission
			}
			return nil
		},
	}
	bundle := &BackupBundle{JSONBackup: &FileBackup{
		OriginalPath: confPath,
		BackupPath:   backupPath,
		Mode:         0000,
		Uid:          0,
		Gid:          0,
		HasOwner:     true,
		Existed:      true,
	}}
	if err := cm.RestoreBackupLocked(bundle); err != nil {
		t.Fatalf("RestoreBackupLocked: %v", err)
	}
	if len(calls) != 1 || calls[0].uid != 0 || calls[0].gid != 0 {
		t.Fatalf("domain chown calls = %+v, want explicit 0:0", calls)
	}
	if info, err := os.Lstat(confPath); err != nil || info.Mode().Perm() != 0000 {
		t.Fatalf("restored config mode = %v, %v; want 0000", info, err)
	}
	if err := os.Chmod(confPath, 0600); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(confPath)
	if err != nil || string(raw) != "restored-config" {
		t.Fatalf("restored config = %q, %v", raw, err)
	}

	// A chown failure during rollback must leave the current file untouched.
	if err := os.WriteFile(confPath, []byte("current-config"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(confPath, 0640); err != nil {
		t.Fatal(err)
	}
	failChown = true
	calls = nil
	if err := cm.RestoreBackupLocked(bundle); err == nil {
		t.Fatal("RestoreBackupLocked succeeded despite chown failure")
	}
	raw, err = os.ReadFile(confPath)
	if err != nil || string(raw) != "current-config" || func() os.FileMode {
		info, _ := os.Lstat(confPath)
		return info.Mode().Perm()
	}() != 0640 {
		t.Fatalf("failed domain rollback changed original: %q err=%v", raw, err)
	}
}

func TestDomainRestoreBackupUnknownOwnerDoesNotChown(t *testing.T) {
	dir := t.TempDir()
	confPath := filepath.Join(dir, "server_config.json")
	if err := os.WriteFile(confPath, []byte("old-config"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(confPath, 0640); err != nil {
		t.Fatal(err)
	}
	backupPath := filepath.Join(dir, "server_config.json.bak.unknown-owner")
	if err := os.WriteFile(backupPath, []byte("restored-config"), 0600); err != nil {
		t.Fatal(err)
	}
	calls := 0
	cm := NewConfigManager(confPath)
	cm.FileOps = &sys.FileOps{
		Chown: func(string, int, int) error {
			calls++
			return nil
		},
	}
	bundle := &BackupBundle{JSONBackup: &FileBackup{
		OriginalPath: confPath,
		BackupPath:   backupPath,
		Mode:         0640,
		Uid:          0,
		Gid:          0,
		HasOwner:     false,
		Existed:      true,
	}}
	if err := cm.RestoreBackupLocked(bundle); err != nil {
		t.Fatalf("RestoreBackupLocked unknown owner: %v", err)
	}
	if calls != 0 {
		t.Fatalf("unknown owner triggered %d chown calls", calls)
	}
	raw, err := os.ReadFile(confPath)
	if err != nil || string(raw) != "restored-config" {
		t.Fatalf("restored config = %q, %v", raw, err)
	}
	if info, err := os.Lstat(confPath); err != nil || info.Mode().Perm() != 0640 {
		t.Fatalf("restored config mode = %v, %v; want 0640", info, err)
	}
}
