package probesensor

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

type ProbeTarget struct {
	Protocol  string `json:"protocol"`
	Transport string `json:"transport"`
	Port      int    `json:"port"`
}

type AllowedNode struct {
	Domain  string        `json:"domain"`
	Targets []ProbeTarget `json:"targets"`
}

func (n AllowedNode) legacyPortsAllowed(ports []int) bool {
	for _, port := range ports {
		if !slices.ContainsFunc(n.Targets, func(t ProbeTarget) bool { return t.Port == port && t.Transport == "tcp" }) {
			return false
		}
	}
	return true
}

func validTarget(t ProbeTarget) bool {
	if t.Port < 1 || t.Port > 65535 {
		return false
	}
	switch t.Protocol {
	case "mieru", "vless":
		return t.Transport == "tcp"
	case "hy2":
		return t.Transport == "quic"
	case "awg":
		return t.Transport == "udp"
	case "qeli":
		return t.Transport == "tcp" || t.Transport == "udp" || t.Transport == "quic"
	case "trusttunnel":
		return t.Transport == "tls" || t.Transport == "quic"
	default:
		return false
	}
}

func LoadAllowedTargets(path string) (map[netip.Addr]AllowedNode, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	dec := json.NewDecoder(io.LimitReader(file, 1<<20))
	dec.DisallowUnknownFields()
	var raw map[string]AllowedNode
	if err := dec.Decode(&raw); err != nil {
		return nil, err
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, errors.New("invalid probe allowlist file")
	}
	if len(raw) == 0 {
		return nil, errors.New("probe allowlist is empty")
	}
	out := make(map[netip.Addr]AllowedNode, len(raw))
	for label, node := range raw {
		addr, err := netip.ParseAddr(label)
		if err != nil || addr.Zone() != "" || !addr.IsGlobalUnicast() || len(node.Targets) == 0 || len(node.Targets) > maxPortsPerProbe {
			return nil, errors.New("invalid node in probe allowlist")
		}
		for _, t := range node.Targets {
			if !validTarget(t) {
				return nil, errors.New("invalid protocol target in probe allowlist")
			}
		}
		if _, ok := out[addr.Unmap()]; ok {
			return nil, errors.New("duplicate address in probe allowlist")
		}
		out[addr.Unmap()] = node
	}
	return out, nil
}

func (s *Server) handleProtocolProbes(w http.ResponseWriter, r *http.Request, addr netip.Addr, req Request) {
	if len(req.Targets) == 0 || len(req.Targets) > maxPortsPerProbe || len(req.Ports) > 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid targets"})
		return
	}
	node, ok := s.Targets[addr]
	if !ok || !strings.EqualFold(strings.TrimSuffix(node.Domain, "."), strings.TrimSuffix(req.Domain, ".")) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "probe target not allowed"})
		return
	}
	targets := []ProbeTarget{}
	for _, t := range req.Targets {
		if !validTarget(t) || !slices.Contains(node.Targets, t) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "probe target not allowed"})
			return
		}
		if !slices.Contains(targets, t) {
			targets = append(targets, t)
		}
	}
	timeout := s.timeoutFor(req.TimeoutMS)
	checks := make([]Check, 0, len(targets))
	for _, target := range targets {
		checks = append(checks, s.probeProtocol(r.Context(), addr.String(), node.Domain, target, timeout))
	}
	writeJSON(w, http.StatusOK, Response{Checks: checks})
}

func (s *Server) probeProtocol(ctx context.Context, host, domain string, target ProbeTarget, timeout time.Duration) Check {
	if target.Transport == "tcp" {
		check := s.probePort(ctx, host, target.Port, []string{target.Protocol}, timeout)
		check.Protocol = target.Protocol
		return check
	}
	addr := net.JoinHostPort(host, strconv.Itoa(target.Port))
	if domain == "" {
		domain = host
	}
	now := s.Now
	if now == nil {
		now = time.Now
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	start := time.Now()
	var err error
	class := ""
	switch target.Transport {
	case "tls":
		conn, dialErr := (&tls.Dialer{Config: &tls.Config{ServerName: domain, NextProtos: []string{"h2"}, MinVersion: tls.VersionTLS12}}).DialContext(ctx, "tcp", addr)
		err = dialErr
		if err == nil {
			_ = conn.Close()
		}
	case "udp":
		err = probeUDP(ctx, addr)
	case "quic":
		class, err = probeQUIC(ctx, addr, domain)
	}
	outcome := classifyDialError(err)
	var cert *tls.CertificateVerificationError
	if errors.As(err, &cert) {
		outcome, class = "ok", "certificate_invalid"
	}
	return Check{Layer: target.Transport, Protocol: target.Protocol, Target: addr,
		CheckedAt: now().UTC(), Outcome: outcome, LatencyMS: time.Since(start).Milliseconds(), ErrorClass: class}
}
