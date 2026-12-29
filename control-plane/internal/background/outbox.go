package background

import (
	"context"
	"log/slog"
	"time"
)

// OutboxRunner performs one operation-outbox pass.
type OutboxRunner interface {
	ProcessOnce(ctx context.Context) (int, error)
}

// OutboxLoop is the operation outbox worker.
type OutboxLoop struct {
	Runner   OutboxRunner
	Interval time.Duration
	Log      *slog.Logger
}

// Run processes the outbox on every ticker interval until ctx is cancelled.
// It preserves the existing behavior: the first tick happens after Interval,
// and a failed pass is logged without stopping the loop.
func (w *OutboxLoop) Run(ctx context.Context) {
	if w == nil || w.Runner == nil {
		return
	}
	interval := w.Interval
	if interval <= 0 {
		interval = DefaultOutboxInterval
	}
	log := loggerOrDiscard(w.Log)
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if _, err := w.Runner.ProcessOnce(ctx); err != nil {
				log.Error("outbox iteration failed", "error", err.Error())
			}
		}
	}
}
