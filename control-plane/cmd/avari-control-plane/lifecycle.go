package main

import (
	"context"
	"sync"
	"time"
)

const serveShutdownTimeout = 10 * time.Second

// runServeLifecycle owns the serve worker lifecycle: start workers, wait for
// parent cancellation or the HTTP serve result, cancel and join workers,
// shut down HTTP, and only then run closeFn.
func runServeLifecycle(
	parent context.Context,
	workers []func(context.Context),
	serveErr <-chan error,
	onParentCancel func(),
	shutdown func(context.Context) error,
	closeFn func(),
) error {
	workersCtx, cancelWorkers := context.WithCancel(parent)
	var wg sync.WaitGroup
	for _, run := range workers {
		if run == nil {
			continue
		}
		wg.Add(1)
		go func(run func(context.Context)) {
			defer wg.Done()
			run(workersCtx)
		}(run)
	}

	var err error
	select {
	case <-parent.Done():
		if onParentCancel != nil {
			onParentCancel()
		}
	case serveResult, ok := <-serveErr:
		if ok {
			err = serveResult
		}
	}

	cancelWorkers()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), serveShutdownTimeout)
	defer cancel()
	if shutdown != nil {
		_ = shutdown(shutdownCtx)
	}
	wg.Wait()
	if closeFn != nil {
		closeFn()
	}
	return err
}
