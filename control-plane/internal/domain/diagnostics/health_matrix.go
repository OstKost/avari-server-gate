package diagnostics

import (
	"context"
	"strings"
	"time"

	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/protocolcatalog"
	"avari-control-plane/internal/store"
)

type healthStatus string

const (
	healthHealthy   healthStatus = "healthy"
	healthAttention healthStatus = "attention"
	healthDegraded  healthStatus = "degraded"
	healthUnhealthy healthStatus = "unhealthy"
	healthUnknown   healthStatus = "unknown"
)

type healthAssessment struct {
	Status     healthStatus `json:"status"`
	Reason     string       `json:"reason"`
	Warnings   []string     `json:"warnings"`
	Confidence string       `json:"confidence"`
	CheckedAt  *time.Time   `json:"checked_at"`
	Freshness  string       `json:"freshness"`
}

func assessment(status healthStatus, reason string, at *time.Time, now time.Time, lifetime time.Duration) healthAssessment {
	result := healthAssessment{Status: status, Reason: reason, CheckedAt: at, Confidence: "low", Freshness: "missing", Warnings: []string{}}
	switch {
	case at == nil || at.IsZero():
		result.CheckedAt = nil
	case at.After(now.Add(time.Minute)) || now.Sub(*at) > lifetime:
		result.Freshness = "stale"
	default:
		result.Freshness = "fresh"
	}
	return result
}

func (a *healthAssessment) warn(code string) {
	for _, warning := range a.Warnings {
		if warning == code {
			return
		}
	}
	a.Warnings = append(a.Warnings, code)
	if a.Status == healthHealthy {
		a.Status, a.Reason = healthAttention, code
	}
}

type checkEvidence struct {
	ok, failed                                            int
	vantages                                              map[string]bool
	sensorError, ambiguous, slow                          bool
	serviceOK, badCertificate, dnsIncomplete, dnsMismatch bool
}

func evidence(checks []ProbeCheck, slowMS int) checkEvidence {
	e := checkEvidence{vantages: map[string]bool{}}
	quicOK := map[string]bool{}
	for _, c := range checks {
		if c.Layer == "quic" && c.Outcome == "ok" {
			quicOK[c.Protocol+":"+c.Target] = true
		}
	}
	for _, c := range checks {
		switch c.Layer {
		case "sensor":
			e.sensorError = e.sensorError || c.Outcome == "error"
			continue
		case "service":
			e.serviceOK = e.serviceOK || c.Outcome == "ok"
			if c.Outcome == "refused" {
				e.failed++
			}
			continue
		case "dns":
			e.dnsMismatch = e.dnsMismatch || c.ErrorClass == "dns_address_mismatch"
			e.dnsIncomplete = e.dnsIncomplete || c.Outcome == "error"
			continue
		case "certificate":
			e.badCertificate = e.badCertificate || c.ErrorClass == "certificate_invalid"
			continue
		case "tcp", "tls", "protocol", "quic", "udp":
		default:
			continue
		}
		if c.Layer == "udp" && c.Outcome != "ok" && c.Outcome != "refused" ||
			c.Layer == "quic" && (c.Outcome == "error" || c.Outcome == "timeout" && !quicOK[c.Protocol+":"+c.Target]) {
			e.ambiguous = true
			continue
		}
		switch c.Outcome {
		case "ok":
			e.ok++
			e.badCertificate = e.badCertificate || c.ErrorClass == "certificate_invalid"
			e.slow = e.slow || c.LatencyMS > int64(slowMS)
		case "timeout", "refused", "blocked", "reset":
			e.failed++
		default:
			continue
		}
		e.vantages[c.VantageKind] = true
	}
	return e
}

func assessNode(node store.Node, diag *store.NodeDiagnostic, now time.Time, gateAge, probeAge time.Duration, slowMS int) healthAssessment {
	result := assessment(healthUnknown, "NO_OBSERVATIONS", nil, now, gateAge)
	if !node.Enabled {
		result.Reason = "NODE_DISABLED"
		return result
	}
	gate := assessment(healthUnknown, "NO_GATE_DATA", node.LastCheckedAt, now, gateAge)
	gateOK := gate.Freshness == "fresh" && node.GateReachable && node.Health == "healthy" && node.LastErrorClass != "circuit_open"
	gateDown := gate.Freshness == "fresh" && !node.GateReachable && node.Health == "unhealthy" &&
		node.LastErrorClass != "circuit_open" && node.LastErrorClass != "token_unavailable" && node.LastErrorClass != "host_key_mismatch"
	result.CheckedAt, result.Freshness = gate.CheckedAt, gate.Freshness
	var e checkEvidence
	if diag != nil {
		probe := assessment(healthUnknown, "NO_PROBE_DATA", &diag.CheckedAt, now, probeAge)
		if probe.Freshness == "fresh" {
			e = evidence(DecodeProbeChecks(diag.ResultsJSON), slowMS)
		}
		if result.CheckedAt == nil || probe.CheckedAt != nil && probe.CheckedAt.After(*result.CheckedAt) {
			result.CheckedAt, result.Freshness = probe.CheckedAt, probe.Freshness
		}
	}
	switch {
	case e.failed > 0 && e.ok == 0 && gateDown:
		result.Status, result.Reason = healthUnhealthy, "GATE_AND_CLIENT_PROBES_FAILED"
	case e.failed > 0 && (e.ok > 0 || gateOK):
		result.Status, result.Reason = healthDegraded, "CLIENT_PATH_DEGRADED"
	case e.ok > 0 && gateDown:
		result.Status, result.Reason = healthDegraded, "GATE_UNREACHABLE"
	case gateOK || e.ok > 0:
		result.Status, result.Reason = healthHealthy, "CHECKS_PASSED"
	}
	if gate.Freshness != "fresh" || !gateOK && !gateDown {
		result.warn("GATE_DATA_INCOMPLETE")
	}
	if e.sensorError {
		result.warn("SENSOR_DATA_INCOMPLETE")
	}
	if e.ambiguous {
		result.warn("UDP_RESULT_INCONCLUSIVE")
	}
	if e.slow {
		result.warn("HIGH_LATENCY")
	}
	if e.badCertificate {
		result.warn("TLS_CERTIFICATE_INVALID")
	}
	if e.dnsIncomplete {
		result.warn("DNS_DATA_INCOMPLETE")
	}
	if e.dnsMismatch {
		result.warn("DNS_ADDRESS_MISMATCH")
	}
	if len(e.vantages) > 0 {
		result.Confidence = "medium"
	}
	if len(e.vantages) > 1 && !e.sensorError && (gateOK || gateDown) {
		result.Confidence = "high"
	}
	if e.sensorError {
		result.Confidence = "low"
	}
	return result
}

type healthCheck struct {
	ProbeCheck
	Path      string `json:"path"`
	Transport string `json:"transport"`
	Port      int    `json:"port,omitempty"`
}

type protocolHealth struct {
	Protocol   string                      `json:"protocol"`
	Modes      []string                    `json:"modes"`
	Health     healthAssessment            `json:"health"`
	LatencyMS  *int64                      `json:"latency_ms,omitempty"`
	ModeHealth map[string]healthAssessment `json:"mode_health,omitempty"`
	Capacity   *protocolCapacity           `json:"capacity,omitempty"`
}

type nodeHealthSummary struct {
	NodeID          string              `json:"node_id"`
	DisplayName     string              `json:"display_name"`
	AdminOnly       bool                `json:"admin_only"`
	Enabled         bool                `json:"enabled"`
	Roles           []string            `json:"roles"`
	GateVersion     string              `json:"gate_version,omitempty"`
	Resources       *resourceSummary    `json:"resources,omitempty"`
	Inventory       healthAssessment    `json:"inventory"`
	Health          healthAssessment    `json:"health"`
	Protocols       []protocolHealth    `json:"protocols"`
	LegacyHealth    string              `json:"legacy_health"`
	Availability24h sampledAvailability `json:"availability_24h"`
}

func (s *Service) matrixNode(nw store.NodeWithCapabilities, baseline, d *store.NodeDiagnostic, now time.Time) nodeHealthSummary {
	node := nw.Node
	legacy := shared.EffectiveHealthFor(node, baseline)
	gateAge := 3 * time.Duration(positiveInt(s.Cfg.Gate.HealthIntervalSeconds, 30)) * time.Second
	probeAge := 3 * time.Duration(positiveInt(s.Cfg.Diagnostics.IntervalSeconds, 120)) * time.Second
	slowMS := positiveInt(s.Cfg.Diagnostics.HealthMatrixLatencyMS, 500)
	summary := nodeHealthSummary{
		NodeID: node.ID, DisplayName: node.DisplayName, AdminOnly: node.AdminOnly, Enabled: node.Enabled,
		Roles: []string{}, Protocols: []protocolHealth{},
		Health:       assessNode(node, d, now, gateAge, probeAge, slowMS),
		LegacyHealth: legacy,
		Inventory:    evaluateInventory(node, s.Cfg.Diagnostics.HealthInventory, now),
	}
	if node.Enabled && summary.Inventory.Status == healthDegraded {
		summary.Health.warn(summary.Inventory.Reason)
	}
	if observed, ok := s.Cascade.(interface {
		GateVersion(string, time.Time) string
	}); ok {
		summary.GateVersion = observed.GateVersion(node.ID, now)
	}
	if node.Enabled {
		host := s.hostSample(node.ID, now)
		summary.Resources = resourceSnapshot(host, now)
		switch {
		case summary.Resources != nil && summary.Resources.Fresh:
			summary.Health.applyResources(host, s.Cfg.Diagnostics.HealthResources)
		case summary.Resources != nil:
			summary.Health.warn("HOST_METRICS_STALE")
		}
	}
	var checks []ProbeCheck
	var checkedAt *time.Time
	if d != nil {
		checks, checkedAt = DecodeProbeChecks(d.ResultsJSON), &d.CheckedAt
	}
	certWarning := time.Duration(positiveInt(s.Cfg.Diagnostics.HealthCertificateWarningDays, 14)) * 24 * time.Hour
	for _, c := range checks {
		if node.Enabled && c.Layer == "certificate" && c.ExpiresAt != nil && c.Outcome == "ok" &&
			now.Sub(c.CheckedAt) <= 3*certificatePeriod && c.ExpiresAt.Sub(now) <= certWarning {
			summary.Health.warn("TLS_CERTIFICATE_EXPIRING")
		}
	}
	direct, entry, exit := false, false, false
	for _, cap := range nw.Capabilities {
		modes := []string{}
		if cap.Direct {
			direct = true
			modes = append(modes, "direct")
		}
		if cap.CascadeEntry && protocolcatalog.IsCascadeProtocol(cap.Protocol) {
			entry = true
			modes = append(modes, "cascade_entry")
			if cap.Protocol == "awg" {
				if source, ok := s.Cascade.(interface{ NodeSupportsAWGCascadeModes(string, time.Time) bool }); ok &&
					source.NodeSupportsAWGCascadeModes(node.ID, now) {
					modes = append(modes, "full")
				}
				if cap.SplitEnabled {
					modes = append(modes, "split")
				}
			}
		}
		if cap.CascadeExit && protocolcatalog.IsCascadeProtocol(cap.Protocol) {
			exit = true
			modes = append(modes, "cascade_exit")
		}
		if len(modes) == 0 {
			continue
		}
		item := protocolHealth{Protocol: cap.Protocol, Modes: modes, Health: assessment(healthUnknown, "NO_PROTOCOL_DATA", nil, now, probeAge)}
		protoChecks := []ProbeCheck{}
		for _, c := range checks {
			port, _ := portFromTarget(c.Target)
			if c.Protocol == cap.Protocol || c.Protocol == "" && cap.Protocol == "mieru" && c.Layer == "tcp" && port == catalogPort("mieru") {
				protoChecks = append(protoChecks, c)
			}
		}
		if node.Enabled && len(protoChecks) > 0 {
			item.Health = assessment(healthUnknown, "NO_PROTOCOL_DATA", checkedAt, now, probeAge)
			if item.Health.Freshness == "fresh" {
				e := evidence(protoChecks, slowMS)
				switch {
				case e.ok > 0 && e.failed > 0:
					item.Health.Status, item.Health.Reason = healthDegraded, "CLIENT_PATH_DEGRADED"
				case e.ok > 0 || e.serviceOK:
					item.Health.Status, item.Health.Reason = healthHealthy, "CHECKS_PASSED"
					if e.ok == 0 && e.serviceOK {
						item.Health.Reason = "SERVICE_READY"
					}
				case e.failed > 0:
					item.Health.Status, item.Health.Reason = healthDegraded, "CLIENT_PATH_DEGRADED"
				}
				if e.ambiguous {
					item.Health.warn("UDP_RESULT_INCONCLUSIVE")
				}
				if e.slow {
					item.Health.warn("HIGH_LATENCY")
				}
				if len(e.vantages) > 0 {
					item.Health.Confidence = "medium"
				}
				for _, c := range protoChecks {
					if c.Layer != "service" && c.Layer != "dns" && c.Layer != "certificate" && c.Outcome == "ok" &&
						(item.LatencyMS == nil || c.LatencyMS > *item.LatencyMS) {
						latency := c.LatencyMS
						item.LatencyMS = &latency
					}
				}
			}
		}
		summary.Protocols = append(summary.Protocols, item)
		if node.Enabled && s.Cfg.Diagnostics.HealthMatrixShadow && item.Health.Status == healthUnknown {
			summary.Health.warn("PROTOCOL_DATA_INCOMPLETE")
		}
	}
	if direct {
		summary.Roles = append(summary.Roles, "direct")
	}
	if entry {
		summary.Roles = append(summary.Roles, "entry")
	}
	if exit {
		summary.Roles = append(summary.Roles, "exit")
	}
	return summary
}

func (s *Service) matrixChecks(diag *store.NodeDiagnostic) []healthCheck {
	out := []healthCheck{}
	if diag == nil {
		return out
	}
	fallback := strings.TrimSpace(s.Cfg.Diagnostics.ProbeFallback.ID)
	if fallback == "" {
		fallback = "m1nas"
	}
	for _, c := range DecodeProbeChecks(diag.ResultsJSON) {
		if c.Layer == "sensor" {
			_, c.Target = sanitizeProbeURL(c.Target)
		}
		path := "direct"
		switch {
		case c.Layer == "gate":
			path = "unknown"
			switch c.Path {
			case "direct", "ssh_direct", "ssh_jump":
				path = c.Path
			}
		case s.Cfg.Diagnostics.ProbeFallback.Enabled && c.Vantage == fallback:
			path = "ssh_jump"
		case c.VantageKind == "ru" || c.VantageKind == "global":
			path = "external_sensor"
		}
		layer := strings.ToLower(c.Layer)
		transport := map[string]string{"gate": "http", "tcp": "tcp", "tls": "tcp", "certificate": "tcp", "udp": "udp", "quic": "udp"}[layer]
		if transport == "" {
			transport = "unknown"
		}
		port, _ := portFromTarget(c.Target)
		if c.CheckedAt.IsZero() {
			c.CheckedAt = diag.CheckedAt
		}
		if c.Protocol == "" && c.Layer == "tcp" && port == catalogPort("mieru") {
			c.Protocol = "mieru"
		}
		out = append(out, healthCheck{ProbeCheck: c, Path: path, Transport: transport, Port: port})
	}
	return out
}

func (s *Service) matrixObservation(sample *store.HealthMatrixSample, baseline *store.NodeDiagnostic) *store.NodeDiagnostic {
	if sample == nil {
		return baseline
	}
	if s.Cfg.Diagnostics.HealthMatrixShadow || sample.Source == "manual" && (baseline == nil || !sample.CheckedAt.Before(baseline.CheckedAt)) {
		return &store.NodeDiagnostic{NodeID: sample.NodeID, CheckedAt: sample.CheckedAt, ResultsJSON: sample.ChecksJSON}
	}
	return baseline
}

type healthMatrixResponse struct {
	CutoverEnabled bool                `json:"cutover_enabled"`
	GeneratedAt    time.Time           `json:"generated_at"`
	Nodes          []nodeHealthSummary `json:"nodes"`
	Cascades       []cascadeHealthView `json:"cascades"`
	Sensors        []sensorHealthView  `json:"sensors"`
	ControlPlane   healthAssessment    `json:"control_plane"`
}

func (s *Service) matrixNodes(ctx context.Context, now time.Time) (healthMatrixResponse, error) {
	nodes, err := s.DB().ListNodesWithCapabilities(ctx)
	if err != nil {
		return healthMatrixResponse{}, err
	}
	diags, err := s.DB().ListNodeDiagnostics(ctx)
	if err != nil {
		return healthMatrixResponse{}, err
	}
	byNode := make(map[string]*store.NodeDiagnostic, len(diags))
	for i := range diags {
		byNode[diags[i].NodeID] = &diags[i]
	}
	counts, err := s.DB().ListNodeProfileCounts(ctx)
	if err != nil {
		return healthMatrixResponse{}, err
	}
	samples, err := s.DB().ListLatestHealthMatrixSamples(ctx)
	if err != nil {
		return healthMatrixResponse{}, err
	}
	samplesByNode := map[string]*store.HealthMatrixSample{}
	for i := range samples {
		samplesByNode[samples[i].NodeID] = &samples[i]
	}
	availability, err := s.DB().ListHealthMatrixAvailability(ctx, "", now.Add(-24*time.Hour))
	if err != nil {
		return healthMatrixResponse{}, err
	}
	availabilityByNode := map[string]sampledAvailability{}
	for _, item := range availability {
		availabilityByNode[item.NodeID] = fromAvailability(item)
	}
	byProtocol := map[string]map[string]int{}
	for _, row := range counts {
		if byProtocol[row.NodeID] == nil {
			byProtocol[row.NodeID] = map[string]int{}
		}
		byProtocol[row.NodeID][row.Protocol] = row.Count
	}
	result := healthMatrixResponse{CutoverEnabled: s.Cfg.Diagnostics.HealthMatrixCutover, GeneratedAt: now, Nodes: make([]nodeHealthSummary, 0, len(nodes)),
		Cascades:     s.matrixCascades(ctx, now, nil),
		ControlPlane: assessment(healthHealthy, "CP_STORAGE_OK", &now, now, time.Minute)}
	observations := []*store.NodeDiagnostic{}
	for _, node := range nodes {
		baseline := byNode[node.Node.ID]
		sample := samplesByNode[node.Node.ID]
		observation := s.matrixObservation(sample, baseline)
		summary := s.matrixNode(node, baseline, observation, now)
		summary.Availability24h = availabilityByNode[node.Node.ID]
		if summary.Resources == nil && node.Node.Enabled {
			summary.Resources = resourceSnapshot(sampleHost(sample), now)
		}
		nodeCounts := byProtocol[node.Node.ID]
		if nodeCounts == nil {
			nodeCounts = map[string]int{}
		}
		s.matrixCapacity(&summary, node, nodeCounts)
		s.matrixModes(node, &summary, result.Cascades, now)
		result.Nodes = append(result.Nodes, summary)
		if observation != nil && node.Node.Enabled {
			observations = append(observations, observation)
		}
	}
	result.Sensors = s.matrixSensors(now, observations)
	return result, nil
}
