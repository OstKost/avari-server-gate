package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"avari-control-plane/internal/gate"
	"avari-control-plane/internal/profilename"
	"avari-control-plane/internal/store"
)

var (
	validProtocols = map[string]bool{"mieru": true, "hy2": true, "awg": true}
	validRoutes    = map[string]bool{"direct": true, "cascade": true}
	validStatuses  = map[string]bool{"provisioning": true, "active": true, "unavailable": true, "rotation_pending": true, "revocation_pending": true, "revoked": true, "failed": true}
	defaultMaxCred = map[string]int{"awg": 100, "mieru": 500, "hy2": 500}
)

func maxCredentialsFor(protocol string, cap store.NodeCapability) int {
	if cap.MaxCredentials > 0 {
		return cap.MaxCredentials
	}
	return defaultMaxCred[protocol]
}

type createProfileInput struct {
	Protocol string `json:"protocol"`
	Route    string `json:"route"`
	NodeID   string `json:"node_id"`
	Label    string `json:"label"`
}

func (a *App) handleCreateProfile(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireActive(w, r, ac) {
		return
	}
	var req createProfileInput
	body, e := decodeJSONBody(r, &req, false)
	if e != nil {
		a.writeError(w, r, e)
		return
	}
	if !validProtocols[req.Protocol] || !validRoutes[req.Route] {
		a.writeError(w, r, badRequest("protocol must be mieru|hy2|awg and route direct|cascade"))
		return
	}
	if len(req.Label) > 64 {
		a.writeError(w, r, badRequest("label too long"))
		return
	}
	a.runIdempotent(w, r, ac, body, true, func() (int, any, string, *apiError) {
		ctx := r.Context()
		now := a.now()
		var profile *store.Profile
		var op *store.Operation
		err := a.Store.WithTx(ctx, func(tx store.Store) error {
			p, o, ae := a.createProfileTx(ctx, tx, ac.User, req, r.Header.Get("Idempotency-Key"), now)
			if ae != nil {
				return ae
			}
			profile, op = p, o
			return nil
		})
		if err != nil {
			var ae *apiError
			if errors.As(err, &ae) {
				return 0, nil, "", ae
			}
			if errors.Is(err, store.ErrConflict) {
				return 0, nil, "", errf(http.StatusConflict, "CREDENTIAL_CONFLICT", "Credential conflict")
			}
			a.Log.Error("create profile failed", "error", err.Error(), "request_id", requestIDFrom(ctx))
			return 0, nil, "", errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		a.audit(ctx, r, ac, "profile.create", "profile", profile.ID, op.ID, "success", auditMeta{
			"protocol": profile.Protocol, "route": profile.Route, "node_id": profile.NodeID,
		})
		return http.StatusAccepted, map[string]any{
			"profile":      a.profileJSON(ctx, profile),
			"operation_id": op.ID,
		}, op.ID, nil
	})
}

// createProfileTx проверяет квоты/лимиты, выбирает узел и атомарно создаёт
// профиль, credential-ссылку и операцию outbox.
func (a *App) createProfileTx(ctx context.Context, tx store.Store, user *store.User, req createProfileInput, idemKey string, now time.Time) (*store.Profile, *store.Operation, *apiError) {
	// 1) Квоты пользователя (pending-создание резервирует слот).
	quota := a.quotaForStore(ctx, tx, user)
	if quota.Total >= quota.MaxActive {
		return nil, nil, errf(http.StatusConflict, "PROFILE_QUOTA_EXCEEDED", "Active profile quota exceeded")
	}
	if quota.ByProtocol[req.Protocol] >= quota.MaxPerProtocol {
		return nil, nil, errf(http.StatusConflict, "PROFILE_QUOTA_EXCEEDED", "Per-protocol profile quota exceeded")
	}
	nodes, err := tx.ListNodesWithCapabilities(ctx)
	if err != nil {
		return nil, nil, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
	}
	nodes = applyEffectiveNodeList(ctx, tx, nodes)
	allowAdminOnly := user.Role == "admin"
	allowExclusive := allowAdminOnly || user.BillingRole == "exclusive"
	var chosen *store.NodeWithCapabilities
	var chosenCap store.NodeCapability

	capacityOK := func(nw store.NodeWithCapabilities, c store.NodeCapability) (bool, error) {
		cur, err := tx.CountNodeProfiles(ctx, nw.Node.ID, req.Protocol)
		if err != nil {
			return false, err
		}
		return cur < maxCredentialsFor(req.Protocol, c), nil
	}

	if req.NodeID != "" {
		var explicit *store.NodeWithCapabilities
		for i := range nodes {
			if nodes[i].Node.ID == req.NodeID {
				explicit = &nodes[i]
				break
			}
		}
		if explicit == nil {
			return nil, nil, errNotFound("NODE_NOT_FOUND")
		}
		if explicit.Node.AdminOnly && !allowAdminOnly {
			return nil, nil, errf(http.StatusForbidden, "ADMIN_ONLY", "Node is available to administrators only")
		}
		if explicit.Node.BillingExclusive && !allowExclusive {
			return nil, nil, errf(http.StatusForbidden, "FORBIDDEN", "Node is available to exclusive users only")
		}
		if !explicit.Node.Enabled {
			return nil, nil, errf(http.StatusConflict, "NO_ELIGIBLE_NODE", "Node is disabled")
		}
		capFound := false
		for _, c := range explicit.Capabilities {
			if c.Protocol != req.Protocol {
				continue
			}
			if req.Route == "direct" && c.Direct {
				chosen, chosenCap, capFound = explicit, c, true
			}
			if req.Route == "cascade" && c.CascadeEntry {
				chosen, chosenCap, capFound = explicit, c, true
			}
		}
		if !capFound {
			return nil, nil, errf(http.StatusConflict, "NO_ELIGIBLE_NODE", "Node does not support requested protocol and route")
		}
		if !nodeHealthUsable(explicit.Node.Health) {
			return nil, nil, errf(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "Node is unavailable")
		}
		ok, err := capacityOK(*explicit, chosenCap)
		if err != nil {
			return nil, nil, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		if !ok {
			return nil, nil, errf(http.StatusUnprocessableEntity, "NODE_CAPACITY_EXCEEDED", "Node capacity exceeded")
		}
		if req.Route == "cascade" {
			if !a.hasHealthyExit(nodes, req.Protocol, allowAdminOnly, allowExclusive) {
				return nil, nil, errf(http.StatusConflict, "CASCADE_UNAVAILABLE", "No healthy cascade exit available")
			}
		}
	} else if req.Route == "direct" {
		var configured []store.NodeWithCapabilities
		var cfgCaps []store.NodeCapability
		for _, nw := range nodes {
			if !nw.Node.Enabled || (nw.Node.AdminOnly && !allowAdminOnly) {
				continue
			}
			for _, c := range nw.Capabilities {
				if c.Protocol == req.Protocol && c.Direct {
					configured = append(configured, nw)
					cfgCaps = append(cfgCaps, c)
					break
				}
			}
		}
		if len(configured) == 0 {
			return nil, nil, errf(http.StatusConflict, "NO_ELIGIBLE_NODE", "No eligible node for requested protocol")
		}
		var healthy []int
		for i := range configured {
			if nodeHealthUsable(configured[i].Node.Health) {
				healthy = append(healthy, i)
			}
		}
		if len(healthy) == 0 {
			return nil, nil, errf(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "No healthy node available")
		}
		bestIdx := -1
		bestCur := int(^uint(0) >> 1)
		capacityFull := true
		for _, i := range healthy {
			ok, err := capacityOK(configured[i], cfgCaps[i])
			if err != nil {
				return nil, nil, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
			}
			if !ok {
				continue
			}
			capacityFull = false
			cur, _ := tx.CountNodeProfiles(ctx, configured[i].Node.ID, req.Protocol)
			if cur < bestCur || (cur == bestCur && (bestIdx == -1 || configured[i].Node.Slug < configured[bestIdx].Node.Slug)) {
				bestCur = cur
				bestIdx = i
			}
		}
		if bestIdx == -1 {
			if capacityFull {
				return nil, nil, errf(http.StatusUnprocessableEntity, "NODE_CAPACITY_EXCEEDED", "Node capacity exceeded")
			}
			return nil, nil, errf(http.StatusConflict, "NO_ELIGIBLE_NODE", "No eligible node")
		}
		chosen = &configured[bestIdx]
		chosenCap = cfgCaps[bestIdx]
	} else { // cascade auto
		type pair struct {
			nw  store.NodeWithCapabilities
			cap store.NodeCapability
		}
		entryConfigured := false
		var entries []pair
		for _, nw := range nodes {
			if !nw.Node.Enabled || (nw.Node.AdminOnly && !allowAdminOnly) {
				continue
			}
			for _, c := range nw.Capabilities {
				if c.Protocol == req.Protocol && c.CascadeEntry {
					entryConfigured = true
					if nodeHealthUsable(nw.Node.Health) {
						entries = append(entries, pair{nw, c})
					}
					break
				}
			}
		}
		if !entryConfigured || len(entries) == 0 || !a.hasHealthyExit(nodes, req.Protocol, allowAdminOnly, allowExclusive) {
			return nil, nil, errf(http.StatusConflict, "CASCADE_UNAVAILABLE", "Cascade is unavailable: no healthy entry or exit")
		}
		best := -1
		bestCur := int(^uint(0) >> 1)
		for i := range entries {
			ok, err := capacityOK(entries[i].nw, entries[i].cap)
			if err != nil {
				return nil, nil, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
			}
			if !ok {
				continue
			}
			cur, _ := tx.CountNodeProfiles(ctx, entries[i].nw.Node.ID, req.Protocol)
			if cur < bestCur || (cur == bestCur && (best == -1 || entries[i].nw.Node.Slug < entries[best].nw.Node.Slug)) {
				bestCur = cur
				best = i
			}
		}
		if best == -1 {
			return nil, nil, errf(http.StatusUnprocessableEntity, "NODE_CAPACITY_EXCEEDED", "Node capacity exceeded")
		}
		nw := entries[best].nw
		chosen = &nw
		chosenCap = entries[best].cap
	}
	_ = chosenCap

	profileID := newID()
	credID := newID()
	opID := newID()
	var labelPtr *string
	if req.Label != "" {
		labelPtr = &req.Label
	}
	existingNames, err := tx.ListProfileTechnicalNames(ctx, user.ID)
	if err != nil {
		return nil, nil, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
	}
	labelText := ""
	if labelPtr != nil {
		labelText = *labelPtr
	}
	techName := profilename.Next(existingNames, profilename.Base(chosen.Node.DisplayName, req.Protocol, req.Route, labelText))
	profile := &store.Profile{
		ID: profileID, UserID: user.ID, Label: labelPtr, TechnicalName: techName, Protocol: req.Protocol, Route: req.Route,
		NodeID: chosen.Node.ID, CredentialID: credID, Status: "provisioning",
		AdminOnly: chosen.Node.AdminOnly, Revision: 1, CreatedAt: now, UpdatedAt: now,
	}
	cred := &store.Credential{
		CredentialID: credID, NodeID: chosen.Node.ID, ProfileID: &profileID, Protocol: req.Protocol,
		Route: req.Route, SpecJSON: "{}", GateRevision: 0, State: "pending", CreatedAt: now, UpdatedAt: now,
	}
	payload, _ := json.Marshal(map[string]any{
		"protocol": req.Protocol, "route": req.Route, "label": req.Label,
		"node_id": chosen.Node.ID, "node_slug": chosen.Node.Slug,
	})
	actor := user.ID
	op := &store.Operation{
		ID: opID, IdempotencyKey: idemKey, ActorID: &actor, Type: "create_profile",
		ProfileID: &profileID, CredentialID: &credID, NodeID: &chosen.Node.ID, Protocol: &req.Protocol,
		PayloadJSON: string(payload), State: "pending", CreatedAt: now, UpdatedAt: now,
	}
	if err := tx.CreateProfileBundle(ctx, profile, cred, op); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, nil, errf(http.StatusConflict, "CREDENTIAL_CONFLICT", "Credential conflict")
		}
		return nil, nil, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
	}
	return profile, op, nil
}

type quotaInfo struct {
	Total          int
	ByProtocol     map[string]int
	MaxActive      int
	MaxPerProtocol int
}

func (a *App) quotaForStore(ctx context.Context, st store.Store, u *store.User) quotaInfo {
	maxActive := a.Cfg.Settings.MaxActiveProfiles
	maxPerProto := a.Cfg.Settings.MaxPerProtocol
	if u.Role == "admin" {
		maxActive = a.Cfg.Settings.AdminMaxActiveProfiles
		maxPerProto = a.Cfg.Settings.AdminMaxPerProtocol
	}
	if u.QuotaOverrideJSON != "" && u.QuotaOverrideJSON != "{}" {
		var ov struct {
			MaxActiveProfiles *int `json:"max_active_profiles"`
			MaxPerProtocol    *int `json:"max_per_protocol"`
		}
		if json.Unmarshal([]byte(u.QuotaOverrideJSON), &ov) == nil {
			if ov.MaxActiveProfiles != nil {
				maxActive = *ov.MaxActiveProfiles
			}
			if ov.MaxPerProtocol != nil {
				maxPerProto = *ov.MaxPerProtocol
			}
		}
	}
	total, byProto, _ := st.CountUserProfiles(ctx, u.ID)
	if byProto == nil {
		byProto = map[string]int{}
	}
	return quotaInfo{Total: total, ByProtocol: byProto, MaxActive: maxActive, MaxPerProtocol: maxPerProto}
}

func (a *App) hasHealthyExit(nodes []store.NodeWithCapabilities, protocol string, allowAdminOnly, allowExclusive bool) bool {
	for _, nw := range nodes {
		if !nw.Node.Enabled || !nodeHealthUsable(nw.Node.Health) || (nw.Node.AdminOnly && !allowAdminOnly) || (nw.Node.BillingExclusive && !allowExclusive) {
			continue
		}
		for _, c := range nw.Capabilities {
			if c.Protocol == protocol && c.CascadeExit {
				return true
			}
		}
	}
	return false
}

func (a *App) handleListProfiles(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireActive(w, r, ac) {
		return
	}
	q := r.URL.Query()
	f := store.ProfileFilter{UserID: ac.User.ID, Protocol: q.Get("protocol"), Route: q.Get("route"), Status: q.Get("status"), Cursor: q.Get("cursor"), Limit: parseLimit(q.Get("limit"), 20)}
	if f.Protocol != "" && !validProtocols[f.Protocol] || f.Route != "" && !validRoutes[f.Route] || f.Status != "" && !validStatuses[f.Status] {
		a.writeError(w, r, badRequest("invalid filter"))
		return
	}
	items, next, err := a.Store.ListProfiles(r.Context(), f)
	if err != nil {
		a.writeError(w, r, errf(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	out := make([]map[string]any, 0, len(items))
	for i := range items {
		out = append(out, a.profileJSON(r.Context(), &items[i]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "next_cursor": nilIfEmpty(next)})
}

func (a *App) handleAdminListProfiles(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireAdmin(w, r, ac) {
		return
	}
	q := r.URL.Query()
	f := store.ProfileFilter{UserID: q.Get("user_id"), Protocol: q.Get("protocol"), Status: q.Get("status"), Cursor: q.Get("cursor"), Limit: parseLimit(q.Get("limit"), 20)}
	if f.Protocol != "" && !validProtocols[f.Protocol] || f.Status != "" && !validStatuses[f.Status] {
		a.writeError(w, r, badRequest("invalid filter"))
		return
	}
	items, next, err := a.Store.ListProfiles(r.Context(), f)
	if err != nil {
		a.writeError(w, r, errf(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	out := make([]map[string]any, 0, len(items))
	for i := range items {
		out = append(out, a.profileJSON(r.Context(), &items[i]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "next_cursor": nilIfEmpty(next)})
}

func parseLimit(s string, def int) int {
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > 100 {
		return def
	}
	return n
}

func (a *App) handleGetProfile(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireActive(w, r, ac) {
		return
	}
	p, err := a.Store.GetProfile(r.Context(), r.PathValue("profile_id"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			a.writeError(w, r, errNotFound("PROFILE_NOT_FOUND"))
			return
		}
		a.writeError(w, r, errf(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if p.UserID != ac.User.ID {
		a.writeError(w, r, errf(http.StatusForbidden, "FORBIDDEN", "Profile belongs to another user"))
		return
	}
	writeJSON(w, http.StatusOK, a.profileJSON(r.Context(), p))
}

func (a *App) handleRotateProfile(w http.ResponseWriter, r *http.Request) {
	a.profileMutation(w, r, "rotate_profile", "rotation_pending")
}

func (a *App) handleRevokeProfile(w http.ResponseWriter, r *http.Request) {
	a.profileMutation(w, r, "revoke_profile", "revocation_pending")
}

func (a *App) profileMutation(w http.ResponseWriter, r *http.Request, opType, pendingStatus string) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireActive(w, r, ac) {
		return
	}
	if !a.requireFreshStepUp(w, r, ac) {
		return
	}
	var req struct {
		ExpectedRevision int64  `json:"expected_revision"`
		Reason           string `json:"reason"`
	}
	body, e := decodeJSONBody(r, &req, false)
	if e != nil {
		a.writeError(w, r, e)
		return
	}
	if req.ExpectedRevision < 1 {
		a.writeError(w, r, badRequest("expected_revision is required"))
		return
	}
	if len(req.Reason) > 500 {
		a.writeError(w, r, badRequest("reason too long"))
		return
	}
	profileID := r.PathValue("profile_id")
	a.runIdempotent(w, r, ac, body, true, func() (int, any, string, *apiError) {
		ctx := r.Context()
		now := a.now()
		var op *store.Operation
		err := a.Store.WithTx(ctx, func(tx store.Store) error {
			p, err := tx.GetProfile(ctx, profileID)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return errNotFound("PROFILE_NOT_FOUND")
				}
				return err
			}
			if p.UserID != ac.User.ID {
				return errf(http.StatusForbidden, "FORBIDDEN", "Profile belongs to another user")
			}
			if p.Revision != req.ExpectedRevision {
				return errf(http.StatusConflict, "REVISION_CONFLICT", "Profile revision conflict")
			}
			switch p.Status {
			case "revoked":
				return errf(http.StatusConflict, "CREDENTIAL_CONFLICT", "Profile is revoked")
			case "provisioning", "rotation_pending", "revocation_pending":
				return errf(http.StatusConflict, "OPERATION_PENDING", "Another operation is in progress")
			case "failed":
				return errf(http.StatusConflict, "CREDENTIAL_CONFLICT", "Profile is failed")
			}
			pending, err := tx.HasPendingOperation(ctx, p.ID)
			if err != nil {
				return err
			}
			if pending {
				return errf(http.StatusConflict, "OPERATION_PENDING", "Another operation is in progress")
			}
			cred, err := tx.GetCredentialByProfileID(ctx, p.ID)
			if err != nil {
				return errf(http.StatusConflict, "CREDENTIAL_CONFLICT", "Credential reference is missing")
			}
			opID := newID()
			payload, _ := json.Marshal(map[string]any{
				"expected_revision": req.ExpectedRevision,
				"reason":            req.Reason,
				"protocol":          p.Protocol,
				"route":             p.Route,
				"node_id":           p.NodeID,
				"gate_revision":     cred.GateRevision,
			})
			actor := ac.User.ID
			op = &store.Operation{
				ID: opID, IdempotencyKey: r.Header.Get("Idempotency-Key"), ActorID: &actor, Type: opType,
				ProfileID: &p.ID, CredentialID: &p.CredentialID, NodeID: &p.NodeID, Protocol: &p.Protocol,
				PayloadJSON: string(payload), State: "pending", CreatedAt: now, UpdatedAt: now,
			}
			oldRev := p.Revision
			p.Status = pendingStatus
			p.Revision++
			p.UpdatedAt = now
			if err := tx.UpdateProfile(ctx, p, oldRev); err != nil {
				if errors.Is(err, store.ErrRevisionConflict) {
					return errf(http.StatusConflict, "REVISION_CONFLICT", "Profile revision conflict")
				}
				return err
			}
			return tx.CreateOperation(ctx, op)
		})
		if err != nil {
			var ae *apiError
			if errors.As(err, &ae) {
				return 0, nil, "", ae
			}
			a.Log.Error("profile mutation failed", "error", err.Error(), "request_id", requestIDFrom(ctx))
			return 0, nil, "", errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		a.audit(ctx, r, ac, "profile."+strings.TrimSuffix(opType, "_profile"), "profile", profileID, op.ID, "success", auditMeta{"reason": req.Reason})
		return http.StatusAccepted, map[string]any{"operation_id": op.ID, "status": "pending"}, op.ID, nil
	})
}

func (a *App) handleProfileSecret(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireActive(w, r, ac) {
		return
	}
	if ok, retry := a.allowRate("secret:user:"+ac.User.ID, a.Cfg.Settings.SecretRequestsPerUserPerMin, time.Minute); !ok {
		a.writeError(w, r, rateError(retry))
		return
	}
	if ok, retry := a.allowRate("secret:ip:"+clientIP(r), a.Cfg.Settings.SecretRequestsPerUserPerMin*4, time.Minute); !ok {
		a.writeError(w, r, rateError(retry))
		return
	}
	// Тело не читается и не логируется; секрет не попадает в URL.
	ctx := r.Context()
	profileID := r.PathValue("profile_id")
	p, err := a.Store.GetProfile(ctx, profileID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			a.writeError(w, r, errNotFound("PROFILE_NOT_FOUND"))
			return
		}
		a.writeError(w, r, errf(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if p.UserID != ac.User.ID {
		a.writeError(w, r, errf(http.StatusForbidden, "FORBIDDEN", "Profile belongs to another user"))
		return
	}
	switch p.Status {
	case "provisioning", "rotation_pending", "revocation_pending":
		a.writeError(w, r, errf(http.StatusConflict, "OPERATION_PENDING", "Profile operation is in progress"))
		return
	case "revoked", "failed":
		a.writeError(w, r, errf(http.StatusConflict, "SECRET_UNAVAILABLE", "Secret is not available"))
		return
	case "unavailable":
		a.writeError(w, r, errf(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "Node is unavailable"))
		return
	}
	node, err := a.Store.GetNode(ctx, p.NodeID)
	if err != nil {
		a.writeError(w, r, errf(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "Node is unavailable"))
		return
	}
	if node.Health != "healthy" {
		a.writeError(w, r, errf(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "Node is unavailable"))
		return
	}
	ep, err := a.Endpoint(ctx, node)
	if err != nil {
		a.writeError(w, r, errf(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "Node is unavailable"))
		return
	}
	sec, gerr := a.Gate.GetSecret(ctx, ep, p.CredentialID, "")
	if gerr != nil {
		a.handleGateFailure(ctx, node, gerr, "profile.secret")
		var ae *gate.APIError
		if errors.As(gerr, &ae) {
			switch ae.StatusCode {
			case http.StatusBadRequest:
				a.writeError(w, r, errf(http.StatusConflict, "SECRET_UNAVAILABLE", "Secret format is not supported"))
			case http.StatusNotFound:
				a.writeError(w, r, errf(http.StatusServiceUnavailable, "SECRET_UNAVAILABLE", "Secret is unavailable"))
			case http.StatusConflict:
				msg := "Secret is unavailable"
				if ae.Code == "NODE_DOMAIN_UNAVAILABLE" {
					msg = ae.Message
					if msg == "" {
						msg = "Node domain is not configured for client profiles"
					}
				}
				a.writeError(w, r, errf(http.StatusConflict, "SECRET_UNAVAILABLE", msg))
			default:
				a.writeError(w, r, errf(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "Gate is unavailable"))
			}
			return
		}
		a.writeError(w, r, errf(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "Node is unavailable"))
		return
	}
	a.audit(ctx, r, ac, "profile.secret.viewed", "profile", p.ID, "", "success", auditMeta{"protocol": p.Protocol, "route": p.Route})
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	writeJSON(w, http.StatusOK, map[string]any{
		"format":       sec.Format,
		"content_type": sec.ContentType,
		"payload":      sec.Payload,
	})
}

func (a *App) handleGetOperation(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	op, err := a.Store.GetOperation(ctx, r.PathValue("operation_id"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			a.writeError(w, r, errNotFound("OPERATION_NOT_FOUND"))
			return
		}
		a.writeError(w, r, errf(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if ac.User.Role != "admin" {
		if ac.User.Status != "active" {
			a.writeError(w, r, errf(http.StatusForbidden, "APPROVAL_REQUIRED", "Account approval is required"))
			return
		}
		if op.ActorID == nil || *op.ActorID != ac.User.ID {
			a.writeError(w, r, errf(http.StatusForbidden, "FORBIDDEN", "Operation belongs to another user"))
			return
		}
	}
	writeJSON(w, http.StatusOK, operationJSON(op))
}

// handleGateFailure отражает transport-ошибку Gate в состоянии узла/аудите
// (без секретов). Смена host key немедленно помечает узел unavailable.
func (a *App) handleGateFailure(ctx context.Context, node *store.Node, err error, action string) {
	if err == nil {
		return
	}
	now := a.now()
	class := gate.ErrorCode(err)
	if gate.IsHostKeyMismatch(err) {
		_ = a.Store.UpdateNodeHealth(ctx, node.ID, "unhealthy", false, now, "host_key_mismatch")
		a.auditSystem(ctx, "node.host_key_changed", "node", node.ID, "", "failure", auditMeta{"error_class": "host_key_mismatch", "action": action})
		return
	}
	if gate.IsCircuitOpen(err) || !gate.IsRetryable(err) {
		return
	}
	_ = a.Store.UpdateNodeHealth(ctx, node.ID, "unhealthy", false, now, class)
	a.auditSystem(ctx, "node.unreachable", "node", node.ID, "", "failure", auditMeta{"error_class": class, "action": action})
}
