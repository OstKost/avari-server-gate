package sys

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

type chownRecord struct {
	path     string
	uid, gid int
}

type recordingOps struct {
	mu      sync.Mutex
	calls   []chownRecord
	ids     map[string][2]int
	fail    bool
	lookups int
}

func (r *recordingOps) ops() *FileOps {
	return &FileOps{
		Chown: func(path string, uid, gid int) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			if r.fail {
				return errors.New("synthetic chown failure")
			}
			r.calls = append(r.calls, chownRecord{path: path, uid: uid, gid: gid})
			return nil
		},
		LookupUserGroup: func(user, group string) (int, int, error) {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.lookups++
			if ids, ok := r.ids[user+":"+group]; ok {
				return ids[0], ids[1], nil
			}
			return 0, 0, errors.New("unknown account")
		},
	}
}

func TestAtomicWriteMetadataFailureAndRestoration(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte("old\n"), 0640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0640); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	uid, gid, hasOwner := FileOwner(info)
	if !hasOwner {
		t.Fatal("platform did not expose file ownership")
	}
	snap, err := ReadFileSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	rec := &recordingOps{ids: map[string][2]int{"svc:grp": {9201, 9202}}}
	if err := WriteFileAtomic(path, []byte("new\n"), FileDefaults{Mode: 0600, User: "mita", Group: "mita"}, rec.ops()); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "new\n" {
		t.Fatalf("content = %q", got)
	}
	if perm := fileMode(t, path); perm != 0640 {
		t.Fatalf("existing file mode = %o, want 0640", perm)
	}
	if len(rec.calls) != 1 || rec.calls[0].uid != uid || rec.calls[0].gid != gid {
		t.Fatalf("existing chown = %+v, want %d:%d", rec.calls, uid, gid)
	}

	rec.fail = true
	if err := WriteFileAtomic(path, []byte("failed\n"), FileDefaults{Mode: 0600}, rec.ops()); err == nil {
		t.Fatal("WriteFileAtomic ignored chown failure")
	}
	got, _ = os.ReadFile(path)
	if string(got) != "new\n" {
		t.Fatalf("failed write changed content: %q", got)
	}
	if perm := fileMode(t, path); perm != 0640 {
		t.Fatalf("failed write changed mode: %o", perm)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".avari-credential-") {
			t.Fatalf("failed write left temp file %s", entry.Name())
		}
	}
	rec.fail = false

	if err := RestoreFileSnapshot(path, snap, FileDefaults{Mode: 0600}, rec.ops()); err != nil {
		t.Fatal(err)
	}
	got, _ = os.ReadFile(path)
	if string(got) != "old\n" || fileMode(t, path) != 0640 {
		t.Fatalf("snapshot restore = %q mode %o", got, fileMode(t, path))
	}

	newPath := filepath.Join(dir, "new.yaml")
	if err := WriteFileAtomic(newPath, []byte("created\n"), FileDefaults{Mode: 0600, User: "svc", Group: "grp"}, rec.ops()); err != nil {
		t.Fatal(err)
	}
	if fileMode(t, newPath) != 0600 {
		t.Fatalf("new file mode = %o", fileMode(t, newPath))
	}
	last := rec.calls[len(rec.calls)-1]
	if last.uid != 9201 || last.gid != 9202 {
		t.Fatalf("new file chown = %+v", last)
	}
	if err := RestoreFileSnapshot(newPath, FileSnapshot{Existed: false}, FileDefaults{Mode: 0600}, rec.ops()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(newPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rollback of created file left it present: %v", err)
	}

	if err := os.Symlink(path, filepath.Join(dir, "link.yaml")); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadFileSnapshot(filepath.Join(dir, "link.yaml")); !errors.Is(err, ErrUnsafeFile) {
		t.Fatalf("snapshot symlink = %v, want ErrUnsafeFile", err)
	}
	if err := WriteFileAtomic(filepath.Join(dir, "link.yaml"), []byte("x"), FileDefaults{Mode: 0600}, nil); !errors.Is(err, ErrUnsafeFile) {
		t.Fatalf("write symlink = %v, want ErrUnsafeFile", err)
	}
}

func TestAtomicWriteZeroModeForcedOwnerAndRestrictiveForcedModes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "existing.conf")
	if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0000); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	uid, gid, hasOwner := FileOwner(info)
	if !hasOwner {
		t.Fatal("platform did not expose file ownership")
	}
	rec := &recordingOps{}
	// Existing 0000 mode must be preserved exactly rather than widened to defaults.
	if err := WriteFileAtomic(path, []byte("zero-preserved"), FileDefaults{Mode: 0644}, rec.ops()); err != nil {
		t.Fatal(err)
	}
	if perm := fileMode(t, path); perm != 0000 {
		t.Fatalf("existing 0000 mode widened to %o", perm)
	}
	if len(rec.calls) != 1 || rec.calls[0].uid != uid || rec.calls[0].gid != gid {
		t.Fatalf("zero-mode chown = %+v, want preserved owner %d:%d", rec.calls, uid, gid)
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != "zero-preserved" {
		t.Fatalf("content after zero-mode write = %q", got)
	}

	// Forced restrictive state mode applies, but a missing forced owner must
	// preserve the existing owner instead of reverting to the current process.
	rec = &recordingOps{}
	if err := os.Chmod(path, 0666); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileAtomicWithMeta(path, []byte("state"), FileDefaults{Mode: 0644}, &FileMetadata{Mode: 0600}, rec.ops()); err != nil {
		t.Fatal(err)
	}
	if perm := fileMode(t, path); perm != 0600 {
		t.Fatalf("forced restrictive mode = %o, want 0600", perm)
	}
	if len(rec.calls) != 1 || rec.calls[0].uid != uid || rec.calls[0].gid != gid {
		t.Fatalf("forced mode preserved owner chown = %+v, want %d:%d", rec.calls, uid, gid)
	}

	// Explicit zero forced mode (HasMode) must also be honored.
	rec = &recordingOps{}
	if err := WriteFileAtomicWithMeta(path, []byte("explicit-zero"), FileDefaults{Mode: 0644}, &FileMetadata{Mode: 0000, HasMode: true}, rec.ops()); err != nil {
		t.Fatal(err)
	}
	if perm := fileMode(t, path); perm != 0000 {
		t.Fatalf("forced HasMode zero = %o, want 0000", perm)
	}
	if len(rec.calls) != 1 || rec.calls[0].uid != uid || rec.calls[0].gid != gid {
		t.Fatalf("forced zero preserved owner chown = %+v, want %d:%d", rec.calls, uid, gid)
	}

	// New non-state unit-style file uses the default 0644 and unchanged owner.
	newPath := filepath.Join(dir, "new.conf")
	if err := WriteFileAtomic(newPath, []byte("fresh"), FileDefaults{Mode: 0644}, rec.ops()); err != nil {
		t.Fatal(err)
	}
	if perm := fileMode(t, newPath); perm != 0644 {
		t.Fatalf("new default mode = %o, want 0644", perm)
	}
}

func TestBackupAndRestoreFile(t *testing.T) {
	dir := t.TempDir()
	backupDir := filepath.Join(dir, "backups")
	if err := os.MkdirAll(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "server_config.json")
	if err := os.WriteFile(path, []byte("original"), 0640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0640); err != nil {
		t.Fatal(err)
	}
	backup, err := BackupFile(path, backupDir, "server_config.json")
	if err != nil || !backup.Existed || backup.BackupPath == "" {
		t.Fatalf("BackupFile = %+v, %v", backup, err)
	}
	if err := os.WriteFile(path, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := RestoreBackup(backup); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	if string(got) != "original" || fileMode(t, path) != 0640 {
		t.Fatalf("restored = %q mode %o", got, fileMode(t, path))
	}

	missing := filepath.Join(dir, "absent.conf")
	absentBackup, err := BackupFile(missing, backupDir, "absent.conf")
	if err != nil || absentBackup.Existed {
		t.Fatalf("absent BackupFile = %+v, %v", absentBackup, err)
	}
	if err := os.WriteFile(missing, []byte("created"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := RestoreBackup(absentBackup); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("absent restore left file behind: %v", err)
	}
}

type fakeRunner struct {
	mu    sync.Mutex
	calls []string
	fail  bool
}

func (f *fakeRunner) Run(_ context.Context, stdin, name string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	call := name + " " + strings.Join(args, " ")
	if stdin != "" {
		call += " stdin=" + stdin
	}
	f.calls = append(f.calls, call)
	if f.fail {
		return "", errors.New("synthetic failure")
	}
	if name == "systemctl" && len(args) >= 2 && args[0] == "is-active" {
		return "active\n", nil
	}
	return "ok\n", nil
}

func TestExecRunnerAndSystemdOperations(t *testing.T) {
	out, err := ExecRunner{}.Run(context.Background(), "hello\n", "sh", "-c", "cat; echo world")
	if err != nil || out != "hello\nworld" {
		t.Fatalf("ExecRunner stdin/output = %q, %v", out, err)
	}
	_, err = ExecRunner{}.Run(context.Background(), "", "sh", "-c", "echo boom >&2; exit 7")
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("ExecRunner failure = %v", err)
	}

	runner := &fakeRunner{}
	systemd := NewSystemd(runner, "systemctl")
	active, err := systemd.IsActive(context.Background(), "mita")
	if err != nil || !active {
		t.Fatalf("IsActive = %v, %v", active, err)
	}
	if err := systemd.Start(context.Background(), "u1"); err != nil {
		t.Fatal(err)
	}
	if err := systemd.Stop(context.Background(), "u1"); err != nil {
		t.Fatal(err)
	}
	if err := systemd.Restart(context.Background(), "u1"); err != nil {
		t.Fatal(err)
	}
	if err := systemd.Enable(context.Background(), "u1"); err != nil {
		t.Fatal(err)
	}
	if err := systemd.DaemonReload(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"systemctl is-active mita",
		"systemctl start u1",
		"systemctl stop u1",
		"systemctl restart u1",
		"systemctl enable u1",
		"systemctl daemon-reload",
	}
	if !reflect.DeepEqual(runner.calls, want) {
		t.Fatalf("systemd calls = %#v, want %#v", runner.calls, want)
	}
	runner.fail = true
	if err := systemd.Restart(context.Background(), "u1"); err == nil {
		t.Fatal("systemd failure not propagated")
	}
	empty := &Systemd{}
	if err := empty.EnsureBinary(); err == nil {
		t.Fatal("EnsureBinary accepted empty binary")
	}
}

func fileMode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}
