package lock

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCanonicalPathAndAliasLocking(t *testing.T) {
	dir := t.TempDir()
	realDir := filepath.Join(dir, "real")
	if err := os.MkdirAll(realDir, 0700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(realDir, "server_config.json")
	if err := os.WriteFile(target, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	linkFile := filepath.Join(dir, "alias.json")
	if err := os.Symlink(target, linkFile); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(dir, "alias-dir")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatal(err)
	}
	dirAlias := filepath.Join(linkDir, "server_config.json")

	canonical, err := CanonicalPath(target)
	if err != nil {
		t.Fatal(err)
	}
	for _, alias := range []string{linkFile, dirAlias, filepath.Join(realDir, "sub", "..", "server_config.json")} {
		got, err := CanonicalPath(alias)
		if err != nil {
			t.Fatalf("CanonicalPath(%q): %v", alias, err)
		}
		if got != canonical {
			t.Fatalf("CanonicalPath(%q) = %q, want %q", alias, got, canonical)
		}
	}

	held, err := Acquire(context.Background(), target)
	if err != nil {
		t.Fatal(err)
	}
	for _, alias := range []string{linkFile, dirAlias} {
		if _, err := TryAcquire(alias); !errors.Is(err, ErrBusy) {
			t.Fatalf("TryAcquire(%q) while held = %v, want ErrBusy", alias, err)
		}
	}
	if ok, err := IsHeld(target); err != nil || !ok {
		t.Fatalf("IsHeld while held = %v, %v", ok, err)
	}
	if err := held.Release(); err != nil {
		t.Fatal(err)
	}
	heldAlias, err := TryAcquire(linkFile)
	if err != nil {
		t.Fatalf("TryAcquire alias after release: %v", err)
	}
	if err := heldAlias.Release(); err != nil {
		t.Fatal(err)
	}
	if ok, err := IsHeld(target); err != nil || ok {
		t.Fatalf("IsHeld after release = %v, %v", ok, err)
	}
}

func TestEnsureParentDirSafeCreationAndFailures(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "fresh", "etc", "amnezia", "amneziawg", "awg0.conf")
	if err := EnsureParentDir(target, 0700); err != nil {
		t.Fatalf("EnsureParentDir nested: %v", err)
	}
	info, err := os.Lstat(filepath.Dir(target))
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm() != 0700 {
		t.Fatalf("prepared parent = %v, %v; want real 0700 dir", info, err)
	}

	blocker := filepath.Join(root, "not-a-dir")
	if err := os.WriteFile(blocker, []byte("file"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := EnsureParentDir(filepath.Join(blocker, "child", "awg0.conf"), 0700); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("EnsureParentDir through file = %v, want ErrUnsafe", err)
	}
	if err := EnsureParentDir("", 0700); !errors.Is(err, ErrEmptyPath) {
		t.Fatalf("EnsureParentDir empty = %v, want ErrEmptyPath", err)
	}
}

func TestLockSubprocessExclusion(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "server_config.json")
	if err := os.WriteFile(target, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(dir, "alias.json")
	if err := os.Symlink(target, alias); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestLockHelperProcess$")
	cmd.Env = append(os.Environ(), "AVARI_LOCK_HELPER=1", "AVARI_LOCK_HELPER_PATH="+target)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	}()
	lineCh := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		line, err := bufio.NewReader(stdout).ReadString('\n')
		if err != nil {
			errCh <- err
			return
		}
		lineCh <- strings.TrimSpace(line)
	}()
	select {
	case line := <-lineCh:
		if line != "LOCKED" {
			t.Fatalf("helper line = %q, want LOCKED", line)
		}
	case err := <-errCh:
		t.Fatalf("helper did not signal lock: %v (stderr %s)", err, stderr.String())
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for helper lock")
	}
	if _, err := TryAcquire(target); !errors.Is(err, ErrBusy) {
		t.Fatalf("parent TryAcquire while child holds lock = %v, want ErrBusy", err)
	}
	if _, err := TryAcquire(alias); !errors.Is(err, ErrBusy) {
		t.Fatalf("parent TryAcquire alias while child holds lock = %v, want ErrBusy", err)
	}
	if _, err := stdin.Write([]byte("release\n")); err != nil {
		t.Fatal(err)
	}
	waitCh := make(chan error, 1)
	go func() { waitCh <- cmd.Wait() }()
	select {
	case err := <-waitCh:
		if err != nil {
			t.Fatalf("helper exit: %v (stderr %s)", err, stderr.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for helper exit")
	}
	held, err := TryAcquire(target)
	if err != nil {
		t.Fatalf("parent TryAcquire after child exit: %v", err)
	}
	if err := held.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestLockHelperProcess(t *testing.T) {
	if os.Getenv("AVARI_LOCK_HELPER") != "1" {
		return
	}
	path := os.Getenv("AVARI_LOCK_HELPER_PATH")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	held, err := Acquire(ctx, path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	fmt.Fprintln(os.Stdout, "LOCKED")
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	_ = held.Release()
	os.Exit(0)
}

func TestLockFailureCleanupAndReleaseRestoration(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "server_config.json")
	if err := os.WriteFile(target, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	lockPath := target + ".lock"
	if err := os.Symlink(filepath.Join(dir, "foreign"), lockPath); err != nil {
		t.Fatal(err)
	}
	if _, err := TryAcquire(target); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("TryAcquire over symlink lock = %v, want ErrUnsafe", err)
	}
	if err := os.Remove(lockPath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lockPath, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := TryAcquire(target); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("TryAcquire over 0644 lock = %v, want ErrUnsafe", err)
	}
	if err := os.Chmod(lockPath, 0600); err != nil {
		t.Fatal(err)
	}

	held, err := Acquire(context.Background(), target)
	if err != nil {
		t.Fatalf("Acquire after failed attempts: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := Acquire(ctx, target); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("contended Acquire = %v, want deadline exceeded", err)
	}
	if err := held.Release(); err != nil {
		t.Fatal(err)
	}
	if err := held.Release(); err != nil {
		t.Fatalf("second Release = %v", err)
	}
	restored, err := TryAcquire(target)
	if err != nil {
		t.Fatalf("TryAcquire after release restoration: %v", err)
	}
	if err := restored.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestExplicitLockFileAndSuffixIsolation(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "state.json")
	first, err := TryAcquire(target)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := TryAcquire(target, WithSuffix(".operation.lock")); err != nil {
		t.Fatalf("distinct suffix should not contend: %v", err)
	} else {
		_ = second.Release()
	}
	operationLock := target + ".operation.lock"
	held, err := TryAcquireFile(operationLock)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := TryAcquireFile(operationLock); !errors.Is(err, ErrBusy) {
		t.Fatalf("explicit lock contention = %v, want ErrBusy", err)
	}
	_ = held.Release()
	_ = first.Release()
	linkDir := filepath.Join(dir, "state-dir")
	realDir := filepath.Join(dir, "real-dir")
	if err := os.MkdirAll(realDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatal(err)
	}
	aliasLock := filepath.Join(linkDir, "state.json.operation.lock")
	heldAlias, err := TryAcquireFile(aliasLock)
	if err != nil {
		t.Fatalf("explicit alias lock after parent symlink resolution: %v", err)
	}
	canonicalLock, err := CanonicalPath(realDir)
	if err != nil {
		t.Fatal(err)
	}
	if heldAlias.Path() != filepath.Join(canonicalLock, "state.json.operation.lock") {
		t.Fatalf("explicit alias lock path = %q", heldAlias.Path())
	}
	_ = heldAlias.Release()
	badLink := filepath.Join(dir, "bad.operation.lock")
	if err := os.Symlink(target, badLink); err != nil {
		t.Fatal(err)
	}
	if _, err := TryAcquireFile(badLink); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("symlink explicit lock = %v, want ErrUnsafe", err)
	}
}
