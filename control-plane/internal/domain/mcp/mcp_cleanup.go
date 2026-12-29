package mcp

import "context"

// ExpireMCPActionsOnce выполняет один проход фонового истечения MCP-заявок.
func (s *Service) ExpireMCPActionsOnce(ctx context.Context) error {
	return s.DB().ExpireOverdueMCPActionsAll(ctx, s.Now())
}
