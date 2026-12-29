package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("read failed") }

func TestErrorEnvelopeJSONAndNoStore(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/x", nil)
	req = req.WithContext(WithRequestID(req.Context(), "req-1"))
	WriteError(rec, req, ErrF(http.StatusUnauthorized, "UNAUTHENTICATED", "nope"))
	if rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") == "" || rec.Header().Get("Retry-After") != "" {
		t.Fatalf("unexpected unauthorized response: %d %v", rec.Code, rec.Header())
	}
	if RequestIDFrom(req.Context()) != "req-1" || RequestIDFrom(context.Background()) != "" {
		t.Fatal("request ID context lost")
	}
	if !strings.Contains(rec.Body.String(), `"request_id":"req-1"`) {
		t.Fatalf("missing request id: %s", rec.Body.String())
	}

	rec = httptest.NewRecorder()
	WriteError(rec, req, &Error{RetryAfter: 7, Details: map[string]any{"x": 1}})
	if rec.Code != http.StatusInternalServerError || rec.Header().Get("Retry-After") != "7" || !strings.Contains(rec.Body.String(), "INTERNAL_ERROR") {
		t.Fatalf("default error envelope failed: %d %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	WriteJSON(rec, http.StatusCreated, map[string]any{"html": "<b>"})
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" || strings.Contains(rec.Body.String(), "\\u003c") {
		t.Fatalf("WriteJSON escaping/header failed: %s %s", rec.Body.String(), rec.Header())
	}
	rec = httptest.NewRecorder()
	WriteJSON(rec, http.StatusNoContent, nil)
	if rec.Body.Len() != 0 {
		t.Fatal("nil JSON body should be empty")
	}
	rec = httptest.NewRecorder()
	SetNoStore(rec)
	if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Pragma") != "no-cache" {
		t.Fatal("no-store headers missing")
	}
	if RateError(5).RetryAfter != 5 || BadRequest("bad").Code != "VALIDATION_ERROR" || ErrNotFound("X").Status != 404 {
		t.Fatal("error helpers broken")
	}
}

func TestDecodeJSONBodyHashAndClientIP(t *testing.T) {
	req := httptest.NewRequest("POST", "/v1/x", strings.NewReader(`{"name":"ok"}`))
	body, e := DecodeJSONBody(req, &struct {
		Name string `json:"name"`
	}{}, false)
	if e != nil || len(body) == 0 {
		t.Fatalf("decode failed: %v", e)
	}
	req = httptest.NewRequest("POST", "/v1/x", strings.NewReader(""))
	req.Body = io.NopCloser(failingReader{})
	if _, e := DecodeJSONBody(req, &struct{}{}, false); e == nil || e.Code != "VALIDATION_ERROR" {
		t.Fatalf("read failure should be validation error: %v", e)
	}
	big := strings.NewReader(`{"x":"` + strings.Repeat("a", 1<<20) + `"}`)
	req = httptest.NewRequest("POST", "/v1/x", big)
	if _, e := DecodeJSONBody(req, &struct{}{}, false); e == nil || e.Status != http.StatusRequestEntityTooLarge {
		t.Fatalf("large body status = %v", e)
	}
	req = httptest.NewRequest("POST", "/v1/x", strings.NewReader(" "))
	if _, e := DecodeJSONBody(req, &struct{}{}, false); e == nil {
		t.Fatal("empty required body must fail")
	}
	if _, e := DecodeJSONBody(httptest.NewRequest("POST", "/v1/x", strings.NewReader("")), &struct{}{}, true); e != nil {
		t.Fatal("empty allowed body should pass")
	}
	req = httptest.NewRequest("POST", "/v1/x", strings.NewReader(`{"unknown":1}`))
	if _, e := DecodeJSONBody(req, &struct {
		Known string `json:"known"`
	}{}, false); e == nil {
		t.Fatal("unknown field must fail")
	}
	req = httptest.NewRequest("POST", "/v1/x", strings.NewReader(`{"a":1}{"b":2}`))
	if _, e := DecodeJSONBody(req, &struct {
		A int `json:"a"`
	}{}, false); e == nil {
		t.Fatal("trailing JSON must fail")
	}
	req = httptest.NewRequest("POST", "/v1/x?a=1", strings.NewReader("body"))
	if HashRequest(req, []byte("body")) == HashRequest(req, []byte("other")) {
		t.Fatal("hash must depend on body")
	}
	req.RemoteAddr = "203.0.113.9:1234"
	req.Header.Set("X-Forwarded-For", "198.51.100.1, 10.0.0.1")
	if ClientIP(req) != "203.0.113.9" {
		t.Fatalf("non-loopback must ignore XFF: %s", ClientIP(req))
	}
	req.RemoteAddr = "127.0.0.1:1234"
	if ClientIP(req) != "198.51.100.1" {
		t.Fatalf("loopback XFF failed: %s", ClientIP(req))
	}
	req.Header.Del("X-Forwarded-For")
	req.Header.Set("X-Real-IP", "192.0.2.44")
	if ClientIP(req) != "192.0.2.44" {
		t.Fatalf("loopback X-Real-IP failed: %s", ClientIP(req))
	}
	req.RemoteAddr = "badaddr"
	if ClientIP(req) != "badaddr" {
		t.Fatalf("raw remote addr failed: %s", ClientIP(req))
	}
}

func TestRateLimiterAndOriginPolicy(t *testing.T) {
	now := time.Unix(100, 0)
	rl := NewRateLimiter(func() time.Time { return now })
	if ok, _ := rl.Allow("k", 0, time.Minute); !ok {
		t.Fatal("zero limit should disable limiting")
	}
	if ok, _ := rl.Allow("k", 2, time.Minute); !ok {
		t.Fatal("first request denied")
	}
	if ok, _ := rl.Allow("k", 2, time.Minute); !ok {
		t.Fatal("second request denied")
	}
	if ok, retry := rl.Allow("k", 2, time.Minute); ok || retry < 1 {
		t.Fatalf("third request should be rate limited: ok=%v retry=%d", ok, retry)
	}
	now = now.Add(time.Minute)
	if ok, _ := rl.Allow("k", 2, time.Minute); !ok {
		t.Fatal("window reset failed")
	}
	if NewRateLimiter(nil).Now() == (time.Time{}) {
		t.Fatal("default clock not initialized")
	}
	_ = NewID()

	p := NewOriginPolicy([]string{"https://a.example/", "https://b.example"})
	if !p.Allowed("https://a.example") || p.Allowed("https://evil.example") || !p.Allowed("https://b.example/") {
		t.Fatal("origin matching failed")
	}
	var nilPolicy *OriginPolicy
	if nilPolicy.Allowed("x") {
		t.Fatal("nil policy must not allow")
	}
	req := httptest.NewRequest("POST", "/v1/auth/refresh", nil)
	req.Header.Set("Origin", "https://a.example")
	if e := p.CheckCookieOrigin(req); e != nil {
		t.Fatalf("allowed origin rejected: %v", e)
	}
	req.Header.Set("Origin", "https://evil.example")
	if e := p.CheckCookieOrigin(req); e == nil || e.Code != "FORBIDDEN" {
		t.Fatal("bad origin must be rejected")
	}
	req.Header.Del("Origin")
	req.Header.Set("Referer", "https://b.example/path")
	if e := p.CheckCookieOrigin(req); e != nil {
		t.Fatalf("allowed referer rejected: %v", e)
	}
	req.Header.Set("Referer", "https://evil.example/path")
	if e := p.CheckCookieOrigin(req); e == nil {
		t.Fatal("bad referer must be rejected")
	}
	req.Header.Set("Referer", "://bad")
	if e := p.CheckCookieOrigin(req); e == nil {
		t.Fatal("unparseable referer must be rejected")
	}
	req.Header.Del("Referer")
	if e := p.CheckCookieOrigin(req); e == nil {
		t.Fatal("missing origin/referer must be rejected")
	}
}

func TestRouterMiddlewareHealthAndRecovery(t *testing.T) {
	var logBuf strings.Builder
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))
	rt := NewRouter(NewOriginPolicy([]string{"https://cp.avari.dev"}), logger)
	rt.HandleFunc("GET /v1/test", func(w http.ResponseWriter, r *http.Request) {
		if RequestIDFrom(r.Context()) == "" {
			t.Error("request id missing in handler")
		}
		WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
	})
	rt.HandleFunc("GET /panic", func(w http.ResponseWriter, r *http.Request) { panic("boom") })
	health := &HealthHandlers{
		Now: func() time.Time { return time.Unix(10, 0) },
		Ready: func(ctx context.Context) error {
			if ctx.Value("fail") != nil {
				return errors.New("db down")
			}
			return nil
		},
	}
	health.Register(rt)
	h := rt.Handler()

	rec := request(h, "GET", "/v1/test", nil, map[string]string{"Origin": "https://cp.avari.dev"})
	if rec.Code != 200 || rec.Header().Get("X-Request-Id") == "" || rec.Header().Get("Access-Control-Allow-Origin") != "https://cp.avari.dev" {
		t.Fatalf("middleware/CORS failed: %d %v", rec.Code, rec.Header())
	}
	if rec.Header().Get("X-Frame-Options") != "DENY" || rec.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatal("security headers missing")
	}
	rec = request(h, "GET", "/v1/test", nil, map[string]string{"Origin": "https://evil.example"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("evil origin /v1 status = %d", rec.Code)
	}
	rec = request(h, "GET", "/panic", nil, nil)
	if rec.Code != 500 || !strings.Contains(rec.Body.String(), "INTERNAL_ERROR") {
		t.Fatalf("panic recovery failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = request(h, "GET", "/missing", nil, nil)
	if rec.Code != 404 || !strings.Contains(rec.Body.String(), "NOT_FOUND") {
		t.Fatalf("not found failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = request(h, "OPTIONS", "/v1/test", nil, map[string]string{"Origin": "https://cp.avari.dev"})
	if rec.Code != http.StatusNoContent || rec.Header().Get("Access-Control-Allow-Methods") == "" {
		t.Fatalf("preflight failed: %d", rec.Code)
	}
	rec = request(h, "OPTIONS", "/v1/test", nil, map[string]string{"Origin": "https://evil.example"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("bad preflight status = %d", rec.Code)
	}
	rec = request(h, "OPTIONS", "/v1/test", nil, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("originless preflight status = %d", rec.Code)
	}
	rec = request(h, "GET", "/healthz", nil, nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"status":"ok"`) {
		t.Fatalf("healthz failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = request(h, "GET", "/readyz", nil, nil)
	if rec.Code != 200 {
		t.Fatalf("readyz failed: %d", rec.Code)
	}
	badHealth := &HealthHandlers{
		Ready: func(context.Context) error { return errors.New("db down") },
	}
	rt2 := NewRouter(nil, nil)
	badHealth.Register(rt2)
	rec = request(rt2.Handler(), "GET", "/readyz", nil, nil)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "unavailable") {
		t.Fatalf("readyz failure = %d %s", rec.Code, rec.Body.String())
	}
	if logBuf.Len() == 0 {
		t.Fatal("request logging expected")
	}
	if h == nil || rt.middleware(rt.mux) == nil {
		t.Fatal("router handler/middleware missing")
	}
	if NewRouter(nil, nil) == nil || NewRouter(nil, nil).Origins() == nil {
		t.Fatal("router defaults missing")
	}
}

func request(h http.Handler, method, path string, body any, headers map[string]string) *httptest.ResponseRecorder {
	var rdr io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rdr = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, rdr)
	req.RemoteAddr = "192.0.2.10:12345"
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}
