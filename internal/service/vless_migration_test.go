package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"
)

func migrationFixture(t *testing.T) (string, string, string, map[string]any) {
	t.Helper()
	dir := t.TempDir()
	source := filepath.Join(dir, "legacy.json")
	gate := filepath.Join(dir, "gate.json")
	binary := os.Getenv("TEST_REAL_XRAY")
	if binary == "" {
		binary = filepath.Join(dir, "xray")
		if err := os.WriteFile(binary, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	private, _, short, err := GenerateVlessKeys()
	if err != nil {
		t.Fatal(err)
	}
	cfg := map[string]any{"inbounds": []any{map[string]any{"port": 24443, "protocol": "vless", "settings": map[string]any{"decryption": "none", "clients": []any{map[string]any{"email": "alice", "id": "11111111-1111-4111-8111-111111111111", "flow": "xtls-rprx-vision"}, map[string]any{"email": "", "id": "22222222-2222-4222-8222-222222222222", "flow": "xtls-rprx-vision"}}}, "streamSettings": map[string]any{"network": "tcp", "security": "reality", "realitySettings": map[string]any{"dest": "www.example.com:443", "serverNames": []string{"www.example.com"}, "privateKey": private, "shortIds": []string{short}}}}}, "outbounds": []any{map[string]any{"protocol": "freedom"}}}
	writeMigrationFixture(t, source, cfg)
	return source, gate, binary, cfg
}
func writeMigrationFixture(t *testing.T, path string, cfg map[string]any) {
	t.Helper()
	b, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(b)
	fence, _ := json.Marshal(map[string]any{"version": 1, "sha256": hex.EncodeToString(digest[:])})
	if err = os.WriteFile(path+".writer-fence", fence, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestMigrationPrepareRequiresMatchingDurableFence(t *testing.T) {
	source, gate, binary, _ := migrationFixture(t)
	if err := os.Remove(source + ".writer-fence"); err != nil {
		t.Fatal(err)
	}
	plan, err := prepareLegacyMigration(context.Background(), source, gate, binary)
	if !errors.Is(err, ErrMigrationConflict) || len(plan.Conflicts) != 1 || plan.Conflicts[0] != "legacy_writer_not_fenced" {
		t.Fatalf("missing fence accepted: plan=%+v err=%v", plan, err)
	}
	// Restore a valid marker, then corrupt the source without updating it.
	if err := os.WriteFile(source, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	plan, err = prepareLegacyMigration(context.Background(), source, gate, binary)
	if !errors.Is(err, ErrMigrationConflict) || plan.Conflicts[0] != "legacy_writer_not_fenced" {
		t.Fatalf("stale fence accepted: plan=%+v err=%v", plan, err)
	}
}

func TestMigrationPrepareWaitsForLegacyWriterLock(t *testing.T) {
	source, gate, binary, _ := migrationFixture(t)
	lock, err := os.OpenFile(source+".writer-lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); _ = lock.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	plan, err := prepareLegacyMigration(ctx, source, gate, binary)
	if !errors.Is(err, ErrMigrationConflict) || plan.Conflicts[0] != "legacy_writer_busy" {
		t.Fatalf("active writer lock not respected: plan=%+v err=%v", plan, err)
	}
}

func migrationJournalFixture(t *testing.T) (string, string, string, string, []byte, []byte) {
	t.Helper()
	dir := t.TempDir()
	legacyPath, gatePath := filepath.Join(dir, "legacy.json"), filepath.Join(dir, "gate.json")
	legacy, gate := []byte(`{"source":"synthetic-legacy","revision":1}`), []byte(`{"source":"synthetic-gate","revision":2}`)
	if err := os.WriteFile(legacyPath, legacy, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(gatePath, gate, 0600); err != nil {
		t.Fatal(err)
	}
	return legacyPath, gatePath, strings.Repeat("a", 64), hashMigrationBytes(legacy), legacy, gate
}

func TestMigrationIntentPersistsVerifiedRootOnlyBackups(t *testing.T) {
	legacyPath, gatePath, planID, legacySHA, legacy, gate := migrationJournalFixture(t)
	gateSHA := hashMigrationBytes(gate)
	if err := persistMigrationIntent(context.Background(), legacyPath, gatePath, planID, legacySHA, gateSHA, nil); err != nil {
		t.Fatal(err)
	}
	journalPath := legacyPath + ".migration-journal"
	entry, err := readMigrationJournal(journalPath)
	if err != nil {
		t.Fatal(err)
	}
	if entry.Phase != "prepared" || entry.PlanID != planID || entry.LegacySHA256 != legacySHA || entry.GateSHA256 != gateSHA {
		t.Fatalf("unexpected durable journal: %+v", entry)
	}
	journalInfo, err := os.Stat(journalPath)
	if err != nil || journalInfo.Mode().Perm() != 0600 {
		t.Fatalf("journal permissions: %v %v", journalInfo, err)
	}
	dirInfo, err := os.Stat(entry.BackupDir)
	if err != nil || !dirInfo.IsDir() || dirInfo.Mode().Perm() != 0700 {
		t.Fatalf("backup directory permissions: %v %v", dirInfo, err)
	}
	if err := verifyMigrationBackup(entry.LegacyBackup, legacySHA); err != nil {
		t.Fatalf("legacy backup: %v", err)
	}
	if err := verifyMigrationBackup(entry.GateBackup, gateSHA); err != nil {
		t.Fatalf("Gate backup: %v", err)
	}
	backupLegacy, _ := os.ReadFile(entry.LegacyBackup)
	backupGate, _ := os.ReadFile(entry.GateBackup)
	if string(backupLegacy) != string(legacy) || string(backupGate) != string(gate) {
		t.Fatal("backup copies differ from their revisions")
	}
	liveLegacy, _ := os.ReadFile(legacyPath)
	liveGate, _ := os.ReadFile(gatePath)
	if string(liveLegacy) != string(legacy) || string(liveGate) != string(gate) {
		t.Fatal("intent stage changed live configurations")
	}
}

func TestMigrationJournalRejectsCorruptRecoveryCopy(t *testing.T) {
	legacyPath, gatePath, planID, legacySHA, _, gate := migrationJournalFixture(t)
	if err := persistMigrationIntent(context.Background(), legacyPath, gatePath, planID, legacySHA, hashMigrationBytes(gate), nil); err != nil {
		t.Fatal(err)
	}
	entry, err := readMigrationJournal(legacyPath + ".migration-journal")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entry.GateBackup, []byte(`{"tampered":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readMigrationJournal(legacyPath + ".migration-journal"); err == nil {
		t.Fatal("recovery accepted a corrupt Gate backup")
	}
}

func TestMigrationIntentRejectsStaleRevisionAndExistingJournal(t *testing.T) {
	t.Run("stale source", func(t *testing.T) {
		legacyPath, gatePath, planID, legacySHA, _, gate := migrationJournalFixture(t)
		if err := os.WriteFile(legacyPath, []byte(`{"changed":true}`), 0600); err != nil {
			t.Fatal(err)
		}
		if err := persistMigrationIntent(context.Background(), legacyPath, gatePath, planID, legacySHA, hashMigrationBytes(gate), nil); err == nil {
			t.Fatal("stale source accepted")
		}
		if _, err := os.Lstat(legacyPath + ".migration-journal"); !os.IsNotExist(err) {
			t.Fatalf("journal created for stale plan: %v", err)
		}
	})
	t.Run("stale Gate", func(t *testing.T) {
		legacyPath, gatePath, planID, legacySHA, _, gate := migrationJournalFixture(t)
		if err := os.WriteFile(gatePath, []byte(`{"changed":true}`), 0600); err != nil {
			t.Fatal(err)
		}
		if err := persistMigrationIntent(context.Background(), legacyPath, gatePath, planID, legacySHA, hashMigrationBytes(gate), nil); err == nil {
			t.Fatal("stale Gate config accepted")
		}
		if _, err := os.Lstat(legacyPath + ".migration-journal"); !os.IsNotExist(err) {
			t.Fatalf("journal created for stale plan: %v", err)
		}
	})
	t.Run("existing ambiguous journal", func(t *testing.T) {
		legacyPath, gatePath, planID, legacySHA, _, gate := migrationJournalFixture(t)
		journalPath := legacyPath + ".migration-journal"
		if err := os.WriteFile(journalPath, []byte("partial"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := persistMigrationIntent(context.Background(), legacyPath, gatePath, planID, legacySHA, hashMigrationBytes(gate), nil); err == nil {
			t.Fatal("existing journal overwritten")
		}
		data, _ := os.ReadFile(journalPath)
		if string(data) != "partial" {
			t.Fatal("ambiguous journal was changed")
		}
	})
}

func TestMigrationIntentFaultLeavesRecoverableJournalAndVisibleCopies(t *testing.T) {
	for _, stage := range []string{"after_intent", "legacy_partial_write", "gate_partial_write", "before_prepared"} {
		t.Run(stage, func(t *testing.T) {
			legacyPath, gatePath, planID, legacySHA, legacy, gate := migrationJournalFixture(t)
			gateSHA := hashMigrationBytes(gate)
			injected := errors.New("injected interruption")
			fault := func(current string) error {
				if current == stage {
					return injected
				}
				return nil
			}
			err := persistMigrationIntent(context.Background(), legacyPath, gatePath, planID, legacySHA, gateSHA, fault)
			if !errors.Is(err, injected) {
				t.Fatalf("fault was not injected: %v", err)
			}
			// Simulate a fresh process by reopening the durable journal and backups.
			entry, err := readMigrationJournal(legacyPath + ".migration-journal")
			if err != nil || entry.Phase != "intent" {
				t.Fatalf("intent not recoverable: %+v %v", entry, err)
			}
			if entry.LegacySHA256 != legacySHA || entry.GateSHA256 != gateSHA {
				t.Fatalf("journal lost expected revisions: %+v", entry)
			}
			if _, err := os.Stat(entry.LegacyBackup); err == nil && verifyMigrationBackup(entry.LegacyBackup, legacySHA) != nil {
				t.Fatal("visible legacy backup failed verification")
			}
			if _, err := os.Stat(entry.GateBackup); err == nil && verifyMigrationBackup(entry.GateBackup, gateSHA) != nil {
				t.Fatal("visible Gate backup failed verification")
			}
			if stage == "before_prepared" {
				if err := verifyMigrationBackup(entry.LegacyBackup, legacySHA); err != nil {
					t.Fatal(err)
				}
				if err := verifyMigrationBackup(entry.GateBackup, gateSHA); err != nil {
					t.Fatal(err)
				}
			}
			liveLegacy, _ := os.ReadFile(legacyPath)
			liveGate, _ := os.ReadFile(gatePath)
			if string(liveLegacy) != string(legacy) || string(liveGate) != string(gate) {
				t.Fatal("fault path changed live configuration")
			}
		})
	}
}

func TestMigrationIntentWaitsForSharedWriterLock(t *testing.T) {
	legacyPath, gatePath, planID, legacySHA, _, gate := migrationJournalFixture(t)
	lock, err := os.OpenFile(legacyPath+".writer-lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); _ = lock.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	err = persistMigrationIntent(ctx, legacyPath, gatePath, planID, legacySHA, hashMigrationBytes(gate), nil)
	if err == nil {
		t.Fatal("intent preparation passed active writer lock")
	}
	if _, err := os.Lstat(legacyPath + ".migration-journal"); !os.IsNotExist(err) {
		t.Fatalf("journal created while writer active: %v", err)
	}
}

func migrationRecoveryController(t *testing.T) (*SystemVlessController, string, string, string) {
	t.Helper()
	legacyPath, gatePath, _, _ := migrationFixture(t)
	legacy, err := os.ReadFile(legacyPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(gatePath, legacy, 0600); err != nil {
		t.Fatal(err)
	}
	controller := &SystemVlessController{
		ConfigPath: gatePath, LegacyConfigPath: legacyPath, recoveryLockTimeout: 75 * time.Millisecond,
		commandRunner: func(context.Context, string, ...string) (string, error) { return "", nil },
	}
	return controller, legacyPath, gatePath, hashMigrationBytes(legacy)
}

func TestVlessStartupRecoveryAllowsNoJournalAndVerifiedPrepared(t *testing.T) {
	t.Run("no journal", func(t *testing.T) {
		controller, _, _, _ := migrationRecoveryController(t)
		called := false
		if err := controller.withVlessMutationLock(func() error { called = true; return nil }); err != nil || !called {
			t.Fatalf("no-journal state should allow mutation: called=%v err=%v", called, err)
		}
	})
	t.Run("complete prepared then future restart", func(t *testing.T) {
		controller, legacyPath, gatePath, legacySHA := migrationRecoveryController(t)
		gateBytes, err := os.ReadFile(gatePath)
		if err != nil {
			t.Fatal(err)
		}
		binary := filepath.Join(t.TempDir(), "xray")
		if err := os.WriteFile(binary, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
			t.Fatal(err)
		}
		controller.BinaryPath = binary
		if err := persistMigrationIntent(context.Background(), legacyPath, gatePath, strings.Repeat("b", 64), legacySHA, hashMigrationBytes(gateBytes), nil); err != nil {
			t.Fatal(err)
		}
		if _, err := controller.AddVlessClient("after-recovery"); err != nil {
			t.Fatalf("verified prepared state blocked VLESS CRUD: %v", err)
		}
		entry, err := readMigrationJournal(legacyPath + ".migration-journal")
		if err != nil || entry.Phase != "recovered_noop" {
			t.Fatalf("no-op recovery phase missing: %+v %v", entry, err)
		}
		// A second controller models a process restart after Gate CRUD changed the
		// destination hash. The terminal no-op phase still permits the next write.
		restarted := &SystemVlessController{ConfigPath: gatePath, LegacyConfigPath: legacyPath, BinaryPath: binary, commandRunner: controller.commandRunner, recoveryLockTimeout: 75 * time.Millisecond}
		if _, err := restarted.AddVlessClient("after-restart"); err != nil {
			t.Fatalf("recovered_noop should survive restart and permit CRUD: %v", err)
		}
	})
	t.Run("complete intent after interrupted phase update", func(t *testing.T) {
		controller, legacyPath, gatePath, legacySHA := migrationRecoveryController(t)
		gateBytes, err := os.ReadFile(gatePath)
		if err != nil {
			t.Fatal(err)
		}
		binary := filepath.Join(t.TempDir(), "xray")
		if err := os.WriteFile(binary, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
			t.Fatal(err)
		}
		controller.BinaryPath = binary
		fault := func(stage string) error {
			if stage == "before_prepared" {
				return errors.New("simulated stop before phase update")
			}
			return nil
		}
		if err := persistMigrationIntent(context.Background(), legacyPath, gatePath, strings.Repeat("d", 64), legacySHA, hashMigrationBytes(gateBytes), fault); err == nil {
			t.Fatal("phase update fault not injected")
		}
		if _, err := controller.AddVlessClient("intent-recovered"); err != nil {
			t.Fatalf("complete no-side-effect intent did not recover: %v", err)
		}
		entry, err := readMigrationJournal(legacyPath + ".migration-journal")
		if err != nil || entry.Phase != "recovered_noop" {
			t.Fatalf("intent not durably retired: %+v %v", entry, err)
		}
	})
}

func TestVlessStartupRecoveryBlocksPartialCorruptAndUnknownStates(t *testing.T) {
	for _, state := range []string{"partial", "corrupt", "future", "journal_temp"} {
		t.Run(state, func(t *testing.T) {
			controller, legacyPath, gatePath, legacySHA := migrationRecoveryController(t)
			gateBytes, err := os.ReadFile(gatePath)
			if err != nil {
				t.Fatal(err)
			}
			planID := strings.Repeat("c", 64)
			switch state {
			case "partial":
				fault := func(stage string) error {
					if stage == "gate_partial_write" {
						return errors.New("simulated stop")
					}
					return nil
				}
				if err := persistMigrationIntent(context.Background(), legacyPath, gatePath, planID, legacySHA, hashMigrationBytes(gateBytes), fault); err == nil {
					t.Fatal("fault not injected")
				}
			case "corrupt":
				if err := os.WriteFile(legacyPath+".migration-journal", []byte("partial"), 0600); err != nil {
					t.Fatal(err)
				}
			case "future":
				entry := MigrationJournal{PlanID: planID, Phase: "future", LegacyPath: legacyPath, GatePath: gatePath, LegacySHA256: legacySHA, GateSHA256: hashMigrationBytes(gateBytes)}
				if err := writeNewJournal(legacyPath+".migration-journal", entry); err != nil {
					t.Fatal(err)
				}
			case "journal_temp":
				path := filepath.Join(filepath.Dir(legacyPath), ".migration-journal-interrupted")
				if err := os.WriteFile(path, []byte("partial"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			// Safe read-only diagnostics remain available while writes are fenced.
			if _, err := controller.GetConfig(); err != nil {
				t.Fatalf("read-only config diagnostic failed: %v", err)
			}
			before, err := os.ReadFile(gatePath)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := controller.AddVlessClient("blocked"); err == nil {
				t.Fatal("VLESS CRUD passed unsafe startup recovery")
			}
			after, err := os.ReadFile(gatePath)
			if err != nil || string(before) != string(after) {
				t.Fatalf("blocked CRUD changed Gate config: %v", err)
			}
			called := false
			if err := controller.withVlessMutationLock(func() error { called = true; return nil }); err == nil || called {
				t.Fatalf("%s recovery state did not fail closed: called=%v err=%v", state, called, err)
			}
			artifact := legacyPath + ".migration-journal"
			if state == "journal_temp" {
				artifact = filepath.Join(filepath.Dir(legacyPath), ".migration-journal-interrupted")
			}
			if _, err := os.Lstat(artifact); err != nil {
				t.Fatalf("recovery artifact not preserved: %v", err)
			}
		})
	}
}

func TestVlessStartupRecoveryRefusesConcurrentWriter(t *testing.T) {
	controller, legacyPath, _, _ := migrationRecoveryController(t)
	lock, err := os.OpenFile(legacyPath+".writer-lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); _ = lock.Close() }()
	called := false
	err = controller.withVlessMutationLock(func() error { called = true; return nil })
	if err == nil || called {
		t.Fatalf("active writer was ignored: called=%v err=%v", called, err)
	}
}

func TestArchiveRecoveredNoopJournalPreservesBackupsAndAllowsRestart(t *testing.T) {
	controller, legacyPath, gatePath, legacySHA := migrationRecoveryController(t)
	legacyBefore, _ := os.ReadFile(legacyPath)
	gateBefore, _ := os.ReadFile(gatePath)
	planID := strings.Repeat("e", 64)
	if err := persistMigrationIntent(context.Background(), legacyPath, gatePath, planID, legacySHA, hashMigrationBytes(gateBefore), nil); err != nil {
		t.Fatal(err)
	}
	if err := controller.withVlessMutationLock(func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	entry, err := readMigrationJournal(legacyPath + ".migration-journal")
	if err != nil || entry.Phase != "recovered_noop" {
		t.Fatalf("no-op checkpoint missing: %+v %v", entry, err)
	}
	archive, err := ArchiveRecoveredNoopJournal(context.Background(), legacyPath, gatePath, planID, legacySHA, hashMigrationBytes(gateBefore))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(legacyPath + ".migration-journal"); !os.IsNotExist(err) {
		t.Fatalf("active journal remains: %v", err)
	}
	archived, err := readArchivedNoopJournal(archive, legacyPath)
	if err != nil || archived.PlanID != planID {
		t.Fatalf("archive invalid: %+v %v", archived, err)
	}
	if err := verifyMigrationBackup(archived.LegacyBackup, legacySHA); err != nil {
		t.Fatal(err)
	}
	if err := verifyMigrationBackup(archived.GateBackup, hashMigrationBytes(gateBefore)); err != nil {
		t.Fatal(err)
	}
	legacyAfter, _ := os.ReadFile(legacyPath)
	gateAfter, _ := os.ReadFile(gatePath)
	if string(legacyBefore) != string(legacyAfter) || string(gateBefore) != string(gateAfter) {
		t.Fatal("archive changed a live configuration")
	}
	// Startup after archival accepts the retained receipt and backups; a second
	// invocation is safe even if the caller did not receive the first response.
	if err := controller.withVlessMutationLock(func() error { return nil }); err != nil {
		t.Fatalf("archived no-op blocked restart: %v", err)
	}
	retry, err := ArchiveRecoveredNoopJournal(context.Background(), legacyPath, gatePath, planID, legacySHA, hashMigrationBytes(gateBefore))
	if err != nil || retry != archive {
		t.Fatalf("archive retry failed: %q %v", retry, err)
	}
	if _, err := ArchiveRecoveredNoopJournal(context.Background(), legacyPath, gatePath, planID, legacySHA, strings.Repeat("0", 64)); err == nil {
		t.Fatal("archive retry accepted a stale Gate digest")
	}
}

func TestArchiveRecoveredNoopJournalRejectsAmbiguousAndStaleState(t *testing.T) {
	t.Run("stale digest", func(t *testing.T) {
		controller, legacyPath, gatePath, legacySHA := migrationRecoveryController(t)
		gate, _ := os.ReadFile(gatePath)
		planID := strings.Repeat("f", 64)
		if err := persistMigrationIntent(context.Background(), legacyPath, gatePath, planID, legacySHA, hashMigrationBytes(gate), nil); err != nil {
			t.Fatal(err)
		}
		if err := controller.withVlessMutationLock(func() error { return nil }); err != nil {
			t.Fatal(err)
		}
		if _, err := ArchiveRecoveredNoopJournal(context.Background(), legacyPath, gatePath, planID, strings.Repeat("0", 64), hashMigrationBytes(gate)); err == nil {
			t.Fatal("stale source digest accepted")
		}
		if _, err := os.Stat(legacyPath + ".migration-journal"); err != nil {
			t.Fatal("stale archive removed journal")
		}
	})
	t.Run("partial intent", func(t *testing.T) {
		_, legacyPath, gatePath, legacySHA := migrationRecoveryController(t)
		gate, _ := os.ReadFile(gatePath)
		planID := strings.Repeat("9", 64)
		fault := func(stage string) error {
			if stage == "gate_partial_write" {
				return errors.New("interrupted")
			}
			return nil
		}
		if err := persistMigrationIntent(context.Background(), legacyPath, gatePath, planID, legacySHA, hashMigrationBytes(gate), fault); err == nil {
			t.Fatal("fault not injected")
		}
		if _, err := ArchiveRecoveredNoopJournal(context.Background(), legacyPath, gatePath, planID, legacySHA, hashMigrationBytes(gate)); err == nil {
			t.Fatal("partial intent archived")
		}
		if _, err := os.Stat(legacyPath + ".migration-journal"); err != nil {
			t.Fatal("partial journal was removed")
		}
	})
	t.Run("conflicting archive", func(t *testing.T) {
		_, legacyPath, gatePath, legacySHA := migrationRecoveryController(t)
		gate, _ := os.ReadFile(gatePath)
		planID := strings.Repeat("7", 64)
		if err := persistMigrationIntent(context.Background(), legacyPath, gatePath, planID, legacySHA, hashMigrationBytes(gate), nil); err != nil {
			t.Fatal(err)
		}
		if err := recoverVlessMigrationUnderLock(legacyPath, gatePath); err != nil {
			t.Fatal(err)
		}
		archivePath := legacyPath + ".migration-journal.archive." + planID
		if err := os.WriteFile(archivePath, []byte("foreign"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := ArchiveRecoveredNoopJournal(context.Background(), legacyPath, gatePath, planID, legacySHA, hashMigrationBytes(gate)); err == nil {
			t.Fatal("conflicting archive overwritten")
		}
		if _, err := os.Stat(legacyPath + ".migration-journal"); err != nil {
			t.Fatal("ambiguous journal was removed")
		}
	})
	t.Run("interrupted hard link", func(t *testing.T) {
		controller, legacyPath, gatePath, legacySHA := migrationRecoveryController(t)
		gate, _ := os.ReadFile(gatePath)
		planID := strings.Repeat("6", 64)
		if err := persistMigrationIntent(context.Background(), legacyPath, gatePath, planID, legacySHA, hashMigrationBytes(gate), nil); err != nil {
			t.Fatal(err)
		}
		if err := controller.withVlessMutationLock(func() error { return nil }); err != nil {
			t.Fatal(err)
		}
		journalPath := legacyPath + ".migration-journal"
		archivePath := journalPath + ".archive." + planID
		if err := os.Link(journalPath, archivePath); err != nil {
			t.Fatal(err)
		}
		if _, err := ArchiveRecoveredNoopJournal(context.Background(), legacyPath, gatePath, planID, legacySHA, hashMigrationBytes(gate)); err != nil {
			t.Fatalf("restart did not finish interrupted archive: %v", err)
		}
		if _, err := os.Stat(journalPath); !os.IsNotExist(err) {
			t.Fatalf("active journal remains after recovery: %v", err)
		}
		if _, err := readArchivedNoopJournal(archivePath, legacyPath); err != nil {
			t.Fatalf("archive receipt lost after recovery: %v", err)
		}
	})
	t.Run("active writer", func(t *testing.T) {
		_, legacyPath, gatePath, legacySHA := migrationRecoveryController(t)
		gate, _ := os.ReadFile(gatePath)
		planID := strings.Repeat("8", 64)
		if err := persistMigrationIntent(context.Background(), legacyPath, gatePath, planID, legacySHA, hashMigrationBytes(gate), nil); err != nil {
			t.Fatal(err)
		}
		lock, err := os.OpenFile(legacyPath+".writer-lock", os.O_CREATE|os.O_RDWR, 0600)
		if err != nil {
			t.Fatal(err)
		}
		if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); _ = lock.Close() }()
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		if _, err := ArchiveRecoveredNoopJournal(ctx, legacyPath, gatePath, planID, legacySHA, hashMigrationBytes(gate)); err == nil {
			t.Fatal("archive ignored active writer")
		}
		if _, err := os.Stat(legacyPath + ".migration-journal"); err != nil {
			t.Fatal("busy archive removed journal")
		}
	})
}
func TestMigrationPrepareReadOnlyAndRedacted(t *testing.T) {
	source, gate, binary, cfg := migrationFixture(t)
	before, _ := os.ReadFile(source)
	plan, err := prepareLegacyMigration(context.Background(), source, gate, binary)
	if err != nil {
		t.Fatal(err)
	}
	if plan.ClientsCount != 2 || plan.PlanID == "" || plan.CommitAvailable || len(plan.Conflicts) != 0 {
		t.Fatalf("invalid plan %+v", plan)
	}
	after, _ := os.ReadFile(source)
	if string(before) != string(after) {
		t.Fatal("source was changed")
	}
	if _, err := os.Stat(gate); !os.IsNotExist(err) {
		t.Fatal("Gate configuration was created")
	}
	serialized, _ := json.Marshal(plan)
	reality := cfg["inbounds"].([]any)[0].(map[string]any)["streamSettings"].(map[string]any)["realitySettings"].(map[string]any)
	if strings.Contains(string(serialized), reality["privateKey"].(string)) || strings.Contains(string(serialized), "11111111-1111-4111-8111-111111111111") {
		t.Fatal("private data in plan")
	}
}
func TestMigrationPrepareRejectsConflicts(t *testing.T) {
	t.Run("journal present", func(t *testing.T) {
		source, gate, binary, _ := migrationFixture(t)
		if err := os.WriteFile(source+".migration-journal", []byte("ambiguous"), 0600); err != nil {
			t.Fatal(err)
		}
		plan, err := prepareLegacyMigration(context.Background(), source, gate, binary)
		if !errors.Is(err, ErrMigrationConflict) || len(plan.Conflicts) != 1 || plan.Conflicts[0] != "migration_journal_present" {
			t.Fatalf("journal state accepted: plan=%+v err=%v", plan, err)
		}
	})
	t.Run("gate exists", func(t *testing.T) {
		source, gate, binary, _ := migrationFixture(t)
		_ = os.WriteFile(gate, []byte("{}"), 0600)
		plan, err := prepareLegacyMigration(context.Background(), source, gate, binary)
		if !errors.Is(err, ErrMigrationConflict) || len(plan.Conflicts) == 0 || plan.PlanID != "" {
			t.Fatal("existing Gate config accepted")
		}
	})
	t.Run("duplicate uuid", func(t *testing.T) {
		source, gate, binary, cfg := migrationFixture(t)
		ib := cfg["inbounds"].([]any)[0].(map[string]any)
		clients := ib["settings"].(map[string]any)["clients"].([]any)
		clients[1].(map[string]any)["id"] = clients[0].(map[string]any)["id"]
		writeMigrationFixture(t, source, cfg)
		plan, err := prepareLegacyMigration(context.Background(), source, gate, binary)
		if !errors.Is(err, ErrMigrationConflict) || plan.Conflicts[0] != "invalid_or_duplicate_uuid" {
			t.Fatal("duplicate UUID accepted")
		}
	})
	t.Run("duplicate names", func(t *testing.T) {
		source, gate, binary, cfg := migrationFixture(t)
		ib := cfg["inbounds"].([]any)[0].(map[string]any)
		clients := ib["settings"].(map[string]any)["clients"].([]any)
		clients[1].(map[string]any)["email"] = "ALICE"
		writeMigrationFixture(t, source, cfg)
		plan, err := prepareLegacyMigration(context.Background(), source, gate, binary)
		if !errors.Is(err, ErrMigrationConflict) || plan.Conflicts[0] != "invalid_or_duplicate_name" {
			t.Fatal("duplicate names accepted")
		}
	})
	t.Run("unknown fields", func(t *testing.T) {
		source, gate, binary, cfg := migrationFixture(t)
		cfg["routing"] = map[string]any{}
		writeMigrationFixture(t, source, cfg)
		plan, err := prepareLegacyMigration(context.Background(), source, gate, binary)
		if !errors.Is(err, ErrMigrationConflict) || plan.Conflicts[0] != "unsupported_configuration" {
			t.Fatal("unknown fields accepted")
		}
	})
}

func TestMigrationPrepareDetectsConcurrentSourceChange(t *testing.T) {
	source, gate, _, _ := migrationFixture(t)
	binary := filepath.Join(t.TempDir(), "xray")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nprintf \" \" >> \"$4\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	plan, err := prepareLegacyMigration(context.Background(), source, gate, binary)
	if !errors.Is(err, ErrMigrationConflict) || len(plan.Conflicts) != 1 || plan.Conflicts[0] != "configuration_changed" || plan.PlanID != "" {
		t.Fatal("source race accepted")
	}
}
func TestMigrationPrepareRejectsSymlink(t *testing.T) {
	source, gate, binary, _ := migrationFixture(t)
	link := filepath.Join(t.TempDir(), "link.json")
	if err := os.Symlink(source, link); err != nil {
		t.Fatal(err)
	}
	if _, err := prepareLegacyMigration(context.Background(), link, gate, binary); err == nil {
		t.Fatal("symlink accepted")
	}
}

func TestMigrationPrepareFailsClosedWhenXrayFailsOrIsCancelled(t *testing.T) {
	for _, tc := range []struct {
		name, program string
		cancelled     bool
	}{{"missing", "", false}, {"xray exits", "#!/bin/sh\nexit 1\n", false}, {"cancelled", "#!/bin/sh\nexit 0\n", true}} {
		t.Run(tc.name, func(t *testing.T) {
			source, gate, _, _ := migrationFixture(t)
			binary := filepath.Join(t.TempDir(), "xray")
			if tc.program != "" {
				if err := os.WriteFile(binary, []byte(tc.program), 0700); err != nil {
					t.Fatal(err)
				}
			}
			before, err := os.ReadFile(source)
			if err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			if tc.cancelled {
				cancelCtx, cancel := context.WithCancel(ctx)
				cancel()
				ctx = cancelCtx
			}
			plan, err := prepareLegacyMigration(ctx, source, gate, binary)
			if !errors.Is(err, ErrMigrationConflict) || plan == nil || plan.PlanID != "" || plan.CommitAvailable || len(plan.Conflicts) != 1 || plan.Conflicts[0] != "xray_validation_failed" {
				t.Fatal("validation failure did not fail closed")
			}
			after, _ := os.ReadFile(source)
			if string(before) != string(after) {
				t.Fatal("source changed during failure")
			}
			if _, err := os.Lstat(gate); !os.IsNotExist(err) {
				t.Fatal("Gate config created during failure")
			}
		})
	}
}
func TestMigrationPrepareDetectsGateCreationDuringValidation(t *testing.T) {
	source, gate, _, _ := migrationFixture(t)
	binary := filepath.Join(t.TempDir(), "xray")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\ntouch \"$TEST_GATE_CONFIG\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_GATE_CONFIG", gate)
	before, _ := os.ReadFile(source)
	plan, err := prepareLegacyMigration(context.Background(), source, gate, binary)
	if !errors.Is(err, ErrMigrationConflict) || plan.PlanID != "" || plan.CommitAvailable || plan.Conflicts[0] != "configuration_changed" {
		t.Fatal("concurrent Gate creation accepted")
	}
	after, _ := os.ReadFile(source)
	if string(before) != string(after) {
		t.Fatal("source changed")
	}
}

type migrationSwitchFake struct {
	oldActive         bool
	newActive         bool
	writersControlled bool
	port              int
	fail              string
	steps             []string
}

func (f *migrationSwitchFake) record(step string) error {
	f.steps = append(f.steps, step)
	if f.fail == step {
		return errors.New("injected " + step)
	}
	return nil
}
func (f *migrationSwitchFake) ValidateCandidate(_ context.Context, path string) error {
	if err := f.record("validate"); err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		return errors.New("candidate is not private")
	}
	return nil
}
func (f *migrationSwitchFake) VerifyWriterControl(context.Context, string, string) error {
	if !f.writersControlled {
		return errors.New("synthetic writer control not confirmed")
	}
	return nil
}
func (f *migrationSwitchFake) InspectServices(context.Context) (migrationServiceSnapshot, error) {
	if err := f.record("inspect"); err != nil {
		return migrationServiceSnapshot{}, err
	}
	port := f.port
	if port == 0 {
		port = 24443
	}
	state := migrationServiceSnapshot{OldActive: f.oldActive, NewActive: f.newActive}
	if f.oldActive {
		state.OldListenerReady, state.OldListenerPort = true, port
	}
	if f.newActive {
		state.NewListenerReady, state.NewListenerPort = true, port
	}
	return state, nil
}
func (f *migrationSwitchFake) StopOld(context.Context) error {
	if err := f.record("stop_old"); err != nil {
		return err
	}
	f.oldActive = false
	return nil
}
func (f *migrationSwitchFake) StopNew(context.Context) error {
	if err := f.record("stop_new"); err != nil {
		return err
	}
	f.newActive = false
	return nil
}
func (f *migrationSwitchFake) StartNew(context.Context) error {
	f.newActive = true // model a partial start even when the runner reports failure
	return f.record("start_new")
}
func (f *migrationSwitchFake) StartOld(context.Context) error {
	if err := f.record("start_old"); err != nil {
		return err
	}
	f.oldActive = true
	return nil
}
func (f *migrationSwitchFake) WaitNewListener(context.Context) error {
	if err := f.record("listener_new"); err != nil {
		return err
	}
	if !f.newActive {
		return errors.New("new service is not active")
	}
	return nil
}
func (f *migrationSwitchFake) WaitOldListener(context.Context) error {
	if err := f.record("listener_old"); err != nil {
		return err
	}
	if !f.oldActive {
		return errors.New("old service is not active")
	}
	return nil
}

func migrationSwitchFixture(t *testing.T) (string, string, string, []byte, []byte, string, string) {
	t.Helper()
	legacyPath, gatePath, _, _ := migrationFixture(t)
	legacy, err := os.ReadFile(legacyPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(gatePath, legacy, 0600); err != nil {
		t.Fatal(err)
	}
	gate := append([]byte(nil), legacy...)
	planID := strings.Repeat("c", 64)
	legacySHA, gateSHA := hashMigrationBytes(legacy), hashMigrationBytes(gate)
	if err := persistMigrationIntent(context.Background(), legacyPath, gatePath, planID, legacySHA, gateSHA, nil); err != nil {
		t.Fatal(err)
	}
	return legacyPath, gatePath, planID, legacy, gate, legacySHA, gateSHA
}

func assertVlessSwitchPhaseBlocksMutation(t *testing.T, legacyPath, gatePath string) {
	t.Helper()
	controller := &SystemVlessController{LegacyConfigPath: legacyPath, ConfigPath: gatePath, recoveryLockTimeout: 75 * time.Millisecond}
	called := false
	err := controller.withVlessMutationLock(func() error { called = true; return nil })
	if err == nil || called {
		t.Fatalf("switch diagnostic phase must fail closed: called=%v err=%v", called, err)
	}
}

func countMigrationTestStep(steps []string, name string) int {
	count := 0
	for _, step := range steps {
		if step == name {
			count++
		}
	}
	return count
}

func TestPreparedMigrationSwitchWithFakeRunner(t *testing.T) {
	legacyPath, gatePath, planID, legacy, oldGate, legacySHA, gateSHA := migrationSwitchFixture(t)
	var cfg map[string]any
	if err := json.Unmarshal(legacy, &cfg); err != nil {
		t.Fatal(err)
	}
	candidate, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	runner := &migrationSwitchFake{oldActive: true, writersControlled: true}
	if err := runPreparedVlessMigrationSwitch(context.Background(), legacyPath, gatePath, planID, legacySHA, gateSHA, candidate, runner, nil); err != nil {
		t.Fatal(err)
	}
	installed, err := os.ReadFile(gatePath)
	if err != nil || string(installed) != string(candidate) {
		t.Fatalf("candidate not installed: %v", err)
	}
	if !runner.newActive || runner.oldActive {
		t.Fatalf("unexpected service state: %+v", runner)
	}
	entry, err := readMigrationJournal(legacyPath + ".migration-journal")
	if err != nil || entry.Phase != "switch_complete" || entry.CandidateSHA256 != hashMigrationBytes(candidate) {
		t.Fatalf("switch journal: %+v %v", entry, err)
	}
	if !hasMigrationEvent(entry.Events, "before:old_stop") || !hasMigrationEvent(entry.Events, "after:old_stop") || !hasMigrationEvent(entry.Events, "before:gate_install") || !hasMigrationEvent(entry.Events, "after:gate_install") || !hasMigrationEvent(entry.Events, "before:new_start") || !hasMigrationEvent(entry.Events, "after:new_listener") {
		t.Fatalf("side effects not bracketed in journal: %v", entry.Events)
	}
	if err := verifyMigrationBackup(entry.GateBackup, gateSHA); err != nil {
		t.Fatal(err)
	}
	if liveLegacy, _ := os.ReadFile(legacyPath); string(liveLegacy) != string(legacy) {
		t.Fatal("legacy source changed")
	}
	if err := runPreparedVlessMigrationSwitch(context.Background(), legacyPath, gatePath, planID, legacySHA, gateSHA, candidate, runner, nil); err != nil {
		t.Fatalf("idempotent retry failed: %v", err)
	}
	if countMigrationTestStep(runner.steps, "stop_old") != 1 || countMigrationTestStep(runner.steps, "start_new") != 1 {
		t.Fatalf("idempotent retry repeated effects: %v", runner.steps)
	}
	assertVlessSwitchPhaseBlocksMutation(t, legacyPath, gatePath)
	terminalBefore, _ := readMigrationJournal(legacyPath + ".migration-journal")
	if err := recoverVlessMigrationSwitch(context.Background(), legacyPath, gatePath, planID, legacySHA, gateSHA, runner, nil); err != nil {
		t.Fatalf("terminal confirmation failed: %v", err)
	}
	if err := recoverVlessMigrationSwitch(context.Background(), legacyPath, gatePath, planID, legacySHA, gateSHA, runner, nil); err != nil {
		t.Fatalf("repeated terminal confirmation failed: %v", err)
	}
	terminalAfter, _ := readMigrationJournal(legacyPath + ".migration-journal")
	if !reflect.DeepEqual(terminalBefore, terminalAfter) {
		t.Fatal("terminal confirmation was not idempotent")
	}
	if string(oldGate) != string(legacy) {
		t.Fatal("fixture did not start with expected previous Gate config")
	}
}

func createInFlightMigrationSwitch(t *testing.T) (string, string, string, string, string, string, []byte, *migrationSwitchFake) {
	t.Helper()
	legacyPath, gatePath, planID, legacy, _, legacySHA, gateSHA := migrationSwitchFixture(t)
	var cfg map[string]any
	if err := json.Unmarshal(legacy, &cfg); err != nil {
		t.Fatal(err)
	}
	candidate, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	entry, err := readMigrationJournal(legacyPath + ".migration-journal")
	if err != nil {
		t.Fatal(err)
	}
	entry.CandidateSHA256 = hashMigrationBytes(candidate)
	entry.Phase = "gate_start_started"
	entry.Events = []string{
		"before:candidate_validation", "after:candidate_validation",
		"before:old_stop", "after:old_stop",
		"before:gate_install", "after:gate_install",
		"before:new_start",
	}
	if err := writeMigrationJournalUnlocked(legacyPath+".migration-journal", *entry); err != nil {
		t.Fatal(err)
	}
	if err := replaceConfigAtomically(gatePath, candidate); err != nil {
		t.Fatal(err)
	}
	runner := &migrationSwitchFake{newActive: true, writersControlled: true}
	return legacyPath, gatePath, planID, legacySHA, gateSHA, entry.CandidateSHA256, candidate, runner
}

func TestInFlightMigrationRecoveryAfterProcessRestartRollsBack(t *testing.T) {
	legacyPath, gatePath, planID, legacySHA, gateSHA, _, _, runner := createInFlightMigrationSwitch(t)
	err := recoverVlessMigrationSwitch(context.Background(), legacyPath, gatePath, planID, legacySHA, gateSHA, runner, nil)
	if err != nil {
		t.Fatal(err)
	}
	entry, err := readMigrationJournal(legacyPath + ".migration-journal")
	if err != nil || entry.Phase != "rolled_back" {
		t.Fatalf("recovery phase=%+v err=%v", entry, err)
	}
	legacy, _ := os.ReadFile(legacyPath)
	gate, _ := os.ReadFile(gatePath)
	if hashMigrationBytes(legacy) != legacySHA || hashMigrationBytes(gate) != gateSHA || !runner.oldActive || runner.newActive {
		t.Fatalf("restart recovery did not restore original state: runner=%+v", runner)
	}
	assertVlessSwitchPhaseBlocksMutation(t, legacyPath, gatePath)
}

func TestInFlightMigrationRecoveryRejectsForeignConfigOrUncontrolledWriters(t *testing.T) {
	t.Run("foreign config", func(t *testing.T) {
		legacyPath, gatePath, planID, legacySHA, gateSHA, _, _, runner := createInFlightMigrationSwitch(t)
		foreign := []byte(`{"foreign":true}`)
		if err := os.WriteFile(gatePath, foreign, 0600); err != nil {
			t.Fatal(err)
		}
		if err := recoverVlessMigrationSwitch(context.Background(), legacyPath, gatePath, planID, legacySHA, gateSHA, runner, nil); err == nil {
			t.Fatal("recovery overwrote a foreign Gate config")
		}
		got, _ := os.ReadFile(gatePath)
		entry, journalErr := readMigrationJournal(legacyPath + ".migration-journal")
		if string(got) != string(foreign) || journalErr != nil || entry.Phase != "gate_start_started" || len(runner.steps) != 0 {
			t.Fatalf("foreign state was changed: entry=%+v runner=%+v", entry, runner)
		}
	})
	t.Run("writer control absent", func(t *testing.T) {
		legacyPath, gatePath, planID, legacySHA, gateSHA, candidateSHA, candidate, runner := createInFlightMigrationSwitch(t)
		runner.writersControlled = false
		if err := recoverVlessMigrationSwitch(context.Background(), legacyPath, gatePath, planID, legacySHA, gateSHA, runner, nil); err == nil {
			t.Fatal("valid marker alone was treated as writer control")
		}
		got, _ := os.ReadFile(gatePath)
		entry, journalErr := readMigrationJournal(legacyPath + ".migration-journal")
		if hashMigrationBytes(got) != candidateSHA || string(got) != string(candidate) || journalErr != nil || entry.Phase != "gate_start_started" || len(runner.steps) != 0 {
			t.Fatalf("uncontrolled state was mutated: entry=%+v runner=%+v", entry, runner)
		}
	})
}

func TestInFlightMigrationRecoveryFailureRetainsDiagnosticJournalAndBackups(t *testing.T) {
	legacyPath, gatePath, planID, legacySHA, gateSHA, _, _, runner := createInFlightMigrationSwitch(t)
	runner.fail = "start_old"
	if err := recoverVlessMigrationSwitch(context.Background(), legacyPath, gatePath, planID, legacySHA, gateSHA, runner, nil); err == nil {
		t.Fatal("recovery failure was reported as success")
	}
	entry, err := readMigrationJournal(legacyPath + ".migration-journal")
	if err != nil || entry.Phase != "rollback_failed" {
		t.Fatalf("failed recovery diagnostic journal missing: %+v %v", entry, err)
	}
	if err := verifyMigrationBackup(entry.LegacyBackup, legacySHA); err != nil {
		t.Fatalf("legacy backup lost: %v", err)
	}
	if err := verifyMigrationBackup(entry.GateBackup, gateSHA); err != nil {
		t.Fatalf("Gate backup lost: %v", err)
	}
	gate, _ := os.ReadFile(gatePath)
	if hashMigrationBytes(gate) != gateSHA {
		t.Fatal("recovery failure left the candidate config installed")
	}
	assertVlessSwitchPhaseBlocksMutation(t, legacyPath, gatePath)
}

func TestTerminalMigrationConfirmationRejectsStaleConfigAndServiceState(t *testing.T) {
	t.Run("switch complete with old service still active", func(t *testing.T) {
		legacyPath, gatePath, planID, legacy, _, legacySHA, gateSHA := migrationSwitchFixture(t)
		var cfg map[string]any
		if err := json.Unmarshal(legacy, &cfg); err != nil {
			t.Fatal(err)
		}
		candidate, _ := json.MarshalIndent(cfg, "", "  ")
		runner := &migrationSwitchFake{oldActive: true, writersControlled: true}
		if err := runPreparedVlessMigrationSwitch(context.Background(), legacyPath, gatePath, planID, legacySHA, gateSHA, candidate, runner, nil); err != nil {
			t.Fatal(err)
		}
		oldStopCount, newStartCount := countMigrationTestStep(runner.steps, "stop_old"), countMigrationTestStep(runner.steps, "start_new")
		runner.oldActive = true // contradict the completed terminal phase
		if err := recoverVlessMigrationSwitch(context.Background(), legacyPath, gatePath, planID, legacySHA, gateSHA, runner, nil); err == nil {
			t.Fatal("terminal confirmation accepted an active legacy service")
		}
		if countMigrationTestStep(runner.steps, "stop_old") != oldStopCount || countMigrationTestStep(runner.steps, "start_new") != newStartCount {
			t.Fatal("terminal verification attempted to mutate services")
		}
		entry, err := readMigrationJournal(legacyPath + ".migration-journal")
		if err != nil || entry.Phase != "switch_complete" {
			t.Fatalf("terminal journal changed: %+v %v", entry, err)
		}
	})
	t.Run("rolled back with changed config", func(t *testing.T) {
		legacyPath, gatePath, planID, legacy, oldGate, legacySHA, gateSHA := migrationSwitchFixture(t)
		var cfg map[string]any
		if err := json.Unmarshal(legacy, &cfg); err != nil {
			t.Fatal(err)
		}
		candidate, _ := json.MarshalIndent(cfg, "", "  ")
		runner := &migrationSwitchFake{oldActive: true, writersControlled: true, fail: "start_new"}
		if err := runPreparedVlessMigrationSwitch(context.Background(), legacyPath, gatePath, planID, legacySHA, gateSHA, candidate, runner, nil); err == nil {
			t.Fatal("start failure unexpectedly succeeded")
		}
		foreign := []byte(`{"foreign":true}`)
		if err := os.WriteFile(gatePath, foreign, 0600); err != nil {
			t.Fatal(err)
		}
		if err := recoverVlessMigrationSwitch(context.Background(), legacyPath, gatePath, planID, legacySHA, gateSHA, runner, nil); err == nil {
			t.Fatal("rolled_back confirmation accepted a changed config")
		}
		got, _ := os.ReadFile(gatePath)
		entry, err := readMigrationJournal(legacyPath + ".migration-journal")
		if string(got) != string(foreign) || err != nil || entry.Phase != "rolled_back" || string(oldGate) == string(foreign) {
			t.Fatalf("stale terminal state was changed: entry=%+v err=%v", entry, err)
		}
	})
}

func TestPreparedMigrationSwitchRejectsUUIDOrRealityChangeBeforeActivation(t *testing.T) {
	legacyPath, gatePath, planID, _, oldGate, legacySHA, gateSHA := migrationSwitchFixture(t)
	legacy, _ := os.ReadFile(legacyPath)
	var cfg map[string]any
	if err := json.Unmarshal(legacy, &cfg); err != nil {
		t.Fatal(err)
	}
	inbounds := cfg["inbounds"].([]any)
	inbound := inbounds[0].(map[string]any)
	settings := inbound["settings"].(map[string]any)
	clients := settings["clients"].([]any)
	clients[0].(map[string]any)["id"] = "33333333-3333-4333-8333-333333333333"
	candidate, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	runner := &migrationSwitchFake{oldActive: true, writersControlled: true}
	if err := runPreparedVlessMigrationSwitch(context.Background(), legacyPath, gatePath, planID, legacySHA, gateSHA, candidate, runner, nil); err == nil {
		t.Fatal("candidate with changed UUID accepted")
	}
	gateAfter, _ := os.ReadFile(gatePath)
	if string(gateAfter) != string(oldGate) || len(runner.steps) != 0 || !runner.oldActive {
		t.Fatalf("candidate was activated before profile preservation: runner=%+v", runner)
	}
	entry, err := readMigrationJournal(legacyPath + ".migration-journal")
	if err != nil || entry.Phase != "prepared" {
		t.Fatalf("rejected profile change modified journal: %+v %v", entry, err)
	}
}

func TestPreparedMigrationSwitchStartFailureRestoresPriorState(t *testing.T) {
	legacyPath, gatePath, planID, _, oldGate, legacySHA, gateSHA := migrationSwitchFixture(t)
	var cfg map[string]any
	legacy, _ := os.ReadFile(legacyPath)
	_ = json.Unmarshal(legacy, &cfg)
	candidate, _ := json.MarshalIndent(cfg, "", "  ")
	runner := &migrationSwitchFake{oldActive: true, writersControlled: true, fail: "start_new"}
	err := runPreparedVlessMigrationSwitch(context.Background(), legacyPath, gatePath, planID, legacySHA, gateSHA, candidate, runner, nil)
	if err == nil || !strings.Contains(err.Error(), "rolled back") {
		t.Fatalf("start failure not reported with recovery: %v", err)
	}
	gateAfter, _ := os.ReadFile(gatePath)
	if string(gateAfter) != string(oldGate) || !runner.oldActive || runner.newActive {
		t.Fatalf("prior service/config not restored: state=%+v", runner)
	}
	entry, readErr := readMigrationJournal(legacyPath + ".migration-journal")
	if readErr != nil || entry.Phase != "rolled_back" || !hasMigrationEvent(entry.Events, "after:rollback_old_listener") {
		t.Fatalf("rollback not durably confirmed: %+v %v", entry, readErr)
	}
	beforeConfirm := *entry
	if err := recoverVlessMigrationSwitch(context.Background(), legacyPath, gatePath, planID, legacySHA, gateSHA, runner, nil); err != nil {
		t.Fatalf("rolled_back confirmation failed: %v", err)
	}
	if err := recoverVlessMigrationSwitch(context.Background(), legacyPath, gatePath, planID, legacySHA, gateSHA, runner, nil); err != nil {
		t.Fatalf("repeated rolled_back confirmation failed: %v", err)
	}
	afterConfirm, _ := readMigrationJournal(legacyPath + ".migration-journal")
	if !reflect.DeepEqual(beforeConfirm, *afterConfirm) {
		t.Fatal("rolled_back confirmation was not idempotent")
	}
	assertVlessSwitchPhaseBlocksMutation(t, legacyPath, gatePath)
}

func TestPreparedMigrationSwitchListenerFailureRestoresPriorState(t *testing.T) {
	legacyPath, gatePath, planID, _, oldGate, legacySHA, gateSHA := migrationSwitchFixture(t)
	legacy, _ := os.ReadFile(legacyPath)
	var cfg map[string]any
	_ = json.Unmarshal(legacy, &cfg)
	candidate, _ := json.MarshalIndent(cfg, "", "  ")
	runner := &migrationSwitchFake{oldActive: true, writersControlled: true, fail: "listener_new"}
	err := runPreparedVlessMigrationSwitch(context.Background(), legacyPath, gatePath, planID, legacySHA, gateSHA, candidate, runner, nil)
	if err == nil || !strings.Contains(err.Error(), "rolled back") {
		t.Fatalf("listener failure not reported with recovery: %v", err)
	}
	gateAfter, _ := os.ReadFile(gatePath)
	if string(gateAfter) != string(oldGate) || !runner.oldActive || runner.newActive {
		t.Fatalf("prior service/config not restored after listener failure: state=%+v", runner)
	}
	entry, readErr := readMigrationJournal(legacyPath + ".migration-journal")
	if readErr != nil || entry.Phase != "rolled_back" || !hasMigrationEvent(entry.Events, "after:rollback_old_listener") {
		t.Fatalf("listener failure rollback not durably confirmed: %+v %v", entry, readErr)
	}
}

func TestPreparedMigrationSwitchFailureAfterFirstSideEffectRollsBack(t *testing.T) {
	legacyPath, gatePath, planID, _, oldGate, legacySHA, gateSHA := migrationSwitchFixture(t)
	legacy, _ := os.ReadFile(legacyPath)
	var cfg map[string]any
	_ = json.Unmarshal(legacy, &cfg)
	candidate, _ := json.MarshalIndent(cfg, "", "  ")
	runner := &migrationSwitchFake{oldActive: true, writersControlled: true}
	injected := errors.New("crash after first side effect")
	fault := func(stage string) error {
		if stage == "after_old_stop" {
			return injected
		}
		return nil
	}
	err := runPreparedVlessMigrationSwitch(context.Background(), legacyPath, gatePath, planID, legacySHA, gateSHA, candidate, runner, fault)
	if err == nil || !strings.Contains(err.Error(), injected.Error()) {
		t.Fatalf("injected transition failure missing: %v", err)
	}
	gateAfter, _ := os.ReadFile(gatePath)
	if string(gateAfter) != string(oldGate) || !runner.oldActive || runner.newActive {
		t.Fatalf("first-effect rollback failed: state=%+v", runner)
	}
	entry, readErr := readMigrationJournal(legacyPath + ".migration-journal")
	if readErr != nil || entry.Phase != "rolled_back" || !hasMigrationEvent(entry.Events, "after:rollback_old_listener") {
		t.Fatalf("rollback diagnostics missing: %+v %v", entry, readErr)
	}
}
