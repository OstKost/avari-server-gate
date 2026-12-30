package diagnostics

import (
	"context"
	"net/netip"
	"time"

	"avari-control-plane/internal/config"
	"avari-control-plane/internal/gate"
	"avari-control-plane/internal/protocolcatalog"
	"avari-control-plane/internal/store"
)

type cascadeHealthView struct {
	Protocol string           `json:"protocol"`
	Health   healthAssessment `json:"health"`
	View     map[string]any   `json:"view,omitempty"`
}

type sensorHealthView struct {
	ID          string           `json:"id"`
	VantageKind string           `json:"vantage_kind"`
	Health      healthAssessment `json:"health"`
}

type protocolCapacity struct {
	Used   int `json:"used"`
	Max    int `json:"max"`
	WarnAt int `json:"warn_at_percent"`
}

func (s *Service) matrixCascades(ctx context.Context, now time.Time, node *store.NodeWithCapabilities) []cascadeHealthView {
	out := []cascadeHealthView{}
	source, ok := s.Cascade.(interface {
		MatrixCascadeViews(context.Context, time.Time) []map[string]any
	})
	if !ok {
		return out
	}
	allowed := map[string]bool{}
	if node != nil {
		for _, cap := range node.Capabilities {
			if (cap.CascadeEntry || cap.CascadeExit) && protocolcatalog.IsCascadeProtocol(cap.Protocol) {
				allowed[cap.Protocol] = true
			}
		}
	}
	for _, view := range source.MatrixCascadeViews(ctx, now) {
		protocol, _ := view["protocol"].(string)
		if node != nil && !allowed[protocol] {
			continue
		}
		pool, _ := view["exit_pool"].(map[string]any)
		entries, _ := view["entry_nodes"].([]map[string]any)
		exits, _ := pool["exits"].([]map[string]any)
		if len(entries) == 0 && len(exits) == 0 {
			continue
		}
		a := assessCascade(view, now, 3*time.Duration(positiveInt(s.Cfg.Gate.HealthIntervalSeconds, 30))*time.Second)
		item := cascadeHealthView{Protocol: protocol, Health: a}
		if node != nil {
			item.View = view
		}
		out = append(out, item)
	}
	return out
}

func assessCascade(view map[string]any, now time.Time, lifetime time.Duration) healthAssessment {
	var checked *time.Time
	if raw, ok := view["last_checked"].(string); ok {
		if at, err := time.Parse(time.RFC3339Nano, raw); err == nil {
			checked = &at
		}
	}
	result := assessment(healthUnknown, "CASCADE_DATA_INCOMPLETE", checked, now, lifetime)
	if result.Freshness != "fresh" || view["gate_state"] != "known" {
		return result
	}
	available, _ := view["available"].(bool)
	pool, _ := view["exit_pool"].(map[string]any)
	warning, _ := pool["warning"].(map[string]any)
	reason, _ := view["reason"].(map[string]any)
	active, _ := view["active_exit"].(map[string]any)
	reserve, _ := pool["healthy_count"].(int)
	code, _ := reason["code"].(string)
	result.Confidence = "medium"
	switch {
	case !available:
		result.Status, result.Reason = healthUnhealthy, code
		if code == "" {
			result.Reason = "CASCADE_UNAVAILABLE"
		}
	case active["egress_health"] == "unhealthy":
		result.Status, result.Reason = healthDegraded, "EGRESS_UNHEALTHY"
		if reserve == 0 {
			result.Status = healthUnhealthy
		}
	default:
		result.Status, result.Reason = healthHealthy, "CHECKS_PASSED"
		if code == "SINGLE_EXIT_NO_RESERVE" || warning["code"] == "SINGLE_EXIT_NO_RESERVE" {
			result.warn("SINGLE_EXIT_NO_RESERVE")
		}
		if active["egress_health"] != "healthy" {
			result.warn("ACTIVE_EXIT_DATA_INCOMPLETE")
		}
	}
	if view["manual_exit_selected"] == true {
		result.warn("MANUAL_EXIT_POLICY")
	}
	return result
}

func (s *Service) matrixModes(node store.NodeWithCapabilities, summary *nodeHealthSummary, cascades []cascadeHealthView, now time.Time) {
	for i := range summary.Protocols {
		item := &summary.Protocols[i]
		item.ModeHealth = map[string]healthAssessment{}
		for _, mode := range item.Modes {
			if !node.Node.Enabled {
				item.ModeHealth[mode] = assessment(healthUnknown, "NODE_DISABLED", nil, now, time.Minute)
				continue
			}
			a := assessment(healthUnknown, "CASCADE_DATA_INCOMPLETE", nil, now, time.Minute)
			if mode == "direct" {
				a = item.Health
			} else {
				for _, c := range cascades {
					if c.Protocol == item.Protocol {
						a = c.Health
						break
					}
				}
			}
			if mode == "split" && a.Status != healthUnhealthy {
				if source, ok := s.Cascade.(interface {
					MatrixAWGSplit(store.NodeWithCapabilities, time.Time) gate.AWGSplitStatus
				}); ok {
					split := source.MatrixAWGSplit(node, now)
					splitHealth := assessment(healthUnknown, "AWG_SPLIT_DATA_INCOMPLETE", split.CheckedAt, now, 2*time.Minute)
					if splitHealth.Freshness == "fresh" {
						switch {
						case split.State == "ok" && split.RouteState != "drift":
							splitHealth.Status, splitHealth.Reason = healthHealthy, "CHECKS_PASSED"
						case split.State == "degraded" || split.State == "missing" || split.RouteState == "drift":
							splitHealth.Status, splitHealth.Reason = healthDegraded, "AWG_SPLIT_DEGRADED"
						}
					}
					switch {
					case splitHealth.Status == healthDegraded:
						a = splitHealth
					case splitHealth.Status == healthUnknown:
						a.warn(splitHealth.Reason)
					}
				}
			}
			item.ModeHealth[mode] = a
		}
	}
}

func (s *Service) matrixCapacity(summary *nodeHealthSummary, node store.NodeWithCapabilities, counts map[string]int) {
	if counts == nil || !node.Node.Enabled {
		return
	}
	for i := range summary.Protocols {
		protocol := &summary.Protocols[i]
		for _, cap := range node.Capabilities {
			if cap.Protocol != protocol.Protocol || cap.MaxCredentials <= 0 {
				continue
			}
			used, limit, warn := counts[cap.Protocol], cap.MaxCredentials, positiveInt(cap.CapacityWarningPercent, 80)
			protocol.Capacity = &protocolCapacity{Used: used, Max: limit, WarnAt: warn}
			if float64(used)*100/float64(limit) >= float64(warn) {
				protocol.Health.warn("CREDENTIAL_CAPACITY_LOW")
				summary.Health.warn("CREDENTIAL_CAPACITY_LOW")
			}
			break
		}
	}
}

func evaluateInventory(n store.Node, expected map[string]config.HealthInventoryNode, now time.Time) healthAssessment {
	a := assessment(healthUnknown, "INVENTORY_DATA_INCOMPLETE", nil, now, time.Minute)
	target, ok := expected[n.Slug]
	if !ok {
		return a
	}
	a = assessment(healthHealthy, "INVENTORY_MATCH", &now, now, time.Minute)
	if target.IP != "" {
		want, wantErr := netip.ParseAddr(target.IP)
		got, gotErr := netip.ParseAddr(n.IP)
		if wantErr != nil || gotErr != nil {
			a.Status, a.Reason = healthUnknown, "INVENTORY_DATA_INCOMPLETE"
		} else if want.Unmap() != got.Unmap() {
			a.Status, a.Reason = healthDegraded, "INVENTORY_ADDRESS_MISMATCH"
		}
	}
	if target.Enabled != nil && *target.Enabled != n.Enabled || target.AdminOnly != nil && *target.AdminOnly != n.AdminOnly {
		a.Status, a.Reason = healthDegraded, "INVENTORY_FLAGS_MISMATCH"
	}
	return a
}

func (s *Service) matrixSensors(now time.Time, observations []*store.NodeDiagnostic) []sensorHealthView {
	out := []sensorHealthView{}
	age := time.Duration(3*positiveInt(s.Cfg.Diagnostics.IntervalSeconds, 120)) * time.Second
	events := map[string]ProbeCheck{}
	for _, observed := range observations {
		for _, c := range DecodeProbeChecks(observed.ResultsJSON) {
			if c.CheckedAt.IsZero() {
				c.CheckedAt = observed.CheckedAt
			}
			key := c.VantageKind + ":" + c.Vantage
			if old := events[key]; old.CheckedAt.Before(c.CheckedAt) || old.CheckedAt.Equal(c.CheckedAt) && c.Layer == "sensor" {
				events[key] = c
			}
		}
	}
	for _, sensor := range s.Cfg.Diagnostics.ExternalProbes {
		event := events[sensor.VantageKind+":"+sensor.ID]
		a := assessment(healthUnknown, "SENSOR_DATA_INCOMPLETE", &event.CheckedAt, now, age)
		if a.Freshness == "fresh" {
			a.Status, a.Reason = healthHealthy, "CHECKS_PASSED"
			if event.Layer == "sensor" {
				a.warn("SENSOR_DATA_INCOMPLETE")
			}
		}
		out = append(out, sensorHealthView{ID: sensor.ID, VantageKind: sensor.VantageKind, Health: a})
	}
	return out
}
