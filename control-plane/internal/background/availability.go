package background

import (
	"context"
	"log/slog"
	"time"
)

// AvailabilityRecorder persists one availability snapshot for a 15-minute slot.
type AvailabilityRecorder interface {
	RecordAvailability(ctx context.Context, slot int64) error
}

// AvailabilityLoop records availability history aligned to 15-minute slots.
type AvailabilityLoop struct {
	Recorder AvailabilityRecorder
	Now      func() time.Time
	Log      *slog.Logger

	// newTimer is injectable in tests; nil uses time.NewTimer.
	newTimer func(time.Duration) (<-chan time.Time, func())
}

func (w *AvailabilityLoop) now() time.Time {
	if w.Now != nil {
		return w.Now()
	}
	return time.Now()
}

// Run records snapshots at each quarter-hour boundary until ctx is cancelled.
func (w *AvailabilityLoop) Run(ctx context.Context) {
	if w == nil || w.Recorder == nil {
		return
	}
	log := loggerOrDiscard(w.Log)
	newTimer := w.newTimer
	if newTimer == nil {
		newTimer = func(d time.Duration) (<-chan time.Time, func()) {
			t := time.NewTimer(d)
			return t.C, func() { t.Stop() }
		}
	}
	for {
		now := w.now()
		next := now.Truncate(AvailabilitySlot).Add(AvailabilitySlot)
		timerC, stop := newTimer(next.Sub(now))
		select {
		case <-ctx.Done():
			stop()
			return
		case <-timerC:
			if err := w.Recorder.RecordAvailability(ctx, w.now().Truncate(AvailabilitySlot).Unix()); err != nil {
				log.Error("availability snapshot failed", "error", err)
			}
		}
	}
}
