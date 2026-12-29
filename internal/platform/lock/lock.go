// Package lock provides one mutex per canonical file path. It combines an
// in-process semaphore with an advisory flock on a sibling lock file so that
// goroutines and separate CLI/daemon processes serialize on the same target.
package lock

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

var (
	ErrBusy      = errors.New("file lock busy")
	ErrUnsafe    = errors.New("unsafe lock file")
	ErrEmptyPath = errors.New("empty lock path")
)

const (
	defaultSuffix = ".lock"
	defaultMode   = 0600
	waitInterval  = 10 * time.Millisecond
	maxLinkDepth  = 40
)

type options struct {
	suffix string
	mode   os.FileMode
}

// Option customizes lock acquisition.
type Option func(*options)

// WithSuffix changes the suffix appended to the canonical target path for the
// lock file. The default is ".lock".
func WithSuffix(suffix string) Option {
	return func(o *options) {
		if suffix != "" {
			o.suffix = suffix
		}
	}
}

// WithMode sets the lock file permission bits. The default is 0600 and
// existing lock files with a different mode are rejected as unsafe.
func WithMode(mode os.FileMode) Option {
	return func(o *options) {
		if mode != 0 {
			o.mode = mode.Perm()
		}
	}
}

func resolveOptions(opts []Option) options {
	o := options{suffix: defaultSuffix, mode: defaultMode}
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	if o.suffix == "" {
		o.suffix = defaultSuffix
	}
	if o.mode == 0 {
		o.mode = defaultMode
	}
	return o
}

// EnsureParentDir creates the canonical parent directory of targetPath when it
// is missing. Existing components must be real directories (no symlink or file
// in place of a directory); missing components are created without following
// symlinks and receive perm.
func EnsureParentDir(targetPath string, perm os.FileMode) error {
	if targetPath == "" {
		return ErrEmptyPath
	}
	if perm == 0 {
		perm = 0755
	}
	canonical, err := CanonicalPath(targetPath)
	if err != nil {
		return err
	}
	return ensureDirChain(filepath.Dir(canonical), perm.Perm())
}

func ensureDirChain(dir string, perm os.FileMode) error {
	if dir == "" {
		return ErrEmptyPath
	}
	var missing []string
	current := dir
	for {
		info, err := os.Lstat(current)
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
				return fmt.Errorf("%w: parent path is not a real directory", ErrUnsafe)
			}
			break
		}
		if !errors.Is(err, os.ErrNotExist) {
			if errors.Is(err, syscall.ENOTDIR) {
				return fmt.Errorf("%w: parent path is not a real directory", ErrUnsafe)
			}
			return err
		}
		parent := filepath.Dir(current)
		if parent == current {
			return err
		}
		missing = append(missing, filepath.Base(current))
		current = parent
	}
	for i := len(missing) - 1; i >= 0; i-- {
		next := filepath.Join(current, missing[i])
		if err := os.Mkdir(next, perm); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		info, err := os.Lstat(next)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return fmt.Errorf("%w: parent path is not a real directory", ErrUnsafe)
		}
		current = next
	}
	return nil
}

// CanonicalPath resolves relative components and symlinks for path while still
// supporting paths whose target (or parent) does not exist yet. The returned
// path is absolute and cleaned.
func CanonicalPath(path string) (string, error) {
	if path == "" {
		return "", ErrEmptyPath
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	resolved, err := resolvePath(abs, 0)
	if err != nil {
		return "", err
	}
	return filepath.Clean(resolved), nil
}

func resolvePath(path string, depth int) (string, error) {
	if depth > maxLinkDepth {
		return "", fmt.Errorf("%w: too many symlink levels", ErrUnsafe)
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return filepath.Clean(resolved), nil
	}
	info, lerr := os.Lstat(path)
	if lerr == nil && info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(path)
		if err != nil {
			return "", err
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(path), target)
		}
		return resolvePath(filepath.Clean(target), depth+1)
	}
	parent := filepath.Dir(path)
	if parent == path {
		return filepath.Clean(path), nil
	}
	resolvedParent, err := resolvePath(parent, depth)
	if err != nil {
		return "", err
	}
	return filepath.Join(resolvedParent, filepath.Base(path)), nil
}

// canonicalLockFile canonicalizes the directory of an explicit lock file and
// rejects a symlink at the lock path itself.
func canonicalLockFile(lockPath string) (string, error) {
	if lockPath == "" {
		return "", ErrEmptyPath
	}
	abs, err := filepath.Abs(lockPath)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	if info, err := os.Lstat(abs); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return "", ErrUnsafe
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	parent, err := CanonicalPath(filepath.Dir(abs))
	if err != nil {
		return "", err
	}
	return filepath.Join(parent, filepath.Base(abs)), nil
}

type pathGate struct {
	sem  chan struct{}
	refs int
}

var gates = struct {
	sync.Mutex
	entries map[string]*pathGate
}{entries: make(map[string]*pathGate)}

func newGateLocked(key string) *pathGate {
	if gate, ok := gates.entries[key]; ok {
		return gate
	}
	gate := &pathGate{sem: make(chan struct{}, 1)}
	gate.sem <- struct{}{}
	gates.entries[key] = gate
	return gate
}

func acquireInProcess(ctx context.Context, key string) (func(), error) {
	if ctx == nil {
		ctx = context.Background()
	}
	gates.Lock()
	gate := newGateLocked(key)
	gate.refs++
	gates.Unlock()
	release := func() {
		gate.sem <- struct{}{}
		releaseGateRef(key, gate)
	}
	select {
	case <-gate.sem:
		return release, nil
	default:
	}
	select {
	case <-ctx.Done():
		releaseGateRef(key, gate)
		return nil, ctx.Err()
	case <-gate.sem:
		return release, nil
	}
}

func tryAcquireInProcess(key string) (func(), bool) {
	gates.Lock()
	gate := newGateLocked(key)
	gate.refs++
	gates.Unlock()
	select {
	case <-gate.sem:
		return func() {
			gate.sem <- struct{}{}
			releaseGateRef(key, gate)
		}, true
	default:
		releaseGateRef(key, gate)
		return nil, false
	}
}

func releaseGateRef(key string, gate *pathGate) {
	gates.Lock()
	defer gates.Unlock()
	gate.refs--
	if gate.refs == 0 && gates.entries[key] == gate {
		delete(gates.entries, key)
	}
}

func inProcessHeld(key string) bool {
	gates.Lock()
	defer gates.Unlock()
	gate, ok := gates.entries[key]
	if !ok {
		return false
	}
	select {
	case token := <-gate.sem:
		gate.sem <- token
		return false
	default:
		return true
	}
}

func openLockFile(path string, mode os.FileMode) (*os.File, error) {
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Mode().Perm() != mode {
			return nil, ErrUnsafe
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, mode)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return nil, ErrUnsafe
		}
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != mode {
		_ = file.Close()
		return nil, ErrUnsafe
	}
	return file, nil
}

func tryFlock(file *os.File) (bool, error) {
	err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
		return false, nil
	}
	return false, err
}

// Lock is an acquired canonical-path lock. Release is idempotent.
type Lock struct {
	lockPath      string
	file          *os.File
	releaseInProc func()
	once          sync.Once
	releaseErr    error
}

// Path returns the lock file path used for this lock.
func (l *Lock) Path() string {
	if l == nil {
		return ""
	}
	return l.lockPath
}

// Release unlocks both the file lock and the in-process gate.
func (l *Lock) Release() error {
	if l == nil {
		return nil
	}
	l.once.Do(func() {
		var errs []error
		if l.file != nil {
			if err := syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN); err != nil {
				errs = append(errs, err)
			}
			if err := l.file.Close(); err != nil {
				errs = append(errs, err)
			}
			l.file = nil
		}
		if l.releaseInProc != nil {
			l.releaseInProc()
			l.releaseInProc = nil
		}
		l.releaseErr = errors.Join(errs...)
	})
	return l.releaseErr
}

func acquireCanonical(ctx context.Context, lockPath string, mode os.FileMode, blocking bool) (*Lock, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if blocking {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}
	}
	var (
		releaseInProc func()
		err           error
	)
	if blocking {
		releaseInProc, err = acquireInProcess(ctx, lockPath)
		if err != nil {
			return nil, err
		}
	} else {
		var ok bool
		releaseInProc, ok = tryAcquireInProcess(lockPath)
		if !ok {
			return nil, ErrBusy
		}
	}
	file, err := openLockFile(lockPath, mode)
	if err != nil {
		releaseInProc()
		return nil, err
	}
	for {
		ok, err := tryFlock(file)
		if err != nil {
			_ = file.Close()
			releaseInProc()
			return nil, err
		}
		if ok {
			return &Lock{lockPath: lockPath, file: file, releaseInProc: releaseInProc}, nil
		}
		if !blocking {
			_ = file.Close()
			releaseInProc()
			return nil, ErrBusy
		}
		select {
		case <-ctx.Done():
			_ = file.Close()
			releaseInProc()
			return nil, ctx.Err()
		case <-time.After(waitInterval):
		}
	}
}

// Acquire blocks until it owns both the in-process gate and file lock for the
// canonical target path plus suffix.
func Acquire(ctx context.Context, targetPath string, opts ...Option) (*Lock, error) {
	canonical, err := CanonicalPath(targetPath)
	if err != nil {
		return nil, err
	}
	o := resolveOptions(opts)
	return acquireCanonical(ctx, canonical+o.suffix, o.mode, true)
}

// TryAcquire acquires without waiting. It returns ErrBusy when another writer
// owns the canonical target.
func TryAcquire(targetPath string, opts ...Option) (*Lock, error) {
	canonical, err := CanonicalPath(targetPath)
	if err != nil {
		return nil, err
	}
	o := resolveOptions(opts)
	return acquireCanonical(context.Background(), canonical+o.suffix, o.mode, false)
}

// AcquireFile locks an explicit lock file path (for example an operation lock).
// Its parent directory is canonicalized; the lock file itself may not be a
// symlink.
func AcquireFile(ctx context.Context, lockPath string, opts ...Option) (*Lock, error) {
	canonical, err := canonicalLockFile(lockPath)
	if err != nil {
		return nil, err
	}
	o := resolveOptions(opts)
	return acquireCanonical(ctx, canonical, o.mode, true)
}

// TryAcquireFile is the non-blocking variant of AcquireFile.
func TryAcquireFile(lockPath string, opts ...Option) (*Lock, error) {
	canonical, err := canonicalLockFile(lockPath)
	if err != nil {
		return nil, err
	}
	o := resolveOptions(opts)
	return acquireCanonical(context.Background(), canonical, o.mode, false)
}

// IsHeld reports whether another owner holds the canonical target lock. It does
// not create a missing lock file.
func IsHeld(targetPath string, opts ...Option) (bool, error) {
	canonical, err := CanonicalPath(targetPath)
	if err != nil {
		return false, err
	}
	o := resolveOptions(opts)
	return IsHeldFile(canonical + o.suffix)
}

// IsHeldFile reports whether an explicit lock file is currently held.
func IsHeldFile(lockPath string) (bool, error) {
	canonical, err := canonicalLockFile(lockPath)
	if err != nil {
		return false, err
	}
	if inProcessHeld(canonical) {
		return true, nil
	}
	info, err := os.Lstat(canonical)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Mode().Perm() != defaultMode {
		return false, ErrUnsafe
	}
	file, err := os.OpenFile(canonical, os.O_RDWR|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return false, err
	}
	defer file.Close()
	ok, err := tryFlock(file)
	if err != nil {
		return false, err
	}
	if !ok {
		return true, nil
	}
	_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
	return false, nil
}
