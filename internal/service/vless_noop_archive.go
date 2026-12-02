package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ArchiveRecoveredNoopJournal archives only a fully verified no-side-effect
// checkpoint. The archive is a durable receipt; backups remain in place.
func ArchiveRecoveredNoopJournal(ctx context.Context, legacyPath, gatePath, planID, expectedLegacySHA, expectedGateSHA string) (string, error) {
	if !filepath.IsAbs(legacyPath) || !filepath.IsAbs(gatePath) || legacyPath == gatePath || len(planID) != 64 || !validSHA256(planID) || !validSHA256(expectedLegacySHA) || !validSHA256(expectedGateSHA) {
		return "", errors.New("invalid recovery archive identity")
	}
	lock, err := acquireMigrationLock(ctx, legacyPath)
	if err != nil {
		return "", fmt.Errorf("legacy writer busy: %w", err)
	}
	defer releaseMigrationLock(lock)

	journalPath := legacyPath + ".migration-journal"
	archivePath := journalPath + ".archive." + planID
	if _, err := os.Lstat(journalPath); os.IsNotExist(err) {
		entry, readErr := readArchivedNoopJournal(archivePath, legacyPath)
		if readErr != nil || entry.PlanID != planID || entry.LegacySHA256 != expectedLegacySHA || entry.GateSHA256 != expectedGateSHA || entry.GatePath != gatePath {
			return "", errors.New("recovery archive retry could not be verified")
		}
		return archivePath, nil
	} else if err != nil {
		return "", err
	}
	if _, err := os.Lstat(archivePath); err == nil {
		entry, journalErr := readMigrationJournal(journalPath)
		archived, archiveErr := readArchivedNoopJournal(archivePath, legacyPath)
		same, sameErr := sameFilePath(journalPath, archivePath)
		if journalErr != nil || archiveErr != nil || sameErr != nil || !same || entry.PlanID != planID || archived.PlanID != planID || entry.LegacySHA256 != expectedLegacySHA || entry.GateSHA256 != expectedGateSHA || entry.GatePath != gatePath || archived.GatePath != gatePath {
			return "", errors.New("interrupted journal archive is ambiguous")
		}
		if err := finishInterruptedJournalArchive(journalPath, archivePath, *entry); err != nil {
			return "", err
		}
		return archivePath, nil
	} else if !os.IsNotExist(err) {
		return "", err
	}
	if err := recoverVlessMigrationUnderLock(legacyPath, gatePath); err != nil {
		return "", err
	}
	entry, err := readMigrationJournal(journalPath)
	if err != nil || entry.Phase != "recovered_noop" || entry.PlanID != planID || entry.LegacyPath != legacyPath || entry.GatePath != gatePath {
		return "", errors.New("only the matching recovered_noop journal can be archived")
	}
	if entry.LegacySHA256 != expectedLegacySHA {
		return "", errors.New("legacy journal digest confirmation mismatch")
	}
	legacy, err := readMigrationConfig(legacyPath)
	if err != nil || hashMigrationBytes(legacy) != expectedLegacySHA {
		return "", errors.New("legacy configuration changed before archive")
	}
	gate, err := readMigrationConfig(gatePath)
	if err != nil || hashMigrationBytes(gate) != expectedGateSHA {
		return "", errors.New("Gate configuration confirmation mismatch")
	}
	if err := validateMigrationFence(legacyPath, expectedLegacySHA); err != nil {
		return "", err
	}
	if err := validateMigrationBackupSet(*entry); err != nil {
		return "", err
	}
	if err := validateMigrationOwnership(*entry); err != nil {
		return "", err
	}
	if _, err := os.Lstat(archivePath); err == nil {
		return "", errors.New("recovery archive destination already exists")
	} else if !os.IsNotExist(err) {
		return "", err
	}
	// Link first, fsync the directory, then unlink the active name. If the
	// process stops between names, the next invocation can verify SameFile and
	// finish idempotently without losing the journal or backup set.
	if err := os.Link(journalPath, archivePath); err != nil {
		return "", err
	}
	if err := syncDirectory(filepath.Dir(journalPath)); err != nil {
		return "", err
	}
	if err := os.Remove(journalPath); err != nil {
		return "", err
	}
	if err := syncDirectory(filepath.Dir(journalPath)); err != nil {
		return "", err
	}
	return archivePath, nil
}

func readArchivedNoopJournal(path, legacyPath string) (*MigrationJournal, error) {
	entry, err := ReadMigrationJournal(path)
	if err != nil {
		return nil, err
	}
	if entry.Phase != "recovered_noop" || !filepath.IsAbs(entry.GatePath) || filepath.Clean(entry.GatePath) != entry.GatePath || entry.LegacyPath != legacyPath || filepath.Clean(entry.LegacyPath) != legacyPath || len(entry.PlanID) != 64 || !validSHA256(entry.PlanID) || path != legacyPath+".migration-journal.archive."+entry.PlanID {
		return nil, errors.New("archived recovery journal identity invalid")
	}
	expectedDir := filepath.Join(filepath.Dir(legacyPath), ".vless-migration-backup-"+entry.PlanID)
	if entry.BackupDir != expectedDir || entry.LegacyBackup != filepath.Join(expectedDir, "legacy.json") || entry.GateBackup != filepath.Join(expectedDir, "gate.json") || !validSHA256(entry.LegacySHA256) || !validSHA256(entry.GateSHA256) {
		return nil, errors.New("archived recovery backup identity invalid")
	}
	if err := validateMigrationBackupSet(*entry); err != nil {
		return nil, err
	}
	if err := validateArchivedArtifactOwnership(path, *entry); err != nil {
		return nil, err
	}
	return entry, nil
}

func validateArchivedArtifactOwnership(archivePath string, entry MigrationJournal) error {
	paths := []string{archivePath, entry.BackupDir, entry.LegacyBackup, entry.GateBackup}
	expected := uint32(os.Geteuid())
	for _, path := range paths {
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		uid, err := migrationOwnerUID(info)
		if err != nil || uid != expected {
			return errors.New("archived recovery artifact owner mismatch")
		}
	}
	return nil
}

func sameFilePath(left, right string) (bool, error) {
	leftInfo, err := os.Lstat(left)
	if err != nil {
		return false, err
	}
	rightInfo, err := os.Lstat(right)
	if err != nil {
		return false, err
	}
	return os.SameFile(leftInfo, rightInfo), nil
}

func finishInterruptedJournalArchive(journalPath, archivePath string, entry MigrationJournal) error {
	if entry.Phase != "recovered_noop" {
		return errors.New("archive link exists for a non-terminal journal")
	}
	same, err := sameFilePath(journalPath, archivePath)
	if err != nil || !same {
		return errors.New("journal archive link is ambiguous")
	}
	if err := syncDirectory(filepath.Dir(journalPath)); err != nil {
		return err
	}
	if err := os.Remove(journalPath); err != nil {
		return err
	}
	return syncDirectory(filepath.Dir(journalPath))
}
