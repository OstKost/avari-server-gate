package background

import (
	"context"
	"log/slog"
	"time"
)

// HealthRunner performs one node health / cascade synchronization pass.
type HealthRunner interface {
	HealthCheckOnce(ctx context.Context) (int, error)
}

// ReconcileRunner performs one credential reconciliation pass.
type ReconcileRunner interface {
	ReconcileOnce(ctx context.Context) (int, error)
}

// HealthLoop is the periodic node health-poll loop with deterministic jitter.
type HealthLoop struct {
	Runner        HealthRunner
	Interval      time.Duration
	JitterPercent int
	Log           *slog.Logger
}

// Run polls node health until ctx is cancelled. The first pass occurs after
// one jittered interval, matching the previous scheduler.
func (w *HealthLoop) Run(ctx context.Context) {
	if w == nil || w.Runner == nil {
		return
	}
	interval := w.Interval
	if interval <= 0 {
		interval = DefaultHealthInterval
	}
	log := loggerOrDiscard(w.Log)
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(JitterDuration(interval, w.JitterPercent, "health")):
		}
		if _, err := w.Runner.HealthCheckOnce(ctx); err != nil {
			log.Error("health loop failed", "error", err.Error())
		}
	}
}

// ReconcileLoop is the periodic Gate/CP credential reconciliation loop.
type ReconcileLoop struct {
	Runner        ReconcileRunner
	Interval      time.Duration
	JitterPercent int
	Log           *slog.Logger
}

// Run reconciles credentials until ctx is cancelled, using one jittered delay
// per iteration.
func (w *ReconcileLoop) Run(ctx context.Context) {
	if w == nil || w.Runner == nil {
		return
	}
	interval := w.Interval
	if interval <= 0 {
		interval = DefaultReconcileInterval
	}
	log := loggerOrDiscard(w.Log)
	for {
		delay := JitterDuration(interval, w.JitterPercent, "reconcile")
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		if _, err := w.Runner.ReconcileOnce(ctx); err != nil {
			log.Error("reconcile loop failed", "error", err.Error())
		}
	}
}
