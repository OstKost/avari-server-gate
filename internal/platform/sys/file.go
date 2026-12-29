// Package sys centralizes file, command and systemd primitives shared by the
// legacy node controllers and credential adapters.
package sys

import (
	"errors"
	"fmt"
	"io"
	"os"
	osuser "os/user"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

const (
	maxSnapshotBytes = 1 << 20
	defaultFileMode  = 0600
)

var (
	ErrUnsafeFile   = errors.New("unsafe file")
	ErrFileTooLarge = errors.New("file exceeds size limit")
)

// FileMetadata captures the mode and, when available, owner of a regular file.
// HasMode distinguishes an explicit 0000 mode from an unspecified zero value.
type FileMetadata struct {
	Mode     os.FileMode
	UID      int
	GID      int
	HasOwner bool
	HasMode  bool
	// NoOwner explicitly means ownership is unknown and must not inherit the
	// existing target owner (used by restore of ownerless legacy backups).
	NoOwner bool
}

// FileDefaults describes metadata for a newly created file. Existing files
// keep their current metadata unless a forced metadata value is supplied.
type FileDefaults struct {
	Mode  os.FileMode
	User  string
	Group string
}

// FileSnapshot is the in-memory backup of one regular file.
type FileSnapshot struct {
	Data    []byte
	Existed bool
	Meta    FileMetadata
}

// FileOps makes ownership lookup and chown injectable for tests running
// without privileged accounts.
type FileOps struct {
	Chown           func(path string, uid, gid int) error
	LookupUserGroup func(user, group string) (uid, gid int, err error)
}

// Backup is a durable on-disk backup with the original path and metadata.
type Backup struct {
	OriginalPath string
	BackupPath   string
	Mode         os.FileMode
	Uid          int
	Gid          int
	HasOwner     bool
	Existed      bool
}

func defaultChown(path string, uid, gid int) error {
	if info, err := os.Lstat(path); err == nil {
		if curUID, curGID, ok := FileOwner(info); ok && curUID == uid && curGID == gid {
			return nil
		}
	}
	return os.Chown(path, uid, gid)
}

func defaultLookupUserGroup(userName, groupName string) (int, int, error) {
	u, err := osuser.Lookup(userName)
	if err != nil {
		return 0, 0, err
	}
	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return 0, 0, err
	}
	gid := 0
	if groupName != "" {
		g, err := osuser.LookupGroup(groupName)
		if err != nil {
			return 0, 0, err
		}
		gid, err = strconv.Atoi(g.Gid)
		if err != nil {
			return 0, 0, err
		}
	} else {
		gid, err = strconv.Atoi(u.Gid)
		if err != nil {
			return 0, 0, err
		}
	}
	return uid, gid, nil
}

// LookupUserGroup resolves account names using the host account database.
func LookupUserGroup(user, group string) (int, int, error) {
	return defaultLookupUserGroup(user, group)
}

// ResolveFileOps fills nil callbacks with production defaults.
func ResolveFileOps(ops *FileOps) *FileOps {
	if ops == nil {
		return &FileOps{Chown: defaultChown, LookupUserGroup: defaultLookupUserGroup}
	}
	resolved := *ops
	if resolved.Chown == nil {
		resolved.Chown = defaultChown
	}
	if resolved.LookupUserGroup == nil {
		resolved.LookupUserGroup = defaultLookupUserGroup
	}
	return &resolved
}

// FileOwner extracts UID/GID from os.FileInfo where supported.
func FileOwner(info os.FileInfo) (int, int, bool) {
	if info == nil {
		return 0, 0, false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st == nil {
		return 0, 0, false
	}
	return int(st.Uid), int(st.Gid), true
}

// MetadataFromInfo captures mode and owner from os.FileInfo.
func MetadataFromInfo(info os.FileInfo) FileMetadata {
	meta := FileMetadata{Mode: info.Mode().Perm(), HasMode: true}
	if uid, gid, ok := FileOwner(info); ok {
		meta.UID = uid
		meta.GID = gid
		meta.HasOwner = true
	}
	return meta
}

// LstatRegular returns metadata for an existing regular non-symlink file. A
// missing file is reported as existed=false without error.
func LstatRegular(path string) (os.FileInfo, bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, false, ErrUnsafeFile
	}
	return info, true, nil
}

func lstatRegular(path string) (os.FileInfo, bool, error) {
	return LstatRegular(path)
}

// ReadFileSnapshot reads one regular non-symlink file up to 1 MiB.
func ReadFileSnapshot(path string) (FileSnapshot, error) {
	return ReadFileSnapshotLimit(path, maxSnapshotBytes)
}

// ReadFileSnapshotLimit reads one regular non-symlink file up to limit bytes.
func ReadFileSnapshotLimit(path string, limit int64) (FileSnapshot, error) {
	if limit <= 0 {
		limit = maxSnapshotBytes
	}
	info, existed, err := lstatRegular(path)
	if err != nil {
		return FileSnapshot{}, err
	}
	if !existed {
		return FileSnapshot{}, nil
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return FileSnapshot{}, ErrUnsafeFile
		}
		return FileSnapshot{}, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return FileSnapshot{}, ErrUnsafeFile
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return FileSnapshot{}, err
	}
	if int64(len(data)) > limit {
		return FileSnapshot{}, ErrFileTooLarge
	}
	return FileSnapshot{Data: data, Existed: true, Meta: MetadataFromInfo(info)}, nil
}

// ReadFile returns data and whether the file existed.
func ReadFile(path string) ([]byte, bool, error) {
	snap, err := ReadFileSnapshot(path)
	if err != nil {
		return nil, false, err
	}
	return snap.Data, snap.Existed, nil
}

// WriteAll writes the full slice or returns an error.
func WriteAll(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}

// SyncDirectory fsyncs a directory after atomic renames/unlinks.
func SyncDirectory(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

// WriteTempFile creates a durable temporary file in dir using pattern, mode
// and fsync, returning its path. The caller owns cleanup.
func WriteTempFile(dir, pattern string, data []byte, mode os.FileMode) (string, error) {
	if mode == 0 {
		mode = defaultFileMode
	}
	file, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", err
	}
	name := file.Name()
	cleanup := func() { _ = os.Remove(name) }
	if err := file.Chmod(mode.Perm()); err != nil {
		_ = file.Close()
		cleanup()
		return "", err
	}
	if err := WriteAll(file, data); err != nil {
		_ = file.Close()
		cleanup()
		return "", err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		cleanup()
		return "", err
	}
	if err := file.Close(); err != nil {
		cleanup()
		return "", err
	}
	return name, nil
}

// WriteFileAtomic writes data atomically while preserving existing permissions
// and ownership, or applying defaults for a new file.
func WriteFileAtomic(path string, data []byte, defaults FileDefaults, ops *FileOps) error {
	return WriteFileAtomicWithMeta(path, data, defaults, nil, ops)
}

// WriteFileAtomicWithMeta is WriteFileAtomic with optional forced metadata.
func WriteFileAtomicWithMeta(path string, data []byte, defaults FileDefaults, forced *FileMetadata, ops *FileOps) error {
	ops = ResolveFileOps(ops)
	if defaults.Mode == 0 {
		defaults.Mode = defaultFileMode
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return ErrUnsafeFile
	}
	info, existed, err := lstatRegular(path)
	if err != nil {
		return err
	}
	var existing FileMetadata
	if existed {
		existing = MetadataFromInfo(info)
	}
	var target FileMetadata
	switch {
	case forced != nil:
		target = *forced
		if !target.HasOwner && !target.NoOwner && existed && existing.HasOwner {
			target.UID = existing.UID
			target.GID = existing.GID
			target.HasOwner = true
		}
		if !target.HasMode && target.Mode == 0 {
			if existed {
				target.Mode = existing.Mode
			} else {
				target.Mode = defaults.Mode
			}
			target.HasMode = true
		}
	case existed:
		target = existing
	default:
		target = FileMetadata{Mode: defaults.Mode, HasMode: true}
		if defaults.User != "" {
			uid, gid, lookupErr := ops.LookupUserGroup(defaults.User, defaults.Group)
			if lookupErr == nil {
				target.UID = uid
				target.GID = gid
				target.HasOwner = true
			}
		}
	}
	file, err := os.CreateTemp(dir, ".avari-credential-*")
	if err != nil {
		return err
	}
	tmp := file.Name()
	defer os.Remove(tmp)
	if err := WriteAll(file, data); err != nil {
		_ = file.Close()
		return err
	}
	if target.HasOwner {
		if err := ops.Chown(tmp, target.UID, target.GID); err != nil {
			_ = file.Close()
			return err
		}
	}
	if err := file.Chmod(target.Mode.Perm()); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	return SyncDirectory(dir)
}

// RestoreFileSnapshot restores a previous snapshot, removing a newly created
// file if it did not exist before the operation.
func RestoreFileSnapshot(path string, snap FileSnapshot, defaults FileDefaults, ops *FileOps) error {
	if snap.Existed {
		meta := snap.Meta
		return WriteFileAtomicWithMeta(path, snap.Data, defaults, &meta, ops)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// readRegularFileBytes reads a regular non-symlink file with O_NOFOLLOW and a
// same-file verification, returning existed=false for a missing path.
func readRegularFileBytes(path string) ([]byte, os.FileInfo, bool, error) {
	info, existed, err := lstatRegular(path)
	if err != nil {
		return nil, nil, false, err
	}
	if !existed {
		return nil, nil, false, nil
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return nil, nil, false, ErrUnsafeFile
		}
		return nil, nil, false, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return nil, nil, false, ErrUnsafeFile
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, nil, false, err
	}
	return data, info, true, nil
}

func createBackupFileExclusive(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = file.Close()
			_ = os.Remove(path)
		}
	}()
	if err := file.Chmod(0600); err != nil {
		return err
	}
	if err := WriteAll(file, data); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// BackupFile writes a timestamped private (0600) copy of srcPath into
// backupDir and records its original metadata. The source must be a regular
// non-symlink file; the backup is created exclusively with O_EXCL|O_NOFOLLOW.
func BackupFile(srcPath, backupDir, prefix string) (*Backup, error) {
	if prefix == "" || prefix == "." || prefix == ".." || filepath.Base(prefix) != prefix {
		return nil, ErrUnsafeFile
	}
	data, info, existed, err := readRegularFileBytes(srcPath)
	if err != nil {
		return nil, err
	}
	if !existed {
		return &Backup{OriginalPath: srcPath, Existed: false}, nil
	}
	dirInfo, err := os.Lstat(backupDir)
	if err != nil {
		return nil, err
	}
	if dirInfo.Mode()&os.ModeSymlink != 0 || !dirInfo.IsDir() {
		return nil, ErrUnsafeFile
	}
	backup := &Backup{
		OriginalPath: srcPath,
		Mode:         info.Mode(),
		Existed:      true,
	}
	if uid, gid, ok := FileOwner(info); ok {
		backup.Uid = uid
		backup.Gid = gid
		backup.HasOwner = true
	}
	var backupPath string
	var createErr error
	for attempt := 0; attempt < 100; attempt++ {
		timestamp := time.Now().UTC().Add(time.Duration(attempt) * time.Microsecond).Format("20060102_150405.000000")
		backupPath = filepath.Join(backupDir, fmt.Sprintf("%s.bak.%s", prefix, timestamp))
		createErr = createBackupFileExclusive(backupPath, data)
		if createErr == nil {
			break
		}
		if !errors.Is(createErr, os.ErrExist) {
			return nil, createErr
		}
	}
	if createErr != nil {
		return nil, createErr
	}
	if err := SyncDirectory(backupDir); err != nil {
		_ = os.Remove(backupPath)
		return nil, err
	}
	backup.BackupPath = backupPath
	return backup, nil
}

// RestoreBackup restores a file from BackupFile with original bytes, mode and
// owner. A file that did not exist before backup is removed.
func RestoreBackup(backup *Backup) error {
	return RestoreBackupWithOps(backup, nil)
}

// RestoreBackupWithOps restores a file using injected ownership operations.
// HasOwner=true preserves explicit UID/GID 0:0; zero values without HasOwner
// mean ownership is unknown and no chown is attempted. Nonzero legacy fields
// without HasOwner are still treated as a known owner for compatibility.
func RestoreBackupWithOps(backup *Backup, ops *FileOps) error {
	if backup == nil {
		return nil
	}
	if !backup.Existed {
		if err := os.Remove(backup.OriginalPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	data, _, existed, err := readRegularFileBytes(backup.BackupPath)
	if err != nil {
		return err
	}
	if !existed {
		return &os.PathError{Op: "open", Path: backup.BackupPath, Err: os.ErrNotExist}
	}
	meta := FileMetadata{Mode: backup.Mode.Perm(), HasMode: true}
	if backup.HasOwner || backup.Uid != 0 || backup.Gid != 0 {
		meta.UID, meta.GID, meta.HasOwner = backup.Uid, backup.Gid, true
	} else {
		meta.NoOwner = true
	}
	return WriteFileAtomicWithMeta(backup.OriginalPath, data, FileDefaults{Mode: meta.Mode}, &meta, ops)
}
