// Package probesensor implements the external network probe sensor used by
// Control Plane diagnostics. It accepts a small JSON request with a node
// target, performs bounded transport probes, and returns raw probe checks.
package probesensor

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"syscall"
	"time"

	"avari-server-gate/internal/protocolcatalog"
)

const (
	DefaultListenAddr = "127.0.0.1:9100"
	DefaultTokenFile  = "/etc/avari-probe-sensor/token"
	DefaultTimeoutMS  = 1500
	MaxTimeoutMS      = 3000
	maxRequestBody    = 64 << 10
	maxPortsPerProbe  = 8
)

// DefaultAllowedPorts is the fixed production allowlist of TCP ports the
// sensor may connect to. It covers the project's client-facing ports:
// Mieru Direct (28443), Hysteria 2 candidate (8443), VLESS/HTTPS (443) and
// HTTP (80). The port list in a request never extends this allowlist.
func DefaultAllowedPorts() map[int]bool {
	return map[int]bool{80: true, 443: true, 8443: true, 28443: true}
}

// Request is the JSON contract sent by Control Plane.
type Request struct {
	NodeID          string        `json:"node_id"`
	Slug            string        `json:"slug"`
	IP              string        `json:"ip"`
	Domain          string        `json:"domain"`
	Protocols       []string      `json:"protocols"`
	Ports           []int         `json:"ports"`
	TimeoutMS       int           `json:"timeout_ms"`
	ContractVersion int           `json:"contract_version,omitempty"`
	Targets         []ProbeTarget `json:"targets,omitempty"`
}

// Check is one raw TCP probe result. Vantage fields are assigned by CP.
type Check struct {
	Layer      string    `json:"layer"`
	Target     string    `json:"target"`
	Protocol   string    `json:"protocol,omitempty"`
	Outcome    string    `json:"outcome"`
	LatencyMS  int64     `json:"latency_ms"`
	CheckedAt  time.Time `json:"checked_at"`
	ErrorClass string    `json:"error_class,omitempty"`
}

type Response struct {
	Checks []Check `json:"checks"`
}

// Server serves POST /probe and GET /healthz.
type Server struct {
	Token        string
	AllowedPorts map[int]bool
	MaxTimeout   time.Duration
	Now          func() time.Time
	Targets      map[netip.Addr]AllowedNode
	// Dialer is replaceable in tests; production uses net.Dialer with the
	// per-request timeout.
	DialContext func(ctx context.Context, network, address string) (net.Conn, error)
}

func NewServer(token string) *Server {
	return &Server{
		Token:        strings.TrimSpace(token),
		AllowedPorts: DefaultAllowedPorts(),
		MaxTimeout:   time.Duration(MaxTimeoutMS) * time.Millisecond,
		Now:          time.Now,
	}
}

// LoadTokenFile reads a 0600 token file. Group/other permissions or symlinks
// are rejected so the shared secret cannot be exposed accidentally.
func LoadTokenFile(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", fmt.Errorf("read token file: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("token file must not be a symlink")
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("token file must be a regular file")
	}
	if info.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("token file %s must have 0600 permissions, got %04o", path, info.Mode().Perm())
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read token file: %w", err)
	}
	token := strings.TrimSpace(string(b))
	if len(token) < 16 {
		return "", errors.New("token file must contain at least 16 characters")
	}
	if strings.ContainsAny(token, " \t\r\n") {
		return "", errors.New("token file must contain one token without whitespace")
	}
	return token, nil
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("POST /probe", s.handleProbe)
	return mux
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleProbe(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(r) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="avari-probe-sensor"`)
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBody)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var req Request
	if err := dec.Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(req.IP))
	if err != nil || !addr.IsValid() || addr.Zone() != "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ip must be a valid IP address"})
		return
	}
	if req.ContractVersion == 2 {
		s.handleProtocolProbes(w, r, addr.Unmap(), req)
		return
	}
	if req.ContractVersion != 0 && req.ContractVersion != 1 || len(req.Targets) > 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported contract version"})
		return
	}
	ports, err := s.validatedPorts(req.Ports)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if s.Targets != nil {
		allowed, ok := s.Targets[addr.Unmap()]
		if !ok || !allowed.legacyPortsAllowed(ports) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "probe target not allowed"})
			return
		}
	}
	host := addr.String()
	timeout := s.timeoutFor(req.TimeoutMS)
	checks := make([]Check, 0, len(ports))
	for _, port := range ports {
		checks = append(checks, s.probePort(r.Context(), host, port, req.Protocols, timeout))
	}
	writeJSON(w, http.StatusOK, Response{Checks: checks})
}

func (s *Server) authorized(r *http.Request) bool {
	if s.Token == "" {
		return false
	}
	header := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if !strings.HasPrefix(header, prefix) {
		return false
	}
	got := strings.TrimPrefix(header, prefix)
	if len(got) != len(s.Token) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(s.Token)) == 1
}

func (s *Server) validatedPorts(ports []int) ([]int, error) {
	if len(ports) == 0 {
		return nil, errors.New("ports must not be empty")
	}
	allowed := s.AllowedPorts
	if allowed == nil {
		allowed = DefaultAllowedPorts()
	}
	seen := map[int]bool{}
	out := make([]int, 0, len(ports))
	for _, port := range ports {
		if port <= 0 || port > 65535 {
			return nil, fmt.Errorf("port %d is not allowed", port)
		}
		if !allowed[port] {
			return nil, fmt.Errorf("port %d is not allowed", port)
		}
		if seen[port] {
			continue
		}
		seen[port] = true
		out = append(out, port)
		if len(out) > maxPortsPerProbe {
			return nil, errors.New("too many ports")
		}
	}
	return out, nil
}

func (s *Server) timeoutFor(ms int) time.Duration {
	if ms <= 0 {
		ms = DefaultTimeoutMS
	}
	maxMS := MaxTimeoutMS
	if s.MaxTimeout > 0 {
		maxMS = int(s.MaxTimeout / time.Millisecond)
	}
	if ms > maxMS {
		ms = maxMS
	}
	return time.Duration(ms) * time.Millisecond
}

func (s *Server) probePort(ctx context.Context, host string, port int, protocols []string, timeout time.Duration) Check {
	addr := net.JoinHostPort(host, fmt.Sprint(port))
	now := s.Now
	if now == nil {
		now = time.Now
	}
	checkedAt := now().UTC()
	start := time.Now()
	dialCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	dial := s.DialContext
	if dial == nil {
		d := net.Dialer{Timeout: timeout}
		dial = d.DialContext
	}
	conn, err := dial(dialCtx, "tcp", addr)
	latency := time.Since(start).Milliseconds()
	check := Check{
		Layer: "tcp", Target: addr, Protocol: ProtocolForPort(port, protocols),
		LatencyMS: latency, CheckedAt: checkedAt,
	}
	if err != nil {
		check.Outcome = classifyDialError(err)
		return check
	}
	_ = conn.Close()
	check.Outcome = "ok"
	return check
}

func classifyDialError(err error) string {
	if err == nil {
		return "ok"
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "timeout"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return "refused"
	}
	if errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNABORTED) {
		return "reset"
	}
	if errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.ENETUNREACH) {
		return "blocked"
	}
	s := strings.ToLower(err.Error())
	switch {
	case strings.Contains(s, "timeout") || strings.Contains(s, "deadline"):
		return "timeout"
	case strings.Contains(s, "refused"):
		return "refused"
	case strings.Contains(s, "reset"):
		return "reset"
	case strings.Contains(s, "no route") || strings.Contains(s, "unreachable"):
		return "blocked"
	default:
		return "error"
	}
}

// ProtocolForPort maps well-known project ports to protocol names when the
// request provides matching protocols. Returns "" when the mapping is not
// unambiguous.
func ProtocolForPort(port int, protocols []string) string {
	matched := ""
	for _, p := range protocols {
		name := strings.ToLower(strings.TrimSpace(p))
		if name == "" {
			continue
		}
		if protocolcatalog.HasProbePort(name, port) {
			if matched != "" && matched != name {
				return ""
			}
			matched = name
		}
	}
	if matched != "" {
		return matched
	}
	if len(protocols) == 1 {
		return strings.ToLower(strings.TrimSpace(protocols[0]))
	}
	return ""
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
