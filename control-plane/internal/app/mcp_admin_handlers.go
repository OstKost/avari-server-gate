package app

import (
	"context"
	"errors"
	"net/http"
	"time"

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
		"created_at":       fmtTS(t.CreatedAt),
		"expires_at":       fmtTS(t.ExpiresAt),
		"revoked_at":       fmtTSP(t.RevokedAt),
		"last_used_at":     fmtTSP(t.LastUsedAt),
		"call_count":       t.CallCount,
		"actions_total":    t.ActionsTotal,
		"actions_pending":  t.ActionsPending,
		"actions_accepted": t.ActionsAccepted,
		"actions_failed":   t.ActionsFailed,
		"actions_rejected": t.ActionsRejected,
		"actions_expired":  t.ActionsExpired,
	}
}

func (a *App) buildMCPAdminOverview(ctx context.Context, now time.Time) (map[string]any, *apiError) {
	tokens, err := a.Store.ListAdminMCPTokens(ctx, now)
	if err != nil {
		a.Log.Error("admin mcp overview tokens failed", "error", err.Error(), "request_id", requestIDFrom(ctx))
		return nil, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
	}
	calls24, actions24, err := a.Store.CountMCPUsageSince(ctx, now.Add(-24*time.Hour))
	if err != nil {
		a.Log.Error("admin mcp overview usage failed", "error", err.Error(), "request_id", requestIDFrom(ctx))
		return nil, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
	}
	usage, err := a.Store.MCPToolUsage(ctx)
	if err != nil {
		a.Log.Error("admin mcp overview tool usage failed", "error", err.Error(), "request_id", requestIDFrom(ctx))
		return nil, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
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
		"generated_at": fmtTS(now),
		"stats":        stats,
		"tool_usage":   toolUsage,
		"items":        items,
	}, nil
}

func (a *App) handleAdminMCPOverview(w http.ResponseWriter, r *http.Request) {
	if !a.requireMCPEnabled(w, r) {
		return
	}
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireAdmin(w, r, ac) {
		return
	}
	ctx := r.Context()
	out, ae := a.buildMCPAdminOverview(ctx, a.now())
	if ae != nil {
		a.writeError(w, r, ae)
		return
	}
	a.audit(ctx, r, ac, "admin.mcp.overview", "mcp", "", "", "success", auditMeta{"tokens": len(out["items"].([]map[string]any))})
	setNoStore(w)
	writeJSON(w, http.StatusOK, out)
}

func (a *App) handleAdminRevokeMCPToken(w http.ResponseWriter, r *http.Request) {
	if !a.requireMCPEnabled(w, r) {
		return
	}
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireAdmin(w, r, ac) {
		return
	}
	var req struct {
		Confirm bool   `json:"confirm"`
		Reason  string `json:"reason"`
	}
	body, e := decodeJSONBody(r, &req, false)
	if e != nil {
		a.writeError(w, r, e)
		return
	}
	if len(req.Reason) > 500 {
		a.writeError(w, r, badRequest("reason too long"))
		return
	}
	if !a.requireStepUp(w, r, ac, req.Confirm) {
		return
	}
	tokenID := r.PathValue("token_id")
	a.runIdempotent(w, r, ac, body, true, func() (int, any, string, *apiError) {
		ctx := r.Context()
		now := a.now()
		found, err := a.Store.RevokeMCPTokenByID(ctx, tokenID, now)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return 0, nil, "", errNotFound("MCP_TOKEN_NOT_FOUND")
			}
			return 0, nil, "", errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		if !found {
			return 0, nil, "", errNotFound("MCP_TOKEN_NOT_FOUND")
		}
		a.audit(ctx, r, ac, "admin.mcp_token.revoke", "mcp_token", tokenID, "", "success", auditMeta{"reason": req.Reason})
		return http.StatusOK, map[string]any{"token_id": tokenID, "revoked": true}, "", nil
	})
}
