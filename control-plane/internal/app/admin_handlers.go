package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"avari-control-plane/internal/store"
)

func (a *App) handleAdminListRegistrations(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireAdmin(w, r, ac) {
		return
	}
	q := r.URL.Query()
	status := q.Get("status")
	if status != "" && status != "pending" && status != "approved" && status != "rejected" {
		a.writeError(w, r, badRequest("invalid status"))
		return
	}
	items, next, err := a.Store.ListRegistrations(r.Context(), status, q.Get("q"), q.Get("cursor"), parseLimit(q.Get("limit"), 20))
	if err != nil {
		a.writeError(w, r, errf(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	out := make([]map[string]any, 0, len(items))
	for i := range items {
		item := registrationJSON(&items[i])
		item["bootstrap"] = a.bootstrapJSON(r.Context(), &items[i])
		out = append(out, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "next_cursor": nilIfEmpty(next)})
}

func (a *App) handleAdminApproveRegistration(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireAdmin(w, r, ac) {
		return
	}
	var req struct {
		Confirm bool   `json:"confirm"`
		Note    string `json:"note"`
	}
	body, e := decodeJSONBody(r, &req, false)
	if e != nil {
		a.writeError(w, r, e)
		return
	}
	if len(req.Note) > 500 {
		a.writeError(w, r, badRequest("note too long"))
		return
	}
	if !a.requireStepUp(w, r, ac, req.Confirm) {
		return
	}
	regID := r.PathValue("registration_id")
	a.runIdempotent(w, r, ac, body, true, func() (int, any, string, *apiError) {
		status, resp, opID, ae := a.approveRegistration(r.Context(), r, ac, regID, req.Note)
		return status, resp, opID, ae
	})
}

// approveRegistration одобряет заявку и запускает bootstrap AWG Direct.
// Используется веб-админкой (после step-up) и bot API (после allowlist-
// проверки Telegram ID); audit и решение фиксируют переданного администратора.
func (a *App) approveRegistration(ctx context.Context, r *http.Request, ac *authContext, regID, note string) (int, map[string]any, string, *apiError) {
	now := a.now()
	var opID string
	err := a.Store.WithTx(ctx, func(tx store.Store) error {
		reg, err := tx.GetRegistration(ctx, regID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return errNotFound("REGISTRATION_NOT_FOUND")
			}
			return err
		}
		if reg.Status != "pending" {
			return errf(http.StatusConflict, "REGISTRATION_ALREADY_DECIDED", "Registration is already decided")
		}
		user, err := tx.GetUserByID(ctx, reg.UserID)
		if err != nil {
			return err
		}
		if _, err := tx.DecideRegistration(ctx, regID, true, note, ac.User.ID, now); err != nil {
			if errors.Is(err, store.ErrConflict) {
				return errf(http.StatusConflict, "REGISTRATION_ALREADY_DECIDED", "Registration is already decided")
			}
			return err
		}
		oldRev := user.Revision
		user.Status = "active"
		user.Revision++
		user.UpdatedAt = now
		if err := tx.UpdateUser(ctx, user, oldRev); err != nil {
			return err
		}
		// Bootstrap AWG Direct: при отсутствии узла заявка всё равно одобрена,
		// bootstrap.status=awaiting_node без частичных записей.
		node, ae := a.selectBootstrapNode(ctx, tx, user, "awg")
		if ae != nil {
			return tx.UpdateRegistrationBootstrap(ctx, regID, "awaiting_node", "", "", ae.Code, now)
		}
		profile, op, ae := a.createProfileTx(ctx, tx, user, createProfileInput{
			Protocol: "awg", Route: "direct", NodeID: node.Node.ID,
		}, "", now)
		if ae != nil {
			// нет ёмкости/квоты — bootstrap ожидает узел, без частичных записей
			return tx.UpdateRegistrationBootstrap(ctx, regID, "awaiting_node", "", "", ae.Code, now)
		}
		opID = op.ID
		if err := tx.UpdateRegistrationBootstrap(ctx, regID, "provisioning", profile.ID, op.ID, "", now); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		var ae *apiError
		if errors.As(err, &ae) {
			return 0, nil, "", ae
		}
		a.Log.Error("approve registration failed", "error", err.Error(), "request_id", requestIDFrom(ctx))
		return 0, nil, "", errf(500, "INTERNAL_ERROR", "Internal error")
	}
	reg, _ := a.Store.GetRegistration(ctx, regID)
	boot := a.bootstrapJSON(ctx, reg)
	if reg.BootstrapOperationID != nil {
		opID = *reg.BootstrapOperationID
	}
	var outOp any
	if opID != "" {
		outOp = opID
	}
	a.audit(ctx, r, ac, "registration.approve", "registration", regID, opID, "success", auditMeta{
		"user_id": reg.UserID, "bootstrap_status": boot["status"], "reason": boot["reason"],
	})
	return http.StatusAccepted, map[string]any{
		"registration": registrationJSON(reg),
		"bootstrap":    boot,
		"operation_id": outOp,
	}, opID, nil
}

func (a *App) handleAdminBootstrapRegistration(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireAdmin(w, r, ac) {
		return
	}
	var req struct {
		Confirm bool   `json:"confirm"`
		Reason  string `json:"reason"`
	}
	body, e := decodeJSONBody(r, &req, false)
	if e != nil {
		a.writeError(w, r, e)
		return
	}
	if len(req.Reason) > 500 {
		a.writeError(w, r, badRequest("reason too long"))
		return
	}
	if !a.requireStepUp(w, r, ac, req.Confirm) {
		return
	}
	regID := r.PathValue("registration_id")
	a.runIdempotent(w, r, ac, body, true, func() (int, any, string, *apiError) {
		ctx := r.Context()
		now := a.now()
		var existing bool
		var opID string
		err := a.Store.WithTx(ctx, func(tx store.Store) error {
			reg, err := tx.GetRegistration(ctx, regID)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return errNotFound("REGISTRATION_NOT_FOUND")
				}
				return err
			}
			if reg.Status != "approved" {
				return errf(http.StatusConflict, "REGISTRATION_NOT_APPROVED", "Registration is not approved")
			}
			if reg.BootstrapProfileID != nil {
				existing = true
				if reg.BootstrapOperationID != nil {
					opID = *reg.BootstrapOperationID
				}
				return nil
			}
			user, err := tx.GetUserByID(ctx, reg.UserID)
			if err != nil {
				return err
			}
			node, ae := a.selectBootstrapNode(ctx, tx, user, "awg")
			if ae != nil {
				return ae
			}
			profile, op, ae := a.createProfileTx(ctx, tx, user, createProfileInput{
				Protocol: "awg", Route: "direct", NodeID: node.Node.ID,
			}, "", now)
			if ae != nil {
				return ae
			}
			opID = op.ID
			return tx.UpdateRegistrationBootstrap(ctx, regID, "provisioning", profile.ID, op.ID, "", now)
		})
		if err != nil {
			var ae *apiError
			if errors.As(err, &ae) {
				return 0, nil, "", ae
			}
			a.Log.Error("bootstrap registration failed", "error", err.Error(), "request_id", requestIDFrom(ctx))
			return 0, nil, "", errf(500, "INTERNAL_ERROR", "Internal error")
		}
		reg, _ := a.Store.GetRegistration(ctx, regID)
		if reg.BootstrapOperationID != nil {
			opID = *reg.BootstrapOperationID
		}
		var outOp any
		if opID != "" {
			outOp = opID
		}
		status := http.StatusAccepted
		if existing {
			status = http.StatusOK
		} else {
			a.audit(ctx, r, ac, "registration.bootstrap", "registration", regID, opID, "success", auditMeta{"user_id": reg.UserID, "reason": req.Reason})
		}
		return status, map[string]any{
			"registration": registrationJSON(reg),
			"bootstrap":    a.bootstrapJSON(ctx, reg),
			"operation_id": outOp,
		}, opID, nil
	})
}

func (a *App) handleAdminRejectRegistration(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireAdmin(w, r, ac) {
		return
	}
	var req struct {
		Confirm bool   `json:"confirm"`
		Reason  string `json:"reason"`
	}
	body, e := decodeJSONBody(r, &req, false)
	if e != nil {
		a.writeError(w, r, e)
		return
	}
	if !req.Confirm || strings.TrimSpace(req.Reason) == "" || len(req.Reason) > 500 {
		a.writeError(w, r, badRequest("confirm=true and non-empty reason (<=500) are required"))
		return
	}
	if !a.requireStepUp(w, r, ac, req.Confirm) {
		return
	}
	regID := r.PathValue("registration_id")
	a.runIdempotent(w, r, ac, body, true, func() (int, any, string, *apiError) {
		status, resp, opID, ae := a.rejectRegistration(r.Context(), r, ac, regID, req.Reason)
		return status, resp, opID, ae
	})
}

// rejectRegistration отклоняет pending-заявку и переводит пользователя в
// rejected. Используется веб-админкой и bot API.
func (a *App) rejectRegistration(ctx context.Context, r *http.Request, ac *authContext, regID, reason string) (int, map[string]any, string, *apiError) {
	now := a.now()
	var reg *store.Registration
	err := a.Store.WithTx(ctx, func(tx store.Store) error {
		existing, err := tx.GetRegistration(ctx, regID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return errNotFound("REGISTRATION_NOT_FOUND")
			}
			return err
		}
		if existing.Status != "pending" {
			return errf(http.StatusConflict, "REGISTRATION_ALREADY_DECIDED", "Registration is already decided")
		}
		reg, err = tx.DecideRegistration(ctx, regID, false, reason, ac.User.ID, now)
		if err != nil {
			if errors.Is(err, store.ErrConflict) {
				return errf(http.StatusConflict, "REGISTRATION_ALREADY_DECIDED", "Registration is already decided")
			}
			return err
		}
		user, err := tx.GetUserByID(ctx, existing.UserID)
		if err == nil {
			oldRev := user.Revision
			user.Status = "rejected"
			user.Revision++
			user.UpdatedAt = now
			if err := tx.UpdateUser(ctx, user, oldRev); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		var ae *apiError
		if errors.As(err, &ae) {
			return 0, nil, "", ae
		}
		return 0, nil, "", errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
	}
	a.audit(ctx, r, ac, "registration.reject", "registration", regID, "", "success", auditMeta{"user_id": reg.UserID, "reason": reason})
	return http.StatusOK, registrationJSON(reg), "", nil
}

// selectBootstrapNode выбирает здоровый direct-узел с AWG по политике размещения.
// Mithlond (admin_only) исключён для обычного пользователя и не fallback.
func (a *App) selectBootstrapNode(ctx context.Context, tx store.Store, user *store.User, protocol string) (*store.NodeWithCapabilities, *apiError) {
	nodes, err := tx.ListNodesWithCapabilities(ctx)
	if err != nil {
		return nil, errf(500, "INTERNAL_ERROR", "Internal error")
	}
	nodes = applyEffectiveNodeList(ctx, tx, nodes)
	allowAdmin := user.Role == "admin"
	type cand struct {
		nw  store.NodeWithCapabilities
		cap store.NodeCapability
	}
	var configured, healthy []cand
	for _, nw := range nodes {
		if !nw.Node.Enabled || (nw.Node.AdminOnly && !allowAdmin) {
			continue
		}
		for _, c := range nw.Capabilities {
			if c.Protocol == protocol && c.Direct {
				configured = append(configured, cand{nw, c})
				if nodeHealthUsable(nw.Node.Health) {
					healthy = append(healthy, cand{nw, c})
				}
				break
			}
		}
	}
	if len(configured) == 0 {
		return nil, errf(http.StatusConflict, "NO_ELIGIBLE_NODE", "No eligible bootstrap node")
	}
	if len(healthy) == 0 {
		return nil, errf(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "No healthy bootstrap node")
	}
	var best *cand
	bestCur := int(^uint(0) >> 1)
	anyCap := false
	for i := range healthy {
		cur, _ := tx.CountNodeProfiles(ctx, healthy[i].nw.Node.ID, protocol)
		if cur >= maxCredentialsFor(protocol, healthy[i].cap) {
			continue
		}
		anyCap = true
		if cur < bestCur || (cur == bestCur && (best == nil || healthy[i].nw.Node.Slug < best.nw.Node.Slug)) {
			bestCur = cur
			c := healthy[i]
			best = &c
		}
	}
	if best == nil || !anyCap {
		return nil, errf(http.StatusUnprocessableEntity, "NODE_CAPACITY_EXCEEDED", "Bootstrap node capacity exceeded")
	}
	return &best.nw, nil
}

// --- Admin users ---

func (a *App) handleAdminListUsers(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireAdmin(w, r, ac) {
		return
	}
	q := r.URL.Query()
	role, status := q.Get("role"), q.Get("status")
	if role != "" && role != "user" && role != "admin" || status != "" && !validUserStatus(status) {
		a.writeError(w, r, badRequest("invalid filter"))
		return
	}
	items, next, err := a.Store.ListUsers(r.Context(), store.UserFilter{Role: role, Status: status, Query: q.Get("q"), Cursor: q.Get("cursor"), Limit: parseLimit(q.Get("limit"), 20)})
	if err != nil {
		a.writeError(w, r, errf(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	out := make([]map[string]any, 0, len(items))
	for i := range items {
		out = append(out, a.adminUserJSON(r.Context(), &items[i]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "next_cursor": nilIfEmpty(next)})
}

func validUserStatus(s string) bool {
	switch s {
	case "pending_approval", "active", "rejected", "suspended":
		return true
	}
	return false
}

func (a *App) handleAdminGetUser(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireAdmin(w, r, ac) {
		return
	}
	u, err := a.Store.GetUserByID(r.Context(), r.PathValue("user_id"))
	if err != nil {
		a.writeError(w, r, errNotFound("USER_NOT_FOUND"))
		return
	}
	writeJSON(w, http.StatusOK, a.adminUserJSON(r.Context(), u))
}

func (a *App) handleAdminUpdateUser(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireAdmin(w, r, ac) {
		return
	}
	var req struct {
		Confirm          bool    `json:"confirm"`
		ExpectedRevision int64   `json:"expected_revision"`
		Role             *string `json:"role"`
		BillingRole      *string `json:"billing_role"`
		Status           *string `json:"status"`
		QuotaOverride    *struct {
			MaxActiveProfiles *int `json:"max_active_profiles"`
			MaxPerProtocol    *int `json:"max_per_protocol"`
		} `json:"quota_override"`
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
	if req.Role != nil && *req.Role != "user" && *req.Role != "admin" {
		a.writeError(w, r, badRequest("invalid role"))
		return
	}
	if req.Status != nil && !validUserStatus(*req.Status) {
		a.writeError(w, r, badRequest("invalid status"))
		return
	}
	if req.BillingRole != nil && !validBillingRole(*req.BillingRole) {
		a.writeError(w, r, badRequest("invalid billing_role"))
		return
	}
	if req.QuotaOverride != nil {
		if req.QuotaOverride.MaxActiveProfiles != nil && (*req.QuotaOverride.MaxActiveProfiles < 1 || *req.QuotaOverride.MaxActiveProfiles > 100) {
			a.writeError(w, r, badRequest("invalid quota_override.max_active_profiles"))
			return
		}
		if req.QuotaOverride.MaxPerProtocol != nil && (*req.QuotaOverride.MaxPerProtocol < 1 || *req.QuotaOverride.MaxPerProtocol > 100) {
			a.writeError(w, r, badRequest("invalid quota_override.max_per_protocol"))
			return
		}
	}
	if !a.requireStepUp(w, r, ac, req.Confirm) {
		return
	}
	userID := r.PathValue("user_id")
	a.runIdempotent(w, r, ac, body, true, func() (int, any, string, *apiError) {
		ctx := r.Context()
		now := a.now()
		err := a.Store.WithTx(ctx, func(tx store.Store) error {
			u, err := tx.GetUserByID(ctx, userID)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return errNotFound("USER_NOT_FOUND")
				}
				return err
			}
			if u.Revision != req.ExpectedRevision {
				return errf(http.StatusConflict, "REVISION_CONFLICT", "User revision conflict")
			}
			oldRev := u.Revision
			if req.Role != nil {
				u.Role = *req.Role
			}
			if req.BillingRole != nil {
				u.BillingRole = *req.BillingRole
			}
			if req.Status != nil {
				u.Status = *req.Status
			}
			if req.QuotaOverride != nil {
				m := map[string]any{}
				if req.QuotaOverride.MaxActiveProfiles != nil {
					m["max_active_profiles"] = *req.QuotaOverride.MaxActiveProfiles
				}
				if req.QuotaOverride.MaxPerProtocol != nil {
					m["max_per_protocol"] = *req.QuotaOverride.MaxPerProtocol
				}
				b, _ := json.Marshal(m)
				u.QuotaOverrideJSON = string(b)
			}
			u.Revision++
			u.UpdatedAt = now
			if err := tx.UpdateUser(ctx, u, oldRev); err != nil {
				if errors.Is(err, store.ErrConflict) {
					return errf(http.StatusConflict, "USERNAME_TAKEN", "Username is taken")
				}
				if errors.Is(err, store.ErrRevisionConflict) {
					return errf(http.StatusConflict, "REVISION_CONFLICT", "User revision conflict")
				}
				return err
			}
			if u.Status == "suspended" || u.Status == "rejected" {
				_, _ = tx.RevokeAllUserSessions(ctx, u.ID, now)
			}
			return nil
		})
		if err != nil {
			var ae *apiError
			if errors.As(err, &ae) {
				return 0, nil, "", ae
			}
			return 0, nil, "", errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		u, _ := a.Store.GetUserByID(ctx, userID)
		a.audit(ctx, r, ac, "admin.user.updated", "user", userID, "", "success", auditMeta{
			"role": u.Role, "billing_role": u.BillingRole, "status": u.Status,
		})
		return http.StatusOK, a.adminUserJSON(ctx, u), "", nil
	})
}

func (a *App) handleAdminIssueRecoveryCode(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireAdmin(w, r, ac) {
		return
	}
	var req struct {
		Confirm bool   `json:"confirm"`
		Reason  string `json:"reason"`
	}
	if _, e := decodeJSONBody(r, &req, false); e != nil {
		a.writeError(w, r, e)
		return
	}
	if len(req.Reason) > 500 {
		a.writeError(w, r, badRequest("reason too long"))
		return
	}
	if !a.requireStepUp(w, r, ac, req.Confirm) {
		return
	}
	if e := a.requireIdempotencyKeyHeader(w, r, true); e != nil {
		a.writeError(w, r, e)
		return
	}
	userID := r.PathValue("user_id")
	ctx := r.Context()
	now := a.now()
	user, err := a.Store.GetUserByID(ctx, userID)
	if err != nil {
		a.writeError(w, r, errNotFound("USER_NOT_FOUND"))
		return
	}
	code, expiresAt, err := a.issuePasswordResetCode(ctx, user, now)
	if err != nil {
		a.writeError(w, r, errf(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	_ = a.Store.ResolvePendingRecoveryRequests(ctx, user.ID, now)
	a.enqueueAdminNotification(ctx, adminNotificationInput{
		Kind:   adminNotifPasswordResetOTP,
		UserID: user.ID,
		Login:  user.Login,
		Payload: map[string]any{
			"user_id": user.ID,
		},
		Code: code,
		TTL:  expiresAt.Sub(now),
	})
	a.audit(ctx, r, ac, "admin.user.recovery_code_issued", "user", userID, "", "success", auditMeta{"reason": req.Reason})
	setNoStore(w)
	writeJSON(w, http.StatusCreated, map[string]any{"user_id": user.ID, "code": code, "expires_at": fmtTS(expiresAt)})
}

func (a *App) handleAdminRevokeUserSessions(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireAdmin(w, r, ac) {
		return
	}
	var req struct {
		Confirm bool   `json:"confirm"`
		Reason  string `json:"reason"`
	}
	body, e := decodeJSONBody(r, &req, false)
	if e != nil {
		a.writeError(w, r, e)
		return
	}
	if !a.requireStepUp(w, r, ac, req.Confirm) {
		return
	}
	userID := r.PathValue("user_id")
	a.runIdempotent(w, r, ac, body, true, func() (int, any, string, *apiError) {
		ctx := r.Context()
		now := a.now()
		if _, err := a.Store.GetUserByID(ctx, userID); err != nil {
			return 0, nil, "", errNotFound("USER_NOT_FOUND")
		}
		revoked, err := a.Store.RevokeAllUserSessions(ctx, userID, now)
		if err != nil {
			return 0, nil, "", errf(500, "INTERNAL_ERROR", "Internal error")
		}
		a.audit(ctx, r, ac, "admin.user.sessions_revoked", "user", userID, "", "success", auditMeta{"revoked_sessions": revoked, "reason": req.Reason})
		return http.StatusOK, map[string]any{"revoked_sessions": revoked}, "", nil
	})
}

// --- Admin nodes ---

func (a *App) handleAdminListNodes(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireAdmin(w, r, ac) {
		return
	}
	nodes, err := a.Store.ListNodesWithCapabilities(r.Context())
	if err != nil {
		a.writeError(w, r, errf(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	needle := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	items := make([]map[string]any, 0, len(nodes))
	for _, nw := range nodes {
		if needle != "" {
			haystack := strings.ToLower(strings.Join([]string{
				nw.Node.ID, nw.Node.Slug, nw.Node.DisplayName, nw.Node.Country, nw.Node.IP, nw.Node.GateExitID,
			}, " "))
			if !strings.Contains(haystack, needle) {
				continue
			}
		}
		items = append(items, a.nodeJSON(r.Context(), nw))
	}
	setNoStore(w)
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "next_cursor": nil})
}

func (a *App) handleAdminGetNode(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireAdmin(w, r, ac) {
		return
	}
	nw, err := a.Store.GetNodeWithCapabilities(r.Context(), r.PathValue("node_id"))
	if err != nil {
		a.writeError(w, r, errNotFound("NODE_NOT_FOUND"))
		return
	}
	setNoStore(w)
	writeJSON(w, http.StatusOK, a.nodeJSON(r.Context(), *nw))
}

var gateExitIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

func (a *App) handleAdminUpdateNode(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireAdmin(w, r, ac) {
		return
	}
	var req struct {
		Confirm          bool            `json:"confirm"`
		ExpectedRevision int64           `json:"expected_revision"`
		DisplayName      *string         `json:"display_name"`
		Country          *string         `json:"country"`
		GateExitID       *string         `json:"gate_exit_id"`
		Enabled          *bool           `json:"enabled"`
		AdminOnly        *bool           `json:"admin_only"`
		BillingExclusive *bool           `json:"billing_exclusive"`
		MonthlyCostLMT   *int64          `json:"monthly_cost_lmt"`
		ProbeTCPPorts    json.RawMessage `json:"probe_tcp_ports"`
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
	if req.DisplayName != nil && (len(*req.DisplayName) < 1 || len(*req.DisplayName) > 64) {
		a.writeError(w, r, badRequest("display_name must be 1..64 characters"))
		return
	}
	if req.Country != nil && len(*req.Country) != 2 {
		a.writeError(w, r, badRequest("country must be 2 characters"))
		return
	}
	var gateExitID *string
	if req.GateExitID != nil {
		v := strings.TrimSpace(*req.GateExitID)
		if v != "" && !gateExitIDRe.MatchString(v) {
			a.writeError(w, r, badRequest("gate_exit_id must match ^[a-z0-9][a-z0-9_-]{0,31}$ or be empty"))
			return
		}
		gateExitID = &v
	}
	if req.MonthlyCostLMT != nil && (*req.MonthlyCostLMT < 0 || *req.MonthlyCostLMT > 1_000_000_000) {
		a.writeError(w, r, badRequest("monthly_cost_lmt must be between 0 and 1000000000"))
		return
	}
	var probePortsSet bool
	var probePorts *[]int
	if len(req.ProbeTCPPorts) > 0 {
		probePortsSet = true
		if strings.TrimSpace(string(req.ProbeTCPPorts)) == "null" {
			probePorts = nil
		} else {
			var raw []int
			if err := json.Unmarshal(req.ProbeTCPPorts, &raw); err != nil {
				a.writeError(w, r, badRequest("probe_tcp_ports must be an array of ports or null"))
				return
			}
			if raw == nil {
				raw = []int{}
			}
			normalized, nerr := normalizeProbeTCPPorts(&raw)
			if nerr != nil {
				a.writeError(w, r, badRequest(nerr.Error()))
				return
			}
			probePorts = normalized
		}
	}
	if !a.requireStepUp(w, r, ac, req.Confirm) {
		return
	}
	nodeID := r.PathValue("node_id")
	a.runIdempotent(w, r, ac, body, true, func() (int, any, string, *apiError) {
		ctx := r.Context()
		now := a.now()
		err := a.Store.WithTx(ctx, func(tx store.Store) error {
			n, err := tx.GetNode(ctx, nodeID)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return errNotFound("NODE_NOT_FOUND")
				}
				return err
			}
			if n.Revision != req.ExpectedRevision {
				return errf(http.StatusConflict, "REVISION_CONFLICT", "Node revision conflict")
			}
			oldRev := n.Revision
			if req.DisplayName != nil {
				n.DisplayName = *req.DisplayName
			}
			if req.Country != nil {
				n.Country = *req.Country
			}
			if gateExitID != nil {
				n.GateExitID = *gateExitID
			}
			if req.Enabled != nil {
				n.Enabled = *req.Enabled
			}
			if req.AdminOnly != nil {
				n.AdminOnly = *req.AdminOnly
			}
			if req.BillingExclusive != nil {
				n.BillingExclusive = *req.BillingExclusive
			}
			if req.MonthlyCostLMT != nil {
				n.MonthlyCostLMT = *req.MonthlyCostLMT
			}
			if probePortsSet {
				n.ProbeTCPPorts = probePorts
			}
			n.Revision++
			n.UpdatedAt = now
			if err := tx.UpdateNode(ctx, n, oldRev); err != nil {
				if errors.Is(err, store.ErrRevisionConflict) {
					return errf(http.StatusConflict, "REVISION_CONFLICT", "Node revision conflict")
				}
				return err
			}
			return nil
		})
		if err != nil {
			var ae *apiError
			if errors.As(err, &ae) {
				return 0, nil, "", ae
			}
			return 0, nil, "", errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		nw, _ := a.Store.GetNodeWithCapabilities(ctx, nodeID)
		a.audit(ctx, r, ac, "admin.node.updated", "node", nodeID, "", "success", auditMeta{
			"display_name": nw.Node.DisplayName, "country": nw.Node.Country,
			"gate_exit_id": nw.Node.GateExitID,
			"enabled":      nw.Node.Enabled, "admin_only": nw.Node.AdminOnly,
			"billing_exclusive": nw.Node.BillingExclusive, "monthly_cost_lmt": nw.Node.MonthlyCostLMT,
		})
		return http.StatusOK, a.nodeJSON(ctx, *nw), "", nil
	})
}

func (a *App) handleAdminPutCapabilities(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireAdmin(w, r, ac) {
		return
	}
	var req struct {
		Confirm          bool  `json:"confirm"`
		ExpectedRevision int64 `json:"expected_revision"`
		Capabilities     []struct {
			Protocol       string `json:"protocol"`
			Direct         bool   `json:"direct"`
			CascadeEntry   bool   `json:"cascade_entry"`
			CascadeExit    bool   `json:"cascade_exit"`
			SplitEnabled   bool   `json:"split_enabled"`
			MaxCredentials int    `json:"max_credentials"`
		} `json:"capabilities"`
	}
	body, e := decodeJSONBody(r, &req, false)
	if e != nil {
		a.writeError(w, r, e)
		return
	}
	if req.ExpectedRevision < 1 || len(req.Capabilities) == 0 {
		a.writeError(w, r, badRequest("expected_revision and capabilities are required"))
		return
	}
	seen := map[string]bool{}
	caps := make([]store.NodeCapability, 0, len(req.Capabilities))
	for _, c := range req.Capabilities {
		if !validProtocols[c.Protocol] || seen[c.Protocol] || c.MaxCredentials < 0 {
			a.writeError(w, r, badRequest("invalid capabilities"))
			return
		}
		seen[c.Protocol] = true
		caps = append(caps, store.NodeCapability{
			Protocol: c.Protocol, Direct: c.Direct, CascadeEntry: c.CascadeEntry,
			CascadeExit: c.CascadeExit, SplitEnabled: c.SplitEnabled, MaxCredentials: c.MaxCredentials,
			CapacityWarningPercent: 80,
		})
	}
	if !a.requireStepUp(w, r, ac, req.Confirm) {
		return
	}
	nodeID := r.PathValue("node_id")
	a.runIdempotent(w, r, ac, body, true, func() (int, any, string, *apiError) {
		ctx := r.Context()
		now := a.now()
		err := a.Store.WithTx(ctx, func(tx store.Store) error {
			n, err := tx.GetNode(ctx, nodeID)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return errNotFound("NODE_NOT_FOUND")
				}
				return err
			}
			if n.Revision != req.ExpectedRevision {
				return errf(http.StatusConflict, "REVISION_CONFLICT", "Node revision conflict")
			}
			oldRev := n.Revision
			n.Revision++
			n.UpdatedAt = now
			if err := tx.UpdateNode(ctx, n, oldRev); err != nil {
				if errors.Is(err, store.ErrRevisionConflict) {
					return errf(http.StatusConflict, "REVISION_CONFLICT", "Node revision conflict")
				}
				return err
			}
			return tx.ReplaceCapabilities(ctx, nodeID, caps)
		})
		if err != nil {
			var ae *apiError
			if errors.As(err, &ae) {
				return 0, nil, "", ae
			}
			return 0, nil, "", errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		nw, _ := a.Store.GetNodeWithCapabilities(ctx, nodeID)
		a.audit(ctx, r, ac, "admin.node.capabilities_updated", "node", nodeID, "", "success", auditMeta{"protocols": keysOf(seen)})
		return http.StatusOK, a.nodeJSON(ctx, *nw), "", nil
	})
}

func keysOf(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// --- Admin operations & audit ---

func (a *App) handleAdminListOperations(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireAdmin(w, r, ac) {
		return
	}
	q := r.URL.Query()
	f := store.OperationFilter{Status: q.Get("status"), UserID: q.Get("user_id"), Type: q.Get("type"), Query: q.Get("q"), Cursor: q.Get("cursor"), Limit: parseLimit(q.Get("limit"), 20)}
	if f.Status != "" && !validOperationStatus(f.Status) || f.Type != "" && !validOperationType(f.Type) {
		a.writeError(w, r, badRequest("invalid filter"))
		return
	}
	items, next, err := a.Store.ListOperations(r.Context(), f)
	if err != nil {
		a.writeError(w, r, errf(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	out := make([]map[string]any, 0, len(items))
	for i := range items {
		out = append(out, operationJSON(&items[i]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "next_cursor": nilIfEmpty(next)})
}

func validOperationStatus(s string) bool {
	switch s {
	case "pending", "dispatched", "applied", "failed", "unknown":
		return true
	}
	return false
}

func validOperationType(s string) bool {
	switch s {
	case "create_profile", "rotate_profile", "revoke_profile", "approve_registration", "switch_cascade_exit", "gate_bootstrap":
		return true
	}
	return false
}

func (a *App) handleAdminListAudit(w http.ResponseWriter, r *http.Request) {
	ac, ok := a.requireAuth(w, r)
	if !ok {
		return
	}
	if !a.requireAdmin(w, r, ac) {
		return
	}
	q := r.URL.Query()
	f := store.AuditFilter{ActorID: q.Get("actor_id"), Action: q.Get("action"), Query: q.Get("q"), Cursor: q.Get("cursor"), Limit: parseLimit(q.Get("limit"), 20)}
	if s := q.Get("from"); s != "" {
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			a.writeError(w, r, badRequest("invalid from"))
			return
		}
		f.From = &t
	}
	if s := q.Get("to"); s != "" {
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			a.writeError(w, r, badRequest("invalid to"))
			return
		}
		f.To = &t
	}
	items, next, err := a.Store.ListAudit(r.Context(), f)
	if err != nil {
		a.writeError(w, r, errf(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	out := make([]map[string]any, 0, len(items))
	for i := range items {
		out = append(out, auditJSON(&items[i]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "next_cursor": nilIfEmpty(next)})
}
