package mcp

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

	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/httpapi"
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

func (s *Service) handleAgentProfileAction(tool string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ag, ok := s.requireAgentToken(w, r)
		if !ok {
			return
		}
		ctx := r.Context()
		var req mcpProfileActionRequest
		if _, e := httpapi.DecodeJSONBody(r, &req, false); e != nil {
			httpapi.WriteError(w, r, e)
			return
		}
		req.ProfileID = strings.TrimSpace(req.ProfileID)
		req.Reason = strings.TrimSpace(req.Reason)
		req.RequestID = strings.TrimSpace(req.RequestID)
		if !validProfileIDValue(req.ProfileID) {
			httpapi.WriteError(w, r, httpapi.BadRequest("invalid profile_id"))
			return
		}
		if tool != "prepare_export_profile" && !validMCPReason(req.Reason) {
			httpapi.WriteError(w, r, httpapi.BadRequest("reason must be <= 500 bytes without control characters"))
			return
		}
		if req.RequestID != "" && !ValidMCPRequestID(req.RequestID) {
			httpapi.WriteError(w, r, httpapi.BadRequest("invalid request_id"))
			return
		}
		if tool == "prepare_export_profile" {
			req.Reason = ""
		}
		now := s.Now()
		p, err := s.DB().GetProfile(ctx, req.ProfileID)
		if err != nil || p.UserID != ag.User.ID {
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
				return
			}
			httpapi.WriteError(w, r, httpapi.ErrNotFound("PROFILE_NOT_FOUND"))
			return
		}
		status := p.Status
		switch tool {
		case "prepare_export_profile":
			if status != "active" {
				s.writeWithMCPProfileStatus(w, r, status)
				return
			}
		case "prepare_rotate_profile", "prepare_revoke_profile":
			switch status {
			case "revoked", "failed":
				httpapi.WriteError(w, r, httpapi.ErrF(http.StatusConflict, "CREDENTIAL_CONFLICT", "Profile is not available"))
				return
			case "provisioning", "rotation_pending", "revocation_pending":
				httpapi.WriteError(w, r, httpapi.ErrF(http.StatusConflict, "OPERATION_PENDING", "Another operation is in progress"))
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
			if existing, err := s.DB().GetMCPActionByClientRequestID(ctx, ag.User.ID, req.RequestID); err == nil {
				if existing.ParamsDigest != digestHex || existing.Tool != tool {
					httpapi.WriteError(w, r, httpapi.ErrF(http.StatusConflict, "MCP_ACTION_CONFLICT", "request_id was already used with different parameters"))
					return
				}
				if existing.Status == "pending" && !existing.ExpiresAt.After(now) {
					_, _ = s.DB().ResolveMCPAction(ctx, existing.ID, "pending", "expired", "system", now, "", "", "", "")
					existing.Status = "expired"
					existing.DecidedAt = shared.Ptr(now)
				}
				s.auditAgent(r, ag, "mcp_agent.call", "agent_api", tool, existing.ID, "success", shared.AuditMeta{"idempotent": true})
				httpapi.SetNoStore(w)
				httpapi.WriteJSON(w, http.StatusOK, s.ActionJSON(existing))
				return
			} else if !errors.Is(err, store.ErrNotFound) {
				httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
				return
			}
		}
		pending, err := s.DB().CountPendingMCPActions(ctx, ag.User.ID, now)
		if err != nil {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
			return
		}
		if pending >= s.Cfg.MCP.MaxPending {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusConflict, "MCP_PENDING_LIMIT", "Too many pending MCP actions"))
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
			ID:              shared.NewID(),
			UserID:          ag.User.ID,
			TokenID:         ag.Token.ID,
			Tool:            tool,
			ClientRequestID: req.RequestID,
			ParamsJSON:      string(paramsBytes),
			ParamsDigest:    digestHex,
			Summary:         summary,
			Status:          "pending",
			CreatedAt:       now,
			ExpiresAt:       now.Add(time.Duration(s.Cfg.MCP.ActionTTLMinutes) * time.Minute),
		}
		if err := s.DB().CreateMCPAction(ctx, action); err != nil {
			if errors.Is(err, store.ErrConflict) {
				httpapi.WriteError(w, r, httpapi.ErrF(http.StatusConflict, "MCP_ACTION_CONFLICT", "request_id conflict"))
				return
			}
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
			return
		}
		s.auditAgent(r, ag, "mcp_agent.call", "agent_api", tool, action.ID, "success", nil)
		s.auditAgent(r, ag, "mcp_action.prepare", "mcp_action", action.ID, "", "success", shared.AuditMeta{
			"tool": tool, "profile_id": req.ProfileID,
		})
		httpapi.SetNoStore(w)
		httpapi.WriteJSON(w, http.StatusCreated, s.ActionJSON(action))
	}
}

func (s *Service) writeWithMCPProfileStatus(w http.ResponseWriter, r *http.Request, status string) {
	switch status {
	case "provisioning", "rotation_pending", "revocation_pending":
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusConflict, "OPERATION_PENDING", "Profile operation is in progress"))
	case "unavailable":
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "Node is unavailable"))
	default:
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusConflict, "SECRET_UNAVAILABLE", "Secret is not available"))
	}
}

// --- Agent API: one-time export artifacts (MCP resources) ---

func (s *Service) handleAgentListExports(w http.ResponseWriter, r *http.Request) {
	ag, ok := s.requireAgentToken(w, r)
	if !ok {
		return
	}
	now := s.Now()
	metas := s.exports().List(ag.User.ID, now)
	items := make([]map[string]any, 0, len(metas))
	for _, m := range metas {
		items = append(items, map[string]any{
			"artifact_id": m.ID, "profile_id": m.ProfileID, "filename": m.Filename,
			"content_type": m.ContentType, "size": m.Size, "sha256": m.SHA256,
			"qr_available": m.QRAvailable, "created_at": shared.FmtTS(m.CreatedAt), "expires_at": shared.FmtTS(m.ExpiresAt),
		})
	}
	s.auditAgent(r, ag, "mcp_agent.call", "agent_api", "exports.list", "", "success", nil)
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Service) handleAgentConsumeExport(w http.ResponseWriter, r *http.Request) {
	ag, ok := s.requireAgentToken(w, r)
	if !ok {
		return
	}
	artifact, ok := s.exports().Consume(ag.User.ID, r.PathValue("artifact_id"), s.Now())
	if !ok {
		s.auditAgent(r, ag, "mcp_resource.call", "mcp_export", "", "", "denied", shared.AuditMeta{"reason": "not_found"})
		httpapi.WriteError(w, r, httpapi.ErrNotFound("MCP_EXPORT_NOT_FOUND"))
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
		"expires_at":    shared.FmtTS(artifact.ExpiresAt),
		"config_base64": base64.StdEncoding.EncodeToString(artifact.Config),
	}
	if len(artifact.QRPNG) > 0 {
		resp["qr_png_base64"] = base64.StdEncoding.EncodeToString(artifact.QRPNG)
	}
	wipeBytes(artifact.Config)
	wipeBytes(artifact.QRPNG)
	s.auditAgent(r, ag, "mcp_resource.call", "mcp_export", artifact.ID, "", "success", shared.AuditMeta{
		"profile_id": artifact.ProfileID, "size": artifact.Size, "qr_available": artifact.QRAvailable,
	})
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, resp)
}

// --- Agent API: read-only admin tools ---

func (s *Service) requireAgentAdmin(w http.ResponseWriter, r *http.Request, ag *mcpActionContext) bool {
	if ag.User.Role != "admin" {
		s.auditAgent(r, ag, "mcp_agent.call", "agent_api", "admin", "", "denied", shared.AuditMeta{"reason": "admin_only"})
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "ADMIN_ONLY", "Administrator role required"))
		return false
	}
	return true
}

func (s *Service) handleAgentAdminOverview(w http.ResponseWriter, r *http.Request) {
	ag, ok := s.requireAgentToken(w, r)
	if !ok {
		return
	}
	if !s.requireAgentAdmin(w, r, ag) {
		return
	}
	out, ae := s.buildMCPAdminOverview(r.Context(), s.Now())
	if ae != nil {
		httpapi.WriteError(w, r, ae)
		return
	}
	s.auditAgent(r, ag, "mcp_agent.call", "agent_api", "admin.overview", "", "success", nil)
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, out)
}

func (s *Service) handleAgentAdminUsers(w http.ResponseWriter, r *http.Request) {
	ag, ok := s.requireAgentToken(w, r)
	if !ok {
		return
	}
	if !s.requireAgentAdmin(w, r, ag) {
		return
	}
	q := r.URL.Query()
	role, status := q.Get("role"), q.Get("status")
	if role != "" && role != "user" && role != "admin" {
		httpapi.WriteError(w, r, httpapi.BadRequest("role must be user|admin"))
		return
	}
	if status != "" && status != "pending_approval" && status != "active" && status != "rejected" && status != "suspended" {
		httpapi.WriteError(w, r, httpapi.BadRequest("invalid status"))
		return
	}
	items, next, err := s.DB().ListUsers(r.Context(), store.UserFilter{Role: role, Status: status, Limit: shared.ParseLimit(q.Get("limit"), 50)})
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	out := make([]map[string]any, 0, len(items))
	for i := range items {
		out = append(out, s.AdminUserJSON(r.Context(), &items[i]))
	}
	s.auditAgent(r, ag, "mcp_agent.call", "agent_api", "admin.users", "", "success", nil)
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"items": out, "next_cursor": shared.NilIfEmpty(next)})
}

func (s *Service) handleAgentAdminNodes(w http.ResponseWriter, r *http.Request) {
	ag, ok := s.requireAgentToken(w, r)
	if !ok {
		return
	}
	if !s.requireAgentAdmin(w, r, ag) {
		return
	}
	ctx := r.Context()
	nodes, err := s.DB().ListNodesWithCapabilities(ctx)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	out := make([]map[string]any, 0, len(nodes))
	for i := range nodes {
		out = append(out, s.AgentNodeJSON(ctx, nodes[i]))
	}
	s.auditAgent(r, ag, "mcp_agent.call", "agent_api", "admin.nodes", "", "success", nil)
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"items": out, "next_cursor": nil})
}

func (s *Service) handleAgentAdminOperations(w http.ResponseWriter, r *http.Request) {
	ag, ok := s.requireAgentToken(w, r)
	if !ok {
		return
	}
	if !s.requireAgentAdmin(w, r, ag) {
		return
	}
	q := r.URL.Query()
	status := q.Get("status")
	switch status {
	case "", "pending", "dispatched", "applied", "failed", "unknown":
	default:
		httpapi.WriteError(w, r, httpapi.BadRequest("invalid operation status"))
		return
	}
	f := store.OperationFilter{
		Status: status, UserID: q.Get("user_id"), Type: q.Get("type"),
		Cursor: q.Get("cursor"), Limit: shared.ParseLimit(q.Get("limit"), 50),
	}
	items, next, err := s.DB().ListOperations(r.Context(), f)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	out := make([]map[string]any, 0, len(items))
	for i := range items {
		out = append(out, shared.OperationJSON(&items[i]))
	}
	s.auditAgent(r, ag, "mcp_agent.call", "agent_api", "admin.operations", "", "success", nil)
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"items": out, "next_cursor": shared.NilIfEmpty(next)})
}
