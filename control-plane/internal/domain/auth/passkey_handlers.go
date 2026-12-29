package auth

import (
	"encoding/base64"
	"errors"
	"net/http"
	"time"

	authcore "avari-control-plane/internal/auth"
	"avari-control-plane/internal/cpsec"
	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
)

func (s *Service) passkeyChallengeTTL() time.Duration {
	return time.Duration(s.Cfg.Settings.PasskeyChallengeTTLMinutes) * time.Minute
}

func (s *Service) newChallenge(r *http.Request, kind string, userID *string) (*store.PasskeyChallenge, string, error) {
	id := shared.NewID()
	ch, err := cpsec.RandomToken(32)
	if err != nil {
		return nil, "", err
	}
	now := s.Now()
	c := &store.PasskeyChallenge{ID: id, UserID: userID, Kind: kind, Challenge: ch, ExpiresAt: now.Add(s.passkeyChallengeTTL()), CreatedAt: now}
	if err := s.DB().CreatePasskeyChallenge(r.Context(), c); err != nil {
		return nil, "", err
	}
	return c, ch, nil
}

func (s *Service) handlePasskeyLoginOptions(w http.ResponseWriter, r *http.Request) {
	if ok, retry := s.AllowRate("passkey:ip:"+httpapi.ClientIP(r), s.Cfg.Settings.AuthAttemptsPerIPPerMinute, time.Minute); !ok {
		httpapi.WriteError(w, r, httpapi.RateError(retry))
		return
	}
	var req struct {
		Login string `json:"login"`
	}
	if _, e := httpapi.DecodeJSONBody(r, &req, true); e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	ctx := r.Context()
	var userID *string
	var allow []map[string]any
	if req.Login != "" {
		if u, err := s.DB().GetUserByLogin(ctx, req.Login); err == nil {
			userID = &u.ID
			if pks, err := s.DB().ListPasskeys(ctx, u.ID); err == nil {
				for _, pk := range pks {
					allow = append(allow, map[string]any{"type": "public-key", "id": pk.CredentialID})
				}
			}
		}
	}
	if allow == nil {
		allow = []map[string]any{}
	}
	c, ch, err := s.newChallenge(r, "login", userID)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{
		"challenge_id": c.ID,
		"publicKey": map[string]any{
			"challenge":        ch,
			"rpId":             s.Cfg.WebAuthnRPID,
			"timeout":          int(s.passkeyChallengeTTL().Milliseconds()),
			"userVerification": "preferred",
			"allowCredentials": allow,
		},
		"expires_at": shared.FmtTS(c.ExpiresAt),
	})
}

func (s *Service) handlePasskeyLoginVerify(w http.ResponseWriter, r *http.Request) {
	if ok, retry := s.AllowRate("passkey:ip:"+httpapi.ClientIP(r), s.Cfg.Settings.AuthAttemptsPerIPPerMinute, time.Minute); !ok {
		httpapi.WriteError(w, r, httpapi.RateError(retry))
		return
	}
	var req struct {
		ChallengeID string         `json:"challenge_id"`
		Credential  map[string]any `json:"credential"`
	}
	if _, e := httpapi.DecodeJSONBody(r, &req, false); e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	if req.ChallengeID == "" || req.Credential == nil {
		httpapi.WriteError(w, r, httpapi.BadRequest("challenge_id and credential are required"))
		return
	}
	ctx := r.Context()
	now := s.Now()
	ch, err := s.DB().GetPasskeyChallenge(ctx, req.ChallengeID)
	if err != nil || ch.Kind != "login" || ch.UsedAt != nil || !ch.ExpiresAt.After(now) {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "INVALID_CREDENTIALS", "Invalid or expired challenge"))
		return
	}
	credID, _ := req.Credential["id"].(string)
	pk, err := s.DB().GetPasskeyByCredentialID(ctx, credID)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "INVALID_CREDENTIALS", "Unknown passkey"))
		return
	}
	if ch.UserID != nil && *ch.UserID != pk.UserID {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "INVALID_CREDENTIALS", "Passkey does not belong to requested account"))
		return
	}
	newCount, verr := authcore.VerifyAssertion(s.Cfg.WebAuthnRPID, s.PublicOrigin(), ch.Challenge, pk.PublicKey, pk.SignCount, req.Credential)
	if verr != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "INVALID_CREDENTIALS", "Passkey assertion verification failed"))
		return
	}
	used, _ := s.DB().MarkPasskeyChallengeUsed(ctx, ch.ID, now)
	if !used {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "INVALID_CREDENTIALS", "Challenge already used"))
		return
	}
	_ = s.DB().UpdatePasskeyUsage(ctx, pk.ID, newCount, now)
	user, err := s.DB().GetUserByID(ctx, pk.UserID)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusUnauthorized, "UNAUTHENTICATED", "User not found"))
		return
	}
	if user.Status == "rejected" || user.Status == "suspended" {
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
	s.Audit(ctx, r, &shared.AuthContext{User: user}, "auth.passkey_login", "user", user.ID, "", "success", nil)
	httpapi.WriteJSON(w, http.StatusOK, body)
}

func (s *Service) handlePasskeyRegisterOptions(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.RequireActive(w, r, ac) {
		return
	}
	var req struct {
		Label string `json:"label"`
	}
	if _, e := httpapi.DecodeJSONBody(r, &req, true); e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	if len(req.Label) > 64 {
		httpapi.WriteError(w, r, httpapi.BadRequest("label too long"))
		return
	}
	ctx := r.Context()
	c, ch, err := s.newChallenge(r, "register", &ac.User.ID)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	exclude := []map[string]any{}
	if pks, err := s.DB().ListPasskeys(ctx, ac.User.ID); err == nil {
		for _, pk := range pks {
			exclude = append(exclude, map[string]any{"type": "public-key", "id": pk.CredentialID})
		}
	}
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{
		"challenge_id": c.ID,
		"publicKey": map[string]any{
			"challenge": ch,
			"rp":        map[string]any{"id": s.Cfg.WebAuthnRPID, "name": s.Cfg.WebAuthnRPName},
			"user": map[string]any{
				"id":          base64.RawURLEncoding.EncodeToString([]byte(ac.User.ID)),
				"name":        ac.User.Login,
				"displayName": ac.User.Login,
			},
			"pubKeyCredParams":       []map[string]any{{"type": "public-key", "alg": -7}, {"type": "public-key", "alg": -8}},
			"timeout":                int(s.passkeyChallengeTTL().Milliseconds()),
			"attestation":            "none",
			"authenticatorSelection": map[string]any{"residentKey": "preferred", "userVerification": "preferred"},
			"excludeCredentials":     exclude,
		},
		"expires_at": shared.FmtTS(c.ExpiresAt),
	})
}

func (s *Service) handlePasskeyRegisterVerify(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.RequireActive(w, r, ac) {
		return
	}
	var req struct {
		ChallengeID string         `json:"challenge_id"`
		Credential  map[string]any `json:"credential"`
		Label       string         `json:"label"`
	}
	if _, e := httpapi.DecodeJSONBody(r, &req, false); e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	if len(req.Label) > 64 {
		httpapi.WriteError(w, r, httpapi.BadRequest("label too long"))
		return
	}
	ctx := r.Context()
	now := s.Now()
	ch, err := s.DB().GetPasskeyChallenge(ctx, req.ChallengeID)
	if err != nil || ch.Kind != "register" || ch.UsedAt != nil || !ch.ExpiresAt.After(now) || ch.UserID == nil || *ch.UserID != ac.User.ID {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusBadRequest, "VALIDATION_ERROR", "Invalid or expired challenge"))
		return
	}
	reg, verr := authcore.VerifyRegistration(s.Cfg.WebAuthnRPID, s.PublicOrigin(), ch.Challenge, req.Credential)
	if verr != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusBadRequest, "VALIDATION_ERROR", "Passkey attestation verification failed"))
		return
	}
	used, _ := s.DB().MarkPasskeyChallengeUsed(ctx, ch.ID, now)
	if !used {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusBadRequest, "VALIDATION_ERROR", "Challenge already used"))
		return
	}
	label := req.Label
	if label == "" {
		label = "Passkey"
	}
	pk := &store.Passkey{ID: shared.NewID(), UserID: ac.User.ID, CredentialID: reg.CredentialID, PublicKey: reg.PublicKey, SignCount: reg.SignCount, Label: label, CreatedAt: now}
	if err := s.DB().CreatePasskey(ctx, pk); err != nil {
		if errors.Is(err, store.ErrConflict) {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusConflict, "CREDENTIAL_CONFLICT", "Passkey already registered"))
			return
		}
		httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	s.Audit(ctx, r, ac, "passkey.register", "passkey", pk.ID, "", "success", shared.AuditMeta{"label": label})
	httpapi.WriteJSON(w, http.StatusCreated, shared.PasskeyJSON(pk))
}

func (s *Service) handleListMyPasskeys(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.RequireActive(w, r, ac) {
		return
	}
	pks, err := s.DB().ListPasskeys(r.Context(), ac.User.ID)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	items := make([]map[string]any, 0, len(pks))
	for i := range pks {
		items = append(items, shared.PasskeyJSON(&pks[i]))
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Service) handleDeleteMyPasskey(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.RequireActive(w, r, ac) {
		return
	}
	id := r.PathValue("passkey_id")
	deleted, err := s.DB().DeletePasskey(r.Context(), ac.User.ID, id)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if !deleted {
		httpapi.WriteError(w, r, httpapi.ErrNotFound("PASSKEY_NOT_FOUND"))
		return
	}
	s.Audit(r.Context(), r, ac, "passkey.delete", "passkey", id, "", "success", nil)
	w.WriteHeader(http.StatusNoContent)
}

// --- /v1/me ---

func (s *Service) handleGetMe(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.RequireAuth(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	m := s.UserJSON(ctx, ac.User)
	m["auth_time"] = shared.FmtTS(ac.AuthTime)
	regStatus := "pending"
	if reg, err := s.DB().GetRegistrationByUserID(ctx, ac.User.ID); err == nil {
		regStatus = reg.Status
	} else if ac.User.Status == "active" {
		regStatus = "not_required"
	}
	m["registration_status"] = regStatus
	httpapi.WriteJSON(w, http.StatusOK, m)
}

func (s *Service) handleGetMyRegistration(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.RequireAuth(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	reg, err := s.DB().GetRegistrationByUserID(ctx, ac.User.ID)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrNotFound("REGISTRATION_NOT_FOUND"))
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{
		"registration": shared.RegistrationJSON(reg),
		"bootstrap":    s.BootstrapJSON(ctx, reg),
	})
}

func (s *Service) handleCreateTelegramLinkCode(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.RequireActive(w, r, ac) {
		return
	}
	if ok, retry := s.AllowRate("linkcode:user:"+ac.User.ID, 10, time.Hour); !ok {
		httpapi.WriteError(w, r, httpapi.RateError(retry))
		return
	}
	ctx := r.Context()
	now := s.Now()
	code, err := cpsec.RandomCode(12)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	ttl := time.Duration(s.Cfg.Settings.TelegramLinkTTLMinutes) * time.Minute
	oc := &store.OneTimeCode{ID: shared.NewID(), UserID: ac.User.ID, Purpose: "telegram_link", CodeHash: cpsec.HashToken("telegram_link", code), ExpiresAt: now.Add(ttl), CreatedAt: now}
	if err := s.DB().CreateOneTimeCode(ctx, oc); err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	s.Audit(ctx, r, ac, "telegram.link_code_created", "user", ac.User.ID, "", "success", nil)
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusCreated, map[string]any{"code": code, "expires_at": shared.FmtTS(oc.ExpiresAt)})
}

func (s *Service) handleUnlinkTelegram(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.RequireActive(w, r, ac) {
		return
	}
	if e := shared.RequireIdempotencyKeyHeader(w, r, false); e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	now := s.Now()
	err := s.DB().UnlinkTelegram(r.Context(), ac.User.ID, now)
	if errors.Is(err, store.ErrNotFound) {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusConflict, "TELEGRAM_NOT_LINKED", "Telegram is not linked"))
		return
	}
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	s.Audit(r.Context(), r, ac, "telegram.unlink", "user", ac.User.ID, "", "success", nil)
	w.WriteHeader(http.StatusNoContent)
}
