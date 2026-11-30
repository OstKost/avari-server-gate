package service

// Self-update for the installed avari-server-gate binary.
//
// The update is deliberately admin-initiated: a VPN management daemon must not
// replace itself on a timer. The flow mirrors the Hysteria installer: download
// to a temporary file on the same filesystem, verify SHA-256, verify that the
// new binary actually runs, snapshot the previous binary, atomically rename,
// restart the systemd unit and roll back when the unit does not come up.

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultSelfUpdateManifest points at the public release portal. The URL
	// can be overridden for staging with the --manifest-url flag.
	DefaultSelfUpdateManifest = "https://github.com/OstKost/avari-server-gate/releases/latest/download/latest-avari-server-gate.json"
	SelfUpdateServiceUnit     = "avari-server-gate.service"
)

var (
	ErrSelfUpdateNotNewer   = errors.New("self-update: the advertised version is not newer")
	ErrSelfUpdateHash       = errors.New("self-update: sha256 mismatch")
	ErrSelfUpdateManifest   = errors.New("self-update: invalid manifest")
	ErrSelfUpdateVerify     = errors.New("self-update: the new binary failed its self-check")
	ErrSelfUpdateIncomplete = errors.New("self-update: rollback incomplete")
)

// SelfUpdateManifest is published as latest-avari-server-gate.json in the release assets.
type SelfUpdateManifest struct {
	Version string `json:"version"`
	URL     string `json:"url"`
	SHA256  string `json:"sha256"`
	Notes   string `json:"notes"`
}

// SelfUpdater performs checks and installs for one binary path.
type SelfUpdater struct {
	CurrentVersion string
	ManifestURL    string
	BinaryPath     string
	HTTPClient     *http.Client

	// Restart replaces the default `systemctl restart avari-server-gate.service`
	// (tests inject a no-op).
	Restart func(ctx context.Context) error
	// Verify replaces the default `<new binary> version` self-check.
	Verify func(ctx context.Context, path string) error

	// allowHTTP exists only for tests: the production paths always require
	// https, and a loopback httptest server cannot speak TLS.
	allowHTTP bool
}

func NewSelfUpdater(currentVersion, binaryPath string) *SelfUpdater {
	return &SelfUpdater{
		CurrentVersion: currentVersion,
		ManifestURL:    DefaultSelfUpdateManifest,
		BinaryPath:     binaryPath,
		HTTPClient:     &http.Client{Timeout: 90 * time.Second},
	}
}

// Check fetches the manifest and reports whether it advertises a newer build.
func (u *SelfUpdater) Check(ctx context.Context) (*SelfUpdateManifest, bool, error) {
	if u.ManifestURL == "" {
		u.ManifestURL = DefaultSelfUpdateManifest
	}
	parsed, err := url.Parse(u.ManifestURL)
	if err != nil || !u.schemeAllowed(parsed) {
		return nil, false, fmt.Errorf("%w: manifest URL must use https", ErrSelfUpdateManifest)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.ManifestURL, nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("User-Agent", "avari-server-gate-self-update")
	resp, err := u.httpClient().Do(req)
	if err != nil {
		return nil, false, fmt.Errorf("self-update: manifest request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, false, fmt.Errorf("self-update: manifest returned HTTP %d", resp.StatusCode)
	}
	var manifest SelfUpdateManifest
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&manifest); err != nil {
		return nil, false, fmt.Errorf("%w: %v", ErrSelfUpdateManifest, err)
	}
	if err := u.validateManifest(&manifest); err != nil {
		return nil, false, err
	}
	return &manifest, compareVersions(manifest.Version, u.CurrentVersion) > 0, nil
}

// Apply installs the advertised build, restarts the unit and rolls back on
// failure. It returns the path of the previous binary kept for manual recovery.
func (u *SelfUpdater) Apply(ctx context.Context, manifest *SelfUpdateManifest) (string, error) {
	if u.BinaryPath == "" {
		exe, err := os.Executable()
		if err != nil {
			return "", err
		}
		u.BinaryPath = exe
	}
	if err := u.validateManifest(manifest); err != nil {
		return "", err
	}
	if compareVersions(manifest.Version, u.CurrentVersion) <= 0 {
		return "", ErrSelfUpdateNotNewer
	}

	dir := filepath.Dir(u.BinaryPath)
	tmp, err := os.CreateTemp(dir, ".avari-server-gate-update-*")
	if err != nil {
		return "", fmt.Errorf("self-update: cannot create a temporary file next to the binary: %w", err)
	}
	tmpPath := tmp.Name()
	cleanupTemp := func() {
		tmp.Close()
		os.Remove(tmpPath)
	}

	digest, err := u.download(ctx, manifest.URL, tmp)
	if err != nil {
		cleanupTemp()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpPath)
		return "", err
	}
	want, _ := hex.DecodeString(strings.ToLower(manifest.SHA256))
	if !equalBytes(digest, want) {
		os.Remove(tmpPath)
		return "", ErrSelfUpdateHash
	}
	if strings.HasSuffix(strings.ToLower(manifest.URL), ".tar.gz") {
		archive, err := os.Open(tmpPath)
		if err != nil {
			os.Remove(tmpPath)
			return "", err
		}
		gz, err := gzip.NewReader(archive)
		if err != nil {
			archive.Close()
			os.Remove(tmpPath)
			return "", err
		}
		reader := tar.NewReader(gz)
		binary, err := os.CreateTemp(dir, ".avari-server-gate-binary-*")
		if err != nil {
			gz.Close()
			archive.Close()
			os.Remove(tmpPath)
			return "", err
		}
		found := false
		for {
			header, readErr := reader.Next()
			if readErr == io.EOF {
				break
			}
			if readErr != nil {
				err = readErr
				break
			}
			if strings.TrimPrefix(header.Name, "./") == "avari-server-gate" && header.Typeflag == tar.TypeReg {
				if found || header.Size > 512<<20 {
					err = fmt.Errorf("invalid server binary in archive")
					break
				}
				found = true
				_, err = io.Copy(binary, reader)
				if err != nil {
					break
				}
			}
		}
		if closeErr := binary.Close(); err == nil {
			err = closeErr
		}
		gz.Close()
		archive.Close()
		os.Remove(tmpPath)
		if err != nil || !found {
			os.Remove(binary.Name())
			return "", fmt.Errorf("self-update: invalid archive: %v", err)
		}
		tmpPath = binary.Name()
	}
	if err := os.Chmod(tmpPath, 0o755); err != nil {
		os.Remove(tmpPath)
		return "", err
	}
	if err := u.verify(ctx, tmpPath); err != nil {
		os.Remove(tmpPath)
		return "", err
	}

	backup := u.BinaryPath + ".bak"
	if err := copyFilePreservingMode(u.BinaryPath, backup); err != nil {
		os.Remove(tmpPath)
		return "", fmt.Errorf("self-update: cannot back up the current binary: %w", err)
	}
	if err := os.Rename(tmpPath, u.BinaryPath); err != nil {
		os.Remove(tmpPath)
		return "", fmt.Errorf("self-update: atomic replace failed: %w", err)
	}

	if err := u.restart(ctx); err != nil {
		restoreErr := copyFilePreservingMode(backup, u.BinaryPath)
		restartErr := u.restart(ctx)
		if restoreErr != nil || restartErr != nil {
			return backup, fmt.Errorf("%w: restart failed: %v; restore: %v; restart after restore: %v",
				ErrSelfUpdateIncomplete, err, restoreErr, restartErr)
		}
		return backup, fmt.Errorf("self-update: service did not start, previous binary restored: %w", err)
	}
	return backup, nil
}

func (u *SelfUpdater) httpClient() *http.Client {
	if u.HTTPClient != nil {
		return u.HTTPClient
	}
	return &http.Client{Timeout: 90 * time.Second}
}

func (u *SelfUpdater) schemeAllowed(parsed *url.URL) bool {
	if parsed == nil {
		return false
	}
	if parsed.Scheme == "https" {
		return true
	}
	return u.allowHTTP && parsed.Scheme == "http"
}

func (u *SelfUpdater) download(ctx context.Context, source string, dst *os.File) ([]byte, error) {
	parsed, err := url.Parse(source)
	if err != nil || !u.schemeAllowed(parsed) {
		return nil, fmt.Errorf("%w: artifact URL must use https", ErrSelfUpdateManifest)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "avari-server-gate-self-update")
	resp, err := u.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("self-update: download failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("self-update: download returned HTTP %d", resp.StatusCode)
	}
	hasher := sha256.New()
	if _, err := io.Copy(io.MultiWriter(dst, hasher), io.LimitReader(resp.Body, 512<<20)); err != nil {
		return nil, fmt.Errorf("self-update: download interrupted: %w", err)
	}
	return hasher.Sum(nil), nil
}

func (u *SelfUpdater) verify(ctx context.Context, path string) error {
	if u.Verify != nil {
		return u.Verify(ctx, path)
	}
	checkCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(checkCtx, path, "version").CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %v: %s", ErrSelfUpdateVerify, err, strings.TrimSpace(string(out)))
	}
	if !strings.Contains(string(out), "avari-server-gate version") {
		return fmt.Errorf("%w: unexpected version output", ErrSelfUpdateVerify)
	}
	return nil
}

func (u *SelfUpdater) restart(ctx context.Context) error {
	if u.Restart != nil {
		return u.Restart(ctx)
	}
	if runtime.GOOS != "linux" {
		return nil
	}
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		// Not installed as a unit (development checkout): replacing the file is
		// enough, the next start uses it.
		return nil
	}
	out, err := exec.CommandContext(ctx, "systemctl", "restart", SelfUpdateServiceUnit).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl restart failed: %v: %s", err, strings.TrimSpace(string(out)))
	}
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if exec.CommandContext(ctx, "systemctl", "is-active", "--quiet", SelfUpdateServiceUnit).Run() == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(400 * time.Millisecond):
		}
	}
	return errors.New("the unit did not become active after the restart")
}

func (u *SelfUpdater) validateManifest(m *SelfUpdateManifest) error {
	if m == nil {
		return fmt.Errorf("%w: empty document", ErrSelfUpdateManifest)
	}
	if _, ok := parseVersion(m.Version); !ok {
		return fmt.Errorf("%w: bad version %q", ErrSelfUpdateManifest, m.Version)
	}
	if parsed, err := url.Parse(m.URL); err != nil || !u.schemeAllowed(parsed) {
		return fmt.Errorf("%w: bad artifact URL", ErrSelfUpdateManifest)
	}
	if len(m.SHA256) != sha256.Size*2 {
		return fmt.Errorf("%w: bad sha256", ErrSelfUpdateManifest)
	}
	if _, err := hex.DecodeString(m.SHA256); err != nil {
		return fmt.Errorf("%w: bad sha256", ErrSelfUpdateManifest)
	}
	return nil
}

// parseVersion accepts x.y.z with an optional leading v and an optional
// prerelease suffix. Prereleases sort before their release.
func parseVersion(value string) ([3]int, bool) {
	trimmed := strings.TrimPrefix(strings.TrimSpace(value), "v")
	trimmed = strings.SplitN(trimmed, "+", 2)[0]
	core := strings.SplitN(trimmed, "-", 2)[0]
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return [3]int{}, false
	}
	var out [3]int
	for i, part := range parts {
		number, err := strconv.Atoi(part)
		if err != nil || number < 0 {
			return [3]int{}, false
		}
		out[i] = number
	}
	return out, true
}

func compareVersions(a, b string) int {
	va, okA := parseVersion(a)
	vb, okB := parseVersion(b)
	if !okA || !okB {
		return strings.Compare(a, b)
	}
	for i := 0; i < 3; i++ {
		if va[i] != vb[i] {
			if va[i] > vb[i] {
				return 1
			}
			return -1
		}
	}
	return 0
}

func copyFilePreservingMode(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func equalBytes(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	var diff byte
	for i := range a {
		diff |= a[i] ^ b[i]
	}
	return diff == 0
}
