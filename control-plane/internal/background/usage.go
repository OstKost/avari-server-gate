package background

import (
	"context"
	"log/slog"
	"time"
)

// UsagePoller polls usage counters from healthy enabled nodes.
type UsagePoller interface {
	PollUsageOnce(ctx context.Context, now time.Time) (int, error)
}

// UsageLoop periodically polls node traffic counters.
type UsageLoop struct {
	Poller   UsagePoller
	Enabled  bool
	Interval time.Duration
	Now      func() time.Time
	Log      *slog.Logger
}

func (w *UsageLoop) now() time.Time {
	if w.Now != nil {
		return w.Now().UTC()
	}
	return time.Now().UTC()
}

// Run performs an immediate poll and then repeats every Interval until ctx is
// cancelled. Disabled usage polling returns immediately.
func (w *UsageLoop) Run(ctx context.Context) {
	if w == nil || !w.Enabled || w.Poller == nil {
		return
	}
	interval := w.Interval
	if interval <= 0 {
		interval = DefaultUsageInterval
	}
	log := loggerOrDiscard(w.Log)
	tick := func() {
		if _, err := w.Poller.PollUsageOnce(ctx, w.now()); err != nil {
			log.Error("usage loop failed", "error", err.Error())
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
