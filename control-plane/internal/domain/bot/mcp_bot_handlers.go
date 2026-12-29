package bot

import (
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"avari-control-plane/internal/domain/mcp"
	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
)

func (s *Service) handleBotMCPConfirmationClaim(w http.ResponseWriter, r *http.Request) {
	if !s.requireBotService(w, r) {
		return
	}
	if !s.MCP.Enabled() {
		httpapi.SetNoStore(w)
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"item": nil})
		return
	}
	now := s.Now()
	act, tgID, err := s.DB().ClaimMCPConfirmation(r.Context(), now)
	if errors.Is(err, store.ErrNotFound) {
		httpapi.SetNoStore(w)
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"item": nil})
		return
	}
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			httpapi.SetNoStore(w)
			httpapi.WriteJSON(w, http.StatusOK, map[string]any{"item": nil})
			return
		}
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	ttl := int(act.ExpiresAt.Sub(now).Seconds())
	if ttl < 1 {
		ttl = 1
	}
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{
		"item": map[string]any{
			"action_id":        act.ID,
			"telegram_user_id": tgID,
			"summary":          act.Summary,
			"tool":             act.Tool,
			"expires_at":       shared.FmtTS(act.ExpiresAt),
			"ttl_seconds":      ttl,
		},
	})
}

func (s *Service) handleBotMCPConfirmationDecision(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.authenticateBotRequest(w, r)
	if !ok {
		return
	}
	if !s.MCP.Enabled() {
		httpapi.WriteError(w, r, httpapi.ErrNotFound("NOT_FOUND"))
		return
	}
	if ok, retry := s.AllowRate("bot:mcp:"+strconv.FormatInt(caller.TelegramUserID, 10), 60, time.Minute); !ok {
		httpapi.WriteError(w, r, httpapi.RateError(retry))
		return
	}
	var req struct {
		ActionID string `json:"action_id"`
		Decision string `json:"decision"`
	}
	if _, e := httpapi.DecodeJSONBody(r, &req, false); e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	req.ActionID = strings.TrimSpace(req.ActionID)
	if !mcp.ValidMCPRequestID(req.ActionID) {
		httpapi.WriteError(w, r, httpapi.BadRequest("invalid action_id"))
		return
	}
	if req.Decision != "approve" && req.Decision != "reject" {
		httpapi.WriteError(w, r, httpapi.BadRequest("decision must be approve|reject"))
		return
	}
	ctx := r.Context()
	now := s.Now()
	act, err := s.DB().GetMCPAction(ctx, req.ActionID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			httpapi.WriteError(w, r, httpapi.ErrNotFound("MCP_ACTION_NOT_FOUND"))
			return
		}
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	user, err := s.DB().GetUserByID(ctx, act.UserID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			httpapi.WriteError(w, r, httpapi.ErrNotFound("USER_NOT_FOUND"))
			return
		}
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	tgID := strconv.FormatInt(caller.TelegramUserID, 10)
	if user.Status != "active" {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "ACCOUNT_NOT_ACTIVE", "Account is not active"))
		return
	}
	if user.TelegramUserID == nil || *user.TelegramUserID != tgID {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "FORBIDDEN", "Action belongs to another Telegram account"))
		return
	}
	decidedBy := "telegram:" + tgID
	if req.Decision == "reject" {
		updated, ae := s.MCP.RejectMCPActionForUser(ctx, r, user, req.ActionID, decidedBy, now)
		if ae != nil {
			httpapi.WriteError(w, r, ae)
			return
		}
		httpapi.SetNoStore(w)
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"action": s.MCP.ActionJSON(updated)})
		return
	}
	res, ae := s.MCP.ApproveMCPActionForUser(ctx, r, user, req.ActionID, decidedBy, now)
	if ae != nil {
		httpapi.WriteError(w, r, ae)
		return
	}
	body := map[string]any{"action": s.MCP.ActionJSON(res.Action)}
	if res.Artifact != nil {
		artifact := map[string]any{
			"filename":      res.Artifact.Filename,
			"content_type":  res.Artifact.ContentType,
			"config_base64": base64.StdEncoding.EncodeToString(res.Artifact.Config),
			"qr_available":  res.Artifact.QRAvailable,
			"size":          len(res.Artifact.Config),
			"sha256":        res.Artifact.SHA256,
			"expires_at":    shared.FmtTS(res.Artifact.ExpiresAt),
		}
		if len(res.Artifact.QRPNG) > 0 {
			artifact["qr_png_base64"] = base64.StdEncoding.EncodeToString(res.Artifact.QRPNG)
		}
		body["artifact"] = artifact
	}
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, body)
}
