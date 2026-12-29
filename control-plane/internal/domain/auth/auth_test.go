package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	authcore "avari-control-plane/internal/auth"
	"avari-control-plane/internal/cpsec"
	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
	"avari-control-plane/internal/testutil/domaintest"
)

type fakeAdminNotifier struct {
	inputs []shared.AdminNotificationInput
	ok     bool
}

func (f *fakeAdminNotifier) EnqueueAdminNotification(_ context.Context, in shared.AdminNotificationInput) bool {
	f.inputs = append(f.inputs, in)
	return f.ok
}

type fakeRecovery struct {
	calls int
	ok    bool
}

func (f *fakeRecovery) EnqueueTelegramRecovery(context.Context, *store.User, int64, time.Time) bool {
	f.calls++
	return f.ok
}

type authTestEnv struct {
	t        *testing.T
	env      *domaintest.Env
	svc      *Service
	http     http.Handler
	adminN   *fakeAdminNotifier
	recovery *fakeRecovery
	user     *store.User
}

func newAuthTestEnv(t *testing.T) *authTestEnv {
	t.Helper()
	env := domaintest.NewEnv(t)
	env.Cfg.TelegramBot.Delivery = "direct"
	env.Cfg.TelegramBot.Username = "@avari_test_bot"
	user := env.SeedUser(t, "auth_user", "Password1", "user", "active", "2002")
	svc := New(env.Runtime)
	adminN := &fakeAdminNotifier{ok: true}
	recovery := &fakeRecovery{ok: true}
	svc.Admin = adminN
	svc.Recovery = recovery
	env.Runtime.Serializer.EffectiveCascadeMode = func(string, string, string) string { return "split" }
	router := env.NewRouter(nil)
	svc.Register(router)
	return &authTestEnv{t: t, env: env, svc: svc, http: router.Handler(), adminN: adminN, recovery: recovery, user: user}
}

func cookieValue(rec *httptest.ResponseRecorder, name string) string {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c.Value
		}
	}
	return ""
}

func TestAuthGuardAndCookieOrigin(t *testing.T) {
	e := newAuthTestEnv(t)
	// Missing and malformed bearer tokens.
	req := httptest.NewRequest("GET", "/v1/me", nil)
	rec := httptest.NewRecorder()
	if _, ok := e.svc.RequireAuth(rec, req); ok || rec.Code != 401 {
		t.Fatalf("missing auth status = %d", rec.Code)
	}
	req.Header.Set("Authorization", "Bearer bad")
	rec = httptest.NewRecorder()
	if _, ok := e.svc.RequireAuth(rec, req); ok || rec.Code != 401 {
		t.Fatalf("bad token status = %d", rec.Code)
	}
	// Expired/session missing.
	now := e.env.Clock.Now()
	claims := authcore.Claims{Sub: e.user.ID, Role: "user", Sid: "missing-session", Type: "access", JTI: "j", Iat: now.Unix(), Exp: now.Add(time.Hour).Unix()}
	tok, _ := e.env.JWT.Sign(claims)
	req.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	if _, ok := e.svc.RequireAuth(rec, req); ok || rec.Code != 401 {
		t.Fatalf("missing session status = %d", rec.Code)
	}
	access, _, _, sid := e.env.ActiveSession(t, e.user)
	req.Header.Set("Authorization", "Bearer "+access)
	rec = httptest.NewRecorder()
	ac, ok := e.svc.RequireAuth(rec, req)
	if !ok || ac.User.ID != e.user.ID || ac.Session.ID != sid {
		t.Fatalf("valid auth failed: %+v ok=%v", ac, ok)
	}
	// Suspended user is rejected by authenticate.
	e.user.Status = "suspended"
	if err := e.env.Store.UpdateUser(context.Background(), e.user, e.user.Revision); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	if _, ok := e.svc.RequireAuth(rec, req); ok || rec.Code != 403 {
		t.Fatalf("suspended user status = %d", rec.Code)
	}
	// Guard helpers.
	e.user.Status = "pending_approval"
	ac = &shared.AuthContext{User: e.user, Session: &store.Session{ID: sid}, AuthTime: now}
	rec = httptest.NewRecorder()
	if e.svc.RequireActive(rec, req, ac) || rec.Code != 403 {
		t.Fatal("RequireActive should reject pending user")
	}
	rec = httptest.NewRecorder()
	if e.svc.RequireAdmin(rec, req, ac) || rec.Code != 403 {
		t.Fatal("RequireAdmin should reject non-admin")
	}
	e.user.Role = "admin"
	e.user.Status = "active"
	if !e.svc.RequireAdmin(rec, req, ac) {
		t.Fatal("RequireAdmin should accept active admin")
	}
	if !e.svc.RequireFreshStepUp(rec, req, ac) {
		t.Fatal("fresh auth time should pass")
	}
	ac.AuthTime = now.Add(-24 * time.Hour)
	rec = httptest.NewRecorder()
	if e.svc.RequireFreshStepUp(rec, req, ac) || rec.Code != 403 {
		t.Fatal("stale auth time should require step-up")
	}
	rec = httptest.NewRecorder()
	if e.svc.RequireStepUp(rec, req, ac, false) || rec.Code != 403 {
		t.Fatal("RequireStepUp with confirm=false must fail")
	}
	ac.AuthTime = now
	if !e.svc.RequireStepUp(rec, req, ac, true) {
		t.Fatal("RequireStepUp with confirm=true should pass")
	}
	// Cookie origin helper.
	req = httptest.NewRequest("POST", "/v1/auth/refresh", nil)
	req.Header.Set("Origin", "https://evil.example")
	if e := e.svc.Origins.CheckCookieOrigin(req); e == nil {
		t.Fatal("bad origin accepted")
	}
	req.Header.Set("Origin", "https://cp.avari.dev")
	if e := e.svc.Origins.CheckCookieOrigin(req); e != nil {
		t.Fatal("good origin rejected")
	}
	if e.svc.PublicOrigin() != "https://cp.avari.dev" {
		t.Fatalf("public origin = %s", e.svc.PublicOrigin())
	}
}

func TestAuthRegisterLoginRefreshLogout(t *testing.T) {
	e := newAuthTestEnv(t)
	// Registration validation errors.
	rec := domaintest.Request(e.http, "POST", "/v1/auth/register", map[string]any{"login": "x", "password": "Password1"}, nil)
	if rec.Code != 400 {
		t.Fatalf("short login status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/auth/register", map[string]any{"login": "newuser", "password": "short"}, nil)
	if rec.Code != 400 {
		t.Fatalf("weak password status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/auth/register", map[string]any{"login": "newuser", "password": "Password1", "telegram_user_id": "abc"}, nil)
	if rec.Code != 400 {
		t.Fatalf("bad telegram status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/auth/register", map[string]any{"login": "auth_user", "password": "Password1"}, nil)
	if rec.Code != 409 {
		t.Fatalf("taken login status = %d", rec.Code)
	}
	// Valid registration with note and telegram contact triggers admin notification.
	rec = domaintest.Request(e.http, "POST", "/v1/auth/register", map[string]any{
		"login": "newuser", "password": "Password1", "note": "need", "telegram_username": "tg_new", "telegram_user_id": "3003",
	}, nil)
	if rec.Code != 201 || domaintest.Decode(t, rec)["registration"] == nil {
		t.Fatalf("register failed: %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" || len(e.adminN.inputs) == 0 {
		t.Fatal("register notification/no-store missing")
	}
	// Login failures and successes.
	rec = domaintest.Request(e.http, "POST", "/v1/auth/login", map[string]any{"login": "", "password": ""}, nil)
	if rec.Code != 400 {
		t.Fatalf("empty login status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/auth/login", map[string]any{"login": "auth_user", "password": "wrong"}, nil)
	if rec.Code != 401 {
		t.Fatalf("bad credentials status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/auth/login", map[string]any{"login": "newuser", "password": "Password1"}, nil)
	if rec.Code != 200 {
		t.Fatalf("pending login status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/auth/login", map[string]any{"login": "auth_user", "password": "Password1"}, nil)
	if rec.Code != 200 {
		t.Fatalf("login failed: %d %s", rec.Code, rec.Body.String())
	}
	body := domaintest.Decode(t, rec)
	access := body["access_token"].(string)
	csrf := body["csrf_token"].(string)
	refresh := cookieValue(rec, refreshCookieName)
	if access == "" || csrf == "" || refresh == "" || cookieValue(rec, httpapi.CSRFCookieName) != csrf {
		t.Fatalf("session response/cookies missing: %v", body)
	}
	// /v1/me includes auth_time and registration_status.
	rec = domaintest.Request(e.http, "GET", "/v1/me", nil, map[string]string{"Authorization": "Bearer " + access})
	if rec.Code != 200 || domaintest.Decode(t, rec)["registration_status"] != "not_required" {
		t.Fatalf("me failed: %d %s", rec.Code, rec.Body.String())
	}
	// Refresh: missing origin -> 403; missing cookie -> 401; valid rotates and sets new cookies.
	rec = domaintest.Request(e.http, "POST", "/v1/auth/refresh", nil, nil)
	if rec.Code != 403 {
		t.Fatalf("refresh missing origin status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/auth/refresh", nil, map[string]string{"Origin": "https://cp.avari.dev"})
	if rec.Code != 401 {
		t.Fatalf("refresh missing cookie status = %d", rec.Code)
	}
	refreshHeaders := map[string]string{
		"Origin": "https://cp.avari.dev", "Cookie": refreshCookieName + "=" + refresh, "X-CSRF-Token": "bad",
	}
	rec = domaintest.Request(e.http, "POST", "/v1/auth/refresh", nil, refreshHeaders)
	if rec.Code != 403 {
		t.Fatalf("refresh bad csrf status = %d", rec.Code)
	}
	refreshHeaders["X-CSRF-Token"] = csrf
	rec = domaintest.Request(e.http, "POST", "/v1/auth/refresh", nil, refreshHeaders)
	if rec.Code != 200 {
		t.Fatalf("refresh failed: %d %s", rec.Code, rec.Body.String())
	}
	newBody := domaintest.Decode(t, rec)
	newCSRF := newBody["csrf_token"].(string)
	newRefresh := cookieValue(rec, refreshCookieName)
	if newRefresh == "" || newRefresh == refresh || newCSRF == csrf {
		t.Fatal("refresh did not rotate tokens")
	}
	// Reuse old refresh token triggers family revocation (CSRF is session-bound).
	refreshHeaders["X-CSRF-Token"] = newCSRF
	rec = domaintest.Request(e.http, "POST", "/v1/auth/refresh", nil, refreshHeaders)
	if rec.Code != 401 {
		t.Fatalf("refresh reuse status = %d", rec.Code)
	}
	// Logout with new token (now family revoked by reuse, but logout still validates/rejects expired); create fresh login.
	rec = domaintest.Request(e.http, "POST", "/v1/auth/login", map[string]any{"login": "auth_user", "password": "Password1"}, nil)
	body = domaintest.Decode(t, rec)
	access = body["access_token"].(string)
	csrf = body["csrf_token"].(string)
	refresh = cookieValue(rec, refreshCookieName)
	logoutHeaders := map[string]string{
		"Origin": "https://cp.avari.dev", "Cookie": refreshCookieName + "=" + refresh, "X-CSRF-Token": csrf,
	}
	rec = domaintest.Request(e.http, "POST", "/v1/auth/logout", nil, map[string]string{"Origin": "https://cp.avari.dev"})
	if rec.Code != 401 {
		t.Fatalf("logout missing cookie status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/auth/logout", nil, logoutHeaders)
	if rec.Code != 204 {
		t.Fatalf("logout failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "GET", "/v1/me", nil, map[string]string{"Authorization": "Bearer " + access})
	if rec.Code != 401 {
		t.Fatalf("session after logout status = %d", rec.Code)
	}
	// Visit marks idempotently and admin notification only on first non-admin.
	rec = domaintest.Request(e.http, "POST", "/v1/me/visits", map[string]any{"surface": "bad"}, nil)
	if rec.Code != 401 {
		t.Fatalf("visits unauth status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/auth/login", map[string]any{"login": "auth_user", "password": "Password1"}, nil)
	body = domaintest.Decode(t, rec)
	access = body["access_token"].(string)
	authH := map[string]string{"Authorization": "Bearer " + access}
	rec = domaintest.Request(e.http, "POST", "/v1/me/visits", map[string]any{"surface": "bad"}, authH)
	if rec.Code != 400 {
		t.Fatalf("bad visit surface status = %d", rec.Code)
	}
	before := len(e.adminN.inputs)
	rec = domaintest.Request(e.http, "POST", "/v1/me/visits", map[string]any{"surface": "cabinet"}, authH)
	if rec.Code != 200 || domaintest.Decode(t, rec)["first_visit"] != true || len(e.adminN.inputs) != before+1 {
		t.Fatalf("first visit failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/me/visits", map[string]any{"surface": "tma"}, authH)
	if rec.Code != 200 || domaintest.Decode(t, rec)["first_visit"] != true {
		t.Fatalf("tma first visit failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/me/visits", map[string]any{"surface": "cabinet"}, authH)
	if rec.Code != 200 || domaintest.Decode(t, rec)["first_visit"] != false {
		t.Fatalf("repeat visit failed: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAuthPasswordRecoveryAndTelegram(t *testing.T) {
	e := newAuthTestEnv(t)
	// Forgot password validation and direct telegram delivery.
	rec := domaintest.Request(e.http, "POST", "/v1/auth/password/forgot", map[string]any{"login": "", "channel": "bad"}, nil)
	if rec.Code != 400 {
		t.Fatalf("bad forgot status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/auth/password/forgot", map[string]any{"login": "missing", "channel": "telegram_bot"}, nil)
	if rec.Code != 202 {
		t.Fatalf("forgot missing user status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/auth/password/forgot", map[string]any{"login": "missing", "channel": "admin"}, nil)
	if rec.Code != 202 {
		t.Fatalf("forgot admin missing status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/auth/password/forgot", map[string]any{"login": "auth_user", "channel": "admin"}, nil)
	if rec.Code != 202 || len(e.adminN.inputs) == 0 {
		t.Fatalf("forgot admin channel failed: %d", rec.Code)
	}
	// Direct delivery stores code and fake notifier captures it.
	rec = domaintest.Request(e.http, "POST", "/v1/auth/password/forgot", map[string]any{"login": "auth_user", "channel": "telegram_bot"}, nil)
	if rec.Code != 202 || len(e.env.Notifier.Codes) == 0 {
		t.Fatalf("forgot telegram direct failed: %d codes=%v", rec.Code, e.env.Notifier.Codes)
	}
	code := e.env.Notifier.Codes[len(e.env.Notifier.Codes)-1]
	// Reset validations and success (revokes sessions).
	_, _, _, _ = e.env.ActiveSession(t, e.user)
	rec = domaintest.Request(e.http, "POST", "/v1/auth/password/reset", map[string]any{"login": "auth_user", "code": "bad", "new_password": "Password2"}, nil)
	if rec.Code != 401 {
		t.Fatalf("bad reset code status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/auth/password/reset", map[string]any{"login": "auth_user", "code": code, "new_password": "short"}, nil)
	if rec.Code != 400 {
		t.Fatalf("weak reset password status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/auth/password/reset", map[string]any{"login": "auth_user", "code": code, "new_password": "Password2"}, nil)
	if rec.Code != 200 || domaintest.Decode(t, rec)["success"] != true {
		t.Fatalf("reset failed: %d %s", rec.Code, rec.Body.String())
	}
	// Poll delivery uses recovery enqueuer.
	e.env.Cfg.TelegramBot.Delivery = "poll"
	rec = domaintest.Request(e.http, "POST", "/v1/auth/password/forgot", map[string]any{"login": "auth_user", "channel": "telegram_bot"}, nil)
	if rec.Code != 202 || e.recovery.calls == 0 {
		t.Fatalf("poll forgot failed: %d calls=%d", rec.Code, e.recovery.calls)
	}
	e.env.Cfg.TelegramBot.Delivery = "direct"

	// Telegram initData invalid branch.
	rec = domaintest.Request(e.http, "POST", "/v1/auth/telegram/initdata", map[string]any{"init_data": "bad"}, nil)
	if rec.Code != 401 {
		t.Fatalf("bad initdata status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/auth/telegram/link", map[string]any{"init_data": "bad", "code": "bad"}, nil)
	if rec.Code != 400 {
		t.Fatalf("short link code status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/auth/telegram/link", map[string]any{"init_data": "bad", "code": "123456"}, nil)
	if rec.Code != 401 {
		t.Fatalf("bad initdata link status = %d", rec.Code)
	}
	// Password reset for unknown login.
	rec = domaintest.Request(e.http, "POST", "/v1/auth/password/reset", map[string]any{"login": "missing", "code": "x", "new_password": "Password1"}, nil)
	if rec.Code != 401 {
		t.Fatalf("reset missing user status = %d", rec.Code)
	}
}

func TestAuthPasskeyMeRegistrationTelegramLinks(t *testing.T) {
	e := newAuthTestEnv(t)
	ctx := context.Background()
	now := e.env.Clock.Now()
	access, _, _, _ := e.env.ActiveSession(t, e.user)
	authH := map[string]string{"Authorization": "Bearer " + access}

	// /v1/me/registration not found and found (create registration row).
	rec := domaintest.Request(e.http, "GET", "/v1/me/registration", nil, authH)
	if rec.Code != 404 {
		t.Fatalf("registration missing status = %d", rec.Code)
	}
	regUser := &store.User{ID: shared.NewID(), Login: "reg_user", PasswordHash: "x", Role: "user", Status: "active", Revision: 1, CreatedAt: now, UpdatedAt: now}
	reg := &store.Registration{ID: shared.NewID(), UserID: regUser.ID, Login: regUser.Login, Status: "pending", SubmittedAt: now, BootstrapStatus: "not_started"}
	if err := e.env.Store.RegisterUser(ctx, regUser, reg); err != nil {
		t.Fatal(err)
	}
	regAccess, _, _, _ := e.env.ActiveSession(t, regUser)
	rec = domaintest.Request(e.http, "GET", "/v1/me/registration", nil, map[string]string{"Authorization": "Bearer " + regAccess})
	if rec.Code != 200 || domaintest.Decode(t, rec)["registration"] == nil {
		t.Fatalf("registration get failed: %d %s", rec.Code, rec.Body.String())
	}
	// Passkeys: options, register verify invalid, list/delete.
	rec = domaintest.Request(e.http, "POST", "/v1/auth/passkey/login/options", map[string]any{"login": "auth_user"}, nil)
	if rec.Code != 200 || domaintest.Decode(t, rec)["publicKey"] == nil {
		t.Fatalf("passkey login options failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/auth/passkey/login/verify", map[string]any{"challenge_id": "bad", "credential": map[string]any{}}, nil)
	if rec.Code != 401 && rec.Code != 400 {
		t.Fatalf("bad passkey login verify status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/auth/passkey/register/options", map[string]any{"label": "Laptop"}, authH)
	if rec.Code != 200 || domaintest.Decode(t, rec)["challenge_id"] == nil {
		t.Fatalf("passkey register options failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/auth/passkey/register/verify", map[string]any{"challenge_id": "bad", "credential": map[string]any{}}, authH)
	if rec.Code != 400 {
		t.Fatalf("bad passkey register verify status = %d", rec.Code)
	}
	pk := &store.Passkey{ID: shared.NewID(), UserID: e.user.ID, CredentialID: "cred-" + shared.NewID(), PublicKey: []byte("key"), SignCount: 0, Label: "Key", CreatedAt: now}
	if err := e.env.Store.CreatePasskey(ctx, pk); err != nil {
		t.Fatal(err)
	}
	rec = domaintest.Request(e.http, "GET", "/v1/me/passkeys", nil, authH)
	if rec.Code != 200 || len(domaintest.Decode(t, rec)["items"].([]any)) != 1 {
		t.Fatalf("list passkeys failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "DELETE", "/v1/me/passkeys/"+pk.ID, nil, authH)
	if rec.Code != 204 {
		t.Fatalf("delete passkey failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "DELETE", "/v1/me/passkeys/missing", nil, authH)
	if rec.Code != 404 {
		t.Fatalf("delete missing passkey status = %d", rec.Code)
	}
	// Telegram link code and unlink.
	rec = domaintest.Request(e.http, "POST", "/v1/me/telegram/link-code", nil, authH)
	if rec.Code != 201 || domaintest.Decode(t, rec)["code"] == nil {
		t.Fatalf("link code failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/me/telegram/link-token", nil, authH)
	if rec.Code != 201 || domaintest.Decode(t, rec)["deep_link"] == nil {
		t.Fatalf("link token failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "DELETE", "/v1/me/telegram", nil, authH)
	if rec.Code != 204 {
		t.Fatalf("unlink telegram failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "DELETE", "/v1/me/telegram", nil, authH)
	if rec.Code != 409 {
		t.Fatalf("unlink not linked status = %d", rec.Code)
	}

	// Telegram bot login start -> pending -> approve -> exchange.
	rec = domaintest.Request(e.http, "POST", "/v1/auth/telegram/bot/start", nil, nil)
	if rec.Code != 201 || domaintest.Decode(t, rec)["poll_token"] == nil {
		t.Fatalf("bot login start failed: %d %s", rec.Code, rec.Body.String())
	}
	start := domaintest.Decode(t, rec)
	pollToken := start["poll_token"].(string)
	rec = domaintest.Request(e.http, "POST", "/v1/auth/telegram/bot/exchange", map[string]any{"poll_token": pollToken}, nil)
	if rec.Code != 202 {
		t.Fatalf("pending exchange status = %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/auth/telegram/bot/exchange", map[string]any{"poll_token": "bad"}, nil)
	if rec.Code != 404 {
		t.Fatalf("bad exchange status = %d", rec.Code)
	}
	// Approve login row from deep link token.
	item, err := e.env.Store.GetTelegramBotLoginByPollTokenHash(ctx, cpsec.HashToken("telegram_bot_login_poll", pollToken))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.env.Store.ApproveTelegramBotLogin(ctx, item.ID, e.user.ID, "2002", now); err != nil {
		t.Fatal(err)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/auth/telegram/bot/exchange", map[string]any{"poll_token": pollToken}, nil)
	if rec.Code != 200 || domaintest.Decode(t, rec)["access_token"] == nil {
		t.Fatalf("exchange approved failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/auth/telegram/bot/exchange", map[string]any{"poll_token": pollToken}, nil)
	if rec.Code != 409 {
		t.Fatalf("exchange consumed status = %d", rec.Code)
	}
}

func TestAuthStepUpPasswordAndTelegramOTP(t *testing.T) {
	e := newAuthTestEnv(t)
	ctx := context.Background()
	access, _, _, _ := e.env.ActiveSession(t, e.user)
	authH := map[string]string{"Authorization": "Bearer " + access}
	// Password step-up wrong/right.
	rec := domaintest.Request(e.http, "POST", "/v1/auth/step-up", map[string]any{"method": "password", "password": "wrong"}, authH)
	if rec.Code != 401 {
		t.Fatalf("wrong password step-up status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/auth/step-up", map[string]any{"method": "password", "password": "Password1"}, authH)
	if rec.Code != 200 || domaintest.Decode(t, rec)["auth_time"] == nil {
		t.Fatalf("password step-up failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/auth/step-up", map[string]any{"method": "bad"}, authH)
	if rec.Code != 400 {
		t.Fatalf("bad step-up method status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/auth/step-up", map[string]any{"method": "passkey", "challenge_id": "bad", "credential": map[string]any{"id": "x"}}, authH)
	if rec.Code != 401 {
		t.Fatalf("bad passkey step-up status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/auth/step-up", map[string]any{"method": "passkey"}, authH)
	if rec.Code != 400 {
		t.Fatalf("missing passkey fields status = %d", rec.Code)
	}
	// Telegram OTP request creates challenge and sends code.
	rec = domaintest.Request(e.http, "POST", "/v1/auth/step-up/otp", map[string]any{"summary": " rotate\tprofile "}, authH)
	if rec.Code != 201 || domaintest.Decode(t, rec)["challenge_id"] == nil {
		t.Fatalf("step-up otp request failed: %d %s", rec.Code, rec.Body.String())
	}
	challengeID := domaintest.Decode(t, rec)["challenge_id"].(string)
	if len(e.env.Notifier.StepUpCodes) == 0 || e.env.Notifier.StepUpSummaries[0] != "rotate profile" {
		t.Fatalf("step-up notifier = %+v %+v", e.env.Notifier.StepUpCodes, e.env.Notifier.StepUpSummaries)
	}
	code := e.env.Notifier.StepUpCodes[len(e.env.Notifier.StepUpCodes)-1]
	if e.svc.StepUpCodeHash(challengeID, code) == "" || sanitizeStepUpCode("12a3") != "" || sanitizeStepUpCode(" 123456 ") != "123456" {
		t.Fatal("step-up code helpers failed")
	}
	if sanitizeStepUpSummary("\n\t a  b \x00 ") != "a b" {
		t.Fatalf("sanitizeStepUpSummary = %q", sanitizeStepUpSummary("\n\t a  b \x00 "))
	}
	// Status and wrong code increments attempts; cancel; then new challenge.
	rec = domaintest.Request(e.http, "GET", "/v1/auth/step-up/otp/"+challengeID, nil, authH)
	if rec.Code != 200 || domaintest.Decode(t, rec)["status"] != "pending" {
		t.Fatalf("step-up status failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "GET", "/v1/auth/step-up/otp/missing", nil, authH)
	if rec.Code != 404 {
		t.Fatalf("step-up missing status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/auth/step-up", map[string]any{"method": "telegram_otp", "challenge_id": challengeID, "code": "000000"}, authH)
	if rec.Code != 401 {
		t.Fatalf("wrong otp status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "DELETE", "/v1/auth/step-up/otp/"+challengeID, nil, authH)
	if rec.Code != 204 {
		t.Fatalf("cancel otp status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/auth/step-up/otp", nil, authH)
	if rec.Code != 201 {
		t.Fatalf("second otp request failed: %d %s", rec.Code, rec.Body.String())
	}
	ch2 := domaintest.Decode(t, rec)["challenge_id"].(string)
	// Old pending challenges are superseded; code for second works.
	code2 := e.env.Notifier.StepUpCodes[len(e.env.Notifier.StepUpCodes)-1]
	rec = domaintest.Request(e.http, "POST", "/v1/auth/step-up", map[string]any{"method": "telegram_otp", "challenge_id": ch2, "code": code2}, authH)
	if rec.Code != 200 {
		t.Fatalf("otp step-up failed: %d %s", rec.Code, rec.Body.String())
	}
	// Confirm flow via direct store state.
	rec = domaintest.Request(e.http, "POST", "/v1/auth/step-up/otp", nil, authH)
	if rec.Code != 201 {
		t.Fatalf("third otp request failed: %d %s", rec.Code, rec.Body.String())
	}
	ch3 := domaintest.Decode(t, rec)["challenge_id"].(string)
	if _, err := e.env.Store.ConfirmStepUpChallenge(ctx, ch3, e.env.Clock.Now()); err != nil {
		t.Fatal(err)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/auth/step-up", map[string]any{"method": "telegram_confirm", "challenge_id": ch3}, authH)
	if rec.Code != 200 {
		t.Fatalf("telegram_confirm step-up failed: %d %s", rec.Code, rec.Body.String())
	}
	// Expire pending challenge via background one-shot.
	rec = domaintest.Request(e.http, "POST", "/v1/auth/step-up/otp", nil, authH)
	if rec.Code != 201 {
		t.Fatalf("fourth otp request failed: %d", rec.Code)
	}
	ch4 := domaintest.Decode(t, rec)["challenge_id"].(string)
	e.env.Clock.Advance(11 * time.Minute)
	if err := e.svc.ExpireStepUpOnce(ctx); err != nil {
		t.Fatal(err)
	}
	ch, err := e.env.Store.GetStepUpChallenge(ctx, ch4)
	if err != nil || ch.Status == "pending" {
		t.Fatalf("expired challenge = %+v err=%v", ch, err)
	}
	// Expired status path.
	rec = domaintest.Request(e.http, "GET", "/v1/auth/step-up/otp/"+ch4, nil, authH)
	if rec.Code != 200 || domaintest.Decode(t, rec)["status"] == "pending" {
		t.Fatalf("expired status = %d %s", rec.Code, rec.Body.String())
	}
	// Poll delivery configuration check (no cipher) fails availability.
	e.env.Cfg.TelegramBot.Delivery = "poll"
	if e.svc.telegramStepUpConfigured() {
		// cipher is configured so it is true; ensure nil cipher false
	}
	e.env.Runtime.Deps.Cipher = nil
	if e.svc.telegramStepUpConfigured() {
		t.Fatal("poll without cipher should not be configured")
	}
	e.env.Runtime.Deps.Cipher = e.env.Cipher
	// Unlinked telegram user rejected for OTP request.
	if err := e.env.Store.UnlinkTelegram(ctx, e.user.ID, e.env.Clock.Now()); err != nil {
		t.Fatal(err)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/auth/step-up/otp", nil, authH)
	if rec.Code != 409 {
		t.Fatalf("unlinked otp status = %d", rec.Code)
	}
}
