package sqlite

import (
	"context"
	"database/sql"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"avari-control-plane/migrations"
)

func TestAccessGroupsMigrationBackfillsLegacyAccess(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "backfill.db")
	raw, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".sql") && entry.Name() != "0018_access_groups.sql" {
			files = append(files, entry.Name())
		}
	}
	sort.Strings(files)
	for _, name := range files {
		body, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := raw.ExecContext(ctx, string(body)); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}
	const now = "2026-01-01T00:00:00Z"
	for _, stmt := range []string{
		`INSERT INTO users(id, login, password_hash, role, billing_role, status, created_at, updated_at) VALUES
			('u-admin','admin','x','admin','standard','active','` + now + `','` + now + `'),
			('u-std','std','x','user','standard','active','` + now + `','` + now + `'),
			('u-excl','excl','x','user','exclusive','active','` + now + `','` + now + `')`,
		`INSERT INTO nodes(id, slug, display_name, admin_only, billing_exclusive, created_at, updated_at) VALUES
			('n-public','public','Public',0,0,'` + now + `','` + now + `'),
			('n-excl','excl','Exclusive',0,1,'` + now + `','` + now + `'),
			('n-admin','admin','Admin only',1,0,'` + now + `','` + now + `')`,
	} {
		if _, err := raw.ExecContext(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	body, err := fs.ReadFile(migrations.FS, "0018_access_groups.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.ExecContext(ctx, string(body)); err != nil {
		t.Fatalf("apply 0018: %v", err)
	}
	assertSet := func(query, groupID string, want ...string) {
		t.Helper()
		rows, err := raw.QueryContext(ctx, query, groupID)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var got []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			got = append(got, id)
		}
		sort.Strings(got)
		sort.Strings(want)
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("%s %s = %v, want %v", query, groupID, got, want)
		}
	}
	assertSet(`SELECT user_id FROM access_group_members WHERE group_id=?`, "grp-base-access", "u-std", "u-excl")
	assertSet(`SELECT node_id FROM access_group_nodes WHERE group_id=?`, "grp-base-access", "n-public")
	assertSet(`SELECT user_id FROM access_group_members WHERE group_id=?`, "grp-exclusive-access", "u-excl")
	assertSet(`SELECT node_id FROM access_group_nodes WHERE group_id=?`, "grp-exclusive-access", "n-excl")
	// Admin-only node and admin account are never placed into access groups.
	var count int
	if err := raw.QueryRowContext(ctx, `SELECT COUNT(*) FROM access_group_nodes WHERE node_id='n-admin'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("admin-only node in groups count=%d err=%v", count, err)
	}
	if err := raw.QueryRowContext(ctx, `SELECT COUNT(*) FROM access_group_members WHERE user_id='u-admin'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("admin in groups count=%d err=%v", count, err)
	}
}
