package cascade

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/gate"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/protocolcatalog"
	"avari-control-plane/internal/store"
)

type cascadeExitSnapshot struct {
	ExitID       string `json:"exit_id"`
	NodeID       string `json:"node_id"`
	NodeHealth   string `json:"node_health"`
	EgressHealth string `json:"egress_health"`
	LastChecked  string `json:"last_checked,omitempty"`
	Active       bool   `json:"active"`
}

func (s *Service) nodeForGateExit(nodes []store.Node, exitID string) *store.Node {
	for i := range nodes {
		n := &nodes[i]
		if n.GateExitID == exitID || n.Slug == exitID || n.ID == exitID {
			return n
		}
	}
	return nil
}

// SyncCascadeFromGate сохраняет снимок состояния каскада протокола, полученный
// от Gate (источник истины). При смене активного Exit фиксирует аудит failover.
func (s *Service) SyncCascadeFromGate(ctx context.Context, protocol string, c gate.Cascade, now time.Time) error {
	nodes, err := s.DB().ListNodes(ctx)
	if err != nil {
		return err
	}
	// capabilities для split_enabled и определения Entry узла
	split := true
	nws, _ := s.DB().ListNodesWithCapabilities(ctx)
	foundSplit := false
	for _, nw := range nws {
		for _, cp := range nw.Capabilities {
			if cp.Protocol == protocol && cp.CascadeEntry && cp.SplitEnabled {
				split = true
				foundSplit = true
			}
		}
	}
	if !foundSplit {
		for _, nw := range nws {
			for _, cp := range nw.Capabilities {
				if cp.Protocol == protocol && cp.CascadeEntry {
					split = false
				}
			}
		}
	}
	healthByExit := map[string]gate.CascadeExitHealth{}
	for _, eh := range c.ExitHealth {
		healthByExit[eh.ExitID] = eh
	}
	activeExitNodeID := ""
	if c.ActiveExit != "" {
		if n := s.nodeForGateExit(nodes, c.ActiveExit); n != nil {
			activeExitNodeID = n.ID
		}
	}
	if activeExitNodeID == "" && c.ManualExit != "" {
		if n := s.nodeForGateExit(nodes, c.ManualExit); n != nil {
			activeExitNodeID = n.ID
		}
	}
	activeSource := "gate_failover"
	if c.LastSwitch != nil && c.LastSwitch.Manual {
		activeSource = "manual"
	}
	var snaps []cascadeExitSnapshot
	for _, n := range nodes {
		// рассматриваем только узлы, которые реально являются Exit-ами в этом каскаде
		isExit := false
		for _, e := range c.Exits {
			if (n.GateExitID != "" && e.ID == n.GateExitID) || e.ID == n.Slug || e.ID == n.ID {
				isExit = true
				break
			}
		}
		if !isExit {
			continue
		}
		egress := "unknown"
		lastChecked := ""
		if eh, ok := healthByExit[n.GateExitID]; ok {
			egress = eh.State
			lastChecked = eh.CheckedAt
		} else if eh, ok := healthByExit[n.Slug]; ok {
			egress = eh.State
			lastChecked = eh.CheckedAt
		}
		sn := cascadeExitSnapshot{ExitID: n.GateExitID, NodeID: n.ID, NodeHealth: n.Health, EgressHealth: egress, LastChecked: lastChecked, Active: n.ID == activeExitNodeID}
		snaps = append(snaps, sn)
	}
	if snaps == nil {
		snaps = []cascadeExitSnapshot{}
	}
	exitsJSON, _ := json.Marshal(snaps)
	prev, prevErr := s.DB().GetCascadeState(ctx, protocol)
	var prevActive string
	if prevErr == nil && prev.GateState == "known" && prev.ActiveExitNodeID != nil {
		prevActive = *prev.ActiveExitNodeID
	}
	st := &store.CascadeState{
		Protocol: protocol, GateState: "known", Version: c.Version, Phase: c.Phase,
		ExitsJSON: string(exitsJSON), ActiveSource: activeSource, SplitEnabled: split,
		ObservedAt: &now, LastCheckedAt: &now, UpdatedAt: now,
	}
	if activeExitNodeID != "" {
		st.ActiveExitNodeID = &activeExitNodeID
	}
	if err := s.DB().UpsertCascadeState(ctx, st); err != nil {
		return err
	}
	s.recordMatrixCascade(protocol, c, nodes, now)
	if prevErr == nil && prevActive != "" && activeExitNodeID != "" && prevActive != activeExitNodeID {
		s.AuditSystem(ctx, "cascade.failover_observed", "cascade", protocol, "", "success", shared.AuditMeta{
			"from_node_id": prevActive, "to_node_id": activeExitNodeID, "version": c.Version, "source": activeSource,
		})
	}
	return nil
}

func (s *Service) MarkCascadeUnknown(ctx context.Context, protocol, reason string, now time.Time) {
	prev, err := s.DB().GetCascadeState(ctx, protocol)
	st := &store.CascadeState{Protocol: protocol, GateState: "unknown", Reason: reason, UpdatedAt: now, LastCheckedAt: &now}
	if err == nil {
		st.Version = prev.Version
		st.Phase = prev.Phase
		st.ExitsJSON = prev.ExitsJSON
		st.ActiveSource = prev.ActiveSource
		st.SplitEnabled = prev.SplitEnabled
		st.ObservedAt = prev.ObservedAt
	}
	_ = s.DB().UpsertCascadeState(ctx, st)
}

func nodeDisplay(n store.Node) map[string]any {
	return map[string]any{
		"node_id":      n.ID,
		"display_name": n.DisplayName,
		"country":      n.Country,
		"health":       healthEnum(n.Health),
		"last_checked": shared.FmtTSP(n.LastCheckedAt),
	}
}

func healthEnum(h string) string {
	switch h {
	case "healthy":
		return "healthy"
	case "degraded":
		return "degraded"
	case "unhealthy":
		return "unhealthy"
	default:
		return "unknown"
	}
}

func egressEnum(h string) string {
	if h == "healthy" || h == "unhealthy" {
		return h
	}
	return "unknown"
}

type cascadeComputation struct {
	protocol        string
	gateState       string
	revision        int64
	phase           string
	entryNodes      []map[string]any
	healthyEntries  int
	exitStates      []map[string]any
	healthyExits    int
	activeExit      map[string]any
	activeNodeID    string
	splitEnabled    bool
	awgCascadeModes bool
	poolWarning     map[string]any
	available       bool
	degraded        bool
	reason          map[string]any
	observedAt      *time.Time
	lastChecked     *time.Time
}

func reasonObj(code, msg, nodeID string) map[string]any {
	var nid any
	if nodeID != "" {
		nid = nodeID
	}
	return map[string]any{"code": code, "message": msg, "node_id": nid}
}

func (s *Service) ComputeCascade(ctx context.Context, protocol string, nodes []store.NodeWithCapabilities, state *store.CascadeState, allowAdminOnly bool, now time.Time) cascadeComputation {
	res := cascadeComputation{protocol: protocol, gateState: "unknown", splitEnabled: true}
	var snaps []cascadeExitSnapshot
	if state != nil {
		res.gateState = state.GateState
		res.revision = state.Version
		res.phase = state.Phase
		res.splitEnabled = state.SplitEnabled
		res.lastChecked = state.LastCheckedAt
		if state.GateState == "known" {
			res.observedAt = state.ObservedAt
		}
		_ = json.Unmarshal([]byte(state.ExitsJSON), &snaps)
		if state.ActiveExitNodeID != nil {
			res.activeNodeID = *state.ActiveExitNodeID
		}
	}
	snapByNode := map[string]cascadeExitSnapshot{}
	for _, s := range snaps {
		snapByNode[s.NodeID] = s
	}
	exitNodes := map[string]store.Node{}
	configuredEntries := 0
	for _, nw := range nodes {
		n := nw.Node
		if !n.Enabled || (n.AdminOnly && !allowAdminOnly) {
			continue
		}
		isEntry, isExit := false, false
		for _, c := range nw.Capabilities {
			if c.Protocol != protocol {
				continue
			}
			if c.CascadeEntry {
				isEntry = true
			}
			if c.CascadeExit {
				isExit = true
			}
		}
		if isEntry {
			configuredEntries++
			res.entryNodes = append(res.entryNodes, nodeDisplay(n))
			if shared.NodeHealthUsable(n.Health) {
				res.healthyEntries++
				if protocol == "awg" && s.NodeSupportsAWGCascadeModes(n.ID, now) {
					res.awgCascadeModes = true
				}
			}
		}
		if isExit {
			exitNodes[n.ID] = n
		}
	}
	if res.entryNodes == nil {
		res.entryNodes = []map[string]any{}
	}
	// Exit pool: все настроенные Exit-узлы + (если Gate знает Exit, не замапленный на CP) не показываем внутренние адреса.
	activeEgress := "unknown"
	for _, n := range nodes {
		if _, ok := exitNodes[n.Node.ID]; !ok {
			continue
		}
		snap, hasSnap := snapByNode[n.Node.ID]
		egress := "unknown"
		lastChecked := shared.FmtTSP(n.Node.LastCheckedAt)
		if hasSnap {
			egress = egressEnum(snap.EgressHealth)
			if snap.LastChecked != "" {
				lastChecked = snap.LastChecked
			}
		}
		active := res.gateState == "known" && n.Node.ID == res.activeNodeID
		if active {
			activeEgress = egress
		}
		res.exitStates = append(res.exitStates, map[string]any{
			"node_id":       n.Node.ID,
			"display_name":  n.Node.DisplayName,
			"country":       n.Node.Country,
			"node_health":   healthEnum(n.Node.Health),
			"egress_health": egress,
			"active":        active,
			"last_checked":  lastChecked,
		})
		if shared.NodeHealthUsable(n.Node.Health) && (res.gateState != "known" || egress != "unhealthy") {
			res.healthyExits++
		}
	}
	if res.exitStates == nil {
		res.exitStates = []map[string]any{}
	}
	if res.gateState == "known" && res.activeNodeID != "" {
		for _, n := range nodes {
			if n.Node.ID != res.activeNodeID {
				continue
			}
			source := "gate_failover"
			if state != nil && state.ActiveSource == "manual" {
				source = "manual"
			}
			egress := "unknown"
			if s, ok := snapByNode[n.Node.ID]; ok {
				egress = egressEnum(s.EgressHealth)
			}
			lastChecked := n.Node.LastCheckedAt
			if state != nil && state.ObservedAt != nil {
				lastChecked = state.ObservedAt
			}
			res.activeExit = map[string]any{
				"node_id":       n.Node.ID,
				"display_name":  n.Node.DisplayName,
				"country":       n.Node.Country,
				"source":        source,
				"egress_health": egress,
				"last_checked":  shared.FmtTSP(lastChecked),
			}
			break
		}
	}
	// Доступность и причины
	switch {
	case res.gateState != "known" && configuredEntries == 0:
		res.available = false
		res.degraded = true
		res.reason = reasonObj("NO_CASCADE_ENTRY", "No cascade entry node configured", "")
		res.poolWarning = res.reason
	case res.gateState != "known":
		res.available = false
		res.degraded = true
		res.reason = reasonObj("GATE_UNREACHABLE", "Gate state is unknown", "")
		res.poolWarning = res.reason
	case res.healthyEntries == 0:
		res.available = false
		res.degraded = true
		res.reason = reasonObj("NO_CASCADE_ENTRY", "No healthy cascade entry available", "")
		if res.healthyExits == 1 {
			res.poolWarning = reasonObj("SINGLE_EXIT_NO_RESERVE", "Only one healthy Exit is available; reserve is absent", "")
		} else if res.healthyExits == 0 {
			res.poolWarning = reasonObj("NO_HEALTHY_EXIT", "No healthy Exit available", "")
		}
	case res.healthyExits == 0:
		res.available = false
		res.degraded = true
		res.reason = reasonObj("NO_HEALTHY_EXIT", "No healthy Exit available in pool", "")
		res.poolWarning = res.reason
	case res.healthyExits == 1:
		res.available = true
		res.degraded = true
		res.reason = reasonObj("SINGLE_EXIT_NO_RESERVE", "Only one healthy Exit is available; reserve is absent", res.activeNodeID)
		res.poolWarning = res.reason
	default:
		res.available = true
		res.degraded = false
		if res.activeExit != nil && activeEgress == "unhealthy" {
			res.degraded = true
			res.reason = reasonObj("EGRESS_UNHEALTHY", "Active Exit egress probe is unhealthy", res.activeNodeID)
		}
	}
	return res
}

func (c cascadeComputation) exitPool() map[string]any {
	var observed any
	if c.gateState == "known" && c.observedAt != nil {
		observed = shared.FmtTS(*c.observedAt)
	}
	var warning any
	if c.poolWarning != nil {
		warning = c.poolWarning
	}
	return map[string]any{
		"healthy_count": c.healthyExits,
		"degraded":      c.degraded,
		"warning":       warning,
		"exits":         c.exitStates,
		"observed_at":   observed,
	}
}

func (c cascadeComputation) AvailabilityJSON() map[string]any {
	var reason any
	if c.reason != nil {
		reason = c.reason
	}
	var active any
	if c.activeExit != nil {
		active = c.activeExit
	}
	out := map[string]any{
		"available":     c.available,
		"degraded":      c.degraded,
		"reason":        reason,
		"gate_state":    c.gateState,
		"entry_nodes":   c.entryNodes,
		"exit_pool":     c.exitPool(),
		"active_exit":   active,
		"split_enabled": c.splitEnabled,
	}
	if c.protocol == "awg" {
		out["awg_cascade_modes"] = c.awgCascadeModes
	}
	return out
}

func (s *Service) DirectAvailability(protocol string, nodes []store.NodeWithCapabilities, allowAdminOnly bool) map[string]any {
	list := []map[string]any{}
	healthy := 0
	partial := false
	for _, nw := range nodes {
		n := nw.Node
		if !n.Enabled || (n.AdminOnly && !allowAdminOnly) {
			continue
		}
		ok := false
		for _, c := range nw.Capabilities {
			if c.Protocol == protocol && c.Direct {
				ok = true
			}
		}
		if !ok {
			continue
		}
		list = append(list, nodeDisplay(n))
		if shared.NodeHealthUsable(n.Health) {
			healthy++
			if n.Health == "degraded" {
				partial = true
			}
		}
	}
	var reason any
	available := healthy > 0
	if !available {
		reason = reasonObj("ALL_DIRECT_UNAVAILABLE", "No healthy direct node available for protocol", "")
	}
	return map[string]any{
		"available": available,
		"degraded":  available && partial,
		"reason":    reason,
		"nodes":     list,
	}
}

func (s *Service) availabilityProtocolEntry(ctx context.Context, proto string, nodes []store.NodeWithCapabilities, allowAdminOnly bool, now time.Time) map[string]any {
	entry := map[string]any{
		"protocol": proto,
		"direct":   s.DirectAvailability(proto, nodes, allowAdminOnly),
	}
	if protocolcatalog.IsCascadeProtocol(proto) {
		state, _ := s.DB().GetCascadeState(ctx, proto)
		comp := s.ComputeCascade(ctx, proto, nodes, state, allowAdminOnly, now)
		view := comp.AvailabilityJSON()
		if s.Cfg.Diagnostics.HealthMatrixCutover {
			shared.PresentationCascade(view)
		}
		entry["cascade"] = view
	}
	return entry
}

func (s *Service) handleAvailability(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireActive(w, r, ac) {
		return
	}
	ctx := r.Context()
	now := s.Now()
	nodes, err := s.DB().ListNodesWithCapabilities(ctx)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	nodes = s.PresentationNodes(ctx, nodes)
	accessible, err := shared.LoadAccessibleNodeIDs(ctx, s.DB(), ac.User)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	nodes = shared.FilterNodesForUser(ac.User, nodes, accessible)
	allowAdminOnly := ac.User.Role == "admin"
	protocols := []map[string]any{}
	for _, proto := range protocolcatalog.CredentialProtocolIDs() {
		protocols = append(protocols, s.availabilityProtocolEntry(ctx, proto, nodes, allowAdminOnly, now))
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{
		"generated_at": shared.FmtTS(now),
		"role":         ac.User.Role,
		"protocols":    protocols,
	})
}

// handlePublicTopology отдаёт публичный снимок доступности для лендинга:
// те же данные, что видит роль user, без admin_only узлов и без секретов.
func (s *Service) handlePublicTopology(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	now := s.Now()
	nodes, err := s.DB().ListNodesWithCapabilities(ctx)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	nodes = s.PresentationNodes(ctx, nodes)
	publicNodes := make([]store.NodeWithCapabilities, 0, len(nodes))
	for _, nw := range nodes {
		if nw.Node.AdminOnly {
			continue
		}
		publicNodes = append(publicNodes, nw)
	}
	nodes = publicNodes
	protocols := []map[string]any{}
	for _, proto := range protocolcatalog.CredentialProtocolIDs() {
		entry := s.availabilityProtocolEntry(ctx, proto, nodes, false, now)
		if direct, ok := entry["direct"].(map[string]any); ok {
			direct["nodes"] = []map[string]any{}
		}
		if cascade, ok := entry["cascade"].(map[string]any); ok {
			cascade["entry_nodes"] = []map[string]any{}
			cascade["exit_pool"] = []map[string]any{}
			if active, ok := cascade["active_exit"].(map[string]any); ok {
				cascade["active_exit"] = map[string]any{"health": active["health"]}
			}
			if reason, ok := cascade["reason"].(map[string]any); ok {
				delete(reason, "node_id")
			}
		}
		protocols = append(protocols, entry)
	}
	w.Header().Set("Cache-Control", "public, max-age=10")
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{
		"generated_at": shared.FmtTS(now),
		"role":         "user",
		"protocols":    protocols,
	})
}

// --- Admin cascades ---

func (s *Service) CascadeProtocolViews(ctx context.Context, now time.Time) []map[string]any {
	return s.cascadeProtocolViews(ctx, now, s.Cfg.Diagnostics.HealthMatrixCutover)
}

func (s *Service) cascadeProtocolViews(ctx context.Context, now time.Time, presentation bool) []map[string]any {
	nodes, _ := s.DB().ListNodesWithCapabilities(ctx)
	if presentation {
		nodes = s.PresentationNodes(ctx, nodes)
	} else {
		nodes = s.EffectiveNodeList(ctx, nodes)
	}
	out := []map[string]any{}
	for _, proto := range protocolcatalog.CascadeProtocolIDs() {
		state, _ := s.DB().GetCascadeState(ctx, proto)
		comp := s.ComputeCascade(ctx, proto, nodes, state, true, now)
		var reason any
		if comp.reason != nil {
			reason = comp.reason
		}
		var active any
		if comp.activeExit != nil {
			active = comp.activeExit
		}
		var lastChecked any
		if comp.lastChecked != nil {
			lastChecked = shared.FmtTS(*comp.lastChecked)
		}
		view := map[string]any{
			"protocol":    proto,
			"gate_state":  comp.gateState,
			"revision":    comp.revision,
			"available":   comp.available,
			"degraded":    comp.degraded,
			"reason":      reason,
			"entry_nodes": comp.entryNodes,
			"exit_pool":   comp.exitPool(),
			"active_exit": active,
			"failover_policy": map[string]any{
				"owner":                  "gate",
				"probe_interval_seconds": 10,
				"timeout_seconds":        3,
				"failure_threshold":      3,
				"success_threshold":      3,
				"cooldown_seconds":       60,
				"auto_failback":          false,
			},
			"last_checked": lastChecked,
		}
		if proto == "awg" {
			view["split_entries"] = s.EntrySplitViews(nodes, now)
		}
		if presentation {
			shared.PresentationCascade(view)
		}
		out = append(out, view)
	}
	return out
}

func (s *Service) handleAdminGetCascades(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireAdmin(w, r, ac) {
		return
	}
	now := s.Now()
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{
		"observed_at": shared.FmtTS(now),
		"protocols":   s.CascadeProtocolViews(r.Context(), now),
	})
}

func (s *Service) handleAdminSwitchCascade(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireAdmin(w, r, ac) {
		return
	}
	protocol := r.PathValue("protocol")
	if !protocolcatalog.IsCascadeProtocol(protocol) {
		httpapi.WriteError(w, r, httpapi.BadRequest("invalid protocol"))
		return
	}
	var req struct {
		Confirm          bool   `json:"confirm"`
		ExpectedRevision int64  `json:"expected_revision"`
		TargetExitNodeID string `json:"target_exit_node_id"`
		Reason           string `json:"reason"`
	}
	body, e := httpapi.DecodeJSONBody(r, &req, false)
	if e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	if !s.Guard.RequireStepUp(w, r, ac, req.Confirm) {
		return
	}
	if req.TargetExitNodeID == "" || req.ExpectedRevision < 0 || len(req.Reason) > 500 {
		httpapi.WriteError(w, r, httpapi.BadRequest("target_exit_node_id and expected_revision are required"))
		return
	}
	s.RunIdempotent(w, r, ac, body, true, func() (int, any, string, *httpapi.Error) {
		ctx := r.Context()
		now := s.Now()
		state, err := s.DB().GetCascadeState(ctx, protocol)
		if err != nil || state.GateState != "known" {
			return 0, nil, "", httpapi.ErrF(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "Gate cascade state is unknown")
		}
		if state.Version != req.ExpectedRevision {
			return 0, nil, "", httpapi.ErrF(http.StatusConflict, "REVISION_CONFLICT", "Cascade revision conflict")
		}
		nodes, err := s.DB().ListNodesWithCapabilities(ctx)
		if err != nil {
			return 0, nil, "", httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error")
		}
		nodes = s.EffectiveNodeList(ctx, nodes)
		var target *store.Node
		var anchor *store.Node
		var snaps []cascadeExitSnapshot
		_ = json.Unmarshal([]byte(state.ExitsJSON), &snaps)
		snapByNode := map[string]cascadeExitSnapshot{}
		for _, s := range snaps {
			snapByNode[s.NodeID] = s
		}
		for i := range nodes {
			n := nodes[i].Node
			if n.ID == req.TargetExitNodeID {
				nn := n
				target = &nn
			}
			if n.Enabled && shared.NodeHealthUsable(n.Health) {
				for _, c := range nodes[i].Capabilities {
					if c.Protocol == protocol && c.CascadeEntry && anchor == nil {
						an := n
						anchor = &an
					}
				}
			}
		}
		if target == nil {
			return 0, nil, "", httpapi.ErrNotFound("NODE_NOT_FOUND")
		}
		eligible := false
		for _, c := range func() []store.NodeCapability {
			for _, nw := range nodes {
				if nw.Node.ID == target.ID {
					return nw.Capabilities
				}
			}
			return nil
		}() {
			if c.Protocol == protocol && c.CascadeExit {
				eligible = true
			}
		}
		if !eligible || !target.Enabled {
			return 0, nil, "", httpapi.ErrF(http.StatusConflict, "NO_ELIGIBLE_NODE", "Target node is not a cascade exit for protocol")
		}
		if !shared.NodeHealthUsable(target.Health) {
			return 0, nil, "", httpapi.ErrF(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "Target exit node is unavailable")
		}
		if snap, ok := snapByNode[target.ID]; ok && snap.EgressHealth == "unhealthy" {
			return 0, nil, "", httpapi.ErrF(http.StatusConflict, "NO_ELIGIBLE_NODE", "Target exit egress is unhealthy")
		}
		if snap, ok := snapByNode[target.ID]; ok && snap.NodeHealth != "" && !shared.NodeHealthUsable(snap.NodeHealth) {
			return 0, nil, "", httpapi.ErrF(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "Target exit node is unavailable")
		}
		gateExitID := target.GateExitID
		if gateExitID == "" {
			gateExitID = target.Slug
		}
		if anchor == nil {
			return 0, nil, "", httpapi.ErrF(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "No healthy cascade entry node to execute switch")
		}
		opID := shared.NewID()
		payload, _ := json.Marshal(map[string]any{
			"protocol": protocol, "target_exit_node_id": target.ID, "gate_exit_id": gateExitID,
			"version": req.ExpectedRevision, "reason": req.Reason,
		})
		actor := ac.User.ID
		op := &store.Operation{
			ID: opID, IdempotencyKey: r.Header.Get("Idempotency-Key"), ActorID: &actor, Type: "switch_cascade_exit",
			NodeID: &anchor.ID, Protocol: &protocol, PayloadJSON: string(payload), State: "pending", CreatedAt: now, UpdatedAt: now,
		}
		if err := s.DB().CreateOperation(ctx, op); err != nil {
			return 0, nil, "", httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error")
		}
		s.Audit(ctx, r, ac, "cascade.switch_requested", "cascade", protocol, opID, "success", shared.AuditMeta{
			"target_exit_node_id": target.ID, "expected_revision": req.ExpectedRevision, "reason": req.Reason,
		})
		return http.StatusAccepted, map[string]any{
			"operation_id": opID, "protocol": protocol, "accepted_at": shared.FmtTS(now),
		}, opID, nil
	})
}
