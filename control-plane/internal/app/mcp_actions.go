package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/skip2/go-qrcode"

	"avari-control-plane/internal/gate"
	"avari-control-plane/internal/store"
)

type mcpProfileActionParams struct {
	ProfileID string `json:"profile_id"`
	Reason    string `json:"reason"`
}

type mcpExportActionParams struct {
	ProfileID string `json:"profile_id"`
}

type mcpActionResult struct {
	Action   *store.MCPAction
	Artifact *MCPExportArtifact
}

func validProfileIDValue(v string) bool {
	return len(v) > 0 && len(v) <= 128 && validMCPRequestID(v)
}

// mcpActionJSON добавляет безопасные метаданные экспортного артефакта (без
// содержимого конфигурации и QR) для accepted-заявки prepare_export_profile.
func (a *App) mcpActionJSON(x *store.MCPAction) map[string]any {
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
	if x.Tool == "prepare_export_profile" && x.Status == "accepted" && a.MCPExports != nil {
		if meta, ok := a.MCPExports.GetMeta(x.UserID, x.ID, a.now()); ok {
			m["export"] = map[string]any{
				"artifact_id":  meta.ID,
				"filename":     meta.Filename,
				"content_type": meta.ContentType,
				"size":         meta.Size,
				"sha256":       meta.SHA256,
				"qr_available": meta.QRAvailable,
				"expires_at":   fmtTS(meta.ExpiresAt),
			}
		}
	}
	return m
}

// profileMutationTx — общая транзакционная часть ротации/отзыва профиля для
// обычного API и подтверждения MCP-заявки.
func (a *App) profileMutationTx(ctx context.Context, tx store.Store, user *store.User, profileID, opType, pendingStatus, reason, idemKey, cascadeMode string, expectedRevision int64, now time.Time) (*store.Profile, *store.Operation, *apiError) {
	p, err := tx.GetProfile(ctx, profileID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil, errNotFound("PROFILE_NOT_FOUND")
		}
		return nil, nil, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
	}
	if p.UserID != user.ID {
		return nil, nil, errf(http.StatusForbidden, "FORBIDDEN", "Profile belongs to another user")
	}
	if expectedRevision > 0 && p.Revision != expectedRevision {
		return nil, nil, errf(http.StatusConflict, "REVISION_CONFLICT", "Profile revision conflict")
	}
	if cascadeMode != "" {
		if opType != "rotate_profile" {
			return nil, nil, badRequest("cascade_mode is only supported for profile rotation")
		}
		if ae := validateRotateCascadeMode(p.Protocol, p.Route, cascadeMode); ae != nil {
			return nil, nil, ae
		}
		if cascadeMode == cascadeModeFull && !a.nodeSupportsAWGCascadeModes(p.NodeID, now) {
			return nil, nil, errf(http.StatusConflict, "CASCADE_UNAVAILABLE", "AWG cascade full mode is not available on selected node")
		}
	}
	switch p.Status {
	case "revoked":
		return nil, nil, errf(http.StatusConflict, "CREDENTIAL_CONFLICT", "Profile is revoked")
	case "provisioning", "rotation_pending", "revocation_pending":
		return nil, nil, errf(http.StatusConflict, "OPERATION_PENDING", "Another operation is in progress")
	case "failed":
		return nil, nil, errf(http.StatusConflict, "CREDENTIAL_CONFLICT", "Profile is failed")
	}
	pending, err := tx.HasPendingOperation(ctx, p.ID)
	if err != nil {
		return nil, nil, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
	}
	if pending {
		return nil, nil, errf(http.StatusConflict, "OPERATION_PENDING", "Another operation is in progress")
	}
	cred, err := tx.GetCredentialByProfileID(ctx, p.ID)
	if err != nil {
		return nil, nil, errf(http.StatusConflict, "CREDENTIAL_CONFLICT", "Credential reference is missing")
	}
	opID := newID()
	payloadMap := map[string]any{
		"expected_revision": p.Revision,
		"reason":            reason,
		"protocol":          p.Protocol,
		"route":             p.Route,
		"node_id":           p.NodeID,
		"gate_revision":     cred.GateRevision,
	}
	if cascadeMode != "" {
		payloadMap["cascade_mode"] = cascadeMode
	}
	payload, _ := json.Marshal(payloadMap)
	actor := user.ID
	op := &store.Operation{
		ID: opID, IdempotencyKey: idemKey, ActorID: &actor, Type: opType,
		ProfileID: &p.ID, CredentialID: &p.CredentialID, NodeID: &p.NodeID, Protocol: &p.Protocol,
		PayloadJSON: string(payload), State: "pending", CreatedAt: now, UpdatedAt: now,
	}
	oldRev := p.Revision
	p.Status = pendingStatus
	p.Revision++
	p.UpdatedAt = now
	if err := tx.UpdateProfile(ctx, p, oldRev); err != nil {
		if errors.Is(err, store.ErrRevisionConflict) {
			return nil, nil, errf(http.StatusConflict, "REVISION_CONFLICT", "Profile revision conflict")
		}
		return nil, nil, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
	}
	if err := tx.CreateOperation(ctx, op); err != nil {
		return nil, nil, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
	}
	return p, op, nil
}

func exportExtension(format string) string {
	switch format {
	case "awg_conf":
		return ".conf"
	case "mieru_json":
		return ".json"
	case "hysteria2_yaml":
		return ".yaml"
	case "hysteria2_uri":
		return ".uri"
	default:
		return ".txt"
	}
}

// buildProfileExportArtifact проверяет владение/активность профиля, получает
// секрет у Gate по требованию и формирует одноразовый артефакт с QR.
func (a *App) buildProfileExportArtifact(ctx context.Context, user *store.User, profileID, actionID string, now time.Time) (*MCPExportArtifact, *apiError) {
	p, err := a.Store.GetProfile(ctx, profileID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, errNotFound("PROFILE_NOT_FOUND")
		}
		return nil, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
	}
	if p.UserID != user.ID {
		return nil, errf(http.StatusForbidden, "FORBIDDEN", "Profile belongs to another user")
	}
	switch p.Status {
	case "provisioning", "rotation_pending", "revocation_pending":
		return nil, errf(http.StatusConflict, "OPERATION_PENDING", "Profile operation is in progress")
	case "revoked", "failed":
		return nil, errf(http.StatusConflict, "SECRET_UNAVAILABLE", "Secret is not available")
	case "unavailable":
		return nil, errf(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "Node is unavailable")
	}
	node, err := a.Store.GetNode(ctx, p.NodeID)
	if err != nil {
		return nil, errf(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "Node is unavailable")
	}
	if node.Health != "healthy" {
		return nil, errf(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "Node is unavailable")
	}
	ep, err := a.Endpoint(ctx, node)
	if err != nil {
		return nil, errf(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "Node is unavailable")
	}
	sec, gerr := a.Gate.GetSecret(ctx, ep, p.CredentialID, "")
	if gerr != nil {
		a.handleGateFailure(ctx, node, gerr, "profile.secret")
		var ae *gate.APIError
		if errors.As(gerr, &ae) {
			switch ae.StatusCode {
			case http.StatusBadRequest:
				return nil, errf(http.StatusConflict, "SECRET_UNAVAILABLE", "Secret format is not supported")
			case http.StatusNotFound:
				return nil, errf(http.StatusServiceUnavailable, "SECRET_UNAVAILABLE", "Secret is unavailable")
			case http.StatusConflict:
				msg := "Secret is unavailable"
				if ae.Code == "NODE_DOMAIN_UNAVAILABLE" {
					msg = ae.Message
					if msg == "" {
						msg = "Node domain is not configured for client profiles"
					}
				}
				return nil, errf(http.StatusConflict, "SECRET_UNAVAILABLE", msg)
			default:
				return nil, errf(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "Gate is unavailable")
			}
		}
		return nil, errf(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "Node is unavailable")
	}
	if sec == nil || strings.TrimSpace(sec.Payload) == "" {
		return nil, errf(http.StatusServiceUnavailable, "SECRET_UNAVAILABLE", "Secret is unavailable")
	}
	if len(sec.Payload) > 64<<10 {
		return nil, errf(http.StatusConflict, "SECRET_UNAVAILABLE", "Secret is too large for export")
	}
	var qrPNG []byte
	if png, qerr := qrcode.Encode(sec.Payload, qrcode.Low, 256); qerr == nil && len(png) <= 64<<10 {
		qrPNG = png
	}
	cfg := []byte(sec.Payload)
	fileBase := p.TechnicalName
	if fileBase == "" {
		fileBase = fallbackTechnicalName(node.DisplayName, p.Protocol, p.Route, p.Label)
	}
	return &MCPExportArtifact{
		ID:          actionID,
		ActorID:     user.ID,
		ProfileID:   p.ID,
		Filename:    fmt.Sprintf("%s%s", fileBase, exportExtension(sec.Format)),
		ContentType: sec.ContentType,
		Format:      sec.Format,
		Config:      cfg,
		QRPNG:       qrPNG,
		QRAvailable: len(qrPNG) > 0,
	}, nil
}

func (a *App) resolveMCPActionFailure(ctx context.Context, actionID, decidedBy string, now time.Time, ae *apiError) {
	_, _ = a.Store.ResolveMCPAction(ctx, actionID, "pending", "failed", decidedBy, now, "", "", ae.Code, ae.Message)
}

// approveMCPActionForUser — общая логика подтверждения заявки из Web ЛК и
// Telegram-бота. При успехе возвращает обновлённое действие и (для экспорта)
// артефакт с конфигурацией и QR.
func (a *App) approveMCPActionForUser(ctx context.Context, r *http.Request, user *store.User, actionID, decidedBy string, now time.Time) (*mcpActionResult, *apiError) {
	act, err := a.Store.GetMCPAction(ctx, actionID)
	if err != nil || act.UserID != user.ID {
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		return nil, errNotFound("MCP_ACTION_NOT_FOUND")
	}
	ac := &authContext{User: user}
	switch act.Status {
	case "accepted":
		res := &mcpActionResult{Action: act}
		if act.Tool == "prepare_export_profile" && a.MCPExports != nil {
			if artifact, ok := a.MCPExports.GetForDelivery(user.ID, act.ID, now); ok {
				res.Artifact = &artifact
			}
		}
		return res, nil
	case "expired":
		return nil, errf(http.StatusGone, "MCP_ACTION_EXPIRED", "Action expired")
	case "rejected", "failed":
		return nil, errf(http.StatusConflict, "MCP_ACTION_CONFLICT", "Action is already closed")
	case "pending":
	default:
		return nil, errf(http.StatusConflict, "MCP_ACTION_CONFLICT", "Action state conflict")
	}
	if !act.ExpiresAt.After(now) {
		_, _ = a.Store.ResolveMCPAction(ctx, act.ID, "pending", "expired", "system", now, "", "", "", "")
		return nil, errf(http.StatusGone, "MCP_ACTION_EXPIRED", "Action expired")
	}
	tok, err := a.Store.GetMCPTokenByID(ctx, user.ID, act.TokenID)
	if err != nil || tok.RevokedAt != nil || !tok.ExpiresAt.After(now) {
		_, _ = a.Store.ResolveMCPAction(ctx, act.ID, "pending", "expired", "system", now, "", "", "", "")
		return nil, errf(http.StatusGone, "MCP_ACTION_EXPIRED", "MCP token is no longer active")
	}

	// --- export: секрет получаем вне транзакции, байты не попадают в БД/аудит ---
	if act.Tool == "prepare_export_profile" {
		var params mcpExportActionParams
		if json.Unmarshal([]byte(act.ParamsJSON), &params) != nil || !validProfileIDValue(params.ProfileID) {
			ae := errf(http.StatusConflict, "SECRET_UNAVAILABLE", "Invalid export parameters")
			a.resolveMCPActionFailure(ctx, act.ID, decidedBy, now, ae)
			return nil, ae
		}
		artifact, ae := a.buildProfileExportArtifact(ctx, user, params.ProfileID, act.ID, now)
		if ae != nil {
			a.resolveMCPActionFailure(ctx, act.ID, decidedBy, now, ae)
			a.audit(ctx, r, ac, "mcp_action.approve", "mcp_action", act.ID, "", "failure", auditMeta{"error_code": ae.Code, "decided_by": decidedBy})
			return nil, ae
		}
		meta, perr := a.MCPExports.Put(artifact, now)
		if perr != nil {
			ae := errf(http.StatusConflict, "MCP_EXPORT_LIMIT", "Export artifact capacity exceeded")
			a.resolveMCPActionFailure(ctx, act.ID, decidedBy, now, ae)
			return nil, ae
		}
		var domainErr *apiError
		err := a.Store.WithTx(ctx, func(tx store.Store) error {
			cur, e := tx.GetMCPAction(ctx, act.ID)
			if e != nil {
				return e
			}
			if cur.Status != "pending" {
				return errf(http.StatusConflict, "MCP_ACTION_CONFLICT", "Action state changed")
			}
			txTok, e := tx.GetMCPTokenByID(ctx, user.ID, cur.TokenID)
			if e != nil || txTok.RevokedAt != nil || !txTok.ExpiresAt.After(now) {
				return errf(http.StatusGone, "MCP_ACTION_EXPIRED", "MCP token is no longer active")
			}
			curProfile, e := tx.GetProfile(ctx, params.ProfileID)
			if e != nil || curProfile.UserID != user.ID || curProfile.Status != "active" {
				domainErr = errf(http.StatusConflict, "SECRET_UNAVAILABLE", "Profile is no longer active")
				return domainErr
			}
			ok, e := tx.ResolveMCPAction(ctx, cur.ID, "pending", "accepted", decidedBy, now, params.ProfileID, "", "", "")
			if e != nil {
				return e
			}
			if !ok {
				return errf(http.StatusConflict, "MCP_ACTION_CONFLICT", "Action state changed")
			}
			return nil
		})
		if err != nil {
			a.MCPExports.Discard(act.ID)
			var ae *apiError
			if errors.As(err, &ae) {
				if domainErr != nil {
					a.resolveMCPActionFailure(ctx, act.ID, decidedBy, now, domainErr)
				} else if ae.Code == "MCP_ACTION_EXPIRED" {
					_, _ = a.Store.ResolveMCPAction(ctx, act.ID, "pending", "expired", "system", now, "", "", "", "")
				}
				return nil, ae
			}
			return nil, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		a.audit(ctx, r, ac, "mcp_action.approve", "mcp_action", act.ID, "", "success", auditMeta{
			"tool": act.Tool, "profile_id": params.ProfileID, "decided_by": decidedBy,
		})
		a.audit(ctx, r, ac, "mcp_export_artifact", "profile", params.ProfileID, "", "success", auditMeta{
			"artifact_id": meta.ID, "size": meta.Size, "qr_available": meta.QRAvailable, "sha256": meta.SHA256,
		})
		updated, e := a.Store.GetMCPAction(ctx, act.ID)
		if e != nil {
			return nil, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		artifact.Size = meta.Size
		artifact.SHA256 = meta.SHA256
		artifact.QRAvailable = meta.QRAvailable
		artifact.ExpiresAt = meta.ExpiresAt
		return &mcpActionResult{Action: updated, Artifact: artifact}, nil
	}

	// --- create / rotate / revoke: атомарно в одной транзакции ---
	var domainErr *apiError
	var profileID, operationID string
	err = a.Store.WithTx(ctx, func(tx store.Store) error {
		cur, e := tx.GetMCPAction(ctx, act.ID)
		if e != nil {
			return e
		}
		if cur.Status != "pending" {
			return errf(http.StatusConflict, "MCP_ACTION_CONFLICT", "Action state changed")
		}
		txTok, e := tx.GetMCPTokenByID(ctx, user.ID, cur.TokenID)
		if e != nil || txTok.RevokedAt != nil || !txTok.ExpiresAt.After(now) {
			return errf(http.StatusGone, "MCP_ACTION_EXPIRED", "MCP token is no longer active")
		}
		switch cur.Tool {
		case "prepare_create_profile":
			var params mcpCreateProfileParams
			if json.Unmarshal([]byte(cur.ParamsJSON), &params) != nil {
				return errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Invalid stored action parameters")
			}
			input := createProfileInput{Protocol: params.Protocol, Route: params.Route, NodeID: params.NodeID, Label: params.Label}
			p, o, ae := a.createProfileTx(ctx, tx, user, input, "mcp-action:"+cur.ID, now)
			if ae != nil {
				domainErr = ae
				return ae
			}
			profileID, operationID = p.ID, o.ID
		case "prepare_rotate_profile", "prepare_revoke_profile":
			var params mcpProfileActionParams
			if json.Unmarshal([]byte(cur.ParamsJSON), &params) != nil || !validProfileIDValue(params.ProfileID) {
				return errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Invalid stored action parameters")
			}
			opType, pendingStatus := "rotate_profile", "rotation_pending"
			if cur.Tool == "prepare_revoke_profile" {
				opType, pendingStatus = "revoke_profile", "revocation_pending"
			}
			p, o, ae := a.profileMutationTx(ctx, tx, user, params.ProfileID, opType, pendingStatus, params.Reason, "mcp-action:"+cur.ID, "", 0, now)
			if ae != nil {
				domainErr = ae
				return ae
			}
			profileID, operationID = p.ID, o.ID
		default:
			return errf(http.StatusConflict, "MCP_ACTION_CONFLICT", "Unsupported action tool")
		}
		ok, e := tx.ResolveMCPAction(ctx, cur.ID, "pending", "accepted", decidedBy, now, profileID, operationID, "", "")
		if e != nil {
			return e
		}
		if !ok {
			return errf(http.StatusConflict, "MCP_ACTION_CONFLICT", "Action state changed")
		}
		return nil
	})
	if err != nil {
		var ae *apiError
		if errors.As(err, &ae) {
			if domainErr != nil {
				a.resolveMCPActionFailure(ctx, act.ID, decidedBy, now, ae)
				a.audit(ctx, r, ac, "mcp_action.approve", "mcp_action", act.ID, "", "failure", auditMeta{"error_code": ae.Code, "decided_by": decidedBy})
			} else if ae.Code == "MCP_ACTION_EXPIRED" {
				_, _ = a.Store.ResolveMCPAction(ctx, act.ID, "pending", "expired", "system", now, "", "", "", "")
			}
			return nil, ae
		}
		if errors.Is(err, store.ErrConflict) {
			return nil, errf(http.StatusConflict, "MCP_ACTION_CONFLICT", "Action state conflict")
		}
		a.Log.Error("mcp action approve failed", "error", err.Error(), "request_id", requestIDFrom(r.Context()))
		return nil, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
	}
	a.audit(ctx, r, ac, "mcp_action.approve", "mcp_action", act.ID, operationID, "success", auditMeta{
		"tool": act.Tool, "profile_id": profileID, "decided_by": decidedBy,
	})
	switch act.Tool {
	case "prepare_create_profile":
		a.audit(ctx, r, ac, "profile.create", "profile", profileID, operationID, "success", auditMeta{"source": "mcp"})
	case "prepare_rotate_profile":
		a.audit(ctx, r, ac, "profile.rotate", "profile", profileID, operationID, "success", auditMeta{"source": "mcp"})
	case "prepare_revoke_profile":
		a.audit(ctx, r, ac, "profile.revoke", "profile", profileID, operationID, "success", auditMeta{"source": "mcp"})
	}
	updated, e := a.Store.GetMCPAction(ctx, act.ID)
	if e != nil {
		return nil, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
	}
	return &mcpActionResult{Action: updated}, nil
}

func (a *App) rejectMCPActionForUser(ctx context.Context, r *http.Request, user *store.User, actionID, decidedBy string, now time.Time) (*store.MCPAction, *apiError) {
	act, err := a.Store.GetMCPAction(ctx, actionID)
	if err != nil || act.UserID != user.ID {
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		return nil, errNotFound("MCP_ACTION_NOT_FOUND")
	}
	if act.Status == "rejected" {
		return act, nil
	}
	if act.Status == "expired" {
		return nil, errf(http.StatusGone, "MCP_ACTION_EXPIRED", "Action expired")
	}
	if act.Status != "pending" {
		return nil, errf(http.StatusConflict, "MCP_ACTION_CONFLICT", "Action is already closed")
	}
	if !act.ExpiresAt.After(now) {
		_, _ = a.Store.ResolveMCPAction(ctx, act.ID, "pending", "expired", "system", now, "", "", "", "")
		return nil, errf(http.StatusGone, "MCP_ACTION_EXPIRED", "Action expired")
	}
	ok, err := a.Store.ResolveMCPAction(ctx, act.ID, "pending", "rejected", decidedBy, now, "", "", "", "")
	if err != nil {
		return nil, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
	}
	if !ok {
		cur, e := a.Store.GetMCPAction(ctx, act.ID)
		if e == nil && cur.Status == "rejected" {
			return cur, nil
		}
		return nil, errf(http.StatusConflict, "MCP_ACTION_CONFLICT", "Action state changed")
	}
	a.audit(ctx, r, &authContext{User: user}, "mcp_action.reject", "mcp_action", act.ID, "", "success", auditMeta{"decided_by": decidedBy})
	updated, err := a.Store.GetMCPAction(ctx, act.ID)
	if err != nil {
		return nil, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
	}
	return updated, nil
}
