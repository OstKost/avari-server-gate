package http

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"avari-server-gate/internal/service"
)

// HysteriaAuthServer is the Gate-owned loopback HTTP auth hook used by
// Hysteria 2 servers (auth_type: http). It validates per-credential tokens
// against the credential store and never logs the presented token.
type HysteriaAuthServer struct {
	Addr string
	svc  *service.CredentialService

	mu         sync.Mutex
	httpServer *http.Server
	listener   net.Listener
	stopped    bool
}

func NewHysteriaAuthServer(addr string, svc *service.CredentialService) *HysteriaAuthServer {
	if addr == "" {
		addr = "127.0.0.1:8081"
	}
	return &HysteriaAuthServer{Addr: addr, svc: svc}
}

func (s *HysteriaAuthServer) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/hysteria/auth", s.handleAuth)
	return mux
}

func (s *HysteriaAuthServer) handleAuth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	var req struct {
		Addr string `json:"addr"`
		Auth string `json:"auth"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	if err := decoder.Decode(&req); err != nil || req.Auth == "" || s.svc == nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"unauthorized"}` + "\n"))
		return
	}
	credentialID, ok := s.svc.AuthenticateHysteriaToken(req.Auth)
	if !ok {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"unauthorized"}` + "\n"))
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "id": credentialID})
}

func (s *HysteriaAuthServer) Start() error {
	host, _, err := net.SplitHostPort(s.Addr)
	if err != nil {
		return fmt.Errorf("invalid hysteria auth listen address: %w", err)
	}
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		return fmt.Errorf("security violation: hysteria auth must bind only to loopback, got %s", host)
	}
	ln, err := net.Listen("tcp", s.Addr)
	if err != nil {
		return fmt.Errorf("listen hysteria auth on %s failed: %w", s.Addr, err)
	}
	httpServer := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       30 * time.Second,
	}
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		ln.Close()
		return http.ErrServerClosed
	}
	s.listener = ln
	s.httpServer = httpServer
	s.mu.Unlock()
	return httpServer.Serve(ln)
}

func (s *HysteriaAuthServer) Shutdown(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.Lock()
	s.stopped = true
	server := s.httpServer
	s.mu.Unlock()
	if server != nil {
		err := server.Shutdown(ctx)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	}
	return nil
}

func (s *HysteriaAuthServer) AddrString() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listener != nil {
		return s.listener.Addr().String()
	}
	return s.Addr
}
