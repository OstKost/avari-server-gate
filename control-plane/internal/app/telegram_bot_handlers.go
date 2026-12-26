package app

import (
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"avari-control-plane/internal/cpsec"
	"avari-control-plane/internal/store"
)

var botSecretTokenRe = regexp.MustCompile(`^[A-Za-z0-9_-]{20,128}$`)

func (a *App) botDeepLink(startParam string) (string, *apiError) {
	username := strings.TrimPrefix(strings.TrimSpace(a.Cfg.TelegramBot.Username), "@")
	if username == "" {
		return "", errf(http.StatusServiceUnavailable, "TELEGRAM_BOT_NOT_CONFIGURED", "Telegram bot username is not configured")
	}
	return "https://t.me/" + username + "?start=" + url.QueryEscape(startParam), nil
}

func (a *App) handleCreateTelegramDeepLinkToken(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireActive(w, r, ac) {
		return
	}
	if !a.requireFreshStepUp(w, r, ac) {
		return
	}
	if ok, retry := a.allowRate("linktoken:user:"+ac.User.ID, 10, time.Hour); !ok {
		a.writeError(w, r, rateError(retry))
		return
	}
	ctx := r.Context()
	now := a.now()
	token, err := cpsec.RandomToken(24)
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	deepLink, ae := a.botDeepLink("link_" + token)
	if ae != nil {
		a.writeError(w, r, ae)
		return
	}
	ttl := time.Duration(a.Cfg.Settings.TelegramLinkTTLMinutes) * time.Minute
	oc := &store.OneTimeCode{
		ID:        newID(),
		UserID:    ac.User.ID,
		Purpose:   "telegram_link_deeplink",
		CodeHash:  cpsec.HashToken("telegram_link_deeplink", token),
		ExpiresAt: now.Add(ttl),
		CreatedAt: now,
	}
	if err := a.Store.CreateOneTimeCode(ctx, oc); err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	a.audit(ctx, r, ac, "telegram.link_token_created", "user", ac.User.ID, "", "success", auditMeta{"method": "bot_deep_link"})
	setNoStore(w)
	writeJSON(w, http.StatusCreated, map[string]any{
		"token":      token,
		"deep_link":  deepLink,
		"expires_at": fmtTS(oc.ExpiresAt),
	})
}

func (a *App) handleBotTelegramLinkClaim(w http.ResponseWriter, r *http.Request) {
	caller, ok := a.authenticateBotRequest(w, r)
	if !ok {
		return
	}
	if ok, retry := a.allowRate("bot:link:"+strconv.FormatInt(caller.TelegramUserID, 10), 30, time.Minute); !ok {
		a.writeError(w, r, rateError(retry))
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	if _, e := decodeJSONBody(r, &req, false); e != nil {
		a.writeError(w, r, e)
		return
	}
	req.Token = strings.TrimSpace(req.Token)
	if !botSecretTokenRe.MatchString(req.Token) {
		a.writeError(w, r, errf(http.StatusNotFound, "LINK_TOKEN_INVALID", "Invalid or expired link token"))
		return
	}
	ctx := r.Context()
	now := a.now()
	code, ok, err := a.Store.ConsumeOneTimeCodeAnyUser(ctx, "telegram_link_deeplink", cpsec.HashToken("telegram_link_deeplink", req.Token), now)
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if !ok {
		a.writeError(w, r, errf(http.StatusNotFound, "LINK_TOKEN_INVALID", "Invalid or expired link token"))
		return
	}
	user, err := a.Store.GetUserByID(ctx, code.UserID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			a.writeError(w, r, errf(http.StatusNotFound, "USER_NOT_FOUND", "User not found"))
			return
		}
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if user.Status != "active" {
		a.writeError(w, r, errf(http.StatusForbidden, "ACCOUNT_NOT_ACTIVE", "Account is not active"))
		return
	}
	tgID := strconv.FormatInt(caller.TelegramUserID, 10)
	if existing, err := a.Store.GetUserByTelegramID(ctx, tgID); err == nil && existing.ID != user.ID {
		a.writeError(w, r, errf(http.StatusConflict, "TELEGRAM_ALREADY_LINKED", "Telegram ID is already linked to another account"))
		return
	} else if err != nil && !errors.Is(err, store.ErrNotFound) {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if err := a.Store.LinkTelegram(ctx, user.ID, tgID, "", now); err != nil {
		if errors.Is(err, store.ErrConflict) {
			a.writeError(w, r, errf(http.StatusConflict, "TELEGRAM_ALREADY_LINKED", "Telegram ID is already linked to another account"))
			return
		}
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	a.audit(ctx, r, &authContext{User: user}, "auth.telegram_link", "user", user.ID, "", "success", auditMeta{
		"telegram_user_id": tgID, "method": "bot_deep_link",
	})
	setNoStore(w)
	writeJSON(w, http.StatusOK, map[string]any{
		"linked":            true,
		"user_id":           user.ID,
		"login":             user.Login,
		"role":              user.Role,
		"telegram_user_id":  tgID,
		"telegram_username": "",
		"linked_at":         fmtTS(now),
	})
}

func (a *App) handleTelegramBotLoginStart(w http.ResponseWriter, r *http.Request) {
	if ok, retry := a.allowRate("tglogin:ip:"+clientIP(r), a.Cfg.Settings.AuthAttemptsPerIPPerMinute, time.Minute); !ok {
		a.writeError(w, r, rateError(retry))
		return
	}
	now := a.now()
	token, err := cpsec.RandomToken(24)
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	pollToken, err := cpsec.RandomToken(24)
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	deepLink, ae := a.botDeepLink("login_" + token)
	if ae != nil {
		a.writeError(w, r, ae)
		return
	}
	ttl := time.Duration(a.Cfg.Settings.TelegramLinkTTLMinutes) * time.Minute
	item := &store.TelegramBotLogin{
		ID:            newID(),
		TokenHash:     cpsec.HashToken("telegram_bot_login_token", token),
		PollTokenHash: cpsec.HashToken("telegram_bot_login_poll", pollToken),
		Status:        "pending",
		CreatedAt:     now,
		ExpiresAt:     now.Add(ttl),
	}
	if err := a.Store.CreateTelegramBotLogin(r.Context(), item); err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	setNoStore(w)
	writeJSON(w, http.StatusCreated, map[string]any{
		"deep_link":  deepLink,
		"poll_token": pollToken,
		"expires_at": fmtTS(item.ExpiresAt),
	})
}

func (a *App) handleBotTelegramLoginClaim(w http.ResponseWriter, r *http.Request) {
	caller, ok := a.authenticateBotRequest(w, r)
	if !ok {
		return
	}
	if ok, retry := a.allowRate("bot:tgl:"+strconv.FormatInt(caller.TelegramUserID, 10), 60, time.Minute); !ok {
		a.writeError(w, r, rateError(retry))
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	if _, e := decodeJSONBody(r, &req, false); e != nil {
		a.writeError(w, r, e)
		return
	}
	req.Token = strings.TrimSpace(req.Token)
	if !botSecretTokenRe.MatchString(req.Token) {
		a.writeError(w, r, errf(http.StatusNotFound, "LOGIN_REQUEST_INVALID", "Invalid login request"))
		return
	}
	ctx := r.Context()
	now := a.now()
	item, err := a.Store.GetTelegramBotLoginByTokenHash(ctx, cpsec.HashToken("telegram_bot_login_token", req.Token))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			a.writeError(w, r, errf(http.StatusNotFound, "LOGIN_REQUEST_INVALID", "Invalid login request"))
			return
		}
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	tgID := strconv.FormatInt(caller.TelegramUserID, 10)
	switch item.Status {
	case "cancelled":
		a.writeError(w, r, errf(http.StatusConflict, "LOGIN_REQUEST_CANCELLED", "Login request was cancelled"))
		return
	case "consumed":
		a.writeError(w, r, errf(http.StatusConflict, "LOGIN_REQUEST_CONSUMED", "Login request was already consumed"))
		return
	case "approved":
		if item.TelegramUserID != nil && *item.TelegramUserID == tgID && item.UserID != nil {
			if user, uerr := a.Store.GetUserByID(ctx, *item.UserID); uerr == nil {
				a.writeBotLoginApproved(w, user, tgID)
				return
			}
		}
		a.writeError(w, r, errf(http.StatusConflict, "LOGIN_REQUEST_CONFLICT", "Login request was already approved by another account"))
		return
	}
	if !item.ExpiresAt.After(now) {
		a.writeError(w, r, errf(http.StatusGone, "LOGIN_REQUEST_EXPIRED", "Login request expired"))
		return
	}
	user, err := a.Store.GetUserByTelegramID(ctx, tgID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			a.writeError(w, r, errf(http.StatusForbidden, "ACCOUNT_NOT_LINKED", "Telegram account is not linked"))
			return
		}
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if user.Status != "active" {
		a.writeError(w, r, errf(http.StatusForbidden, "ACCOUNT_NOT_ACTIVE", "Account is not active"))
		return
	}
	approved, err := a.Store.ApproveTelegramBotLogin(ctx, item.ID, user.ID, tgID, now)
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if !approved {
		a.writeError(w, r, errf(http.StatusConflict, "LOGIN_REQUEST_CONFLICT", "Login request state changed"))
		return
	}
	a.audit(ctx, r, &authContext{User: user}, "auth.telegram_bot_login_approved", "telegram_login", item.ID, "", "success", auditMeta{"telegram_user_id": tgID})
	a.writeBotLoginApproved(w, user, tgID)
}

func (a *App) writeBotLoginApproved(w http.ResponseWriter, user *store.User, tgID string) {
	setNoStore(w)
	writeJSON(w, http.StatusOK, map[string]any{
		"approved": true,
		"account": map[string]any{
			"user_id":          user.ID,
			"login":            user.Login,
			"role":             user.Role,
			"telegram_user_id": tgID,
		},
	})
}

func (a *App) handleBotTelegramLoginCancel(w http.ResponseWriter, r *http.Request) {
	caller, ok := a.authenticateBotRequest(w, r)
	if !ok {
		return
	}
	if ok, retry := a.allowRate("bot:tgl:"+strconv.FormatInt(caller.TelegramUserID, 10), 60, time.Minute); !ok {
		a.writeError(w, r, rateError(retry))
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	if _, e := decodeJSONBody(r, &req, false); e != nil {
		a.writeError(w, r, e)
		return
	}
	req.Token = strings.TrimSpace(req.Token)
	if !botSecretTokenRe.MatchString(req.Token) {
		a.writeError(w, r, errf(http.StatusNotFound, "LOGIN_REQUEST_INVALID", "Invalid login request"))
		return
	}
	ctx := r.Context()
	now := a.now()
	item, err := a.Store.GetTelegramBotLoginByTokenHash(ctx, cpsec.HashToken("telegram_bot_login_token", req.Token))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			a.writeError(w, r, errf(http.StatusNotFound, "LOGIN_REQUEST_INVALID", "Invalid login request"))
			return
		}
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	switch item.Status {
	case "cancelled":
		setNoStore(w)
		writeJSON(w, http.StatusOK, map[string]any{"cancelled": true})
		return
	case "approved", "consumed":
		a.writeError(w, r, errf(http.StatusConflict, "LOGIN_REQUEST_CONFLICT", "Login request is already approved"))
		return
	}
	if !item.ExpiresAt.After(now) {
		a.writeError(w, r, errf(http.StatusGone, "LOGIN_REQUEST_EXPIRED", "Login request expired"))
		return
	}
	if _, err := a.Store.CancelTelegramBotLogin(ctx, item.ID, now); err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	setNoStore(w)
	writeJSON(w, http.StatusOK, map[string]any{"cancelled": true})
}

func (a *App) handleTelegramBotLoginExchange(w http.ResponseWriter, r *http.Request) {
	if ok, retry := a.allowRate("tglogin:ip:"+clientIP(r), a.Cfg.Settings.AuthAttemptsPerIPPerMinute, time.Minute); !ok {
		a.writeError(w, r, rateError(retry))
		return
	}
	var req struct {
		PollToken string `json:"poll_token"`
	}
	if _, e := decodeJSONBody(r, &req, false); e != nil {
		a.writeError(w, r, e)
		return
	}
	req.PollToken = strings.TrimSpace(req.PollToken)
	if !botSecretTokenRe.MatchString(req.PollToken) {
		a.writeError(w, r, errf(http.StatusNotFound, "LOGIN_REQUEST_INVALID", "Invalid login request"))
		return
	}
	ctx := r.Context()
	now := a.now()
	item, err := a.Store.GetTelegramBotLoginByPollTokenHash(ctx, cpsec.HashToken("telegram_bot_login_poll", req.PollToken))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			a.writeError(w, r, errf(http.StatusNotFound, "LOGIN_REQUEST_INVALID", "Invalid login request"))
			return
		}
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	switch item.Status {
	case "pending":
		if !item.ExpiresAt.After(now) {
			a.writeError(w, r, errf(http.StatusGone, "LOGIN_REQUEST_EXPIRED", "Login request expired"))
			return
		}
		setNoStore(w)
		writeJSON(w, http.StatusAccepted, map[string]any{"status": "pending"})
		return
	case "cancelled":
		a.writeError(w, r, errf(http.StatusConflict, "LOGIN_REQUEST_CANCELLED", "Login request was cancelled"))
		return
	case "consumed":
		a.writeError(w, r, errf(http.StatusConflict, "LOGIN_REQUEST_CONSUMED", "Login request was already consumed"))
		return
	}
	if !item.ExpiresAt.After(now) {
		a.writeError(w, r, errf(http.StatusGone, "LOGIN_REQUEST_EXPIRED", "Login request expired"))
		return
	}
	if item.UserID == nil {
		a.writeError(w, r, errf(http.StatusForbidden, "ACCOUNT_NOT_LINKED", "Telegram account is not linked"))
		return
	}
	user, err := a.Store.GetUserByID(ctx, *item.UserID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			a.writeError(w, r, errf(http.StatusForbidden, "ACCOUNT_NOT_ACTIVE", "Account is not active"))
			return
		}
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if user.Status != "active" {
		a.writeError(w, r, errf(http.StatusForbidden, "ACCOUNT_NOT_ACTIVE", "Account is not active"))
		return
	}
	consumed, err := a.Store.ConsumeTelegramBotLogin(ctx, item.ID, now)
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if !consumed {
		a.writeError(w, r, errf(http.StatusConflict, "LOGIN_REQUEST_CONSUMED", "Login request was already consumed"))
		return
	}
	body, refresh, issueErr := a.issueSession(ctx, r, user)
	if issueErr != nil {
		a.writeError(w, r, issueErr)
		return
	}
	a.setRefreshCookie(w, refresh, a.Cfg.RefreshTTL())
	a.setCSRFCookie(w, sessionCSRFToken(body), a.Cfg.RefreshTTL())
	setNoStore(w)
	a.audit(ctx, r, &authContext{User: user}, "auth.telegram_bot_login", "session", user.ID, "", "success", auditMeta{"telegram_user_id": user.TelegramUserID})
	writeJSON(w, http.StatusOK, body)
}
