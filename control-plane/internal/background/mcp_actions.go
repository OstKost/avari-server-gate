package background

import (
	"context"
	"log/slog"
	"time"
)

// MCPActionExpirer marks overdue pending MCP actions as expired.
type MCPActionExpirer interface {
	ExpireOverdueMCPActionsAll(ctx context.Context, now time.Time) error
}

// MCPActionsLoop expires overdue MCP actions outside of read requests.
type MCPActionsLoop struct {
	Expirer  MCPActionExpirer
	Interval time.Duration
	Now      func() time.Time
	Log      *slog.Logger
}

func (w *MCPActionsLoop) now() time.Time {
	if w.Now != nil {
		return w.Now().UTC()
	}
	return time.Now().UTC()
}

// Run performs an immediate cleanup pass, then repeats on Interval until ctx
// is cancelled. Errors are logged only while the context is still active.
func (w *MCPActionsLoop) Run(ctx context.Context) {
	if w == nil || w.Expirer == nil {
		return
	}
	interval := w.Interval
	if interval <= 0 {
		interval = MCPActionCleanupInterval
	}
	log := loggerOrDiscard(w.Log)
	tick := func() {
		if err := w.Expirer.ExpireOverdueMCPActionsAll(ctx, w.now()); err != nil && ctx.Err() == nil {
			log.Error("mcp action cleanup failed", "error", err.Error())
		}
	}
	tick()
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			tick()
		}
	}
}
