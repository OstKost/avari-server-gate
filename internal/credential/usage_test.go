package credential

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type usageRunner struct {
	output string
	calls  int
}

func (r *usageRunner) Run(_ context.Context, _ string, name string, args ...string) (string, error) {
	r.calls++
	return r.output, nil
}

func TestUsageCollectorAWGDeltaResetAndRestart(t *testing.T) {
	svc, _, store := setupCredentialService(t)
	req := createReq(1, CredentialProtocolAWG, CredentialRouteDirect)
	req.Spec.ClientIP = "10.66.66.32"
	if _, _, err := svc.CreateCredential(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	state, err := store.Load()
	if err != nil || len(state.Credentials) == 0 {
		t.Fatalf("load: %v", err)
	}
	rec := state.Credentials[0]
	pub, err := awgPublicKey(rec.Secret.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "usage.json")
	runner := &usageRunner{}
	runner.output = "priv\tpub\t51820\toff\n" + pub + "\t(none)\t198.51.100.1:51820\t10.66.66.32/32\t0\t1000\t500\t0\n"
	col := NewUsageCollector(path, svc, runner, DefaultCredentialNodeConfig())
	col.now = func() time.Time { return time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC) }
	snap, err := col.Snapshot(context.Background())
	if err != nil || len(snap.Entries) != 1 {
		t.Fatalf("first snapshot: %+v %v", snap, err)
	}
	if snap.Entries[0].RxBytes != 1000 || snap.Entries[0].TxBytes != 500 {
		t.Fatalf("first totals: %+v", snap.Entries[0])
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("usage state mode: %v %v", info, err)
	}
	// Same values: no double counting.
	snap, _ = col.Snapshot(context.Background())
	if snap.Entries[0].RxBytes != 1000 || snap.Entries[0].TxBytes != 500 {
		t.Fatalf("idempotency: %+v", snap.Entries[0])
	}
	// Counter increased: delta added.
	runner.output = pub + "\t(none)\t198.51.100.1:51820\t10.66.66.32/32\t0\t1500\t700\t0\n"
	snap, _ = col.Snapshot(context.Background())
	if snap.Entries[0].RxBytes != 1500 || snap.Entries[0].TxBytes != 700 {
		t.Fatalf("delta: %+v", snap.Entries[0])
	}
	// Counter reset: current value added as new delta.
	runner.output = pub + "\t(none)\t198.51.100.1:51820\t10.66.66.32/32\t0\t100\t50\t0\n"
	snap, _ = col.Snapshot(context.Background())
	if snap.Entries[0].RxBytes != 1600 || snap.Entries[0].TxBytes != 750 {
		t.Fatalf("reset: %+v", snap.Entries[0])
	}
	// Restart collector with same state: generation and totals preserved.
	col2 := NewUsageCollector(path, svc, &usageRunner{output: runner.output}, DefaultCredentialNodeConfig())
	snap2, err := col2.Snapshot(context.Background())
	if err != nil || snap2.Generation != snap.Generation || snap2.Entries[0].RxBytes != 1600 {
		t.Fatalf("restart: %+v %v", snap2, err)
	}
	// Corrupt state starts a new epoch instead of blocking usage.
	if err := os.WriteFile(path, []byte("{broken"), 0600); err != nil {
		t.Fatal(err)
	}
	snap3, err := col2.Snapshot(context.Background())
	if err != nil || snap3.Generation == snap.Generation || len(snap3.Entries) != 1 {
		t.Fatalf("corrupt recovery: %+v %v", snap3, err)
	}
}

func TestUsageCollectorForces0600OnExistingLaxState(t *testing.T) {
	svc, _, _ := setupCredentialService(t)
	path := filepath.Join(t.TempDir(), "usage.json")
	initial := `{"version":1,"generation":"existing-generation","entries":{}}`
	if err := os.WriteFile(path, []byte(initial), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	col := NewUsageCollector(path, svc, &usageRunner{}, DefaultCredentialNodeConfig())
	if _, err := col.Snapshot(context.Background()); err != nil {
		t.Fatalf("Snapshot with lax existing mode: %v", err)
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		t.Fatalf("usage state mode = %v, %v; want regular 0600", info, err)
	}
}

func TestUsageCollectorMieruHy2StayZeroWithoutSource(t *testing.T) {
	svc, _, _ := setupCredentialService(t)
	req := createReq(2, CredentialProtocolHy2, CredentialRouteDirect)
	if _, _, err := svc.CreateCredential(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	col := NewUsageCollector(filepath.Join(t.TempDir(), "usage.json"), svc, &usageRunner{}, DefaultCredentialNodeConfig())
	snap, err := col.Snapshot(context.Background())
	if err != nil || len(snap.Entries) != 1 || snap.Entries[0].RxBytes != 0 {
		t.Fatalf("hy2 snapshot: %+v %v", snap, err)
	}
}

// keep imports used for key generation sanity
func TestAWGPublicKeyRoundTrip(t *testing.T) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		t.Fatal(err)
	}
	priv := base64.StdEncoding.EncodeToString(raw[:])
	pub, err := awgPublicKey(priv)
	if err != nil || strings.TrimSpace(pub) == "" {
		t.Fatalf("pub=%q err=%v", pub, err)
	}
}
