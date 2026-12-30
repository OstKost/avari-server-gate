package cascade

import (
	"encoding/json"
	"strings"
	"time"

	"avari-control-plane/internal/gate"
	"avari-control-plane/internal/gate/generated"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
)

const (
	CascadeModeSplit = "split"
	CascadeModeFull  = "full"
)

func ValidCascadeMode(mode string) bool {
	return mode == CascadeModeSplit || mode == CascadeModeFull
}

// NormalizeCreateCascadeMode validates optional cascade_mode for profile
// creation. AWG cascade defaults to split for backwards compatibility; other
// protocols and direct profiles reject an explicit mode.
func NormalizeCreateCascadeMode(protocol, route, requested string) (string, *httpapi.Error) {
	if requested != "" {
		if protocol != "awg" || route != "cascade" {
			return "", httpapi.BadRequest("cascade_mode is only supported for awg cascade profiles")
		}
		if !ValidCascadeMode(requested) {
			return "", httpapi.BadRequest("cascade_mode must be split|full")
		}
		return requested, nil
	}
	if protocol == "awg" && route == "cascade" {
		return CascadeModeSplit, nil
	}
	return "", nil
}

func ValidateRotateCascadeMode(protocol, route, requested string) *httpapi.Error {
	if requested == "" {
		return nil
	}
	if protocol != "awg" || route != "cascade" {
		return httpapi.BadRequest("cascade_mode is only supported for awg cascade profiles")
	}
	if !ValidCascadeMode(requested) {
		return httpapi.BadRequest("cascade_mode must be split|full")
	}
	return nil
}

func CascadeModeFromSpecJSON(specJSON string) string {
	if strings.TrimSpace(specJSON) == "" {
		return ""
	}
	var spec map[string]json.RawMessage
	if json.Unmarshal([]byte(specJSON), &spec) != nil {
		return ""
	}
	raw, ok := spec["cascade_mode"]
	if !ok {
		return ""
	}
	var mode string
	if json.Unmarshal(raw, &mode) != nil || !ValidCascadeMode(mode) {
		return ""
	}
	return mode
}

func EffectiveCascadeMode(protocol, route, specJSON string) string {
	if protocol != "awg" || route != "cascade" {
		return ""
	}
	if mode := CascadeModeFromSpecJSON(specJSON); mode != "" {
		return mode
	}
	// Legacy profiles without cascade_mode are split.
	return CascadeModeSplit
}

func SpecJSONWithCascadeMode(specJSON, mode string) string {
	if mode == "" {
		if strings.TrimSpace(specJSON) == "" {
			return "{}"
		}
		return specJSON
	}
	spec := map[string]any{}
	if strings.TrimSpace(specJSON) != "" {
		_ = json.Unmarshal([]byte(specJSON), &spec)
	}
	if spec == nil {
		spec = map[string]any{}
	}
	spec["cascade_mode"] = mode
	raw, err := json.Marshal(spec)
	if err != nil {
		raw, _ = json.Marshal(map[string]string{"cascade_mode": mode})
	}
	return string(raw)
}

func CreateCredentialSpecJSON(protocol, route, mode string) string {
	if protocol == "awg" && route == "cascade" {
		if mode == "" {
			mode = CascadeModeSplit
		}
		return SpecJSONWithCascadeMode("{}", mode)
	}
	return "{}"
}

func GateSpecFromCredential(cred *store.Credential) gate.CredentialSpec {
	var spec gate.CredentialSpec
	if cred != nil && strings.TrimSpace(cred.SpecJSON) != "" {
		_ = json.Unmarshal([]byte(cred.SpecJSON), &spec)
	}
	if cred != nil && cred.Protocol == "awg" && cred.Route == "cascade" {
		spec.CascadeMode = EffectiveCascadeMode(cred.Protocol, cred.Route, cred.SpecJSON)
	}
	return spec
}

type gateCapabilityObservation struct {
	polledAt        time.Time
	awgCascadeModes bool
	version         string
	status          *generated.StatusResponse
	probe           gate.StatusProbe
}

func (s *Service) RecordGateCapabilities(nodeID string, polled time.Time, caps *gate.Capabilities) {
	s.recordGateObservation(nodeID, polled, caps, nil, gate.StatusProbe{})
}

func (s *Service) recordGateObservation(nodeID string, polled time.Time, caps *gate.Capabilities, status map[string]any, probe gate.StatusProbe) {
	obs := gateCapabilityObservation{polledAt: polled, probe: probe}
	if data, err := json.Marshal(status); err == nil && len(status) > 0 {
		var decoded generated.StatusResponse
		if json.Unmarshal(data, &decoded) == nil {
			obs.status = &decoded
			obs.version = decoded.AvariServerGate.Version
		}
	}
	if caps != nil {
		obs.awgCascadeModes = caps.AWGCascadeModes >= 1
		if caps.GateVersion != "" {
			obs.version = caps.GateVersion
		}
	}
	s.gateCapsMu.Lock()
	defer s.gateCapsMu.Unlock()
	if s.gateCaps == nil {
		s.gateCaps = make(map[string]gateCapabilityObservation)
	}
	s.gateCaps[nodeID] = obs
}

func (s *Service) GateProbe(nodeID string, at time.Time) gate.StatusProbe {
	s.gateCapsMu.RLock()
	defer s.gateCapsMu.RUnlock()
	observed := s.gateCaps[nodeID]
	if observed.polledAt.Equal(at) {
		return observed.probe
	}
	return gate.StatusProbe{}
}

func (s *Service) GateObservation(nodeID string, now time.Time) *generated.StatusResponse {
	s.gateCapsMu.RLock()
	obs := s.gateCaps[nodeID]
	s.gateCapsMu.RUnlock()
	if now.Sub(obs.polledAt) > 3*s.HealthPollDelay() || obs.polledAt.After(now) {
		return nil
	}
	return obs.status
}

func (s *Service) GateVersion(nodeID string, now time.Time) string {
	s.gateCapsMu.RLock()
	obs := s.gateCaps[nodeID]
	s.gateCapsMu.RUnlock()
	if now.Sub(obs.polledAt) > 3*s.HealthPollDelay() || obs.polledAt.After(now) {
		return ""
	}
	return obs.version
}

func (s *Service) ClearGateCapabilities(nodeID string) {
	s.gateCapsMu.Lock()
	defer s.gateCapsMu.Unlock()
	if s.gateCaps != nil {
		delete(s.gateCaps, nodeID)
	}
}

func (s *Service) NodeSupportsAWGCascadeModes(nodeID string, now time.Time) bool {
	s.gateCapsMu.RLock()
	obs, ok := s.gateCaps[nodeID]
	s.gateCapsMu.RUnlock()
	if !ok || !obs.awgCascadeModes || obs.polledAt.IsZero() {
		return false
	}
	period := s.HealthPollDelay()
	if now.Sub(obs.polledAt) > 2*period || obs.polledAt.Sub(now) > period {
		return false
	}
	return true
}

// SyncCredentialCascadeModeFromGate mirrors cascade_mode from Gate spec_json
// into the CP credential without discarding unrelated spec fields. Legacy
// credentials without a mode normalize to split; an omitted mode from Gate
// preserves an existing explicit full mode.
func SyncCredentialCascadeModeFromGate(cp *store.Credential, gateSpecJSON string) bool {
	if cp == nil || cp.Protocol != "awg" || cp.Route != "cascade" {
		return false
	}
	curMode := CascadeModeFromSpecJSON(cp.SpecJSON)
	gateMode := CascadeModeFromSpecJSON(gateSpecJSON)
	if gateMode != "" {
		if gateMode == curMode {
			return false
		}
		cp.SpecJSON = SpecJSONWithCascadeMode(cp.SpecJSON, gateMode)
		return true
	}
	if curMode == "" {
		cp.SpecJSON = SpecJSONWithCascadeMode(cp.SpecJSON, CascadeModeSplit)
		return true
	}
	return false
}
