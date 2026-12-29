package background

import (
	"context"
	"log/slog"
	"time"
)

// BillingRunResult is the result of one idempotent daily billing pass.
type BillingRunResult struct {
	Period            string `json:"period"`
	PlansCreated      int    `json:"plans_created"`
	ChargesApplied    int    `json:"charges_applied"`
	EstimatesCreated  int    `json:"estimates_created"`
	NotificationsSent int    `json:"notifications_sent"`
}

// BillingRunner performs one idempotent daily billing pass.
type BillingRunner interface {
	RunBillingOnce(ctx context.Context, now time.Time) (BillingRunResult, error)
}

// BillingLoop periodically runs daily billing.
type BillingLoop struct {
	Runner   BillingRunner
	Enabled  bool
	Interval time.Duration
	Now      func() time.Time
	Log      *slog.Logger
}

func (w *BillingLoop) now() time.Time {
	if w.Now != nil {
		return w.Now().UTC()
	}
	return time.Now().UTC()
}

// Run performs an immediate billing pass and then repeats every Interval until
// ctx is cancelled. Disabled billing returns immediately.
func (w *BillingLoop) Run(ctx context.Context) {
	if w == nil || !w.Enabled || w.Runner == nil {
		return
	}
	interval := w.Interval
	if interval <= 0 {
		interval = DefaultBillingInterval
	}
	log := loggerOrDiscard(w.Log)
	tick := func() {
		if _, err := w.Runner.RunBillingOnce(ctx, w.now()); err != nil {
			log.Error("billing loop failed", "error", err.Error())
		}
	}
	tick()
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
			tick()
		}
	}
}
