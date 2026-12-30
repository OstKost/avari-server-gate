package diagnostics

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"avari-control-plane/internal/config"
	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/gate"
	"avari-control-plane/internal/store"
)

// ProbeCheck — результат одной сетевой/протокольной проверки узла.
// Детали (vantage, layer, outcome) отдаются только администраторам.
type ProbeCheck struct {
	Vantage     string     `json:"vantage"`
	VantageKind string     `json:"vantage_kind"` // control|ru|global
	Layer       string     `json:"layer"`        // gate|tcp|tls|protocol|sensor
	Target      string     `json:"target"`
	Protocol    string     `json:"protocol,omitempty"`
	Outcome     string     `json:"outcome"` // ok|timeout|reset|refused|blocked|error
	ErrorClass  string     `json:"error_class,omitempty"`
	LatencyMS   int64      `json:"latency_ms"`
	CheckedAt   time.Time  `json:"checked_at"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
	Path        string     `json:"path,omitempty"`
}

type DiagnosticTarget struct {
	NodeID       string
	Slug         string
	DisplayName  string
	IP           string
	Domain       string
	Capabilities []store.NodeCapability
	// ProbeTCPPorts — per-node список TCP-портов диагностики из узла.
	// nil = используется глобальный diagnostics.tcp_ports; явный [] = TCP-пробы
	// для узла не выполняются.
	ProbeTCPPorts *[]int
	// SkipTCPPorts перечисляет TCP-порты, которые для этого узла штатно
	// простаивают (например, Mieru Direct при lazy-idle mita с 0 пользователей)
	// и не должны проверяться ни control-пробой, ни внешними сенсорами.
	SkipTCPPorts []int
}

// MitaStatus — подмножество ответа Gate /v1/status, нужное диагностике для
// распознавания штатного lazy-idle режима mita (без пользователей прокси не
// запускается). Секреты и прочие поля статуса сюда не попадают.
type MitaStatus struct {
	Installed     bool `json:"installed"`
	SystemdActive bool `json:"systemd_active"`
	DaemonRunning bool `json:"daemon_running"`
	ProxyRunning  bool `json:"proxy_running"`
	Port          int  `json:"port"`
	UsersCount    int  `json:"users_count"`
}

// LazyIdle сообщает, что mita установлена/готова, но прокси штатно не запущен,
// потому что пользователей ещё нет. При наличии пользователей или запущенном
// прокси это уже не lazy-idle и порт нужно проверять как обычно.
func (m MitaStatus) LazyIdle() bool {
	if m.ProxyRunning || m.UsersCount > 0 {
		return false
	}
	return m.DaemonRunning || (m.Installed && m.SystemdActive)
}

// DiagnosticProber выполняет активные проверки узла и возвращает сырые результаты.
type DiagnosticProber interface {
	Probe(ctx context.Context, target DiagnosticTarget) ([]ProbeCheck, error)
}

// TCPDialer — минимальный интерфейс dialer для fallback-пробы (в проде —
// gate.JumpDialer через SSH jump-хост, в тестах — fake).
type TCPDialer interface {
	DialContext(ctx context.Context, network, addr string) (net.Conn, error)
}

type NetworkDiagnosticProber struct {
	Cfg config.DiagnosticsConfig
	// DirectDialer позволяет подменить прямой TCP-dialer в тестах; nil
	// означает обычный net.Dialer.
	DirectDialer TCPDialer
	// FallbackDialer не nil включает дополнительную контрольную пробу через
	// jump-хост (например M1nas) при timeout/error/reset прямого TCP-probe.
	FallbackDialer TCPDialer
}

func NewDefaultDiagnosticProber(cfg config.DiagnosticsConfig) *NetworkDiagnosticProber {
	return &NetworkDiagnosticProber{Cfg: cfg}
}

func NewDefaultDiagnosticProberWithFallback(cfg config.DiagnosticsConfig, fallback TCPDialer) *NetworkDiagnosticProber {
	return &NetworkDiagnosticProber{Cfg: cfg, FallbackDialer: fallback}
}

func (p *NetworkDiagnosticProber) timeout() time.Duration {
	ms := p.Cfg.TimeoutMS
	if ms <= 0 {
		ms = 1500
	}
	return time.Duration(ms) * time.Millisecond
}

func (p *NetworkDiagnosticProber) Probe(ctx context.Context, target DiagnosticTarget) ([]ProbeCheck, error) {
	timeout := p.timeout()
	now := time.Now().UTC()
	host := strings.TrimSpace(target.IP)
	if host == "" {
		host = strings.TrimSpace(target.Domain)
	}
	checks := []ProbeCheck{}
	ports := tcpPortsForTarget(p.Cfg.TCPPorts, target.ProbeTCPPorts, target.SkipTCPPorts)
	if host != "" {
		directChecks := []ProbeCheck{}
		dialer := p.directDialer()
		for _, port := range ports {
			if port <= 0 || port > 65535 {
				continue
			}
			c := probeTCPWithDialer(ctx, dialer, timeout, host, port, now)
			directChecks = append(directChecks, c)
			checks = append(checks, c)
		}
		if p.FallbackDialer != nil && len(ports) > 0 && needsFallbackProbe(directChecks) {
			fbTimeout := p.fallbackTimeout()
			for _, port := range ports {
				if port <= 0 || port > 65535 {
					continue
				}
				checks = append(checks, p.probeTCPFallback(ctx, fbTimeout, host, port, now))
			}
		}
		seenTLS := map[int]bool{}
		for _, tp := range p.Cfg.TLSProbes {
			if tp.Port <= 0 || tp.Port > 65535 || seenTLS[tp.Port] {
				continue
			}
			if tp.Protocol != "" && len(target.Capabilities) > 0 && !hasProtocolCap(target.Capabilities, tp.Protocol) {
				continue
			}
			seenTLS[tp.Port] = true
			sni := strings.TrimSpace(target.Domain)
			if sni == "" {
				sni = host
			}
			checks = append(checks, probeTLS(ctx, timeout, host, sni, tp.Port, tp.Protocol, now))
		}
	}
	if len(ports) > 0 {
		for _, ep := range p.Cfg.ExternalProbes {
			checks = append(checks, p.probeExternal(ctx, ep, target, ports)...)
		}
	}
	if err := ctx.Err(); err != nil {
		return checks, err
	}
	return checks, nil
}

func hasProtocolCap(caps []store.NodeCapability, protocol string) bool {
	for _, c := range caps {
		if c.Protocol == protocol {
			return true
		}
	}
	return false
}

func hasMieruCapability(caps []store.NodeCapability) bool {
	return hasProtocolCap(caps, "mieru")
}

// tcpPortsForTarget вычисляет эффективный список TCP-портов диагностики:
// явный per-node список (включая пустой) имеет приоритет над глобальным;
// nil-указатель означает fallback на diagnostics.tcp_ports.
// TCPPortsForTarget exposes the effective per-node TCP-port list for tests
// and compatibility wrappers.
func TCPPortsForTarget(cfgPorts []int, probePorts *[]int, skipPorts []int) []int {
	return tcpPortsForTarget(cfgPorts, probePorts, skipPorts)
}

func tcpPortsForTarget(cfgPorts []int, probePorts *[]int, skipPorts []int) []int {
	var ports []int
	if probePorts != nil {
		ports = append([]int(nil), (*probePorts)...)
	} else {
		ports = append([]int(nil), cfgPorts...)
		if len(ports) == 0 {
			ports = []int{28443}
		}
	}
	if len(skipPorts) == 0 {
		return ports
	}
	skip := make(map[int]bool, len(skipPorts))
	for _, port := range skipPorts {
		if port > 0 {
			skip[port] = true
		}
	}
	if len(skip) == 0 {
		return ports
	}
	out := make([]int, 0, len(ports))
	for _, port := range ports {
		if skip[port] {
			continue
		}
		out = append(out, port)
	}
	return out
}

func needsFallbackProbe(checks []ProbeCheck) bool {
	for _, c := range checks {
		if c.Layer != "tcp" {
			continue
		}
		// refused/ok означают, что путь с Moria до узла работает; fallback нужен
		// только при timeout/host_unreachable/error (и прочих не-ok/refused).
		if c.Outcome != "ok" && c.Outcome != "refused" {
			return true
		}
	}
	return false
}

func (p *NetworkDiagnosticProber) fallbackTimeout() time.Duration {
	if p.Cfg.ProbeFallback.TimeoutMS > 0 {
		return time.Duration(p.Cfg.ProbeFallback.TimeoutMS) * time.Millisecond
	}
	return p.timeout()
}

func (p *NetworkDiagnosticProber) probeTCPFallback(ctx context.Context, timeout time.Duration, host string, port int, checkedAt time.Time) ProbeCheck {
	vantageID := strings.TrimSpace(p.Cfg.ProbeFallback.ID)
	if vantageID == "" {
		vantageID = "m1nas"
	}
	vantageKind := strings.TrimSpace(p.Cfg.ProbeFallback.VantageKind)
	if vantageKind == "" {
		vantageKind = "ru"
	}
	addr := net.JoinHostPort(host, fmt.Sprint(port))
	start := time.Now()
	dialCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, err := p.FallbackDialer.DialContext(dialCtx, "tcp", addr)
	latency := time.Since(start).Milliseconds()
	check := ProbeCheck{
		Vantage: vantageID, VantageKind: vantageKind, Layer: "tcp", Target: addr,
		LatencyMS: latency, CheckedAt: checkedAt,
	}
	if err != nil {
		var je *gate.JumpError
		if errors.As(err, &je) {
			// Проблема самого jump-хоста/ключа не является отказом узла:
			// фиксируем как ошибку сенсора (layer=sensor), классификация её
			// игнорирует, но админ видит причину.
			check.Layer = "sensor"
			check.Outcome = "error"
			check.ErrorClass = "fallback_" + je.Class
			return check
		}
		check.Outcome, check.ErrorClass = classifyNetError(err)
		return check
	}
	_ = conn.Close()
	check.Outcome = "ok"
	return check
}

func portFromTarget(target string) (int, bool) {
	_, portText, err := net.SplitHostPort(strings.TrimSpace(target))
	if err != nil {
		return 0, false
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		return 0, false
	}
	return port, true
}

func (p *NetworkDiagnosticProber) directDialer() TCPDialer {
	if p.DirectDialer != nil {
		return p.DirectDialer
	}
	return &net.Dialer{}
}

func probeTCPWithDialer(ctx context.Context, dialer TCPDialer, timeout time.Duration, host string, port int, checkedAt time.Time) ProbeCheck {
	addr := net.JoinHostPort(host, fmt.Sprint(port))
	start := time.Now()
	dialCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, err := dialer.DialContext(dialCtx, "tcp", addr)
	latency := time.Since(start).Milliseconds()
	check := ProbeCheck{
		Vantage: "control", VantageKind: "control", Layer: "tcp", Target: addr,
		LatencyMS: latency, CheckedAt: checkedAt,
	}
	if err != nil {
		check.Outcome, check.ErrorClass = classifyNetError(err)
		return check
	}
	_ = conn.Close()
	check.Outcome = "ok"
	return check
}

func probeTCP(ctx context.Context, timeout time.Duration, host string, port int, checkedAt time.Time) ProbeCheck {
	return probeTCPWithDialer(ctx, &net.Dialer{Timeout: timeout}, timeout, host, port, checkedAt)
}

func probeTLS(ctx context.Context, timeout time.Duration, host, sni string, port int, protocol string, checkedAt time.Time) ProbeCheck {
	addr := net.JoinHostPort(host, fmt.Sprint(port))
	start := time.Now()
	check := ProbeCheck{
		Vantage: "control", VantageKind: "control", Layer: "tls", Target: addr,
		Protocol: protocol, CheckedAt: checkedAt,
	}
	dialer := net.Dialer{Timeout: timeout}
	raw, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		check.LatencyMS = time.Since(start).Milliseconds()
		check.Outcome, check.ErrorClass = classifyNetError(err)
		return check
	}
	defer raw.Close()
	deadline := time.Now().Add(timeout)
	_ = raw.SetDeadline(deadline)
	tlsConn := tls.Client(raw, &tls.Config{
		ServerName:         sni,
		InsecureSkipVerify: true, // проверяем только достижимость handshake, не PKI
		MinVersion:         tls.VersionTLS12,
	})
	err = tlsConn.HandshakeContext(ctx)
	check.LatencyMS = time.Since(start).Milliseconds()
	if err != nil {
		check.Outcome, check.ErrorClass = classifyTLSError(err)
		return check
	}
	_ = tlsConn.Close()
	check.Outcome = "ok"
	return check
}

func classifyNetError(err error) (outcome, class string) {
	if err == nil {
		return "ok", ""
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "timeout", "timeout"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout", "timeout"
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return "refused", "connection_refused"
	}
	if errors.Is(err, syscall.ECONNRESET) {
		return "reset", "connection_reset"
	}
	s := strings.ToLower(err.Error())
	switch {
	case strings.Contains(s, "timeout") || strings.Contains(s, "deadline"):
		return "timeout", "timeout"
	case strings.Contains(s, "refused"):
		return "refused", "connection_refused"
	case strings.Contains(s, "reset"):
		return "reset", "connection_reset"
	case strings.Contains(s, "no route") || strings.Contains(s, "unreachable"):
		return "timeout", "host_unreachable"
	default:
		return "error", "connect_failed"
	}
}

func classifyTLSError(err error) (outcome, class string) {
	if err == nil {
		return "ok", ""
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "timeout", "tls_timeout"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout", "tls_timeout"
	}
	if errors.Is(err, syscall.ECONNRESET) || errors.Is(err, io.EOF) {
		return "reset", "tls_connection_reset"
	}
	s := strings.ToLower(err.Error())
	switch {
	case strings.Contains(s, "reset") || strings.Contains(s, "eof"):
		return "reset", "tls_connection_reset"
	case strings.Contains(s, "timeout") || strings.Contains(s, "deadline"):
		return "timeout", "tls_timeout"
	default:
		return "blocked", "tls_handshake_failed"
	}
}

type externalProbeRequest struct {
	NodeID          string                     `json:"node_id"`
	Slug            string                     `json:"slug"`
	IP              string                     `json:"ip"`
	Domain          string                     `json:"domain"`
	Protocols       []string                   `json:"protocols"`
	Ports           []int                      `json:"ports"`
	TimeoutMS       int                        `json:"timeout_ms"`
	ContractVersion int                        `json:"contract_version,omitempty"`
	Targets         []config.HealthProbeTarget `json:"targets,omitempty"`
}

type externalProbeResponse struct {
	Checks []ProbeCheck `json:"checks"`
}

func (p *NetworkDiagnosticProber) probeExternal(ctx context.Context, ep config.ExternalProbeConfig, target DiagnosticTarget, ports []int) []ProbeCheck {
	return p.probeSensor(ctx, ep, target, ports, nil)
}

func (p *NetworkDiagnosticProber) probeSensor(ctx context.Context, ep config.ExternalProbeConfig, target DiagnosticTarget, ports []int, targets []config.HealthProbeTarget) []ProbeCheck {
	timeout := p.timeout()
	if ep.TimeoutMS > 0 {
		timeout = time.Duration(ep.TimeoutMS) * time.Millisecond
	}
	vantageID := ep.ID
	if vantageID == "" {
		vantageID = ep.VantageKind
	}
	fail := func(class string) []ProbeCheck {
		url, _ := sanitizeProbeURL(ep.URL)
		return []ProbeCheck{{
			Vantage: vantageID, VantageKind: ep.VantageKind, Layer: "sensor", Target: url,
			Outcome: "error", ErrorClass: class, CheckedAt: time.Now().UTC(),
		}}
	}
	token := ""
	if ep.TokenFile != "" {
		b, err := os.ReadFile(ep.TokenFile)
		if err != nil {
			return fail("token_unavailable")
		}
		token = strings.TrimSpace(string(b))
	}
	protocols := make([]string, 0, len(target.Capabilities))
	for _, c := range target.Capabilities {
		protocols = append(protocols, c.Protocol)
	}
	request := externalProbeRequest{
		NodeID: target.NodeID, Slug: target.Slug, IP: target.IP, Domain: target.Domain,
		Protocols: protocols, Ports: ports, TimeoutMS: int(timeout / time.Millisecond),
	}
	if len(targets) > 0 {
		request.ContractVersion, request.Targets = 2, targets
	}
	body, _ := json.Marshal(request)
	// The sensor performs one TCP dial per port with timeout_ms, so the HTTP
	// call needs headroom for TLS/network overhead and sequential ports. Without
	// it every node check timing out at the sensor looks like sensor_timeout.
	requestTimeout := timeout*time.Duration(max(len(ports)+len(targets), 1)) + 1500*time.Millisecond
	if requestTimeout > 30*time.Second {
		requestTimeout = 30 * time.Second
	}
	reqCtx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, ep.URL, bytes.NewReader(body))
	if err != nil {
		return fail("invalid_url")
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	client := &http.Client{
		Transport:     &http.Transport{Proxy: nil, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		_, class := classifyNetError(err)
		return fail("sensor_" + class)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fail(fmt.Sprintf("sensor_http_%d", resp.StatusCode))
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fail("sensor_read_failed")
	}
	var parsed externalProbeResponse
	if err := json.Unmarshal(data, &parsed); err != nil {
		return fail("sensor_bad_response")
	}
	skip := make(map[int]bool, len(target.SkipTCPPorts))
	for _, port := range target.SkipTCPPorts {
		if port > 0 {
			skip[port] = true
		}
	}
	out := make([]ProbeCheck, 0, len(parsed.Checks))
	filteredSkipped := 0
	for i, c := range parsed.Checks {
		if i >= 64 {
			break
		}
		if len(targets) > 0 && !expectedProtocolResult(target.IP, targets, c) {
			continue
		}
		if len(targets) > 0 {
			received := time.Now().UTC()
			if c.CheckedAt.IsZero() || c.CheckedAt.After(received.Add(time.Minute)) || received.Sub(c.CheckedAt) > 3*time.Minute {
				continue
			}
			switch c.ErrorClass {
			case "quic_initial", "quic_retry", "quic_version_negotiation", "certificate_invalid":
			default:
				c.ErrorClass = ""
			}
			c.LatencyMS = max(0, min(c.LatencyMS, requestTimeout.Milliseconds()))
		}
		if len(targets) == 0 && c.Layer != "tcp" && c.Layer != "tls" && c.Layer != "protocol" {
			continue
		}
		if c.Layer == "tcp" && len(skip) > 0 {
			if port, ok := portFromTarget(c.Target); ok && skip[port] {
				filteredSkipped++
				continue
			}
		}
		switch c.Outcome {
		case "ok", "timeout", "reset", "refused", "blocked", "error":
		default:
			c.Outcome = "error"
		}
		// Точка наблюдения задаётся конфигом CP, а не ответом сенсора.
		c.Vantage = vantageID
		c.VantageKind = ep.VantageKind
		c.ExpiresAt = nil
		if c.CheckedAt.IsZero() {
			c.CheckedAt = time.Now().UTC()
		}
		out = append(out, c)
	}
	if len(out) == 0 {
		if filteredSkipped > 0 {
			return nil
		}
		return fail("sensor_empty")
	}
	return out
}

// ClassifyNodeDiagnostic — чистая классификация доступности по результатам
// проб и состоянию Gate. Возвращает verdict, block_type, confidence и summary.
//
// Правила статусов:
//   - available (зелёный): Gate отвечает и все сетевые пробы успешны;
//   - blocked (красный): ничего не работает — Gate недоступен и все пробы
//     неуспешны (либо сетевых проб нет вовсе);
//   - degraded (жёлтый, частично доступен): хотя бы что-то работает — Gate
//     отвечает при части/всех неуспешных пробах, либо часть точек/портов видит
//     узел, либо сеть отвечает при недоступном Gate;
//   - unknown: недостаточно данных (например, одиночная контрольная точка без
//     Gate-подтверждения).
func ClassifyNodeDiagnostic(gateHealthy bool, checks []ProbeCheck) (verdict, blockType, confidence, summary string) {
	type stats struct {
		tcpChecks, tcpOK, tcpFail       int
		protoChecks, protoOK, protoFail int
		protoResetOrBlocked             int
		tcpRefused                      int
	}
	byKind := map[string]*stats{}
	get := func(kind string) *stats {
		if kind != "ru" && kind != "global" {
			kind = "control"
		}
		st := byKind[kind]
		if st == nil {
			st = &stats{}
			byKind[kind] = st
		}
		return st
	}
	hasNet := false
	anyTCPRefused := false
	for _, c := range checks {
		if c.Layer != "tcp" && c.Layer != "tls" && c.Layer != "protocol" {
			continue
		}
		hasNet = true
		st := get(c.VantageKind)
		if c.Layer == "tcp" {
			st.tcpChecks++
			if c.Outcome == "ok" {
				st.tcpOK++
			} else {
				st.tcpFail++
				if c.Outcome == "refused" {
					st.tcpRefused++
					anyTCPRefused = true
				}
			}
		} else {
			st.protoChecks++
			if c.Outcome == "ok" {
				st.protoOK++
			} else {
				st.protoFail++
				if c.Outcome == "reset" || c.Outcome == "blocked" {
					st.protoResetOrBlocked++
				}
			}
		}
	}
	if !hasNet {
		if gateHealthy {
			return "available", "none", "low", "Gate доступен; сетевые проверки ещё не выполнялись"
		}
		return "blocked", "service", "low", "Gate/сервис узла не отвечает; сетевые проверки не выполнялись"
	}
	totalTCP, totalTCPOK, totalTCPFail := 0, 0, 0
	totalProto, totalProtoOK, totalProtoFail, totalProtoResetBlocked := 0, 0, 0, 0
	for _, st := range byKind {
		totalTCP += st.tcpChecks
		totalTCPOK += st.tcpOK
		totalTCPFail += st.tcpFail
		totalProto += st.protoChecks
		totalProtoOK += st.protoOK
		totalProtoFail += st.protoFail
		totalProtoResetBlocked += st.protoResetOrBlocked
	}
	totalOK := totalTCPOK + totalProtoOK
	totalFail := totalTCPFail + totalProtoFail
	ru := byKind["ru"]
	global := byKind["global"]
	control := byKind["control"]

	// ТСПУ: блокировка видна с российской точки, но не с внешней/контрольной.
	// Это частичная доступность: с других точек узел работает, поэтому статус
	// жёлтый (degraded), а block_type сохраняет причину tspu.
	tspuSummary, tspuConfidence := "", ""
	if ru != nil {
		ruTransportFail := ru.tcpChecks > 0 && ru.tcpOK == 0 && ru.tcpFail > 0
		ruProtoFail := ru.protoChecks > 0 && ru.protoOK == 0 && ru.protoFail > 0 && !ruTransportFail
		if ruTransportFail {
			if global != nil && global.tcpOK > 0 {
				tspuSummary, tspuConfidence = "TCP недоступен из РФ, но доступен с внешней точки — блокировка ТСПУ; узел частично доступен", "high"
			} else if control != nil && control.tcpOK > 0 {
				tspuSummary, tspuConfidence = "TCP недоступен с RU-точки, но доступен с контрольной — вероятно ТСПУ; узел частично доступен", "medium"
			}
		}
		if ruProtoFail {
			if global != nil && global.protoOK > 0 {
				tspuSummary, tspuConfidence = "Протокол/TLS заблокирован из РФ, но проходит с внешней точки — ТСПУ; узел частично доступен", "high"
			} else if control != nil && control.protoOK > 0 {
				tspuSummary, tspuConfidence = "Протокол/TLS заблокирован с RU-точки — вероятно ТСПУ; узел частично доступен", "medium"
			}
		}
	}

	// Все сетевые проверки успешны.
	if totalFail == 0 {
		conf := "medium"
		if len(byKind) >= 2 {
			conf = "high"
		}
		if gateHealthy {
			return "available", "none", conf, "Узел доступен с точек проверки, Gate отвечает"
		}
		return "degraded", "service", "medium", "Сеть и порты доступны, но Gate/сервис узла не отвечает — узел частично доступен"
	}

	// Ни одна сетевая проверка не прошла.
	if totalOK == 0 {
		if gateHealthy {
			if len(byKind) < 2 {
				if totalTCP > 0 {
					return "degraded", "unknown", "low", "TCP-порт недоступен только с одной точки проверки; Gate отвечает — узел частично доступен"
				}
				return "degraded", "unknown", "low", "Протокольные пробы недоступны только с одной точки; Gate отвечает — узел частично доступен"
			}
			if totalTCP == 0 && totalProtoResetBlocked > 0 {
				return "degraded", "dpi", "medium", "Протокольные пробы блокируются (reset/blocked), но Gate отвечает — узел частично доступен"
			}
			return "degraded", "service", "medium", "Gate доступен, но клиентские TCP-порты/протоколы не отвечают со всех точек — узел частично доступен"
		}
		// Красный статус: Gate недоступен и все пробы неуспешны.
		if totalTCP == 0 && totalProto > 0 {
			if totalProtoResetBlocked > 0 {
				return "blocked", "dpi", "medium", "Протокольные пробы блокируются (reset/blocked), Gate недоступен"
			}
			return "blocked", "ip", "medium", "Узел не отвечает на протокольные пробы со всех точек, Gate недоступен"
		}
		conf := "high"
		if len(byKind) < 2 {
			conf = "medium"
		}
		return "blocked", "ip", conf, "IP/порт недоступен со всех точек проверки (timeout/refused/reset), Gate недоступен"
	}

	// Смешанная картина: часть проверок/точек/протоколов работает, часть нет.
	if tspuSummary != "" {
		return "degraded", "tspu", tspuConfidence, tspuSummary
	}
	// Мориа (control) не видит узел, но другая точка (например M1nas/RU)
	// видит его порт: это проблема пути/блокировки со стороны Moria, а не
	// блокировка узла по IP.
	if control != nil && control.tcpChecks > 0 && control.tcpOK == 0 && control.tcpRefused == 0 && control.tcpFail > 0 {
		for kind, st := range byKind {
			if kind == "control" || st.tcpOK == 0 {
				continue
			}
			return "degraded", "unknown", "medium", "Контрольная точка (Moria) не достучалась до узла, но другая точка видит порт — проблема пути/блокировки со стороны Moria; узел частично доступен"
		}
	}
	// DPI: TCP соединяется, но TLS/протокол частично или полностью режется.
	if totalTCPOK > 0 && totalProtoFail > 0 {
		conf := "medium"
		if len(byKind) >= 2 {
			conf = "high"
		}
		return "degraded", "dpi", conf, "TCP-соединение устанавливается, но TLS/протокол блокируется — DPI, узел частично доступен"
	}
	if !gateHealthy {
		return "degraded", "service", "medium", "Gate/сервис узла не отвечает, но часть сетевых проверок проходит — узел частично доступен"
	}
	if totalTCPFail > 0 && anyTCPRefused {
		return "degraded", "service", "medium", "Часть клиентских портов/протоколов недоступна (refused) при работающем Gate — узел частично доступен"
	}
	return "degraded", "unknown", "low", "Частичные сбои проб: часть проверок/точек работает, часть нет — узел частично доступен"
}

// nodeHealthUsable возвращает true, если узел можно использовать для
// маршрутизации: полностью здоровый или частично доступный (degraded).
func DecodeProbeChecks(raw string) []ProbeCheck {
	out := []ProbeCheck{}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return []ProbeCheck{}
	}
	if out == nil {
		out = []ProbeCheck{}
	}
	return out
}

type diagnosticView struct {
	Verdict         string       `json:"verdict"`
	BlockType       string       `json:"block_type"`
	Summary         string       `json:"summary"`
	Confidence      string       `json:"confidence"`
	CheckedAt       any          `json:"checked_at"`
	Stale           bool         `json:"stale"`
	EffectiveHealth string       `json:"effective_health"`
	Checks          []ProbeCheck `json:"checks"`
	RunID           string       `json:"run_id,omitempty"`
	Source          string       `json:"source,omitempty"`
}

func (s *Service) diagnosticView(node store.Node, d *store.NodeDiagnostic) diagnosticView {
	now := s.Now()
	if d == nil {
		return diagnosticView{
			Verdict: "unknown", BlockType: "unknown", Summary: "Проверка ещё не запускалась",
			Confidence: "low", CheckedAt: nil, Stale: false,
			EffectiveHealth: shared.EffectiveHealthFor(node, nil), Checks: []ProbeCheck{},
		}
	}
	staleAfter := time.Duration(s.Cfg.Diagnostics.StaleAfterSeconds) * time.Second
	if staleAfter <= 0 {
		staleAfter = 10 * time.Minute
	}
	return diagnosticView{
		Verdict: d.Verdict, BlockType: d.BlockType, Summary: d.Summary, Confidence: d.Confidence,
		CheckedAt: shared.FmtTS(d.CheckedAt), Stale: now.Sub(d.CheckedAt) > staleAfter,
		EffectiveHealth: shared.EffectiveHealthFor(node, d), Checks: DecodeProbeChecks(d.ResultsJSON),
	}
}

func (s *Service) diagnosticRunView(node store.Node, r store.NodeDiagnosticRun) diagnosticView {
	v := s.diagnosticView(node, &store.NodeDiagnostic{
		NodeID: r.NodeID, Verdict: r.Verdict, BlockType: r.BlockType, Summary: r.Summary,
		Confidence: r.Confidence, CheckedAt: r.CheckedAt, ResultsJSON: r.ResultsJSON, UpdatedAt: r.CreatedAt,
	})
	v.RunID = r.ID
	v.Source = r.Source
	return v
}

func (s *Service) SummaryFor(ctx context.Context, node store.Node) diagnosticView {
	d, err := s.DB().GetNodeDiagnostic(ctx, node.ID)
	if err != nil {
		return s.diagnosticView(node, nil)
	}
	return s.diagnosticView(node, d)
}

func (s *Service) loadMitaStatus(ctx context.Context, node *store.Node) (*MitaStatus, error) {
	if s.Gate == nil || s.Cipher == nil {
		return nil, errors.New("gate client is not configured")
	}
	ep, err := s.Endpoint(ctx, node)
	if err != nil {
		return nil, err
	}
	status, err := s.Gate.Status(ctx, ep)
	if err != nil {
		return nil, err
	}
	rawMita, ok := status["mita"]
	if !ok || rawMita == nil {
		return nil, nil
	}
	encoded, err := json.Marshal(rawMita)
	if err != nil {
		return nil, err
	}
	var mita MitaStatus
	if err := json.Unmarshal(encoded, &mita); err != nil {
		return nil, err
	}
	return &mita, nil
}

func (s *Service) RunNodeDiagnostics(ctx context.Context, nodeID, source string, refreshGate bool) (*store.NodeDiagnostic, error) {
	if source == "" {
		source = "manual"
	}
	nw, err := s.DB().GetNodeWithCapabilities(ctx, nodeID)
	if err != nil {
		return nil, err
	}
	now := s.Now()
	if refreshGate {
		s.Cascade.CheckNodeHealth(ctx, *nw, now)
		if fresh, gerr := s.DB().GetNode(ctx, nodeID); gerr == nil {
			nw.Node = *fresh
		}
	}
	node := nw.Node
	diag, err := s.collectNodeDiagnostic(ctx, *nw, now)
	if err != nil {
		return nil, err
	}
	verdict, blockType, confidence, summary, raw := diag.Verdict, diag.BlockType, diag.Confidence, diag.Summary, diag.ResultsJSON
	prev, prevErr := s.DB().GetNodeDiagnostic(ctx, node.ID)
	if err := s.DB().UpsertNodeDiagnostic(ctx, diag); err != nil {
		return nil, err
	}
	run := &store.NodeDiagnosticRun{
		ID: shared.NewID(), NodeID: node.ID, Verdict: verdict, BlockType: blockType, Summary: summary,
		Confidence: confidence, Source: source, CheckedAt: now, ResultsJSON: raw, CreatedAt: now,
	}
	if err := s.DB().InsertNodeDiagnosticRun(ctx, run); err != nil {
		s.Log.Error("insert diagnostic run failed", "error", err.Error(), "node_id", node.ID)
	}
	if prevErr != nil || prev.BlockType != blockType || prev.Verdict != verdict {
		s.AuditSystem(ctx, "node.diagnostics_changed", "node", node.ID, "", "success", shared.AuditMeta{
			"slug": node.Slug, "verdict": verdict, "block_type": blockType,
			"confidence": confidence, "source": source,
		})
	}
	if source == "auto" {
		s.maybeNotifyNodeDiagnostics(ctx, node, diag, now)
	}
	return diag, nil
}

func (s *Service) collectNodeDiagnostic(ctx context.Context, nw store.NodeWithCapabilities, now time.Time) (*store.NodeDiagnostic, error) {
	node := nw.Node
	skipTCPPorts := []int{}
	mita, merr := s.loadMitaStatus(ctx, &node)
	if merr != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if hasMieruCapability(nw.Capabilities) {
			s.Log.Warn("diagnostic mita status unavailable", "error", merr.Error(), "node_id", node.ID)
		}
	} else if mita != nil && mita.LazyIdle() {
		port := mita.Port
		if port <= 0 || port > 65535 {
			port = 28443
		}
		// Пропускаем только порт, который реально входит в эффективный список
		// проверяемых TCP-портов этого узла (или в глобальный fallback).
		effective := tcpPortsForTarget(s.Cfg.Diagnostics.TCPPorts, node.ProbeTCPPorts, nil)
		for _, p := range effective {
			if p == port {
				skipTCPPorts = append(skipTCPPorts, port)
				break
			}
		}
	}
	target := DiagnosticTarget{
		NodeID: node.ID, Slug: node.Slug, DisplayName: node.DisplayName,
		IP: node.IP, Domain: node.Domain, Capabilities: nw.Capabilities,
		ProbeTCPPorts: node.ProbeTCPPorts,
		SkipTCPPorts:  skipTCPPorts,
	}
	checks := []ProbeCheck{}
	if s.prober() != nil {
		probed, perr := s.prober().Probe(ctx, target)
		if perr != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if perr != nil {
			s.Log.Warn("diagnostic prober error", "error", perr.Error(), "node_id", node.ID)
		}
		checks = append(checks, probed...)
	}
	gateOutcome := "error"
	if node.Health == "healthy" && node.GateReachable {
		gateOutcome = "ok"
	}
	gateTarget := node.Domain
	if gateTarget == "" {
		gateTarget = node.IP
	}
	gateCheck := ProbeCheck{
		Vantage: "control", VantageKind: "control", Layer: "gate", Target: gateTarget,
		Outcome: gateOutcome, ErrorClass: node.LastErrorClass, CheckedAt: now,
	}
	if gateOutcome == "ok" {
		gateCheck.ErrorClass = ""
	}
	checks = append(checks, gateCheck)
	verdict, blockType, confidence, summary := ClassifyNodeDiagnostic(node.Health == "healthy" && node.GateReachable, checks)
	raw, _ := json.Marshal(checks)
	return &store.NodeDiagnostic{
		NodeID: node.ID, Verdict: verdict, BlockType: blockType, Summary: summary,
		Confidence: confidence, CheckedAt: now, ResultsJSON: string(raw), UpdatedAt: now,
	}, nil
}

// maybeNotifyNodeDiagnostics отправляет админам и пользователям уведомление о
// переходе узла в недоступность/восстановление, но не чаще cooldown и не
// повторяет одно и то же состояние. Recovery пользователям отправляется только
// если для outage было создано событие.
func (s *Service) maybeNotifyNodeDiagnostics(ctx context.Context, node store.Node, diag *store.NodeDiagnostic, now time.Time) {
	if !node.Enabled || diag == nil {
		return
	}
	source := "legacy"
	if s.Cfg.Diagnostics.HealthMatrixCutover {
		source = "matrix"
		sample, _ := s.DB().LatestAutoHealthMatrixSample(ctx, node.ID)
		health, checked := s.MatrixHealth(node, sample, now)
		switch health {
		case "healthy":
			diag = &store.NodeDiagnostic{Verdict: "available", BlockType: "none", Confidence: "medium", CheckedAt: *checked, Summary: "Доступность узла подтверждена"}
		case "unhealthy":
			if sample.Reason != "GATE_AND_CLIENT_PROBES_FAILED" {
				return
			}
			diag = &store.NodeDiagnostic{Verdict: "blocked", BlockType: "service", Confidence: "medium", CheckedAt: *checked, Summary: "Gate и клиентские проверки узла недоступны"}
		default:
			return
		}
	}
	current := "unknown"
	switch diag.Verdict {
	case "available":
		current = "up"
	case "blocked":
		// Не уведомляем по неуверенной/неклассифицированной диагностике,
		// чтобы одиночная контрольная точка не вызывала ложные тревоги.
		if diag.Confidence == "low" || diag.BlockType == "unknown" || diag.BlockType == "none" {
			return
		}
		current = "down"
	default:
		// degraded/unknown не считаем ни аварией, ни восстановлением
		return
	}
	prev, err := s.DB().GetNodeDiagnosticNotifyState(ctx, node.ID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.Log.Warn("diagnostic notify state read failed", "error", err.Error(), "node_id", node.ID)
		return
	}
	if prev == nil {
		prev = &store.NodeDiagnosticNotifyState{NodeID: node.ID, State: "unknown", BlockType: "unknown"}
	}
	if prev.HealthSource == "" {
		prev.HealthSource = "legacy"
	}
	if prev.HealthSource != source || prev.AwaitAgreement {
		prev.HealthSource = source
		prev.AwaitAgreement = prev.State != "unknown" && prev.State != current
		if err := s.DB().UpsertNodeDiagnosticNotifyState(ctx, prev); err != nil {
			s.Log.Warn("diagnostic source state write failed", "error", err.Error(), "node_id", node.ID)
		}
		return
	}
	cooldown := time.Duration(s.Cfg.Diagnostics.NotifyCooldownMinutes) * time.Minute
	if cooldown <= 0 {
		cooldown = 60 * time.Minute
	}
	canNotify := prev.LastNotifiedAt == nil || now.Sub(*prev.LastNotifiedAt) >= cooldown
	next := *prev
	next.NodeID = node.ID
	next.UpdatedAt = now
	next.BlockType = diag.BlockType
	notifyKind := ""
	switch current {
	case "down":
		next.State = "down"
		if prev.State != "down" {
			if canNotify {
				notifyKind = shared.AdminNotifNodeUnavailable
			} else {
				// cooldown ещё идёт: не спамим, попробуем после его окончания
				next.NotifiedDown = false
			}
		} else if !prev.NotifiedDown && canNotify {
			// Прошлое уведомление об outage было подавлено cooldown — узел всё ещё down.
			notifyKind = shared.AdminNotifNodeUnavailable
		}
	case "up":
		if prev.State == "down" && prev.NotifiedDown {
			notifyKind = shared.AdminNotifNodeRecovered
		}
		next.State = "up"
		next.NotifiedDown = false
	}
	if notifyKind != "" {
		var event *store.AvailabilityEvent
		userQueued := 0
		switch notifyKind {
		case shared.AdminNotifNodeUnavailable:
			event, userQueued = s.Cascade.EnqueueUserAvailabilityOutage(ctx, node, diag, now)
		case shared.AdminNotifNodeRecovered:
			event, userQueued = s.Cascade.EnqueueUserAvailabilityRecovery(ctx, node, now)
		}
		payload := map[string]any{
			"node_id": node.ID, "slug": node.Slug, "display_name": node.DisplayName,
			"country": node.Country, "verdict": diag.Verdict, "block_type": diag.BlockType,
			"summary": diag.Summary, "confidence": diag.Confidence,
			"checked_at": shared.FmtTS(diag.CheckedAt),
		}
		if event != nil {
			payload["event_id"] = event.ID
		}
		adminQueued := s.Notifier.EnqueueAdminNotification(ctx, shared.AdminNotificationInput{
			Kind: notifyKind, Payload: payload, TTL: shared.DefaultAdminNotificationLifetime,
		})
		if adminQueued || userQueued > 0 {
			notifiedAt := now
			next.LastNotifiedAt = &notifiedAt
			if notifyKind == shared.AdminNotifNodeUnavailable {
				next.NotifiedDown = true
			}
		}
	}
	if err := s.DB().UpsertNodeDiagnosticNotifyState(ctx, &next); err != nil {
		s.Log.Warn("diagnostic notify state write failed", "error", err.Error(), "node_id", node.ID)
	}
}

func (s *Service) RunDiagnosticsOnce(ctx context.Context) (int, error) {
	nodes, err := s.DB().ListNodesWithCapabilities(ctx)
	if err != nil {
		return 0, err
	}
	checked := 0
	for i := range nodes {
		if !nodes[i].Node.Enabled || ctx.Err() != nil {
			continue
		}
		if _, err := s.RunNodeDiagnostics(ctx, nodes[i].Node.ID, "auto", false); err != nil {
			s.Log.Error("node diagnostics failed", "error", err.Error(), "node_id", nodes[i].Node.ID)
			continue
		}
		checked++
	}
	return checked, nil
}

// applyEffectiveNodeList применяет итоговый статус диагностики к копии списка
// узлов: пользовательские пути видят только итог, без block_type.
