package bot

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"avari-control-plane/internal/cpsec"
	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
)

func (s *Service) handleBotTelegramLinkClaim(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.authenticateBotRequest(w, r)
	if !ok {
		return
	}
	if ok, retry := s.AllowRate("bot:link:"+strconv.FormatInt(caller.TelegramUserID, 10), 30, time.Minute); !ok {
		httpapi.WriteError(w, r, httpapi.RateError(retry))
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	if _, e := httpapi.DecodeJSONBody(r, &req, false); e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	req.Token = strings.TrimSpace(req.Token)
	if !botSecretTokenRe.MatchString(req.Token) {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusNotFound, "LINK_TOKEN_INVALID", "Invalid or expired link token"))
		return
	}
	ctx := r.Context()
	now := s.Now()
	code, ok, err := s.DB().ConsumeOneTimeCodeAnyUser(ctx, "telegram_link_deeplink", cpsec.HashToken("telegram_link_deeplink", req.Token), now)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if !ok {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusNotFound, "LINK_TOKEN_INVALID", "Invalid or expired link token"))
		return
	}
	user, err := s.DB().GetUserByID(ctx, code.UserID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusNotFound, "USER_NOT_FOUND", "User not found"))
			return
		}
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if user.Status != "active" {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "ACCOUNT_NOT_ACTIVE", "Account is not active"))
		return
	}
	tgID := strconv.FormatInt(caller.TelegramUserID, 10)
	if existing, err := s.DB().GetUserByTelegramID(ctx, tgID); err == nil && existing.ID != user.ID {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusConflict, "TELEGRAM_ALREADY_LINKED", "Telegram ID is already linked to another account"))
		return
	} else if err != nil && !errors.Is(err, store.ErrNotFound) {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if err := s.DB().LinkTelegram(ctx, user.ID, tgID, "", now); err != nil {
		if errors.Is(err, store.ErrConflict) {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusConflict, "TELEGRAM_ALREADY_LINKED", "Telegram ID is already linked to another account"))
			return
		}
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	s.Audit(ctx, r, &shared.AuthContext{User: user}, "auth.telegram_link", "user", user.ID, "", "success", shared.AuditMeta{
		"telegram_user_id": tgID, "method": "bot_deep_link",
	})
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{
		"linked":            true,
		"user_id":           user.ID,
		"login":             user.Login,
		"role":              user.Role,
		"telegram_user_id":  tgID,
		"telegram_username": "",
		"linked_at":         shared.FmtTS(now),
	})
}

func (s *Service) handleBotTelegramLoginClaim(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.authenticateBotRequest(w, r)
	if !ok {
		return
	}
	if ok, retry := s.AllowRate("bot:tgl:"+strconv.FormatInt(caller.TelegramUserID, 10), 60, time.Minute); !ok {
		httpapi.WriteError(w, r, httpapi.RateError(retry))
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	if _, e := httpapi.DecodeJSONBody(r, &req, false); e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	req.Token = strings.TrimSpace(req.Token)
	if !botSecretTokenRe.MatchString(req.Token) {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusNotFound, "LOGIN_REQUEST_INVALID", "Invalid login request"))
		return
	}
	ctx := r.Context()
	now := s.Now()
	item, err := s.DB().GetTelegramBotLoginByTokenHash(ctx, cpsec.HashToken("telegram_bot_login_token", req.Token))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusNotFound, "LOGIN_REQUEST_INVALID", "Invalid login request"))
			return
		}
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	tgID := strconv.FormatInt(caller.TelegramUserID, 10)
	switch item.Status {
	case "cancelled":
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusConflict, "LOGIN_REQUEST_CANCELLED", "Login request was cancelled"))
		return
	case "consumed":
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusConflict, "LOGIN_REQUEST_CONSUMED", "Login request was already consumed"))
		return
	case "approved":
		if item.TelegramUserID != nil && *item.TelegramUserID == tgID && item.UserID != nil {
			if user, uerr := s.DB().GetUserByID(ctx, *item.UserID); uerr == nil {
				s.writeBotLoginApproved(w, user, tgID)
				return
			}
		}
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusConflict, "LOGIN_REQUEST_CONFLICT", "Login request was already approved by another account"))
		return
	}
	if !item.ExpiresAt.After(now) {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusGone, "LOGIN_REQUEST_EXPIRED", "Login request expired"))
		return
	}
	user, err := s.DB().GetUserByTelegramID(ctx, tgID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "ACCOUNT_NOT_LINKED", "Telegram account is not linked"))
			return
		}
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if user.Status != "active" {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "ACCOUNT_NOT_ACTIVE", "Account is not active"))
		return
	}
	approved, err := s.DB().ApproveTelegramBotLogin(ctx, item.ID, user.ID, tgID, now)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if !approved {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusConflict, "LOGIN_REQUEST_CONFLICT", "Login request state changed"))
		return
	}
	s.Audit(ctx, r, &shared.AuthContext{User: user}, "auth.telegram_bot_login_approved", "telegram_login", item.ID, "", "success", shared.AuditMeta{"telegram_user_id": tgID})
	s.writeBotLoginApproved(w, user, tgID)
}

func (s *Service) writeBotLoginApproved(w http.ResponseWriter, user *store.User, tgID string) {
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{
		"approved": true,
		"account": map[string]any{
			"user_id":          user.ID,
			"login":            user.Login,
			"role":             user.Role,
			"telegram_user_id": tgID,
		},
	})
}

func (s *Service) handleBotTelegramLoginCancel(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.authenticateBotRequest(w, r)
	if !ok {
		return
	}
	if ok, retry := s.AllowRate("bot:tgl:"+strconv.FormatInt(caller.TelegramUserID, 10), 60, time.Minute); !ok {
		httpapi.WriteError(w, r, httpapi.RateError(retry))
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	if _, e := httpapi.DecodeJSONBody(r, &req, false); e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	req.Token = strings.TrimSpace(req.Token)
	if !botSecretTokenRe.MatchString(req.Token) {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusNotFound, "LOGIN_REQUEST_INVALID", "Invalid login request"))
		return
	}
	ctx := r.Context()
	now := s.Now()
	item, err := s.DB().GetTelegramBotLoginByTokenHash(ctx, cpsec.HashToken("telegram_bot_login_token", req.Token))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusNotFound, "LOGIN_REQUEST_INVALID", "Invalid login request"))
			return
		}
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	switch item.Status {
	case "cancelled":
		httpapi.SetNoStore(w)
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"cancelled": true})
		return
	case "approved", "consumed":
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusConflict, "LOGIN_REQUEST_CONFLICT", "Login request is already approved"))
		return
	}
	if !item.ExpiresAt.After(now) {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusGone, "LOGIN_REQUEST_EXPIRED", "Login request expired"))
		return
	}
	if _, err := s.DB().CancelTelegramBotLogin(ctx, item.ID, now); err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"cancelled": true})
}
