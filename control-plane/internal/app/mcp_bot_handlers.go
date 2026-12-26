package app

import (
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"avari-control-plane/internal/store"
)

func (a *App) handleBotMCPConfirmationClaim(w http.ResponseWriter, r *http.Request) {
	if !a.requireBotService(w, r) {
		return
	}
	if !a.mcpEnabled() {
		setNoStore(w)
		writeJSON(w, http.StatusOK, map[string]any{"item": nil})
		return
	}
	now := a.now()
	act, tgID, err := a.Store.ClaimMCPConfirmation(r.Context(), now)
	if errors.Is(err, store.ErrNotFound) {
		setNoStore(w)
		writeJSON(w, http.StatusOK, map[string]any{"item": nil})
		return
	}
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			setNoStore(w)
			writeJSON(w, http.StatusOK, map[string]any{"item": nil})
			return
		}
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	ttl := int(act.ExpiresAt.Sub(now).Seconds())
	if ttl < 1 {
		ttl = 1
	}
	setNoStore(w)
	writeJSON(w, http.StatusOK, map[string]any{
		"item": map[string]any{
			"action_id":        act.ID,
			"telegram_user_id": tgID,
			"summary":          act.Summary,
			"tool":             act.Tool,
			"expires_at":       fmtTS(act.ExpiresAt),
			"ttl_seconds":      ttl,
		},
	})
}

func (a *App) handleBotMCPConfirmationDecision(w http.ResponseWriter, r *http.Request) {
	caller, ok := a.authenticateBotRequest(w, r)
	if !ok {
		return
	}
	if !a.mcpEnabled() {
		a.writeError(w, r, errNotFound("NOT_FOUND"))
		return
	}
	if ok, retry := a.allowRate("bot:mcp:"+strconv.FormatInt(caller.TelegramUserID, 10), 60, time.Minute); !ok {
		a.writeError(w, r, rateError(retry))
		return
	}
	var req struct {
		ActionID string `json:"action_id"`
		Decision string `json:"decision"`
	}
	if _, e := decodeJSONBody(r, &req, false); e != nil {
		a.writeError(w, r, e)
		return
	}
	req.ActionID = strings.TrimSpace(req.ActionID)
	if !validMCPRequestID(req.ActionID) {
		a.writeError(w, r, badRequest("invalid action_id"))
		return
	}
	if req.Decision != "approve" && req.Decision != "reject" {
		a.writeError(w, r, badRequest("decision must be approve|reject"))
		return
	}
	ctx := r.Context()
	now := a.now()
	act, err := a.Store.GetMCPAction(ctx, req.ActionID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			a.writeError(w, r, errNotFound("MCP_ACTION_NOT_FOUND"))
			return
		}
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	user, err := a.Store.GetUserByID(ctx, act.UserID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			a.writeError(w, r, errNotFound("USER_NOT_FOUND"))
			return
		}
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	tgID := strconv.FormatInt(caller.TelegramUserID, 10)
	if user.Status != "active" {
		a.writeError(w, r, errf(http.StatusForbidden, "ACCOUNT_NOT_ACTIVE", "Account is not active"))
		return
	}
	if user.TelegramUserID == nil || *user.TelegramUserID != tgID {
		a.writeError(w, r, errf(http.StatusForbidden, "FORBIDDEN", "Action belongs to another Telegram account"))
		return
	}
	decidedBy := "telegram:" + tgID
	if req.Decision == "reject" {
		updated, ae := a.rejectMCPActionForUser(ctx, r, user, req.ActionID, decidedBy, now)
		if ae != nil {
			a.writeError(w, r, ae)
			return
		}
		setNoStore(w)
		writeJSON(w, http.StatusOK, map[string]any{"action": a.mcpActionJSON(updated)})
		return
	}
	res, ae := a.approveMCPActionForUser(ctx, r, user, req.ActionID, decidedBy, now)
	if ae != nil {
		a.writeError(w, r, ae)
		return
	}
	body := map[string]any{"action": a.mcpActionJSON(res.Action)}
	if res.Artifact != nil {
		artifact := map[string]any{
			"filename":      res.Artifact.Filename,
			"content_type":  res.Artifact.ContentType,
			"config_base64": base64.StdEncoding.EncodeToString(res.Artifact.Config),
			"qr_available":  res.Artifact.QRAvailable,
			"size":          len(res.Artifact.Config),
			"sha256":        res.Artifact.SHA256,
			"expires_at":    fmtTS(res.Artifact.ExpiresAt),
		}
		if len(res.Artifact.QRPNG) > 0 {
			artifact["qr_png_base64"] = base64.StdEncoding.EncodeToString(res.Artifact.QRPNG)
		}
		body["artifact"] = artifact
	}
	setNoStore(w)
	writeJSON(w, http.StatusOK, body)
}
