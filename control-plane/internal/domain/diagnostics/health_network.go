package diagnostics

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"avari-control-plane/internal/config"
	"avari-control-plane/internal/gate"
	"avari-control-plane/internal/gate/generated"
	"avari-control-plane/internal/protocolcatalog"
	"avari-control-plane/internal/store"
)

func catalogPort(protocol string) int {
	ports := protocolcatalog.ProbePortsFor(protocol)
	if len(ports) == 0 {
		return 0
	}
	return ports[0]
}

func portValue(port *int) int {
	if port != nil {
		return *port
	}
	return 0
}

func validProbeTarget(target config.HealthProbeTarget) bool {
	if target.Port < 1 || target.Port > 65535 {
		return false
	}
	switch target.Protocol {
	case "mieru", "vless":
		return target.Transport == "tcp"
	case "hy2":
		return target.Transport == "quic"
	case "awg":
		return target.Transport == "udp"
	case "qeli":
		return target.Transport == "tcp" || target.Transport == "udp" || target.Transport == "quic"
	case "trusttunnel":
		return target.Transport == "tls" || target.Transport == "quic"
	default:
		return false
	}
}

func nodeProbePlan(nw store.NodeWithCapabilities, status *generated.StatusResponse, cfg config.DiagnosticsConfig, hostFresh bool) ([]config.HealthProbeTarget, []ProbeCheck) {
	plan := []config.HealthProbeTarget{}
	local := []ProbeCheck{}
	caps := map[string]bool{}
	direct := map[string]bool{}
	for _, cap := range nw.Capabilities {
		if cap.Direct || cap.CascadeEntry || cap.CascadeExit {
			caps[cap.Protocol] = true
		}
		direct[cap.Protocol] = cap.Direct
	}
	seen := map[config.HealthProbeTarget]bool{}
	add := func(protocol, transport string, port int) {
		t := config.HealthProbeTarget{Protocol: protocol, Transport: transport, Port: port}
		if caps[protocol] && validProbeTarget(t) && !seen[t] && len(plan) < 8 {
			plan = append(plan, t)
			seen[t] = true
		}
	}
	lazy := status != nil && status.Mita.UsersCount != nil && *status.Mita.UsersCount == 0 &&
		!status.Mita.ProxyRunning && (status.Mita.DaemonRunning || status.Mita.Installed && status.Mita.SystemdActive)
	mieruPort := catalogPort("mieru")
	if status != nil && portValue(status.Mita.Port) > 0 {
		mieruPort = *status.Mita.Port
	}
	explicitNoTCP := nw.Node.ProbeTCPPorts != nil && len(*nw.Node.ProbeTCPPorts) == 0
	for _, t := range cfg.HealthProbeOverrides[nw.Node.Slug] {
		if t.Protocol == "mieru" && (explicitNoTCP || lazy && t.Port == mieruPort) {
			continue
		}
		add(t.Protocol, t.Transport, t.Port)
	}
	overridden := func(protocol string) bool {
		for _, t := range cfg.HealthProbeOverrides[nw.Node.Slug] {
			if t.Protocol == protocol && validProbeTarget(t) {
				return true
			}
		}
		return false
	}
	if direct["mieru"] {
		if lazy {
			local = append(local, ProbeCheck{Vantage: "control", VantageKind: "control", Layer: "service", Target: "mita", Protocol: "mieru", Outcome: "ok", ErrorClass: "lazy_idle"})
		} else if status != nil && status.Mita.UsersCount != nil && *status.Mita.UsersCount > 0 && !status.Mita.ProxyRunning {
			local = append(local, ProbeCheck{Vantage: "control", VantageKind: "control", Layer: "service", Target: "mita", Protocol: "mieru", Outcome: "refused", ErrorClass: "proxy_not_running"})
		}
		if !overridden("mieru") && !explicitNoTCP {
			ports := tcpPortsForTarget(cfg.TCPPorts, nw.Node.ProbeTCPPorts, nil)
			if nw.Node.ProbeTCPPorts == nil && status != nil && portValue(status.Mita.Port) > 0 {
				ports = []int{mieruPort}
			}
			for _, port := range ports {
				if !lazy || port != mieruPort {
					add("mieru", "tcp", port)
				}
			}
		}
	}
	if !overridden("hy2") {
		port := catalogPort("hy2")
		if status != nil && portValue(status.Hysteria.Port) > 0 {
			port = *status.Hysteria.Port
		}
		add("hy2", "quic", port)
	}
	if status != nil && !overridden("awg") {
		if hostFresh {
			for _, iface := range status.HostHealth.AwgInterfaces {
				add("awg", "udp", iface.ListenPort)
			}
		} else if status.Amneziawg.SystemdActive != nil && *status.Amneziawg.SystemdActive {
			add("awg", "udp", portValue(status.Amneziawg.Port))
		}
	}
	if hostFresh {
		if !overridden("qeli") {
			add("qeli", "tcp", portValue(status.HostHealth.QeliPort))
		}
		if !overridden("trusttunnel") {
			add("trusttunnel", "tls", portValue(status.HostHealth.TrusttunnelPort))
		}
	}
	if !overridden("vless") {
		add("vless", "tcp", catalogPort("vless"))
	}
	if status != nil && hostFresh {
		for _, unit := range status.HostHealth.Services {
			var protocol string
			switch unit.Name {
			case "avari-mieru-cascade.service":
				protocol = "mieru"
			case "avari-hysteria-direct.service", "avari-hysteria-cascade.service", "avari-hysteria-service.service":
				protocol = "hy2"
			}
			if !caps[protocol] {
				continue
			}
			switch unit.State {
			case "active":
				local = append(local, ProbeCheck{Vantage: "control", VantageKind: "control", Layer: "service", Target: unit.Name, Protocol: protocol, Outcome: "ok"})
			case "failed":
				local = append(local, ProbeCheck{Vantage: "control", VantageKind: "control", Layer: "service", Target: unit.Name, Protocol: protocol, Outcome: "refused", ErrorClass: "unit_failed"})
			}
		}
		if caps["awg"] && len(status.HostHealth.AwgInterfaces) > 0 {
			local = append(local, ProbeCheck{Vantage: "control", VantageKind: "control", Layer: "service", Target: "AWG", Protocol: "awg", Outcome: "ok"})
		}
	}
	return plan, local
}

func expectedProtocolResult(host string, targets []config.HealthProbeTarget, check ProbeCheck) bool {
	for _, target := range targets {
		if check.Protocol == target.Protocol && check.Layer == target.Transport &&
			check.Target == net.JoinHostPort(host, strconv.Itoa(target.Port)) {
			return true
		}
	}
	return false
}

func (p *NetworkDiagnosticProber) probeProtocol(ctx context.Context, host, domain string, target config.HealthProbeTarget, now time.Time) ProbeCheck {
	if target.Transport == "tcp" {
		c := probeTCPWithDialer(ctx, p.directDialer(), p.timeout(), host, target.Port, now)
		c.Protocol = target.Protocol
		return c
	}
	addr := net.JoinHostPort(host, strconv.Itoa(target.Port))
	if domain == "" {
		domain = host
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, p.timeout())
	defer cancel()
	var err error
	response := ""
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
		response, err = probeQUIC(ctx, addr, domain)
	}
	outcome, class := classifyNetError(err)
	if response != "" {
		class = response
	}
	var cert *tls.CertificateVerificationError
	if errors.As(err, &cert) {
		outcome, class = "ok", "certificate_invalid"
	}
	return ProbeCheck{Vantage: "control", VantageKind: "control", Layer: target.Transport, Target: addr,
		Protocol: target.Protocol, Outcome: outcome, ErrorClass: class, CheckedAt: now, LatencyMS: time.Since(start).Milliseconds()}
}

func (p *NetworkDiagnosticProber) probeMatrix(ctx context.Context, target DiagnosticTarget, plan []config.HealthProbeTarget, now time.Time) []ProbeCheck {
	checks := []ProbeCheck{}
	for _, t := range plan {
		check := p.probeProtocol(ctx, target.IP, target.Domain, t, now)
		checks = append(checks, check)
		if t.Protocol == "mieru" && p.FallbackDialer != nil && needsFallbackProbe([]ProbeCheck{check}) {
			fb := p.probeTCPFallback(ctx, p.fallbackTimeout(), target.IP, t.Port, now)
			fb.Protocol = "mieru"
			checks = append(checks, fb)
		}
	}
	legacyPorts := []int{}
	for _, t := range plan {
		if t.Protocol == "mieru" && protocolcatalog.HasProbePort("mieru", t.Port) {
			legacyPorts = append(legacyPorts, t.Port)
		}
	}
	for _, ep := range p.Cfg.ExternalProbes {
		switch {
		case ep.ContractVersion == 2 && len(plan) > 0:
			checks = append(checks, p.probeSensor(ctx, ep, target, nil, plan)...)
		case len(legacyPorts) > 0:
			for _, c := range p.probeExternal(ctx, ep, target, legacyPorts) {
				if c.Layer == "tcp" && expectedProtocolResult(target.IP, plan, ProbeCheck{Protocol: "mieru", Layer: c.Layer, Target: c.Target}) {
					c.Protocol = "mieru"
					checks = append(checks, c)
				} else if c.Layer == "sensor" {
					checks = append(checks, c)
				}
			}
		case len(plan) > 0:
			checks = append(checks, ProbeCheck{Vantage: ep.ID, VantageKind: ep.VantageKind, Layer: "sensor", Outcome: "error", ErrorClass: "sensor_protocol_unsupported", CheckedAt: now})
		}
	}
	return checks
}

func (s *Service) collectMatrix(ctx context.Context, nw store.NodeWithCapabilities, now time.Time) (*store.NodeDiagnostic, error) {
	p, ok := s.prober().(*NetworkDiagnosticProber)
	if !s.Cfg.Diagnostics.HealthMatrixShadow || !ok {
		return s.collectNodeDiagnostic(ctx, nw, now)
	}
	status := s.gateObservation(nw.Node.ID, now)
	hostFresh := status != nil && status.HostHealth != nil && resourceSnapshot(status.HostHealth, now).Fresh
	plan, checks := nodeProbePlan(nw, status, s.Cfg.Diagnostics, hostFresh)
	for i := range checks {
		checks[i].CheckedAt = now
	}
	if addr, err := netip.ParseAddr(strings.TrimSpace(nw.Node.IP)); err == nil && addr.Zone() == "" {
		target := DiagnosticTarget{
			NodeID: nw.Node.ID, Slug: nw.Node.Slug, IP: addr.Unmap().String(), Domain: nw.Node.Domain, Capabilities: nw.Capabilities,
		}
		checks = append(checks, p.probeMatrix(ctx, target, plan, now)...)
		checks = append(checks, s.auxHealthChecks(ctx, p, target, now)...)
	}
	if at := nw.Node.LastCheckedAt; at != nil {
		outcome := "error"
		probe := gate.StatusProbe{Path: "unknown"}
		if nw.Node.GateReachable {
			outcome = "ok"
			if source, ok := s.Cascade.(interface {
				GateProbe(string, time.Time) gate.StatusProbe
			}); ok {
				if observation := source.GateProbe(nw.Node.ID, *at); observation.Path != "" {
					probe = observation
				}
			}
		}
		checks = append(checks, ProbeCheck{Vantage: "control", VantageKind: "control", Layer: "gate", Target: "Gate",
			Outcome: outcome, ErrorClass: nw.Node.LastErrorClass, CheckedAt: *at, Path: probe.Path, LatencyMS: probe.LatencyMS})
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	raw, err := json.Marshal(checks)
	return &store.NodeDiagnostic{NodeID: nw.Node.ID, CheckedAt: now, ResultsJSON: string(raw), UpdatedAt: now}, err
}

func (s *Service) RunHealthMatrixOnce(ctx context.Context) (int, error) {
	if !s.Cfg.Diagnostics.HealthMatrixShadow {
		return 0, nil
	}
	nodes, err := s.DB().ListNodesWithCapabilities(ctx)
	if err != nil {
		return 0, err
	}
	var workers sync.WaitGroup
	limit := make(chan struct{}, min(8, positiveInt(s.Cfg.Diagnostics.HealthParallelism, 3)))
	var mu sync.Mutex
	checked := 0
	for _, n := range nodes {
		if !n.Node.Enabled || ctx.Err() != nil {
			continue
		}
		select {
		case <-ctx.Done():
			continue
		case limit <- struct{}{}:
		}
		workers.Go(func() {
			defer func() { <-limit }()
			checkCtx, cancel := context.WithTimeout(ctx, time.Minute)
			defer cancel()
			err := s.recordMatrixObservation(checkCtx, n, "auto")
			if err != nil {
				if ctx.Err() == nil {
					s.Log.Warn("health matrix observation failed", "node_id", n.Node.ID, "error", err.Error())
				}
				return
			}
			mu.Lock()
			checked++
			mu.Unlock()
		})
	}
	workers.Wait()
	return checked, nil
}
