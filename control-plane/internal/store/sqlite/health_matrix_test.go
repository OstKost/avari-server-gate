package sqlite_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"avari-control-plane/internal/store"
)

func TestHealthMatrixRetentionDedupAndRecovery(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	node := &store.Node{ID: "n1", Slug: "n1", DisplayName: "Example", Enabled: true, Revision: 1,
		Health: "healthy", TokenVersion: 1, CreatedAt: now, UpdatedAt: now}
	if err := db.InsertNode(ctx, node, nil); err != nil {
		t.Fatal(err)
	}
	record := func(at time.Time, status, source string) {
		t.Helper()
		if err := db.RecordHealthMatrixSample(ctx, store.HealthMatrixSample{
			NodeID: node.ID, Source: source, CheckedAt: at, Status: status,
			LegacyHealth: "healthy", Reason: "EXAMPLE", ChecksJSON: "[]",
		}); err != nil {
			t.Fatal(err)
		}
	}
	record(now.Add(-91*24*time.Hour), "unhealthy", "auto")
	record(now.Add(-91*24*time.Hour+2*time.Minute), "healthy", "auto")
	record(now.Add(-31*24*time.Hour), "healthy", "auto")
	record(now.Add(-10*time.Minute), "degraded", "auto")
	record(now.Add(-10*time.Minute), "healthy", "auto")
	record(now.Add(-8*time.Minute), "unknown", "auto")
	record(now.Add(-6*time.Minute), "healthy", "manual")
	incidents, err := db.ListHealthMatrixIncidents(ctx, node.ID, now.Add(-24*time.Hour))
	if err != nil || len(incidents) != 1 || incidents[0].ResolvedAt != nil {
		t.Fatalf("unknown and manual sample must preserve the open incident: %v %v", incidents, err)
	}
	record(now.Add(-4*time.Minute), "unhealthy", "auto")
	record(now.Add(-2*time.Minute), "attention", "auto")
	history, err := db.ListHealthMatrixHours(ctx, node.ID, now.Add(-time.Hour))
	if err != nil || len(history) != 1 {
		t.Fatalf("history: %v %v", history, err)
	}
	if h := history[0]; h.Degraded != 1 || h.Unknown != 1 || h.Unhealthy != 1 || h.Attention != 1 || h.Healthy != 0 {
		t.Fatalf("deduplication or manual sample changed counts: %+v", h)
	}
	availability, err := db.ListHealthMatrixAvailability(ctx, node.ID, now.Add(-9*time.Minute))
	if err != nil || len(availability) != 1 || availability[0].Available != 1 || availability[0].Measured != 2 || availability[0].Unknown != 1 {
		t.Fatalf("exact window or partial/attention availability: %v %v", availability, err)
	}
	if err := db.PruneHealthMatrix(ctx, now.Add(-30*24*time.Hour), now.Add(-90*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	samples, err := db.ListLatestHealthMatrixSamples(ctx)
	if err != nil || len(samples) != 1 || samples[0].Status != "attention" {
		t.Fatalf("latest: %v, %v", samples, err)
	}
	allHistory, err := db.ListHealthMatrixHours(ctx, node.ID, now.Add(-100*24*time.Hour))
	if err != nil || len(allHistory) != 2 || !allHistory[0].Hour.Equal(now.Add(-31*24*time.Hour)) {
		t.Fatalf("31-day summary should survive raw retention: %+v %v", allHistory, err)
	}
	incidents, err = db.ListHealthMatrixIncidents(ctx, node.ID, now.Add(-100*24*time.Hour))
	if err != nil || len(incidents) != 1 || incidents[0].Status != "unhealthy" ||
		incidents[0].ResolvedAt == nil || !incidents[0].ResolvedAt.Equal(now.Add(-2*time.Minute)) {
		t.Fatalf("recovery or resolved incident retention: %+v %v", incidents, err)
	}
	if err := db.PruneHealthMatrix(ctx, now, now.Add(-90*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if latest, err := db.LatestHealthMatrixSample(ctx, node.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expired raw sample remains: %v %v", latest, err)
	}
}
