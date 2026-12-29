package sys

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func backupTestFile(t *testing.T, dir, name, content string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestBackupFileRejectsSymlinksAndNonRegularInputs(t *testing.T) {
	dir := t.TempDir()
	backupDir := filepath.Join(dir, "backups")
	if err := os.MkdirAll(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	source := backupTestFile(t, dir, "source.conf", "content", 0600)
	link := filepath.Join(dir, "source-link.conf")
	if err := os.Symlink(source, link); err != nil {
		t.Fatal(err)
	}
	if _, err := BackupFile(link, backupDir, "source.conf"); !errors.Is(err, ErrUnsafeFile) {
		t.Fatalf("BackupFile symlink = %v, want ErrUnsafeFile", err)
	}
	dirSource := filepath.Join(dir, "source-dir")
	if err := os.MkdirAll(dirSource, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := BackupFile(dirSource, backupDir, "source.conf"); !errors.Is(err, ErrUnsafeFile) {
		t.Fatalf("BackupFile directory = %v, want ErrUnsafeFile", err)
	}
}

func TestBackupFilePrivateReadableBackupAndPreservedMetadata(t *testing.T) {
	dir := t.TempDir()
	backupDir := filepath.Join(dir, "backups")
	if err := os.MkdirAll(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	source := backupTestFile(t, dir, "source.conf", "original-content", 0400)
	info, err := os.Lstat(source)
	if err != nil {
		t.Fatal(err)
	}
	uid, gid, hasOwner := FileOwner(info)
	if !hasOwner {
		t.Fatal("platform did not expose file ownership")
	}
	backup, err := BackupFile(source, backupDir, "source.conf")
	if err != nil {
		t.Fatalf("BackupFile: %v", err)
	}
	if !backup.Existed || backup.BackupPath == "" {
		t.Fatalf("backup metadata = %+v", backup)
	}
	if backup.Mode.Perm() != 0400 {
		t.Fatalf("backup original mode = %o, want 0400", backup.Mode.Perm())
	}
	if !backup.HasOwner || backup.Uid != uid || backup.Gid != gid {
		t.Fatalf("backup owner = %d:%d hasOwner=%v, want %d:%d", backup.Uid, backup.Gid, backup.HasOwner, uid, gid)
	}
	backupInfo, err := os.Lstat(backup.BackupPath)
	if err != nil {
		t.Fatal(err)
	}
	if backupInfo.Mode().Perm() != 0600 || !backupInfo.Mode().IsRegular() || backupInfo.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("backup file info = %v, want regular private 0600", backupInfo)
	}
	data, err := os.ReadFile(backup.BackupPath)
	if err != nil || string(data) != "original-content" {
		t.Fatalf("backup content = %q, %v", data, err)
	}
}

func TestBackupFileSafeDestinationAndExclusiveCreation(t *testing.T) {
	dir := t.TempDir()
	source := backupTestFile(t, dir, "source.conf", "source-content", 0640)
	realBackupDir := filepath.Join(dir, "backups")
	if err := os.MkdirAll(realBackupDir, 0700); err != nil {
		t.Fatal(err)
	}
	linkBackupDir := filepath.Join(dir, "backups-link")
	if err := os.Symlink(realBackupDir, linkBackupDir); err != nil {
		t.Fatal(err)
	}
	if _, err := BackupFile(source, linkBackupDir, "source.conf"); !errors.Is(err, ErrUnsafeFile) {
		t.Fatalf("BackupFile symlink backup dir = %v, want ErrUnsafeFile", err)
	}
	for _, prefix := range []string{"", ".", "..", "../escape", "sub/file"} {
		if _, err := BackupFile(source, realBackupDir, prefix); !errors.Is(err, ErrUnsafeFile) {
			t.Fatalf("BackupFile invalid prefix %q = %v, want ErrUnsafeFile", prefix, err)
		}
	}

	dest := filepath.Join(realBackupDir, "existing.bak")
	if err := os.WriteFile(dest, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := createBackupFileExclusive(dest, []byte("overwrite")); !errors.Is(err, os.ErrExist) {
		t.Fatalf("exclusive create over existing = %v, want os.ErrExist", err)
	}
	if raw, _ := os.ReadFile(dest); string(raw) != "keep" {
		t.Fatalf("exclusive create overwrote existing file: %q", raw)
	}
	target := backupTestFile(t, dir, "symlink-target", "target-original", 0600)
	linkDest := filepath.Join(realBackupDir, "symlink.bak")
	if err := os.Symlink(target, linkDest); err != nil {
		t.Fatal(err)
	}
	if err := createBackupFileExclusive(linkDest, []byte("overwrite")); err == nil {
		t.Fatal("exclusive create accepted symlink destination")
	}
	if raw, _ := os.ReadFile(target); string(raw) != "target-original" {
		t.Fatalf("exclusive create followed symlink: %q", raw)
	}

	first, err := BackupFile(source, realBackupDir, "dup")
	if err != nil {
		t.Fatal(err)
	}
	second, err := BackupFile(source, realBackupDir, "dup")
	if err != nil {
		t.Fatal(err)
	}
	if first.BackupPath == second.BackupPath {
		t.Fatalf("duplicate backup path %q", first.BackupPath)
	}
	for _, b := range []*Backup{first, second} {
		if info, err := os.Lstat(b.BackupPath); err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("backup %s info=%v err=%v, want 0600", b.BackupPath, info, err)
		}
	}
}

func TestRestoreBackupRejectsSymlinkAndNonRegularBackup(t *testing.T) {
	dir := t.TempDir()
	target := backupTestFile(t, dir, "target.conf", "old-target", 0640)
	backupData := backupTestFile(t, dir, "backup-data.conf", "restored-target", 0600)
	link := filepath.Join(dir, "backup-link.conf")
	if err := os.Symlink(backupData, link); err != nil {
		t.Fatal(err)
	}
	rec := &recordingOps{}
	backup := &Backup{
		OriginalPath: target,
		BackupPath:   link,
		Mode:         0640,
		Existed:      true,
	}
	if err := RestoreBackupWithOps(backup, rec.ops()); !errors.Is(err, ErrUnsafeFile) {
		t.Fatalf("RestoreBackup symlink backup = %v, want ErrUnsafeFile", err)
	}
	raw, _ := os.ReadFile(target)
	if string(raw) != "old-target" || fileMode(t, target) != 0640 {
		t.Fatalf("symlink backup changed target: %q mode %o", raw, fileMode(t, target))
	}
	backup.BackupPath = filepath.Join(dir, "backup-dir")
	if err := os.MkdirAll(backup.BackupPath, 0700); err != nil {
		t.Fatal(err)
	}
	if err := RestoreBackupWithOps(backup, rec.ops()); !errors.Is(err, ErrUnsafeFile) {
		t.Fatalf("RestoreBackup directory backup = %v, want ErrUnsafeFile", err)
	}
	raw, _ = os.ReadFile(target)
	if string(raw) != "old-target" {
		t.Fatalf("directory backup changed target: %q", raw)
	}
}

func TestRestoreBackupPreservesExplicitZeroOwnerAndZeroMode(t *testing.T) {
	dir := t.TempDir()
	target := backupTestFile(t, dir, "target.conf", "old-target", 0640)
	backupData := backupTestFile(t, dir, "backup-data.conf", "restored-target", 0600)
	rec := &recordingOps{}
	backup := &Backup{
		OriginalPath: target,
		BackupPath:   backupData,
		Mode:         0000,
		Uid:          0,
		Gid:          0,
		HasOwner:     true,
		Existed:      true,
	}
	if err := RestoreBackupWithOps(backup, rec.ops()); err != nil {
		t.Fatalf("RestoreBackup explicit 0:0: %v", err)
	}
	if len(rec.calls) != 1 || rec.calls[0].uid != 0 || rec.calls[0].gid != 0 {
		t.Fatalf("explicit 0:0 chown calls = %+v, want one 0:0", rec.calls)
	}
	if perm := fileMode(t, target); perm != 0000 {
		t.Fatalf("restored zero mode = %o, want 0000", perm)
	}
	if err := os.Chmod(target, 0600); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(target)
	if err != nil || string(raw) != "restored-target" {
		t.Fatalf("restored content = %q, %v", raw, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".avari-credential-") {
			t.Fatalf("restore left temp file %s", entry.Name())
		}
	}
}

func TestRestoreBackupUnknownOwnerDoesNotChown(t *testing.T) {
	dir := t.TempDir()
	target := backupTestFile(t, dir, "target.conf", "old-target", 0640)
	backupData := backupTestFile(t, dir, "backup-data.conf", "restored-target", 0600)
	rec := &recordingOps{}
	backup := &Backup{
		OriginalPath: target,
		BackupPath:   backupData,
		Mode:         0640,
		Uid:          0,
		Gid:          0,
		HasOwner:     false,
		Existed:      true,
	}
	if err := RestoreBackupWithOps(backup, rec.ops()); err != nil {
		t.Fatalf("RestoreBackup unknown owner: %v", err)
	}
	if len(rec.calls) != 0 {
		t.Fatalf("unknown owner triggered chown: %+v", rec.calls)
	}
	raw, _ := os.ReadFile(target)
	if string(raw) != "restored-target" || fileMode(t, target) != 0640 {
		t.Fatalf("restored = %q mode %o", raw, fileMode(t, target))
	}
}

func TestRestoreBackupFailureLeavesOriginalIntact(t *testing.T) {
	dir := t.TempDir()
	target := backupTestFile(t, dir, "target.conf", "old-target", 0640)
	backupData := backupTestFile(t, dir, "backup-data.conf", "restored-target", 0600)
	rec := &recordingOps{fail: true}
	backup := &Backup{
		OriginalPath: target,
		BackupPath:   backupData,
		Mode:         0000,
		Uid:          0,
		Gid:          0,
		HasOwner:     true,
		Existed:      true,
	}
	if err := RestoreBackupWithOps(backup, rec.ops()); err == nil {
		t.Fatal("RestoreBackup succeeded despite chown failure")
	}
	raw, err := os.ReadFile(target)
	if err != nil || string(raw) != "old-target" || fileMode(t, target) != 0640 {
		t.Fatalf("failed restore changed original: %q mode %o err=%v", raw, fileMode(t, target), err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".avari-credential-") {
			t.Fatalf("failed restore left temp file %s", entry.Name())
		}
	}
}
