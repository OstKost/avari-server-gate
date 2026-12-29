package background

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeDiagnostics struct {
	calls chan int
	mu    sync.Mutex
	n     int
}

func (f *fakeDiagnostics) RunDiagnosticsOnce(context.Context) (int, error) {
	f.mu.Lock()
	f.n++
	n := f.n
	f.mu.Unlock()
	f.calls <- n
	if n == 1 {
		return 0, errors.New("diagnostics failed")
	}
	return 1, nil
}

func (f *fakeDiagnostics) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.n
}

func TestDiagnosticsLoopRunsImmediatelyLogsErrorAndContinues(t *testing.T) {
	log, buf := testLogger()
	runner := &fakeDiagnostics{calls: make(chan int, 4)}
	loop := &DiagnosticsLoop{Runner: runner, Interval: 5 * time.Millisecond, Log: log}
	h := startLoop(t, loop.Run)
	if got := waitValue(t, runner.calls, "immediate diagnostics pass"); got != 1 {
		t.Fatalf("first call = %d", got)
	}
	waitValue(t, runner.calls, "second diagnostics pass")
	h.stop(t)
	if !strings.Contains(buf.String(), "diagnostics loop failed") || !strings.Contains(buf.String(), "diagnostics failed") {
		t.Fatalf("expected logged diagnostics error, got %q", buf.String())
	}
}

func TestDiagnosticsLoopCancelledContextDoesNotRun(t *testing.T) {
	runner := &fakeDiagnostics{calls: make(chan int, 1)}
	loop := &DiagnosticsLoop{Runner: runner, Interval: time.Hour}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	loop.Run(ctx)
	if runner.count() != 0 {
		t.Fatalf("cancelled diagnostics loop ran %d times", runner.count())
	}
}

type fakeStepUp struct {
	calls chan int
	mu    sync.Mutex
	n     int
}

func (f *fakeStepUp) ExpireStepUpOnce(context.Context) error {
	f.mu.Lock()
	f.n++
	n := f.n
	f.mu.Unlock()
	f.calls <- n
	if n == 1 {
		return errors.New("step-up failed")
	}
	return nil
}

func (f *fakeStepUp) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.n
}

func TestStepUpLoopRunsLogsErrorAndStops(t *testing.T) {
	log, buf := testLogger()
	runner := &fakeStepUp{calls: make(chan int, 4)}
	loop := &StepUpLoop{Runner: runner, Interval: 5 * time.Millisecond, Log: log}
	h := startLoop(t, loop.Run)
	waitValue(t, runner.calls, "first step-up pass")
	waitValue(t, runner.calls, "second step-up pass")
	h.stop(t)
	if !strings.Contains(buf.String(), "step-up cleanup failed") || !strings.Contains(buf.String(), "step-up failed") {
		t.Fatalf("expected logged step-up error, got %q", buf.String())
	}
}

func TestStepUpLoopCancelledContextDoesNotRun(t *testing.T) {
	runner := &fakeStepUp{calls: make(chan int, 1)}
	loop := &StepUpLoop{Runner: runner, Interval: time.Hour}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	loop.Run(ctx)
	if runner.count() != 0 {
		t.Fatalf("cancelled step-up loop ran %d times", runner.count())
	}
}

type fakeMCPExpirer struct {
	calls chan time.Time
	mu    sync.Mutex
	n     int
}

func (f *fakeMCPExpirer) ExpireOverdueMCPActionsAll(_ context.Context, now time.Time) error {
	f.mu.Lock()
	f.n++
	n := f.n
	f.mu.Unlock()
	f.calls <- now
	if n == 1 {
		return errors.New("mcp cleanup failed")
	}
	return nil
}

func (f *fakeMCPExpirer) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.n
}

func TestMCPActionsLoopRunsImmediatelyLogsErrorAndStops(t *testing.T) {
	log, buf := testLogger()
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("MSK", 3*3600))
	runner := &fakeMCPExpirer{calls: make(chan time.Time, 4)}
	loop := &MCPActionsLoop{
		Expirer:  runner,
		Interval: 5 * time.Millisecond,
		Now:      func() time.Time { return now },
		Log:      log,
	}
	h := startLoop(t, loop.Run)
	got := waitValue(t, runner.calls, "immediate mcp cleanup")
	if !got.Equal(now) || got.Location() != time.UTC {
		t.Fatalf("mcp cleanup now = %v (%v), want UTC %v", got, got.Location(), now.UTC())
	}
	waitValue(t, runner.calls, "second mcp cleanup")
	h.stop(t)
	if !strings.Contains(buf.String(), "mcp action cleanup failed") || !strings.Contains(buf.String(), "mcp cleanup failed") {
		t.Fatalf("expected logged mcp cleanup error, got %q", buf.String())
	}
}

func TestMCPActionsLoopSuppressesErrorAfterCancel(t *testing.T) {
	log, buf := testLogger()
	runner := &fakeMCPExpirer{calls: make(chan time.Time, 1)}
	loop := &MCPActionsLoop{
		Expirer:  runner,
		Interval: time.Hour,
		Now:      func() time.Time { return time.Unix(1_800_000_000, 0).UTC() },
		Log:      log,
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	loop.Run(ctx)
	if runner.count() != 1 {
		t.Fatalf("cancelled mcp loop calls = %d, want immediate pass once", runner.count())
	}
	if strings.Contains(buf.String(), "mcp action cleanup failed") {
		t.Fatalf("cancelled mcp loop logged error: %q", buf.String())
	}
}

type fakeUsagePoller struct {
	calls chan time.Time
	mu    sync.Mutex
	n     int
}

func (f *fakeUsagePoller) PollUsageOnce(_ context.Context, now time.Time) (int, error) {
	f.mu.Lock()
	f.n++
	n := f.n
	f.mu.Unlock()
	f.calls <- now
	if n == 1 {
		return 0, errors.New("usage failed")
	}
	return 1, nil
}

func (f *fakeUsagePoller) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.n
}

func TestUsageLoopDisabledDoesNotPoll(t *testing.T) {
	runner := &fakeUsagePoller{calls: make(chan time.Time, 1)}
	loop := &UsageLoop{Poller: runner, Enabled: false, Interval: time.Millisecond}
	loop.Run(context.Background())
	if runner.count() != 0 {
		t.Fatalf("disabled usage loop polled %d times", runner.count())
	}
}

func TestUsageLoopRunsImmediatelyLogsErrorAndStops(t *testing.T) {
	log, buf := testLogger()
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("MSK", 3*3600))
	runner := &fakeUsagePoller{calls: make(chan time.Time, 4)}
	loop := &UsageLoop{
		Poller:   runner,
		Enabled:  true,
		Interval: 5 * time.Millisecond,
		Now:      func() time.Time { return now },
		Log:      log,
	}
	h := startLoop(t, loop.Run)
	got := waitValue(t, runner.calls, "immediate usage poll")
	if !got.Equal(now) || got.Location() != time.UTC {
		t.Fatalf("usage poll now = %v (%v), want UTC %v", got, got.Location(), now.UTC())
	}
	waitValue(t, runner.calls, "second usage poll")
	h.stop(t)
	if !strings.Contains(buf.String(), "usage loop failed") || !strings.Contains(buf.String(), "usage failed") {
		t.Fatalf("expected logged usage error, got %q", buf.String())
	}
}

type fakeBilling struct {
	calls chan time.Time
	mu    sync.Mutex
	n     int
}

func (f *fakeBilling) RunBillingOnce(_ context.Context, now time.Time) (BillingRunResult, error) {
	f.mu.Lock()
	f.n++
	n := f.n
	f.mu.Unlock()
	f.calls <- now
	if n == 1 {
		return BillingRunResult{}, errors.New("billing failed")
	}
	return BillingRunResult{Period: "2026-01"}, nil
}

func (f *fakeBilling) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.n
}

func TestBillingLoopDisabledDoesNotRun(t *testing.T) {
	runner := &fakeBilling{calls: make(chan time.Time, 1)}
	loop := &BillingLoop{Runner: runner, Enabled: false, Interval: time.Millisecond}
	loop.Run(context.Background())
	if runner.count() != 0 {
		t.Fatalf("disabled billing loop ran %d times", runner.count())
	}
}

func TestBillingLoopRunsImmediatelyLogsErrorAndStops(t *testing.T) {
	log, buf := testLogger()
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("MSK", 3*3600))
	runner := &fakeBilling{calls: make(chan time.Time, 4)}
	loop := &BillingLoop{
		Runner:   runner,
		Enabled:  true,
		Interval: 5 * time.Millisecond,
		Now:      func() time.Time { return now },
		Log:      log,
	}
	h := startLoop(t, loop.Run)
	got := waitValue(t, runner.calls, "immediate billing pass")
	if !got.Equal(now) || got.Location() != time.UTC {
		t.Fatalf("billing now = %v (%v), want UTC %v", got, got.Location(), now.UTC())
	}
	waitValue(t, runner.calls, "second billing pass")
	h.stop(t)
	if !strings.Contains(buf.String(), "billing loop failed") || !strings.Contains(buf.String(), "billing failed") {
		t.Fatalf("expected logged billing error, got %q", buf.String())
	}
}

func TestJitterDurationDeterministicAndBounded(t *testing.T) {
	base := 30 * time.Second
	if got := JitterDuration(base, 0, "health"); got != base {
		t.Fatalf("zero jitter = %v, want %v", got, base)
	}
	if got := JitterDuration(base, -10, "health"); got != base {
		t.Fatalf("negative jitter = %v, want %v", got, base)
	}
	first := JitterDuration(base, 20, "health")
	second := JitterDuration(base, 20, "health")
	if first != second {
		t.Fatalf("jitter is not deterministic: %v != %v", first, second)
	}
	if first < 24*time.Second || first > 36*time.Second {
		t.Fatalf("jitter %v outside ±20%% of %v", first, base)
	}
}

func TestWorkersWithNilDependenciesReturnImmediately(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	(&OutboxLoop{}).Run(ctx)
	(&HealthLoop{}).Run(ctx)
	(&AvailabilityLoop{}).Run(ctx)
	(&DiagnosticsLoop{}).Run(ctx)
	(&ReconcileLoop{}).Run(ctx)
	(&StepUpLoop{}).Run(ctx)
	(&MCPActionsLoop{}).Run(ctx)
	(&UsageLoop{Enabled: true}).Run(ctx)
	(&BillingLoop{Enabled: true}).Run(ctx)
}
