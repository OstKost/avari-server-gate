package sqlite_test

import (
	"context"
	"testing"
	"time"

	"avari-control-plane/internal/store"
)

func TestNodeProbeTCPPortsPersistence(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0).UTC()
	mkNode := func(id, slug string, ports *[]int) *store.Node {
		return &store.Node{
			ID: id, Slug: slug, DisplayName: slug, Country: "DE", Enabled: true,
			Revision: 1, TokenVersion: 1, Health: "unknown", ProbeTCPPorts: ports,
			CreatedAt: now, UpdatedAt: now,
		}
	}
	portsList := []int{28443, 8443}
	empty := []int{}
	// omitted (nil), explicit list and explicit empty list round-trip distinctly.
	for _, tc := range []struct {
		id, slug string
		ports    *[]int
	}{
		{"n-omitted", "omitted", nil},
		{"n-list", "list", &portsList},
		{"n-empty", "empty", &empty},
	} {
		if err := db.InsertNode(ctx, mkNode(tc.id, tc.slug, tc.ports), nil); err != nil {
			t.Fatalf("insert %s: %v", tc.slug, err)
		}
	}
	omitted, err := db.GetNode(ctx, "n-omitted")
	if err != nil || omitted.ProbeTCPPorts != nil {
		t.Fatalf("omitted ports = %+v, want nil (err=%v)", omitted, err)
	}
	listed, err := db.GetNode(ctx, "n-list")
	if err != nil || listed.ProbeTCPPorts == nil || len(*listed.ProbeTCPPorts) != 2 || (*listed.ProbeTCPPorts)[0] != 28443 || (*listed.ProbeTCPPorts)[1] != 8443 {
		t.Fatalf("list ports = %+v, want [28443 8443] (err=%v)", listed, err)
	}
	explicitEmpty, err := db.GetNode(ctx, "n-empty")
	if err != nil || explicitEmpty.ProbeTCPPorts == nil || len(*explicitEmpty.ProbeTCPPorts) != 0 {
		t.Fatalf("empty ports = %+v, want non-nil empty slice (err=%v)", explicitEmpty, err)
	}

	// UpdateNode can switch between tri-state values.
	listed.ProbeTCPPorts = &empty
	listed.Revision++
	listed.UpdatedAt = now.Add(time.Minute)
	if err := db.UpdateNode(ctx, listed, 1); err != nil {
		t.Fatalf("update node ports: %v", err)
	}
	got, _ := db.GetNode(ctx, "n-list")
	if got.ProbeTCPPorts == nil || len(*got.ProbeTCPPorts) != 0 {
		t.Fatalf("updated empty ports = %+v", got.ProbeTCPPorts)
	}
	got.ProbeTCPPorts = nil
	got.Revision++
	got.UpdatedAt = now.Add(2 * time.Minute)
	if err := db.UpdateNode(ctx, got, 2); err != nil {
		t.Fatalf("clear node ports: %v", err)
	}
	got, _ = db.GetNode(ctx, "n-list")
	if got.ProbeTCPPorts != nil {
		t.Fatalf("cleared ports = %+v, want nil", got.ProbeTCPPorts)
	}

	// UpdateSeedNode replaces the per-node list as well.
	seed := mkNode("n-empty", "empty", &portsList)
	seed.UpdatedAt = now.Add(3 * time.Minute)
	if err := db.UpdateSeedNode(ctx, seed, nil); err != nil {
		t.Fatalf("update seed ports: %v", err)
	}
	got, _ = db.GetNode(ctx, "n-empty")
	if got.ProbeTCPPorts == nil || len(*got.ProbeTCPPorts) != 2 {
		t.Fatalf("seed ports = %+v, want list", got.ProbeTCPPorts)
	}
}
