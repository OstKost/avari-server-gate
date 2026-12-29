package profiles

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"avari-control-plane/internal/domain/cascade"
	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/gate"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/profilename"
	"avari-control-plane/internal/protocolcatalog"
	"avari-control-plane/internal/store"
)

type CreateProfileInput struct {
	Protocol    string `json:"protocol"`
	Route       string `json:"route"`
	NodeID      string `json:"node_id"`
	Label       string `json:"label"`
	CascadeMode string `json:"cascade_mode"`
}

func (s *Service) handleCreateProfile(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireActive(w, r, ac) {
		return
	}
	var req CreateProfileInput
	body, e := httpapi.DecodeJSONBody(r, &req, false)
	if e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	if !shared.ValidProtocols[req.Protocol] || !shared.ValidRoutes[req.Route] {
		httpapi.WriteError(w, r, httpapi.BadRequest("protocol must be "+protocolcatalog.CredentialProtocolPipeList()+" and route "+protocolcatalog.RoutePipeList()))
		return
	}
	if !protocolcatalog.SupportsRoute(req.Protocol, req.Route) {
		httpapi.WriteError(w, r, httpapi.BadRequest("route is not supported for protocol"))
		return
	}
	if len(req.Label) > 64 {
		httpapi.WriteError(w, r, httpapi.BadRequest("label too long"))
		return
	}
	if _, ae := cascade.NormalizeCreateCascadeMode(req.Protocol, req.Route, req.CascadeMode); ae != nil {
		httpapi.WriteError(w, r, ae)
		return
	}
	s.RunIdempotent(w, r, ac, body, true, func() (int, any, string, *httpapi.Error) {
		ctx := r.Context()
		now := s.Now()
		var profile *store.Profile
		var op *store.Operation
		err := s.DB().WithTx(ctx, func(tx store.Store) error {
			p, o, ae := s.CreateProfileTx(ctx, tx, ac.User, req, r.Header.Get("Idempotency-Key"), now)
			if ae != nil {
				return ae
			}
			profile, op = p, o
			return nil
		})
		if err != nil {
			var ae *httpapi.Error
			if errors.As(err, &ae) {
				return 0, nil, "", ae
			}
			if errors.Is(err, store.ErrConflict) {
				return 0, nil, "", httpapi.ErrF(http.StatusConflict, "CREDENTIAL_CONFLICT", "Credential conflict")
			}
			s.Log.Error("create profile failed", "error", err.Error(), "request_id", httpapi.RequestIDFrom(ctx))
			return 0, nil, "", httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		s.Audit(ctx, r, ac, "profile.create", "profile", profile.ID, op.ID, "success", shared.AuditMeta{
			"protocol": profile.Protocol, "route": profile.Route, "node_id": profile.NodeID,
		})
		return http.StatusAccepted, map[string]any{
			"profile":      s.ProfileJSON(ctx, profile),
			"operation_id": op.ID,
		}, op.ID, nil
	})
}

// CreateProfileTx проверяет квоты/лимиты, выбирает узел и атомарно создаёт
// профиль, credential-ссылку и операцию outbox.
func (s *Service) CreateProfileTx(ctx context.Context, tx store.Store, user *store.User, req CreateProfileInput, idemKey string, now time.Time) (*store.Profile, *store.Operation, *httpapi.Error) {
	cascadeMode, modeErr := cascade.NormalizeCreateCascadeMode(req.Protocol, req.Route, req.CascadeMode)
	if modeErr != nil {
		return nil, nil, modeErr
	}
	// 1) Квоты пользователя (pending-создание резервирует слот).
	quota := s.quotaForStore(ctx, tx, user)
	if quota.Total >= quota.MaxActive {
		return nil, nil, httpapi.ErrF(http.StatusConflict, "PROFILE_QUOTA_EXCEEDED", "Active profile quota exceeded")
	}
	if quota.ByProtocol[req.Protocol] >= quota.MaxPerProtocol {
		return nil, nil, httpapi.ErrF(http.StatusConflict, "PROFILE_QUOTA_EXCEEDED", "Per-protocol profile quota exceeded")
	}
	nodes, err := tx.ListNodesWithCapabilities(ctx)
	if err != nil {
		return nil, nil, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
	}
	nodes = shared.ApplyEffectiveNodeList(ctx, tx, nodes)
	accessible, err := shared.LoadAccessibleNodeIDs(ctx, tx, user)
	if err != nil {
		return nil, nil, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
	}
	allowAdminOnly := user.Role == "admin"
	var chosen *store.NodeWithCapabilities
	var chosenCap store.NodeCapability

	capacityOK := func(nw store.NodeWithCapabilities, c store.NodeCapability) (bool, error) {
		cur, err := tx.CountNodeProfiles(ctx, nw.Node.ID, req.Protocol)
		if err != nil {
			return false, err
		}
		return cur < shared.MaxCredentialsFor(req.Protocol, c), nil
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
			return nil, nil, httpapi.ErrNotFound("NODE_NOT_FOUND")
		}
		if explicit.Node.AdminOnly && !allowAdminOnly {
			return nil, nil, httpapi.ErrF(http.StatusForbidden, "ADMIN_ONLY", "Node is available to administrators only")
		}
		if !shared.NodeVisibleToUser(user, &explicit.Node, accessible) {
			return nil, nil, httpapi.ErrF(http.StatusForbidden, "NODE_ACCESS_DENIED", "Node is not available to this user")
		}
		if !explicit.Node.Enabled {
			return nil, nil, httpapi.ErrF(http.StatusConflict, "NO_ELIGIBLE_NODE", "Node is disabled")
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
			return nil, nil, httpapi.ErrF(http.StatusConflict, "NO_ELIGIBLE_NODE", "Node does not support requested protocol and route")
		}
		if !shared.NodeHealthUsable(explicit.Node.Health) {
			return nil, nil, httpapi.ErrF(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "Node is unavailable")
		}
		ok, err := capacityOK(*explicit, chosenCap)
		if err != nil {
			return nil, nil, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		if !ok {
			return nil, nil, httpapi.ErrF(http.StatusUnprocessableEntity, "NODE_CAPACITY_EXCEEDED", "Node capacity exceeded")
		}
		if req.Route == "cascade" {
			if !s.hasHealthyExit(nodes, req.Protocol, user, accessible) {
				return nil, nil, httpapi.ErrF(http.StatusConflict, "CASCADE_UNAVAILABLE", "No healthy cascade exit available")
			}
			if req.Protocol == "awg" && cascadeMode == cascade.CascadeModeFull && !s.Cascade.NodeSupportsAWGCascadeModes(chosen.Node.ID, now) {
				return nil, nil, httpapi.ErrF(http.StatusConflict, "CASCADE_UNAVAILABLE", "AWG cascade full mode is not available on selected node")
			}
		}
	} else if req.Route == "direct" {
		var configured []store.NodeWithCapabilities
		var cfgCaps []store.NodeCapability
		for _, nw := range nodes {
			if !nw.Node.Enabled || !shared.NodeVisibleToUser(user, &nw.Node, accessible) {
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
			return nil, nil, httpapi.ErrF(http.StatusConflict, "NO_ELIGIBLE_NODE", "No eligible node for requested protocol")
		}
		var healthy []int
		for i := range configured {
			if shared.NodeHealthUsable(configured[i].Node.Health) {
				healthy = append(healthy, i)
			}
		}
		if len(healthy) == 0 {
			return nil, nil, httpapi.ErrF(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "No healthy node available")
		}
		bestIdx := -1
		bestCur := int(^uint(0) >> 1)
		capacityFull := true
		for _, i := range healthy {
			ok, err := capacityOK(configured[i], cfgCaps[i])
			if err != nil {
				return nil, nil, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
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
				return nil, nil, httpapi.ErrF(http.StatusUnprocessableEntity, "NODE_CAPACITY_EXCEEDED", "Node capacity exceeded")
			}
			return nil, nil, httpapi.ErrF(http.StatusConflict, "NO_ELIGIBLE_NODE", "No eligible node")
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
			if !nw.Node.Enabled || !shared.NodeVisibleToUser(user, &nw.Node, accessible) {
				continue
			}
			for _, c := range nw.Capabilities {
				if c.Protocol == req.Protocol && c.CascadeEntry {
					entryConfigured = true
					if shared.NodeHealthUsable(nw.Node.Health) {
						if req.Protocol == "awg" && cascadeMode == cascade.CascadeModeFull && !s.Cascade.NodeSupportsAWGCascadeModes(nw.Node.ID, now) {
							break
						}
						entries = append(entries, pair{nw, c})
					}
					break
				}
			}
		}
		if !entryConfigured || len(entries) == 0 || !s.hasHealthyExit(nodes, req.Protocol, user, accessible) {
			return nil, nil, httpapi.ErrF(http.StatusConflict, "CASCADE_UNAVAILABLE", "Cascade is unavailable: no healthy entry or exit")
		}
		best := -1
		bestCur := int(^uint(0) >> 1)
		for i := range entries {
			ok, err := capacityOK(entries[i].nw, entries[i].cap)
			if err != nil {
				return nil, nil, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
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
			return nil, nil, httpapi.ErrF(http.StatusUnprocessableEntity, "NODE_CAPACITY_EXCEEDED", "Node capacity exceeded")
		}
		nw := entries[best].nw
		chosen = &nw
		chosenCap = entries[best].cap
	}
	_ = chosenCap

	profileID := shared.NewID()
	credID := shared.NewID()
	opID := shared.NewID()
	var labelPtr *string
	if req.Label != "" {
		labelPtr = &req.Label
	}
	existingNames, err := tx.ListProfileTechnicalNames(ctx, user.ID)
	if err != nil {
		return nil, nil, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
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
		Route: req.Route, SpecJSON: cascade.CreateCredentialSpecJSON(req.Protocol, req.Route, cascadeMode), GateRevision: 0, State: "pending", CreatedAt: now, UpdatedAt: now,
	}
	payloadMap := map[string]any{
		"protocol": req.Protocol, "route": req.Route, "label": req.Label,
		"node_id": chosen.Node.ID, "node_slug": chosen.Node.Slug,
	}
	if cascadeMode != "" {
		payloadMap["cascade_mode"] = cascadeMode
	}
	payload, _ := json.Marshal(payloadMap)
	actor := user.ID
	op := &store.Operation{
		ID: opID, IdempotencyKey: idemKey, ActorID: &actor, Type: "create_profile",
		ProfileID: &profileID, CredentialID: &credID, NodeID: &chosen.Node.ID, Protocol: &req.Protocol,
		PayloadJSON: string(payload), State: "pending", CreatedAt: now, UpdatedAt: now,
	}
	if err := tx.CreateProfileBundle(ctx, profile, cred, op); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, nil, httpapi.ErrF(http.StatusConflict, "CREDENTIAL_CONFLICT", "Credential conflict")
		}
		return nil, nil, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
	}
	return profile, op, nil
}

type quotaInfo struct {
	Total          int
	ByProtocol     map[string]int
	MaxActive      int
	MaxPerProtocol int
}

func (s *Service) quotaForStore(ctx context.Context, st store.Store, u *store.User) quotaInfo {
	maxActive := s.Cfg.Settings.MaxActiveProfiles
	maxPerProto := s.Cfg.Settings.MaxPerProtocol
	if u.Role == "admin" {
		maxActive = s.Cfg.Settings.AdminMaxActiveProfiles
		maxPerProto = s.Cfg.Settings.AdminMaxPerProtocol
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

func (s *Service) hasHealthyExit(nodes []store.NodeWithCapabilities, protocol string, user *store.User, accessible map[string]struct{}) bool {
	for _, nw := range nodes {
		if !nw.Node.Enabled || !shared.NodeHealthUsable(nw.Node.Health) || !shared.NodeVisibleToUser(user, &nw.Node, accessible) {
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

func (s *Service) handleListProfiles(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireActive(w, r, ac) {
		return
	}
	q := r.URL.Query()
	f := store.ProfileFilter{UserID: ac.User.ID, Protocol: q.Get("protocol"), Route: q.Get("route"), Status: q.Get("status"), Cursor: q.Get("cursor"), Limit: shared.ParseLimit(q.Get("limit"), 20)}
	if f.Protocol != "" && !shared.ValidProtocols[f.Protocol] || f.Route != "" && !shared.ValidRoutes[f.Route] ||
		f.Protocol != "" && f.Route != "" && !protocolcatalog.SupportsRoute(f.Protocol, f.Route) ||
		f.Status != "" && !shared.ValidProfileStatuses[f.Status] {
		httpapi.WriteError(w, r, httpapi.BadRequest("invalid filter"))
		return
	}
	items, next, err := s.DB().ListProfiles(r.Context(), f)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	out := make([]map[string]any, 0, len(items))
	for i := range items {
		out = append(out, s.ProfileJSON(r.Context(), &items[i]))
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"items": out, "next_cursor": shared.NilIfEmpty(next)})
}

func (s *Service) handleAdminListProfiles(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireAdmin(w, r, ac) {
		return
	}
	q := r.URL.Query()
	f := store.ProfileFilter{UserID: q.Get("user_id"), Protocol: q.Get("protocol"), Status: q.Get("status"), Cursor: q.Get("cursor"), Limit: shared.ParseLimit(q.Get("limit"), 20)}
	if f.Protocol != "" && !shared.ValidProtocols[f.Protocol] || f.Status != "" && !shared.ValidProfileStatuses[f.Status] {
		httpapi.WriteError(w, r, httpapi.BadRequest("invalid filter"))
		return
	}
	items, next, err := s.DB().ListProfiles(r.Context(), f)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	out := make([]map[string]any, 0, len(items))
	for i := range items {
		out = append(out, s.ProfileJSON(r.Context(), &items[i]))
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"items": out, "next_cursor": shared.NilIfEmpty(next)})
}

func (s *Service) handleGetProfile(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireActive(w, r, ac) {
		return
	}
	p, err := s.DB().GetProfile(r.Context(), r.PathValue("profile_id"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			httpapi.WriteError(w, r, httpapi.ErrNotFound("PROFILE_NOT_FOUND"))
			return
		}
		httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if p.UserID != ac.User.ID {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "FORBIDDEN", "Profile belongs to another user"))
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, s.ProfileJSON(r.Context(), p))
}

func (s *Service) handleRotateProfile(w http.ResponseWriter, r *http.Request) {
	s.profileMutation(w, r, "rotate_profile", "rotation_pending")
}

func (s *Service) handleRevokeProfile(w http.ResponseWriter, r *http.Request) {
	s.profileMutation(w, r, "revoke_profile", "revocation_pending")
}

func (s *Service) profileMutation(w http.ResponseWriter, r *http.Request, opType, pendingStatus string) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireActive(w, r, ac) {
		return
	}
	if !s.Guard.RequireFreshStepUp(w, r, ac) {
		return
	}
	var req struct {
		ExpectedRevision int64  `json:"expected_revision"`
		Reason           string `json:"reason"`
		CascadeMode      string `json:"cascade_mode"`
	}
	body, e := httpapi.DecodeJSONBody(r, &req, false)
	if e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	if req.ExpectedRevision < 1 {
		httpapi.WriteError(w, r, httpapi.BadRequest("expected_revision is required"))
		return
	}
	if len(req.Reason) > 500 {
		httpapi.WriteError(w, r, httpapi.BadRequest("reason too long"))
		return
	}
	if req.CascadeMode != "" {
		if opType != "rotate_profile" {
			httpapi.WriteError(w, r, httpapi.BadRequest("cascade_mode is only supported for profile rotation"))
			return
		}
		if !cascade.ValidCascadeMode(req.CascadeMode) {
			httpapi.WriteError(w, r, httpapi.BadRequest("cascade_mode must be split|full"))
			return
		}
	}
	profileID := r.PathValue("profile_id")
	s.RunIdempotent(w, r, ac, body, true, func() (int, any, string, *httpapi.Error) {
		ctx := r.Context()
		now := s.Now()
		var op *store.Operation
		err := s.DB().WithTx(ctx, func(tx store.Store) error {
			_, o, ae := s.ProfileMutationTx(ctx, tx, ac.User, profileID, opType, pendingStatus, req.Reason, r.Header.Get("Idempotency-Key"), req.CascadeMode, req.ExpectedRevision, now)
			if ae != nil {
				return ae
			}
			op = o
			return nil
		})
		if err != nil {
			var ae *httpapi.Error
			if errors.As(err, &ae) {
				return 0, nil, "", ae
			}
			s.Log.Error("profile mutation failed", "error", err.Error(), "request_id", httpapi.RequestIDFrom(ctx))
			return 0, nil, "", httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		meta := shared.AuditMeta{"reason": req.Reason}
		if req.CascadeMode != "" {
			meta["cascade_mode"] = req.CascadeMode
		}
		s.Audit(ctx, r, ac, "profile."+strings.TrimSuffix(opType, "_profile"), "profile", profileID, op.ID, "success", meta)
		return http.StatusAccepted, map[string]any{"operation_id": op.ID, "status": "pending"}, op.ID, nil
	})
}

func (s *Service) handleProfileSecret(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireActive(w, r, ac) {
		return
	}
	if ok, retry := s.AllowRate("secret:user:"+ac.User.ID, s.Cfg.Settings.SecretRequestsPerUserPerMin, time.Minute); !ok {
		httpapi.WriteError(w, r, httpapi.RateError(retry))
		return
	}
	if ok, retry := s.AllowRate("secret:ip:"+httpapi.ClientIP(r), s.Cfg.Settings.SecretRequestsPerUserPerMin*4, time.Minute); !ok {
		httpapi.WriteError(w, r, httpapi.RateError(retry))
		return
	}
	// Тело не читается и не логируется; секрет не попадает в URL.
	ctx := r.Context()
	profileID := r.PathValue("profile_id")
	p, err := s.DB().GetProfile(ctx, profileID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			httpapi.WriteError(w, r, httpapi.ErrNotFound("PROFILE_NOT_FOUND"))
			return
		}
		httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if p.UserID != ac.User.ID {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "FORBIDDEN", "Profile belongs to another user"))
		return
	}
	switch p.Status {
	case "provisioning", "rotation_pending", "revocation_pending":
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusConflict, "OPERATION_PENDING", "Profile operation is in progress"))
		return
	case "revoked", "failed":
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusConflict, "SECRET_UNAVAILABLE", "Secret is not available"))
		return
	case "unavailable":
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "Node is unavailable"))
		return
	}
	node, err := s.DB().GetNode(ctx, p.NodeID)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "Node is unavailable"))
		return
	}
	if node.Health != "healthy" {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "Node is unavailable"))
		return
	}
	ep, err := s.Endpoint(ctx, node)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "Node is unavailable"))
		return
	}
	sec, gerr := s.Gate.GetSecret(ctx, ep, p.CredentialID, "")
	if gerr != nil {
		s.HandleGateFailure(ctx, node, gerr, "profile.secret")
		var ae *gate.APIError
		if errors.As(gerr, &ae) {
			switch ae.StatusCode {
			case http.StatusBadRequest:
				httpapi.WriteError(w, r, httpapi.ErrF(http.StatusConflict, "SECRET_UNAVAILABLE", "Secret format is not supported"))
			case http.StatusNotFound:
				httpapi.WriteError(w, r, httpapi.ErrF(http.StatusServiceUnavailable, "SECRET_UNAVAILABLE", "Secret is unavailable"))
			case http.StatusConflict:
				msg := "Secret is unavailable"
				if ae.Code == "NODE_DOMAIN_UNAVAILABLE" {
					msg = ae.Message
					if msg == "" {
						msg = "Node domain is not configured for client profiles"
					}
				}
				httpapi.WriteError(w, r, httpapi.ErrF(http.StatusConflict, "SECRET_UNAVAILABLE", msg))
			default:
				httpapi.WriteError(w, r, httpapi.ErrF(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "Gate is unavailable"))
			}
			return
		}
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "Node is unavailable"))
		return
	}
	s.Audit(ctx, r, ac, "profile.secret.viewed", "profile", p.ID, "", "success", shared.AuditMeta{"protocol": p.Protocol, "route": p.Route})
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{
		"format":       sec.Format,
		"content_type": sec.ContentType,
		"payload":      sec.Payload,
	})
}

func (s *Service) handleGetOperation(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	op, err := s.DB().GetOperation(ctx, r.PathValue("operation_id"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			httpapi.WriteError(w, r, httpapi.ErrNotFound("OPERATION_NOT_FOUND"))
			return
		}
		httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	if ac.User.Role != "admin" {
		if ac.User.Status != "active" {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "APPROVAL_REQUIRED", "Account approval is required"))
			return
		}
		if op.ActorID == nil || *op.ActorID != ac.User.ID {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusForbidden, "FORBIDDEN", "Operation belongs to another user"))
			return
		}
	}
	httpapi.WriteJSON(w, http.StatusOK, shared.OperationJSON(op))
}

// HandleGateFailure отражает transport-ошибку Gate в состоянии узла/аудите
// (без секретов). Смена host key немедленно помечает узел unavailable;
// одиночные retryable-сбои дебаунсятся тем же счётчиком, что и health-poll,
// чтобы reconcile/outbox запрос не переводил healthy-узел в unhealthy.
func (s *Service) HandleGateFailure(ctx context.Context, node *store.Node, err error, action string) {
	if err == nil {
		return
	}
	now := s.Now()
	class := gate.ErrorCode(err)
	if gate.IsHostKeyMismatch(err) {
		_ = s.DB().UpdateNodeHealth(ctx, node.ID, "unhealthy", false, now, "host_key_mismatch")
		s.AuditSystem(ctx, "node.host_key_changed", "node", node.ID, "", "failure", shared.AuditMeta{"error_class": "host_key_mismatch", "action": action})
		return
	}
	if gate.IsCircuitOpen(err) || !gate.IsRetryable(err) {
		return
	}
	// ApplyNodeHealthFailure сам аудитит node.unreachable только по фактическому
	// переходу в unhealthy.
	if s.ApplyNodeHealthFailure(ctx, *node, class, now, false, true, action) && s.Cascade != nil {
		if clearer, ok := s.Cascade.(interface{ ClearGateCapabilities(string) }); ok {
			clearer.ClearGateCapabilities(node.ID)
		}
	}
}
