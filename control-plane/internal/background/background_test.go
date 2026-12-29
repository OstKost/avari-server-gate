package background

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

func testLogger() (*slog.Logger, *lockedBuffer) {
	buf := &lockedBuffer{}
	return slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})), buf
}

type loopHandle struct {
	cancel context.CancelFunc
	done   chan struct{}
}

func startLoop(t *testing.T, run func(context.Context)) *loopHandle {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	h := &loopHandle{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(h.done)
		run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-h.done:
		case <-time.After(2 * time.Second):
			t.Error("worker did not stop after context cancellation")
		}
	})
	return h
}

func (h *loopHandle) stop(t *testing.T) {
	t.Helper()
	h.cancel()
	select {
	case <-h.done:
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not stop after context cancellation")
	}
}

func waitValue[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(2 * time.Second):
		var zero T
		t.Fatalf("timed out waiting for %s", what)
		return zero
	}
}

type fakeOutbox struct {
	calls chan int
	mu    sync.Mutex
	n     int
	errOn int
}

func (f *fakeOutbox) ProcessOnce(context.Context) (int, error) {
	f.mu.Lock()
	f.n++
	n := f.n
	f.mu.Unlock()
	f.calls <- n
	if n == f.errOn {
		return 0, errors.New("boom")
	}
	return 1, nil
}

func (f *fakeOutbox) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.n
}

func TestOutboxLoopRunsLogsErrorAndStops(t *testing.T) {
	log, buf := testLogger()
	runner := &fakeOutbox{calls: make(chan int, 8), errOn: 1}
	loop := &OutboxLoop{Runner: runner, Interval: 5 * time.Millisecond, Log: log}
	h := startLoop(t, loop.Run)

	if got := waitValue(t, runner.calls, "first outbox pass"); got != 1 {
		t.Fatalf("first call = %d", got)
	}
	if got := waitValue(t, runner.calls, "second outbox pass"); got < 2 {
		t.Fatalf("second call = %d", got)
	}
	h.stop(t)
	if !strings.Contains(buf.String(), "outbox iteration failed") || !strings.Contains(buf.String(), "boom") {
		t.Fatalf("expected logged outbox error, got %q", buf.String())
	}
}

func TestOutboxLoopCancelledContextDoesNotRun(t *testing.T) {
	runner := &fakeOutbox{calls: make(chan int, 1)}
	loop := &OutboxLoop{Runner: runner, Interval: time.Hour}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	loop.Run(ctx)
	if runner.count() != 0 {
		t.Fatalf("cancelled outbox ran %d times", runner.count())
	}
}

type fakeHealth struct {
	calls chan int
	mu    sync.Mutex
	n     int
}

func (f *fakeHealth) HealthCheckOnce(context.Context) (int, error) {
	f.mu.Lock()
	f.n++
	n := f.n
	f.mu.Unlock()
	f.calls <- n
	if n == 1 {
		return 0, errors.New("health failed")
	}
	return 1, nil
}

func TestHealthLoopRunsLogsErrorAndStops(t *testing.T) {
	log, buf := testLogger()
	runner := &fakeHealth{calls: make(chan int, 4)}
	loop := &HealthLoop{Runner: runner, Interval: 5 * time.Millisecond, Log: log}
	h := startLoop(t, loop.Run)
	waitValue(t, runner.calls, "first health pass")
	waitValue(t, runner.calls, "second health pass")
	h.stop(t)
	if !strings.Contains(buf.String(), "health loop failed") || !strings.Contains(buf.String(), "health failed") {
		t.Fatalf("expected logged health error, got %q", buf.String())
	}
}

func TestHealthLoopCancelledContextDoesNotRun(t *testing.T) {
	runner := &fakeHealth{calls: make(chan int, 1)}
	loop := &HealthLoop{Runner: runner, Interval: time.Hour}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	loop.Run(ctx)
	if runner.n != 0 {
		t.Fatalf("cancelled health loop ran %d times", runner.n)
	}
}

type fakeReconcile struct {
	calls chan int
	mu    sync.Mutex
	n     int
}

func (f *fakeReconcile) ReconcileOnce(context.Context) (int, error) {
	f.mu.Lock()
	f.n++
	n := f.n
	f.mu.Unlock()
	f.calls <- n
	if n == 1 {
		return 0, errors.New("reconcile failed")
	}
	return 1, nil
}

func TestReconcileLoopRunsLogsErrorAndStops(t *testing.T) {
	log, buf := testLogger()
	runner := &fakeReconcile{calls: make(chan int, 4)}
	loop := &ReconcileLoop{Runner: runner, Interval: 5 * time.Millisecond, Log: log}
	h := startLoop(t, loop.Run)
	waitValue(t, runner.calls, "first reconcile pass")
	waitValue(t, runner.calls, "second reconcile pass")
	h.stop(t)
	if !strings.Contains(buf.String(), "reconcile loop failed") || !strings.Contains(buf.String(), "reconcile failed") {
		t.Fatalf("expected logged reconcile error, got %q", buf.String())
	}
}

func TestReconcileLoopCancelledContextDoesNotRun(t *testing.T) {
	runner := &fakeReconcile{calls: make(chan int, 1)}
	loop := &ReconcileLoop{Runner: runner, Interval: time.Hour}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	loop.Run(ctx)
	if runner.n != 0 {
		t.Fatalf("cancelled reconcile loop ran %d times", runner.n)
	}
}

type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) Set(t time.Time) {
	c.mu.Lock()
	c.t = t
	c.mu.Unlock()
}

type fakeAvailabilityRecorder struct {
	slots chan int64
	err   error
}

func (f *fakeAvailabilityRecorder) RecordAvailability(_ context.Context, slot int64) error {
	f.slots <- slot
	return f.err
}

func TestAvailabilityLoopRecordsQuarterSlotAndStops(t *testing.T) {
	clock := &testClock{t: time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)}
	recorder := &fakeAvailabilityRecorder{slots: make(chan int64, 4)}
	durations := make(chan time.Duration, 4)
	timerC := make(chan time.Time, 4)
	var stops int
	var stopMu sync.Mutex
	loop := &AvailabilityLoop{
		Recorder: recorder,
		Now:      clock.Now,
		newTimer: func(d time.Duration) (<-chan time.Time, func()) {
			durations <- d
			return timerC, func() {
				stopMu.Lock()
				stops++
				stopMu.Unlock()
			}
		},
	}
	h := startLoop(t, loop.Run)

	if got := waitValue(t, durations, "first availability delay"); got != AvailabilitySlot {
		t.Fatalf("first delay = %v, want %v", got, AvailabilitySlot)
	}
	slotTime := clock.Now().Add(AvailabilitySlot)
	clock.Set(slotTime)
	timerC <- slotTime
	if got := waitValue(t, recorder.slots, "availability slot"); got != slotTime.Unix() {
		t.Fatalf("recorded slot = %d, want %d", got, slotTime.Unix())
	}
	if got := waitValue(t, durations, "second availability delay"); got != AvailabilitySlot {
		t.Fatalf("second delay = %v, want %v", got, AvailabilitySlot)
	}
	h.stop(t)
	stopMu.Lock()
	defer stopMu.Unlock()
	if stops != 1 {
		t.Fatalf("timer stop calls = %d, want 1", stops)
	}
}

func TestAvailabilityLoopLogsErrorAndContinues(t *testing.T) {
	log, buf := testLogger()
	clock := &testClock{t: time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)}
	recorder := &fakeAvailabilityRecorder{slots: make(chan int64, 4), err: errors.New("snapshot failed")}
	durations := make(chan time.Duration, 4)
	timerC := make(chan time.Time, 4)
	loop := &AvailabilityLoop{
		Recorder: recorder,
		Now:      clock.Now,
		Log:      log,
		newTimer: func(d time.Duration) (<-chan time.Time, func()) {
			durations <- d
			return timerC, func() {}
		},
	}
	h := startLoop(t, loop.Run)
	waitValue(t, durations, "first availability delay")
	first := clock.Now().Add(AvailabilitySlot)
	clock.Set(first)
	timerC <- first
	waitValue(t, recorder.slots, "failed availability slot")
	waitValue(t, durations, "second availability delay")
	h.stop(t)
	if !strings.Contains(buf.String(), "availability snapshot failed") || !strings.Contains(buf.String(), "snapshot failed") {
		t.Fatalf("expected logged availability error, got %q", buf.String())
	}
}

func TestAvailabilityLoopCancelStopsPendingTimer(t *testing.T) {
	recorder := &fakeAvailabilityRecorder{slots: make(chan int64, 1)}
	timerC := make(chan time.Time)
	var stops int
	var stopMu sync.Mutex
	loop := &AvailabilityLoop{
		Recorder: recorder,
		Now:      func() time.Time { return time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC) },
		newTimer: func(time.Duration) (<-chan time.Time, func()) {
			return timerC, func() {
				stopMu.Lock()
				stops++
				stopMu.Unlock()
			}
		},
	}
	h := startLoop(t, loop.Run)
	h.stop(t)
	stopMu.Lock()
	defer stopMu.Unlock()
	if stops != 1 {
		t.Fatalf("timer stop calls = %d, want 1", stops)
	}
	select {
	case slot := <-recorder.slots:
		t.Fatalf("unexpected recorded slot %d", slot)
	default:
	}
}
