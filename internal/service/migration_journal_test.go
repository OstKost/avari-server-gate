package service

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestMigrationJournalSurvivesReopenAndIsRootOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "recovery.json")
	want := MigrationJournal{PlanID: "synthetic-plan", Phase: "prepared", At: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	if err := WriteMigrationJournal(path, want); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("journal mode=%v err=%v", info.Mode().Perm(), err)
	}
	got, err := ReadMigrationJournal(path)
	if err != nil || !reflect.DeepEqual(*got, want) {
		t.Fatalf("reopened journal=%+v err=%v", got, err)
	}
	if err := WriteMigrationJournal(path, MigrationJournal{PlanID: want.PlanID, Phase: "validated", At: want.At}); err != nil {
		t.Fatal(err)
	}
	got, err = ReadMigrationJournal(path)
	if err != nil || got.Phase != "validated" {
		t.Fatalf("updated journal=%+v err=%v", got, err)
	}
}

func TestMigrationJournalRejectsCorruption(t *testing.T) {
	path := filepath.Join(t.TempDir(), "recovery.json")
	if err := WriteMigrationJournal(path, MigrationJournal{PlanID: "synthetic-plan", Phase: "prepared"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := range data {
		if data[i] == 'p' {
			data[i] = 'q'
			break
		}
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadMigrationJournal(path); err == nil {
		t.Fatal("corrupt journal accepted")
	}
}

func TestMigrationJournalRejectsUnsafeFileMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "recovery.json")
	if err := WriteMigrationJournal(path, MigrationJournal{PlanID: "synthetic-plan", Phase: "prepared"}); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0640); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadMigrationJournal(path); err == nil {
		t.Fatal("non-root-only journal accepted")
	}
}

func TestGenericJournalWriterRefusesSharedVlessJournalPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.json.migration-journal")
	if err := WriteMigrationJournal(path, MigrationJournal{PlanID: "synthetic", Phase: "intent"}); err == nil {
		t.Fatal("generic journal writer bypassed the shared VLESS lock stage")
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("journal created outside locked stage: %v", err)
	}
}
