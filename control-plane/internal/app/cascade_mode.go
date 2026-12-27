package app

import (
	"encoding/json"
	"strings"
	"time"

	"avari-control-plane/internal/gate"
	"avari-control-plane/internal/store"
)

const (
	cascadeModeSplit = "split"
	cascadeModeFull  = "full"
)

func validCascadeMode(mode string) bool {
	return mode == cascadeModeSplit || mode == cascadeModeFull
}

// normalizeCreateCascadeMode validates optional cascade_mode for profile
// creation. AWG cascade defaults to split for backwards compatibility; other
// protocols and direct profiles reject an explicit mode.
func normalizeCreateCascadeMode(protocol, route, requested string) (string, *apiError) {
	if requested != "" {
		if protocol != "awg" || route != "cascade" {
			return "", badRequest("cascade_mode is only supported for awg cascade profiles")
		}
		if !validCascadeMode(requested) {
			return "", badRequest("cascade_mode must be split|full")
		}
		return requested, nil
	}
	if protocol == "awg" && route == "cascade" {
		return cascadeModeSplit, nil
	}
	return "", nil
}

func validateRotateCascadeMode(protocol, route, requested string) *apiError {
	if requested == "" {
		return nil
	}
	if protocol != "awg" || route != "cascade" {
		return badRequest("cascade_mode is only supported for awg cascade profiles")
	}
	if !validCascadeMode(requested) {
		return badRequest("cascade_mode must be split|full")
	}
	return nil
}

func cascadeModeFromSpecJSON(specJSON string) string {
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
	if json.Unmarshal(raw, &mode) != nil || !validCascadeMode(mode) {
		return ""
	}
	return mode
}

func effectiveCascadeMode(protocol, route, specJSON string) string {
	if protocol != "awg" || route != "cascade" {
		return ""
	}
	if mode := cascadeModeFromSpecJSON(specJSON); mode != "" {
		return mode
	}
	// Legacy profiles without cascade_mode are split.
	return cascadeModeSplit
}

func specJSONWithCascadeMode(specJSON, mode string) string {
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

func createCredentialSpecJSON(protocol, route, mode string) string {
	if protocol == "awg" && route == "cascade" {
		if mode == "" {
			mode = cascadeModeSplit
		}
		return specJSONWithCascadeMode("{}", mode)
	}
	return "{}"
}

func gateSpecFromCredential(cred *store.Credential) gate.CredentialSpec {
	var spec gate.CredentialSpec
	if cred != nil && strings.TrimSpace(cred.SpecJSON) != "" {
		_ = json.Unmarshal([]byte(cred.SpecJSON), &spec)
	}
	if cred != nil && cred.Protocol == "awg" && cred.Route == "cascade" {
		spec.CascadeMode = effectiveCascadeMode(cred.Protocol, cred.Route, cred.SpecJSON)
	}
	return spec
}

type gateCapabilityObservation struct {
	polledAt        time.Time
	awgCascadeModes bool
}

func (a *App) recordGateCapabilities(nodeID string, polled time.Time, caps *gate.Capabilities) {
	a.gateCapsMu.Lock()
	defer a.gateCapsMu.Unlock()
	if a.gateCaps == nil {
		a.gateCaps = make(map[string]gateCapabilityObservation)
	}
	ready := caps != nil && caps.AWGCascadeModes >= 1
	a.gateCaps[nodeID] = gateCapabilityObservation{polledAt: polled, awgCascadeModes: ready}
}

func (a *App) clearGateCapabilities(nodeID string) {
	a.gateCapsMu.Lock()
	defer a.gateCapsMu.Unlock()
	if a.gateCaps != nil {
		delete(a.gateCaps, nodeID)
	}
}

func (a *App) nodeSupportsAWGCascadeModes(nodeID string, now time.Time) bool {
	a.gateCapsMu.RLock()
	obs, ok := a.gateCaps[nodeID]
	a.gateCapsMu.RUnlock()
	if !ok || !obs.awgCascadeModes || obs.polledAt.IsZero() {
		return false
	}
	period := a.healthPollDelay()
	if now.Sub(obs.polledAt) > 2*period || obs.polledAt.Sub(now) > period {
		return false
	}
	return true
}

// syncCredentialCascadeModeFromGate mirrors cascade_mode from Gate spec_json
// into the CP credential without discarding unrelated spec fields. Legacy
// credentials without a mode normalize to split; an omitted mode from Gate
// preserves an existing explicit full mode.
func syncCredentialCascadeModeFromGate(cp *store.Credential, gateSpecJSON string) bool {
	if cp == nil || cp.Protocol != "awg" || cp.Route != "cascade" {
		return false
	}
	curMode := cascadeModeFromSpecJSON(cp.SpecJSON)
	gateMode := cascadeModeFromSpecJSON(gateSpecJSON)
	if gateMode != "" {
		if gateMode == curMode {
			return false
		}
		cp.SpecJSON = specJSONWithCascadeMode(cp.SpecJSON, gateMode)
		return true
	}
	if curMode == "" {
		cp.SpecJSON = specJSONWithCascadeMode(cp.SpecJSON, cascadeModeSplit)
		return true
	}
	return false
}
