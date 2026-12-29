package background

import (
	"context"
	"log/slog"
	"time"
)

// StepUpExpirer expires overdue step-up challenges and updates bot messages.
type StepUpExpirer interface {
	ExpireStepUpOnce(ctx context.Context) error
}

// StepUpLoop periodically cleans up expired step-up challenges.
type StepUpLoop struct {
	Runner   StepUpExpirer
	Interval time.Duration
	Log      *slog.Logger
}

// Run expires step-up challenges on every ticker interval until ctx is
// cancelled. The first pass happens after the first interval.
func (w *StepUpLoop) Run(ctx context.Context) {
	if w == nil || w.Runner == nil {
		return
	}
	interval := w.Interval
	if interval <= 0 {
		interval = DefaultStepUpInterval
	}
	log := loggerOrDiscard(w.Log)
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := w.Runner.ExpireStepUpOnce(ctx); err != nil {
				log.Error("step-up cleanup failed", "error", err.Error())
			}
		}
	}
}
