package app

import (
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"

	"avari-control-plane/internal/auth"
	"avari-control-plane/internal/cpsec"
	"avari-control-plane/internal/store"
)

func (a *App) passkeyChallengeTTL() time.Duration {
	return time.Duration(a.Cfg.Settings.PasskeyChallengeTTLMinutes) * time.Minute
}

func (a *App) newChallenge(r *http.Request, kind string, userID *string) (*store.PasskeyChallenge, string, error) {
	id := newID()
	ch, err := cpsec.RandomToken(32)
	if err != nil {
		return nil, "", err
	}
	now := a.now()
	c := &store.PasskeyChallenge{ID: id, UserID: userID, Kind: kind, Challenge: ch, ExpiresAt: now.Add(a.passkeyChallengeTTL()), CreatedAt: now}
	if err := a.Store.CreatePasskeyChallenge(r.Context(), c); err != nil {
		return nil, "", err
	}
	return c, ch, nil
}

func (a *App) handlePasskeyLoginOptions(w http.ResponseWriter, r *http.Request) {
	if ok, retry := a.allowRate("passkey:ip:"+clientIP(r), a.Cfg.Settings.AuthAttemptsPerIPPerMinute, time.Minute); !ok {
		a.writeError(w, r, rateError(retry))
		return
	}
	var req struct {
		Login string `json:"login"`
	}
	if _, e := decodeJSONBody(r, &req, true); e != nil {
		a.writeError(w, r, e)
		return
	}
	ctx := r.Context()
	var userID *string
	var allow []map[string]any
	if req.Login != "" {
		if u, err := a.Store.GetUserByLogin(ctx, req.Login); err == nil {
			userID = &u.ID
			if pks, err := a.Store.ListPasskeys(ctx, u.ID); err == nil {
				for _, pk := range pks {
					allow = append(allow, map[string]any{"type": "public-key", "id": pk.CredentialID})
				}
			}
		}
	}
	if allow == nil {
		allow = []map[string]any{}
	}
	c, ch, err := a.newChallenge(r, "login", userID)
	if err != nil {
		a.writeError(w, r, errf(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	setNoStore(w)
	writeJSON(w, http.StatusOK, map[string]any{
		"challenge_id": c.ID,
		"publicKey": map[string]any{
			"challenge":        ch,
			"rpId":             a.Cfg.WebAuthnRPID,
			"timeout":          int(a.passkeyChallengeTTL().Milliseconds()),
			"userVerification": "preferred",
			"allowCredentials": allow,
		},
		"expires_at": fmtTS(c.ExpiresAt),
	})
}

func (a *App) handlePasskeyLoginVerify(w http.ResponseWriter, r *http.Request) {
	if ok, retry := a.allowRate("passkey:ip:"+clientIP(r), a.Cfg.Settings.AuthAttemptsPerIPPerMinute, time.Minute); !ok {
		a.writeError(w, r, rateError(retry))
		return
	}
	var req struct {
		ChallengeID string         `json:"challenge_id"`
		Credential  map[string]any `json:"credential"`
	}
	if _, e := decodeJSONBody(r, &req, false); e != nil {
		a.writeError(w, r, e)
		return
	}
	if req.ChallengeID == "" || req.Credential == nil {
		a.writeError(w, r, badRequest("challenge_id and credential are required"))
		return
	}
	ctx := r.Context()
	now := a.now()
	ch, err := a.Store.GetPasskeyChallenge(ctx, req.ChallengeID)
	if err != nil || ch.Kind != "login" || ch.UsedAt != nil || !ch.ExpiresAt.After(now) {
		a.writeError(w, r, errf(http.StatusUnauthorized, "INVALID_CREDENTIALS", "Invalid or expired challenge"))
		return
	}
	credID, _ := req.Credential["id"].(string)
	pk, err := a.Store.GetPasskeyByCredentialID(ctx, credID)
	if err != nil {
		a.writeError(w, r, errf(http.StatusUnauthorized, "INVALID_CREDENTIALS", "Unknown passkey"))
		return
	}
	if ch.UserID != nil && *ch.UserID != pk.UserID {
		a.writeError(w, r, errf(http.StatusUnauthorized, "INVALID_CREDENTIALS", "Passkey does not belong to requested account"))
		return
	}
	newCount, verr := auth.VerifyAssertion(a.Cfg.WebAuthnRPID, a.publicOrigin(), ch.Challenge, pk.PublicKey, pk.SignCount, req.Credential)
	if verr != nil {
		a.writeError(w, r, errf(http.StatusUnauthorized, "INVALID_CREDENTIALS", "Passkey assertion verification failed"))
		return
	}
	used, _ := a.Store.MarkPasskeyChallengeUsed(ctx, ch.ID, now)
	if !used {
		a.writeError(w, r, errf(http.StatusUnauthorized, "INVALID_CREDENTIALS", "Challenge already used"))
		return
	}
	_ = a.Store.UpdatePasskeyUsage(ctx, pk.ID, newCount, now)
	user, err := a.Store.GetUserByID(ctx, pk.UserID)
	if err != nil {
		a.writeError(w, r, errf(http.StatusUnauthorized, "UNAUTHENTICATED", "User not found"))
		return
	}
	if user.Status == "rejected" || user.Status == "suspended" {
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
	a.audit(ctx, r, &authContext{User: user}, "auth.passkey_login", "user", user.ID, "", "success", nil)
	writeJSON(w, http.StatusOK, body)
}

func (a *App) handlePasskeyRegisterOptions(w http.ResponseWriter, r *http.Request) {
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
	var req struct {
		Label string `json:"label"`
	}
	if _, e := decodeJSONBody(r, &req, true); e != nil {
		a.writeError(w, r, e)
		return
	}
	if len(req.Label) > 64 {
		a.writeError(w, r, badRequest("label too long"))
		return
	}
	ctx := r.Context()
	c, ch, err := a.newChallenge(r, "register", &ac.User.ID)
	if err != nil {
		a.writeError(w, r, errf(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	exclude := []map[string]any{}
	if pks, err := a.Store.ListPasskeys(ctx, ac.User.ID); err == nil {
		for _, pk := range pks {
			exclude = append(exclude, map[string]any{"type": "public-key", "id": pk.CredentialID})
		}
	}
	setNoStore(w)
	writeJSON(w, http.StatusOK, map[string]any{
		"challenge_id": c.ID,
		"publicKey": map[string]any{
			"challenge": ch,
			"rp":        map[string]any{"id": a.Cfg.WebAuthnRPID, "name": a.Cfg.WebAuthnRPName},
			"user": map[string]any{
				"id":          base64.RawURLEncoding.EncodeToString([]byte(ac.User.ID)),
				"name":        ac.User.Login,
				"displayName": ac.User.Login,
			},
			"pubKeyCredParams":       []map[string]any{{"type": "public-key", "alg": -7}, {"type": "public-key", "alg": -8}},
			"timeout":                int(a.passkeyChallengeTTL().Milliseconds()),
			"attestation":            "none",
			"authenticatorSelection": map[string]any{"residentKey": "preferred", "userVerification": "preferred"},
			"excludeCredentials":     exclude,
		},
		"expires_at": fmtTS(c.ExpiresAt),
	})
}

func (a *App) handlePasskeyRegisterVerify(w http.ResponseWriter, r *http.Request) {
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
	var req struct {
		ChallengeID string         `json:"challenge_id"`
		Credential  map[string]any `json:"credential"`
		Label       string         `json:"label"`
	}
	if _, e := decodeJSONBody(r, &req, false); e != nil {
		a.writeError(w, r, e)
		return
	}
	if len(req.Label) > 64 {
		a.writeError(w, r, badRequest("label too long"))
		return
	}
	ctx := r.Context()
	now := a.now()
	ch, err := a.Store.GetPasskeyChallenge(ctx, req.ChallengeID)
	if err != nil || ch.Kind != "register" || ch.UsedAt != nil || !ch.ExpiresAt.After(now) || ch.UserID == nil || *ch.UserID != ac.User.ID {
		a.writeError(w, r, errf(http.StatusBadRequest, "VALIDATION_ERROR", "Invalid or expired challenge"))
		return
	}
	reg, verr := auth.VerifyRegistration(a.Cfg.WebAuthnRPID, a.publicOrigin(), ch.Challenge, req.Credential)
	if verr != nil {
		a.writeError(w, r, errf(http.StatusBadRequest, "VALIDATION_ERROR", "Passkey attestation verification failed"))
		return
	}
	used, _ := a.Store.MarkPasskeyChallengeUsed(ctx, ch.ID, now)
	if !used {
		a.writeError(w, r, errf(http.StatusBadRequest, "VALIDATION_ERROR", "Challenge already used"))
		return
	}
	label := req.Label
	if label == "" {
		label = "Passkey"
	}
	pk := &store.Passkey{ID: newID(), UserID: ac.User.ID, CredentialID: reg.CredentialID, PublicKey: reg.PublicKey, SignCount: reg.SignCount, Label: label, CreatedAt: now}
	if err := a.Store.CreatePasskey(ctx, pk); err != nil {
		if errors.Is(err, store.ErrConflict) {
			a.writeError(w, r, errf(http.StatusConflict, "CREDENTIAL_CONFLICT", "Passkey already registered"))
			return
		}
		a.writeError(w, r, errf(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	a.audit(ctx, r, ac, "passkey.register", "passkey", pk.ID, "", "success", auditMeta{"label": label})
	writeJSON(w, http.StatusCreated, passkeyJSON(pk))
}

func (a *App) handleListMyPasskeys(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireActive(w, r, ac) {
		return
	}
	pks, err := a.Store.ListPasskeys(r.Context(), ac.User.ID)
	if err != nil {
		a.writeError(w, r, errf(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	items := make([]map[string]any, 0, len(pks))
	for i := range pks {
		items = append(items, passkeyJSON(&pks[i]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (a *App) handleDeleteMyPasskey(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireActive(w, r, ac) {
		return
	}
	id := r.PathValue("passkey_id")
	deleted, err := a.Store.DeletePasskey(r.Context(), ac.User.ID, id)
	if err != nil {
		a.writeError(w, r, errf(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if !deleted {
		a.writeError(w, r, errNotFound("PASSKEY_NOT_FOUND"))
		return
	}
	a.audit(r.Context(), r, ac, "passkey.delete", "passkey", id, "", "success", nil)
	w.WriteHeader(http.StatusNoContent)
}

// --- /v1/me ---

func (a *App) handleGetMe(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	m := a.userJSON(ctx, ac.User)
	m["auth_time"] = fmtTS(ac.AuthTime)
	regStatus := "pending"
	if reg, err := a.Store.GetRegistrationByUserID(ctx, ac.User.ID); err == nil {
		regStatus = reg.Status
	} else if ac.User.Status == "active" {
		regStatus = "not_required"
	}
	m["registration_status"] = regStatus
	writeJSON(w, http.StatusOK, m)
}

func (a *App) handleGetMyRegistration(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	reg, err := a.Store.GetRegistrationByUserID(ctx, ac.User.ID)
	if err != nil {
		a.writeError(w, r, errNotFound("REGISTRATION_NOT_FOUND"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"registration": registrationJSON(reg),
		"bootstrap":    a.bootstrapJSON(ctx, reg),
	})
}

func (a *App) handleCreateTelegramLinkCode(w http.ResponseWriter, r *http.Request) {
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
	if ok, retry := a.allowRate("linkcode:user:"+ac.User.ID, 10, time.Hour); !ok {
		a.writeError(w, r, rateError(retry))
		return
	}
	ctx := r.Context()
	now := a.now()
	code, err := cpsec.RandomCode(12)
	if err != nil {
		a.writeError(w, r, errf(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	ttl := time.Duration(a.Cfg.Settings.TelegramLinkTTLMinutes) * time.Minute
	oc := &store.OneTimeCode{ID: newID(), UserID: ac.User.ID, Purpose: "telegram_link", CodeHash: cpsec.HashToken("telegram_link", code), ExpiresAt: now.Add(ttl), CreatedAt: now}
	if err := a.Store.CreateOneTimeCode(ctx, oc); err != nil {
		a.writeError(w, r, errf(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	a.audit(ctx, r, ac, "telegram.link_code_created", "user", ac.User.ID, "", "success", nil)
	setNoStore(w)
	writeJSON(w, http.StatusCreated, map[string]any{"code": code, "expires_at": fmtTS(oc.ExpiresAt)})
}

func (a *App) handleUnlinkTelegram(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireActive(w, r, ac) {
		return
	}
	if e := a.requireIdempotencyKeyHeader(w, r, false); e != nil {
		a.writeError(w, r, e)
		return
	}
	now := a.now()
	err := a.Store.UnlinkTelegram(r.Context(), ac.User.ID, now)
	if errors.Is(err, store.ErrNotFound) {
		a.writeError(w, r, errf(http.StatusConflict, "TELEGRAM_NOT_LINKED", "Telegram is not linked"))
		return
	}
	if err != nil {
		a.writeError(w, r, errf(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	a.audit(r.Context(), r, ac, "telegram.unlink", "user", ac.User.ID, "", "success", nil)
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) requireIdempotencyKeyHeader(w http.ResponseWriter, r *http.Request, required bool) *apiError {
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" {
		if required {
			return badRequest("Idempotency-Key header is required")
		}
		return nil
	}
	if len(key) < 8 || len(key) > 128 {
		return badRequest("Idempotency-Key must be 8..128 characters")
	}
	return nil
}
