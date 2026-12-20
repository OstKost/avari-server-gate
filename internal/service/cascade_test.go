package service

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func cascadeTestDefinition(protocol CascadeProtocol, exits ...CascadeExit) CascadeDefinition {
	return CascadeDefinition{Protocol: protocol, Exits: exits}
}

func cascadeTestExits(ids ...string) []CascadeExit {
	exits := make([]CascadeExit, len(ids))
	for i, id := range ids {
		exits[i] = CascadeExit{ID: id, Endpoint: id + ".example.net:" + portsForTest(i), Priority: i + 1, Enabled: true}
	}
	return exits
}

func portsForTest(index int) string {
	return []string{"28443", "8443", "51821", "28621", "8461"}[index%5]
}

func TestCascadeDefinitionValidation(t *testing.T) {
	valid := cascadeTestDefinition(CascadeProtocolMieru,
		CascadeExit{ID: "bree", Endpoint: "bree.example.net:28621", Priority: 2, Enabled: true},
		CascadeExit{ID: "narsil", Endpoint: "narsil.example.net:28621", Priority: 1, Enabled: true},
	)
	normalized, err := normalizeCascadeDefinition(valid)
	if err != nil {
		t.Fatalf("valid definition rejected: %v", err)
	}
	if normalized.Exits[0].ID != "narsil" || normalized.Exits[1].ID != "bree" {
		t.Fatalf("exits were not ordered by priority: %+v", normalized.Exits)
	}

	if _, err := normalizeCascadeDefinition(cascadeTestDefinition(CascadeProtocolHysteria2,
		CascadeExit{ID: "ipv6", Endpoint: "[2001:db8::1]:8461", Priority: 1, Enabled: true},
		CascadeExit{ID: "ipv4", Endpoint: "203.0.113.10:8461", Priority: 2, Enabled: true},
	)); err != nil {
		t.Fatalf("valid IPv4/IPv6 endpoints rejected: %v", err)
	}

	bad := []CascadeDefinition{
		cascadeTestDefinition("vless", cascadeTestExits("narsil")[0]),
		cascadeTestDefinition(CascadeProtocolAmneziaWG),
		cascadeTestDefinition(CascadeProtocolAmneziaWG, CascadeExit{ID: "narsil", Endpoint: "narsil.example.net:51821", Priority: 1}),
		cascadeTestDefinition(CascadeProtocolAmneziaWG, cascadeTestExits("narsil")[0], CascadeExit{ID: "narsil", Endpoint: "bree.example.net:51821", Priority: 2, Enabled: true}),
		cascadeTestDefinition(CascadeProtocolAmneziaWG, CascadeExit{ID: "../alice", Endpoint: "narsil.example.net:51821", Priority: 1, Enabled: true}),
		cascadeTestDefinition(CascadeProtocolAmneziaWG, CascadeExit{ID: "--yes", Endpoint: "narsil.example.net:51821", Priority: 1, Enabled: true}),
		cascadeTestDefinition(CascadeProtocolAmneziaWG, CascadeExit{ID: "UPPER", Endpoint: "narsil.example.net:51821", Priority: 1, Enabled: true}),
		cascadeTestDefinition(CascadeProtocolAmneziaWG, CascadeExit{ID: "narsil", Endpoint: "narsil.example.net:51821", Priority: 1, Enabled: true}, CascadeExit{ID: "bree", Endpoint: "NARSIL.example.net:51821", Priority: 2, Enabled: true}),
		cascadeTestDefinition(CascadeProtocolAmneziaWG, CascadeExit{ID: "narsil", Endpoint: "user@narsil.example.net:51821", Priority: 1, Enabled: true}),
		cascadeTestDefinition(CascadeProtocolAmneziaWG, CascadeExit{ID: "narsil", Endpoint: "http://narsil.example.net:51821", Priority: 1, Enabled: true}),
		cascadeTestDefinition(CascadeProtocolAmneziaWG, CascadeExit{ID: "narsil", Endpoint: "narsil.example.net", Priority: 1, Enabled: true}),
		cascadeTestDefinition(CascadeProtocolAmneziaWG, CascadeExit{ID: "narsil", Endpoint: "narsil.example.net:0", Priority: 1, Enabled: true}),
		cascadeTestDefinition(CascadeProtocolAmneziaWG, CascadeExit{ID: "narsil", Endpoint: "narsil.example.net:70000", Priority: 1, Enabled: true}),
		cascadeTestDefinition(CascadeProtocolAmneziaWG, CascadeExit{ID: "narsil", Endpoint: "narsil.example.net:051821", Priority: 1, Enabled: true}),
		cascadeTestDefinition(CascadeProtocolAmneziaWG, CascadeExit{ID: "narsil", Endpoint: "narsil.example.net:51821 ", Priority: 1, Enabled: true}),
		cascadeTestDefinition(CascadeProtocolAmneziaWG, CascadeExit{ID: "narsil", Endpoint: "narsil..example.net:51821", Priority: 1, Enabled: true}),
		cascadeTestDefinition(CascadeProtocolAmneziaWG, CascadeExit{ID: "narsil", Endpoint: "narsil.example.net:51821", Priority: 0, Enabled: true}),
		cascadeTestDefinition(CascadeProtocolAmneziaWG, CascadeExit{ID: "narsil", Endpoint: "narsil.example.net:51821", Priority: 10001, Enabled: true}),
		cascadeTestDefinition(CascadeProtocolAmneziaWG,
			CascadeExit{ID: "narsil", Endpoint: "narsil.example.net:51821", Priority: 1, Enabled: true},
			CascadeExit{ID: "bree", Endpoint: "bree.example.net:51821", Priority: 1, Enabled: true},
		),
	}
	for i, def := range bad {
		if _, err := normalizeCascadeDefinition(def); !errors.Is(err, ErrCascadeInvalid) {
			t.Errorf("bad definition %d accepted: %v", i, err)
		}
	}

	tooMany := cascadeTestDefinition(CascadeProtocolAmneziaWG)
	for i := 0; i < maxCascadeExits+1; i++ {
		tooMany.Exits = append(tooMany.Exits, CascadeExit{
			ID:       "exit-" + string(rune('a'+i%26)) + string(rune('a'+i/26)),
			Endpoint: "exit" + strings.Repeat("x", i%3) + ".example.net:51821",
			Priority: i + 1, Enabled: true,
		})
	}
	if _, err := normalizeCascadeDefinition(tooMany); !errors.Is(err, ErrCascadeInvalid) {
		t.Fatalf("oversized pool accepted: %v", err)
	}
}

func TestCascadeStateConfigureIsIdempotentAndResetsRuntime(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	state := CascadeState{Cascades: []Cascade{}}
	def := cascadeTestDefinition(CascadeProtocolMieru,
		CascadeExit{ID: "bree", Endpoint: "bree.example.net:28621", Priority: 2, Enabled: true},
		CascadeExit{ID: "narsil", Endpoint: "narsil.example.net:28621", Priority: 1, Enabled: true},
	)
	if err := state.Configure(def, now); err != nil {
		t.Fatalf("configure: %v", err)
	}
	if len(state.Cascades) != 1 || state.Cascades[0].Phase != CascadePhaseConfigured {
		t.Fatalf("unexpected state: %+v", state)
	}
	if state.Cascades[0].ActiveExit != "" || state.Cascades[0].PendingExit != "" {
		t.Fatalf("configured cascade has runtime fields: %+v", state.Cascades[0])
	}
	if len(state.Cascades[0].ExitHealth) != 2 || state.Cascades[0].ExitHealth[0].State != CascadeHealthUnknown {
		t.Fatalf("health was not initialized: %+v", state.Cascades[0].ExitHealth)
	}
	before := cloneCascadeState(state)
	if err := state.Configure(def, now.Add(time.Hour)); err != nil {
		t.Fatalf("repeat configure: %v", err)
	}
	if !equalCascadeState(before, state) {
		t.Fatalf("identical configuration was not idempotent: before=%+v after=%+v", before, state)
	}

	// A real (already validated) active state is cleared when the pool changes.
	state.Cascades[0].Phase = CascadePhaseActive
	state.Cascades[0].ActiveExit = "narsil"
	state.Cascades[0].ManualExit = "bree"
	if err := state.Validate(); err != nil {
		t.Fatalf("active fixture invalid: %v", err)
	}
	changed := cascadeTestDefinition(CascadeProtocolMieru,
		CascadeExit{ID: "narsil", Endpoint: "narsil.example.net:28621", Priority: 1, Enabled: true},
	)
	if err := state.Configure(changed, now.Add(2*time.Hour)); err != nil {
		t.Fatalf("replace pool: %v", err)
	}
	if state.Cascades[0].Phase != CascadePhaseConfigured || state.Cascades[0].ActiveExit != "" || state.Cascades[0].ManualExit != "" {
		t.Fatalf("changing the pool kept stale runtime state: %+v", state.Cascades[0])
	}
	if !state.Cascades[0].UpdatedAt.Equal(now.Add(2 * time.Hour)) {
		t.Fatalf("updated_at = %v", state.Cascades[0].UpdatedAt)
	}

	state.Cascades[0].Phase = CascadePhaseApplying
	state.Cascades[0].PendingExit = "narsil"
	if err := state.Validate(); err != nil {
		t.Fatalf("applying fixture invalid: %v", err)
	}
	if err := state.Configure(changed, now.Add(3*time.Hour)); !errors.Is(err, ErrCascadeRecoveryRequired) {
		t.Fatalf("apply completed over in-flight switch: %v", err)
	}
	var nilState *CascadeState
	if err := nilState.Configure(changed, now); !errors.Is(err, ErrCascadeStateInvalid) {
		t.Fatalf("nil state accepted: %v", err)
	}
}

func TestCascadeStateRejectsInconsistentRuntime(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	base := CascadeState{Cascades: []Cascade{}}
	def := cascadeTestDefinition(CascadeProtocolHysteria2,
		CascadeExit{ID: "narsil", Endpoint: "narsil.example.net:8461", Priority: 1, Enabled: true},
		CascadeExit{ID: "bree", Endpoint: "bree.example.net:8461", Priority: 2, Enabled: false},
	)
	if err := base.Configure(def, now); err != nil {
		t.Fatal(err)
	}
	if err := base.Validate(); err != nil {
		t.Fatalf("valid state rejected: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*CascadeState)
	}{
		{"duplicate protocol", func(s *CascadeState) { s.Cascades = append(s.Cascades, s.Cascades[0]) }},
		{"configured with active", func(s *CascadeState) { s.Cascades[0].ActiveExit = "narsil" }},
		{"configured with pending", func(s *CascadeState) { s.Cascades[0].PendingExit = "narsil" }},
		{"applying without pending", func(s *CascadeState) { s.Cascades[0].Phase = CascadePhaseApplying }},
		{"active without active", func(s *CascadeState) { s.Cascades[0].Phase = CascadePhaseActive }},
		{"active with pending", func(s *CascadeState) {
			s.Cascades[0].Phase = CascadePhaseActive
			s.Cascades[0].ActiveExit = "narsil"
			s.Cascades[0].PendingExit = "bree"
		}},
		{"unavailable with active", func(s *CascadeState) {
			s.Cascades[0].Phase = CascadePhaseUnavailable
			s.Cascades[0].ActiveExit = "narsil"
		}},
		{"unknown active", func(s *CascadeState) {
			s.Cascades[0].Phase = CascadePhaseActive
			s.Cascades[0].ActiveExit = "missing"
		}},
		{"disabled pending", func(s *CascadeState) {
			s.Cascades[0].Phase = CascadePhaseApplying
			s.Cascades[0].PendingExit = "bree"
		}},
		{"disabled manual", func(s *CascadeState) { s.Cascades[0].ManualExit = "bree" }},
		{"missing health", func(s *CascadeState) { s.Cascades[0].ExitHealth = s.Cascades[0].ExitHealth[:1] }},
		{"duplicate health", func(s *CascadeState) { s.Cascades[0].ExitHealth[1] = s.Cascades[0].ExitHealth[0] }},
		{"unknown health exit", func(s *CascadeState) { s.Cascades[0].ExitHealth[0].ExitID = "missing" }},
		{"bad health state", func(s *CascadeState) { s.Cascades[0].ExitHealth[0].State = "maybe" }},
		{"negative failures", func(s *CascadeState) { s.Cascades[0].ExitHealth[0].ConsecutiveFailures = -1 }},
		{"invalid phase", func(s *CascadeState) { s.Cascades[0].Phase = "switching" }},
		{"zero timestamp", func(s *CascadeState) { s.Cascades[0].UpdatedAt = time.Time{} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state := cloneCascadeState(base)
			tc.mutate(&state)
			if err := state.Validate(); !errors.Is(err, ErrCascadeStateInvalid) {
				t.Fatalf("state accepted: %v", err)
			}
		})
	}
}

func TestCascadeStoreRoundTripRestartAndNoSecrets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "cascades.json")
	store := NewCascadeStore(path)
	loaded, err := store.Load()
	if err != nil || loaded.Generation != 0 || len(loaded.Cascades) != 0 {
		t.Fatalf("empty load = %+v, %v", loaded, err)
	}

	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	state, err := store.Update(0, func(s *CascadeState) error {
		if err := s.Configure(cascadeTestDefinition(CascadeProtocolMieru,
			CascadeExit{ID: "narsil", Endpoint: "narsil.example.net:28621", Priority: 1, Enabled: true},
		), now); err != nil {
			return err
		}
		if err := s.Configure(cascadeTestDefinition(CascadeProtocolHysteria2,
			CascadeExit{ID: "bree", Endpoint: "bree.example.net:8461", Priority: 1, Enabled: true},
		), now); err != nil {
			return err
		}
		return s.Configure(cascadeTestDefinition(CascadeProtocolAmneziaWG,
			CascadeExit{ID: "fangorn", Endpoint: "fangorn.example.net:51821", Priority: 1, Enabled: true},
		), now)
	})
	if err != nil || state.Generation != 1 || len(state.Cascades) != 3 {
		t.Fatalf("initial update = %+v, %v", state, err)
	}
	if state.Cascades[0].Protocol != CascadeProtocolMieru || state.Cascades[1].Protocol != CascadeProtocolHysteria2 || state.Cascades[2].Protocol != CascadeProtocolAmneziaWG {
		t.Fatalf("unexpected protocol order: %+v", state.Cascades)
	}
	info, err := os.Lstat(path)
	if err != nil || info.Mode().Perm() != 0600 || !info.Mode().IsRegular() {
		t.Fatalf("state permissions = %v, %v", info, err)
	}
	lockInfo, err := os.Lstat(path + ".lock")
	if err != nil || lockInfo.Mode().Perm() != 0600 {
		t.Fatalf("lock permissions = %v, %v", lockInfo, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lower := strings.ToLower(string(raw))
	for _, forbidden := range []string{"password", "private", "credential", "secret"} {
		if strings.Contains(lower, forbidden) {
			t.Fatalf("state file contains forbidden material %q: %s", forbidden, raw)
		}
	}

	restarted := NewCascadeStore(path)
	reloaded, err := restarted.Load()
	if err != nil || !equalCascadeState(*state, *reloaded) {
		t.Fatalf("restart load = %+v, %v", reloaded, err)
	}
	if _, err := restarted.Update(0, func(*CascadeState) error { return nil }); !errors.Is(err, ErrCascadeStateConflict) {
		t.Fatalf("stale generation accepted: %v", err)
	}

	// Repeating the same desired definition does not rewrite the file or bump
	// the generation.
	before, _ := os.ReadFile(path)
	repeated, err := restarted.Update(1, func(s *CascadeState) error {
		return s.Configure(cascadeTestDefinition(CascadeProtocolMieru,
			CascadeExit{ID: "narsil", Endpoint: "narsil.example.net:28621", Priority: 1, Enabled: true},
		), now.Add(time.Hour))
	})
	if err != nil || repeated.Generation != 1 {
		t.Fatalf("idempotent update = %+v, %v", repeated, err)
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("idempotent update rewrote the state file")
	}
}

func TestCascadeStoreFileSafety(t *testing.T) {
	validState := CascadeState{Cascades: []Cascade{}}
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	if err := validState.Configure(cascadeTestDefinition(CascadeProtocolAmneziaWG,
		CascadeExit{ID: "narsil", Endpoint: "narsil.example.net:51821", Priority: 1, Enabled: true},
	), now); err != nil {
		t.Fatal(err)
	}

	writeTestState := func(t *testing.T, path string, mutate func(*cascadeStateEnvelope)) {
		t.Helper()
		state := cloneCascadeState(validState)
		checksum, err := cascadeStateChecksum(state)
		if err != nil {
			t.Fatal(err)
		}
		env := cascadeStateEnvelope{Version: cascadeStateVersion, Checksum: checksum, State: state}
		if mutate != nil {
			mutate(&env)
		}
		data, err := json.Marshal(env)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("non-absolute path", func(t *testing.T) {
		store := NewCascadeStore("relative/cascades.json")
		if _, err := store.Load(); !errors.Is(err, ErrCascadeStateUnsafe) {
			t.Fatalf("Load = %v", err)
		}
		if _, err := store.Update(0, func(*CascadeState) error { return nil }); !errors.Is(err, ErrCascadeStateUnsafe) {
			t.Fatalf("Update = %v", err)
		}
	})

	t.Run("symlink state", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "target.json")
		writeTestState(t, target, nil)
		path := filepath.Join(dir, "cascades.json")
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
		if _, err := NewCascadeStore(path).Load(); !errors.Is(err, ErrCascadeStateUnsafe) {
			t.Fatalf("symlink load = %v", err)
		}
	})

	t.Run("insecure permissions", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "cascades.json")
		writeTestState(t, path, nil)
		if err := os.Chmod(path, 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := NewCascadeStore(path).Load(); !errors.Is(err, ErrCascadeStateUnsafe) {
			t.Fatalf("insecure load = %v", err)
		}
	})

	t.Run("not a regular file", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "cascades.json")
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		if _, err := NewCascadeStore(path).Load(); !errors.Is(err, ErrCascadeStateUnsafe) {
			t.Fatalf("directory load = %v", err)
		}
	})

	t.Run("corrupt and checksum", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "corrupt.json")
		if err := os.WriteFile(path, []byte(`{"version":1`), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := NewCascadeStore(path).Load(); !errors.Is(err, ErrCascadeStateCorrupt) {
			t.Fatalf("truncated load = %v", err)
		}
		path = filepath.Join(dir, "checksum.json")
		writeTestState(t, path, func(e *cascadeStateEnvelope) { e.Checksum = strings.Repeat("0", 64) })
		if _, err := NewCascadeStore(path).Load(); !errors.Is(err, ErrCascadeStateCorrupt) {
			t.Fatalf("checksum load = %v", err)
		}
		path = filepath.Join(dir, "version.json")
		writeTestState(t, path, func(e *cascadeStateEnvelope) { e.Version = 2 })
		if _, err := NewCascadeStore(path).Load(); !errors.Is(err, ErrCascadeStateCorrupt) {
			t.Fatalf("version load = %v", err)
		}
	})

	t.Run("unknown secret field rejected", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "cascades.json")
		data := []byte(`{"version":1,"checksum":"` + strings.Repeat("0", 64) + `","state":{"generation":0,"cascades":[],"password":"synthetic-secret"}}`)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := NewCascadeStore(path).Load(); !errors.Is(err, ErrCascadeStateCorrupt) {
			t.Fatalf("unknown field load = %v", err)
		}
	})

	t.Run("oversized file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "cascades.json")
		data := make([]byte, maxCascadeStateBytes+1)
		for i := range data {
			data[i] = ' '
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := NewCascadeStore(path).Load(); !errors.Is(err, ErrCascadeStateCorrupt) {
			t.Fatalf("oversized load = %v", err)
		}
	})

	t.Run("symlink directory", func(t *testing.T) {
		root := t.TempDir()
		realDir := filepath.Join(root, "real")
		if err := os.Mkdir(realDir, 0700); err != nil {
			t.Fatal(err)
		}
		linkDir := filepath.Join(root, "link")
		if err := os.Symlink(realDir, linkDir); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(linkDir, "cascades.json")
		if _, err := NewCascadeStore(path).Load(); err == nil {
			t.Fatal("missing symlinked directory state unexpectedly loaded")
		}
		if _, err := NewCascadeStore(path).Update(0, func(s *CascadeState) error {
			return s.Configure(cascadeTestDefinition(CascadeProtocolMieru,
				CascadeExit{ID: "narsil", Endpoint: "narsil.example.net:28621", Priority: 1, Enabled: true},
			), now)
		}); !errors.Is(err, ErrCascadeStateUnsafe) {
			t.Fatalf("symlink directory update = %v", err)
		}
	})
}

func TestCascadeStoreOptimisticConcurrencyAndPartialFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cascades.json")
	store := NewCascadeStore(path)
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	initial := func(s *CascadeState) error {
		return s.Configure(cascadeTestDefinition(CascadeProtocolMieru,
			CascadeExit{ID: "narsil", Endpoint: "narsil.example.net:28621", Priority: 1, Enabled: true},
		), now)
	}
	state, err := store.Update(0, initial)
	if err != nil || state.Generation != 1 {
		t.Fatalf("initial update = %+v, %v", state, err)
	}
	before, _ := os.ReadFile(path)

	if _, err := store.Update(0, initial); !errors.Is(err, ErrCascadeStateConflict) {
		t.Fatalf("stale update = %v", err)
	}
	mutationErr := errors.New("synthetic mutation failure")
	if _, err := store.Update(1, func(s *CascadeState) error { return mutationErr }); !errors.Is(err, mutationErr) {
		t.Fatalf("mutation error = %v", err)
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("failed mutation changed the state file")
	}

	// Failure before persistence leaves the old state active.
	store.fault = func(stage string) error {
		if stage == "before_write" {
			return errors.New("synthetic write failure")
		}
		return nil
	}
	if _, err := store.Update(1, func(s *CascadeState) error {
		return s.Configure(cascadeTestDefinition(CascadeProtocolHysteria2,
			CascadeExit{ID: "bree", Endpoint: "bree.example.net:8461", Priority: 1, Enabled: true},
		), now)
	}); err == nil {
		t.Fatal("synthetic pre-write failure was not reported")
	}
	store.fault = nil
	restarted := NewCascadeStore(path)
	loaded, err := restarted.Load()
	if err != nil || loaded.Generation != 1 || len(loaded.Cascades) != 1 {
		t.Fatalf("state after pre-write failure = %+v, %v", loaded, err)
	}

	// A lost reply after persistence: the write succeeded but the caller gets
	// an error. Restart sees the new generation and a retry cannot duplicate it.
	store.fault = func(stage string) error {
		if stage == "after_write" {
			return errors.New("synthetic lost reply")
		}
		return nil
	}
	if _, err := store.Update(1, func(s *CascadeState) error {
		return s.Configure(cascadeTestDefinition(CascadeProtocolHysteria2,
			CascadeExit{ID: "bree", Endpoint: "bree.example.net:8461", Priority: 1, Enabled: true},
		), now)
	}); err == nil {
		t.Fatal("synthetic lost reply was not reported")
	}
	store.fault = nil
	restarted = NewCascadeStore(path)
	loaded, err = restarted.Load()
	if err != nil || loaded.Generation != 2 || len(loaded.Cascades) != 2 {
		t.Fatalf("state after lost reply = %+v, %v", loaded, err)
	}
	if _, err := restarted.Update(1, initial); !errors.Is(err, ErrCascadeStateConflict) {
		t.Fatalf("stale retry after lost reply = %v", err)
	}
	repeated, err := restarted.Update(2, func(s *CascadeState) error {
		return s.Configure(cascadeTestDefinition(CascadeProtocolHysteria2,
			CascadeExit{ID: "bree", Endpoint: "bree.example.net:8461", Priority: 1, Enabled: true},
		), now)
	})
	if err != nil || repeated.Generation != 2 || len(repeated.Cascades) != 2 {
		t.Fatalf("idempotent retry after lost reply = %+v, %v", repeated, err)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".cascade-state-") {
			t.Fatalf("temporary state file left behind: %s", entry.Name())
		}
	}
}

func TestCascadeStoreSingleWriterAndConcurrentUpdates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cascades.json")
	store := NewCascadeStore(path)
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	if _, err := store.Update(0, func(s *CascadeState) error {
		return s.Configure(cascadeTestDefinition(CascadeProtocolMieru,
			CascadeExit{ID: "narsil", Endpoint: "narsil.example.net:28621", Priority: 1, Enabled: true},
		), now)
	}); err != nil {
		t.Fatal(err)
	}

	lock, err := os.OpenFile(path+".lock", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		t.Fatal(err)
	}
	if _, err := store.Update(1, func(*CascadeState) error { return nil }); !errors.Is(err, ErrCascadeStateBusy) {
		_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
		lock.Close()
		t.Fatalf("second writer was not rejected: %v", err)
	}
	_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	lock.Close()

	// Concurrent attempts with the same expected generation: exactly one wins
	// the optimistic concurrency check.
	const writers = 8
	start := make(chan struct{})
	results := make(chan error, writers)
	var wg sync.WaitGroup
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, err := store.Update(1, func(s *CascadeState) error {
				s.Cascades[0].UpdatedAt = now.Add(time.Duration(i+1) * time.Second)
				return nil
			})
			results <- err
		}(i)
	}
	close(start)
	wg.Wait()
	close(results)
	successes, conflicts := 0, 0
	for err := range results {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, ErrCascadeStateConflict):
			conflicts++
		default:
			t.Fatalf("unexpected concurrent update error: %v", err)
		}
	}
	if successes != 1 || conflicts != writers-1 {
		t.Fatalf("concurrent updates: successes=%d conflicts=%d", successes, conflicts)
	}
	loaded, err := NewCascadeStore(path).Load()
	if err != nil || loaded.Generation != 2 {
		t.Fatalf("final state = %+v, %v", loaded, err)
	}
}
