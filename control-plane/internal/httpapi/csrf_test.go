package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCSRFCookieAndHeaderGuards(t *testing.T) {
	if CSRFCookieName != "avari_csrf" || CSRFHeader != "X-CSRF-Token" {
		t.Fatalf("CSRF constants = %q/%q", CSRFCookieName, CSRFHeader)
	}
	rec := httptest.NewRecorder()
	SetCSRFCookie(rec, "token-123", time.Hour)
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("cookies = %v", cookies)
	}
	c := cookies[0]
	if c.Name != CSRFCookieName || c.Value != "token-123" || c.Path != "/" || c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.MaxAge != 3600 {
		t.Fatalf("csrf cookie attributes = %+v", c)
	}
	rec = httptest.NewRecorder()
	ClearCSRFCookie(rec)
	c = rec.Result().Cookies()[0]
	if c.Name != CSRFCookieName || c.Value != "" || c.Path != "/" || c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.MaxAge != -1 || !c.Expires.Equal(time.Unix(1, 0).UTC()) {
		t.Fatalf("cleared csrf cookie attributes = %+v", c)
	}
	body := map[string]any{"csrf_token": "session-token"}
	if got := SessionCSRFToken(body); got != "session-token" {
		t.Fatalf("SessionCSRFToken = %q", got)
	}
	if got := SessionCSRFToken(map[string]any{"csrf_token": 123}); got != "" {
		t.Fatalf("non-string SessionCSRFToken = %q", got)
	}
	expected := HashCSRFToken("token-123")
	if expected == "" || expected == "token-123" || expected != HashCSRFToken("token-123") {
		t.Fatal("HashCSRFToken is not deterministic/non-plaintext")
	}
	if !VerifyCSRFToken("token-123", expected) || VerifyCSRFToken("wrong", expected) || VerifyCSRFToken("", expected) {
		t.Fatal("VerifyCSRFToken failed")
	}
	req := httptest.NewRequest("POST", "/v1/auth/refresh", nil)
	if e := RequireCSRFHeader(req, expected); e == nil || e.Status != http.StatusForbidden || e.Code != "FORBIDDEN" {
		t.Fatalf("missing CSRF header error = %+v", e)
	}
	req.Header.Set(CSRFHeader, "wrong")
	if e := RequireCSRFHeader(req, expected); e == nil || e.Code != "FORBIDDEN" {
		t.Fatalf("wrong CSRF header error = %+v", e)
	}
	req.Header.Set(CSRFHeader, "token-123")
	if e := RequireCSRFHeader(req, expected); e != nil {
		t.Fatalf("valid CSRF header rejected: %+v", e)
	}
}
