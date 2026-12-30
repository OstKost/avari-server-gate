package background

import (
	"context"
	"log/slog"
	"time"
)

// DiagnosticsRunner performs one diagnostics pass over enabled nodes.
type DiagnosticsRunner interface {
	RunDiagnosticsOnce(ctx context.Context) (int, error)
}

type DiagnosticsFunc func(ctx context.Context) (int, error)

func (run DiagnosticsFunc) RunDiagnosticsOnce(ctx context.Context) (int, error) {
	return run(ctx)
}

// DiagnosticsLoop periodically probes enabled nodes.
type DiagnosticsLoop struct {
	Runner        DiagnosticsRunner
	Interval      time.Duration
	JitterPercent int
	Log           *slog.Logger
}

// Run executes an immediate pass and then repeats after each jittered interval
// until ctx is cancelled.
func (w *DiagnosticsLoop) Run(ctx context.Context) {
	if w == nil || w.Runner == nil {
		return
	}
	interval := w.Interval
	if interval <= 0 {
		interval = DefaultDiagnosticsInterval
	}
	log := loggerOrDiscard(w.Log)
	for {
		if ctx.Err() != nil {
			return
		}
		if _, err := w.Runner.RunDiagnosticsOnce(ctx); err != nil && ctx.Err() == nil {
			log.Error("diagnostics loop failed", "error", err.Error())
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(JitterDuration(interval, w.JitterPercent, "diagnostics")):
		}
	}
}
