package mcp

import (
	"context"
	"errors"
	"net/http"
	"time"

	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
)

func mcpAdminTokenJSON(t *store.MCPAdminToken, now time.Time) map[string]any {
	status := "active"
	if t.RevokedAt != nil {
		status = "revoked"
	} else if !t.ExpiresAt.After(now) {
		status = "expired"
	}
	return map[string]any{
		"id":               t.ID,
		"name":             t.Name,
		"user_id":          t.UserID,
		"login":            t.Login,
		"role":             t.UserRole,
		"user_status":      t.UserStatus,
		"status":           status,
		"created_at":       shared.FmtTS(t.CreatedAt),
		"expires_at":       shared.FmtTS(t.ExpiresAt),
		"revoked_at":       shared.FmtTSP(t.RevokedAt),
		"last_used_at":     shared.FmtTSP(t.LastUsedAt),
		"call_count":       t.CallCount,
		"actions_total":    t.ActionsTotal,
		"actions_pending":  t.ActionsPending,
		"actions_accepted": t.ActionsAccepted,
		"actions_failed":   t.ActionsFailed,
		"actions_rejected": t.ActionsRejected,
		"actions_expired":  t.ActionsExpired,
	}
}

func (s *Service) buildMCPAdminOverview(ctx context.Context, now time.Time) (map[string]any, *httpapi.Error) {
	tokens, err := s.DB().ListAdminMCPTokens(ctx, now)
	if err != nil {
		s.Log.Error("admin mcp overview tokens failed", "error", err.Error(), "request_id", httpapi.RequestIDFrom(ctx))
		return nil, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
	}
	calls24, actions24, err := s.DB().CountMCPUsageSince(ctx, now.Add(-24*time.Hour))
	if err != nil {
		s.Log.Error("admin mcp overview usage failed", "error", err.Error(), "request_id", httpapi.RequestIDFrom(ctx))
		return nil, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
	}
	usage, err := s.DB().MCPToolUsage(ctx)
	if err != nil {
		s.Log.Error("admin mcp overview tool usage failed", "error", err.Error(), "request_id", httpapi.RequestIDFrom(ctx))
		return nil, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
	}
	stats := map[string]any{
		"total_tokens":     len(tokens),
		"active_tokens":    0,
		"revoked_tokens":   0,
		"expired_tokens":   0,
		"total_calls":      int64(0),
		"calls_24h":        calls24,
		"actions_total":    0,
		"actions_24h":      actions24,
		"actions_pending":  0,
		"actions_accepted": 0,
		"actions_failed":   0,
		"actions_rejected": 0,
		"actions_expired":  0,
	}
	items := make([]map[string]any, 0, len(tokens))
	for i := range tokens {
		t := &tokens[i]
		items = append(items, mcpAdminTokenJSON(t, now))
		stats["total_calls"] = stats["total_calls"].(int64) + t.CallCount
		stats["actions_total"] = stats["actions_total"].(int) + t.ActionsTotal
		stats["actions_pending"] = stats["actions_pending"].(int) + t.ActionsPending
		stats["actions_accepted"] = stats["actions_accepted"].(int) + t.ActionsAccepted
		stats["actions_failed"] = stats["actions_failed"].(int) + t.ActionsFailed
		stats["actions_rejected"] = stats["actions_rejected"].(int) + t.ActionsRejected
		stats["actions_expired"] = stats["actions_expired"].(int) + t.ActionsExpired
		switch {
		case t.RevokedAt != nil:
			stats["revoked_tokens"] = stats["revoked_tokens"].(int) + 1
		case !t.ExpiresAt.After(now):
			stats["expired_tokens"] = stats["expired_tokens"].(int) + 1
		default:
			stats["active_tokens"] = stats["active_tokens"].(int) + 1
		}
	}
	toolUsage := make([]map[string]any, 0, len(usage))
	for _, u := range usage {
		toolUsage = append(toolUsage, map[string]any{"tool": u.Tool, "calls": u.Calls})
	}
	return map[string]any{
		"generated_at": shared.FmtTS(now),
		"stats":        stats,
		"tool_usage":   toolUsage,
		"items":        items,
	}, nil
}

func (s *Service) handleAdminMCPOverview(w http.ResponseWriter, r *http.Request) {
	if !s.requireMCPEnabled(w, r) {
		return
	}
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireAdmin(w, r, ac) {
		return
	}
	ctx := r.Context()
	out, ae := s.buildMCPAdminOverview(ctx, s.Now())
	if ae != nil {
		httpapi.WriteError(w, r, ae)
		return
	}
	s.Audit(ctx, r, ac, "admin.mcp.overview", "mcp", "", "", "success", shared.AuditMeta{"tokens": len(out["items"].([]map[string]any))})
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, out)
}

func (s *Service) handleAdminRevokeMCPToken(w http.ResponseWriter, r *http.Request) {
	if !s.requireMCPEnabled(w, r) {
		return
	}
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireAdmin(w, r, ac) {
		return
	}
	var req struct {
		Confirm bool   `json:"confirm"`
		Reason  string `json:"reason"`
	}
	body, e := httpapi.DecodeJSONBody(r, &req, false)
	if e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	if len(req.Reason) > 500 {
		httpapi.WriteError(w, r, httpapi.BadRequest("reason too long"))
		return
	}
	if !s.Guard.RequireStepUp(w, r, ac, req.Confirm) {
		return
	}
	tokenID := r.PathValue("token_id")
	s.RunIdempotent(w, r, ac, body, true, func() (int, any, string, *httpapi.Error) {
		ctx := r.Context()
		now := s.Now()
		found, err := s.DB().RevokeMCPTokenByID(ctx, tokenID, now)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return 0, nil, "", httpapi.ErrNotFound("MCP_TOKEN_NOT_FOUND")
			}
			return 0, nil, "", httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		if !found {
			return 0, nil, "", httpapi.ErrNotFound("MCP_TOKEN_NOT_FOUND")
		}
		s.Audit(ctx, r, ac, "admin.mcp_token.revoke", "mcp_token", tokenID, "", "success", shared.AuditMeta{"reason": req.Reason})
		return http.StatusOK, map[string]any{"token_id": tokenID, "revoked": true}, "", nil
	})
}
