package diagnostics

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

const (
	dnsTLSPeriod      = 5 * time.Minute
	certificatePeriod = 6 * time.Hour
)

func dnsResult(ctx context.Context, address, host, expected string, now time.Time, timeout time.Duration) ProbeCheck {
	resolver := net.DefaultResolver
	id := "system"
	if address != "" {
		id = address
		resolver = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, address)
		}}
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	expires := now.Add(3 * dnsTLSPeriod)
	c := ProbeCheck{Vantage: "control", VantageKind: "control", Layer: "dns", Target: host, Protocol: id,
		CheckedAt: now, ExpiresAt: &expires, Outcome: "error", ErrorClass: "dns_lookup_failed"}
	want, err := netip.ParseAddr(expected)
	if err != nil {
		return c
	}
	result, err := resolver.LookupNetIP(ctx, "ip", strings.TrimSuffix(host, ".")+".")
	c.LatencyMS = time.Since(start).Milliseconds()
	if err != nil {
		return c
	}
	c.Outcome, c.ErrorClass = "refused", "dns_address_mismatch"
	for _, addr := range result {
		if addr.Unmap() == want.Unmap() {
			c.Outcome, c.ErrorClass = "ok", ""
			break
		}
	}
	return c
}

func certificateCheck(ctx context.Context, health ProbeCheck, domain string, timeout time.Duration) ProbeCheck {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	health.Layer = "certificate"
	start := time.Now()
	conn, err := (&tls.Dialer{Config: &tls.Config{ServerName: domain, MinVersion: tls.VersionTLS12}}).DialContext(ctx, "tcp", health.Target)
	health.LatencyMS = time.Since(start).Milliseconds()
	health.Outcome, health.ErrorClass = classifyTLSError(err)
	if err != nil {
		var cert *tls.CertificateVerificationError
		if errors.As(err, &cert) && len(cert.UnverifiedCertificates) > 0 {
			at := cert.UnverifiedCertificates[0].NotAfter
			health.ExpiresAt = &at
			health.Outcome, health.ErrorClass = "refused", "certificate_invalid"
		}
		return health
	}
	defer conn.Close()
	if certs := conn.(*tls.Conn).ConnectionState().PeerCertificates; len(certs) > 0 {
		at := certs[0].NotAfter
		health.ExpiresAt = &at
	}
	return health
}

func (s *Service) auxHealthChecks(ctx context.Context, p *NetworkDiagnosticProber, target DiagnosticTarget, now time.Time) []ProbeCheck {
	if target.Domain == "" {
		return nil
	}
	var old []ProbeCheck
	if observed, err := s.DB().LatestHealthMatrixSample(ctx, target.NodeID); err == nil {
		old = DecodeProbeChecks(observed.ChecksJSON)
	}
	cache := func(layer, name, protocol string, maxAge time.Duration) *ProbeCheck {
		for _, c := range old {
			if c.Layer == layer && c.Target == name && c.Protocol == protocol && now.Sub(c.CheckedAt) < maxAge {
				return &c
			}
		}
		return nil
	}
	out := []ProbeCheck{}
	resolvers := append([]string{""}, s.Cfg.Diagnostics.HealthDNSResolvers...)
	for _, addr := range resolvers[:min(len(resolvers), 4)] {
		id := addr
		if addr == "" {
			id = "system"
		} else if resolver, err := netip.ParseAddrPort(addr); err != nil || resolver.Port() == 0 {
			continue
		}
		if previous := cache("dns", target.Domain, id, dnsTLSPeriod); previous != nil {
			out = append(out, *previous)
		} else {
			out = append(out, dnsResult(ctx, addr, target.Domain, target.IP, now, p.timeout()))
		}
	}
	for _, spec := range p.Cfg.TLSProbes {
		if spec.Port < 1 || spec.Port > 65535 || spec.Protocol != "" && !hasProtocolCap(target.Capabilities, spec.Protocol) {
			continue
		}
		addr := net.JoinHostPort(target.IP, strconv.Itoa(spec.Port))
		if previous := cache("tls", addr, spec.Protocol, dnsTLSPeriod); previous != nil {
			out = append(out, *previous)
		} else {
			out = append(out, probeTLS(ctx, p.timeout(), target.IP, target.Domain, spec.Port, spec.Protocol, now))
		}
		if previous := cache("certificate", addr, spec.Protocol, certificatePeriod); previous != nil {
			out = append(out, *previous)
		} else {
			out = append(out, certificateCheck(ctx, ProbeCheck{Vantage: "control", VantageKind: "control", Target: addr,
				Protocol: spec.Protocol, CheckedAt: now}, target.Domain, p.timeout()))
		}
	}
	return out
}
