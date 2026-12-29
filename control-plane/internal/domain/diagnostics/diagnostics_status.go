package diagnostics

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"avari-control-plane/internal/config"
	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/httpapi"
)

type diagnosticsControlPointView struct {
	ID            string `json:"id"`
	VantageKind   string `json:"vantage_kind"`
	Status        string `json:"status"`
	LastCheckedAt any    `json:"last_checked_at"`
	ErrorClass    any    `json:"error_class"`
	NodesChecked  int    `json:"nodes_checked"`
}

type diagnosticsExternalProbeView struct {
	ID            string `json:"id"`
	VantageKind   string `json:"vantage_kind"`
	URL           string `json:"url"`
	Host          string `json:"host"`
	TimeoutMS     int    `json:"timeout_ms"`
	Status        string `json:"status"`
	Working       bool   `json:"working"`
	LastCheckedAt any    `json:"last_checked_at"`
	LastOKAt      any    `json:"last_ok_at"`
	LastErrorAt   any    `json:"last_error_at"`
	ErrorClass    any    `json:"error_class"`
	NodesChecked  int    `json:"nodes_checked"`
}

type diagnosticsTLSProbeView struct {
	Protocol string `json:"protocol,omitempty"`
	Port     int    `json:"port"`
}

type diagnosticsStatusView struct {
	Enabled               bool                           `json:"enabled"`
	IntervalSeconds       int                            `json:"interval_seconds"`
	TimeoutMS             int                            `json:"timeout_ms"`
	StaleAfterSeconds     int                            `json:"stale_after_seconds"`
	NotifyCooldownMinutes int                            `json:"notify_cooldown_minutes"`
	TCPPorts              []int                          `json:"tcp_ports"`
	TLSProbes             []diagnosticsTLSProbeView      `json:"tls_probes"`
	ControlPoint          diagnosticsControlPointView    `json:"control_point"`
	ExternalProbes        []diagnosticsExternalProbeView `json:"external_probes"`
	NodesWithDiagnostics  int                            `json:"nodes_with_diagnostics"`
	TotalNodes            int                            `json:"total_nodes"`
	LastRunAt             any                            `json:"last_run_at"`
	GeneratedAt           string                         `json:"generated_at"`
}

type probeEvent struct {
	at         time.Time
	ok         bool
	errorClass string
}

type externalProbeAggregate struct {
	cfg       config.ExternalProbeConfig
	lastEvent *probeEvent
	lastOK    *time.Time
	lastError *time.Time
	nodes     map[string]bool
}

func (s *Service) handleAdminGetDiagnosticsStatus(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireAdmin(w, r, ac) {
		return
	}
	view, err := s.buildDiagnosticsStatus(r.Context())
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, view)
}

func (s *Service) buildDiagnosticsStatus(ctx context.Context) (diagnosticsStatusView, error) {
	cfg := s.Cfg.Diagnostics
	status := diagnosticsStatusView{
		Enabled:               cfg.Enabled,
		IntervalSeconds:       positiveInt(cfg.IntervalSeconds, 120),
		TimeoutMS:             positiveInt(cfg.TimeoutMS, 1500),
		StaleAfterSeconds:     positiveInt(cfg.StaleAfterSeconds, 600),
		NotifyCooldownMinutes: positiveInt(cfg.NotifyCooldownMinutes, 60),
		TCPPorts:              append([]int(nil), cfg.TCPPorts...),
		TLSProbes:             make([]diagnosticsTLSProbeView, 0, len(cfg.TLSProbes)),
		ExternalProbes:        make([]diagnosticsExternalProbeView, 0, len(cfg.ExternalProbes)),
		ControlPoint: diagnosticsControlPointView{
			ID: "control", VantageKind: "control", Status: "unknown",
		},
		GeneratedAt: shared.FmtTS(s.Now()),
	}
	if len(status.TCPPorts) == 0 {
		status.TCPPorts = []int{28443}
	}
	for _, tp := range cfg.TLSProbes {
		status.TLSProbes = append(status.TLSProbes, diagnosticsTLSProbeView{Protocol: tp.Protocol, Port: tp.Port})
	}

	aggs := make(map[string]*externalProbeAggregate, len(cfg.ExternalProbes))
	for _, ep := range cfg.ExternalProbes {
		timeout := ep.TimeoutMS
		if timeout <= 0 {
			timeout = status.TimeoutMS
		}
		cleanURL, host := sanitizeProbeURL(ep.URL)
		view := diagnosticsExternalProbeView{
			ID: ep.ID, VantageKind: ep.VantageKind, URL: cleanURL, Host: host,
			TimeoutMS: timeout, Status: "unknown", Working: false,
		}
		status.ExternalProbes = append(status.ExternalProbes, view)
		aggs[ep.ID] = &externalProbeAggregate{cfg: ep, nodes: map[string]bool{}}
	}

	diags, err := s.DB().ListNodeDiagnostics(ctx)
	if err != nil {
		return status, err
	}
	status.NodesWithDiagnostics = len(diags)
	nodes, err := s.DB().ListNodes(ctx)
	if err == nil {
		status.TotalNodes = len(nodes)
	}

	controlNodes := map[string]bool{}
	var controlLast *time.Time
	var lastRun *time.Time
	for i := range diags {
		d := &diags[i]
		if lastRun == nil || d.CheckedAt.After(*lastRun) {
			t := d.CheckedAt
			lastRun = &t
		}
		for _, c := range DecodeProbeChecks(d.ResultsJSON) {
			at := c.CheckedAt
			if at.IsZero() {
				at = d.CheckedAt
			}
			if c.VantageKind == "control" && (c.Layer == "tcp" || c.Layer == "tls" || c.Layer == "protocol") {
				controlNodes[d.NodeID] = true
				if controlLast == nil || at.After(*controlLast) {
					t := at
					controlLast = &t
				}
			}
			agg := aggs[c.Vantage]
			if agg == nil {
				continue
			}
			if c.VantageKind != "" && c.VantageKind != agg.cfg.VantageKind {
				continue
			}
			agg.nodes[d.NodeID] = true
			isError := c.Layer == "sensor" && c.Outcome == "error"
			event := &probeEvent{at: at, ok: !isError}
			if isError {
				class := strings.TrimSpace(c.ErrorClass)
				if class == "" {
					class = "sensor_error"
				}
				event.errorClass = class
				if agg.lastError == nil || at.After(*agg.lastError) {
					t := at
					agg.lastError = &t
				}
				if agg.lastEvent == nil || at.After(agg.lastEvent.at) || (at.Equal(agg.lastEvent.at) && agg.lastEvent.ok) {
					agg.lastEvent = event
				}
			} else {
				if agg.lastOK == nil || at.After(*agg.lastOK) {
					t := at
					agg.lastOK = &t
				}
				if agg.lastEvent == nil || at.After(agg.lastEvent.at) {
					agg.lastEvent = event
				}
			}
		}
	}

	// Latest snapshots show current status; short run history preserves
	// last_ok_at/last_error_at when the sensor transitions ok ↔ error.
	seenNodes := map[string]bool{}
	for i := range diags {
		nodeID := diags[i].NodeID
		if seenNodes[nodeID] {
			continue
		}
		seenNodes[nodeID] = true
		runs, rerr := s.DB().ListNodeDiagnosticRuns(ctx, nodeID, 100)
		if rerr != nil {
			continue
		}
		for j := range runs {
			run := &runs[j]
			for _, c := range DecodeProbeChecks(run.ResultsJSON) {
				agg := aggs[c.Vantage]
				if agg == nil {
					continue
				}
				if c.VantageKind != "" && c.VantageKind != agg.cfg.VantageKind {
					continue
				}
				at := c.CheckedAt
				if at.IsZero() {
					at = run.CheckedAt
				}
				if c.Layer == "sensor" && c.Outcome == "error" {
					if agg.lastError == nil || at.After(*agg.lastError) {
						t := at
						agg.lastError = &t
					}
				} else if agg.lastOK == nil || at.After(*agg.lastOK) {
					t := at
					agg.lastOK = &t
				}
			}
		}
	}

	if status.Enabled && len(controlNodes) > 0 {
		status.ControlPoint.Status = "ok"
	}
	status.ControlPoint.LastCheckedAt = shared.FmtTSP(controlLast)
	status.ControlPoint.NodesChecked = len(controlNodes)
	status.LastRunAt = shared.FmtTSP(lastRun)

	for i := range status.ExternalProbes {
		v := &status.ExternalProbes[i]
		agg := aggs[v.ID]
		v.NodesChecked = len(agg.nodes)
		switch {
		case agg.lastEvent == nil:
			v.Status = "unknown"
		case agg.lastEvent.ok:
			v.Status = "ok"
			v.Working = true
			v.LastCheckedAt = shared.FmtTS(agg.lastEvent.at)
			v.ErrorClass = nil
		default:
			v.Status = "error"
			v.Working = false
			v.LastCheckedAt = shared.FmtTS(agg.lastEvent.at)
			v.ErrorClass = agg.lastEvent.errorClass
		}
		if agg.lastOK != nil {
			v.LastOKAt = shared.FmtTS(*agg.lastOK)
		}
		if agg.lastError != nil {
			v.LastErrorAt = shared.FmtTS(*agg.lastError)
		}
	}
	return status, nil
}

func positiveInt(value, fallback int) int {
	if value > 0 {
		return value
	}
	return fallback
}

// sanitizeProbeURL keeps scheme/host/path only and strips userinfo, query and
// fragment so tokens embedded in a configured URL never reach the admin API.
func sanitizeProbeURL(raw string) (string, string) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", ""
	}
	u.User = nil
	u.RawQuery = ""
	u.ForceQuery = false
	u.Fragment = ""
	u.RawFragment = ""
	return u.String(), u.Host
}
