package sqlite

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"avari-control-plane/internal/store"
)

func TestBackfillProfileTechnicalNames(t *testing.T) {
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "cp.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0).UTC()
	if err := db.CreateUser(ctx, &store.User{ID: "u1", Login: "user1", PasswordHash: "x", Role: "user", Status: "active", Revision: 1, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	node := &store.Node{ID: "n1", Slug: "bree", DisplayName: "Bree", Enabled: true, Revision: 1, Health: "healthy", TokenVersion: 1, CreatedAt: now, UpdatedAt: now}
	if err := db.InsertNode(ctx, node, []store.NodeCapability{{NodeID: "n1", Protocol: "awg", Direct: true, MaxCredentials: 100}}); err != nil {
		t.Fatal(err)
	}
	label := "Ноутбук"
	for i, id := range []string{"p1", "p2"} {
		credID := "c" + id
		profileID := id
		p := &store.Profile{ID: profileID, UserID: "u1", Label: &label, Protocol: "awg", Route: "direct", NodeID: "n1", CredentialID: credID, Status: "provisioning", Revision: 1, CreatedAt: now.Add(time.Duration(i) * time.Second), UpdatedAt: now}
		c := &store.Credential{CredentialID: credID, NodeID: "n1", ProfileID: &profileID, Protocol: "awg", Route: "direct", State: "pending", CreatedAt: now, UpdatedAt: now}
		if err := db.CreateProfileBundle(ctx, p, c, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.backfillProfileTechnicalNames(ctx); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"p1": "br-awg-d-lt01", "p2": "br-awg-d-lt02"} {
		p, err := db.GetProfile(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if p.TechnicalName != want {
			t.Fatalf("profile %s technical_name = %q, want %q", id, p.TechnicalName, want)
		}
	}
}
