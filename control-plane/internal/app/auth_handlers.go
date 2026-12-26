package app

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"avari-control-plane/internal/auth"
	"avari-control-plane/internal/cpsec"
	"avari-control-plane/internal/store"
)

const (
	refreshCookieName = "avari_refresh"
	csrfCookieName    = "avari_csrf"
)

type authContext struct {
	User     *store.User
	Session  *store.Session
	Claims   *auth.Claims
	AuthTime time.Time
}

var loginRe = regexp.MustCompile(`^[a-zA-Z0-9._-]{3,64}$`)
var digitsRe = regexp.MustCompile(`^[0-9]{1,32}$`)

func (a *App) publicOrigin() string {
	return strings.TrimRight(a.Cfg.PublicBaseURL, "/")
}

func (a *App) setRefreshCookie(w http.ResponseWriter, token string, ttl time.Duration) {
	http.SetCookie(w, &http.Cookie{
		Name:     refreshCookieName,
		Value:    token,
		Path:     "/v1/auth",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(ttl.Seconds()),
	})
}

func (a *App) setCSRFCookie(w http.ResponseWriter, token string, ttl time.Duration) {
	http.SetCookie(w, &http.Cookie{
		Name:     csrfCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: false,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(ttl.Seconds()),
	})
}

func (a *App) clearCSRFCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     csrfCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: false,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
		Expires:  time.Unix(1, 0).UTC(),
	})
}

// sessionCSRFToken извлекает значение CSRF из тела SessionResponse, чтобы
// установить non-HttpOnly cookie avari_csrf с той же цепочкой, что и JSON.
func sessionCSRFToken(body map[string]any) string {
	if v, ok := body["csrf_token"].(string); ok {
		return v
	}
	return ""
}

func (a *App) clearRefreshCookie(w http.ResponseWriter) {
	a.clearCSRFCookie(w)
	http.SetCookie(w, &http.Cookie{
		Name:     refreshCookieName,
		Value:    "",
		Path:     "/v1/auth",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
		Expires:  time.Unix(1, 0).UTC(),
	})
}

func (a *App) authenticate(r *http.Request) (*authContext, *apiError) {
	hdr := r.Header.Get("Authorization")
	if !strings.HasPrefix(hdr, "Bearer ") {
		return nil, errf(http.StatusUnauthorized, "UNAUTHENTICATED", "Authentication required")
	}
	token := strings.TrimSpace(strings.TrimPrefix(hdr, "Bearer "))
	claims, err := a.JWT.ParseAt(token, a.now())
	if err != nil || claims.Type != "access" || claims.Sid == "" {
		return nil, errf(http.StatusUnauthorized, "UNAUTHENTICATED", "Invalid or expired access token")
	}
	sess, err := a.Store.GetSession(r.Context(), claims.Sid)
	if err != nil || sess.UserID != claims.Sub {
		return nil, errf(http.StatusUnauthorized, "SESSION_EXPIRED", "Session expired")
	}
	now := a.now()
	if sess.RevokedAt != nil || !sess.ExpiresAt.After(now) {
		return nil, errf(http.StatusUnauthorized, "SESSION_EXPIRED", "Session expired")
	}
	user, err := a.Store.GetUserByID(r.Context(), claims.Sub)
	if err != nil {
		return nil, errf(http.StatusUnauthorized, "UNAUTHENTICATED", "Invalid session")
	}
	if user.Status == "suspended" {
		return nil, errf(http.StatusForbidden, "FORBIDDEN", "Account is not active")
	}
	ac := &authContext{User: user, Session: sess, Claims: claims, AuthTime: time.Unix(claims.AuthTime, 0).UTC()}
	if claims.AuthTime == 0 {
		ac.AuthTime = sess.AuthTime
	}
	return ac, nil
}

func (a *App) requireAuth(w http.ResponseWriter, r *http.Request) (*authContext, bool) {
	ac, e := a.authenticate(r)
	if e != nil {
		a.writeError(w, r, e)
		return nil, false
	}
	if e := a.generalRateLimit(w, r, ac.User.ID); e != nil {
		a.writeError(w, r, e)
		return nil, false
	}
	return ac, true
}

func (a *App) requireActive(w http.ResponseWriter, r *http.Request, ac *authContext) bool {
	if ac.User.Status != "active" {
		a.writeError(w, r, errf(http.StatusForbidden, "APPROVAL_REQUIRED", "Account approval is required"))
		return false
	}
	return true
}

func (a *App) requireAdmin(w http.ResponseWriter, r *http.Request, ac *authContext) bool {
	if ac.User.Role != "admin" {
		a.writeError(w, r, errf(http.StatusForbidden, "ADMIN_ONLY", "Administrator role required"))
		return false
	}
	if ac.User.Status != "active" {
		a.writeError(w, r, errf(http.StatusForbidden, "APPROVAL_REQUIRED", "Account approval is required"))
		return false
	}
	return true
}

func (a *App) requireFreshStepUp(w http.ResponseWriter, r *http.Request, ac *authContext) bool {
	now := a.now()
	if ac.AuthTime.IsZero() || now.Sub(ac.AuthTime) > a.Cfg.StepUpMaxAge() || now.Before(ac.AuthTime.Add(-time.Minute)) {
		a.writeError(w, r, errf(http.StatusForbidden, "STEP_UP_REQUIRED", "Fresh step-up confirmation is required"))
		return false
	}
	return true
}

func (a *App) requireStepUp(w http.ResponseWriter, r *http.Request, ac *authContext, confirm bool) bool {
	if ac.User.Role != "admin" || ac.User.Status != "active" {
		a.writeError(w, r, errf(http.StatusForbidden, "ADMIN_ONLY", "Administrator role required"))
		return false
	}
	if !confirm {
		a.writeError(w, r, errf(http.StatusForbidden, "STEP_UP_REQUIRED", "Fresh step-up confirmation is required"))
		return false
	}
	return a.requireFreshStepUp(w, r, ac)
}

// issueSession создаёт сессию, refresh-токен, access JWT и возвращает тело SessionResponse.
func (a *App) issueSession(ctx context.Context, r *http.Request, user *store.User) (map[string]any, string, *apiError) {
	now := a.now()
	sid := newID()
	csrfToken, err := cpsec.RandomToken(24)
	if err != nil {
		return nil, "", errf(500, "INTERNAL_ERROR", "Internal error")
	}
	refreshJTI := newID()
	refreshExp := now.Add(a.Cfg.RefreshTTL())
	refreshClaims := auth.Claims{Sub: user.ID, Sid: sid, FamilyID: sid, Type: "refresh", JTI: refreshJTI, Iat: now.Unix(), Exp: refreshExp.Unix()}
	refreshToken, err := a.JWT.Sign(refreshClaims)
	if err != nil {
		return nil, "", errf(500, "INTERNAL_ERROR", "Internal error")
	}
	sess := &store.Session{
		ID: sid, UserID: user.ID, FamilyID: sid,
		CSRFHash: cpsec.HashToken("csrf", csrfToken),
		AuthTime: now, ExpiresAt: refreshExp,
		IP: clientIP(r), UserAgent: r.UserAgent(),
		CreatedAt: now, LastSeenAt: &now,
	}
	rt := &store.RefreshToken{
		JTIHash:   cpsec.HashToken("refresh_jti", refreshJTI),
		SessionID: sid, FamilyID: sid, UserID: user.ID,
		ExpiresAt: refreshExp, CreatedAt: now,
	}
	if err := a.Store.CreateSessionWithRefresh(ctx, sess, rt); err != nil {
		return nil, "", errf(500, "INTERNAL_ERROR", "Internal error")
	}
	_ = a.Store.UpdateUserLogin(ctx, user.ID, now)
	user.LastLoginAt = &now
	access, e := a.signAccess(user, sid, now)
	if e != nil {
		return nil, "", e
	}
	body := map[string]any{
		"access_token": access,
		"token_type":   "Bearer",
		"expires_in":   int(a.Cfg.AccessTTL().Seconds()),
		"csrf_token":   csrfToken,
		"user":         a.userJSON(ctx, user),
	}
	return body, refreshToken, nil
}

func (a *App) signAccess(user *store.User, sid string, authTime time.Time) (string, *apiError) {
	now := a.now()
	claims := auth.Claims{
		Sub: user.ID, Role: user.Role, Sid: sid, AuthTime: authTime.Unix(),
		Type: "access", JTI: newID(), Iat: now.Unix(), Exp: now.Add(a.Cfg.AccessTTL()).Unix(),
	}
	tok, err := a.JWT.Sign(claims)
	if err != nil {
		return "", errf(500, "INTERNAL_ERROR", "Internal error")
	}
	return tok, nil
}

// --- register/login ---

type registerRequest struct {
	Login            string `json:"login"`
	Password         string `json:"password"`
	Note             string `json:"note"`
	TelegramUsername string `json:"telegram_username"`
	TelegramUserID   string `json:"telegram_user_id"`
}

func (a *App) handleRegister(w http.ResponseWriter, r *http.Request) {
	if ok, retry := a.allowRate("register:ip:"+clientIP(r), a.Cfg.Settings.RegistrationPerIPPerHour, time.Hour); !ok {
		a.writeError(w, r, rateError(retry))
		return
	}
	var req registerRequest
	if _, e := decodeJSONBody(r, &req, false); e != nil {
		a.writeError(w, r, e)
		return
	}
	if !loginRe.MatchString(req.Login) {
		a.writeError(w, r, badRequest("login must be 3..64 chars of [a-zA-Z0-9._-]"))
		return
	}
	if err := cpsec.ValidatePasswordPolicy(req.Password); err != nil {
		a.writeError(w, r, badRequest(err.Error()))
		return
	}
	if len(req.Note) > 500 || len(req.TelegramUsername) > 64 {
		a.writeError(w, r, badRequest("field too long"))
		return
	}
	if req.TelegramUserID != "" && !digitsRe.MatchString(req.TelegramUserID) {
		a.writeError(w, r, badRequest("telegram_user_id must be numeric"))
		return
	}
	ctx := r.Context()
	pending, err := a.Store.CountPendingRegistrations(ctx)
	if err != nil {
		a.writeError(w, r, errf(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if pending >= a.Cfg.Settings.PendingRegistrationLimit {
		a.writeError(w, r, rateError(3600))
		return
	}
	if _, err := a.Store.GetUserByLogin(ctx, req.Login); err == nil {
		a.writeError(w, r, errf(http.StatusConflict, "USERNAME_TAKEN", "Login is already taken"))
		return
	} else if !errors.Is(err, store.ErrNotFound) {
		a.writeError(w, r, errf(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if req.TelegramUserID != "" {
		if _, err := a.Store.GetUserByTelegramID(ctx, req.TelegramUserID); err == nil {
			a.writeError(w, r, errf(http.StatusConflict, "TELEGRAM_ALREADY_LINKED", "Telegram ID is already linked"))
			return
		}
	}
	hash, err := cpsec.HashPassword(req.Password, a.argonParams())
	if err != nil {
		a.writeError(w, r, errf(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	now := a.now()
	user := &store.User{
		ID: newID(), Login: req.Login, PasswordHash: hash, Role: "user", Status: "pending_approval",
		Revision: 1, CreatedAt: now, UpdatedAt: now,
	}
	var note, tgUser, tgID *string
	if req.Note != "" {
		note = &req.Note
	}
	if req.TelegramUsername != "" {
		tgUser = &req.TelegramUsername
	}
	if req.TelegramUserID != "" {
		tgID = &req.TelegramUserID
	}
	reg := &store.Registration{
		ID: newID(), UserID: user.ID, Login: req.Login, Note: note,
		TelegramUsername: tgUser, TelegramUserID: tgID,
		Status: "pending", SubmittedAt: now, BootstrapStatus: "not_started",
	}
	if err := a.Store.RegisterUser(ctx, user, reg); err != nil {
		if errors.Is(err, store.ErrConflict) {
			a.writeError(w, r, errf(http.StatusConflict, "USERNAME_TAKEN", "Login is already taken"))
			return
		}
		a.writeError(w, r, errf(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	a.enqueueAdminNotification(ctx, adminNotificationInput{
		Kind:           adminNotifRegistrationNew,
		UserID:         user.ID,
		RegistrationID: reg.ID,
		Login:          user.Login,
		Payload: map[string]any{
			"note":              req.Note,
			"telegram_username": req.TelegramUsername,
			"telegram_user_id":  req.TelegramUserID,
		},
	})
	a.audit(ctx, r, nil, "auth.register", "user", user.ID, "", "success", auditMeta{"login": req.Login})
	setNoStore(w)
	writeJSON(w, http.StatusCreated, map[string]any{
		"user_id":      user.ID,
		"login":        user.Login,
		"status":       user.Status,
		"registration": registrationJSON(reg),
	})
}

func (a *App) handleLogin(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if ok, retry := a.allowRate("auth:ip:"+ip, a.Cfg.Settings.AuthAttemptsPerIPPerMinute, time.Minute); !ok {
		a.writeError(w, r, rateError(retry))
		return
	}
	var req struct {
		Login    string `json:"login"`
		Password string `json:"password"`
	}
	if _, e := decodeJSONBody(r, &req, false); e != nil {
		a.writeError(w, r, e)
		return
	}
	if req.Login == "" || req.Password == "" {
		a.writeError(w, r, badRequest("login and password are required"))
		return
	}
	if ok, retry := a.allowRate("auth:login:"+strings.ToLower(req.Login), a.Cfg.Settings.AuthAttemptsPerLoginPerMin, time.Minute); !ok {
		a.writeError(w, r, rateError(retry))
		return
	}
	ctx := r.Context()
	user, err := a.Store.GetUserByLogin(ctx, req.Login)
	if err != nil {
		a.audit(ctx, r, nil, "auth.login", "user", req.Login, "", "denied", auditMeta{"reason": "invalid_credentials"})
		a.writeError(w, r, errf(http.StatusUnauthorized, "INVALID_CREDENTIALS", "Invalid login or password"))
		return
	}
	valid, verr := cpsec.VerifyPassword(req.Password, user.PasswordHash)
	if verr != nil || !valid {
		a.audit(ctx, r, nil, "auth.login", "user", user.ID, "", "denied", auditMeta{"reason": "invalid_credentials"})
		a.writeError(w, r, errf(http.StatusUnauthorized, "INVALID_CREDENTIALS", "Invalid login or password"))
		return
	}
	if user.Status == "rejected" || user.Status == "suspended" {
		a.audit(ctx, r, nil, "auth.login", "user", user.ID, "", "denied", auditMeta{"reason": user.Status})
		a.writeError(w, r, errf(http.StatusForbidden, "FORBIDDEN", "Account is not active"))
		return
	}
	body, refresh, e := a.issueSession(ctx, r, user)
	if e != nil {
		a.writeError(w, r, e)
		return
	}
	a.setRefreshCookie(w, refresh, a.Cfg.RefreshTTL())
	a.setCSRFCookie(w, sessionCSRFToken(body), a.Cfg.RefreshTTL())
	setNoStore(w)
	a.audit(ctx, r, &authContext{User: user}, "auth.login", "session", user.ID, "", "success", nil)
	writeJSON(w, http.StatusOK, body)
}

func (a *App) refreshCookie(r *http.Request) (string, bool) {
	c, err := r.Cookie(refreshCookieName)
	if err != nil || c.Value == "" {
		return "", false
	}
	return c.Value, true
}

func (a *App) handleRefresh(w http.ResponseWriter, r *http.Request) {
	if e := a.checkCookieOrigin(r); e != nil {
		a.writeError(w, r, e)
		return
	}
	tokenStr, ok := a.refreshCookie(r)
	if !ok {
		a.writeError(w, r, errf(http.StatusUnauthorized, "SESSION_EXPIRED", "Refresh cookie is missing"))
		return
	}
	now := a.now()
	claims, err := a.JWT.ParseAt(tokenStr, now)
	if err != nil || claims.Type != "refresh" || claims.Sid == "" {
		a.clearRefreshCookie(w)
		a.writeError(w, r, errf(http.StatusUnauthorized, "SESSION_EXPIRED", "Invalid refresh token"))
		return
	}
	ctx := r.Context()
	sess, err := a.Store.GetSession(ctx, claims.Sid)
	if err != nil {
		a.clearRefreshCookie(w)
		a.writeError(w, r, errf(http.StatusUnauthorized, "SESSION_EXPIRED", "Session expired"))
		return
	}
	csrf := r.Header.Get("X-CSRF-Token")
	if csrf == "" || cpsec.HashToken("csrf", csrf) != sess.CSRFHash {
		a.writeError(w, r, errf(http.StatusForbidden, "FORBIDDEN", "Invalid CSRF token"))
		return
	}
	if sess.RevokedAt != nil || !sess.ExpiresAt.After(now) {
		a.clearRefreshCookie(w)
		a.writeError(w, r, errf(http.StatusUnauthorized, "SESSION_EXPIRED", "Session expired"))
		return
	}
	rt, err := a.Store.GetRefreshToken(ctx, cpsec.HashToken("refresh_jti", claims.JTI))
	if err != nil {
		a.clearRefreshCookie(w)
		a.writeError(w, r, errf(http.StatusUnauthorized, "SESSION_EXPIRED", "Refresh token not found"))
		return
	}
	if rt.UsedAt != nil || rt.RevokedAt != nil || rt.SessionID != sess.ID || rt.UserID != sess.UserID || !rt.ExpiresAt.After(now) {
		// reuse detection: отзываем всё семейство сессий
		_, _ = a.Store.RevokeFamily(ctx, rt.FamilyID, now)
		a.clearRefreshCookie(w)
		a.audit(ctx, r, nil, "auth.refresh_reuse", "session", sess.ID, "", "denied", auditMeta{"user_id": sess.UserID})
		a.writeError(w, r, errf(http.StatusUnauthorized, "SESSION_EXPIRED", "Refresh token reuse detected; session family revoked"))
		return
	}
	user, err := a.Store.GetUserByID(ctx, sess.UserID)
	if err != nil {
		a.writeError(w, r, errf(http.StatusUnauthorized, "SESSION_EXPIRED", "User not found"))
		return
	}
	if user.Status == "rejected" || user.Status == "suspended" {
		a.writeError(w, r, errf(http.StatusForbidden, "FORBIDDEN", "Account is not active"))
		return
	}
	marked, err := a.Store.MarkRefreshTokenUsed(ctx, rt.JTIHash, now)
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if !marked {
		_, _ = a.Store.RevokeFamily(ctx, rt.FamilyID, now)
		a.clearRefreshCookie(w)
		a.writeError(w, r, errf(http.StatusUnauthorized, "SESSION_EXPIRED", "Refresh token reuse detected"))
		return
	}
	newJTI := newID()
	exp := now.Add(a.Cfg.RefreshTTL())
	newRT := &store.RefreshToken{JTIHash: cpsec.HashToken("refresh_jti", newJTI), SessionID: sess.ID, FamilyID: rt.FamilyID, UserID: user.ID, ExpiresAt: exp, CreatedAt: now}
	if err := a.Store.CreateRefreshToken(ctx, newRT); err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	newCSRF, err := cpsec.RandomToken(24)
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	_ = a.Store.UpdateSessionCSRF(ctx, sess.ID, cpsec.HashToken("csrf", newCSRF))
	refreshClaims := auth.Claims{Sub: user.ID, Sid: sess.ID, FamilyID: rt.FamilyID, Type: "refresh", JTI: newJTI, Iat: now.Unix(), Exp: exp.Unix()}
	newRefresh, err := a.JWT.Sign(refreshClaims)
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	access, e := a.signAccess(user, sess.ID, sess.AuthTime)
	if e != nil {
		a.writeError(w, r, e)
		return
	}
	a.setRefreshCookie(w, newRefresh, a.Cfg.RefreshTTL())
	a.setCSRFCookie(w, newCSRF, a.Cfg.RefreshTTL())
	setNoStore(w)
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": access,
		"token_type":   "Bearer",
		"expires_in":   int(a.Cfg.AccessTTL().Seconds()),
		"csrf_token":   newCSRF,
		"user":         a.userJSON(ctx, user),
	})
}

func (a *App) handleLogout(w http.ResponseWriter, r *http.Request) {
	if e := a.checkCookieOrigin(r); e != nil {
		a.writeError(w, r, e)
		return
	}
	tokenStr, ok := a.refreshCookie(r)
	if !ok {
		a.writeError(w, r, errf(http.StatusUnauthorized, "SESSION_EXPIRED", "Refresh cookie is missing"))
		return
	}
	now := a.now()
	claims, err := a.JWT.ParseAt(tokenStr, now)
	if err != nil || claims.Type != "refresh" || claims.Sid == "" {
		a.clearRefreshCookie(w)
		a.writeError(w, r, errf(http.StatusUnauthorized, "SESSION_EXPIRED", "Invalid refresh token"))
		return
	}
	ctx := r.Context()
	sess, err := a.Store.GetSession(ctx, claims.Sid)
	if err != nil {
		a.clearRefreshCookie(w)
		a.writeError(w, r, errf(http.StatusUnauthorized, "SESSION_EXPIRED", "Session expired"))
		return
	}
	csrf := r.Header.Get("X-CSRF-Token")
	if csrf == "" || cpsec.HashToken("csrf", csrf) != sess.CSRFHash {
		a.writeError(w, r, errf(http.StatusForbidden, "FORBIDDEN", "Invalid CSRF token"))
		return
	}
	revoked, _ := a.Store.RevokeFamily(ctx, sess.FamilyID, now)
	a.clearRefreshCookie(w)
	a.audit(ctx, r, &authContext{User: &store.User{ID: sess.UserID}}, "auth.logout", "session", sess.ID, "", "success", auditMeta{"revoked_sessions": revoked})
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) completeStepUp(w http.ResponseWriter, r *http.Request, ac *authContext, method string, authTime time.Time) {
	ctx := r.Context()
	now := a.now()
	if authTime.IsZero() {
		authTime = now
	}
	if ac.Session != nil && ac.Session.AuthTime.After(authTime) {
		authTime = ac.Session.AuthTime
	}
	if err := a.Store.UpdateSessionAuthTime(ctx, ac.Session.ID, authTime); err != nil {
		a.writeError(w, r, errf(http.StatusUnauthorized, "SESSION_EXPIRED", "Session expired"))
		return
	}
	access, e := a.signAccess(ac.User, ac.Session.ID, authTime)
	if e != nil {
		a.writeError(w, r, e)
		return
	}
	a.audit(ctx, r, ac, "auth.step_up", "user", ac.User.ID, "", "success", auditMeta{"method": method})
	setNoStore(w)
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": access,
		"token_type":   "Bearer",
		"expires_in":   int(a.Cfg.AccessTTL().Seconds()),
		"auth_time":    fmtTS(authTime),
	})
}

func (a *App) handleStepUp(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireActive(w, r, ac) {
		return
	}
	if ok, retry := a.allowRate("stepup:user:"+ac.User.ID, 10, time.Minute); !ok {
		a.writeError(w, r, rateError(retry))
		return
	}
	var req struct {
		Method      string         `json:"method"`
		Password    string         `json:"password"`
		ChallengeID string         `json:"challenge_id"`
		Code        string         `json:"code"`
		Credential  map[string]any `json:"credential"`
	}
	if _, e := decodeJSONBody(r, &req, false); e != nil {
		a.writeError(w, r, e)
		return
	}
	ctx := r.Context()
	now := a.now()
	authTime := now
	switch req.Method {
	case "password":
		if req.Password == "" {
			a.writeError(w, r, badRequest("password is required"))
			return
		}
		valid, err := cpsec.VerifyPassword(req.Password, ac.User.PasswordHash)
		if err != nil || !valid {
			a.audit(ctx, r, ac, "auth.step_up", "user", ac.User.ID, "", "denied", auditMeta{"method": "password"})
			a.writeError(w, r, errf(http.StatusUnauthorized, "INVALID_CREDENTIALS", "Invalid credentials"))
			return
		}
	case "passkey":
		if req.ChallengeID == "" || req.Credential == nil {
			a.writeError(w, r, badRequest("challenge_id and credential are required"))
			return
		}
		ch, err := a.Store.GetPasskeyChallenge(ctx, req.ChallengeID)
		if err != nil || ch.UsedAt != nil || !ch.ExpiresAt.After(now) || (ch.Kind != "login" && ch.Kind != "stepup") {
			a.writeError(w, r, errf(http.StatusUnauthorized, "INVALID_CREDENTIALS", "Invalid passkey challenge"))
			return
		}
		if ch.UserID != nil && *ch.UserID != ac.User.ID {
			a.writeError(w, r, errf(http.StatusUnauthorized, "INVALID_CREDENTIALS", "Invalid passkey challenge"))
			return
		}
		credID, _ := req.Credential["id"].(string)
		pk, err := a.Store.GetPasskeyByCredentialID(ctx, credID)
		if err != nil || pk.UserID != ac.User.ID {
			a.writeError(w, r, errf(http.StatusUnauthorized, "INVALID_CREDENTIALS", "Invalid passkey"))
			return
		}
		newCount, err := auth.VerifyAssertion(a.Cfg.WebAuthnRPID, a.publicOrigin(), ch.Challenge, pk.PublicKey, pk.SignCount, req.Credential)
		if err != nil {
			a.writeError(w, r, errf(http.StatusUnauthorized, "INVALID_CREDENTIALS", "Passkey verification failed"))
			return
		}
		used, _ := a.Store.MarkPasskeyChallengeUsed(ctx, ch.ID, now)
		if !used {
			a.writeError(w, r, errf(http.StatusUnauthorized, "INVALID_CREDENTIALS", "Challenge already used"))
			return
		}
		_ = a.Store.UpdatePasskeyUsage(ctx, pk.ID, newCount, now)
	case "telegram_otp":
		if strings.TrimSpace(req.ChallengeID) == "" || strings.TrimSpace(req.Code) == "" {
			a.writeError(w, r, badRequest("challenge_id and code are required"))
			return
		}
		ch, err := a.Store.GetStepUpChallenge(ctx, req.ChallengeID)
		if err != nil || ch.UserID != ac.User.ID || ch.SessionID != ac.Session.ID {
			a.audit(ctx, r, ac, "auth.step_up", "user", ac.User.ID, "", "denied", auditMeta{"method": "telegram_otp", "reason": "invalid_challenge"})
			a.writeError(w, r, errf(http.StatusUnauthorized, "INVALID_CODE", "Invalid or expired code"))
			return
		}
		if ch.Status != "pending" || !ch.ExpiresAt.After(now) {
			if ch.Status == "pending" && !ch.ExpiresAt.After(now) {
				_ = a.expireStepUpChallenges(ctx, now)
			}
			a.audit(ctx, r, ac, "auth.step_up", "user", ac.User.ID, "", "denied", auditMeta{"method": "telegram_otp", "reason": "expired"})
			a.writeError(w, r, errf(http.StatusUnauthorized, "INVALID_CODE", "Invalid or expired code"))
			return
		}
		code := sanitizeStepUpCode(req.Code)
		expected := a.stepUpCodeHash(ch.ID, code)
		if code == "" || subtle.ConstantTimeCompare([]byte(expected), []byte(ch.CodeHash)) != 1 {
			_, failed, _, rerr := a.Store.RecordStepUpFailure(ctx, ch.ID, now, stepUpMaxAttempts)
			if rerr == nil && failed {
				a.notifyStepUpFailure(ctx, ch, now)
			}
			a.audit(ctx, r, ac, "auth.step_up", "user", ac.User.ID, "", "denied", auditMeta{"method": "telegram_otp", "reason": "invalid_code"})
			a.writeError(w, r, errf(http.StatusUnauthorized, "INVALID_CODE", "Invalid or expired code"))
			return
		}
		wasPending := ch.Status == "pending"
		consumedAt, consumed, cerr := a.Store.ConsumeStepUpChallenge(ctx, ch.ID, false, now)
		if cerr != nil || !consumed {
			a.writeError(w, r, errf(http.StatusUnauthorized, "INVALID_CODE", "Invalid or expired code"))
			return
		}
		if wasPending {
			a.notifyStepUpSuccess(ctx, ch, now)
		}
		authTime = consumedAt
	case "telegram_confirm":
		if strings.TrimSpace(req.ChallengeID) == "" {
			a.writeError(w, r, badRequest("challenge_id is required"))
			return
		}
		ch, err := a.Store.GetStepUpChallenge(ctx, req.ChallengeID)
		if err != nil || ch.UserID != ac.User.ID || ch.SessionID != ac.Session.ID {
			a.writeError(w, r, errf(http.StatusUnauthorized, "INVALID_CODE", "Invalid or expired confirmation"))
			return
		}
		if ch.Status != "confirmed" && ch.Status != "consumed" {
			a.writeError(w, r, errf(http.StatusUnauthorized, "INVALID_CODE", "Confirmation is not approved yet"))
			return
		}
		consumedAt, consumed, cerr := a.Store.ConsumeStepUpChallenge(ctx, ch.ID, true, now)
		if cerr != nil || !consumed {
			a.writeError(w, r, errf(http.StatusUnauthorized, "INVALID_CODE", "Confirmation expired"))
			return
		}
		authTime = consumedAt
	default:
		a.writeError(w, r, badRequest("method must be password, passkey, telegram_otp or telegram_confirm"))
		return
	}
	a.completeStepUp(w, r, ac, req.Method, authTime)
}

// --- Telegram ---

func (a *App) handleTelegramInitData(w http.ResponseWriter, r *http.Request) {
	if ok, retry := a.allowRate("auth:ip:"+clientIP(r), a.Cfg.Settings.AuthAttemptsPerIPPerMinute, time.Minute); !ok {
		a.writeError(w, r, rateError(retry))
		return
	}
	var req struct {
		InitData string `json:"init_data"`
	}
	if _, e := decodeJSONBody(r, &req, false); e != nil {
		a.writeError(w, r, e)
		return
	}
	now := a.now()
	init, err := auth.ValidateInitData(req.InitData, a.Cfg.TelegramBotToken, now, a.Cfg.AuthDateMaxAge())
	if err != nil {
		a.writeError(w, r, errf(http.StatusUnauthorized, "INVALID_INIT_DATA", "Telegram initData is invalid or expired"))
		return
	}
	ctx := r.Context()
	user, err := a.Store.GetUserByTelegramID(ctx, strconv.FormatInt(init.User.ID, 10))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			a.writeError(w, r, errf(http.StatusConflict, "TELEGRAM_NOT_LINKED", "Telegram account is not linked"))
			return
		}
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if user.Status == "rejected" || user.Status == "suspended" {
		a.writeError(w, r, errf(http.StatusForbidden, "FORBIDDEN", "Account is not active"))
		return
	}
	// initData потребляется только успешным входом: неуспешная проверка
	// (например, TELEGRAM_NOT_LINKED) не должна сжигать initData перед
	// последующей привязкой по коду в том же открытом Mini App.
	reused, uerr := a.Store.UseInitData(ctx, cpsec.HashToken("telegram_init_data", req.InitData), now.Add(a.Cfg.AuthDateMaxAge()), now)
	if uerr != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if reused {
		a.writeError(w, r, errf(http.StatusUnauthorized, "INVALID_INIT_DATA", "Telegram initData was already used"))
		return
	}
	body, refresh, e := a.issueSession(ctx, r, user)
	if e != nil {
		a.writeError(w, r, e)
		return
	}
	a.setRefreshCookie(w, refresh, a.Cfg.RefreshTTL())
	a.setCSRFCookie(w, sessionCSRFToken(body), a.Cfg.RefreshTTL())
	setNoStore(w)
	a.audit(ctx, r, &authContext{User: user}, "auth.telegram_login", "session", user.ID, "", "success", auditMeta{"telegram_user_id": user.TelegramUserID})
	writeJSON(w, http.StatusOK, body)
}

func (a *App) handleTelegramLink(w http.ResponseWriter, r *http.Request) {
	if ok, retry := a.allowRate("auth:ip:"+clientIP(r), a.Cfg.Settings.AuthAttemptsPerIPPerMinute, time.Minute); !ok {
		a.writeError(w, r, rateError(retry))
		return
	}
	var req struct {
		InitData string `json:"init_data"`
		Code     string `json:"code"`
	}
	if _, e := decodeJSONBody(r, &req, false); e != nil {
		a.writeError(w, r, e)
		return
	}
	if len(req.Code) < 6 || len(req.Code) > 64 {
		a.writeError(w, r, badRequest("invalid code"))
		return
	}
	now := a.now()
	init, err := auth.ValidateInitData(req.InitData, a.Cfg.TelegramBotToken, now, a.Cfg.AuthDateMaxAge())
	if err != nil {
		a.writeError(w, r, errf(http.StatusUnauthorized, "INVALID_INIT_DATA", "Telegram initData is invalid or expired"))
		return
	}
	ctx := r.Context()
	code, ok, err := a.Store.ConsumeOneTimeCodeAnyUser(ctx, "telegram_link", cpsec.HashToken("telegram_link", req.Code), now)
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if !ok {
		a.writeError(w, r, errf(http.StatusUnauthorized, "INVALID_CODE", "Invalid or expired code"))
		return
	}
	owner, err := a.Store.GetUserByID(ctx, code.UserID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			a.writeError(w, r, errf(http.StatusNotFound, "USER_NOT_FOUND", "User not found"))
			return
		}
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if owner.Status == "rejected" || owner.Status == "suspended" {
		a.writeError(w, r, errf(http.StatusForbidden, "FORBIDDEN", "Account is not active"))
		return
	}
	tgID := strconv.FormatInt(init.User.ID, 10)
	if existing, err := a.Store.GetUserByTelegramID(ctx, tgID); err == nil && existing.ID != code.UserID {
		a.writeError(w, r, errf(http.StatusConflict, "TELEGRAM_ALREADY_LINKED", "Telegram ID is already linked to another account"))
		return
	}
	// initData потребляется только после проверки кода: опечатка в коде не
	// сжигает свежий initData, а успешная привязка сразу выдаёт сессию.
	reused, uerr := a.Store.UseInitData(ctx, cpsec.HashToken("telegram_init_data", req.InitData), now.Add(a.Cfg.AuthDateMaxAge()), now)
	if uerr != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if reused {
		a.writeError(w, r, errf(http.StatusUnauthorized, "INVALID_INIT_DATA", "Telegram initData was already used"))
		return
	}
	username := init.User.Username
	if err := a.Store.LinkTelegram(ctx, code.UserID, tgID, username, now); err != nil {
		if errors.Is(err, store.ErrConflict) {
			a.writeError(w, r, errf(http.StatusConflict, "TELEGRAM_ALREADY_LINKED", "Telegram ID is already linked to another account"))
			return
		}
		if errors.Is(err, store.ErrNotFound) {
			a.writeError(w, r, errf(http.StatusNotFound, "USER_NOT_FOUND", "User not found"))
			return
		}
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	a.audit(ctx, r, &authContext{User: owner}, "auth.telegram_link", "user", code.UserID, "", "success", auditMeta{"telegram_user_id": tgID})
	updated, err := a.Store.GetUserByID(ctx, code.UserID)
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	body, refresh, issueErr := a.issueSession(ctx, r, updated)
	if issueErr != nil {
		a.writeError(w, r, issueErr)
		return
	}
	a.setRefreshCookie(w, refresh, a.Cfg.RefreshTTL())
	a.setCSRFCookie(w, sessionCSRFToken(body), a.Cfg.RefreshTTL())
	setNoStore(w)
	writeJSON(w, http.StatusOK, map[string]any{
		"user_id":           code.UserID,
		"linked":            true,
		"telegram_user_id":  tgID,
		"telegram_username": username,
		"linked_at":         fmtTS(now),
		"session":           body,
	})
}

// --- password recovery ---

func (a *App) handlePasswordForgot(w http.ResponseWriter, r *http.Request) {
	if ok, retry := a.allowRate("forgot:ip:"+clientIP(r), a.Cfg.Settings.AuthAttemptsPerIPPerMinute, time.Minute); !ok {
		a.writeError(w, r, rateError(retry))
		return
	}
	var req struct {
		Login   string `json:"login"`
		Channel string `json:"channel"`
	}
	if _, e := decodeJSONBody(r, &req, false); e != nil {
		a.writeError(w, r, e)
		return
	}
	if req.Login == "" || (req.Channel != "telegram_bot" && req.Channel != "admin") {
		a.writeError(w, r, badRequest("login and channel (telegram_bot|admin) are required"))
		return
	}
	ctx := r.Context()
	now := a.now()
	reqID := newID()
	user, err := a.Store.GetUserByLogin(ctx, req.Login)
	if err == nil {
		switch req.Channel {
		case "telegram_bot":
			if user.TelegramUserID != nil {
				if tgID, perr := strconv.ParseInt(*user.TelegramUserID, 10, 64); perr == nil {
					codeCreated := false
					if a.Cfg.TelegramBot.Delivery == "poll" {
						codeCreated = a.enqueueTelegramRecovery(ctx, user, tgID, now)
					} else {
						code, cerr := cpsec.RandomCode(10)
						if cerr == nil {
							ttl := time.Duration(a.Cfg.Settings.OTPTTLMinutes) * time.Minute
							oc := &store.OneTimeCode{ID: newID(), UserID: user.ID, Purpose: "password_reset", CodeHash: cpsec.HashToken("password_reset:"+user.ID, code), ExpiresAt: now.Add(ttl), CreatedAt: now}
							if a.Store.CreateOneTimeCode(ctx, oc) == nil {
								codeCreated = true
								if err := a.Notifier.SendRecoveryCode(ctx, tgID, code, ttl); err != nil {
									a.Log.Warn("telegram recovery code delivery failed", "user_id", user.ID, "error", err.Error())
								}
							}
						}
					}
					if codeCreated {
						a.enqueueAdminNotification(ctx, adminNotificationInput{
							Kind:   adminNotifRecoveryOTPSent,
							UserID: user.ID,
							Login:  user.Login,
							Payload: map[string]any{
								"channel":          "telegram_bot",
								"telegram_user_id": *user.TelegramUserID,
							},
							TTL: time.Hour,
						})
					}
				}
			}
		case "admin":
			if err := a.Store.CreateRecoveryRequest(ctx, &store.RecoveryRequest{ID: reqID, Login: req.Login, UserID: &user.ID, Channel: "admin", Status: "pending", CreatedAt: now}); err == nil {
				a.enqueueAdminNotification(ctx, adminNotificationInput{
					Kind:              adminNotifPasswordResetRequest,
					UserID:            user.ID,
					RecoveryRequestID: reqID,
					Login:             user.Login,
					TTL:               defaultAdminNotificationLifetime,
				})
			}
		}
	} else if req.Channel == "admin" {
		_ = a.Store.CreateRecoveryRequest(ctx, &store.RecoveryRequest{ID: reqID, Login: req.Login, Channel: "admin", Status: "pending", CreatedAt: now})
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"request_id": reqID,
		"channel":    req.Channel,
		"message":    "If the account exists, a recovery code will be delivered",
	})
}

func (a *App) handlePasswordReset(w http.ResponseWriter, r *http.Request) {
	if ok, retry := a.allowRate("reset:ip:"+clientIP(r), a.Cfg.Settings.AuthAttemptsPerIPPerMinute, time.Minute); !ok {
		a.writeError(w, r, rateError(retry))
		return
	}
	var req struct {
		Login       string `json:"login"`
		Code        string `json:"code"`
		NewPassword string `json:"new_password"`
	}
	if _, e := decodeJSONBody(r, &req, false); e != nil {
		a.writeError(w, r, e)
		return
	}
	if req.Login == "" || req.Code == "" {
		a.writeError(w, r, badRequest("login and code are required"))
		return
	}
	if err := cpsec.ValidatePasswordPolicy(req.NewPassword); err != nil {
		a.writeError(w, r, badRequest("new_password must be 6..256 characters with at least one letter and one digit"))
		return
	}
	ctx := r.Context()
	now := a.now()
	user, err := a.Store.GetUserByLogin(ctx, req.Login)
	if err != nil {
		a.writeError(w, r, errf(http.StatusUnauthorized, "INVALID_CODE", "Invalid or expired code"))
		return
	}
	consumed, err := a.Store.ConsumeOneTimeCode(ctx, user.ID, "password_reset", cpsec.HashToken("password_reset:"+user.ID, req.Code), now)
	if err != nil || !consumed {
		a.writeError(w, r, errf(http.StatusUnauthorized, "INVALID_CODE", "Invalid or expired code"))
		return
	}
	hash, err := cpsec.HashPassword(req.NewPassword, a.argonParams())
	if err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	oldRev := user.Revision
	user.PasswordHash = hash
	user.Revision++
	user.UpdatedAt = now
	if err := a.Store.UpdateUser(ctx, user, oldRev); err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	revoked, _ := a.Store.RevokeAllUserSessions(ctx, user.ID, now)
	a.audit(ctx, r, &authContext{User: user}, "auth.password_reset", "user", user.ID, "", "success", auditMeta{"sessions_revoked": revoked})
	setNoStore(w)
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "sessions_revoked": revoked})
}
