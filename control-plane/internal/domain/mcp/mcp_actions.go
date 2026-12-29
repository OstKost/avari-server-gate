package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/skip2/go-qrcode"

	"avari-control-plane/internal/domain/profiles"
	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/gate"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
)

type mcpProfileActionParams struct {
	ProfileID string `json:"profile_id"`
	Reason    string `json:"reason"`
}

type mcpExportActionParams struct {
	ProfileID string `json:"profile_id"`
}

// ActionResult is the exported view of an approved MCP action.
type ActionResult = mcpActionResult

type mcpActionResult struct {
	Action   *store.MCPAction
	Artifact *MCPExportArtifact
}

func validProfileIDValue(v string) bool {
	return len(v) > 0 && len(v) <= 128 && ValidMCPRequestID(v)
}

// mcpActionJSON добавляет безопасные метаданные экспортного артефакта (без
// содержимого конфигурации и QR) для accepted-заявки prepare_export_profile.
func (s *Service) ActionJSON(x *store.MCPAction) map[string]any {
	m := map[string]any{
		"action_id":  x.ID,
		"tool":       x.Tool,
		"status":     x.Status,
		"summary":    x.Summary,
		"created_at": shared.FmtTS(x.CreatedAt),
		"expires_at": shared.FmtTS(x.ExpiresAt),
		"decided_at": shared.FmtTSP(x.DecidedAt),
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
	if x.Tool == "prepare_export_profile" && x.Status == "accepted" && s.exports() != nil {
		if meta, ok := s.exports().GetMeta(x.UserID, x.ID, s.Now()); ok {
			m["export"] = map[string]any{
				"artifact_id":  meta.ID,
				"filename":     meta.Filename,
				"content_type": meta.ContentType,
				"size":         meta.Size,
				"sha256":       meta.SHA256,
				"qr_available": meta.QRAvailable,
				"expires_at":   shared.FmtTS(meta.ExpiresAt),
			}
		}
	}
	return m
}

// profileMutationTx — общая транзакционная часть ротации/отзыва профиля для
// обычного API и подтверждения MCP-заявки.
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
func (s *Service) buildProfileExportArtifact(ctx context.Context, user *store.User, profileID, actionID string, now time.Time) (*MCPExportArtifact, *httpapi.Error) {
	p, err := s.DB().GetProfile(ctx, profileID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, httpapi.ErrNotFound("PROFILE_NOT_FOUND")
		}
		return nil, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
	}
	if p.UserID != user.ID {
		return nil, httpapi.ErrF(http.StatusForbidden, "FORBIDDEN", "Profile belongs to another user")
	}
	switch p.Status {
	case "provisioning", "rotation_pending", "revocation_pending":
		return nil, httpapi.ErrF(http.StatusConflict, "OPERATION_PENDING", "Profile operation is in progress")
	case "revoked", "failed":
		return nil, httpapi.ErrF(http.StatusConflict, "SECRET_UNAVAILABLE", "Secret is not available")
	case "unavailable":
		return nil, httpapi.ErrF(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "Node is unavailable")
	}
	node, err := s.DB().GetNode(ctx, p.NodeID)
	if err != nil {
		return nil, httpapi.ErrF(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "Node is unavailable")
	}
	if node.Health != "healthy" {
		return nil, httpapi.ErrF(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "Node is unavailable")
	}
	ep, err := s.Endpoint(ctx, node)
	if err != nil {
		return nil, httpapi.ErrF(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "Node is unavailable")
	}
	sec, gerr := s.Gate.GetSecret(ctx, ep, p.CredentialID, "")
	if gerr != nil {
		s.Profiles.HandleGateFailure(ctx, node, gerr, "profile.secret")
		var ae *gate.APIError
		if errors.As(gerr, &ae) {
			switch ae.StatusCode {
			case http.StatusBadRequest:
				return nil, httpapi.ErrF(http.StatusConflict, "SECRET_UNAVAILABLE", "Secret format is not supported")
			case http.StatusNotFound:
				return nil, httpapi.ErrF(http.StatusServiceUnavailable, "SECRET_UNAVAILABLE", "Secret is unavailable")
			case http.StatusConflict:
				msg := "Secret is unavailable"
				if ae.Code == "NODE_DOMAIN_UNAVAILABLE" {
					msg = ae.Message
					if msg == "" {
						msg = "Node domain is not configured for client profiles"
					}
				}
				return nil, httpapi.ErrF(http.StatusConflict, "SECRET_UNAVAILABLE", msg)
			default:
				return nil, httpapi.ErrF(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "Gate is unavailable")
			}
		}
		return nil, httpapi.ErrF(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "Node is unavailable")
	}
	if sec == nil || strings.TrimSpace(sec.Payload) == "" {
		return nil, httpapi.ErrF(http.StatusServiceUnavailable, "SECRET_UNAVAILABLE", "Secret is unavailable")
	}
	if len(sec.Payload) > 64<<10 {
		return nil, httpapi.ErrF(http.StatusConflict, "SECRET_UNAVAILABLE", "Secret is too large for export")
	}
	var qrPNG []byte
	if png, qerr := qrcode.Encode(sec.Payload, qrcode.Low, 256); qerr == nil && len(png) <= 64<<10 {
		qrPNG = png
	}
	cfg := []byte(sec.Payload)
	fileBase := p.TechnicalName
	if fileBase == "" {
		fileBase = shared.FallbackTechnicalName(node.DisplayName, p.Protocol, p.Route, p.Label)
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

func (s *Service) resolveMCPActionFailure(ctx context.Context, actionID, decidedBy string, now time.Time, ae *httpapi.Error) {
	_, _ = s.DB().ResolveMCPAction(ctx, actionID, "pending", "failed", decidedBy, now, "", "", ae.Code, ae.Message)
}

// approveMCPActionForUser — общая логика подтверждения заявки из Web ЛК и
// Telegram-бота. При успехе возвращает обновлённое действие и (для экспорта)
// артефакт с конфигурацией и QR.
func (s *Service) ApproveMCPActionForUser(ctx context.Context, r *http.Request, user *store.User, actionID, decidedBy string, now time.Time) (*mcpActionResult, *httpapi.Error) {
	act, err := s.DB().GetMCPAction(ctx, actionID)
	if err != nil || act.UserID != user.ID {
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		return nil, httpapi.ErrNotFound("MCP_ACTION_NOT_FOUND")
	}
	ac := &shared.AuthContext{User: user}
	switch act.Status {
	case "accepted":
		res := &mcpActionResult{Action: act}
		if act.Tool == "prepare_export_profile" && s.exports() != nil {
			if artifact, ok := s.exports().GetForDelivery(user.ID, act.ID, now); ok {
				res.Artifact = &artifact
			}
		}
		return res, nil
	case "expired":
		return nil, httpapi.ErrF(http.StatusGone, "MCP_ACTION_EXPIRED", "Action expired")
	case "rejected", "failed":
		return nil, httpapi.ErrF(http.StatusConflict, "MCP_ACTION_CONFLICT", "Action is already closed")
	case "pending":
	default:
		return nil, httpapi.ErrF(http.StatusConflict, "MCP_ACTION_CONFLICT", "Action state conflict")
	}
	if !act.ExpiresAt.After(now) {
		_, _ = s.DB().ResolveMCPAction(ctx, act.ID, "pending", "expired", "system", now, "", "", "", "")
		return nil, httpapi.ErrF(http.StatusGone, "MCP_ACTION_EXPIRED", "Action expired")
	}
	tok, err := s.DB().GetMCPTokenByID(ctx, user.ID, act.TokenID)
	if err != nil || tok.RevokedAt != nil || !tok.ExpiresAt.After(now) {
		_, _ = s.DB().ResolveMCPAction(ctx, act.ID, "pending", "expired", "system", now, "", "", "", "")
		return nil, httpapi.ErrF(http.StatusGone, "MCP_ACTION_EXPIRED", "MCP token is no longer active")
	}

	// --- export: секрет получаем вне транзакции, байты не попадают в БД/аудит ---
	if act.Tool == "prepare_export_profile" {
		var params mcpExportActionParams
		if json.Unmarshal([]byte(act.ParamsJSON), &params) != nil || !validProfileIDValue(params.ProfileID) {
			ae := httpapi.ErrF(http.StatusConflict, "SECRET_UNAVAILABLE", "Invalid export parameters")
			s.resolveMCPActionFailure(ctx, act.ID, decidedBy, now, ae)
			return nil, ae
		}
		artifact, ae := s.buildProfileExportArtifact(ctx, user, params.ProfileID, act.ID, now)
		if ae != nil {
			s.resolveMCPActionFailure(ctx, act.ID, decidedBy, now, ae)
			s.Audit(ctx, r, ac, "mcp_action.approve", "mcp_action", act.ID, "", "failure", shared.AuditMeta{"error_code": ae.Code, "decided_by": decidedBy})
			return nil, ae
		}
		meta, perr := s.exports().Put(artifact, now)
		if perr != nil {
			ae := httpapi.ErrF(http.StatusConflict, "MCP_EXPORT_LIMIT", "Export artifact capacity exceeded")
			s.resolveMCPActionFailure(ctx, act.ID, decidedBy, now, ae)
			return nil, ae
		}
		var domainErr *httpapi.Error
		err := s.DB().WithTx(ctx, func(tx store.Store) error {
			cur, e := tx.GetMCPAction(ctx, act.ID)
			if e != nil {
				return e
			}
			if cur.Status != "pending" {
				return httpapi.ErrF(http.StatusConflict, "MCP_ACTION_CONFLICT", "Action state changed")
			}
			txTok, e := tx.GetMCPTokenByID(ctx, user.ID, cur.TokenID)
			if e != nil || txTok.RevokedAt != nil || !txTok.ExpiresAt.After(now) {
				return httpapi.ErrF(http.StatusGone, "MCP_ACTION_EXPIRED", "MCP token is no longer active")
			}
			curProfile, e := tx.GetProfile(ctx, params.ProfileID)
			if e != nil || curProfile.UserID != user.ID || curProfile.Status != "active" {
				domainErr = httpapi.ErrF(http.StatusConflict, "SECRET_UNAVAILABLE", "Profile is no longer active")
				return domainErr
			}
			ok, e := tx.ResolveMCPAction(ctx, cur.ID, "pending", "accepted", decidedBy, now, params.ProfileID, "", "", "")
			if e != nil {
				return e
			}
			if !ok {
				return httpapi.ErrF(http.StatusConflict, "MCP_ACTION_CONFLICT", "Action state changed")
			}
			return nil
		})
		if err != nil {
			s.exports().Discard(act.ID)
			var ae *httpapi.Error
			if errors.As(err, &ae) {
				if domainErr != nil {
					s.resolveMCPActionFailure(ctx, act.ID, decidedBy, now, domainErr)
				} else if ae.Code == "MCP_ACTION_EXPIRED" {
					_, _ = s.DB().ResolveMCPAction(ctx, act.ID, "pending", "expired", "system", now, "", "", "", "")
				}
				return nil, ae
			}
			return nil, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		s.Audit(ctx, r, ac, "mcp_action.approve", "mcp_action", act.ID, "", "success", shared.AuditMeta{
			"tool": act.Tool, "profile_id": params.ProfileID, "decided_by": decidedBy,
		})
		s.Audit(ctx, r, ac, "mcp_export_artifact", "profile", params.ProfileID, "", "success", shared.AuditMeta{
			"artifact_id": meta.ID, "size": meta.Size, "qr_available": meta.QRAvailable, "sha256": meta.SHA256,
		})
		updated, e := s.DB().GetMCPAction(ctx, act.ID)
		if e != nil {
			return nil, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		artifact.Size = meta.Size
		artifact.SHA256 = meta.SHA256
		artifact.QRAvailable = meta.QRAvailable
		artifact.ExpiresAt = meta.ExpiresAt
		return &mcpActionResult{Action: updated, Artifact: artifact}, nil
	}

	// --- create / rotate / revoke: атомарно в одной транзакции ---
	var domainErr *httpapi.Error
	var profileID, operationID string
	err = s.DB().WithTx(ctx, func(tx store.Store) error {
		cur, e := tx.GetMCPAction(ctx, act.ID)
		if e != nil {
			return e
		}
		if cur.Status != "pending" {
			return httpapi.ErrF(http.StatusConflict, "MCP_ACTION_CONFLICT", "Action state changed")
		}
		txTok, e := tx.GetMCPTokenByID(ctx, user.ID, cur.TokenID)
		if e != nil || txTok.RevokedAt != nil || !txTok.ExpiresAt.After(now) {
			return httpapi.ErrF(http.StatusGone, "MCP_ACTION_EXPIRED", "MCP token is no longer active")
		}
		switch cur.Tool {
		case "prepare_create_profile":
			var params mcpCreateProfileParams
			if json.Unmarshal([]byte(cur.ParamsJSON), &params) != nil {
				return httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Invalid stored action parameters")
			}
			input := profiles.CreateProfileInput{Protocol: params.Protocol, Route: params.Route, NodeID: params.NodeID, Label: params.Label}
			p, o, ae := s.Profiles.CreateProfileTx(ctx, tx, user, input, "mcp-action:"+cur.ID, now)
			if ae != nil {
				domainErr = ae
				return ae
			}
			profileID, operationID = p.ID, o.ID
		case "prepare_rotate_profile", "prepare_revoke_profile":
			var params mcpProfileActionParams
			if json.Unmarshal([]byte(cur.ParamsJSON), &params) != nil || !validProfileIDValue(params.ProfileID) {
				return httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Invalid stored action parameters")
			}
			opType, pendingStatus := "rotate_profile", "rotation_pending"
			if cur.Tool == "prepare_revoke_profile" {
				opType, pendingStatus = "revoke_profile", "revocation_pending"
			}
			p, o, ae := s.Profiles.ProfileMutationTx(ctx, tx, user, params.ProfileID, opType, pendingStatus, params.Reason, "mcp-action:"+cur.ID, "", 0, now)
			if ae != nil {
				domainErr = ae
				return ae
			}
			profileID, operationID = p.ID, o.ID
		default:
			return httpapi.ErrF(http.StatusConflict, "MCP_ACTION_CONFLICT", "Unsupported action tool")
		}
		ok, e := tx.ResolveMCPAction(ctx, cur.ID, "pending", "accepted", decidedBy, now, profileID, operationID, "", "")
		if e != nil {
			return e
		}
		if !ok {
			return httpapi.ErrF(http.StatusConflict, "MCP_ACTION_CONFLICT", "Action state changed")
		}
		return nil
	})
	if err != nil {
		var ae *httpapi.Error
		if errors.As(err, &ae) {
			if domainErr != nil {
				s.resolveMCPActionFailure(ctx, act.ID, decidedBy, now, ae)
				s.Audit(ctx, r, ac, "mcp_action.approve", "mcp_action", act.ID, "", "failure", shared.AuditMeta{"error_code": ae.Code, "decided_by": decidedBy})
			} else if ae.Code == "MCP_ACTION_EXPIRED" {
				_, _ = s.DB().ResolveMCPAction(ctx, act.ID, "pending", "expired", "system", now, "", "", "", "")
			}
			return nil, ae
		}
		if errors.Is(err, store.ErrConflict) {
			return nil, httpapi.ErrF(http.StatusConflict, "MCP_ACTION_CONFLICT", "Action state conflict")
		}
		s.Log.Error("mcp action approve failed", "error", err.Error(), "request_id", httpapi.RequestIDFrom(r.Context()))
		return nil, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
	}
	s.Audit(ctx, r, ac, "mcp_action.approve", "mcp_action", act.ID, operationID, "success", shared.AuditMeta{
		"tool": act.Tool, "profile_id": profileID, "decided_by": decidedBy,
	})
	switch act.Tool {
	case "prepare_create_profile":
		s.Audit(ctx, r, ac, "profile.create", "profile", profileID, operationID, "success", shared.AuditMeta{"source": "mcp"})
	case "prepare_rotate_profile":
		s.Audit(ctx, r, ac, "profile.rotate", "profile", profileID, operationID, "success", shared.AuditMeta{"source": "mcp"})
	case "prepare_revoke_profile":
		s.Audit(ctx, r, ac, "profile.revoke", "profile", profileID, operationID, "success", shared.AuditMeta{"source": "mcp"})
	}
	updated, e := s.DB().GetMCPAction(ctx, act.ID)
	if e != nil {
		return nil, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
	}
	return &mcpActionResult{Action: updated}, nil
}

func (s *Service) RejectMCPActionForUser(ctx context.Context, r *http.Request, user *store.User, actionID, decidedBy string, now time.Time) (*store.MCPAction, *httpapi.Error) {
	act, err := s.DB().GetMCPAction(ctx, actionID)
	if err != nil || act.UserID != user.ID {
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		return nil, httpapi.ErrNotFound("MCP_ACTION_NOT_FOUND")
	}
	if act.Status == "rejected" {
		return act, nil
	}
	if act.Status == "expired" {
		return nil, httpapi.ErrF(http.StatusGone, "MCP_ACTION_EXPIRED", "Action expired")
	}
	if act.Status != "pending" {
		return nil, httpapi.ErrF(http.StatusConflict, "MCP_ACTION_CONFLICT", "Action is already closed")
	}
	if !act.ExpiresAt.After(now) {
		_, _ = s.DB().ResolveMCPAction(ctx, act.ID, "pending", "expired", "system", now, "", "", "", "")
		return nil, httpapi.ErrF(http.StatusGone, "MCP_ACTION_EXPIRED", "Action expired")
	}
	ok, err := s.DB().ResolveMCPAction(ctx, act.ID, "pending", "rejected", decidedBy, now, "", "", "", "")
	if err != nil {
		return nil, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
	}
	if !ok {
		cur, e := s.DB().GetMCPAction(ctx, act.ID)
		if e == nil && cur.Status == "rejected" {
			return cur, nil
		}
		return nil, httpapi.ErrF(http.StatusConflict, "MCP_ACTION_CONFLICT", "Action state changed")
	}
	s.Audit(ctx, r, &shared.AuthContext{User: user}, "mcp_action.reject", "mcp_action", act.ID, "", "success", shared.AuditMeta{"decided_by": decidedBy})
	updated, err := s.DB().GetMCPAction(ctx, act.ID)
	if err != nil {
		return nil, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
	}
	return updated, nil
}
