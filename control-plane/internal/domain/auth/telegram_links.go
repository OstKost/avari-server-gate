package auth

import (
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"avari-control-plane/internal/cpsec"
	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
)

var botSecretTokenRe = regexp.MustCompile(`^[A-Za-z0-9_-]{20,128}$`)

func (s *Service) botDeepLink(startParam string) (string, *httpapi.Error) {
	username := strings.TrimPrefix(strings.TrimSpace(s.Cfg.TelegramBot.Username), "@")
	if username == "" {
		return "", httpapi.ErrF(http.StatusServiceUnavailable, "TELEGRAM_BOT_NOT_CONFIGURED", "Telegram bot username is not configured")
	}
	return "https://t.me/" + username + "?start=" + url.QueryEscape(startParam), nil
}

func (s *Service) handleCreateTelegramDeepLinkToken(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.RequireActive(w, r, ac) {
		return
	}
	if ok, retry := s.AllowRate("linktoken:user:"+ac.User.ID, 10, time.Hour); !ok {
		httpapi.WriteError(w, r, httpapi.RateError(retry))
		return
	}
	ctx := r.Context()
	now := s.Now()
	token, err := cpsec.RandomToken(24)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	deepLink, ae := s.botDeepLink("link_" + token)
	if ae != nil {
		httpapi.WriteError(w, r, ae)
		return
	}
	ttl := time.Duration(s.Cfg.Settings.TelegramLinkTTLMinutes) * time.Minute
	oc := &store.OneTimeCode{
		ID:        shared.NewID(),
		UserID:    ac.User.ID,
		Purpose:   "telegram_link_deeplink",
		CodeHash:  cpsec.HashToken("telegram_link_deeplink", token),
		ExpiresAt: now.Add(ttl),
		CreatedAt: now,
	}
	if err := s.DB().CreateOneTimeCode(ctx, oc); err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	s.Audit(ctx, r, ac, "telegram.link_token_created", "user", ac.User.ID, "", "success", shared.AuditMeta{"method": "bot_deep_link"})
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusCreated, map[string]any{
		"token":      token,
		"deep_link":  deepLink,
		"expires_at": shared.FmtTS(oc.ExpiresAt),
	})
}

func (s *Service) handleTelegramBotLoginStart(w http.ResponseWriter, r *http.Request) {
	if ok, retry := s.AllowRate("tglogin:ip:"+httpapi.ClientIP(r), s.Cfg.Settings.AuthAttemptsPerIPPerMinute, time.Minute); !ok {
		httpapi.WriteError(w, r, httpapi.RateError(retry))
		return
	}
	now := s.Now()
	token, err := cpsec.RandomToken(24)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	pollToken, err := cpsec.RandomToken(24)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	deepLink, ae := s.botDeepLink("login_" + token)
	if ae != nil {
		httpapi.WriteError(w, r, ae)
		return
	}
	ttl := time.Duration(s.Cfg.Settings.TelegramLinkTTLMinutes) * time.Minute
	item := &store.TelegramBotLogin{
		ID:            shared.NewID(),
		TokenHash:     cpsec.HashToken("telegram_bot_login_token", token),
		PollTokenHash: cpsec.HashToken("telegram_bot_login_poll", pollToken),
		Status:        "pending",
		CreatedAt:     now,
		ExpiresAt:     now.Add(ttl),
	}
	if err := s.DB().CreateTelegramBotLogin(r.Context(), item); err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusCreated, map[string]any{
		"deep_link":  deepLink,
		"poll_token": pollToken,
		"expires_at": shared.FmtTS(item.ExpiresAt),
	})
}

func (s *Service) handleTelegramBotLoginExchange(w http.ResponseWriter, r *http.Request) {
	if ok, retry := s.AllowRate("tglogin:ip:"+httpapi.ClientIP(r), s.Cfg.Settings.AuthAttemptsPerIPPerMinute, time.Minute); !ok {
		httpapi.WriteError(w, r, httpapi.RateError(retry))
		return
	}
	var req struct {
		PollToken string `json:"poll_token"`
	}
	if _, e := httpapi.DecodeJSONBody(r, &req, false); e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	req.PollToken = strings.TrimSpace(req.PollToken)
	if !botSecretTokenRe.MatchString(req.PollToken) {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusNotFound, "LOGIN_REQUEST_INVALID", "Invalid login request"))
		return
	}
	ctx := r.Context()
	now := s.Now()
	item, err := s.DB().GetTelegramBotLoginByPollTokenHash(ctx, cpsec.HashToken("telegram_bot_login_poll", req.PollToken))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusNotFound, "LOGIN_REQUEST_INVALID", "Invalid login request"))
			return
		}
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	switch item.Status {
	case "pending":
		if !item.ExpiresAt.After(now) {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusGone, "LOGIN_REQUEST_EXPIRED", "Login request expired"))
			return
		}
		httpapi.SetNoStore(w)
		httpapi.WriteJSON(w, http.StatusAccepted, map[string]any{"status": "pending"})
		return
	case "cancelled":
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusConflict, "LOGIN_REQUEST_CANCELLED", "Login request was cancelled"))
		return
	case "consumed":
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusConflict, "LOGIN_REQUEST_CONSUMED", "Login request was already consumed"))
		return
	}
	if !item.ExpiresAt.After(now) {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusGone, "LOGIN_REQUEST_EXPIRED", "Login request expired"))
		return
	}
	if item.UserID == nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "ACCOUNT_NOT_LINKED", "Telegram account is not linked"))
		return
	}
	user, err := s.DB().GetUserByID(ctx, *item.UserID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "ACCOUNT_NOT_ACTIVE", "Account is not active"))
			return
		}
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if user.Status != "active" {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "ACCOUNT_NOT_ACTIVE", "Account is not active"))
		return
	}
	consumed, err := s.DB().ConsumeTelegramBotLogin(ctx, item.ID, now)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if !consumed {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusConflict, "LOGIN_REQUEST_CONSUMED", "Login request was already consumed"))
		return
	}
	body, refresh, issueErr := s.IssueSession(ctx, r, user)
	if issueErr != nil {
		httpapi.WriteError(w, r, issueErr)
		return
	}
	s.SetRefreshCookie(w, refresh, s.Cfg.RefreshTTL())
	httpapi.SetCSRFCookie(w, httpapi.SessionCSRFToken(body), s.Cfg.RefreshTTL())
	httpapi.SetNoStore(w)
	s.Audit(ctx, r, &shared.AuthContext{User: user}, "auth.telegram_bot_login", "session", user.ID, "", "success", shared.AuditMeta{"telegram_user_id": user.TelegramUserID})
	httpapi.WriteJSON(w, http.StatusOK, body)
}
