package app

import (
	"context"
	"time"
)

const mcpActionCleanupInterval = time.Minute

// ExpireMCPActionsOnce выполняет один проход фонового истечения MCP-заявок.
func (a *App) ExpireMCPActionsOnce(ctx context.Context) error {
	return a.Store.ExpireOverdueMCPActionsAll(ctx, a.now())
}

// RunMCPActionsLoop переводит просроченные pending-заявки в expired вне GET.
func (a *App) RunMCPActionsLoop(ctx context.Context) {
	tick := func() {
		if err := a.ExpireMCPActionsOnce(ctx); err != nil && ctx.Err() == nil {
			a.Log.Error("mcp action cleanup failed", "error", err.Error())
		}
	}
	tick()
	t := time.NewTicker(mcpActionCleanupInterval)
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
