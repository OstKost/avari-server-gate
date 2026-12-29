package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	authcore "avari-control-plane/internal/auth"
	"avari-control-plane/internal/cpsec"
	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
)

const refreshCookieName = "avari_refresh"

var loginRe = regexp.MustCompile(`^[a-zA-Z0-9._-]{3,64}$`)
var digitsRe = regexp.MustCompile(`^[0-9]{1,32}$`)

func (s *Service) PublicOrigin() string {
	return strings.TrimRight(s.Cfg.PublicBaseURL, "/")
}

func (s *Service) SetRefreshCookie(w http.ResponseWriter, token string, ttl time.Duration) {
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

func (s *Service) ClearRefreshCookie(w http.ResponseWriter) {
	httpapi.ClearCSRFCookie(w)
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

func (s *Service) authenticate(r *http.Request) (*shared.AuthContext, *httpapi.Error) {
	hdr := r.Header.Get("Authorization")
	if !strings.HasPrefix(hdr, "Bearer ") {
		return nil, httpapi.ErrF(http.StatusUnauthorized, "UNAUTHENTICATED", "Authentication required")
	}
	token := strings.TrimSpace(strings.TrimPrefix(hdr, "Bearer "))
	claims, err := s.JWT.ParseAt(token, s.Now())
	if err != nil || claims.Type != "access" || claims.Sid == "" {
		return nil, httpapi.ErrF(http.StatusUnauthorized, "UNAUTHENTICATED", "Invalid or expired access token")
	}
	sess, err := s.DB().GetSession(r.Context(), claims.Sid)
	if err != nil || sess.UserID != claims.Sub {
		return nil, httpapi.ErrF(http.StatusUnauthorized, "SESSION_EXPIRED", "Session expired")
	}
	now := s.Now()
	if sess.RevokedAt != nil || !sess.ExpiresAt.After(now) {
		return nil, httpapi.ErrF(http.StatusUnauthorized, "SESSION_EXPIRED", "Session expired")
	}
	user, err := s.DB().GetUserByID(r.Context(), claims.Sub)
	if err != nil {
		return nil, httpapi.ErrF(http.StatusUnauthorized, "UNAUTHENTICATED", "Invalid session")
	}
	if user.Status == "suspended" {
		return nil, httpapi.ErrF(http.StatusForbidden, "FORBIDDEN", "Account is not active")
	}
	ac := &shared.AuthContext{User: user, Session: sess, Claims: claims, AuthTime: time.Unix(claims.AuthTime, 0).UTC()}
	if claims.AuthTime == 0 {
		ac.AuthTime = sess.AuthTime
	}
	return ac, nil
}

func (s *Service) RequireAuth(w http.ResponseWriter, r *http.Request) (*shared.AuthContext, bool) {
	ac, e := s.authenticate(r)
	if e != nil {
		httpapi.WriteError(w, r, e)
		return nil, false
	}
	if e := s.GeneralRateLimit(r, ac.User.ID); e != nil {
		httpapi.WriteError(w, r, e)
		return nil, false
	}
	return ac, true
}

func (s *Service) RequireActive(w http.ResponseWriter, r *http.Request, ac *shared.AuthContext) bool {
	if ac.User.Status != "active" {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "APPROVAL_REQUIRED", "Account approval is required"))
		return false
	}
	return true
}

func (s *Service) RequireAdmin(w http.ResponseWriter, r *http.Request, ac *shared.AuthContext) bool {
	if ac.User.Role != "admin" {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "ADMIN_ONLY", "Administrator role required"))
		return false
	}
	if ac.User.Status != "active" {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "APPROVAL_REQUIRED", "Account approval is required"))
		return false
	}
	return true
}

func (s *Service) RequireFreshStepUp(w http.ResponseWriter, r *http.Request, ac *shared.AuthContext) bool {
	now := s.Now()
	if ac.AuthTime.IsZero() || now.Sub(ac.AuthTime) > s.Cfg.StepUpMaxAge() || now.Before(ac.AuthTime.Add(-time.Minute)) {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "STEP_UP_REQUIRED", "Fresh step-up confirmation is required"))
		return false
	}
	return true
}

func (s *Service) RequireStepUp(w http.ResponseWriter, r *http.Request, ac *shared.AuthContext, confirm bool) bool {
	if ac.User.Role != "admin" || ac.User.Status != "active" {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "ADMIN_ONLY", "Administrator role required"))
		return false
	}
	if !confirm {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "STEP_UP_REQUIRED", "Fresh step-up confirmation is required"))
		return false
	}
	return s.RequireFreshStepUp(w, r, ac)
}

// issueSession создаёт сессию, refresh-токен, access JWT и возвращает тело SessionResponse.
func (s *Service) IssueSession(ctx context.Context, r *http.Request, user *store.User) (map[string]any, string, *httpapi.Error) {
	now := s.Now()
	sid := shared.NewID()
	csrfToken, err := cpsec.RandomToken(24)
	if err != nil {
		return nil, "", httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error")
	}
	refreshJTI := shared.NewID()
	refreshExp := now.Add(s.Cfg.RefreshTTL())
	refreshClaims := authcore.Claims{Sub: user.ID, Sid: sid, FamilyID: sid, Type: "refresh", JTI: refreshJTI, Iat: now.Unix(), Exp: refreshExp.Unix()}
	refreshToken, err := s.JWT.Sign(refreshClaims)
	if err != nil {
		return nil, "", httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error")
	}
	sess := &store.Session{
		ID: sid, UserID: user.ID, FamilyID: sid,
		CSRFHash: httpapi.HashCSRFToken(csrfToken),
		AuthTime: now, ExpiresAt: refreshExp,
		IP: httpapi.ClientIP(r), UserAgent: r.UserAgent(),
		CreatedAt: now, LastSeenAt: &now,
	}
	rt := &store.RefreshToken{
		JTIHash:   cpsec.HashToken("refresh_jti", refreshJTI),
		SessionID: sid, FamilyID: sid, UserID: user.ID,
		ExpiresAt: refreshExp, CreatedAt: now,
	}
	if err := s.DB().CreateSessionWithRefresh(ctx, sess, rt); err != nil {
		return nil, "", httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error")
	}
	_ = s.DB().UpdateUserLogin(ctx, user.ID, now)
	user.LastLoginAt = &now
	access, e := s.SignAccess(user, sid, now)
	if e != nil {
		return nil, "", e
	}
	body := map[string]any{
		"access_token": access,
		"token_type":   "Bearer",
		"expires_in":   int(s.Cfg.AccessTTL().Seconds()),
		"csrf_token":   csrfToken,
		"user":         s.UserJSON(ctx, user),
	}
	return body, refreshToken, nil
}

func (s *Service) SignAccess(user *store.User, sid string, authTime time.Time) (string, *httpapi.Error) {
	now := s.Now()
	claims := authcore.Claims{
		Sub: user.ID, Role: user.Role, Sid: sid, AuthTime: authTime.Unix(),
		Type: "access", JTI: shared.NewID(), Iat: now.Unix(), Exp: now.Add(s.Cfg.AccessTTL()).Unix(),
	}
	tok, err := s.JWT.Sign(claims)
	if err != nil {
		return "", httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error")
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

func (s *Service) handleRegister(w http.ResponseWriter, r *http.Request) {
	if ok, retry := s.AllowRate("register:ip:"+httpapi.ClientIP(r), s.Cfg.Settings.RegistrationPerIPPerHour, time.Hour); !ok {
		httpapi.WriteError(w, r, httpapi.RateError(retry))
		return
	}
	var req registerRequest
	if _, e := httpapi.DecodeJSONBody(r, &req, false); e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	if !loginRe.MatchString(req.Login) {
		httpapi.WriteError(w, r, httpapi.BadRequest("login must be 3..64 chars of [a-zA-Z0-9._-]"))
		return
	}
	if err := cpsec.ValidatePasswordPolicy(req.Password); err != nil {
		httpapi.WriteError(w, r, httpapi.BadRequest(err.Error()))
		return
	}
	if len(req.Note) > 500 || len(req.TelegramUsername) > 64 {
		httpapi.WriteError(w, r, httpapi.BadRequest("field too long"))
		return
	}
	if req.TelegramUserID != "" && !digitsRe.MatchString(req.TelegramUserID) {
		httpapi.WriteError(w, r, httpapi.BadRequest("telegram_user_id must be numeric"))
		return
	}
	ctx := r.Context()
	pending, err := s.DB().CountPendingRegistrations(ctx)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if pending >= s.Cfg.Settings.PendingRegistrationLimit {
		httpapi.WriteError(w, r, httpapi.RateError(3600))
		return
	}
	if _, err := s.DB().GetUserByLogin(ctx, req.Login); err == nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusConflict, "USERNAME_TAKEN", "Login is already taken"))
		return
	} else if !errors.Is(err, store.ErrNotFound) {
		httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if req.TelegramUserID != "" {
		if _, err := s.DB().GetUserByTelegramID(ctx, req.TelegramUserID); err == nil {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusConflict, "TELEGRAM_ALREADY_LINKED", "Telegram ID is already linked"))
			return
		}
	}
	hash, err := cpsec.HashPassword(req.Password, s.ArgonParams())
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	now := s.Now()
	user := &store.User{
		ID: shared.NewID(), Login: req.Login, PasswordHash: hash, Role: "user", Status: "pending_approval",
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
		ID: shared.NewID(), UserID: user.ID, Login: req.Login, Note: note,
		TelegramUsername: tgUser, TelegramUserID: tgID,
		Status: "pending", SubmittedAt: now, BootstrapStatus: "not_started",
	}
	if err := s.DB().RegisterUser(ctx, user, reg); err != nil {
		if errors.Is(err, store.ErrConflict) {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusConflict, "USERNAME_TAKEN", "Login is already taken"))
			return
		}
		httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	s.enqueueAdminNotification(ctx, shared.AdminNotificationInput{
		Kind:           shared.AdminNotifRegistrationNew,
		UserID:         user.ID,
		RegistrationID: reg.ID,
		Login:          user.Login,
		Payload: map[string]any{
			"note":              req.Note,
			"telegram_username": req.TelegramUsername,
			"telegram_user_id":  req.TelegramUserID,
		},
	})
	s.Audit(ctx, r, nil, "auth.register", "user", user.ID, "", "success", shared.AuditMeta{"login": req.Login})
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusCreated, map[string]any{
		"user_id":      user.ID,
		"login":        user.Login,
		"status":       user.Status,
		"registration": shared.RegistrationJSON(reg),
	})
}

func (s *Service) handleLogin(w http.ResponseWriter, r *http.Request) {
	ip := httpapi.ClientIP(r)
	if ok, retry := s.AllowRate("auth:ip:"+ip, s.Cfg.Settings.AuthAttemptsPerIPPerMinute, time.Minute); !ok {
		httpapi.WriteError(w, r, httpapi.RateError(retry))
		return
	}
	var req struct {
		Login    string `json:"login"`
		Password string `json:"password"`
	}
	if _, e := httpapi.DecodeJSONBody(r, &req, false); e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	if req.Login == "" || req.Password == "" {
		httpapi.WriteError(w, r, httpapi.BadRequest("login and password are required"))
		return
	}
	if ok, retry := s.AllowRate("auth:login:"+strings.ToLower(req.Login), s.Cfg.Settings.AuthAttemptsPerLoginPerMin, time.Minute); !ok {
		httpapi.WriteError(w, r, httpapi.RateError(retry))
		return
	}
	ctx := r.Context()
	user, err := s.DB().GetUserByLogin(ctx, req.Login)
	if err != nil {
		s.Audit(ctx, r, nil, "auth.login", "user", req.Login, "", "denied", shared.AuditMeta{"reason": "invalid_credentials"})
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "INVALID_CREDENTIALS", "Invalid login or password"))
		return
	}
	valid, verr := cpsec.VerifyPassword(req.Password, user.PasswordHash)
	if verr != nil || !valid {
		s.Audit(ctx, r, nil, "auth.login", "user", user.ID, "", "denied", shared.AuditMeta{"reason": "invalid_credentials"})
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "INVALID_CREDENTIALS", "Invalid login or password"))
		return
	}
	if user.Status == "rejected" || user.Status == "suspended" {
		s.Audit(ctx, r, nil, "auth.login", "user", user.ID, "", "denied", shared.AuditMeta{"reason": user.Status})
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "FORBIDDEN", "Account is not active"))
		return
	}
	body, refresh, e := s.IssueSession(ctx, r, user)
	if e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	s.SetRefreshCookie(w, refresh, s.Cfg.RefreshTTL())
	httpapi.SetCSRFCookie(w, httpapi.SessionCSRFToken(body), s.Cfg.RefreshTTL())
	httpapi.SetNoStore(w)
	s.Audit(ctx, r, &shared.AuthContext{User: user}, "auth.login", "session", user.ID, "", "success", nil)
	httpapi.WriteJSON(w, http.StatusOK, body)
}

func (s *Service) refreshCookie(r *http.Request) (string, bool) {
	c, err := r.Cookie(refreshCookieName)
	if err != nil || c.Value == "" {
		return "", false
	}
	return c.Value, true
}

func (s *Service) handleRefresh(w http.ResponseWriter, r *http.Request) {
	if e := s.Origins.CheckCookieOrigin(r); e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	tokenStr, ok := s.refreshCookie(r)
	if !ok {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "SESSION_EXPIRED", "Refresh cookie is missing"))
		return
	}
	now := s.Now()
	claims, err := s.JWT.ParseAt(tokenStr, now)
	if err != nil || claims.Type != "refresh" || claims.Sid == "" {
		s.ClearRefreshCookie(w)
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "SESSION_EXPIRED", "Invalid refresh token"))
		return
	}
	ctx := r.Context()
	sess, err := s.DB().GetSession(ctx, claims.Sid)
	if err != nil {
		s.ClearRefreshCookie(w)
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "SESSION_EXPIRED", "Session expired"))
		return
	}
	if e := httpapi.RequireCSRFHeader(r, sess.CSRFHash); e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	if sess.RevokedAt != nil || !sess.ExpiresAt.After(now) {
		s.ClearRefreshCookie(w)
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "SESSION_EXPIRED", "Session expired"))
		return
	}
	rt, err := s.DB().GetRefreshToken(ctx, cpsec.HashToken("refresh_jti", claims.JTI))
	if err != nil {
		s.ClearRefreshCookie(w)
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "SESSION_EXPIRED", "Refresh token not found"))
		return
	}
	if rt.UsedAt != nil || rt.RevokedAt != nil || rt.SessionID != sess.ID || rt.UserID != sess.UserID || !rt.ExpiresAt.After(now) {
		// reuse detection: отзываем всё семейство сессий
		_, _ = s.DB().RevokeFamily(ctx, rt.FamilyID, now)
		s.ClearRefreshCookie(w)
		s.Audit(ctx, r, nil, "auth.refresh_reuse", "session", sess.ID, "", "denied", shared.AuditMeta{"user_id": sess.UserID})
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "SESSION_EXPIRED", "Refresh token reuse detected; session family revoked"))
		return
	}
	user, err := s.DB().GetUserByID(ctx, sess.UserID)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "SESSION_EXPIRED", "User not found"))
		return
	}
	if user.Status == "rejected" || user.Status == "suspended" {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "FORBIDDEN", "Account is not active"))
		return
	}
	marked, err := s.DB().MarkRefreshTokenUsed(ctx, rt.JTIHash, now)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if !marked {
		_, _ = s.DB().RevokeFamily(ctx, rt.FamilyID, now)
		s.ClearRefreshCookie(w)
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "SESSION_EXPIRED", "Refresh token reuse detected"))
		return
	}
	newJTI := shared.NewID()
	exp := now.Add(s.Cfg.RefreshTTL())
	newRT := &store.RefreshToken{JTIHash: cpsec.HashToken("refresh_jti", newJTI), SessionID: sess.ID, FamilyID: rt.FamilyID, UserID: user.ID, ExpiresAt: exp, CreatedAt: now}
	if err := s.DB().CreateRefreshToken(ctx, newRT); err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	newCSRF, err := cpsec.RandomToken(24)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	_ = s.DB().UpdateSessionCSRF(ctx, sess.ID, httpapi.HashCSRFToken(newCSRF))
	refreshClaims := authcore.Claims{Sub: user.ID, Sid: sess.ID, FamilyID: rt.FamilyID, Type: "refresh", JTI: newJTI, Iat: now.Unix(), Exp: exp.Unix()}
	newRefresh, err := s.JWT.Sign(refreshClaims)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	access, e := s.SignAccess(user, sess.ID, sess.AuthTime)
	if e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	s.SetRefreshCookie(w, newRefresh, s.Cfg.RefreshTTL())
	httpapi.SetCSRFCookie(w, newCSRF, s.Cfg.RefreshTTL())
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{
		"access_token": access,
		"token_type":   "Bearer",
		"expires_in":   int(s.Cfg.AccessTTL().Seconds()),
		"csrf_token":   newCSRF,
		"user":         s.UserJSON(ctx, user),
	})
}

func (s *Service) handleLogout(w http.ResponseWriter, r *http.Request) {
	if e := s.Origins.CheckCookieOrigin(r); e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	tokenStr, ok := s.refreshCookie(r)
	if !ok {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "SESSION_EXPIRED", "Refresh cookie is missing"))
		return
	}
	now := s.Now()
	claims, err := s.JWT.ParseAt(tokenStr, now)
	if err != nil || claims.Type != "refresh" || claims.Sid == "" {
		s.ClearRefreshCookie(w)
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "SESSION_EXPIRED", "Invalid refresh token"))
		return
	}
	ctx := r.Context()
	sess, err := s.DB().GetSession(ctx, claims.Sid)
	if err != nil {
		s.ClearRefreshCookie(w)
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "SESSION_EXPIRED", "Session expired"))
		return
	}
	if e := httpapi.RequireCSRFHeader(r, sess.CSRFHash); e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	revoked, _ := s.DB().RevokeFamily(ctx, sess.FamilyID, now)
	s.ClearRefreshCookie(w)
	s.Audit(ctx, r, &shared.AuthContext{User: &store.User{ID: sess.UserID}}, "auth.logout", "session", sess.ID, "", "success", shared.AuditMeta{"revoked_sessions": revoked})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) completeStepUp(w http.ResponseWriter, r *http.Request, ac *shared.AuthContext, method string, authTime time.Time) {
	ctx := r.Context()
	now := s.Now()
	if authTime.IsZero() {
		authTime = now
	}
	if ac.Session != nil && ac.Session.AuthTime.After(authTime) {
		authTime = ac.Session.AuthTime
	}
	if err := s.DB().UpdateSessionAuthTime(ctx, ac.Session.ID, authTime); err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "SESSION_EXPIRED", "Session expired"))
		return
	}
	access, e := s.SignAccess(ac.User, ac.Session.ID, authTime)
	if e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	s.Audit(ctx, r, ac, "auth.step_up", "user", ac.User.ID, "", "success", shared.AuditMeta{"method": method})
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{
		"access_token": access,
		"token_type":   "Bearer",
		"expires_in":   int(s.Cfg.AccessTTL().Seconds()),
		"auth_time":    shared.FmtTS(authTime),
	})
}

func (s *Service) handleStepUp(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.RequireActive(w, r, ac) {
		return
	}
	if ok, retry := s.AllowRate("stepup:user:"+ac.User.ID, 10, time.Minute); !ok {
		httpapi.WriteError(w, r, httpapi.RateError(retry))
		return
	}
	var req struct {
		Method      string         `json:"method"`
		Password    string         `json:"password"`
		ChallengeID string         `json:"challenge_id"`
		Code        string         `json:"code"`
		Credential  map[string]any `json:"credential"`
	}
	if _, e := httpapi.DecodeJSONBody(r, &req, false); e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	ctx := r.Context()
	now := s.Now()
	authTime := now
	switch req.Method {
	case "password":
		if req.Password == "" {
			httpapi.WriteError(w, r, httpapi.BadRequest("password is required"))
			return
		}
		valid, err := cpsec.VerifyPassword(req.Password, ac.User.PasswordHash)
		if err != nil || !valid {
			s.Audit(ctx, r, ac, "auth.step_up", "user", ac.User.ID, "", "denied", shared.AuditMeta{"method": "password"})
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "INVALID_CREDENTIALS", "Invalid credentials"))
			return
		}
	case "passkey":
		if req.ChallengeID == "" || req.Credential == nil {
			httpapi.WriteError(w, r, httpapi.BadRequest("challenge_id and credential are required"))
			return
		}
		ch, err := s.DB().GetPasskeyChallenge(ctx, req.ChallengeID)
		if err != nil || ch.UsedAt != nil || !ch.ExpiresAt.After(now) || (ch.Kind != "login" && ch.Kind != "stepup") {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "INVALID_CREDENTIALS", "Invalid passkey challenge"))
			return
		}
		if ch.UserID != nil && *ch.UserID != ac.User.ID {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "INVALID_CREDENTIALS", "Invalid passkey challenge"))
			return
		}
		credID, _ := req.Credential["id"].(string)
		pk, err := s.DB().GetPasskeyByCredentialID(ctx, credID)
		if err != nil || pk.UserID != ac.User.ID {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "INVALID_CREDENTIALS", "Invalid passkey"))
			return
		}
		newCount, err := authcore.VerifyAssertion(s.Cfg.WebAuthnRPID, s.PublicOrigin(), ch.Challenge, pk.PublicKey, pk.SignCount, req.Credential)
		if err != nil {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "INVALID_CREDENTIALS", "Passkey verification failed"))
			return
		}
		used, _ := s.DB().MarkPasskeyChallengeUsed(ctx, ch.ID, now)
		if !used {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "INVALID_CREDENTIALS", "Challenge already used"))
			return
		}
		_ = s.DB().UpdatePasskeyUsage(ctx, pk.ID, newCount, now)
	case "telegram_otp":
		if strings.TrimSpace(req.ChallengeID) == "" || strings.TrimSpace(req.Code) == "" {
			httpapi.WriteError(w, r, httpapi.BadRequest("challenge_id and code are required"))
			return
		}
		ch, err := s.DB().GetStepUpChallenge(ctx, req.ChallengeID)
		if err != nil || ch.UserID != ac.User.ID || ch.SessionID != ac.Session.ID {
			s.Audit(ctx, r, ac, "auth.step_up", "user", ac.User.ID, "", "denied", shared.AuditMeta{"method": "telegram_otp", "reason": "invalid_challenge"})
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "INVALID_CODE", "Invalid or expired code"))
			return
		}
		if ch.Status != "pending" || !ch.ExpiresAt.After(now) {
			if ch.Status == "pending" && !ch.ExpiresAt.After(now) {
				_ = s.ExpireStepUpChallenges(ctx, now)
			}
			s.Audit(ctx, r, ac, "auth.step_up", "user", ac.User.ID, "", "denied", shared.AuditMeta{"method": "telegram_otp", "reason": "expired"})
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "INVALID_CODE", "Invalid or expired code"))
			return
		}
		code := sanitizeStepUpCode(req.Code)
		expected := s.StepUpCodeHash(ch.ID, code)
		if code == "" || subtle.ConstantTimeCompare([]byte(expected), []byte(ch.CodeHash)) != 1 {
			_, failed, _, rerr := s.DB().RecordStepUpFailure(ctx, ch.ID, now, StepUpMaxAttempts)
			if rerr == nil && failed {
				s.NotifyStepUpFailure(ctx, ch, now)
			}
			s.Audit(ctx, r, ac, "auth.step_up", "user", ac.User.ID, "", "denied", shared.AuditMeta{"method": "telegram_otp", "reason": "invalid_code"})
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "INVALID_CODE", "Invalid or expired code"))
			return
		}
		wasPending := ch.Status == "pending"
		consumedAt, consumed, cerr := s.DB().ConsumeStepUpChallenge(ctx, ch.ID, false, now)
		if cerr != nil || !consumed {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "INVALID_CODE", "Invalid or expired code"))
			return
		}
		if wasPending {
			s.notifyStepUpSuccess(ctx, ch, now)
		}
		authTime = consumedAt
	case "telegram_confirm":
		if strings.TrimSpace(req.ChallengeID) == "" {
			httpapi.WriteError(w, r, httpapi.BadRequest("challenge_id is required"))
			return
		}
		ch, err := s.DB().GetStepUpChallenge(ctx, req.ChallengeID)
		if err != nil || ch.UserID != ac.User.ID || ch.SessionID != ac.Session.ID {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "INVALID_CODE", "Invalid or expired confirmation"))
			return
		}
		if ch.Status != "confirmed" && ch.Status != "consumed" {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "INVALID_CODE", "Confirmation is not approved yet"))
			return
		}
		consumedAt, consumed, cerr := s.DB().ConsumeStepUpChallenge(ctx, ch.ID, true, now)
		if cerr != nil || !consumed {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "INVALID_CODE", "Confirmation expired"))
			return
		}
		authTime = consumedAt
	default:
		httpapi.WriteError(w, r, httpapi.BadRequest("method must be password, passkey, telegram_otp or telegram_confirm"))
		return
	}
	s.completeStepUp(w, r, ac, req.Method, authTime)
}

// --- Telegram ---

func (s *Service) handleTelegramInitData(w http.ResponseWriter, r *http.Request) {
	if ok, retry := s.AllowRate("auth:ip:"+httpapi.ClientIP(r), s.Cfg.Settings.AuthAttemptsPerIPPerMinute, time.Minute); !ok {
		httpapi.WriteError(w, r, httpapi.RateError(retry))
		return
	}
	var req struct {
		InitData string `json:"init_data"`
	}
	if _, e := httpapi.DecodeJSONBody(r, &req, false); e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	now := s.Now()
	init, err := authcore.ValidateInitData(req.InitData, s.Cfg.TelegramBotToken, now, s.Cfg.AuthDateMaxAge())
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "INVALID_INIT_DATA", "Telegram initData is invalid or expired"))
		return
	}
	ctx := r.Context()
	user, err := s.DB().GetUserByTelegramID(ctx, strconv.FormatInt(init.User.ID, 10))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusConflict, "TELEGRAM_NOT_LINKED", "Telegram account is not linked"))
			return
		}
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if user.Status == "rejected" || user.Status == "suspended" {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "FORBIDDEN", "Account is not active"))
		return
	}
	// initData потребляется только успешным входом: неуспешная проверка
	// (например, TELEGRAM_NOT_LINKED) не должна сжигать initData перед
	// последующей привязкой по коду в том же открытом Mini App.
	reused, uerr := s.DB().UseInitData(ctx, cpsec.HashToken("telegram_init_data", req.InitData), now.Add(s.Cfg.AuthDateMaxAge()), now)
	if uerr != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if reused {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "INVALID_INIT_DATA", "Telegram initData was already used"))
		return
	}
	body, refresh, e := s.IssueSession(ctx, r, user)
	if e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	s.SetRefreshCookie(w, refresh, s.Cfg.RefreshTTL())
	httpapi.SetCSRFCookie(w, httpapi.SessionCSRFToken(body), s.Cfg.RefreshTTL())
	httpapi.SetNoStore(w)
	s.Audit(ctx, r, &shared.AuthContext{User: user}, "auth.telegram_login", "session", user.ID, "", "success", shared.AuditMeta{"telegram_user_id": user.TelegramUserID})
	httpapi.WriteJSON(w, http.StatusOK, body)
}

func (s *Service) handleTelegramLink(w http.ResponseWriter, r *http.Request) {
	if ok, retry := s.AllowRate("auth:ip:"+httpapi.ClientIP(r), s.Cfg.Settings.AuthAttemptsPerIPPerMinute, time.Minute); !ok {
		httpapi.WriteError(w, r, httpapi.RateError(retry))
		return
	}
	var req struct {
		InitData string `json:"init_data"`
		Code     string `json:"code"`
	}
	if _, e := httpapi.DecodeJSONBody(r, &req, false); e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	if len(req.Code) < 6 || len(req.Code) > 64 {
		httpapi.WriteError(w, r, httpapi.BadRequest("invalid code"))
		return
	}
	now := s.Now()
	init, err := authcore.ValidateInitData(req.InitData, s.Cfg.TelegramBotToken, now, s.Cfg.AuthDateMaxAge())
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "INVALID_INIT_DATA", "Telegram initData is invalid or expired"))
		return
	}
	ctx := r.Context()
	code, ok, err := s.DB().ConsumeOneTimeCodeAnyUser(ctx, "telegram_link", cpsec.HashToken("telegram_link", req.Code), now)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if !ok {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "INVALID_CODE", "Invalid or expired code"))
		return
	}
	owner, err := s.DB().GetUserByID(ctx, code.UserID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusNotFound, "USER_NOT_FOUND", "User not found"))
			return
		}
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if owner.Status == "rejected" || owner.Status == "suspended" {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "FORBIDDEN", "Account is not active"))
		return
	}
	tgID := strconv.FormatInt(init.User.ID, 10)
	if existing, err := s.DB().GetUserByTelegramID(ctx, tgID); err == nil && existing.ID != code.UserID {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusConflict, "TELEGRAM_ALREADY_LINKED", "Telegram ID is already linked to another account"))
		return
	}
	// initData потребляется только после проверки кода: опечатка в коде не
	// сжигает свежий initData, а успешная привязка сразу выдаёт сессию.
	reused, uerr := s.DB().UseInitData(ctx, cpsec.HashToken("telegram_init_data", req.InitData), now.Add(s.Cfg.AuthDateMaxAge()), now)
	if uerr != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if reused {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "INVALID_INIT_DATA", "Telegram initData was already used"))
		return
	}
	username := init.User.Username
	if err := s.DB().LinkTelegram(ctx, code.UserID, tgID, username, now); err != nil {
		if errors.Is(err, store.ErrConflict) {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusConflict, "TELEGRAM_ALREADY_LINKED", "Telegram ID is already linked to another account"))
			return
		}
		if errors.Is(err, store.ErrNotFound) {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusNotFound, "USER_NOT_FOUND", "User not found"))
			return
		}
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	s.Audit(ctx, r, &shared.AuthContext{User: owner}, "auth.telegram_link", "user", code.UserID, "", "success", shared.AuditMeta{"telegram_user_id": tgID})
	updated, err := s.DB().GetUserByID(ctx, code.UserID)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	body, refresh, issueErr := s.IssueSession(ctx, r, updated)
	if issueErr != nil {
		httpapi.WriteError(w, r, issueErr)
		return
	}
	s.SetRefreshCookie(w, refresh, s.Cfg.RefreshTTL())
	httpapi.SetCSRFCookie(w, httpapi.SessionCSRFToken(body), s.Cfg.RefreshTTL())
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{
		"user_id":           code.UserID,
		"linked":            true,
		"telegram_user_id":  tgID,
		"telegram_username": username,
		"linked_at":         shared.FmtTS(now),
		"session":           body,
	})
}

// --- password recovery ---

func (s *Service) handlePasswordForgot(w http.ResponseWriter, r *http.Request) {
	if ok, retry := s.AllowRate("forgot:ip:"+httpapi.ClientIP(r), s.Cfg.Settings.AuthAttemptsPerIPPerMinute, time.Minute); !ok {
		httpapi.WriteError(w, r, httpapi.RateError(retry))
		return
	}
	var req struct {
		Login   string `json:"login"`
		Channel string `json:"channel"`
	}
	if _, e := httpapi.DecodeJSONBody(r, &req, false); e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	if req.Login == "" || (req.Channel != "telegram_bot" && req.Channel != "admin") {
		httpapi.WriteError(w, r, httpapi.BadRequest("login and channel (telegram_bot|admin) are required"))
		return
	}
	ctx := r.Context()
	now := s.Now()
	reqID := shared.NewID()
	user, err := s.DB().GetUserByLogin(ctx, req.Login)
	if err == nil {
		switch req.Channel {
		case "telegram_bot":
			if user.TelegramUserID != nil {
				if tgID, perr := strconv.ParseInt(*user.TelegramUserID, 10, 64); perr == nil {
					codeCreated := false
					if s.Cfg.TelegramBot.Delivery == "poll" {
						codeCreated = s.enqueueTelegramRecovery(ctx, user, tgID, now)
					} else {
						code, cerr := cpsec.RandomCode(10)
						if cerr == nil {
							ttl := time.Duration(s.Cfg.Settings.OTPTTLMinutes) * time.Minute
							oc := &store.OneTimeCode{ID: shared.NewID(), UserID: user.ID, Purpose: "password_reset", CodeHash: cpsec.HashToken("password_reset:"+user.ID, code), ExpiresAt: now.Add(ttl), CreatedAt: now}
							if s.DB().CreateOneTimeCode(ctx, oc) == nil {
								codeCreated = true
								if err := s.Notifier.SendRecoveryCode(ctx, tgID, code, ttl); err != nil {
									s.Log.Warn("telegram recovery code delivery failed", "user_id", user.ID, "error", err.Error())
								}
							}
						}
					}
					if codeCreated {
						s.enqueueAdminNotification(ctx, shared.AdminNotificationInput{
							Kind:   shared.AdminNotifRecoveryOTPSent,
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
			if err := s.DB().CreateRecoveryRequest(ctx, &store.RecoveryRequest{ID: reqID, Login: req.Login, UserID: &user.ID, Channel: "admin", Status: "pending", CreatedAt: now}); err == nil {
				s.enqueueAdminNotification(ctx, shared.AdminNotificationInput{
					Kind:              shared.AdminNotifPasswordResetRequest,
					UserID:            user.ID,
					RecoveryRequestID: reqID,
					Login:             user.Login,
					TTL:               shared.DefaultAdminNotificationLifetime,
				})
			}
		}
	} else if req.Channel == "admin" {
		_ = s.DB().CreateRecoveryRequest(ctx, &store.RecoveryRequest{ID: reqID, Login: req.Login, Channel: "admin", Status: "pending", CreatedAt: now})
	}
	httpapi.WriteJSON(w, http.StatusAccepted, map[string]any{
		"request_id": reqID,
		"channel":    req.Channel,
		"message":    "If the account exists, a recovery code will be delivered",
	})
}

func (s *Service) handlePasswordReset(w http.ResponseWriter, r *http.Request) {
	if ok, retry := s.AllowRate("reset:ip:"+httpapi.ClientIP(r), s.Cfg.Settings.AuthAttemptsPerIPPerMinute, time.Minute); !ok {
		httpapi.WriteError(w, r, httpapi.RateError(retry))
		return
	}
	var req struct {
		Login       string `json:"login"`
		Code        string `json:"code"`
		NewPassword string `json:"new_password"`
	}
	if _, e := httpapi.DecodeJSONBody(r, &req, false); e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	if req.Login == "" || req.Code == "" {
		httpapi.WriteError(w, r, httpapi.BadRequest("login and code are required"))
		return
	}
	if err := cpsec.ValidatePasswordPolicy(req.NewPassword); err != nil {
		httpapi.WriteError(w, r, httpapi.BadRequest("new_password must be 6..256 characters with at least one letter and one digit"))
		return
	}
	ctx := r.Context()
	now := s.Now()
	user, err := s.DB().GetUserByLogin(ctx, req.Login)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "INVALID_CODE", "Invalid or expired code"))
		return
	}
	consumed, err := s.DB().ConsumeOneTimeCode(ctx, user.ID, "password_reset", cpsec.HashToken("password_reset:"+user.ID, req.Code), now)
	if err != nil || !consumed {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "INVALID_CODE", "Invalid or expired code"))
		return
	}
	hash, err := cpsec.HashPassword(req.NewPassword, s.ArgonParams())
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	oldRev := user.Revision
	user.PasswordHash = hash
	user.Revision++
	user.UpdatedAt = now
	if err := s.DB().UpdateUser(ctx, user, oldRev); err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	revoked, _ := s.DB().RevokeAllUserSessions(ctx, user.ID, now)
	s.Audit(ctx, r, &shared.AuthContext{User: user}, "auth.password_reset", "user", user.ID, "", "success", shared.AuditMeta{"sessions_revoked": revoked})
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"success": true, "sessions_revoked": revoked})
}
