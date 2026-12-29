// Package background owns the Control Plane background scheduling loops.
// Workers depend on narrow interfaces (never on app.App or the composite
// store.Store) and stop when their Run context is cancelled.
package background

import (
	"hash/fnv"
	"io"
	"log/slog"
	"time"
)

const (
	DefaultOutboxInterval      = 500 * time.Millisecond
	DefaultHealthInterval      = 30 * time.Second
	AvailabilitySlot           = 15 * time.Minute
	DefaultDiagnosticsInterval = 2 * time.Minute
	DefaultReconcileInterval   = 60 * time.Second
	DefaultStepUpInterval      = time.Second
	MCPActionCleanupInterval   = time.Minute
	DefaultUsageInterval       = 60 * time.Second
	DefaultBillingInterval     = 60 * time.Second
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func loggerOrDiscard(log *slog.Logger) *slog.Logger {
	if log != nil {
		return log
	}
	return discardLogger()
}

// JitterDuration applies the deterministic ±percent jitter used by the CP
// health/reconcile/diagnostics schedulers.
func JitterDuration(base time.Duration, percent int, key string) time.Duration {
	if percent <= 0 {
		return base
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(key))
	frac := float64(h.Sum64()%1000) / 1000.0
	// ±percent%
	mult := 1.0 + (frac*2-1)*float64(percent)/100.0
	if mult < 0.1 {
		mult = 0.1
	}
	return time.Duration(float64(base) * mult)
}
