package app

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"avari-control-plane/internal/auth"
	"avari-control-plane/internal/store"
	"avari-control-plane/internal/testutil"
)

func (e *testEnv) refresh(s *session) *httptest.ResponseRecorder {
	e.t.Helper()
	rec := e.request("POST", "/v1/auth/refresh", nil, "", cookieHeaders(*s, s.CSRF))
	if rec.Code == 200 {
		m := decodeBody(e.t, rec)
		s.Access = m["access_token"].(string)
		s.CSRF = m["csrf_token"].(string)
		for _, c := range rec.Result().Cookies() {
			if c.Name == refreshCookieName {
				s.Refresh = c.Value
			}
		}
	}
	return rec
}

func TestRegisterPendingApprovalAndRestrictions(t *testing.T) {
	e := newEnv(t)
	body := map[string]any{
		"login": "example_user", "password": "EXAMPLE_ONLY_NotARealPassword_123",
		"note": "Доступ для личного ноутбука", "telegram_username": "example_user_tg", "telegram_user_id": "100000001",
	}
	rec := e.request("POST", "/v1/auth/register", body, "", nil)
	if rec.Code != 201 {
		t.Fatalf("register failed: %d %s", rec.Code, rec.Body.String())
	}
	m := decodeBody(t, rec)
	if m["status"] != "pending_approval" {
		t.Fatalf("unexpected status: %v", m["status"])
	}
	if _, ok := m["password"]; ok {
		t.Fatal("password returned in response")
	}
	reg := m["registration"].(map[string]any)
	if reg["status"] != "pending" || reg["telegram_user_id"] != "100000001" {
		t.Fatalf("unexpected registration: %+v", reg)
	}
	// дубликат логина
	body2 := map[string]any{"login": "example_user", "password": "EXAMPLE_ONLY_NotARealPassword_123"}
	rec = e.request("POST", "/v1/auth/register", body2, "", nil)
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "USERNAME_TAKEN" {
		t.Fatalf("duplicate login: %d %s", rec.Code, rec.Body.String())
	}
	// подтверждённый telegram ID хранится только в контакте заявки, не в users
	u, err := e.st.GetUserByLogin(t.Context(), "example_user")
	if err != nil || u.TelegramUserID != nil {
		t.Fatalf("telegram contact must not bind identity: %+v %v", u, err)
	}
	// вход pending разрешён, но ограничен
	s := e.login("example_user", "EXAMPLE_ONLY_NotARealPassword_123")
	rec = e.request("GET", "/v1/me", nil, s.Access, nil)
	if rec.Code != 200 {
		t.Fatalf("pending /v1/me: %d %s", rec.Code, rec.Body.String())
	}
	me := decodeBody(t, rec)
	if me["registration_status"] != "pending" {
		t.Fatalf("unexpected registration_status: %v", me["registration_status"])
	}
	rec = e.request("GET", "/v1/me/registration", nil, s.Access, nil)
	if rec.Code != 200 {
		t.Fatalf("pending registration status: %d %s", rec.Code, rec.Body.String())
	}
	pendingReg := decodeBody(t, rec)
	if pendingReg["bootstrap"].(map[string]any)["status"] != "not_started" || pendingReg["bootstrap"].(map[string]any)["reason"] != nil {
		t.Fatalf("pending bootstrap must be not_started without reason: %+v", pendingReg["bootstrap"])
	}
	// контактный telegram_user_id не даёт входа через TMA до отдельной привязки
	tgInit := auth.SignInitData(e.cfg.TelegramBotToken, 100000001, "example_user_tg", e.now, "AAHpending1")
	rec = e.request("POST", "/v1/auth/telegram/initdata", map[string]any{"init_data": tgInit}, "", nil)
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "TELEGRAM_NOT_LINKED" {
		t.Fatalf("pending telegram contact must not allow TMA login: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.request("GET", "/v1/profiles", nil, s.Access, nil)
	if rec.Code != 403 || errCode(decodeBody(t, rec)) != "APPROVAL_REQUIRED" {
		t.Fatalf("pending profiles must be denied: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.request("GET", "/v1/availability", nil, s.Access, nil)
	if rec.Code != 403 || errCode(decodeBody(t, rec)) != "APPROVAL_REQUIRED" {
		t.Fatalf("pending availability must be denied: %d %s", rec.Code, rec.Body.String())
	}
	// passkey enrollment до одобрения недоступен
	rec = e.request("POST", "/v1/auth/passkey/register/options", map[string]any{}, s.Access, nil)
	if rec.Code != 403 || errCode(decodeBody(t, rec)) != "APPROVAL_REQUIRED" {
		t.Fatalf("passkey register before approval: %d %s", rec.Code, rec.Body.String())
	}
}

func TestRegistrationPasswordPolicy(t *testing.T) {
	e := newEnv(t)
	for _, tc := range []struct {
		login, password string
		want            int
	}{
		{"short_ok", "abc123", 201},
		{"too_short", "a1", 400},
		{"letters_only", "abcdef", 400},
		{"digits_only", "123456", 400},
		{"too_long", strings.Repeat("a", 256) + "1", 400},
	} {
		rec := e.request("POST", "/v1/auth/register", map[string]any{"login": tc.login, "password": tc.password}, "", nil)
		if rec.Code != tc.want {
			t.Fatalf("%s: got %d want %d: %s", tc.login, rec.Code, tc.want, rec.Body.String())
		}
	}
}

func TestPasswordResetPasswordPolicy(t *testing.T) {
	e := newEnv(t)
	u := e.seedUser("policyuser", "EXAMPLE_ONLY_Password_123", "user", "active", "")
	admin := e.adminSession("policyadmin", "EXAMPLE_ONLY_AdminPassword_123")
	e.stepUp(&admin, "EXAMPLE_ONLY_AdminPassword_123")
	rec := e.request("POST", "/v1/admin/users/"+u.ID+"/reset-code", map[string]any{"confirm": true}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 201 {
		t.Fatalf("admin reset-code: %d %s", rec.Code, rec.Body.String())
	}
	code := decodeBody(t, rec)["code"].(string)
	for _, weak := range []string{"a1", "abcdef", "123456"} {
		rec = e.request("POST", "/v1/auth/password/reset", map[string]any{"login": "policyuser", "code": code, "new_password": weak}, "", nil)
		if rec.Code != 400 {
			t.Fatalf("weak reset %q: %d %s", weak, rec.Code, rec.Body.String())
		}
	}
	rec = e.request("POST", "/v1/auth/password/reset", map[string]any{"login": "policyuser", "code": code, "new_password": "abc123"}, "", nil)
	if rec.Code != 200 {
		t.Fatalf("valid reset: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.request("POST", "/v1/auth/login", map[string]any{"login": "policyuser", "password": "abc123"}, "", nil); rec.Code != 200 {
		t.Fatalf("login with new password: %d %s", rec.Code, rec.Body.String())
	}
}

func TestRegistrationTelegramContactsAndLinkedConflict(t *testing.T) {
	e := newEnv(t)
	// два pending-контакта с одним telegram_user_id допустимы
	rec := e.request("POST", "/v1/auth/register", map[string]any{
		"login": "contact_one", "password": "EXAMPLE_ONLY_Password_123", "telegram_user_id": "100000001",
	}, "", nil)
	if rec.Code != 201 {
		t.Fatalf("register contact one: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.request("POST", "/v1/auth/register", map[string]any{
		"login": "contact_two", "password": "EXAMPLE_ONLY_Password_123", "telegram_user_id": "100000001",
	}, "", nil)
	if rec.Code != 201 {
		t.Fatalf("second pending contact must be allowed: %d %s", rec.Code, rec.Body.String())
	}
	for _, login := range []string{"contact_one", "contact_two"} {
		u, err := e.st.GetUserByLogin(context.Background(), login)
		if err != nil || u.TelegramUserID != nil || u.TelegramLinkedAt != nil {
			t.Fatalf("registration contact must not bind users.telegram_user_id for %s: %+v %v", login, u, err)
		}
	}
	// только уже привязанный аккаунт даёт конфликт
	e.seedUser("linked_user", "EXAMPLE_ONLY_Password_123", "user", "active", "100000001")
	rec = e.request("POST", "/v1/auth/register", map[string]any{
		"login": "contact_three", "password": "EXAMPLE_ONLY_Password_123", "telegram_user_id": "100000001",
	}, "", nil)
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "TELEGRAM_ALREADY_LINKED" {
		t.Fatalf("conflict with linked account: %d %s", rec.Code, rec.Body.String())
	}
}

func TestClientIPLoopbackTrustAndRateLimit(t *testing.T) {
	cases := []struct {
		name       string
		remoteAddr string
		xff        string
		xreal      string
		want       string
	}{
		{"non_loopback_ignores_forwarded", "192.0.2.10:12345", "203.0.113.7", "203.0.113.8", "192.0.2.10"},
		{"loopback_xff_first", "127.0.0.1:12345", "203.0.113.7, 10.0.0.1", "", "203.0.113.7"},
		{"loopback_real_ip", "[::1]:12345", "", "203.0.113.9", "203.0.113.9"},
		{"loopback_no_headers", "127.0.0.1:12345", "", "", "127.0.0.1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "https://cp.avari.dev/v1/me", nil)
			req.RemoteAddr = tc.remoteAddr
			if tc.xff != "" {
				req.Header.Set("X-Forwarded-For", tc.xff)
			}
			if tc.xreal != "" {
				req.Header.Set("X-Real-IP", tc.xreal)
			}
			if got := clientIP(req); got != tc.want {
				t.Fatalf("clientIP = %q, want %q", got, tc.want)
			}
		})
	}

	// rate limit: не-loopback источники с разными X-Forwarded-For делят RemoteAddr
	e := newEnv(t)
	e.cfg.Settings.RegistrationPerIPPerHour = 1
	makeReq := func(remote, xff, login string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "https://cp.avari.dev/v1/auth/register", strings.NewReader(`{"login":"`+login+`","password":"EXAMPLE_ONLY_Password_123"}`))
		req.RemoteAddr = remote
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Forwarded-For", xff)
		return e.requestRaw(req)
	}
	if rec := makeReq("192.0.2.50:1111", "203.0.113.1", "ip_user1"); rec.Code != 201 {
		t.Fatalf("first non-loopback register: %d %s", rec.Code, rec.Body.String())
	}
	if rec := makeReq("192.0.2.50:2222", "203.0.113.2", "ip_user2"); rec.Code != 429 {
		t.Fatalf("spoofed XFF from non-loopback must not bypass rate limit: %d %s", rec.Code, rec.Body.String())
	}
	e2 := newEnv(t)
	e2.cfg.Settings.RegistrationPerIPPerHour = 1
	makeReq2 := func(remote, xff, login string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "https://cp.avari.dev/v1/auth/register", strings.NewReader(`{"login":"`+login+`","password":"EXAMPLE_ONLY_Password_123"}`))
		req.RemoteAddr = remote
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Forwarded-For", xff)
		return e2.requestRaw(req)
	}
	if rec := makeReq2("127.0.0.1:1111", "203.0.113.1", "loop_user1"); rec.Code != 201 {
		t.Fatalf("loopback register 1: %d %s", rec.Code, rec.Body.String())
	}
	if rec := makeReq2("127.0.0.1:2222", "203.0.113.2", "loop_user2"); rec.Code != 201 {
		t.Fatalf("loopback trusted XFF must separate rate-limit buckets: %d %s", rec.Code, rec.Body.String())
	}
}

func TestRegistrationRateLimitAndPendingCap(t *testing.T) {
	e := newEnv(t)
	e.cfg.Settings.RegistrationPerIPPerHour = 1
	rec := e.request("POST", "/v1/auth/register", map[string]any{"login": "rate_user1", "password": "EXAMPLE_ONLY_Password_123"}, "", nil)
	if rec.Code != 201 {
		t.Fatalf("first register: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.request("POST", "/v1/auth/register", map[string]any{"login": "rate_user2", "password": "EXAMPLE_ONLY_Password_123"}, "", nil)
	if rec.Code != 429 || errCode(decodeBody(t, rec)) != "RATE_LIMITED" || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("registration rate limit: %d %s hdr=%q", rec.Code, rec.Body.String(), rec.Header().Get("Retry-After"))
	}
	e2 := newEnv(t)
	e2.cfg.Settings.PendingRegistrationLimit = 1
	rec = e2.request("POST", "/v1/auth/register", map[string]any{"login": "cap_user1", "password": "EXAMPLE_ONLY_Password_123"}, "", nil)
	if rec.Code != 201 {
		t.Fatalf("first pending: %d %s", rec.Code, rec.Body.String())
	}
	rec = e2.request("POST", "/v1/auth/register", map[string]any{"login": "cap_user2", "password": "EXAMPLE_ONLY_Password_123"}, "", nil)
	if rec.Code != 429 || errCode(decodeBody(t, rec)) != "RATE_LIMITED" {
		t.Fatalf("pending cap: %d %s", rec.Code, rec.Body.String())
	}
}

func findSetCookie(rec *httptest.ResponseRecorder, name string) (*http.Cookie, string) {
	for _, raw := range rec.Header().Values("Set-Cookie") {
		if strings.HasPrefix(raw, name+"=") {
			for _, c := range rec.Result().Cookies() {
				if c.Name == name {
					return c, raw
				}
			}
		}
	}
	return nil, ""
}

func assertCSRFCookie(t *testing.T, rec *httptest.ResponseRecorder, want string) {
	t.Helper()
	c, raw := findSetCookie(rec, csrfCookieName)
	if c == nil {
		t.Fatalf("Set-Cookie %s missing; headers=%v", csrfCookieName, rec.Header().Values("Set-Cookie"))
	}
	if c.Value != want || want == "" {
		t.Fatalf("avari_csrf value %q != json csrf_token %q", c.Value, want)
	}
	if c.HttpOnly || strings.Contains(raw, "HttpOnly") || strings.Contains(raw, "httponly") {
		t.Fatalf("avari_csrf must be non-HttpOnly: %q", raw)
	}
	if !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" {
		t.Fatalf("unexpected avari_csrf attributes: %q", raw)
	}
	if c.MaxAge <= 0 {
		t.Fatalf("avari_csrf must set positive MaxAge: %q", raw)
	}
}

func assertCSRFCookieCleared(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	c, raw := findSetCookie(rec, csrfCookieName)
	if c == nil {
		t.Fatalf("Set-Cookie %s clearing missing; headers=%v", csrfCookieName, rec.Header().Values("Set-Cookie"))
	}
	if c.Value != "" || c.MaxAge >= 0 {
		t.Fatalf("avari_csrf not cleared: %q", raw)
	}
	if c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" {
		t.Fatalf("unexpected cleared avari_csrf attributes: %q", raw)
	}
}

func TestJWTRefreshRotationReuseLogout(t *testing.T) {
	e := newEnv(t)
	e.seedUser("alice", "EXAMPLE_ONLY_Password_123", "user", "active", "")
	s, loginRec := e.loginRec("alice", "EXAMPLE_ONLY_Password_123")
	if s.Access == "" || s.CSRF == "" {
		t.Fatal("empty session fields")
	}
	assertCSRFCookie(t, loginRec, s.CSRF)
	if strings.Contains(e.logBuf.String(), s.CSRF) {
		t.Fatal("csrf token value leaked into logs")
	}
	// /v1/me работает
	if rec := e.request("GET", "/v1/me", nil, s.Access, nil); rec.Code != 200 {
		t.Fatalf("me: %d %s", rec.Code, rec.Body.String())
	}
	// неверный CSRF
	oldRefresh := s.Refresh
	bad := map[string]string{"Origin": "https://cp.avari.dev", "Cookie": refreshCookieName + "=" + s.Refresh, "X-CSRF-Token": "wrong-csrf-token"}
	rec := e.request("POST", "/v1/auth/refresh", nil, "", bad)
	if rec.Code != 403 || errCode(decodeBody(t, rec)) != "FORBIDDEN" {
		t.Fatalf("wrong csrf: %d %s", rec.Code, rec.Body.String())
	}
	// неверный Origin
	badOrigin := cookieHeaders(s, s.CSRF)
	badOrigin["Origin"] = "https://evil.example"
	rec = e.request("POST", "/v1/auth/refresh", nil, "", badOrigin)
	if rec.Code != 403 {
		t.Fatalf("wrong origin: %d %s", rec.Code, rec.Body.String())
	}
	// отсутствуют Origin и Referer
	noOrigin := map[string]string{"Cookie": refreshCookieName + "=" + s.Refresh, "X-CSRF-Token": s.CSRF}
	rec = e.request("POST", "/v1/auth/refresh", nil, "", noOrigin)
	if rec.Code != 403 {
		t.Fatalf("missing origin/referer: %d %s", rec.Code, rec.Body.String())
	}
	// Referer разрешённого origin допускается
	ref := map[string]string{"Referer": "https://keys.avari.dev/app", "Cookie": refreshCookieName + "=" + s.Refresh, "X-CSRF-Token": s.CSRF}
	rec = e.request("POST", "/v1/auth/refresh", nil, "", ref)
	if rec.Code != 200 {
		t.Fatalf("refresh with referer: %d %s", rec.Code, rec.Body.String())
	}
	m := decodeBody(t, rec)
	newAccess := m["access_token"].(string)
	newCSRF := m["csrf_token"].(string)
	assertCSRFCookie(t, rec, newCSRF)
	var newRefresh string
	for _, c := range rec.Result().Cookies() {
		if c.Name == refreshCookieName {
			newRefresh = c.Value
		}
	}
	if newRefresh == "" || newRefresh == oldRefresh {
		t.Fatal("refresh token was not rotated")
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("refresh must be no-store: %q", rec.Header().Get("Cache-Control"))
	}
	// повторное использование старого refresh → 401 и отзыв всего семейства
	reuseHdr := map[string]string{"Origin": "https://cp.avari.dev", "Cookie": refreshCookieName + "=" + oldRefresh, "X-CSRF-Token": newCSRF}
	rec = e.request("POST", "/v1/auth/refresh", nil, "", reuseHdr)
	if rec.Code != 401 || errCode(decodeBody(t, rec)) != "SESSION_EXPIRED" {
		t.Fatalf("refresh reuse: %d %s", rec.Code, rec.Body.String())
	}
	assertCSRFCookieCleared(t, rec)
	// новый refresh тоже отозван
	s2 := &session{Refresh: newRefresh, CSRF: newCSRF}
	rec = e.refresh(s2)
	if rec.Code != 401 {
		t.Fatalf("family should be revoked, got %d %s", rec.Code, rec.Body.String())
	}
	// access JWT отозванной сессии больше не работает
	rec = e.request("GET", "/v1/me", nil, newAccess, nil)
	if rec.Code != 401 || errCode(decodeBody(t, rec)) != "SESSION_EXPIRED" {
		t.Fatalf("access after family revoke: %d %s", rec.Code, rec.Body.String())
	}
	// logout
	s3 := e.login("alice", "EXAMPLE_ONLY_Password_123")
	rec = e.request("POST", "/v1/auth/logout", nil, "", cookieHeaders(s3, s3.CSRF))
	if rec.Code != 204 {
		t.Fatalf("logout: %d %s", rec.Code, rec.Body.String())
	}
	setCookies := rec.Header().Values("Set-Cookie")
	if len(setCookies) == 0 || !strings.Contains(setCookies[0], "Max-Age=0") {
		t.Fatalf("logout must clear cookie: %v", setCookies)
	}
	assertCSRFCookieCleared(t, rec)
	if rec := e.request("GET", "/v1/me", nil, s3.Access, nil); rec.Code != 401 {
		t.Fatalf("access after logout: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.refresh(&s3)
	if rec.Code != 401 {
		t.Fatalf("refresh after logout: %d %s", rec.Code, rec.Body.String())
	}
	// истечение access JWT
	s4 := e.login("alice", "EXAMPLE_ONLY_Password_123")
	e.advance(16 * time.Minute)
	if rec := e.request("GET", "/v1/me", nil, s4.Access, nil); rec.Code != 401 {
		t.Fatalf("expired access accepted: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAdminStepUpFreshness(t *testing.T) {
	e := newEnv(t)
	node := e.addNode("bree", "Bree", "NL", false, "healthy", capDirect("awg", 100))
	admin := e.adminSession("root", "EXAMPLE_ONLY_AdminPassword_123")
	path := "/v1/admin/nodes/" + node.ID
	body := map[string]any{"confirm": true, "expected_revision": 1, "display_name": "Bree-2"}
	// без step-up (auth_time только что, но confirm=true — проверяем что свежий вход даёт право)
	rec := e.request("PATCH", path, body, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 200 {
		t.Fatalf("fresh admin step-up should allow patch: %d %s", rec.Code, rec.Body.String())
	}
	// теперь сдвигаем время: login t0; refresh на t0+26m сохраняет старый auth_time;
	// на t0+31m access ещё действителен, но auth_time старше 30m → STEP_UP_REQUIRED
	admin2 := e.adminSession("root2", "EXAMPLE_ONLY_AdminPassword_123")
	e.advance(26 * time.Minute)
	if rec := e.refresh(&admin2); rec.Code != 200 {
		t.Fatalf("refresh before step-up test: %d %s", rec.Code, rec.Body.String())
	}
	e.advance(5 * time.Minute)
	node2, _ := e.st.GetNode(t.Context(), node.ID)
	body2 := map[string]any{"confirm": true, "expected_revision": node2.Revision, "display_name": "Bree-3"}
	rec = e.request("PATCH", path, body2, admin2.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 403 || errCode(decodeBody(t, rec)) != "STEP_UP_REQUIRED" {
		t.Fatalf("stale auth_time must require step-up: %d %s", rec.Code, rec.Body.String())
	}
	// явный step-up обновляет auth_time и выдаёт новый access
	e.stepUp(&admin2, "EXAMPLE_ONLY_AdminPassword_123")
	rec = e.request("PATCH", path, body2, admin2.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 200 {
		t.Fatalf("patch after step-up: %d %s", rec.Code, rec.Body.String())
	}
	// confirm=false/отсутствует → STEP_UP_REQUIRED
	node3, _ := e.st.GetNode(t.Context(), node.ID)
	rec = e.request("PATCH", path, map[string]any{"confirm": false, "expected_revision": node3.Revision, "display_name": "X"}, admin2.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 403 || errCode(decodeBody(t, rec)) != "STEP_UP_REQUIRED" {
		t.Fatalf("confirm=false: %d %s", rec.Code, rec.Body.String())
	}
}

func TestTelegramInitDataLoginReplayLinkAndUnlink(t *testing.T) {
	e := newEnv(t)
	u := e.seedUser("webuser", "EXAMPLE_ONLY_Password_123", "user", "active", "100000001")
	now := e.now
	init := auth.SignInitData(e.cfg.TelegramBotToken, 100000001, "example_user_tg", now, "AAHquery1")
	rec := e.request("POST", "/v1/auth/telegram/initdata", map[string]any{"init_data": init}, "", nil)
	if rec.Code != 200 {
		t.Fatalf("telegram login: %d %s", rec.Code, rec.Body.String())
	}
	assertCSRFCookie(t, rec, decodeBody(t, rec)["csrf_token"].(string))
	// повтор того же initData
	rec = e.request("POST", "/v1/auth/telegram/initdata", map[string]any{"init_data": init}, "", nil)
	if rec.Code != 401 || errCode(decodeBody(t, rec)) != "INVALID_INIT_DATA" {
		t.Fatalf("replayed initData: %d %s", rec.Code, rec.Body.String())
	}
	// невалидная подпись / подмена
	tampered := strings.Replace(init, "AAHquery1", "AAHquery2", 1)
	rec = e.request("POST", "/v1/auth/telegram/initdata", map[string]any{"init_data": tampered}, "", nil)
	if rec.Code != 401 || errCode(decodeBody(t, rec)) != "INVALID_INIT_DATA" {
		t.Fatalf("tampered initData: %d %s", rec.Code, rec.Body.String())
	}
	// просроченный
	expired := auth.SignInitData(e.cfg.TelegramBotToken, 100000001, "example_user_tg", now.Add(-16*time.Minute), "AAHquery3")
	rec = e.request("POST", "/v1/auth/telegram/initdata", map[string]any{"init_data": expired}, "", nil)
	if rec.Code != 401 || errCode(decodeBody(t, rec)) != "INVALID_INIT_DATA" {
		t.Fatalf("expired initData: %d %s", rec.Code, rec.Body.String())
	}
	// неизвестный Telegram ID
	unknown := auth.SignInitData(e.cfg.TelegramBotToken, 999999999, "nobody", now, "AAHquery4")
	rec = e.request("POST", "/v1/auth/telegram/initdata", map[string]any{"init_data": unknown}, "", nil)
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "TELEGRAM_NOT_LINKED" {
		t.Fatalf("unlinked telegram login: %d %s", rec.Code, rec.Body.String())
	}

	// Привязка через одноразовый код из веб-кабинета
	web := e.login("webuser", "EXAMPLE_ONLY_Password_123")
	rec = e.request("POST", "/v1/me/telegram/link-code", map[string]any{}, web.Access, nil)
	if rec.Code != 201 {
		t.Fatalf("link-code: %d %s", rec.Code, rec.Body.String())
	}
	code := decodeBody(t, rec)["code"].(string)
	linkInit := auth.SignInitData(e.cfg.TelegramBotToken, 555000111, "new_tg", now, "AAHlink1")
	rec = e.request("POST", "/v1/auth/telegram/link", map[string]any{"init_data": linkInit, "code": code}, "", nil)
	if rec.Code != 200 {
		t.Fatalf("telegram link: %d %s", rec.Code, rec.Body.String())
	}
	linkedUser, _ := e.st.GetUserByID(t.Context(), u.ID)
	if linkedUser.TelegramUserID == nil || *linkedUser.TelegramUserID != "555000111" {
		t.Fatalf("telegram not linked: %+v", linkedUser.TelegramUserID)
	}
	// повторное использование кода/initData
	linkInit2 := auth.SignInitData(e.cfg.TelegramBotToken, 555000111, "new_tg", now, "AAHlink2")
	rec = e.request("POST", "/v1/auth/telegram/link", map[string]any{"init_data": linkInit2, "code": code}, "", nil)
	if rec.Code != 401 || errCode(decodeBody(t, rec)) != "INVALID_CODE" {
		t.Fatalf("reused link code: %d %s", rec.Code, rec.Body.String())
	}

	// другой аккаунт не может привязать уже занятый Telegram ID
	other := e.userSession("otherweb", "EXAMPLE_ONLY_Password_123")
	rec = e.request("POST", "/v1/me/telegram/link-code", map[string]any{}, other.Access, nil)
	otherCode := decodeBody(t, rec)["code"].(string)
	conflictInit := auth.SignInitData(e.cfg.TelegramBotToken, 555000111, "new_tg", now, "AAHlink3")
	rec = e.request("POST", "/v1/auth/telegram/link", map[string]any{"init_data": conflictInit, "code": otherCode}, "", nil)
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "TELEGRAM_ALREADY_LINKED" {
		t.Fatalf("already linked: %d %s", rec.Code, rec.Body.String())
	}

	// отвязка
	rec = e.request("DELETE", "/v1/me/telegram", nil, web.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 204 {
		t.Fatalf("unlink: %d %s", rec.Code, rec.Body.String())
	}
	// повторная отвязка без Idempotency-Key (опционален) → 409 TELEGRAM_NOT_LINKED
	rec = e.request("DELETE", "/v1/me/telegram", nil, web.Access, nil)
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "TELEGRAM_NOT_LINKED" {
		t.Fatalf("unlink when not linked: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.request("POST", "/v1/auth/telegram/initdata", map[string]any{"init_data": auth.SignInitData(e.cfg.TelegramBotToken, 555000111, "new_tg", now, "AAHquery5")}, "", nil)
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "TELEGRAM_NOT_LINKED" {
		t.Fatalf("login after unlink: %d %s", rec.Code, rec.Body.String())
	}
}

func TestTelegramInitDataLinkFlowUsesSameInitData(t *testing.T) {
	e := newEnv(t)
	u := e.seedUser("webuser", "EXAMPLE_ONLY_Password_123", "user", "active", "")
	now := e.now
	init := auth.SignInitData(e.cfg.TelegramBotToken, 555000111, "new_tg", now, "AAHlinkFlow")

	// Открытие TMA до привязки: initData валиден, но аккаунт не привязан.
	// Эта неуспешная проверка не должна сжигать initData.
	rec := e.request("POST", "/v1/auth/telegram/initdata", map[string]any{"init_data": init}, "", nil)
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "TELEGRAM_NOT_LINKED" {
		t.Fatalf("unlinked initData check: %d %s", rec.Code, rec.Body.String())
	}

	web := e.login("webuser", "EXAMPLE_ONLY_Password_123")
	rec = e.request("POST", "/v1/me/telegram/link-code", map[string]any{}, web.Access, nil)
	if rec.Code != 201 {
		t.Fatalf("link-code: %d %s", rec.Code, rec.Body.String())
	}
	code := decodeBody(t, rec)["code"].(string)

	// Опечатка в коде не сжигает initData — код всё ещё доступен для следующей попытки.
	rec = e.request("POST", "/v1/auth/telegram/link", map[string]any{"init_data": init, "code": "WRONG-CODE"}, "", nil)
	if rec.Code != 401 || errCode(decodeBody(t, rec)) != "INVALID_CODE" {
		t.Fatalf("wrong code with fresh initData: %d %s", rec.Code, rec.Body.String())
	}

	// Тот же сырой initData + верный код: привязка сразу выдаёт сессию.
	rec = e.request("POST", "/v1/auth/telegram/link", map[string]any{"init_data": init, "code": code}, "", nil)
	if rec.Code != 200 {
		t.Fatalf("telegram link with same initData: %d %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	sess, ok := body["session"].(map[string]any)
	if !ok || sess["access_token"] == "" || sess["csrf_token"] == "" {
		t.Fatalf("link response must include session: %+v", body)
	}
	linkedUser, _ := e.st.GetUserByID(t.Context(), u.ID)
	if linkedUser.TelegramUserID == nil || *linkedUser.TelegramUserID != "555000111" {
		t.Fatalf("telegram not linked: %+v", linkedUser.TelegramUserID)
	}
	assertCSRFCookie(t, rec, sess["csrf_token"].(string))

	// Привязка успешно потребила initData: повторный вход с ним отклоняется.
	rec = e.request("POST", "/v1/auth/telegram/initdata", map[string]any{"init_data": init}, "", nil)
	if rec.Code != 401 || errCode(decodeBody(t, rec)) != "INVALID_INIT_DATA" {
		t.Fatalf("replayed initData after link: %d %s", rec.Code, rec.Body.String())
	}
}

func TestPasskeyRegisterLoginDelete(t *testing.T) {
	e := newEnv(t)
	e.seedUser("pkuser", "EXAMPLE_ONLY_Password_123", "user", "active", "")
	s := e.login("pkuser", "EXAMPLE_ONLY_Password_123")
	// register options
	rec := e.request("POST", "/v1/auth/passkey/register/options", map[string]any{"label": "Laptop"}, s.Access, nil)
	if rec.Code != 200 {
		t.Fatalf("register options: %d %s", rec.Code, rec.Body.String())
	}
	m := decodeBody(t, rec)
	challengeID := m["challenge_id"].(string)
	pk := m["publicKey"].(map[string]any)
	challenge := pk["challenge"].(string)
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("passkey options must be no-store")
	}
	cred, err := testutil.NewCredential()
	if err != nil {
		t.Fatal(err)
	}
	credJSON := testutil.RegistrationCredential(cred, e.cfg.WebAuthnRPID, e.cfg.PublicBaseURL, challenge)
	rec = e.request("POST", "/v1/auth/passkey/register/verify", map[string]any{"challenge_id": challengeID, "credential": credJSON, "label": "Laptop"}, s.Access, nil)
	if rec.Code != 201 {
		t.Fatalf("register verify: %d %s", rec.Code, rec.Body.String())
	}
	passkeyID := decodeBody(t, rec)["passkey_id"].(string)
	rec = e.request("GET", "/v1/me/passkeys", nil, s.Access, nil)
	if rec.Code != 200 || len(decodeBody(t, rec)["items"].([]any)) != 1 {
		t.Fatalf("list passkeys: %d %s", rec.Code, rec.Body.String())
	}
	// login options + verify
	rec = e.request("POST", "/v1/auth/passkey/login/options", map[string]any{"login": "pkuser"}, "", nil)
	if rec.Code != 200 {
		t.Fatalf("login options: %d %s", rec.Code, rec.Body.String())
	}
	m = decodeBody(t, rec)
	challenge = m["publicKey"].(map[string]any)["challenge"].(string)
	assertion := testutil.AssertionCredential(cred, e.cfg.WebAuthnRPID, e.cfg.PublicBaseURL, challenge, 2)
	rec = e.request("POST", "/v1/auth/passkey/login/verify", map[string]any{"challenge_id": m["challenge_id"], "credential": assertion}, "", nil)
	if rec.Code != 200 {
		t.Fatalf("login verify: %d %s", rec.Code, rec.Body.String())
	}
	assertCSRFCookie(t, rec, decodeBody(t, rec)["csrf_token"].(string))
	// повтор challenge запрещён
	rec = e.request("POST", "/v1/auth/passkey/login/verify", map[string]any{"challenge_id": m["challenge_id"], "credential": assertion}, "", nil)
	if rec.Code != 401 {
		t.Fatalf("reused challenge accepted: %d %s", rec.Code, rec.Body.String())
	}
	// чужой пользователь не может удалить passkey (IDOR)
	other := e.userSession("pkother", "EXAMPLE_ONLY_Password_123")
	rec = e.request("DELETE", "/v1/me/passkeys/"+passkeyID, nil, other.Access, nil)
	if rec.Code != 404 {
		t.Fatalf("delete foreign passkey: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.request("DELETE", "/v1/me/passkeys/"+passkeyID, nil, s.Access, nil)
	if rec.Code != 204 {
		t.Fatalf("delete own passkey: %d %s", rec.Code, rec.Body.String())
	}
	// удалённый passkey не логинит
	rec = e.request("POST", "/v1/auth/passkey/login/options", map[string]any{"login": "pkuser"}, "", nil)
	m = decodeBody(t, rec)
	challenge = m["publicKey"].(map[string]any)["challenge"].(string)
	assertion = testutil.AssertionCredential(cred, e.cfg.WebAuthnRPID, e.cfg.PublicBaseURL, challenge, 3)
	rec = e.request("POST", "/v1/auth/passkey/login/verify", map[string]any{"challenge_id": m["challenge_id"], "credential": assertion}, "", nil)
	if rec.Code != 401 {
		t.Fatalf("deleted passkey login: %d %s", rec.Code, rec.Body.String())
	}
}

func TestPasswordRecoveryTelegramAndAdminCode(t *testing.T) {
	e := newEnv(t)
	u := e.seedUser("recuser", "EXAMPLE_ONLY_Password_123", "user", "active", "777000111")
	old := e.login("recuser", "EXAMPLE_ONLY_Password_123")
	// forgot для несуществующего всегда 202
	rec := e.request("POST", "/v1/auth/password/forgot", map[string]any{"login": "no_such_user", "channel": "telegram_bot"}, "", nil)
	if rec.Code != 202 {
		t.Fatalf("forgot unknown: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.request("POST", "/v1/auth/password/forgot", map[string]any{"login": "recuser", "channel": "telegram_bot"}, "", nil)
	if rec.Code != 202 {
		t.Fatalf("forgot: %d %s", rec.Code, rec.Body.String())
	}
	if len(e.notifier.codes) != 1 || e.notifier.tgIDs[0] != 777000111 {
		t.Fatalf("notifier not called: %+v", e.notifier)
	}
	code := e.notifier.codes[0]
	// код не должен попасть в аудит/логи
	containsSecretLeak(e, code)
	rec = e.request("POST", "/v1/auth/password/reset", map[string]any{"login": "recuser", "code": code, "new_password": "EXAMPLE_ONLY_NewPassword_456"}, "", nil)
	if rec.Code != 200 {
		t.Fatalf("reset: %d %s", rec.Code, rec.Body.String())
	}
	if decodeBody(t, rec)["sessions_revoked"].(float64) < 1 {
		t.Fatal("reset must revoke sessions")
	}
	if rec := e.request("GET", "/v1/me", nil, old.Access, nil); rec.Code != 401 {
		t.Fatalf("old access after reset: %d", rec.Code)
	}
	if rec := e.refresh(&old); rec.Code != 401 {
		t.Fatalf("old refresh after reset: %d", rec.Code)
	}
	// повтор кода
	rec = e.request("POST", "/v1/auth/password/reset", map[string]any{"login": "recuser", "code": code, "new_password": "EXAMPLE_ONLY_NewPassword_789"}, "", nil)
	if rec.Code != 401 || errCode(decodeBody(t, rec)) != "INVALID_CODE" {
		t.Fatalf("code reuse: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.request("POST", "/v1/auth/login", map[string]any{"login": "recuser", "password": "EXAMPLE_ONLY_Password_123"}, "", nil); rec.Code != 401 {
		t.Fatalf("old password still works: %d", rec.Code)
	}
	if rec := e.request("POST", "/v1/auth/login", map[string]any{"login": "recuser", "password": "EXAMPLE_ONLY_NewPassword_456"}, "", nil); rec.Code != 200 {
		t.Fatalf("new password login: %d %s", rec.Code, rec.Body.String())
	}
	// админ-выданный одноразовый код
	admin := e.adminSession("admin1", "EXAMPLE_ONLY_AdminPassword_123")
	e.stepUp(&admin, "EXAMPLE_ONLY_AdminPassword_123")
	rec = e.request("POST", "/v1/admin/users/"+u.ID+"/reset-code", map[string]any{"confirm": true}, admin.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 201 {
		t.Fatalf("admin reset-code: %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("recovery code must be no-store")
	}
	adminCode := decodeBody(t, rec)["code"].(string)
	containsSecretLeak(e, adminCode)
	rec = e.request("POST", "/v1/auth/password/reset", map[string]any{"login": "recuser", "code": adminCode, "new_password": "EXAMPLE_ONLY_AdminReset_999"}, "", nil)
	if rec.Code != 200 {
		t.Fatalf("admin code reset: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAdminResetCodeNoReplayNoPlaintextAndInvalidatesOld(t *testing.T) {
	e := newEnv(t)
	u := e.seedUser("resetcodeuser", "EXAMPLE_ONLY_Password_123", "user", "active", "")
	admin := e.adminSession("resetadmin", "EXAMPLE_ONLY_AdminPassword_123")
	e.stepUp(&admin, "EXAMPLE_ONLY_AdminPassword_123")
	path := "/v1/admin/users/" + u.ID + "/reset-code"
	body := map[string]any{"confirm": true, "reason": "выдать код"}
	// Idempotency-Key по-прежнему обязателен и валидируется
	rec := e.request("POST", path, body, admin.Access, nil)
	if rec.Code != 400 {
		t.Fatalf("reset-code without Idempotency-Key: %d %s", rec.Code, rec.Body.String())
	}
	key := newID()
	rec = e.request("POST", path, body, admin.Access, map[string]string{"Idempotency-Key": key})
	if rec.Code != 201 {
		t.Fatalf("reset-code 1: %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Pragma") != "no-cache" {
		t.Fatalf("reset-code headers: %q %q", rec.Header().Get("Cache-Control"), rec.Header().Get("Pragma"))
	}
	code1 := decodeBody(t, rec)["code"].(string)
	// тот же Idempotency-Key не реплеит тело с кодом: новый вызов → новый код
	rec = e.request("POST", path, body, admin.Access, map[string]string{"Idempotency-Key": key})
	if rec.Code != 201 {
		t.Fatalf("reset-code 2: %d %s", rec.Code, rec.Body.String())
	}
	code2 := decodeBody(t, rec)["code"].(string)
	if code1 == code2 || code1 == "" || code2 == "" {
		t.Fatalf("reset-code must generate new code per call: %q %q", code1, code2)
	}
	// ответ не сохранён в idempotency_keys
	scope := admin.UserID + "|POST|" + path + "|" + key
	if _, err := e.st.GetIdempotency(context.Background(), scope); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("reset-code must not be cached in idempotency_keys: %v", err)
	}
	// plaintext-код отсутствует в логах, аудите и файлах БД/WAL
	containsSecretLeak(e, code1, code2)
	audits, _, err := e.st.ListAudit(context.Background(), store.AuditFilter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range audits {
		if strings.Contains(a.MetadataJSON, code1) || strings.Contains(a.MetadataJSON, code2) {
			t.Fatalf("plaintext reset code leaked into audit: %+v", a)
		}
	}
	for _, p := range []string{e.dbPath, e.dbPath + "-wal"} {
		data, rerr := os.ReadFile(p)
		if rerr != nil {
			if os.IsNotExist(rerr) {
				continue
			}
			t.Fatal(rerr)
		}
		if bytes.Contains(data, []byte(code1)) || bytes.Contains(data, []byte(code2)) {
			t.Fatalf("plaintext reset code stored in DB file %s", p)
		}
	}
	// старый код инвалидирован новым вызовом
	rec = e.request("POST", "/v1/auth/password/reset", map[string]any{
		"login": "resetcodeuser", "code": code1, "new_password": "EXAMPLE_ONLY_NewPassword_111",
	}, "", nil)
	if rec.Code != 401 || errCode(decodeBody(t, rec)) != "INVALID_CODE" {
		t.Fatalf("old reset code must be invalidated: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.request("POST", "/v1/auth/password/reset", map[string]any{
		"login": "resetcodeuser", "code": code2, "new_password": "EXAMPLE_ONLY_NewPassword_222",
	}, "", nil)
	if rec.Code != 200 {
		t.Fatalf("new reset code must work: %d %s", rec.Code, rec.Body.String())
	}
}

func TestLoginRateLimitAndCORSOrigin(t *testing.T) {
	e := newEnv(t)
	e.seedUser("ratelogin", "EXAMPLE_ONLY_Password_123", "user", "active", "")
	e.cfg.Settings.AuthAttemptsPerLoginPerMin = 2
	for i := 0; i < 2; i++ {
		rec := e.request("POST", "/v1/auth/login", map[string]any{"login": "ratelogin", "password": "wrong_password_123"}, "", nil)
		if rec.Code != 401 {
			t.Fatalf("attempt %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	rec := e.request("POST", "/v1/auth/login", map[string]any{"login": "ratelogin", "password": "wrong_password_123"}, "", nil)
	if rec.Code != 429 || rec.Header().Get("Retry-After") == "" || errCode(decodeBody(t, rec)) != "RATE_LIMITED" {
		t.Fatalf("login rate limit: %d %s retry=%q", rec.Code, rec.Body.String(), rec.Header().Get("Retry-After"))
	}

	// CORS preflight только для разрешённых origin приложения (keys + cp).
	for _, origin := range []string{"https://keys.avari.dev", "https://cp.avari.dev"} {
		req, err := http.NewRequest("OPTIONS", origin+"/v1/profiles", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", origin)
		req.Header.Set("Access-Control-Request-Method", "POST")
		rec = e.requestRaw(req)
		if rec.Code != 204 || rec.Header().Get("Access-Control-Allow-Origin") != origin {
			t.Fatalf("preflight allowed %s: %d %q", origin, rec.Code, rec.Header().Get("Access-Control-Allow-Origin"))
		}
		if strings.Contains(rec.Header().Get("Access-Control-Allow-Origin"), "*") {
			t.Fatal("wildcard CORS forbidden")
		}
	}
	badReq, err := http.NewRequest("OPTIONS", "https://cp.avari.dev/v1/profiles", nil)
	if err != nil {
		t.Fatal(err)
	}
	badReq.Header.Set("Origin", "https://evil.example")
	badReq.Header.Set("Access-Control-Request-Method", "POST")
	rec = e.requestRaw(badReq)
	if rec.Code != 403 || rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("preflight evil: %d %q", rec.Code, rec.Header().Get("Access-Control-Allow-Origin"))
	}
	// фактический запрос с чужим Origin отклоняется
	e.advance(2 * time.Minute)
	s := e.login("ratelogin", "EXAMPLE_ONLY_Password_123")
	rec = e.request("GET", "/v1/me", nil, s.Access, map[string]string{"Origin": "https://evil.example"})
	if rec.Code != 403 {
		t.Fatalf("evil origin request: %d %s", rec.Code, rec.Body.String())
	}
}

func (e *testEnv) requestRaw(req *http.Request) *httptest.ResponseRecorder {
	if req.RemoteAddr == "" {
		req.RemoteAddr = "192.0.2.10:12345"
	}
	rec := httptest.NewRecorder()
	e.app.Handler().ServeHTTP(rec, req)
	return rec
}
