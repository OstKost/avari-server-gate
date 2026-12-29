package app

import (
	"context"
	"time"

	"avari-control-plane/internal/background"
)

// The methods below are compatibility wrappers for in-package callers/tests.
// All scheduling lives in internal/background.

func (a *App) RunOutbox(ctx context.Context) {
	(&background.OutboxLoop{
		Runner:   a,
		Interval: time.Duration(a.Cfg.Worker.PollIntervalMS) * time.Millisecond,
		Log:      a.Log,
	}).Run(ctx)
}

func (a *App) RunHealthLoop(ctx context.Context) {
	(&background.HealthLoop{
		Runner:        a,
		Interval:      time.Duration(a.Cfg.Gate.HealthIntervalSeconds) * time.Second,
		JitterPercent: a.Cfg.Gate.PollJitterPercent,
		Log:           a.Log,
	}).Run(ctx)
}

func (a *App) RunAvailabilityLoop(ctx context.Context) {
	(&background.AvailabilityLoop{
		Recorder: a,
		Log:      a.Log,
	}).Run(ctx)
}

func (a *App) RunDiagnosticsLoop(ctx context.Context) {
	(&background.DiagnosticsLoop{
		Runner:        a,
		Interval:      time.Duration(a.Cfg.Diagnostics.IntervalSeconds) * time.Second,
		JitterPercent: a.Cfg.Gate.PollJitterPercent,
		Log:           a.Log,
	}).Run(ctx)
}

func (a *App) RunReconcileLoop(ctx context.Context) {
	(&background.ReconcileLoop{
		Runner:        a,
		Interval:      time.Duration(a.Cfg.Gate.ReconcileIntervalSecs) * time.Second,
		JitterPercent: a.Cfg.Gate.PollJitterPercent,
		Log:           a.Log,
	}).Run(ctx)
}

func (a *App) RunStepUpLoop(ctx context.Context) {
	(&background.StepUpLoop{
		Runner: a,
		Log:    a.Log,
	}).Run(ctx)
}

func (a *App) RunMCPActionsLoop(ctx context.Context) {
	(&background.MCPActionsLoop{
		Expirer: a.Store,
		Now:     a.Now,
		Log:     a.Log,
	}).Run(ctx)
}

func (a *App) RunUsageLoop(ctx context.Context) {
	(&background.UsageLoop{
		Poller:   a,
		Enabled:  a.Cfg.Billing.Enabled,
		Interval: time.Duration(a.Cfg.Billing.UsagePollIntervalSeconds) * time.Second,
		Now:      a.Now,
		Log:      a.Log,
	}).Run(ctx)
}

func (a *App) RunBillingLoop(ctx context.Context) {
	(&background.BillingLoop{
		Runner:   a,
		Enabled:  a.Cfg.Billing.Enabled,
		Interval: time.Duration(a.Cfg.Billing.BillingPollIntervalSeconds) * time.Second,
		Now:      a.Now,
		Log:      a.Log,
	}).Run(ctx)
}
