package httpapi

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// Router wraps net/http ServeMux with CP middleware, headers, CORS and the
// standard JSON 404 envelope. Domains register routes with pattern strings such
// as "GET /v1/me".
type Router struct {
	mux      *http.ServeMux
	origins  *OriginPolicy
	log      *slog.Logger
	notFound http.HandlerFunc
}

func NewRouter(origins *OriginPolicy, logger *slog.Logger) *Router {
	if origins == nil {
		origins = NewOriginPolicy(nil)
	}
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	rt := &Router{mux: http.NewServeMux(), origins: origins, log: logger}
	rt.notFound = func(w http.ResponseWriter, r *http.Request) {
		WriteError(w, r, ErrNotFound("NOT_FOUND"))
	}
	rt.mux.HandleFunc("/", rt.notFound)
	return rt
}

func (rt *Router) HandleFunc(pattern string, h http.HandlerFunc) {
	rt.mux.HandleFunc(pattern, h)
}

func (rt *Router) Handle(pattern string, h http.Handler) {
	rt.mux.Handle(pattern, h)
}

func (rt *Router) Origins() *OriginPolicy { return rt.origins }

// Handler returns the fully wrapped router, including catch-all 404 handling.
func (rt *Router) Handler() http.Handler {
	return rt.middleware(rt.mux)
}

func (rt *Router) middleware(next http.Handler) http.Handler {
	allowed := rt.origins
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqID := "req_" + NewID()
		ctx := WithRequestID(r.Context(), reqID)
		r = r.WithContext(ctx)
		w.Header().Set("X-Request-Id", reqID)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		w.Header().Set("Vary", "Origin")

		origin := r.Header.Get("Origin")
		if origin != "" {
			o := strings.TrimRight(origin, "/")
			if allowed.Allowed(o) {
				w.Header().Set("Access-Control-Allow-Origin", o)
				w.Header().Set("Access-Control-Allow-Credentials", "true")
				w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Idempotency-Key, X-CSRF-Token")
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
				w.Header().Set("Access-Control-Max-Age", "600")
			} else {
				w.Header().Del("Access-Control-Allow-Origin")
				if strings.HasPrefix(r.URL.Path, "/v1/") {
					WriteError(w, r, ErrF(http.StatusForbidden, "FORBIDDEN", "Origin is not allowed"))
					return
				}
			}
		}
		if r.Method == http.MethodOptions {
			if origin == "" || !allowed.Allowed(origin) {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}

		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		defer func() {
			if rec := recover(); rec != nil {
				rt.log.Error("panic in handler", "path", r.URL.Path, "request_id", reqID)
				if !sw.wrote {
					WriteError(sw, r, ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
				}
			}
			rt.log.Info("http request", "method", r.Method, "path", r.URL.Path, "status", sw.status, "duration_ms", time.Since(start).Milliseconds(), "request_id", reqID, "ip", ClientIP(r))
		}()
		next.ServeHTTP(sw, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (s *statusWriter) WriteHeader(code int) {
	if !s.wrote {
		s.status = code
		s.wrote = true
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusWriter) Write(b []byte) (int, error) {
	if !s.wrote {
		s.wrote = true
	}
	return s.ResponseWriter.Write(b)
}

// HealthHandlers serves /healthz and /readyz without depending on domain code.
type HealthHandlers struct {
	Ready func(context.Context) error
	Now   func() time.Time
}

func (h *HealthHandlers) Register(rt *Router) {
	rt.HandleFunc("GET /healthz", h.healthz)
	rt.HandleFunc("GET /readyz", h.readyz)
}

func (h *HealthHandlers) now() time.Time {
	if h.Now != nil {
		return h.Now().UTC()
	}
	return time.Now().UTC()
}

func (h *HealthHandlers) healthz(w http.ResponseWriter, _ *http.Request) {
	WriteJSON(w, http.StatusOK, map[string]any{"status": "ok", "checked_at": h.now().Format(time.RFC3339Nano)})
}

func (h *HealthHandlers) readyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if h.Ready != nil {
		if err := h.Ready(ctx); err != nil {
			WriteJSON(w, http.StatusServiceUnavailable, map[string]any{"status": "unavailable", "checked_at": h.now().Format(time.RFC3339Nano)})
			return
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{"status": "ok", "checked_at": h.now().Format(time.RFC3339Nano)})
}
