package app

import "context"

// ExpireMCPActionsOnce выполняет один проход фонового истечения MCP-заявок.
func (a *App) ExpireMCPActionsOnce(ctx context.Context) error {
	return a.Store.ExpireOverdueMCPActionsAll(ctx, a.now())
}
