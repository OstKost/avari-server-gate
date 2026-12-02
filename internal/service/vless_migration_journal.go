package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// migrationFault is used only by package tests to model process/storage failure
// between durable stages. Production calls must pass nil.
type migrationFault func(stage string) error

// persistMigrationIntent is a future-commit preparation stage. It never writes
// either live config; the durable intent is visible before backup creation.
func persistMigrationIntent(ctx context.Context, legacyPath, gatePath, planID, expectedLegacySHA, expectedGateSHA string, fault migrationFault) error {
	if !filepath.IsAbs(legacyPath) || !filepath.IsAbs(gatePath) || filepath.Clean(legacyPath) != legacyPath || filepath.Clean(gatePath) != gatePath || legacyPath == gatePath {
		return errors.New("invalid migration configuration paths")
	}
	if len(planID) != 64 || strings.ContainsAny(planID, `/\\`) {
		return errors.New("invalid migration plan identity")
	}
	if _, err := hex.DecodeString(planID); err != nil {
		return errors.New("invalid migration plan identity")
	}
	if !validSHA256(expectedLegacySHA) || !validSHA256(expectedGateSHA) {
		return errors.New("invalid migration revision")
	}
	lock, err := acquireMigrationLock(ctx, legacyPath)
	if err != nil {
		return fmt.Errorf("legacy writer busy: %w", err)
	}
	defer releaseMigrationLock(lock)

	legacy, err := readMigrationConfig(legacyPath)
	if err != nil {
		return errors.New("legacy configuration unavailable")
	}
	gate, err := readMigrationConfig(gatePath)
	if err != nil {
		return errors.New("Gate configuration unavailable")
	}
	legacyHash, gateHash := hashMigrationBytes(legacy), hashMigrationBytes(gate)
	if legacyHash != expectedLegacySHA || gateHash != expectedGateSHA {
		return errors.New("migration configuration revision changed")
	}
	journalPath := legacyPath + ".migration-journal"
	if _, err := os.Lstat(journalPath); err == nil || !os.IsNotExist(err) {
		return errors.New("migration journal already exists or is ambiguous")
	}
	if fault != nil {
		if err := fault("before_intent"); err != nil {
			return err
		}
	}

	backupDir := filepath.Join(filepath.Dir(legacyPath), ".vless-migration-backup-"+planID)
	entry := MigrationJournal{
		PlanID: planID, Phase: "intent",
		LegacyPath: legacyPath, GatePath: gatePath, BackupDir: backupDir,
		LegacyBackup: filepath.Join(backupDir, "legacy.json"), GateBackup: filepath.Join(backupDir, "gate.json"),
		LegacySHA256: legacyHash, GateSHA256: gateHash,
	}
	if err := writeNewJournal(journalPath, entry); err != nil {
		return err
	}
	if fault != nil {
		if err := fault("after_intent"); err != nil {
			return err
		}
	}
	if err := os.Mkdir(backupDir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(backupDir)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		return errors.New("migration backup directory insecure")
	}
	if err := syncDirectory(filepath.Dir(backupDir)); err != nil {
		return err
	}
	if err := writeMigrationBackup(entry.LegacyBackup, legacy, "legacy", fault); err != nil {
		return err
	}
	if err := writeMigrationBackup(entry.GateBackup, gate, "gate", fault); err != nil {
		return err
	}
	if err := verifyMigrationBackup(entry.LegacyBackup, entry.LegacySHA256); err != nil {
		return err
	}
	if err := verifyMigrationBackup(entry.GateBackup, entry.GateSHA256); err != nil {
		return err
	}
	legacyAgain, err := readMigrationConfig(legacyPath)
	if err != nil || hashMigrationBytes(legacyAgain) != legacyHash {
		return errors.New("legacy configuration changed during backup preparation")
	}
	gateAgain, err := readMigrationConfig(gatePath)
	if err != nil || hashMigrationBytes(gateAgain) != gateHash {
		return errors.New("Gate configuration changed during backup preparation")
	}
	if fault != nil {
		if err := fault("before_prepared"); err != nil {
			return err
		}
	}
	entry.Phase = "prepared"
	return replaceMigrationJournal(journalPath, entry)
}

func validSHA256(value string) bool {
	if len(value) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func hashMigrationBytes(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func syncDirectory(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func writeNewJournal(path string, entry MigrationJournal) error {
	parentInfo, err := os.Lstat(filepath.Dir(path))
	if err != nil || !parentInfo.IsDir() || parentInfo.Mode()&os.ModeSymlink != 0 {
		return errors.New("unsafe migration journal directory")
	}
	data, err := marshalMigrationJournal(entry)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".migration-journal-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err = tmp.Chmod(0600); err == nil {
		err = writeAll(tmp, data)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	// Link is atomic and refuses to replace an unexpected journal.
	if err := os.Link(tmpPath, path); err != nil {
		return err
	}
	if err := os.Remove(tmpPath); err != nil {
		return err
	}
	return syncDirectory(filepath.Dir(path))
}

func replaceMigrationJournal(path string, entry MigrationJournal) error {
	current, err := ReadMigrationJournal(path)
	if err != nil || current.PlanID != entry.PlanID || current.Phase != "intent" || current.LegacySHA256 != entry.LegacySHA256 || current.GateSHA256 != entry.GateSHA256 {
		return errors.New("migration intent changed before prepared transition")
	}
	return writeMigrationJournalUnlocked(path, entry)
}

func writeMigrationBackup(path string, data []byte, label string, fault migrationFault) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+label+"-backup-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err = tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		return err
	}
	if fault != nil {
		half := len(data) / 2
		if err = writeAll(tmp, data[:half]); err != nil {
			_ = tmp.Close()
			return err
		}
		if err = fault(label + "_partial_write"); err != nil {
			_ = tmp.Close()
			return err
		}
		if err = writeAll(tmp, data[half:]); err != nil {
			_ = tmp.Close()
			return err
		}
	} else if err = writeAll(tmp, data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Sync(); err == nil {
		err = tmp.Close()
	} else {
		_ = tmp.Close()
	}
	if err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	return syncDirectory(filepath.Dir(path))
}

func verifyMigrationBackup(path, expectedSHA string) error {
	dirInfo, err := os.Lstat(filepath.Dir(path))
	if err != nil || !dirInfo.IsDir() || dirInfo.Mode().Perm() != 0700 {
		return errors.New("migration backup directory missing or insecure")
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return errors.New("migration backup missing or insecure")
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	opened, statErr := file.Stat()
	if statErr != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		_ = file.Close()
		return errors.New("migration backup changed while opening")
	}
	data, readErr := io.ReadAll(io.LimitReader(file, (1<<20)+1))
	closeErr := file.Close()
	if readErr != nil || closeErr != nil || len(data) > 1<<20 {
		return errors.New("migration backup unreadable")
	}
	if hashMigrationBytes(data) != expectedSHA {
		return errors.New("migration backup digest mismatch")
	}
	return nil
}

func readMigrationJournal(path string) (*MigrationJournal, error) {
	entry, err := ReadMigrationJournal(path)
	if err != nil {
		return nil, err
	}
	if entry.PlanID == "" || entry.At.IsZero() || !knownMigrationPhase(entry.Phase) || !validSHA256(entry.LegacySHA256) || !validSHA256(entry.GateSHA256) {
		return nil, errors.New("migration journal invalid")
	}
	if isMigrationSwitchPhase(entry.Phase) && !validSHA256(entry.CandidateSHA256) {
		return nil, errors.New("migration switch candidate digest invalid")
	}
	if !filepath.IsAbs(entry.LegacyPath) || !filepath.IsAbs(entry.GatePath) || len(entry.PlanID) != 64 || !validSHA256(entry.PlanID) || path != entry.LegacyPath+".migration-journal" {
		return nil, errors.New("migration journal identity invalid")
	}
	expectedDir := filepath.Join(filepath.Dir(entry.LegacyPath), ".vless-migration-backup-"+entry.PlanID)
	if entry.BackupDir != expectedDir || entry.LegacyBackup != filepath.Join(expectedDir, "legacy.json") || entry.GateBackup != filepath.Join(expectedDir, "gate.json") {
		return nil, errors.New("migration journal backup paths invalid")
	}
	if entry.Phase != "intent" {
		if err := verifyMigrationBackup(entry.LegacyBackup, entry.LegacySHA256); err != nil {
			return nil, err
		}
		if err := verifyMigrationBackup(entry.GateBackup, entry.GateSHA256); err != nil {
			return nil, err
		}
	} else {
		if dirInfo, err := os.Lstat(entry.BackupDir); err == nil {
			if !dirInfo.IsDir() || dirInfo.Mode().Perm() != 0700 {
				return nil, errors.New("migration backup directory insecure")
			}
		} else if !os.IsNotExist(err) {
			return nil, err
		}
		for _, backup := range []struct{ path, digest string }{{entry.LegacyBackup, entry.LegacySHA256}, {entry.GateBackup, entry.GateSHA256}} {
			if _, err := os.Lstat(backup.path); err == nil {
				if err := verifyMigrationBackup(backup.path, backup.digest); err != nil {
					return nil, err
				}
			} else if !os.IsNotExist(err) {
				return nil, err
			}
		}
	}
	return entry, nil
}

func isMigrationSwitchPhase(phase string) bool {
	switch phase {
	case "candidate_validation_started", "candidate_validation_failed", "candidate_validated", "old_stop_started", "old_stopped", "gate_install_started", "gate_installed", "gate_start_started", "gate_started", "listener_check_started", "listener_ready", "switch_state_check_started", "switch_state_check_failed", "switch_state_checked", "switch_complete", "rollback_new_stop_started", "rollback_new_stopped", "rollback_config_started", "rollback_config_restored", "rollback_old_start_started", "rollback_old_started", "rollback_listener_check_started", "rollback_listener_checked", "rolled_back", "rollback_failed":
		return true
	default:
		return false
	}
}

func knownMigrationPhase(phase string) bool {
	switch phase {
	case "intent", "prepared", "recovered_noop",
		"candidate_validation_started", "candidate_validation_failed", "candidate_validated", "old_stop_started", "old_stopped",
		"gate_install_started", "gate_installed", "gate_start_started", "gate_started",
		"listener_check_started", "listener_ready", "switch_state_check_started", "switch_state_check_failed", "switch_state_checked", "switch_complete",
		"rollback_new_stop_started", "rollback_new_stopped",
		"rollback_config_started", "rollback_config_restored",
		"rollback_old_start_started", "rollback_old_started",
		"rollback_listener_check_started", "rollback_listener_checked", "rolled_back", "rollback_failed":
		return true
	default:
		return false
	}
}

func (c *SystemVlessController) withVlessMutationLock(fn func() error) error {
	legacyPath := c.LegacyConfigPath
	configPath := c.ConfigPath
	if configPath == "" {
		configPath = DefaultVlessConfigPath
	}
	if legacyPath == "" {
		if configPath == DefaultVlessConfigPath {
			legacyPath = legacyVlessPath
		} else {
			legacyPath = configPath + ".legacy"
		}
	}
	timeout := c.recoveryLockTimeout
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	lock, err := acquireMigrationLock(ctx, legacyPath)
	if err != nil {
		return fmt.Errorf("VLESS recovery lock unavailable: %w", err)
	}
	defer releaseMigrationLock(lock)
	if err := recoverVlessMigrationUnderLock(legacyPath, configPath); err != nil {
		return fmt.Errorf("VLESS mutations blocked by startup recovery: %w", err)
	}
	return fn()
}

func recoverVlessMigrationUnderLock(legacyPath, gatePath string) error {
	journalPath := legacyPath + ".migration-journal"
	if err := rejectOrphanedJournalTemps(filepath.Dir(legacyPath)); err != nil {
		return err
	}
	entry, err := readMigrationJournal(journalPath)
	if os.IsNotExist(err) {
		return rejectOrphanedMigrationArtifacts(filepath.Dir(legacyPath), legacyPath)
	}
	if err != nil {
		return fmt.Errorf("migration journal is corrupt or ambiguous: %w", err)
	}
	archivePath := journalPath + ".archive." + entry.PlanID
	if _, err := os.Lstat(archivePath); err == nil || !os.IsNotExist(err) {
		return errors.New("interrupted or ambiguous journal archive requires local operator recovery")
	}
	if entry.LegacyPath != legacyPath || entry.GatePath != gatePath {
		return errors.New("migration journal ownership mismatch")
	}
	legacy, err := readMigrationConfig(legacyPath)
	if err != nil {
		return errors.New("legacy configuration unavailable during recovery")
	}
	gate, err := readMigrationConfig(gatePath)
	if err != nil {
		return errors.New("Gate configuration unavailable during recovery")
	}
	if hashMigrationBytes(legacy) != entry.LegacySHA256 {
		return errors.New("legacy configuration hash changed during recovery")
	}
	if entry.Phase != "recovered_noop" && hashMigrationBytes(gate) != entry.GateSHA256 {
		return errors.New("Gate configuration hash changed during recovery")
	}
	if err := validateMigrationFence(legacyPath, entry.LegacySHA256); err != nil {
		return err
	}
	if err := validateMigrationBackupSet(*entry); err != nil {
		return err
	}
	if err := validateMigrationOwnership(*entry); err != nil {
		return err
	}
	if entry.Phase == "intent" || entry.Phase == "prepared" {
		// These phases were written before any live-config side effects. After
		// verifying both revisions and backups, record a durable no-op recovery
		// checkpoint before allowing future CRUD.
		entry.Phase = "recovered_noop"
		return writeMigrationJournalUnlocked(journalPath, *entry)
	}
	if entry.Phase != "recovered_noop" {
		return fmt.Errorf("unknown migration phase %q", entry.Phase)
	}
	return nil
}

func validateMigrationFence(legacyPath, expectedSHA string) error {
	path := legacyPath + ".writer-fence"
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() > 4096 {
		return errors.New("legacy writer fence missing or unsafe during recovery")
	}
	f, err := os.Open(path)
	if err != nil {
		return errors.New("legacy writer fence unreadable during recovery")
	}
	opened, statErr := f.Stat()
	if statErr != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		_ = f.Close()
		return errors.New("legacy writer fence changed while opening")
	}
	data, readErr := io.ReadAll(io.LimitReader(f, 4097))
	closeErr := f.Close()
	if readErr != nil || closeErr != nil || len(data) > 4096 {
		return errors.New("legacy writer fence unreadable during recovery")
	}
	var fence struct {
		Version int    `json:"version"`
		SHA256  string `json:"sha256"`
	}
	if json.Unmarshal(data, &fence) != nil || fence.Version != 1 || fence.SHA256 != expectedSHA {
		return errors.New("legacy writer fence identity mismatch during recovery")
	}
	return nil
}

func validateMigrationBackupSet(entry MigrationJournal) error {
	entries, err := os.ReadDir(entry.BackupDir)
	if err != nil || len(entries) != 2 {
		return errors.New("migration backups are partial or ambiguous")
	}
	seen := map[string]bool{}
	for _, item := range entries {
		if item.IsDir() || (item.Name() != "legacy.json" && item.Name() != "gate.json") {
			return errors.New("unexpected migration backup artifact")
		}
		seen[item.Name()] = true
	}
	if !seen["legacy.json"] || !seen["gate.json"] {
		return errors.New("migration backups are incomplete")
	}
	if err := verifyMigrationBackup(entry.LegacyBackup, entry.LegacySHA256); err != nil {
		return err
	}
	if err := verifyMigrationBackup(entry.GateBackup, entry.GateSHA256); err != nil {
		return err
	}
	return nil
}

func migrationOwnerUID(info os.FileInfo) (uint32, error) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, errors.New("file ownership unavailable")
	}
	return stat.Uid, nil
}

func validateMigrationOwnership(entry MigrationJournal) error {
	paths := []string{entry.LegacyPath, entry.GatePath, entry.LegacyPath + ".writer-lock", entry.LegacyPath + ".writer-fence", entry.LegacyPath + ".migration-journal", entry.BackupDir, entry.LegacyBackup, entry.GateBackup}
	expected := uint32(os.Geteuid())
	for _, path := range paths {
		info, err := os.Lstat(path)
		if err != nil {
			return fmt.Errorf("migration ownership unavailable: %w", err)
		}
		uid, err := migrationOwnerUID(info)
		if err != nil {
			return err
		}
		if uid != expected {
			return errors.New("migration artifact owner mismatch")
		}
	}
	return nil
}

func rejectOrphanedMigrationArtifacts(dir, legacyPath string) error {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("cannot inspect migration artifacts: %w", err)
	}
	archivePrefix := filepath.Base(legacyPath) + ".migration-journal.archive."
	archivedBackups := make(map[string]bool)
	for _, item := range entries {
		if strings.HasPrefix(item.Name(), archivePrefix) {
			archivePath := filepath.Join(dir, item.Name())
			archived, err := readArchivedNoopJournal(archivePath, legacyPath)
			if err != nil {
				return fmt.Errorf("archived migration receipt is corrupt: %w", err)
			}
			archivedBackups[archived.BackupDir] = true
		}
	}
	for _, item := range entries {
		if strings.HasPrefix(item.Name(), ".migration-journal-") {
			return errors.New("orphaned migration journal temp requires operator recovery")
		}
		if strings.HasPrefix(item.Name(), ".vless-migration-backup-") && !archivedBackups[filepath.Join(dir, item.Name())] {
			return errors.New("orphaned migration backup requires operator recovery")
		}
	}
	return nil
}

func rejectOrphanedJournalTemps(dir string) error {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("cannot inspect journal write state: %w", err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".migration-journal-") {
			return errors.New("partial migration journal write requires operator recovery")
		}
	}
	return nil
}
