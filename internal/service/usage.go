package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	UsageCountersV1       = 1
	DefaultUsageStatePath = "/var/lib/avari-server-gate/usage.json"
)

// UsageEntry is the public, secret-free cumulative traffic counter for one
// credential. CP stores the last seen totals and applies deltas idempotently.
type UsageEntry struct {
	CredentialID string    `json:"credential_id"`
	Protocol     string    `json:"protocol"`
	Route        string    `json:"route"`
	RxBytes      int64     `json:"rx_bytes"`
	TxBytes      int64     `json:"tx_bytes"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type UsageSnapshot struct {
	ContractVersion int          `json:"contract_version"`
	Generation      string       `json:"generation"`
	CapturedAt      time.Time    `json:"captured_at"`
	Entries         []UsageEntry `json:"entries"`
}

type usageStateEntry struct {
	CredentialID string `json:"credential_id"`
	Protocol     string `json:"protocol"`
	Route        string `json:"route"`
	RxBytes      int64  `json:"rx_bytes"`
	TxBytes      int64  `json:"tx_bytes"`
	RawRx        int64  `json:"raw_rx"`
	RawTx        int64  `json:"raw_tx"`
	UpdatedAt    string `json:"updated_at"`
}

type usageState struct {
	Version    int                        `json:"version"`
	Generation string                     `json:"generation"`
	Entries    map[string]usageStateEntry `json:"entries"`
}

// UsageCollector samples protocol counters and keeps durable cumulative totals
// in a 0600 state file. It never exposes secrets.
type UsageCollector struct {
	path   string
	creds  *CredentialService
	runner CredentialCommandRunner
	cfg    CredentialNodeConfig
	now    func() time.Time
	mu     sync.Mutex
}

func NewUsageCollector(path string, creds *CredentialService, runner CredentialCommandRunner, cfg CredentialNodeConfig) *UsageCollector {
	if path == "" {
		path = DefaultUsageStatePath
	}
	if runner == nil {
		runner = execCredentialCommandRunner{}
	}
	return &UsageCollector{path: path, creds: creds, runner: runner, cfg: cfg.withDefaults(), now: time.Now}
}

func (c *UsageCollector) StatePath() string { return c.path }

func newUsageGeneration() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 10)
	}
	return hex.EncodeToString(b[:])
}

func (c *UsageCollector) load() (*usageState, error) {
	data, err := os.ReadFile(c.path)
	if errors.Is(err, os.ErrNotExist) {
		return &usageState{Version: 1, Generation: newUsageGeneration(), Entries: map[string]usageStateEntry{}}, nil
	}
	if err != nil {
		return nil, err
	}
	var st usageState
	if err := json.Unmarshal(data, &st); err != nil || st.Version != 1 || st.Generation == "" || st.Entries == nil {
		return nil, errors.New("usage state is corrupt")
	}
	return &st, nil
}

func (c *UsageCollector) save(st *usageState) error {
	if err := os.MkdirAll(filepath.Dir(c.path), 0700); err != nil {
		return err
	}
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(c.path), ".usage-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, c.path); err != nil {
		return err
	}
	if d, err := os.Open(filepath.Dir(c.path)); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

func (c *UsageCollector) awgRaw(ctx context.Context) map[string][2]int64 {
	out := map[string][2]int64{}
	text, err := c.runner.Run(ctx, "", "awg", "show", c.cfg.AWGInterface, "dump")
	if err != nil {
		return out
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if i == 0 && strings.Count(strings.TrimSpace(line), "\t") == 4 {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 8 || !validAWGKey(fields[0]) {
			continue
		}
		rx, err1 := strconv.ParseInt(fields[5], 10, 64)
		tx, err2 := strconv.ParseInt(fields[6], 10, 64)
		if err1 != nil || err2 != nil || rx < 0 || tx < 0 {
			continue
		}
		cur := out[fields[0]]
		out[fields[0]] = [2]int64{cur[0] + rx, cur[1] + tx}
	}
	return out
}

// Snapshot updates cumulative counters from protocol sources and persists them.
// A counter reset (new value lower than the previous raw reading) contributes
// the new value as delta; lost/corrupt state bumps generation.
func (c *UsageCollector) Snapshot(ctx context.Context) (*UsageSnapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.creds == nil || c.creds.Store() == nil {
		return nil, errors.New("credential service is unavailable")
	}
	credState, err := c.creds.Store().Load()
	if err != nil {
		return nil, err
	}
	st, err := c.load()
	if err != nil {
		// Corrupt state must not block traffic collection: start a new epoch.
		st = &usageState{Version: 1, Generation: newUsageGeneration(), Entries: map[string]usageStateEntry{}}
	}
	now := c.now().UTC()
	rawAWG := c.awgRaw(ctx)
	for _, rec := range credState.Credentials {
		entry, ok := st.Entries[rec.CredentialID]
		if !ok {
			entry = usageStateEntry{CredentialID: rec.CredentialID}
		}
		entry.Protocol = string(rec.Protocol)
		entry.Route = string(rec.Route)
		if rec.Protocol == CredentialProtocolAWG && rec.State == CredentialStateActive && rec.Kind == CredentialKindManaged && rec.Secret.PrivateKey != "" {
			pub, err := awgPublicKey(rec.Secret.PrivateKey)
			if err == nil {
				if raw, exists := rawAWG[pub]; exists {
					deltaRx := raw[0] - entry.RawRx
					if raw[0] < entry.RawRx {
						deltaRx = raw[0]
					}
					deltaTx := raw[1] - entry.RawTx
					if raw[1] < entry.RawTx {
						deltaTx = raw[1]
					}
					if deltaRx > 0 {
						entry.RxBytes += deltaRx
					}
					if deltaTx > 0 {
						entry.TxBytes += deltaTx
					}
					entry.RawRx = raw[0]
					entry.RawTx = raw[1]
					entry.UpdatedAt = now.Format(time.RFC3339Nano)
				}
			}
		}
		if entry.UpdatedAt == "" {
			entry.UpdatedAt = now.Format(time.RFC3339Nano)
		}
		st.Entries[rec.CredentialID] = entry
	}
	if err := c.save(st); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(st.Entries))
	for id := range st.Entries {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	entries := make([]UsageEntry, 0, len(ids))
	for _, id := range ids {
		e := st.Entries[id]
		upd, _ := time.Parse(time.RFC3339Nano, e.UpdatedAt)
		entries = append(entries, UsageEntry{
			CredentialID: id, Protocol: e.Protocol, Route: e.Route,
			RxBytes: e.RxBytes, TxBytes: e.TxBytes, UpdatedAt: upd,
		})
	}
	return &UsageSnapshot{
		ContractVersion: UsageCountersV1,
		Generation:      st.Generation,
		CapturedAt:      now,
		Entries:         entries,
	}, nil
}

// validateUsageStateFile mirrors credential-state permission checks in tests.
func validateUsageStateFile(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return syscall.EPERM
	}
	return nil
}
