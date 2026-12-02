package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const migrationJournalVersion = 1
const maxMigrationJournalBytes = 1 << 20

// MigrationJournal stores durable progress for a future recovery implementation.
// Journal records do not perform config changes or service activation.
type MigrationJournal struct {
	PlanID          string    `json:"plan_id"`
	Phase           string    `json:"phase"`
	At              time.Time `json:"at"`
	LegacyPath      string    `json:"legacy_path,omitempty"`
	GatePath        string    `json:"gate_path,omitempty"`
	BackupDir       string    `json:"backup_dir,omitempty"`
	LegacyBackup    string    `json:"legacy_backup,omitempty"`
	GateBackup      string    `json:"gate_backup,omitempty"`
	LegacySHA256    string    `json:"legacy_sha256,omitempty"`
	GateSHA256      string    `json:"gate_sha256,omitempty"`
	CandidateSHA256 string    `json:"candidate_sha256,omitempty"`
	Events          []string  `json:"events,omitempty"`
}

type migrationJournalEnvelope struct {
	Version  int              `json:"version"`
	Checksum string           `json:"checksum"`
	Record   MigrationJournal `json:"record"`
}

func journalChecksum(record MigrationJournal) (string, error) {
	data, err := json.Marshal(record)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func writeAll(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}

// WriteMigrationJournal atomically persists one recovery phase using mode 0600.
func WriteMigrationJournal(path string, record MigrationJournal) error {
	if strings.HasSuffix(path, ".migration-journal") {
		return errors.New("shared VLESS migration journal requires the locked migration stage")
	}
	return writeMigrationJournalUnlocked(path, record)
}

func writeMigrationJournalUnlocked(path string, record MigrationJournal) error {
	data, err := marshalMigrationJournal(record)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("invalid migration journal directory")
	}
	f, err := os.CreateTemp(dir, ".migration-journal-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := f.Chmod(0600); err != nil {
		f.Close()
		return err
	}
	if err := writeAll(f, data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func marshalMigrationJournal(record MigrationJournal) ([]byte, error) {
	if strings.TrimSpace(record.PlanID) == "" || strings.TrimSpace(record.Phase) == "" {
		return nil, errors.New("invalid migration journal record")
	}
	if record.At.IsZero() {
		record.At = time.Now().UTC()
	}
	checksum, err := journalChecksum(record)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(migrationJournalEnvelope{Version: migrationJournalVersion, Checksum: checksum, Record: record})
	if err != nil {
		return nil, err
	}
	if len(data) > maxMigrationJournalBytes {
		return nil, errors.New("migration journal too large")
	}
	return data, nil
}

// ReadMigrationJournal validates type, version, permissions, bounds and checksum.
func ReadMigrationJournal(path string) (*MigrationJournal, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return nil, errors.New("unsafe migration journal file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return nil, errors.New("migration journal changed")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxMigrationJournalBytes+1))
	if err != nil || len(data) > maxMigrationJournalBytes {
		return nil, errors.New("invalid migration journal size")
	}
	var envelope migrationJournalEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, fmt.Errorf("invalid migration journal: %w", err)
	}
	if envelope.Version != migrationJournalVersion || envelope.Record.PlanID == "" || envelope.Record.Phase == "" {
		return nil, errors.New("invalid migration journal metadata")
	}
	checksum, err := journalChecksum(envelope.Record)
	if err != nil || checksum != envelope.Checksum {
		return nil, errors.New("migration journal integrity check failed")
	}
	return &envelope.Record, nil
}
