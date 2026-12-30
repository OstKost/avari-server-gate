package sqlite_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"avari-control-plane/internal/store"
	"avari-control-plane/internal/store/sqlite"
	"avari-control-plane/migrations"
)

type sqliteColumn struct {
	name    string
	typ     string
	notNull int
	pk      int
}

func embeddedMigrationVersions(t *testing.T) []string {
	t.Helper()
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		t.Fatalf("read embedded migrations: %v", err)
	}
	var versions []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		versions = append(versions, strings.TrimSuffix(entry.Name(), ".sql"))
	}
	sort.Strings(versions)
	return versions
}

func readTableColumns(t *testing.T, raw *sql.DB, table string) []sqliteColumn {
	t.Helper()
	rows, err := raw.QueryContext(context.Background(), fmt.Sprintf("PRAGMA table_info(%s)", table))
	if err != nil {
		t.Fatalf("PRAGMA table_info(%s): %v", table, err)
	}
	defer rows.Close()
	var columns []sqliteColumn
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull, pk int
		var defaultValue sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notNull, &defaultValue, &pk); err != nil {
			t.Fatalf("scan table_info(%s): %v", table, err)
		}
		columns = append(columns, sqliteColumn{name: name, typ: typ, notNull: notNull, pk: pk})
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate table_info(%s): %v", table, err)
	}
	return columns
}

func requireColumns(t *testing.T, raw *sql.DB, table string, want []sqliteColumn) {
	t.Helper()
	got := readTableColumns(t, raw, table)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s columns = %+v, want %+v", table, got, want)
	}
}

func requireTable(t *testing.T, raw *sql.DB, table string) {
	t.Helper()
	var count int
	if err := raw.QueryRowContext(context.Background(), `SELECT COUNT(1) FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&count); err != nil {
		t.Fatalf("query table %s: %v", table, err)
	}
	if count != 1 {
		t.Fatalf("table %s is missing", table)
	}
}

func openCharacterizationDB(t *testing.T) (*sqlite.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cp.db")
	db, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(context.Background()); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, path
}

func TestSQLiteMigratedSchema0015AndWAL(t *testing.T) {
	ctx := context.Background()
	db, path := openCharacterizationDB(t)

	raw, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })

	var journalMode string
	if err := raw.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&journalMode); err != nil {
		t.Fatalf("PRAGMA journal_mode: %v", err)
	}
	if journalMode != "wal" {
		t.Fatalf("journal_mode = %q, want wal", journalMode)
	}

	rows, err := raw.QueryContext(ctx, `SELECT version FROM schema_migrations ORDER BY version`)
	if err != nil {
		t.Fatalf("query schema_migrations: %v", err)
	}
	var versions []string
	for rows.Next() {
		var version string
		if err := rows.Scan(&version); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		versions = append(versions, version)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	wantVersions := embeddedMigrationVersions(t)
	requiredVersions := []string{"0015_availability", "0016_user_availability_notifications", "0017_availability_history_index", "0017_node_probe_tcp_ports"}
	for _, required := range requiredVersions {
		if !containsString(wantVersions, required) {
			t.Fatalf("embedded migrations %v do not include required %s", wantVersions, required)
		}
	}
	if !reflect.DeepEqual(versions, wantVersions) {
		t.Fatalf("schema_migrations = %v, want complete ordered embedded SQL list %v", versions, wantVersions)
	}

	requireColumns(t, raw, "availability_history", []sqliteColumn{
		{name: "slot", typ: "INTEGER", notNull: 1, pk: 1},
		{name: "audience", typ: "TEXT", notNull: 1, pk: 2},
		{name: "healthy", typ: "INTEGER", notNull: 1},
		{name: "degraded", typ: "INTEGER", notNull: 1},
		{name: "unhealthy", typ: "INTEGER", notNull: 1},
		{name: "unknown", typ: "INTEGER", notNull: 1},
	})

	for _, table := range []string{
		"availability_events",
		"telegram_user_notifications",
		"availability_feedback",
		"user_notification_settings",
	} {
		requireTable(t, raw, table)
	}
	requireColumns(t, raw, "telegram_user_notifications", []sqliteColumn{
		{name: "id", typ: "TEXT", notNull: 0, pk: 1},
		{name: "event_id", typ: "TEXT", notNull: 1},
		{name: "user_id", typ: "TEXT", notNull: 1},
		{name: "recipient_tg_id", typ: "TEXT", notNull: 1},
		{name: "kind", typ: "TEXT", notNull: 1},
		{name: "affected_profiles", typ: "INTEGER", notNull: 1},
		{name: "payload_json", typ: "TEXT", notNull: 1},
		{name: "status", typ: "TEXT", notNull: 1},
		{name: "attempts", typ: "INTEGER", notNull: 1},
		{name: "claimed_at", typ: "TEXT", notNull: 0},
		{name: "lease_until", typ: "TEXT", notNull: 0},
		{name: "created_at", typ: "TEXT", notNull: 1},
		{name: "expires_at", typ: "TEXT", notNull: 1},
		{name: "sent_at", typ: "TEXT", notNull: 0},
	})
	var notificationIndexes int
	if err := raw.QueryRowContext(ctx, `SELECT COUNT(1) FROM sqlite_master WHERE type = 'index' AND name IN ('idx_tg_user_notif_status', 'idx_tg_user_notif_event')`).Scan(&notificationIndexes); err != nil {
		t.Fatalf("query notification indexes: %v", err)
	}
	if notificationIndexes != 2 {
		t.Fatalf("telegram_user_notifications indexes = %d, want 2", notificationIndexes)
	}

	point := store.AvailabilityPoint{Slot: 1000, Healthy: 5, Degraded: 1, Unhealthy: 2, Unknown: 3}
	if err := db.SaveAvailability(ctx, "all", point); err != nil {
		t.Fatalf("SaveAvailability: %v", err)
	}
	history, err := db.AvailabilityHistory(ctx, "all", 999)
	if err != nil || len(history) != 1 || history[0] != point {
		t.Fatalf("AvailabilityHistory = %+v, %v; want [%+v]", history, err, point)
	}
}

func TestSQLiteAvailabilityHistoryIndex0017(t *testing.T) {
	ctx := context.Background()
	db, path := openCharacterizationDB(t)
	raw, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })

	wantVersions := embeddedMigrationVersions(t)
	if len(wantVersions) == 0 || wantVersions[len(wantVersions)-1] != "0021_health_matrix_cutover" {
		t.Fatalf("embedded migrations last = %v, want 0021_health_matrix_cutover", wantVersions)
	}
	var applied []string
	rows, err := raw.QueryContext(ctx, `SELECT version FROM schema_migrations ORDER BY version`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var version string
		if err := rows.Scan(&version); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		applied = append(applied, version)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(applied, wantVersions) {
		t.Fatalf("schema_migrations = %v, want %v", applied, wantVersions)
	}
	if !containsString(applied, "0016_user_availability_notifications") {
		t.Fatalf("applied migrations lost 0016: %v", applied)
	}
	// Existing migration order of availability_history columns must be preserved.
	requireColumns(t, raw, "availability_history", []sqliteColumn{
		{name: "slot", typ: "INTEGER", notNull: 1, pk: 1},
		{name: "audience", typ: "TEXT", notNull: 1, pk: 2},
		{name: "healthy", typ: "INTEGER", notNull: 1},
		{name: "degraded", typ: "INTEGER", notNull: 1},
		{name: "unhealthy", typ: "INTEGER", notNull: 1},
		{name: "unknown", typ: "INTEGER", notNull: 1},
	})

	var indexSQL string
	if err := raw.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type='index' AND name='idx_availability_history_audience_slot'`).Scan(&indexSQL); err != nil {
		t.Fatalf("availability_history index 0017 missing: %v", err)
	}
	indexRows, err := raw.QueryContext(ctx, `PRAGMA index_info(idx_availability_history_audience_slot)`)
	if err != nil {
		t.Fatal(err)
	}
	defer indexRows.Close()
	var indexColumns []string
	var seq int
	var cid int
	var name string
	for indexRows.Next() {
		if err := indexRows.Scan(&seq, &cid, &name); err != nil {
			t.Fatal(err)
		}
		if seq != len(indexColumns) {
			t.Fatalf("index_info seq = %d, want %d", seq, len(indexColumns))
		}
		indexColumns = append(indexColumns, name)
	}
	if err := indexRows.Err(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(indexColumns, []string{"audience", "slot"}) {
		t.Fatalf("idx_availability_history_audience_slot columns = %v, want [audience slot]", indexColumns)
	}

	point := store.AvailabilityPoint{Slot: 2000, Healthy: 2, Degraded: 1, Unhealthy: 1, Unknown: 0}
	if err := db.SaveAvailability(ctx, "user", point); err != nil {
		t.Fatalf("SaveAvailability: %v", err)
	}
	history, err := db.AvailabilityHistory(ctx, "user", 1999)
	if err != nil || len(history) != 1 || history[0] != point {
		t.Fatalf("AvailabilityHistory after 0017 = %+v, %v", history, err)
	}
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func TestSQLiteWithTxCommitAndRollback(t *testing.T) {
	ctx := context.Background()
	db, _ := openCharacterizationDB(t)
	now := time.Unix(1_800_000_000, 0).UTC()
	newUser := func(id, login string) *store.User {
		return &store.User{
			ID: id, Login: login, PasswordHash: "x", Role: "user", Status: "active",
			Revision: 1, CreatedAt: now, UpdatedAt: now,
		}
	}

	if err := db.WithTx(ctx, func(tx store.Store) error {
		if err := tx.CreateUser(ctx, newUser("u-commit", "commit_user")); err != nil {
			return err
		}
		if _, err := tx.GetUserByID(ctx, "u-commit"); err != nil {
			return err
		}
		return nil
	}); err != nil {
		t.Fatalf("WithTx commit: %v", err)
	}
	if got, err := db.GetUserByID(ctx, "u-commit"); err != nil || got.Login != "commit_user" {
		t.Fatalf("committed user = %+v, %v", got, err)
	}

	sentinel := errors.New("synthetic rollback")
	err := db.WithTx(ctx, func(tx store.Store) error {
		if err := tx.CreateUser(ctx, newUser("u-rollback", "rollback_user")); err != nil {
			return err
		}
		if _, err := tx.GetUserByID(ctx, "u-rollback"); err != nil {
			return err
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("WithTx rollback error = %v, want sentinel", err)
	}
	if _, err := db.GetUserByID(ctx, "u-rollback"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("rolled-back user lookup error = %v, want ErrNotFound", err)
	}
}
