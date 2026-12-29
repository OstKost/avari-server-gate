package app

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"avari-control-plane/internal/store"
)

type mcpProfileActionRequest struct {
	ProfileID string `json:"profile_id"`
	Reason    string `json:"reason"`
	RequestID string `json:"request_id"`
}

func validMCPReason(v string) bool {
	if v == "" {
		return true
	}
	if len(v) > 500 {
		return false
	}
	for _, r := range v {
		if r < 0x20 && r != '\n' && r != '\t' {
			return false
		}
		if r == 0x7f {
			return false
		}
	}
	return true
}

func profileDisplayLabel(p *store.Profile) string {
	if p.Label != nil && strings.TrimSpace(*p.Label) != "" {
		return *p.Label
	}
	return "Профиль"
}

func (a *App) handleAgentProfileAction(tool string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ag, ok := a.requireAgentToken(w, r)
		if !ok {
			return
		}
		ctx := r.Context()
		var req mcpProfileActionRequest
		if _, e := decodeJSONBody(r, &req, false); e != nil {
			a.writeError(w, r, e)
			return
		}
		req.ProfileID = strings.TrimSpace(req.ProfileID)
		req.Reason = strings.TrimSpace(req.Reason)
		req.RequestID = strings.TrimSpace(req.RequestID)
		if !validProfileIDValue(req.ProfileID) {
			a.writeError(w, r, badRequest("invalid profile_id"))
			return
		}
		if tool != "prepare_export_profile" && !validMCPReason(req.Reason) {
			a.writeError(w, r, badRequest("reason must be <= 500 bytes without control characters"))
			return
		}
		if req.RequestID != "" && !validMCPRequestID(req.RequestID) {
			a.writeError(w, r, badRequest("invalid request_id"))
			return
		}
		if tool == "prepare_export_profile" {
			req.Reason = ""
		}
		now := a.now()
		p, err := a.Store.GetProfile(ctx, req.ProfileID)
		if err != nil || p.UserID != ag.User.ID {
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
				return
			}
			a.writeError(w, r, errNotFound("PROFILE_NOT_FOUND"))
			return
		}
		status := p.Status
		switch tool {
		case "prepare_export_profile":
			if status != "active" {
				a.writeWithMCPProfileStatus(w, r, status)
				return
			}
		case "prepare_rotate_profile", "prepare_revoke_profile":
			switch status {
			case "revoked", "failed":
				a.writeError(w, r, errf(http.StatusConflict, "CREDENTIAL_CONFLICT", "Profile is not available"))
				return
			case "provisioning", "rotation_pending", "revocation_pending":
				a.writeError(w, r, errf(http.StatusConflict, "OPERATION_PENDING", "Another operation is in progress"))
				return
			}
		}

		var paramsBytes []byte
		if tool == "prepare_export_profile" {
			paramsBytes, _ = json.Marshal(mcpExportActionParams{ProfileID: req.ProfileID})
		} else {
			paramsBytes, _ = json.Marshal(mcpProfileActionParams{ProfileID: req.ProfileID, Reason: req.Reason})
		}
		digest := sha256.Sum256(paramsBytes)
		digestHex := hex.EncodeToString(digest[:])
		if req.RequestID != "" {
			if existing, err := a.Store.GetMCPActionByClientRequestID(ctx, ag.User.ID, req.RequestID); err == nil {
				if existing.ParamsDigest != digestHex || existing.Tool != tool {
					a.writeError(w, r, errf(http.StatusConflict, "MCP_ACTION_CONFLICT", "request_id was already used with different parameters"))
					return
				}
				if existing.Status == "pending" && !existing.ExpiresAt.After(now) {
					_, _ = a.Store.ResolveMCPAction(ctx, existing.ID, "pending", "expired", "system", now, "", "", "", "")
					existing.Status = "expired"
					existing.DecidedAt = ptr(now)
				}
				a.auditAgent(r, ag, "mcp_agent.call", "agent_api", tool, existing.ID, "success", auditMeta{"idempotent": true})
				setNoStore(w)
				writeJSON(w, http.StatusOK, a.mcpActionJSON(existing))
				return
			} else if !errors.Is(err, store.ErrNotFound) {
				a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
				return
			}
		}
		pending, err := a.Store.CountPendingMCPActions(ctx, ag.User.ID, now)
		if err != nil {
			a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
			return
		}
		if pending >= a.Cfg.MCP.MaxPending {
			a.writeError(w, r, errf(http.StatusConflict, "MCP_PENDING_LIMIT", "Too many pending MCP actions"))
			return
		}
		label := profileDisplayLabel(p)
		var summary string
		switch tool {
		case "prepare_rotate_profile":
			summary = fmt.Sprintf("Создать новый секрет (ротация) для профиля «%s»", label)
		case "prepare_revoke_profile":
			summary = fmt.Sprintf("Отозвать профиль «%s»", label)
			if req.Reason != "" {
				reason := strings.NewReplacer("\n", " ", "\r", " ", "\t", " ").Replace(req.Reason)
				if len([]rune(reason)) > 120 {
					reason = string([]rune(reason)[:120]) + "…"
				}
				summary += " · причина: " + reason
			}
		case "prepare_export_profile":
			summary = fmt.Sprintf("Выдать конфигурацию и QR для профиля «%s»", label)
		}
		action := &store.MCPAction{
			ID:              newID(),
			UserID:          ag.User.ID,
			TokenID:         ag.Token.ID,
			Tool:            tool,
			ClientRequestID: req.RequestID,
			ParamsJSON:      string(paramsBytes),
			ParamsDigest:    digestHex,
			Summary:         summary,
			Status:          "pending",
			CreatedAt:       now,
			ExpiresAt:       now.Add(time.Duration(a.Cfg.MCP.ActionTTLMinutes) * time.Minute),
		}
		if err := a.Store.CreateMCPAction(ctx, action); err != nil {
			if errors.Is(err, store.ErrConflict) {
				a.writeError(w, r, errf(http.StatusConflict, "MCP_ACTION_CONFLICT", "request_id conflict"))
				return
			}
			a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
			return
		}
		a.auditAgent(r, ag, "mcp_agent.call", "agent_api", tool, action.ID, "success", nil)
		a.auditAgent(r, ag, "mcp_action.prepare", "mcp_action", action.ID, "", "success", auditMeta{
			"tool": tool, "profile_id": req.ProfileID,
		})
		setNoStore(w)
		writeJSON(w, http.StatusCreated, a.mcpActionJSON(action))
	}
}

func (a *App) writeWithMCPProfileStatus(w http.ResponseWriter, r *http.Request, status string) {
	switch status {
	case "provisioning", "rotation_pending", "revocation_pending":
		a.writeError(w, r, errf(http.StatusConflict, "OPERATION_PENDING", "Profile operation is in progress"))
	case "unavailable":
		a.writeError(w, r, errf(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "Node is unavailable"))
	default:
		a.writeError(w, r, errf(http.StatusConflict, "SECRET_UNAVAILABLE", "Secret is not available"))
	}
}

// --- Agent API: one-time export artifacts (MCP resources) ---

func (a *App) handleAgentListExports(w http.ResponseWriter, r *http.Request) {
	ag, ok := a.requireAgentToken(w, r)
	if !ok {
		return
	}
	now := a.now()
	metas := a.MCPExports.List(ag.User.ID, now)
	items := make([]map[string]any, 0, len(metas))
	for _, m := range metas {
		items = append(items, map[string]any{
			"artifact_id": m.ID, "profile_id": m.ProfileID, "filename": m.Filename,
			"content_type": m.ContentType, "size": m.Size, "sha256": m.SHA256,
			"qr_available": m.QRAvailable, "created_at": fmtTS(m.CreatedAt), "expires_at": fmtTS(m.ExpiresAt),
		})
	}
	a.auditAgent(r, ag, "mcp_agent.call", "agent_api", "exports.list", "", "success", nil)
	setNoStore(w)
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (a *App) handleAgentConsumeExport(w http.ResponseWriter, r *http.Request) {
	ag, ok := a.requireAgentToken(w, r)
	if !ok {
		return
	}
	artifact, ok := a.MCPExports.Consume(ag.User.ID, r.PathValue("artifact_id"), a.now())
	if !ok {
		a.auditAgent(r, ag, "mcp_resource.call", "mcp_export", "", "", "denied", auditMeta{"reason": "not_found"})
		a.writeError(w, r, errNotFound("MCP_EXPORT_NOT_FOUND"))
		return
	}
	resp := map[string]any{
		"artifact_id":   artifact.ID,
		"profile_id":    artifact.ProfileID,
		"filename":      artifact.Filename,
		"content_type":  artifact.ContentType,
		"format":        artifact.Format,
		"size":          artifact.Size,
		"sha256":        artifact.SHA256,
		"qr_available":  artifact.QRAvailable,
		"expires_at":    fmtTS(artifact.ExpiresAt),
		"config_base64": base64.StdEncoding.EncodeToString(artifact.Config),
	}
	if len(artifact.QRPNG) > 0 {
		resp["qr_png_base64"] = base64.StdEncoding.EncodeToString(artifact.QRPNG)
	}
	wipeBytes(artifact.Config)
	wipeBytes(artifact.QRPNG)
	a.auditAgent(r, ag, "mcp_resource.call", "mcp_export", artifact.ID, "", "success", auditMeta{
		"profile_id": artifact.ProfileID, "size": artifact.Size, "qr_available": artifact.QRAvailable,
	})
	setNoStore(w)
	writeJSON(w, http.StatusOK, resp)
}

// --- Agent API: read-only admin tools ---

func (a *App) requireAgentAdmin(w http.ResponseWriter, r *http.Request, ag *mcpActionContext) bool {
	if ag.User.Role != "admin" {
		a.auditAgent(r, ag, "mcp_agent.call", "agent_api", "admin", "", "denied", auditMeta{"reason": "admin_only"})
		a.writeError(w, r, errf(http.StatusForbidden, "ADMIN_ONLY", "Administrator role required"))
		return false
	}
	return true
}

func (a *App) handleAgentAdminOverview(w http.ResponseWriter, r *http.Request) {
	ag, ok := a.requireAgentToken(w, r)
	if !ok {
		return
	}
	if !a.requireAgentAdmin(w, r, ag) {
		return
	}
	out, ae := a.buildMCPAdminOverview(r.Context(), a.now())
	if ae != nil {
		a.writeError(w, r, ae)
		return
	}
	a.auditAgent(r, ag, "mcp_agent.call", "agent_api", "admin.overview", "", "success", nil)
	setNoStore(w)
	writeJSON(w, http.StatusOK, out)
}

func (a *App) handleAgentAdminUsers(w http.ResponseWriter, r *http.Request) {
	ag, ok := a.requireAgentToken(w, r)
	if !ok {
		return
	}
	if !a.requireAgentAdmin(w, r, ag) {
		return
	}
	q := r.URL.Query()
	role, status := q.Get("role"), q.Get("status")
	if role != "" && role != "user" && role != "admin" {
		a.writeError(w, r, badRequest("role must be user|admin"))
		return
	}
	if status != "" && status != "pending_approval" && status != "active" && status != "rejected" && status != "suspended" {
		a.writeError(w, r, badRequest("invalid status"))
		return
	}
	items, next, err := a.Store.ListUsers(r.Context(), store.UserFilter{Role: role, Status: status, Limit: parseLimit(q.Get("limit"), 50)})
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	out := make([]map[string]any, 0, len(items))
	for i := range items {
		out = append(out, a.adminUserJSON(r.Context(), &items[i]))
	}
	a.auditAgent(r, ag, "mcp_agent.call", "agent_api", "admin.users", "", "success", nil)
	setNoStore(w)
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "next_cursor": nilIfEmpty(next)})
}

func (a *App) handleAgentAdminNodes(w http.ResponseWriter, r *http.Request) {
	ag, ok := a.requireAgentToken(w, r)
	if !ok {
		return
	}
	if !a.requireAgentAdmin(w, r, ag) {
		return
	}
	ctx := r.Context()
	nodes, err := a.Store.ListNodesWithCapabilities(ctx)
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	out := make([]map[string]any, 0, len(nodes))
	for i := range nodes {
		out = append(out, a.agentNodeJSON(ctx, nodes[i]))
	}
	a.auditAgent(r, ag, "mcp_agent.call", "agent_api", "admin.nodes", "", "success", nil)
	setNoStore(w)
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "next_cursor": nil})
}

func (a *App) handleAgentAdminOperations(w http.ResponseWriter, r *http.Request) {
	ag, ok := a.requireAgentToken(w, r)
	if !ok {
		return
	}
	if !a.requireAgentAdmin(w, r, ag) {
		return
	}
	q := r.URL.Query()
	status := q.Get("status")
	switch status {
	case "", "pending", "dispatched", "applied", "failed", "unknown":
	default:
		a.writeError(w, r, badRequest("invalid operation status"))
		return
	}
	f := store.OperationFilter{
		Status: status, UserID: q.Get("user_id"), Type: q.Get("type"),
		Cursor: q.Get("cursor"), Limit: parseLimit(q.Get("limit"), 50),
	}
	items, next, err := a.Store.ListOperations(r.Context(), f)
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	out := make([]map[string]any, 0, len(items))
	for i := range items {
		out = append(out, operationJSON(&items[i]))
	}
	a.auditAgent(r, ag, "mcp_agent.call", "agent_api", "admin.operations", "", "success", nil)
	setNoStore(w)
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "next_cursor": nilIfEmpty(next)})
}
