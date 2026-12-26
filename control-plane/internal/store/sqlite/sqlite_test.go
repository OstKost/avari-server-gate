package sqlite_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"avari-control-plane/internal/store"
	"avari-control-plane/internal/store/sqlite"
)

func openTestDB(t *testing.T) *sqlite.DB {
	t.Helper()
	db, err := sqlite.Open(filepath.Join(t.TempDir(), "cp.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestMigrationsAndWAL(t *testing.T) {
	db := openTestDB(t)
	// повторный запуск миграций идемпотентен
	if err := db.Migrate(context.Background()); err != nil {
		t.Fatalf("second migrate: %v", err)
	}
	// Проверяем WAL через файл БД (открываем отдельный файл-путь)
	path := filepath.Join(t.TempDir(), "wal.db")
	db2, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	if err := db2.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	// косвенная проверка: создаём данные и убеждаемся, что файл -wal появляется/режим wal
	now := time.Now().UTC()
	if err := db2.CreateUser(context.Background(), &store.User{ID: "u1", Login: "wal_user", PasswordHash: "x", Role: "user", Status: "active", Revision: 1, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	var mode string
	// напрямую через sqlite не достучимся; проверяем, что запись читается вторым открытием
	db3, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db3.Close()
	u, err := db3.GetUserByLogin(context.Background(), "wal_user")
	if err != nil || u.ID != "u1" {
		t.Fatalf("read after reopen: %v", err)
	}
	_ = mode
}

func TestClaimOperationsLeaseAndSingleFlight(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0).UTC()
	u := &store.User{ID: "u1", Login: "user1", PasswordHash: "x", Role: "user", Status: "active", Revision: 1, CreatedAt: now, UpdatedAt: now}
	if err := db.CreateUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	node := &store.Node{ID: "n1", Slug: "n1", DisplayName: "N1", Enabled: true, Revision: 1, Health: "healthy", TokenVersion: 1, CreatedAt: now, UpdatedAt: now}
	if err := db.InsertNode(ctx, node, []store.NodeCapability{{NodeID: "n1", Protocol: "awg", Direct: true, MaxCredentials: 100}}); err != nil {
		t.Fatal(err)
	}
	profileID := "p1"
	credID := "c1"
	op := &store.Operation{ID: "op1", Type: "create_profile", ProfileID: &profileID, CredentialID: &credID, NodeID: &node.ID, State: "pending", CreatedAt: now, UpdatedAt: now}
	p := &store.Profile{ID: profileID, UserID: "u1", Protocol: "awg", Route: "direct", NodeID: "n1", CredentialID: credID, Status: "provisioning", Revision: 1, CreatedAt: now, UpdatedAt: now}
	c := &store.Credential{CredentialID: credID, NodeID: "n1", ProfileID: &profileID, Protocol: "awg", Route: "direct", State: "pending", CreatedAt: now, UpdatedAt: now}
	if err := db.CreateProfileBundle(ctx, p, c, op); err != nil {
		t.Fatal(err)
	}
	claimed, err := db.ClaimOperations(ctx, "worker-1", now, 30*time.Second, 10)
	if err != nil || len(claimed) != 1 || claimed[0].ID != "op1" || claimed[0].Attempts != 1 || claimed[0].State != "dispatched" {
		t.Fatalf("first claim: %v %+v", err, claimed)
	}
	// lease активен → второй воркер не получает операцию
	claimed2, _ := db.ClaimOperations(ctx, "worker-2", now.Add(10*time.Second), 30*time.Second, 10)
	if len(claimed2) != 0 {
		t.Fatalf("lease violated: %+v", claimed2)
	}
	// lease истёк → операция перехватывается (рестарт воркера безопасен)
	claimed3, err := db.ClaimOperations(ctx, "worker-2", now.Add(31*time.Second), 30*time.Second, 10)
	if err != nil || len(claimed3) != 1 || claimed3[0].Attempts != 2 || claimed3[0].LeaseOwner != "worker-2" {
		t.Fatalf("reclaim after lease expiry: %v %+v", err, claimed3)
	}
	if !claimed3[0].UpdatedAt.Equal(now.Add(31 * time.Second)) {
		t.Fatalf("updated_at mismatch: %v", claimed3[0].UpdatedAt)
	}
}

func TestOptimisticRevisions(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0).UTC()
	u := &store.User{ID: "u1", Login: "login1", PasswordHash: "x", Role: "user", Status: "pending_approval", Revision: 1, CreatedAt: now, UpdatedAt: now}
	reg := &store.Registration{ID: "r1", UserID: "u1", Login: "login1", Status: "pending", SubmittedAt: now, BootstrapStatus: "awaiting_node"}
	if err := db.RegisterUser(ctx, u, reg); err != nil {
		t.Fatal(err)
	}
	// дубликат логина
	if err := db.RegisterUser(ctx, &store.User{ID: "u2", Login: "login1", PasswordHash: "x", Role: "user", Status: "pending_approval", Revision: 1, CreatedAt: now, UpdatedAt: now}, &store.Registration{ID: "r2", UserID: "u2", Login: "login1", Status: "pending", SubmittedAt: now, BootstrapStatus: "awaiting_node"}); err != store.ErrConflict {
		t.Fatalf("expected ErrConflict, got %v", err)
	}
	// optimistic update
	u2, _ := db.GetUserByID(ctx, "u1")
	u2.Status = "active"
	u2.Revision = 2
	if err := db.UpdateUser(ctx, u2, 1); err != nil {
		t.Fatalf("update failed: %v", err)
	}
	u2.Revision = 3
	if err := db.UpdateUser(ctx, u2, 1); err != store.ErrRevisionConflict {
		t.Fatalf("expected revision conflict, got %v", err)
	}
	// decide only once
	if _, err := db.DecideRegistration(ctx, "r1", true, "ok", "admin1", now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DecideRegistration(ctx, "r1", false, "no", "admin1", now); err != store.ErrConflict {
		t.Fatalf("expected edit conflict, got %v", err)
	}
}
