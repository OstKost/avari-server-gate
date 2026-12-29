// Package httpapi owns Control Plane HTTP transport concerns: route
// registration, middleware, request IDs, error envelopes, CSRF/Origin checks,
// JSON decoding and rate limiting. Domain packages implement handlers against
// this package and do not duplicate transport behavior.
package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Error is the canonical API error envelope payload used by every CP domain.
type Error struct {
	Status     int
	Code       string
	Message    string
	Details    any
	RetryAfter int
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

func ErrF(status int, code, msg string) *Error {
	return &Error{Status: status, Code: code, Message: msg}
}

func BadRequest(msg string) *Error { return ErrF(http.StatusBadRequest, "VALIDATION_ERROR", msg) }

func ErrNotFound(code string) *Error { return ErrF(http.StatusNotFound, code, "Resource not found") }

func RateError(retry int) *Error {
	e := ErrF(http.StatusTooManyRequests, "RATE_LIMITED", "Too many requests")
	e.RetryAfter = retry
	return e
}

// NewID returns a time-ordered UUID when available, otherwise a random UUID.
func NewID() string {
	if id, err := uuid.NewV7(); err == nil {
		return id.String()
	}
	return uuid.NewString()
}

type ctxKey string

const ctxReqID ctxKey = "req_id"

func WithRequestID(ctx context.Context, requestID string) context.Context {
	return context.WithValue(ctx, ctxReqID, requestID)
}

func RequestIDFrom(ctx context.Context) string {
	if v, ok := ctx.Value(ctxReqID).(string); ok {
		return v
	}
	return ""
}

func WriteError(w http.ResponseWriter, r *http.Request, e *Error) {
	if e == nil {
		e = ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
	}
	if e.Status == 0 {
		e.Status = http.StatusInternalServerError
	}
	if e.Code == "" {
		e.Code = "INTERNAL_ERROR"
	}
	if e.RetryAfter > 0 {
		w.Header().Set("Retry-After", fmt.Sprint(e.RetryAfter))
	}
	if e.Status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Bearer realm="avari-cp", error="invalid_token"`)
	}
	reqID := RequestIDFrom(r.Context())
	if reqID == "" {
		reqID = "req_" + NewID()
	}
	WriteJSON(w, e.Status, map[string]any{
		"error": map[string]any{
			"code":       e.Code,
			"message":    e.Message,
			"request_id": reqID,
			"details":    e.Details,
		},
	})
}

func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	if v == nil {
		return
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func SetNoStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
}

func DecodeJSONBody(r *http.Request, dst any, allowEmpty bool) ([]byte, *Error) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20+1))
	if err != nil {
		return nil, BadRequest("unable to read request body")
	}
	if len(body) > 1<<20 {
		return nil, ErrF(http.StatusRequestEntityTooLarge, "VALIDATION_ERROR", "request body too large")
	}
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		if allowEmpty {
			return body, nil
		}
		return body, BadRequest("request body is required")
	}
	dec := json.NewDecoder(strings.NewReader(string(body)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return body, BadRequest("invalid JSON body")
	}
	if dec.More() {
		return body, BadRequest("invalid JSON body")
	}
	return body, nil
}

func HashRequest(r *http.Request, body []byte) string {
	h := sha256.New()
	h.Write([]byte(r.Method))
	h.Write([]byte(" "))
	h.Write([]byte(r.URL.Path))
	h.Write([]byte("\n"))
	h.Write(body)
	return hex.EncodeToString(h.Sum(nil))
}

func ClientIP(r *http.Request) string {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		peer = r.RemoteAddr
	}
	if ip := net.ParseIP(peer); ip != nil && ip.IsLoopback() {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			first := strings.TrimSpace(strings.Split(xff, ",")[0])
			if first != "" {
				return first
			}
		}
		if xr := r.Header.Get("X-Real-IP"); xr != "" {
			return xr
		}
	}
	return peer
}

// RateLimiter is an in-memory fixed-window limiter with periodic stale-key
// cleanup. It is intentionally transport-adjacent: domain handlers pass only
// keys, limits and windows.
type RateLimiter struct {
	mu    sync.Mutex
	rates map[string]*rateWindow
	Now   func() time.Time
}

type rateWindow struct {
	start time.Time
	count int
}

func NewRateLimiter(now func() time.Time) *RateLimiter {
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	return &RateLimiter{rates: map[string]*rateWindow{}, Now: now}
}

func (l *RateLimiter) Allow(key string, limit int, window time.Duration) (bool, int) {
	if limit <= 0 {
		return true, 0
	}
	now := l.Now().UTC()
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.rates) > 50000 {
		for k, v := range l.rates {
			if now.Sub(v.start) > window*2 {
				delete(l.rates, k)
			}
		}
	}
	w, ok := l.rates[key]
	if !ok || now.Sub(w.start) >= window {
		l.rates[key] = &rateWindow{start: now, count: 1}
		return true, 0
	}
	if w.count >= limit {
		remaining := window - now.Sub(w.start)
		secs := int(math.Ceil(remaining.Seconds()))
		if secs < 1 {
			secs = 1
		}
		return false, secs
	}
	w.count++
	return true, 0
}

// OriginPolicy centralizes allowed-origin matching for CORS and cookie CSRF
// checks.
type OriginPolicy struct {
	allowed map[string]bool
	list    []string
}

func NewOriginPolicy(origins []string) *OriginPolicy {
	p := &OriginPolicy{allowed: map[string]bool{}}
	for _, o := range origins {
		trimmed := strings.TrimRight(o, "/")
		p.allowed[trimmed] = true
		p.list = append(p.list, trimmed)
	}
	return p
}

func (p *OriginPolicy) Allowed(origin string) bool {
	if p == nil {
		return false
	}
	return p.allowed[strings.TrimRight(origin, "/")]
}

func (p *OriginPolicy) CheckCookieOrigin(r *http.Request) *Error {
	if origin := r.Header.Get("Origin"); origin != "" {
		if p.Allowed(origin) {
			return nil
		}
		return ErrF(http.StatusForbidden, "FORBIDDEN", "Origin is not allowed")
	}
	if ref := r.Header.Get("Referer"); ref != "" {
		u, err := url.Parse(ref)
		if err != nil {
			return ErrF(http.StatusForbidden, "FORBIDDEN", "Referer is not allowed")
		}
		origin := u.Scheme + "://" + u.Host
		if p.Allowed(origin) {
			return nil
		}
	}
	return ErrF(http.StatusForbidden, "FORBIDDEN", "Origin or Referer required")
}
