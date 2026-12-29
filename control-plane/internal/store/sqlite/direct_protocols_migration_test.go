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

func TestDirectProtocolsMigrationPreservesRowsAndAllowsCatalogProtocols(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "direct-protocols.db")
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
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".sql") && entry.Name() != "0019_direct_protocols.sql" {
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
			('u1','user','x','user','standard','active','` + now + `','` + now + `')`,
		`INSERT INTO nodes(id, slug, display_name, created_at, updated_at) VALUES
			('n1','node','Node','` + now + `','` + now + `')`,
		`INSERT INTO node_capabilities(node_id, protocol, direct, max_credentials) VALUES
			('n1','awg',1,100)`,
		`INSERT INTO profiles(id, user_id, label, technical_name, protocol, route, node_id, credential_id, status, created_at, updated_at) VALUES
			('p1','u1','Legacy','node-awg-direct','awg','direct','n1','c1','active','` + now + `','` + now + `')`,
	} {
		if _, err := raw.ExecContext(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	body, err := fs.ReadFile(migrations.FS, "0019_direct_protocols.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.ExecContext(ctx, string(body)); err != nil {
		t.Fatalf("apply 0019: %v", err)
	}

	var label, technicalName, protocol, route string
	if err := raw.QueryRowContext(ctx, `SELECT label, technical_name, protocol, route FROM profiles WHERE id='p1'`).
		Scan(&label, &technicalName, &protocol, &route); err != nil {
		t.Fatal(err)
	}
	if label != "Legacy" || technicalName != "node-awg-direct" || protocol != "awg" || route != "direct" {
		t.Fatalf("preserved profile = %q %q %q %q", label, technicalName, protocol, route)
	}
	var direct, maxCredentials int
	if err := raw.QueryRowContext(ctx, `SELECT direct, max_credentials FROM node_capabilities WHERE node_id='n1' AND protocol='awg'`).
		Scan(&direct, &maxCredentials); err != nil {
		t.Fatal(err)
	}
	if direct != 1 || maxCredentials != 100 {
		t.Fatalf("preserved capability = direct %d max %d", direct, maxCredentials)
	}

	// New direct-only protocol rows are accepted; cascade remains a valid route
	// value at SQL level and is rejected by the API/catalog layer where needed.
	if _, err := raw.ExecContext(ctx, `INSERT INTO node_capabilities(node_id, protocol, direct, max_credentials) VALUES
		('n1','qeli',1,500), ('n1','trusttunnel',1,500)`); err != nil {
		t.Fatalf("insert direct-only capabilities: %v", err)
	}
	if _, err := raw.ExecContext(ctx, `INSERT INTO profiles(id, user_id, label, technical_name, protocol, route, node_id, credential_id, status, created_at, updated_at) VALUES
		('p2','u1','Qeli','node-qeli-direct','qeli','direct','n1','c2','active','`+now+`','`+now+`'),
		('p3','u1','TrustTunnel','node-tt-direct','trusttunnel','direct','n1','c3','active','`+now+`','`+now+`')`); err != nil {
		t.Fatalf("insert direct-only profiles: %v", err)
	}
	var profileIndexes int
	if err := raw.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name IN
		('idx_profiles_user','idx_profiles_node','idx_profiles_user_technical_name')`).Scan(&profileIndexes); err != nil {
		t.Fatal(err)
	}
	if profileIndexes != 3 {
		t.Fatalf("profile indexes after rebuild = %d, want 3", profileIndexes)
	}
	if _, err := raw.ExecContext(ctx, `INSERT INTO profiles(id, user_id, protocol, route, node_id, credential_id, status, created_at, updated_at) VALUES
		('p4','u1','qeli','invalid','n1','c4','active','`+now+`','`+now+`')`); err == nil {
		t.Fatal("invalid route was accepted")
	}
}
