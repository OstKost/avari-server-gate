package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"avari-control-plane/internal/cpsec"
	"avari-control-plane/internal/store"
)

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

func (a *App) mcpEnabled() bool { return a.Cfg.MCP.Enabled }

func (a *App) requireMCPEnabled(w http.ResponseWriter, r *http.Request) bool {
	if !a.mcpEnabled() {
		a.writeError(w, r, errNotFound("NOT_FOUND"))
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

func validMCPRequestID(v string) bool {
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
		"created_at":   fmtTS(t.CreatedAt),
		"expires_at":   fmtTS(t.ExpiresAt),
		"revoked_at":   fmtTSP(t.RevokedAt),
		"last_used_at": fmtTSP(t.LastUsedAt),
		"active":       active,
	}
}

func mcpActionJSON(x *store.MCPAction) map[string]any {
	m := map[string]any{
		"action_id":  x.ID,
		"tool":       x.Tool,
		"status":     x.Status,
		"summary":    x.Summary,
		"created_at": fmtTS(x.CreatedAt),
		"expires_at": fmtTS(x.ExpiresAt),
		"decided_at": fmtTSP(x.DecidedAt),
	}
	if x.ResultProfileID != "" {
		m["profile_id"] = x.ResultProfileID
	}
	if x.ResultOperationID != "" {
		m["operation_id"] = x.ResultOperationID
	}
	if x.ErrorCode != "" {
		m["error"] = map[string]any{"code": x.ErrorCode, "message": x.ErrorMessage}
	}
	return m
}

// --- Web cabinet: MCP tokens ---

func (a *App) handleListMCPTokens(w http.ResponseWriter, r *http.Request) {
	if !a.requireMCPEnabled(w, r) {
		return
	}
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireActive(w, r, ac) {
		return
	}
	items, err := a.Store.ListMCPTokens(r.Context(), ac.User.ID)
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	now := a.now()
	out := make([]map[string]any, 0, len(items))
	for i := range items {
		out = append(out, mcpTokenJSON(&items[i], now))
	}
	setNoStore(w)
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (a *App) handleCreateMCPToken(w http.ResponseWriter, r *http.Request) {
	if !a.requireMCPEnabled(w, r) {
		return
	}
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireActive(w, r, ac) {
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if _, e := decodeJSONBody(r, &req, false); e != nil {
		a.writeError(w, r, e)
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if !validMCPTokenName(req.Name) {
		a.writeError(w, r, badRequest("name must be 1..64 characters without control characters"))
		return
	}
	raw, err := cpsec.RandomToken(32)
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	raw = "avm_" + raw
	now := a.now()
	tok := &store.MCPToken{
		ID:        newID(),
		UserID:    ac.User.ID,
		Name:      req.Name,
		TokenHash: cpsec.HashToken("mcp_token", raw),
		CreatedAt: now,
		ExpiresAt: now.Add(time.Duration(a.Cfg.MCP.TokenTTLDays) * 24 * time.Hour),
	}
	if err := a.Store.CreateMCPToken(r.Context(), tok); err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	a.audit(r.Context(), r, ac, "mcp_token.issue", "mcp_token", tok.ID, "", "success", auditMeta{"name": tok.Name})
	setNoStore(w)
	writeJSON(w, http.StatusCreated, map[string]any{
		"id":         tok.ID,
		"name":       tok.Name,
		"token":      raw,
		"created_at": fmtTS(tok.CreatedAt),
		"expires_at": fmtTS(tok.ExpiresAt),
	})
}

func (a *App) handleRevokeMCPToken(w http.ResponseWriter, r *http.Request) {
	if !a.requireMCPEnabled(w, r) {
		return
	}
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireActive(w, r, ac) {
		return
	}
	id := r.PathValue("token_id")
	found, err := a.Store.RevokeMCPToken(r.Context(), ac.User.ID, id, a.now())
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if !found {
		a.writeError(w, r, errNotFound("MCP_TOKEN_NOT_FOUND"))
		return
	}
	a.audit(r.Context(), r, ac, "mcp_token.revoke", "mcp_token", id, "", "success", auditMeta{})
	w.WriteHeader(http.StatusNoContent)
}

// --- Web cabinet: pending actions ---

func (a *App) handleListMCPActions(w http.ResponseWriter, r *http.Request) {
	if !a.requireMCPEnabled(w, r) {
		return
	}
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireActive(w, r, ac) {
		return
	}
	ctx := r.Context()
	now := a.now()
	_ = a.Store.ExpireOverdueMCPActions(ctx, ac.User.ID, now)
	status := r.URL.Query().Get("status")
	if status != "" && status != "pending" && status != "accepted" && status != "failed" && status != "rejected" && status != "expired" {
		a.writeError(w, r, badRequest("status must be pending|accepted|failed|rejected|expired"))
		return
	}
	items, err := a.Store.ListMCPActions(ctx, ac.User.ID, status, parseLimit(r.URL.Query().Get("limit"), 20))
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	out := make([]map[string]any, 0, len(items))
	for i := range items {
		out = append(out, mcpActionJSON(&items[i]))
	}
	setNoStore(w)
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (a *App) loadOwnMCPAction(w http.ResponseWriter, r *http.Request, ac *authContext, id string) (*store.MCPAction, bool) {
	act, err := a.Store.GetMCPAction(r.Context(), id)
	if err != nil || act.UserID != ac.User.ID {
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
			return nil, false
		}
		a.writeError(w, r, errNotFound("MCP_ACTION_NOT_FOUND"))
		return nil, false
	}
	if act.Status == "pending" && !act.ExpiresAt.After(a.now()) {
		_, _ = a.Store.ResolveMCPAction(r.Context(), act.ID, "pending", "expired", "system", a.now(), "", "", "", "")
		act.Status = "expired"
		act.DecidedAt = ptr(a.now())
		act.DecidedBy = "system"
	}
	return act, true
}

func (a *App) handleApproveMCPAction(w http.ResponseWriter, r *http.Request) {
	if !a.requireMCPEnabled(w, r) {
		return
	}
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireActive(w, r, ac) {
		return
	}
	ctx := r.Context()
	act, ok := a.loadOwnMCPAction(w, r, ac, r.PathValue("action_id"))
	if !ok {
		return
	}
	switch act.Status {
	case "accepted":
		setNoStore(w)
		writeJSON(w, http.StatusOK, mcpActionJSON(act))
		return
	case "expired":
		a.writeError(w, r, errf(http.StatusGone, "MCP_ACTION_EXPIRED", "Action expired"))
		return
	case "rejected", "failed":
		a.writeError(w, r, errf(http.StatusConflict, "MCP_ACTION_CONFLICT", "Action is already closed"))
		return
	case "pending":
	default:
		a.writeError(w, r, errf(http.StatusConflict, "MCP_ACTION_CONFLICT", "Action state conflict"))
		return
	}
	// Токен должен быть всё ещё активен: отзыв после prepare отменяет заявку.
	tok, err := a.Store.GetMCPTokenByID(ctx, ac.User.ID, act.TokenID)
	if err != nil || tok.RevokedAt != nil || !tok.ExpiresAt.After(a.now()) {
		_, _ = a.Store.ResolveMCPAction(ctx, act.ID, "pending", "expired", "system", a.now(), "", "", "", "")
		a.writeError(w, r, errf(http.StatusGone, "MCP_ACTION_EXPIRED", "MCP token is no longer active"))
		return
	}
	var params mcpCreateProfileParams
	if err := json.Unmarshal([]byte(act.ParamsJSON), &params); err != nil {
		_, _ = a.Store.ResolveMCPAction(ctx, act.ID, "pending", "failed", ac.User.ID, a.now(), "", "", "INTERNAL_ERROR", "Invalid stored action parameters")
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Invalid stored action parameters"))
		return
	}
	input := createProfileInput{Protocol: params.Protocol, Route: params.Route, NodeID: params.NodeID, Label: params.Label}
	now := a.now()
	var profile *store.Profile
	var op *store.Operation
	var domainErr *apiError
	err = a.Store.WithTx(ctx, func(tx store.Store) error {
		cur, e := tx.GetMCPAction(ctx, act.ID)
		if e != nil {
			return e
		}
		if cur.Status != "pending" {
			return errf(http.StatusConflict, "MCP_ACTION_CONFLICT", "Action state changed")
		}
		txTok, e := tx.GetMCPTokenByID(ctx, ac.User.ID, cur.TokenID)
		if e != nil || txTok.RevokedAt != nil || !txTok.ExpiresAt.After(now) {
			return errf(http.StatusGone, "MCP_ACTION_EXPIRED", "MCP token is no longer active")
		}
		p, o, ae := a.createProfileTx(ctx, tx, ac.User, input, "mcp-action:"+cur.ID, now)
		if ae != nil {
			domainErr = ae
			return ae
		}
		ok, e := tx.ResolveMCPAction(ctx, cur.ID, "pending", "accepted", ac.User.ID, now, p.ID, o.ID, "", "")
		if e != nil {
			return e
		}
		if !ok {
			return errf(http.StatusConflict, "MCP_ACTION_CONFLICT", "Action state changed")
		}
		profile, op = p, o
		return nil
	})
	if err != nil {
		var ae *apiError
		if errors.As(err, &ae) {
			if domainErr != nil {
				_, _ = a.Store.ResolveMCPAction(ctx, act.ID, "pending", "failed", ac.User.ID, now, "", "", ae.Code, ae.Message)
				a.audit(ctx, r, ac, "mcp_action.approve", "mcp_action", act.ID, "", "failure", auditMeta{"error_code": ae.Code})
			} else if ae.Code == "MCP_ACTION_EXPIRED" {
				_, _ = a.Store.ResolveMCPAction(ctx, act.ID, "pending", "expired", "system", now, "", "", "", "")
			}
			a.writeError(w, r, ae)
			return
		}
		if errors.Is(err, store.ErrConflict) {
			a.writeError(w, r, errf(http.StatusConflict, "MCP_ACTION_CONFLICT", "Action state conflict"))
			return
		}
		a.Log.Error("mcp action approve failed", "error", err.Error(), "request_id", requestIDFrom(ctx))
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	a.audit(ctx, r, ac, "mcp_action.approve", "mcp_action", act.ID, op.ID, "success", auditMeta{
		"profile_id": profile.ID, "protocol": profile.Protocol, "route": profile.Route,
	})
	a.audit(ctx, r, ac, "profile.create", "profile", profile.ID, op.ID, "success", auditMeta{
		"protocol": profile.Protocol, "route": profile.Route, "node_id": profile.NodeID, "source": "mcp",
	})
	updated, err := a.Store.GetMCPAction(ctx, act.ID)
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	setNoStore(w)
	writeJSON(w, http.StatusOK, mcpActionJSON(updated))
}

func (a *App) handleRejectMCPAction(w http.ResponseWriter, r *http.Request) {
	if !a.requireMCPEnabled(w, r) {
		return
	}
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireActive(w, r, ac) {
		return
	}
	ctx := r.Context()
	act, ok := a.loadOwnMCPAction(w, r, ac, r.PathValue("action_id"))
	if !ok {
		return
	}
	if act.Status == "rejected" {
		setNoStore(w)
		writeJSON(w, http.StatusOK, mcpActionJSON(act))
		return
	}
	if act.Status == "expired" {
		a.writeError(w, r, errf(http.StatusGone, "MCP_ACTION_EXPIRED", "Action expired"))
		return
	}
	if act.Status != "pending" {
		a.writeError(w, r, errf(http.StatusConflict, "MCP_ACTION_CONFLICT", "Action is already closed"))
		return
	}
	now := a.now()
	okUpdate, err := a.Store.ResolveMCPAction(ctx, act.ID, "pending", "rejected", ac.User.ID, now, "", "", "", "")
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if !okUpdate {
		cur, e := a.Store.GetMCPAction(ctx, act.ID)
		if e == nil && cur.Status == "rejected" {
			setNoStore(w)
			writeJSON(w, http.StatusOK, mcpActionJSON(cur))
			return
		}
		a.writeError(w, r, errf(http.StatusConflict, "MCP_ACTION_CONFLICT", "Action state changed"))
		return
	}
	a.audit(ctx, r, ac, "mcp_action.reject", "mcp_action", act.ID, "", "success", auditMeta{})
	updated, err := a.Store.GetMCPAction(ctx, act.ID)
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	setNoStore(w)
	writeJSON(w, http.StatusOK, mcpActionJSON(updated))
}

// --- Agent API (/agent/v1, loopback only, bearer avm_...) ---

func (a *App) requireAgentToken(w http.ResponseWriter, r *http.Request) (*mcpActionContext, bool) {
	if !a.mcpEnabled() {
		a.writeError(w, r, errNotFound("NOT_FOUND"))
		return nil, false
	}
	hdr := r.Header.Get("Authorization")
	if !strings.HasPrefix(hdr, "Bearer ") {
		a.writeError(w, r, errf(http.StatusUnauthorized, "UNAUTHENTICATED", "Authentication required"))
		return nil, false
	}
	raw := strings.TrimSpace(strings.TrimPrefix(hdr, "Bearer "))
	if !strings.HasPrefix(raw, "avm_") || len(raw) < 20 || len(raw) > 256 {
		a.writeError(w, r, errf(http.StatusUnauthorized, "UNAUTHENTICATED", "Invalid or expired MCP token"))
		return nil, false
	}
	ctx := r.Context()
	tok, err := a.Store.GetMCPTokenByHash(ctx, cpsec.HashToken("mcp_token", raw))
	if err != nil {
		a.writeError(w, r, errf(http.StatusUnauthorized, "UNAUTHENTICATED", "Invalid or expired MCP token"))
		return nil, false
	}
	now := a.now()
	if tok.RevokedAt != nil || !tok.ExpiresAt.After(now) {
		a.writeError(w, r, errf(http.StatusUnauthorized, "UNAUTHENTICATED", "Invalid or expired MCP token"))
		return nil, false
	}
	user, err := a.Store.GetUserByID(ctx, tok.UserID)
	if err != nil || user.Status != "active" {
		a.writeError(w, r, errf(http.StatusUnauthorized, "UNAUTHENTICATED", "Invalid or expired MCP token"))
		return nil, false
	}
	if ok, retry := a.allowRate("mcp:token:"+tok.ID, a.Cfg.MCP.RatePerMinute, time.Minute); !ok {
		a.writeError(w, r, rateError(retry))
		return nil, false
	}
	_ = a.Store.TouchMCPToken(ctx, tok.ID, now)
	return &mcpActionContext{User: user, Token: tok}, true
}

func (a *App) auditAgent(r *http.Request, ag *mcpActionContext, action, targetType, targetID, opID, result string, meta auditMeta) {
	ac := &authContext{User: ag.User}
	if meta == nil {
		meta = auditMeta{}
	}
	meta["token_id"] = ag.Token.ID
	a.audit(r.Context(), r, ac, action, targetType, targetID, opID, result, meta)
}

func (a *App) handleAgentMe(w http.ResponseWriter, r *http.Request) {
	ag, ok := a.requireAgentToken(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	a.auditAgent(r, ag, "mcp_agent.call", "agent_api", "me", "", "success", nil)
	setNoStore(w)
	writeJSON(w, http.StatusOK, map[string]any{
		"user_id": ag.User.ID,
		"login":   ag.User.Login,
		"role":    ag.User.Role,
		"status":  ag.User.Status,
		"quotas":  a.quotaFor(ctx, ag.User),
		"token": map[string]any{
			"id":         ag.Token.ID,
			"name":       ag.Token.Name,
			"created_at": fmtTS(ag.Token.CreatedAt),
			"expires_at": fmtTS(ag.Token.ExpiresAt),
		},
	})
}

func (a *App) handleAgentListProfiles(w http.ResponseWriter, r *http.Request) {
	ag, ok := a.requireAgentToken(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	items, next, err := a.Store.ListProfiles(ctx, store.ProfileFilter{UserID: ag.User.ID, Limit: 100})
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	out := make([]map[string]any, 0, len(items))
	for i := range items {
		out = append(out, a.profileJSON(ctx, &items[i]))
	}
	a.auditAgent(r, ag, "mcp_agent.call", "agent_api", "profiles.list", "", "success", nil)
	setNoStore(w)
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "next_cursor": nilIfEmpty(next)})
}

func (a *App) handleAgentAvailability(w http.ResponseWriter, r *http.Request) {
	ag, ok := a.requireAgentToken(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	now := a.now()
	nodes, err := a.Store.ListNodesWithCapabilities(ctx)
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	allowAdminOnly := ag.User.Role == "admin"
	protocols := []map[string]any{}
	for _, proto := range []string{"mieru", "hy2", "awg"} {
		state, _ := a.Store.GetCascadeState(ctx, proto)
		comp := a.computeCascade(ctx, proto, nodes, state, allowAdminOnly, now)
		protocols = append(protocols, map[string]any{
			"protocol": proto,
			"direct":   a.directAvailability(proto, nodes, allowAdminOnly),
			"cascade":  comp.availabilityJSON(),
		})
	}
	a.auditAgent(r, ag, "mcp_agent.call", "agent_api", "availability", "", "success", nil)
	setNoStore(w)
	writeJSON(w, http.StatusOK, map[string]any{
		"generated_at": fmtTS(now),
		"role":         ag.User.Role,
		"protocols":    protocols,
	})
}

func (a *App) handleAgentGetOperation(w http.ResponseWriter, r *http.Request) {
	ag, ok := a.requireAgentToken(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	op, err := a.Store.GetOperation(ctx, r.PathValue("operation_id"))
	if err != nil || op.ActorID == nil || *op.ActorID != ag.User.ID {
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
			return
		}
		a.auditAgent(r, ag, "mcp_agent.call", "agent_api", "operation.get", "", "denied", auditMeta{"reason": "not_found"})
		a.writeError(w, r, errNotFound("OPERATION_NOT_FOUND"))
		return
	}
	a.auditAgent(r, ag, "mcp_agent.call", "agent_api", "operation.get", op.ID, "success", nil)
	setNoStore(w)
	writeJSON(w, http.StatusOK, operationJSON(op))
}

func (a *App) handleAgentCreateProfileAction(w http.ResponseWriter, r *http.Request) {
	ag, ok := a.requireAgentToken(w, r)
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
	if _, e := decodeJSONBody(r, &req, false); e != nil {
		a.writeError(w, r, e)
		return
	}
	req.Label = strings.TrimSpace(req.Label)
	if !validProtocols[req.Protocol] || !validRoutes[req.Route] {
		a.writeError(w, r, badRequest("protocol must be mieru|hy2|awg and route direct|cascade"))
		return
	}
	if len(req.Label) > 64 {
		a.writeError(w, r, badRequest("label too long"))
		return
	}
	for _, ch := range req.Label {
		if ch < 0x20 || ch == 0x7f {
			a.writeError(w, r, badRequest("label contains control characters"))
			return
		}
	}
	if req.NodeID != "" && !validNodeIDValue(req.NodeID) {
		a.writeError(w, r, badRequest("invalid node_id"))
		return
	}
	if req.RequestID != "" && !validMCPRequestID(req.RequestID) {
		a.writeError(w, r, badRequest("invalid request_id"))
		return
	}
	now := a.now()
	if req.NodeID != "" {
		node, err := a.Store.GetNode(ctx, req.NodeID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				a.writeError(w, r, errNotFound("NODE_NOT_FOUND"))
				return
			}
			a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
			return
		}
		if node.AdminOnly && ag.User.Role != "admin" {
			a.writeError(w, r, errf(http.StatusForbidden, "ADMIN_ONLY", "Node is available to administrators only"))
			return
		}
	}
	params := mcpCreateProfileParams{Protocol: req.Protocol, Route: req.Route, Label: req.Label, NodeID: req.NodeID}
	paramsJSON, _ := json.Marshal(params)
	digest := sha256.Sum256(paramsJSON)
	digestHex := hex.EncodeToString(digest[:])

	if req.RequestID != "" {
		if existing, err := a.Store.GetMCPActionByClientRequestID(ctx, ag.User.ID, req.RequestID); err == nil {
			if existing.ParamsDigest != digestHex || existing.Tool != "prepare_create_profile" {
				a.writeError(w, r, errf(http.StatusConflict, "MCP_ACTION_CONFLICT", "request_id was already used with different parameters"))
				return
			}
			if existing.Status == "pending" && !existing.ExpiresAt.After(now) {
				_, _ = a.Store.ResolveMCPAction(ctx, existing.ID, "pending", "expired", "system", now, "", "", "", "")
				existing.Status = "expired"
				existing.DecidedAt = ptr(now)
			}
			a.auditAgent(r, ag, "mcp_agent.call", "agent_api", "action.create_profile", existing.ID, "success", auditMeta{"idempotent": true})
			a.auditAgent(r, ag, "mcp_action.prepare", "mcp_action", existing.ID, "", "success", auditMeta{"idempotent": true})
			setNoStore(w)
			writeJSON(w, http.StatusOK, mcpActionJSON(existing))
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
	routeText := "прямой маршрут"
	if req.Route == "cascade" {
		routeText = "каскад"
	}
	protoText := map[string]string{"mieru": "Mieru", "hy2": "Hysteria 2", "awg": "AmneziaWG"}[req.Protocol]
	labelText := req.Label
	if labelText == "" {
		labelText = "Профиль"
	}
	summary := fmt.Sprintf("Создать профиль «%s» · %s · %s", labelText, protoText, routeText)
	if req.NodeID != "" {
		if node, err := a.Store.GetNode(ctx, req.NodeID); err == nil {
			summary += " · " + node.DisplayName
		}
	}
	action := &store.MCPAction{
		ID:              newID(),
		UserID:          ag.User.ID,
		TokenID:         ag.Token.ID,
		Tool:            "prepare_create_profile",
		ClientRequestID: req.RequestID,
		ParamsJSON:      string(paramsJSON),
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
	a.auditAgent(r, ag, "mcp_agent.call", "agent_api", "action.create_profile", action.ID, "success", nil)
	a.auditAgent(r, ag, "mcp_action.prepare", "mcp_action", action.ID, "", "success", auditMeta{
		"protocol": req.Protocol, "route": req.Route, "summary": summary,
	})
	setNoStore(w)
	writeJSON(w, http.StatusCreated, mcpActionJSON(action))
}

func (a *App) handleAgentGetAction(w http.ResponseWriter, r *http.Request) {
	ag, ok := a.requireAgentToken(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	id := r.PathValue("action_id")
	act, err := a.Store.GetMCPAction(ctx, id)
	if err != nil || act.UserID != ag.User.ID {
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
			return
		}
		a.auditAgent(r, ag, "mcp_agent.call", "agent_api", "action.get", "", "denied", auditMeta{"reason": "not_found"})
		a.writeError(w, r, errNotFound("MCP_ACTION_NOT_FOUND"))
		return
	}
	now := a.now()
	if act.Status == "pending" && !act.ExpiresAt.After(now) {
		_, _ = a.Store.ResolveMCPAction(ctx, act.ID, "pending", "expired", "system", now, "", "", "", "")
		act.Status = "expired"
		act.DecidedAt = ptr(now)
	}
	a.auditAgent(r, ag, "mcp_agent.call", "agent_api", "action.get", act.ID, "success", nil)
	setNoStore(w)
	writeJSON(w, http.StatusOK, mcpActionJSON(act))
}
