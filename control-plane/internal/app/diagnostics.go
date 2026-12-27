package app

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
	"strings"
	"syscall"
	"time"

	"avari-control-plane/internal/config"
	"avari-control-plane/internal/store"
)

// ProbeCheck — результат одной сетевой/протокольной проверки узла.
// Детали (vantage, layer, outcome) отдаются только администраторам.
type ProbeCheck struct {
	Vantage     string    `json:"vantage"`
	VantageKind string    `json:"vantage_kind"` // control|ru|global
	Layer       string    `json:"layer"`        // gate|tcp|tls|protocol|sensor
	Target      string    `json:"target"`
	Protocol    string    `json:"protocol,omitempty"`
	Outcome     string    `json:"outcome"` // ok|timeout|reset|refused|blocked|error
	ErrorClass  string    `json:"error_class,omitempty"`
	LatencyMS   int64     `json:"latency_ms"`
	CheckedAt   time.Time `json:"checked_at"`
}

type DiagnosticTarget struct {
	NodeID       string
	Slug         string
	DisplayName  string
	IP           string
	Domain       string
	Capabilities []store.NodeCapability
}

// DiagnosticProber выполняет активные проверки узла и возвращает сырые результаты.
type DiagnosticProber interface {
	Probe(ctx context.Context, target DiagnosticTarget) ([]ProbeCheck, error)
}

type NetworkDiagnosticProber struct {
	Cfg config.DiagnosticsConfig
}

func NewDefaultDiagnosticProber(cfg config.DiagnosticsConfig) *NetworkDiagnosticProber {
	return &NetworkDiagnosticProber{Cfg: cfg}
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
	if host != "" {
		ports := p.Cfg.TCPPorts
		if len(ports) == 0 {
			ports = []int{28443}
		}
		for _, port := range ports {
			if port <= 0 || port > 65535 {
				continue
			}
			checks = append(checks, probeTCP(ctx, timeout, host, port, now))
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
	for _, ep := range p.Cfg.ExternalProbes {
		checks = append(checks, p.probeExternal(ctx, ep, target)...)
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

func probeTCP(ctx context.Context, timeout time.Duration, host string, port int, checkedAt time.Time) ProbeCheck {
	addr := net.JoinHostPort(host, fmt.Sprint(port))
	start := time.Now()
	dialer := net.Dialer{Timeout: timeout}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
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
	NodeID    string   `json:"node_id"`
	Slug      string   `json:"slug"`
	IP        string   `json:"ip"`
	Domain    string   `json:"domain"`
	Protocols []string `json:"protocols"`
	Ports     []int    `json:"ports"`
	TimeoutMS int      `json:"timeout_ms"`
}

type externalProbeResponse struct {
	Checks []ProbeCheck `json:"checks"`
}

func (p *NetworkDiagnosticProber) probeExternal(ctx context.Context, ep config.ExternalProbeConfig, target DiagnosticTarget) []ProbeCheck {
	timeout := p.timeout()
	if ep.TimeoutMS > 0 {
		timeout = time.Duration(ep.TimeoutMS) * time.Millisecond
	}
	vantageID := ep.ID
	if vantageID == "" {
		vantageID = ep.VantageKind
	}
	fail := func(class string) []ProbeCheck {
		return []ProbeCheck{{
			Vantage: vantageID, VantageKind: ep.VantageKind, Layer: "sensor", Target: ep.URL,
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
	ports := p.Cfg.TCPPorts
	if len(ports) == 0 {
		ports = []int{28443}
	}
	body, _ := json.Marshal(externalProbeRequest{
		NodeID: target.NodeID, Slug: target.Slug, IP: target.IP, Domain: target.Domain,
		Protocols: protocols, Ports: ports, TimeoutMS: int(timeout / time.Millisecond),
	})
	// The sensor performs one TCP dial per port with timeout_ms, so the HTTP
	// call needs headroom for TLS/network overhead and sequential ports. Without
	// it every node check timing out at the sensor looks like sensor_timeout.
	requestTimeout := timeout*time.Duration(max(len(ports), 1)) + 1500*time.Millisecond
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
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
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
	out := make([]ProbeCheck, 0, len(parsed.Checks))
	for i, c := range parsed.Checks {
		if i >= 64 {
			break
		}
		if c.Layer != "tcp" && c.Layer != "tls" && c.Layer != "protocol" {
			continue
		}
		switch c.Outcome {
		case "ok", "timeout", "reset", "refused", "blocked", "error":
		default:
			c.Outcome = "error"
		}
		// Точка наблюдения задаётся конфигом CP, а не ответом сенсора.
		c.Vantage = vantageID
		c.VantageKind = ep.VantageKind
		if c.CheckedAt.IsZero() {
			c.CheckedAt = time.Now().UTC()
		}
		out = append(out, c)
	}
	if len(out) == 0 {
		return fail("sensor_empty")
	}
	return out
}

// ClassifyNodeDiagnostic — чистая классификация недоступности по результатам
// проб и состоянию Gate. Возвращает verdict, block_type, confidence и summary.
func ClassifyNodeDiagnostic(gateHealthy bool, checks []ProbeCheck) (verdict, blockType, confidence, summary string) {
	type stats struct {
		tcpChecks, tcpOK, tcpFail       int
		protoChecks, protoOK, protoFail int
		protoResetOrBlocked             int
		tcpTimeoutOrRefused             int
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
				if c.Outcome == "timeout" || c.Outcome == "refused" || c.Outcome == "error" {
					st.tcpTimeoutOrRefused++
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
	ru := byKind["ru"]
	global := byKind["global"]
	control := byKind["control"]

	// 1. ТСПУ: блокировка видна с российской точки, но не с внешней/контрольной.
	if ru != nil {
		ruTransportFail := ru.tcpChecks > 0 && ru.tcpOK == 0 && ru.tcpFail > 0
		ruProtoFail := ru.protoChecks > 0 && ru.protoOK == 0 && ru.protoFail > 0 && !ruTransportFail
		if ruTransportFail {
			if global != nil && global.tcpOK > 0 {
				return "blocked", "tspu", "high", "TCP недоступен из РФ, но доступен с внешней точки — блокировка ТСПУ"
			}
			if control != nil && control.tcpOK > 0 {
				return "blocked", "tspu", "medium", "TCP недоступен с RU-точки, но доступен с контрольной — вероятно ТСПУ"
			}
		}
		if ruProtoFail {
			if global != nil && global.protoOK > 0 {
				return "blocked", "tspu", "high", "Протокол/TLS заблокирован из РФ, но проходит с внешней точки — ТСПУ"
			}
			if control != nil && control.protoOK > 0 {
				return "blocked", "tspu", "medium", "Протокол/TLS заблокирован с RU-точки — вероятно ТСПУ"
			}
		}
	}

	// 2. IP/порт недоступен со всех точек.
	// Одна контрольная точка не доказывает IP-блокировку: это может быть
	// локальный маршрут/фаервол CP, поэтому такие сбои остаются degraded.
	if totalTCP > 0 && totalTCPOK == 0 && totalTCPFail > 0 {
		if len(byKind) < 2 {
			return "degraded", "unknown", "low", "TCP-порт недоступен только с одной точки проверки; нужна внешняя точка для классификации"
		}
		if gateHealthy {
			return "blocked", "service", "medium", "Gate доступен, но клиентские TCP-порты не принимают соединения со всех точек — проверьте сервис/порт"
		}
		return "blocked", "ip", "high", "IP/порт недоступен со всех точек проверки (timeout/refused/reset)"
	}
	if totalTCP == 0 && totalProto > 0 && totalProtoOK == 0 && totalProtoFail > 0 {
		if totalProtoResetBlocked == 0 {
			if len(byKind) < 2 {
				return "degraded", "unknown", "low", "Протокольные пробы недоступны только с одной точки; нужна внешняя точка"
			}
			if gateHealthy {
				return "blocked", "service", "medium", "Сервис/порт не отвечает со всех точек, хотя Gate доступен"
			}
			return "blocked", "ip", "medium", "Узел не отвечает на протокольные пробы со всех точек"
		}
		return "blocked", "dpi", "medium", "Протокольные пробы блокируются (reset/blocked)"
	}

	// 3. DPI: TCP соединяется, но TLS/протокол режется.
	if totalTCPOK > 0 && totalProto > 0 && totalProtoFail > 0 {
		return "blocked", "dpi", "high", "TCP-соединение устанавливается, но TLS/протокол блокируется — DPI"
	}

	// 4. Сеть доступна, но Gate/сервис узла не отвечает.
	if !gateHealthy && totalTCPFail == 0 && (totalProto == 0 || totalProtoFail == 0) {
		return "blocked", "service", "medium", "Сеть и порты доступны, но Gate/сервис узла не отвечает"
	}

	// 5. Частичные сбои без однозначной картины.
	if totalTCPFail > 0 || totalProtoFail > 0 {
		return "degraded", "unknown", "low", "Частичные сбои проб: доступность зависит от точки/протокола, нужна ручная проверка"
	}

	// 6. Все проверки успешны.
	conf := "medium"
	if len(byKind) >= 2 {
		conf = "high"
	}
	if gateHealthy {
		return "available", "none", conf, "Узел доступен с точек проверки, Gate отвечает"
	}
	return "blocked", "service", "medium", "Сетевые пробы успешны, но Gate/сервис узла не отвечает"
}

func effectiveHealthFor(node store.Node, diag *store.NodeDiagnostic) string {
	health := node.Health
	if health == "" {
		health = "unknown"
	}
	if diag == nil {
		return health
	}
	switch diag.Verdict {
	case "blocked":
		return "unhealthy"
	case "available":
		if health == "unknown" {
			return "healthy"
		}
	}
	return health
}

func effectiveCheckedAt(node store.Node, diag *store.NodeDiagnostic) *time.Time {
	at := node.LastCheckedAt
	if diag != nil && (at == nil || diag.CheckedAt.After(*at)) {
		t := diag.CheckedAt
		at = &t
	}
	return at
}

func decodeProbeChecks(raw string) []ProbeCheck {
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

func (a *App) diagnosticView(node store.Node, d *store.NodeDiagnostic) diagnosticView {
	now := a.now()
	if d == nil {
		return diagnosticView{
			Verdict: "unknown", BlockType: "unknown", Summary: "Проверка ещё не запускалась",
			Confidence: "low", CheckedAt: nil, Stale: false,
			EffectiveHealth: effectiveHealthFor(node, nil), Checks: []ProbeCheck{},
		}
	}
	staleAfter := time.Duration(a.Cfg.Diagnostics.StaleAfterSeconds) * time.Second
	if staleAfter <= 0 {
		staleAfter = 10 * time.Minute
	}
	return diagnosticView{
		Verdict: d.Verdict, BlockType: d.BlockType, Summary: d.Summary, Confidence: d.Confidence,
		CheckedAt: fmtTS(d.CheckedAt), Stale: now.Sub(d.CheckedAt) > staleAfter,
		EffectiveHealth: effectiveHealthFor(node, d), Checks: decodeProbeChecks(d.ResultsJSON),
	}
}

func (a *App) diagnosticRunView(node store.Node, r store.NodeDiagnosticRun) diagnosticView {
	v := a.diagnosticView(node, &store.NodeDiagnostic{
		NodeID: r.NodeID, Verdict: r.Verdict, BlockType: r.BlockType, Summary: r.Summary,
		Confidence: r.Confidence, CheckedAt: r.CheckedAt, ResultsJSON: r.ResultsJSON, UpdatedAt: r.CreatedAt,
	})
	v.RunID = r.ID
	v.Source = r.Source
	return v
}

func (a *App) diagnosticsSummaryFor(ctx context.Context, node store.Node) diagnosticView {
	d, err := a.Store.GetNodeDiagnostic(ctx, node.ID)
	if err != nil {
		return a.diagnosticView(node, nil)
	}
	return a.diagnosticView(node, d)
}

func (a *App) RunNodeDiagnostics(ctx context.Context, nodeID, source string, refreshGate bool) (*store.NodeDiagnostic, error) {
	if source == "" {
		source = "manual"
	}
	nw, err := a.Store.GetNodeWithCapabilities(ctx, nodeID)
	if err != nil {
		return nil, err
	}
	now := a.now()
	if refreshGate {
		a.checkNodeHealth(ctx, *nw, now)
		if fresh, gerr := a.Store.GetNode(ctx, nodeID); gerr == nil {
			nw.Node = *fresh
		}
	}
	node := nw.Node
	target := DiagnosticTarget{
		NodeID: node.ID, Slug: node.Slug, DisplayName: node.DisplayName,
		IP: node.IP, Domain: node.Domain, Capabilities: nw.Capabilities,
	}
	checks := []ProbeCheck{}
	if a.DiagnosticProber != nil {
		probed, perr := a.DiagnosticProber.Probe(ctx, target)
		if perr != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if perr != nil {
			a.Log.Warn("diagnostic prober error", "error", perr.Error(), "node_id", node.ID)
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
	prev, prevErr := a.Store.GetNodeDiagnostic(ctx, node.ID)
	diag := &store.NodeDiagnostic{
		NodeID: node.ID, Verdict: verdict, BlockType: blockType, Summary: summary,
		Confidence: confidence, CheckedAt: now, ResultsJSON: string(raw), UpdatedAt: now,
	}
	if err := a.Store.UpsertNodeDiagnostic(ctx, diag); err != nil {
		return nil, err
	}
	run := &store.NodeDiagnosticRun{
		ID: newID(), NodeID: node.ID, Verdict: verdict, BlockType: blockType, Summary: summary,
		Confidence: confidence, Source: source, CheckedAt: now, ResultsJSON: string(raw), CreatedAt: now,
	}
	if err := a.Store.InsertNodeDiagnosticRun(ctx, run); err != nil {
		a.Log.Error("insert diagnostic run failed", "error", err.Error(), "node_id", node.ID)
	}
	if prevErr != nil || prev.BlockType != blockType || prev.Verdict != verdict {
		a.auditSystem(ctx, "node.diagnostics_changed", "node", node.ID, "", "success", auditMeta{
			"slug": node.Slug, "verdict": verdict, "block_type": blockType,
			"confidence": confidence, "source": source,
		})
	}
	if source == "auto" {
		a.maybeNotifyNodeDiagnostics(ctx, node, diag, now)
	}
	return diag, nil
}

// maybeNotifyNodeDiagnostics отправляет админам уведомление о переходе узла в
// недоступность/восстановление, но не чаще cooldown и не повторяет одно и то же
// состояние. Recovery отправляется только если об outage реально уведомили.
func (a *App) maybeNotifyNodeDiagnostics(ctx context.Context, node store.Node, diag *store.NodeDiagnostic, now time.Time) {
	if diag == nil {
		return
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
	prev, err := a.Store.GetNodeDiagnosticNotifyState(ctx, node.ID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		a.Log.Warn("diagnostic notify state read failed", "error", err.Error(), "node_id", node.ID)
		return
	}
	if prev == nil {
		prev = &store.NodeDiagnosticNotifyState{NodeID: node.ID, State: "unknown", BlockType: "unknown"}
	}
	cooldown := time.Duration(a.Cfg.Diagnostics.NotifyCooldownMinutes) * time.Minute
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
				notifyKind = adminNotifNodeUnavailable
			} else {
				// cooldown ещё идёт: не спамим, попробуем после его окончания
				next.NotifiedDown = false
			}
		} else if !prev.NotifiedDown && canNotify {
			// Прошлое уведомление об outage было подавлено cooldown — узел всё ещё down.
			notifyKind = adminNotifNodeUnavailable
		}
	case "up":
		if prev.State == "down" && prev.NotifiedDown {
			notifyKind = adminNotifNodeRecovered
		}
		next.State = "up"
		next.NotifiedDown = false
	}
	if notifyKind != "" {
		payload := map[string]any{
			"node_id": node.ID, "slug": node.Slug, "display_name": node.DisplayName,
			"country": node.Country, "verdict": diag.Verdict, "block_type": diag.BlockType,
			"summary": diag.Summary, "confidence": diag.Confidence,
			"checked_at": fmtTS(diag.CheckedAt),
		}
		if a.enqueueAdminNotification(ctx, adminNotificationInput{
			Kind: notifyKind, Payload: payload, TTL: defaultAdminNotificationLifetime,
		}) {
			notifiedAt := now
			next.LastNotifiedAt = &notifiedAt
			if notifyKind == adminNotifNodeUnavailable {
				next.NotifiedDown = true
			}
		}
	}
	if err := a.Store.UpsertNodeDiagnosticNotifyState(ctx, &next); err != nil {
		a.Log.Warn("diagnostic notify state write failed", "error", err.Error(), "node_id", node.ID)
	}
}

func (a *App) RunDiagnosticsOnce(ctx context.Context) (int, error) {
	nodes, err := a.Store.ListNodesWithCapabilities(ctx)
	if err != nil {
		return 0, err
	}
	checked := 0
	for i := range nodes {
		if !nodes[i].Node.Enabled || ctx.Err() != nil {
			continue
		}
		if _, err := a.RunNodeDiagnostics(ctx, nodes[i].Node.ID, "auto", false); err != nil {
			a.Log.Error("node diagnostics failed", "error", err.Error(), "node_id", nodes[i].Node.ID)
			continue
		}
		checked++
	}
	return checked, nil
}

func (a *App) RunDiagnosticsLoop(ctx context.Context) {
	interval := time.Duration(a.Cfg.Diagnostics.IntervalSeconds) * time.Second
	if interval <= 0 {
		interval = 2 * time.Minute
	}
	for {
		if ctx.Err() != nil {
			return
		}
		if _, err := a.RunDiagnosticsOnce(ctx); err != nil && ctx.Err() == nil {
			a.Log.Error("diagnostics loop failed", "error", err.Error())
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(jitterDuration(interval, a.Cfg.Gate.PollJitterPercent, "diagnostics")):
		}
	}
}

// applyEffectiveNodeList применяет итоговый статус диагностики к копии списка
// узлов: пользовательские пути видят только итог, без block_type.
func applyEffectiveNodeList(ctx context.Context, st store.Store, nodes []store.NodeWithCapabilities) []store.NodeWithCapabilities {
	diags, err := st.ListNodeDiagnostics(ctx)
	if err != nil || len(diags) == 0 {
		return nodes
	}
	byNode := make(map[string]*store.NodeDiagnostic, len(diags))
	for i := range diags {
		byNode[diags[i].NodeID] = &diags[i]
	}
	out := make([]store.NodeWithCapabilities, len(nodes))
	copy(out, nodes)
	for i := range out {
		d := byNode[out[i].Node.ID]
		if d == nil {
			continue
		}
		out[i].Node.Health = effectiveHealthFor(out[i].Node, d)
		if at := effectiveCheckedAt(out[i].Node, d); at != nil {
			out[i].Node.LastCheckedAt = at
		}
	}
	return out
}

func (a *App) effectiveNodeList(ctx context.Context, nodes []store.NodeWithCapabilities) []store.NodeWithCapabilities {
	return applyEffectiveNodeList(ctx, a.Store, nodes)
}
