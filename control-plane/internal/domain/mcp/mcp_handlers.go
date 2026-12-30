package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"avari-control-plane/internal/cpsec"
	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/protocolcatalog"
	"avari-control-plane/internal/store"
)

var stepUpSensitiveMCPTools = map[string]bool{
	"prepare_rotate_profile": true,
	"prepare_revoke_profile": true,
}

type mcpCreateProfileParams struct {
	Protocol string `json:"protocol"`
	Route    string `json:"route"`
	Label    string `json:"label"`
	NodeID   string `json:"node_id"`
}

type mcpActionContext struct {
	User  *store.User
	Token *store.MCPToken
}

func (s *Service) Enabled() bool { return s.Cfg.MCP.Enabled }

func (s *Service) requireMCPEnabled(w http.ResponseWriter, r *http.Request) bool {
	if !s.Enabled() {
		httpapi.WriteError(w, r, httpapi.ErrNotFound("NOT_FOUND"))
		return false
	}
	return true
}

func validMCPTokenName(name string) bool {
	name = strings.TrimSpace(name)
	if len(name) < 1 || len(name) > 64 {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func ValidMCPRequestID(v string) bool {
	if len(v) == 0 || len(v) > 128 {
		return false
	}
	for _, c := range v {
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == ':' {
			continue
		}
		return false
	}
	return true
}

func validNodeIDValue(v string) bool {
	if len(v) == 0 || len(v) > 64 {
		return false
	}
	for _, c := range v {
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			continue
		}
		return false
	}
	return true
}

func mcpTokenJSON(t *store.MCPToken, now time.Time) map[string]any {
	active := t.RevokedAt == nil && t.ExpiresAt.After(now)
	return map[string]any{
		"id":           t.ID,
		"name":         t.Name,
		"created_at":   shared.FmtTS(t.CreatedAt),
		"expires_at":   shared.FmtTS(t.ExpiresAt),
		"revoked_at":   shared.FmtTSP(t.RevokedAt),
		"last_used_at": shared.FmtTSP(t.LastUsedAt),
		"active":       active,
	}
}

// --- Web cabinet: MCP tokens ---

func (s *Service) handleListMCPTokens(w http.ResponseWriter, r *http.Request) {
	if !s.requireMCPEnabled(w, r) {
		return
	}
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireActive(w, r, ac) {
		return
	}
	items, err := s.DB().ListMCPTokens(r.Context(), ac.User.ID)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	now := s.Now()
	out := make([]map[string]any, 0, len(items))
	for i := range items {
		out = append(out, mcpTokenJSON(&items[i], now))
	}
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Service) handleCreateMCPToken(w http.ResponseWriter, r *http.Request) {
	if !s.requireMCPEnabled(w, r) {
		return
	}
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireActive(w, r, ac) {
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if _, e := httpapi.DecodeJSONBody(r, &req, false); e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if !validMCPTokenName(req.Name) {
		httpapi.WriteError(w, r, httpapi.BadRequest("name must be 1..64 characters without control characters"))
		return
	}
	raw, err := cpsec.RandomToken(32)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	raw = "avm_" + raw
	now := s.Now()
	tok := &store.MCPToken{
		ID:        shared.NewID(),
		UserID:    ac.User.ID,
		Name:      req.Name,
		TokenHash: cpsec.HashToken("mcp_token", raw),
		CreatedAt: now,
		ExpiresAt: now.Add(time.Duration(s.Cfg.MCP.TokenTTLDays) * 24 * time.Hour),
	}
	if err := s.DB().CreateMCPToken(r.Context(), tok); err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	s.Audit(r.Context(), r, ac, "mcp_token.issue", "mcp_token", tok.ID, "", "success", shared.AuditMeta{"name": tok.Name})
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusCreated, map[string]any{
		"id":         tok.ID,
		"name":       tok.Name,
		"token":      raw,
		"created_at": shared.FmtTS(tok.CreatedAt),
		"expires_at": shared.FmtTS(tok.ExpiresAt),
	})
}

func (s *Service) handleRevokeMCPToken(w http.ResponseWriter, r *http.Request) {
	if !s.requireMCPEnabled(w, r) {
		return
	}
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireActive(w, r, ac) {
		return
	}
	id := r.PathValue("token_id")
	found, err := s.DB().RevokeMCPToken(r.Context(), ac.User.ID, id, s.Now())
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if !found {
		httpapi.WriteError(w, r, httpapi.ErrNotFound("MCP_TOKEN_NOT_FOUND"))
		return
	}
	s.Audit(r.Context(), r, ac, "mcp_token.revoke", "mcp_token", id, "", "success", shared.AuditMeta{})
	w.WriteHeader(http.StatusNoContent)
}

// --- Web cabinet: pending actions ---

func (s *Service) handleListMCPActions(w http.ResponseWriter, r *http.Request) {
	if !s.requireMCPEnabled(w, r) {
		return
	}
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireActive(w, r, ac) {
		return
	}
	ctx := r.Context()
	now := s.Now()
	status := r.URL.Query().Get("status")
	if status != "" && status != "pending" && status != "accepted" && status != "failed" && status != "rejected" && status != "expired" {
		httpapi.WriteError(w, r, httpapi.BadRequest("status must be pending|accepted|failed|rejected|expired"))
		return
	}
	items, err := s.DB().ListMCPActions(ctx, ac.User.ID, status, shared.ParseLimit(r.URL.Query().Get("limit"), 20), now)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	out := make([]map[string]any, 0, len(items))
	for i := range items {
		out = append(out, s.ActionJSON(&items[i]))
	}
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Service) handleApproveMCPAction(w http.ResponseWriter, r *http.Request) {
	if !s.requireMCPEnabled(w, r) {
		return
	}
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireActive(w, r, ac) {
		return
	}
	actionID := r.PathValue("action_id")
	act, err := s.DB().GetMCPAction(r.Context(), actionID)
	if err != nil || act.UserID != ac.User.ID {
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
			return
		}
		httpapi.WriteError(w, r, httpapi.ErrNotFound("MCP_ACTION_NOT_FOUND"))
		return
	}
	if stepUpSensitiveMCPTools[act.Tool] {
		if !s.Guard.RequireFreshStepUp(w, r, ac) {
			return
		}
	}
	res, ae := s.ApproveMCPActionForUser(r.Context(), r, ac.User, actionID, ac.User.ID, s.Now())
	if ae != nil {
		httpapi.WriteError(w, r, ae)
		return
	}
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, s.ActionJSON(res.Action))
}

func (s *Service) handleRejectMCPAction(w http.ResponseWriter, r *http.Request) {
	if !s.requireMCPEnabled(w, r) {
		return
	}
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireActive(w, r, ac) {
		return
	}
	updated, ae := s.RejectMCPActionForUser(r.Context(), r, ac.User, r.PathValue("action_id"), ac.User.ID, s.Now())
	if ae != nil {
		httpapi.WriteError(w, r, ae)
		return
	}
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, s.ActionJSON(updated))
}

// --- Agent API (/agent/v1, loopback only, bearer avm_...) ---

func (s *Service) requireAgentToken(w http.ResponseWriter, r *http.Request) (*mcpActionContext, bool) {
	if !s.Enabled() {
		httpapi.WriteError(w, r, httpapi.ErrNotFound("NOT_FOUND"))
		return nil, false
	}
	hdr := r.Header.Get("Authorization")
	if !strings.HasPrefix(hdr, "Bearer ") {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "UNAUTHENTICATED", "Authentication required"))
		return nil, false
	}
	raw := strings.TrimSpace(strings.TrimPrefix(hdr, "Bearer "))
	if !strings.HasPrefix(raw, "avm_") || len(raw) < 20 || len(raw) > 256 {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "UNAUTHENTICATED", "Invalid or expired MCP token"))
		return nil, false
	}
	ctx := r.Context()
	tok, err := s.DB().GetMCPTokenByHash(ctx, cpsec.HashToken("mcp_token", raw))
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "UNAUTHENTICATED", "Invalid or expired MCP token"))
		return nil, false
	}
	now := s.Now()
	if tok.RevokedAt != nil || !tok.ExpiresAt.After(now) {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "UNAUTHENTICATED", "Invalid or expired MCP token"))
		return nil, false
	}
	user, err := s.DB().GetUserByID(ctx, tok.UserID)
	if err != nil || user.Status != "active" {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "UNAUTHENTICATED", "Invalid or expired MCP token"))
		return nil, false
	}
	if ok, retry := s.AllowRate("mcp:token:"+tok.ID, s.Cfg.MCP.RatePerMinute, time.Minute); !ok {
		httpapi.WriteError(w, r, httpapi.RateError(retry))
		return nil, false
	}
	_ = s.DB().TouchMCPToken(ctx, tok.ID, now)
	return &mcpActionContext{User: user, Token: tok}, true
}

func (s *Service) auditAgent(r *http.Request, ag *mcpActionContext, action, targetType, targetID, opID, result string, meta shared.AuditMeta) {
	ac := &shared.AuthContext{User: ag.User}
	if meta == nil {
		meta = shared.AuditMeta{}
	}
	meta["token_id"] = ag.Token.ID
	s.Audit(r.Context(), r, ac, action, targetType, targetID, opID, result, meta)
}

func (s *Service) handleAgentMe(w http.ResponseWriter, r *http.Request) {
	ag, ok := s.requireAgentToken(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	s.auditAgent(r, ag, "mcp_agent.call", "agent_api", "me", "", "success", nil)
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{
		"user_id": ag.User.ID,
		"login":   ag.User.Login,
		"role":    ag.User.Role,
		"status":  ag.User.Status,
		"quotas":  s.QuotaFor(ctx, ag.User),
		"token": map[string]any{
			"id":         ag.Token.ID,
			"name":       ag.Token.Name,
			"created_at": shared.FmtTS(ag.Token.CreatedAt),
			"expires_at": shared.FmtTS(ag.Token.ExpiresAt),
		},
	})
}

func (s *Service) handleAgentListProfiles(w http.ResponseWriter, r *http.Request) {
	ag, ok := s.requireAgentToken(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	items, next, err := s.DB().ListProfiles(ctx, store.ProfileFilter{UserID: ag.User.ID, Limit: 100})
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	out := make([]map[string]any, 0, len(items))
	for i := range items {
		out = append(out, s.ProfileJSON(ctx, &items[i]))
	}
	s.auditAgent(r, ag, "mcp_agent.call", "agent_api", "profiles.list", "", "success", nil)
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"items": out, "next_cursor": shared.NilIfEmpty(next)})
}

func (s *Service) agentAvailabilityEntry(ctx context.Context, proto string, nodes []store.NodeWithCapabilities, allowAdminOnly bool, now time.Time) map[string]any {
	entry := map[string]any{
		"protocol": proto,
		"direct":   s.Cascade.DirectAvailability(proto, nodes, allowAdminOnly),
	}
	if protocolcatalog.IsCascadeProtocol(proto) {
		state, _ := s.DB().GetCascadeState(ctx, proto)
		comp := s.Cascade.ComputeCascade(ctx, proto, nodes, state, allowAdminOnly, now)
		view := comp.AvailabilityJSON()
		if s.Cfg.Diagnostics.HealthMatrixCutover {
			shared.PresentationCascade(view)
		}
		entry["cascade"] = view
	}
	return entry
}

func (s *Service) handleAgentAvailability(w http.ResponseWriter, r *http.Request) {
	ag, ok := s.requireAgentToken(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	now := s.Now()
	nodes, err := s.DB().ListNodesWithCapabilities(ctx)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	nodes = s.PresentationNodes(ctx, nodes)
	accessible, err := shared.LoadAccessibleNodeIDs(ctx, s.DB(), ag.User)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	nodes = shared.FilterNodesForUser(ag.User, nodes, accessible)
	allowAdminOnly := ag.User.Role == "admin"
	protocols := []map[string]any{}
	for _, proto := range protocolcatalog.CredentialProtocolIDs() {
		protocols = append(protocols, s.agentAvailabilityEntry(ctx, proto, nodes, allowAdminOnly, now))
	}
	s.auditAgent(r, ag, "mcp_agent.call", "agent_api", "availability", "", "success", nil)
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{
		"generated_at": shared.FmtTS(now),
		"role":         ag.User.Role,
		"protocols":    protocols,
	})
}

func (s *Service) handleAgentGetOperation(w http.ResponseWriter, r *http.Request) {
	ag, ok := s.requireAgentToken(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	op, err := s.DB().GetOperation(ctx, r.PathValue("operation_id"))
	if err != nil || op.ActorID == nil || *op.ActorID != ag.User.ID {
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
			return
		}
		s.auditAgent(r, ag, "mcp_agent.call", "agent_api", "operation.get", "", "denied", shared.AuditMeta{"reason": "not_found"})
		httpapi.WriteError(w, r, httpapi.ErrNotFound("OPERATION_NOT_FOUND"))
		return
	}
	s.auditAgent(r, ag, "mcp_agent.call", "agent_api", "operation.get", op.ID, "success", nil)
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, shared.OperationJSON(op))
}

func (s *Service) handleAgentCreateProfileAction(w http.ResponseWriter, r *http.Request) {
	ag, ok := s.requireAgentToken(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	var req struct {
		Protocol  string `json:"protocol"`
		Route     string `json:"route"`
		Label     string `json:"label"`
		NodeID    string `json:"node_id"`
		RequestID string `json:"request_id"`
	}
	if _, e := httpapi.DecodeJSONBody(r, &req, false); e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	req.Label = strings.TrimSpace(req.Label)
	if !shared.ValidProtocols[req.Protocol] || !shared.ValidRoutes[req.Route] {
		httpapi.WriteError(w, r, httpapi.BadRequest("protocol must be "+protocolcatalog.CredentialProtocolPipeList()+" and route "+protocolcatalog.RoutePipeList()))
		return
	}
	if !protocolcatalog.SupportsRoute(req.Protocol, req.Route) {
		httpapi.WriteError(w, r, httpapi.BadRequest("route is not supported for protocol"))
		return
	}
	if len(req.Label) > 64 {
		httpapi.WriteError(w, r, httpapi.BadRequest("label too long"))
		return
	}
	for _, ch := range req.Label {
		if ch < 0x20 || ch == 0x7f {
			httpapi.WriteError(w, r, httpapi.BadRequest("label contains control characters"))
			return
		}
	}
	if req.NodeID != "" && !validNodeIDValue(req.NodeID) {
		httpapi.WriteError(w, r, httpapi.BadRequest("invalid node_id"))
		return
	}
	if req.RequestID != "" && !ValidMCPRequestID(req.RequestID) {
		httpapi.WriteError(w, r, httpapi.BadRequest("invalid request_id"))
		return
	}
	now := s.Now()
	if req.NodeID != "" {
		node, err := s.DB().GetNode(ctx, req.NodeID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				httpapi.WriteError(w, r, httpapi.ErrNotFound("NODE_NOT_FOUND"))
				return
			}
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
			return
		}
		if node.AdminOnly && ag.User.Role != "admin" {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "ADMIN_ONLY", "Node is available to administrators only"))
			return
		}
		accessible, ae := shared.LoadAccessibleNodeIDs(ctx, s.DB(), ag.User)
		if ae != nil {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
			return
		}
		if !shared.NodeVisibleToUser(ag.User, node, accessible) {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "NODE_ACCESS_DENIED", "Node is not available to this user"))
			return
		}
	}
	params := mcpCreateProfileParams{Protocol: req.Protocol, Route: req.Route, Label: req.Label, NodeID: req.NodeID}
	paramsJSON, _ := json.Marshal(params)
	digest := sha256.Sum256(paramsJSON)
	digestHex := hex.EncodeToString(digest[:])

	if req.RequestID != "" {
		if existing, err := s.DB().GetMCPActionByClientRequestID(ctx, ag.User.ID, req.RequestID); err == nil {
			if existing.ParamsDigest != digestHex || existing.Tool != "prepare_create_profile" {
				httpapi.WriteError(w, r, httpapi.ErrF(http.StatusConflict, "MCP_ACTION_CONFLICT", "request_id was already used with different parameters"))
				return
			}
			if existing.Status == "pending" && !existing.ExpiresAt.After(now) {
				_, _ = s.DB().ResolveMCPAction(ctx, existing.ID, "pending", "expired", "system", now, "", "", "", "")
				existing.Status = "expired"
				existing.DecidedAt = shared.Ptr(now)
			}
			s.auditAgent(r, ag, "mcp_agent.call", "agent_api", "action.create_profile", existing.ID, "success", shared.AuditMeta{"idempotent": true})
			s.auditAgent(r, ag, "mcp_action.prepare", "mcp_action", existing.ID, "", "success", shared.AuditMeta{"idempotent": true})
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
	routeText := "прямой маршрут"
	if req.Route == "cascade" {
		routeText = "каскад"
	}
	protoText := protocolcatalog.DisplayName(req.Protocol)
	labelText := req.Label
	if labelText == "" {
		labelText = "Профиль"
	}
	summary := fmt.Sprintf("Создать профиль «%s» · %s · %s", labelText, protoText, routeText)
	if req.NodeID != "" {
		if node, err := s.DB().GetNode(ctx, req.NodeID); err == nil {
			summary += " · " + node.DisplayName
		}
	}
	action := &store.MCPAction{
		ID:              shared.NewID(),
		UserID:          ag.User.ID,
		TokenID:         ag.Token.ID,
		Tool:            "prepare_create_profile",
		ClientRequestID: req.RequestID,
		ParamsJSON:      string(paramsJSON),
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
	s.auditAgent(r, ag, "mcp_agent.call", "agent_api", "action.create_profile", action.ID, "success", nil)
	s.auditAgent(r, ag, "mcp_action.prepare", "mcp_action", action.ID, "", "success", shared.AuditMeta{
		"protocol": req.Protocol, "route": req.Route, "summary": summary,
	})
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusCreated, s.ActionJSON(action))
}

func (s *Service) handleAgentGetAction(w http.ResponseWriter, r *http.Request) {
	ag, ok := s.requireAgentToken(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	id := r.PathValue("action_id")
	act, err := s.DB().GetMCPAction(ctx, id)
	if err != nil || act.UserID != ag.User.ID {
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
			return
		}
		s.auditAgent(r, ag, "mcp_agent.call", "agent_api", "action.get", "", "denied", shared.AuditMeta{"reason": "not_found"})
		httpapi.WriteError(w, r, httpapi.ErrNotFound("MCP_ACTION_NOT_FOUND"))
		return
	}
	now := s.Now()
	if act.Status == "pending" && !act.ExpiresAt.After(now) {
		act.Status = "expired"
		act.DecidedAt = shared.Ptr(now)
		act.DecidedBy = "system"
	}
	s.auditAgent(r, ag, "mcp_agent.call", "agent_api", "action.get", act.ID, "success", nil)
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, s.ActionJSON(act))
}
