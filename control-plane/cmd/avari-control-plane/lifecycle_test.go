package main

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func waitSignal(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func waitInt(t *testing.T, ch <-chan int, what string) int {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		return 0
	}
}

func waitErr(t *testing.T, ch <-chan error, what string) error {
	t.Helper()
	select {
	case err := <-ch:
		return err
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		return nil
	}
}

func TestRunServeLifecycleParentCancellationJoinsWorkersBeforeClose(t *testing.T) {
	runServeLifecycleOrderingCase(t, true)
}

func TestRunServeLifecycleServeErrorJoinsWorkersBeforeCloseAndPreservesError(t *testing.T) {
	runServeLifecycleOrderingCase(t, false)
}

func runServeLifecycleOrderingCase(t *testing.T, parentCancellation bool) {
	t.Helper()
	const workersCount = 2

	parentCtx, cancelParent := context.WithCancel(context.Background())
	t.Cleanup(cancelParent)
	serveErrCh := make(chan error, 1)

	started := make(chan int, workersCount)
	ctxCanceled := make(chan int, workersCount)
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseWorkers := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseWorkers)
	var completed atomic.Int32

	workers := make([]func(context.Context), 0, workersCount)
	for i := 0; i < workersCount; i++ {
		id := i
		workers = append(workers, func(ctx context.Context) {
			started <- id
			<-ctx.Done()
			ctxCanceled <- id
			<-release
			completed.Add(1)
		})
	}

	shutdownCalled := make(chan struct{}, 1)
	closeCalled := make(chan struct{}, 1)
	var closeObserved int32 = -1
	var shutdownCalls atomic.Int32
	var closeCalls atomic.Int32
	var parentCancelCalls atomic.Int32

	var timelineMu sync.Mutex
	var timeline []string
	addEvent := func(event string) {
		timelineMu.Lock()
		timeline = append(timeline, event)
		timelineMu.Unlock()
	}
	onParentCancel := func() {
		parentCancelCalls.Add(1)
		addEvent("parent_cancel")
	}
	shutdown := func(ctx context.Context) error {
		shutdownCalls.Add(1)
		addEvent("shutdown")
		if _, ok := ctx.Deadline(); !ok {
			return errors.New("shutdown context has no deadline")
		}
		shutdownCalled <- struct{}{}
		return errors.New("shutdown error must not replace lifecycle result")
	}
	closeFn := func() {
		closeCalls.Add(1)
		addEvent("close")
		closeObserved = completed.Load()
		closeCalled <- struct{}{}
	}

	sentServeErr := errors.New("http serve failed")
	resultCh := make(chan error, 1)
	go func() {
		resultCh <- runServeLifecycle(parentCtx, workers, serveErrCh, onParentCancel, shutdown, closeFn)
	}()

	for i := 0; i < workersCount; i++ {
		waitInt(t, started, "worker start")
	}

	if parentCancellation {
		cancelParent()
	} else {
		serveErrCh <- sentServeErr
		close(serveErrCh)
	}

	waitSignal(t, shutdownCalled, "shutdown callback")
	for i := 0; i < workersCount; i++ {
		waitInt(t, ctxCanceled, "worker context cancellation")
	}
	if completed.Load() != 0 {
		t.Fatalf("workers completed before release: %d", completed.Load())
	}
	select {
	case <-closeCalled:
		t.Fatal("close callback ran before workers completed")
	default:
	}

	releaseWorkers()
	waitSignal(t, closeCalled, "close callback")
	if got := closeObserved; got != workersCount {
		t.Fatalf("close observed %d completed workers, want %d", got, workersCount)
	}
	if shutdownCalls.Load() != 1 || closeCalls.Load() != 1 {
		t.Fatalf("callback counts shutdown=%d close=%d", shutdownCalls.Load(), closeCalls.Load())
	}
	if parentCancellation && parentCancelCalls.Load() != 1 {
		t.Fatalf("parent cancellation callback calls = %d, want 1", parentCancelCalls.Load())
	}
	if !parentCancellation && parentCancelCalls.Load() != 0 {
		t.Fatalf("parent cancellation callback unexpectedly called for serve error")
	}

	gotErr := waitErr(t, resultCh, "lifecycle result")
	if parentCancellation {
		if gotErr != nil {
			t.Fatalf("parent cancellation result = %v, want nil", gotErr)
		}
	} else if !errors.Is(gotErr, sentServeErr) || gotErr != sentServeErr {
		t.Fatalf("serve error result = %v, want preserved %v", gotErr, sentServeErr)
	}

	timelineMu.Lock()
	defer timelineMu.Unlock()
	wantShutdownAt := len(timeline) - 2
	if len(timeline) < 2 || timeline[wantShutdownAt] != "shutdown" || timeline[len(timeline)-1] != "close" {
		t.Fatalf("callback order = %v, want ... shutdown, close", timeline)
	}
	if parentCancellation && (len(timeline) != 3 || timeline[0] != "parent_cancel") {
		t.Fatalf("parent cancellation order = %v", timeline)
	}
	if !parentCancellation && len(timeline) != 2 {
		t.Fatalf("serve error order = %v", timeline)
	}
}

func TestRunServeLifecycleClosedServeChannelReturnsNilWithNilCallbacks(t *testing.T) {
	serveErrCh := make(chan error)
	close(serveErrCh)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	shutdownCalled := make(chan struct{}, 1)
	closeCalled := make(chan struct{}, 1)
	var shutdownRan atomic.Bool
	err := runServeLifecycle(
		ctx,
		[]func(context.Context){nil},
		serveErrCh,
		nil,
		func(ctx context.Context) error {
			if _, ok := ctx.Deadline(); !ok {
				t.Error("shutdown context has no deadline")
			}
			shutdownRan.Store(true)
			shutdownCalled <- struct{}{}
			return nil
		},
		func() {
			if !shutdownRan.Load() {
				t.Error("close callback ran before shutdown")
			}
			closeCalled <- struct{}{}
		},
	)
	if err != nil {
		t.Fatalf("closed serve channel result = %v, want nil", err)
	}
	select {
	case <-shutdownCalled:
	default:
		t.Fatal("shutdown callback was not called")
	}
	select {
	case <-closeCalled:
	default:
		t.Fatal("close callback was not called")
	}

	if err := runServeLifecycle(ctx, nil, closedErrChannel(), nil, nil, nil); err != nil {
		t.Fatalf("nil callbacks result = %v, want nil", err)
	}
}

func closedErrChannel() <-chan error {
	ch := make(chan error)
	close(ch)
	return ch
}
