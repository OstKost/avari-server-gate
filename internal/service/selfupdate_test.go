package service

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.7.1", "0.7.0", 1},
		{"0.7.0", "0.7.0", 0},
		{"v1.0.0", "0.9.9", 1},
		{"0.10.0", "0.9.0", 1},
		{"1.0.0", "1.0.1", -1},
	}
	for _, tc := range cases {
		if got := compareVersions(tc.a, tc.b); got != tc.want {
			t.Errorf("compareVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestCheckReportsNewer(t *testing.T) {
	payload, _ := json.Marshal(SelfUpdateManifest{
		Version: "0.8.0",
		URL:     "https://example.invalid/avari-server-gate",
		SHA256:  hex.EncodeToString(make([]byte, sha256.Size)),
	})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(payload)
	}))
	defer server.Close()

	updater := NewSelfUpdater("0.7.1", "")
	updater.allowHTTP = true
	updater.ManifestURL = server.URL

	manifest, newer, err := updater.Check(context.Background())
	if err != nil {
		t.Fatalf("Check returned an error: %v", err)
	}
	if !newer || manifest.Version != "0.8.0" {
		t.Fatalf("Check = (%v, %v), want a newer 0.8.0", manifest, newer)
	}
}

func TestApplyRejectsHashMismatch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("tampered"))
	}))
	defer server.Close()

	dir := t.TempDir()
	binary := filepath.Join(dir, "avari-server-gate")
	if err := os.WriteFile(binary, []byte("OLD"), 0o755); err != nil {
		t.Fatal(err)
	}

	restarted := false
	updater := NewSelfUpdater("0.7.1", binary)
	updater.allowHTTP = true
	updater.Restart = func(context.Context) error { restarted = true; return nil }
	updater.Verify = func(context.Context, string) error { return nil }

	manifest := &SelfUpdateManifest{
		Version: "0.8.0",
		URL:     server.URL,
		SHA256:  hex.EncodeToString(make([]byte, sha256.Size)),
	}
	if _, err := updater.Apply(context.Background(), manifest); !errors.Is(err, ErrSelfUpdateHash) {
		t.Fatalf("Apply error = %v, want ErrSelfUpdateHash", err)
	}
	if restarted {
		t.Fatal("the service must not restart when the hash check failed")
	}
	body, _ := os.ReadFile(binary)
	if string(body) != "OLD" {
		t.Fatalf("the installed binary changed to %q", body)
	}
}

func TestApplyInstallsAndKeepsBackup(t *testing.T) {
	const newBinary = "NEWBIN"
	digest := sha256.Sum256([]byte(newBinary))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(newBinary))
	}))
	defer server.Close()

	dir := t.TempDir()
	binary := filepath.Join(dir, "avari-server-gate")
	if err := os.WriteFile(binary, []byte("OLD"), 0o755); err != nil {
		t.Fatal(err)
	}

	restarts := 0
	updater := NewSelfUpdater("0.7.1", binary)
	updater.allowHTTP = true
	updater.Restart = func(context.Context) error { restarts++; return nil }
	updater.Verify = func(context.Context, string) error { return nil }

	backup, err := updater.Apply(context.Background(), &SelfUpdateManifest{
		Version: "0.8.0",
		URL:     server.URL,
		SHA256:  hex.EncodeToString(digest[:]),
	})
	if err != nil {
		t.Fatalf("Apply returned an error: %v", err)
	}
	if restarts != 1 {
		t.Fatalf("restart called %d times, want 1", restarts)
	}
	body, _ := os.ReadFile(binary)
	if string(body) != newBinary {
		t.Fatalf("binary = %q, want %q", body, newBinary)
	}
	old, _ := os.ReadFile(backup)
	if string(old) != "OLD" {
		t.Fatalf("backup = %q, want OLD", old)
	}
}

func TestApplyRollsBackWhenRestartFails(t *testing.T) {
	const newBinary = "NEWBIN"
	digest := sha256.Sum256([]byte(newBinary))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(newBinary))
	}))
	defer server.Close()

	dir := t.TempDir()
	binary := filepath.Join(dir, "avari-server-gate")
	if err := os.WriteFile(binary, []byte("OLD"), 0o755); err != nil {
		t.Fatal(err)
	}

	restarts := 0
	updater := NewSelfUpdater("0.7.1", binary)
	updater.allowHTTP = true
	updater.Verify = func(context.Context, string) error { return nil }
	updater.Restart = func(context.Context) error {
		restarts++
		if restarts == 1 {
			return errors.New("unit failed")
		}
		return nil
	}

	_, err := updater.Apply(context.Background(), &SelfUpdateManifest{
		Version: "0.8.0",
		URL:     server.URL,
		SHA256:  hex.EncodeToString(digest[:]),
	})
	if err == nil {
		t.Fatal("Apply succeeded although the first restart failed")
	}
	body, _ := os.ReadFile(binary)
	if string(body) != "OLD" {
		t.Fatalf("binary after rollback = %q, want OLD", body)
	}
	if restarts < 2 {
		t.Fatalf("restart called %d times, want a restart after the rollback", restarts)
	}
}

func TestApplyArchiveInstallsBinary(t *testing.T) {
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	tw := tar.NewWriter(gz)
	payload := []byte("archive binary")
	if err := tw.WriteHeader(&tar.Header{Name: "./avari-server-gate", Mode: 0755, Size: int64(len(payload))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(archive.Bytes())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(archive.Bytes()) }))
	defer server.Close()
	binary := filepath.Join(t.TempDir(), "avari-server-gate")
	if err := os.WriteFile(binary, []byte("old"), 0755); err != nil {
		t.Fatal(err)
	}
	updater := NewSelfUpdater("0.7.1", binary)
	updater.allowHTTP = true
	updater.Verify = func(_ context.Context, path string) error {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !bytes.Equal(data, payload) {
			return errors.New("wrong extracted binary")
		}
		return nil
	}
	updater.Restart = func(context.Context) error { return nil }
	_, err := updater.Apply(context.Background(), &SelfUpdateManifest{Version: "0.8.0", URL: server.URL + "/release.tar.gz", SHA256: hex.EncodeToString(digest[:])})
	if err != nil {
		t.Fatal(err)
	}
	installed, err := os.ReadFile(binary)
	if err != nil || !bytes.Equal(installed, payload) {
		t.Fatalf("installed = %q, error = %v", installed, err)
	}
}

func TestApplyRejectsArchiveWithoutBinary(t *testing.T) {
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "README.md", Mode: 0644, Size: 0}); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(archive.Bytes())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(archive.Bytes()) }))
	defer server.Close()
	binary := filepath.Join(t.TempDir(), "avari-server-gate")
	if err := os.WriteFile(binary, []byte("old"), 0755); err != nil {
		t.Fatal(err)
	}
	updater := NewSelfUpdater("0.7.1", binary)
	updater.allowHTTP = true
	updater.Restart = func(context.Context) error { t.Fatal("unexpected restart"); return nil }
	_, err := updater.Apply(context.Background(), &SelfUpdateManifest{Version: "0.8.0", URL: server.URL + "/release.tar.gz", SHA256: hex.EncodeToString(digest[:])})
	if err == nil {
		t.Fatal("archive without binary accepted")
	}
	installed, err := os.ReadFile(binary)
	if err != nil || string(installed) != "old" {
		t.Fatalf("installed = %q, error = %v", installed, err)
	}
}
