package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	billingdomain "avari-control-plane/internal/domain/billing"
	"avari-control-plane/internal/domain/profiles"
	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
)

func (s *Service) handleAdminListRegistrations(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireAdmin(w, r, ac) {
		return
	}
	q := r.URL.Query()
	status := q.Get("status")
	if status != "" && status != "pending" && status != "approved" && status != "rejected" {
		httpapi.WriteError(w, r, httpapi.BadRequest("invalid status"))
		return
	}
	items, next, err := s.DB().ListRegistrations(r.Context(), status, q.Get("q"), q.Get("cursor"), shared.ParseLimit(q.Get("limit"), 20))
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	out := make([]map[string]any, 0, len(items))
	for i := range items {
		item := shared.RegistrationJSON(&items[i])
		item["bootstrap"] = s.BootstrapJSON(r.Context(), &items[i])
		out = append(out, item)
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"items": out, "next_cursor": shared.NilIfEmpty(next)})
}

func (s *Service) handleAdminApproveRegistration(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireAdmin(w, r, ac) {
		return
	}
	var req struct {
		Confirm  bool     `json:"confirm"`
		Note     string   `json:"note"`
		GroupIDs []string `json:"group_ids"`
	}
	body, e := httpapi.DecodeJSONBody(r, &req, false)
	if e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	if len(req.Note) > 500 {
		httpapi.WriteError(w, r, httpapi.BadRequest("note too long"))
		return
	}
	if !s.Guard.RequireStepUp(w, r, ac, req.Confirm) {
		return
	}
	regID := r.PathValue("registration_id")
	s.RunIdempotent(w, r, ac, body, true, func() (int, any, string, *httpapi.Error) {
		status, resp, opID, ae := s.ApproveRegistration(r.Context(), r, ac, regID, req.Note, req.GroupIDs)
		return status, resp, opID, ae
	})
}

// approveRegistration одобряет заявку и запускает bootstrap AWG Direct.
// Используется веб-админкой (после step-up) и bot API (после allowlist-
// проверки Telegram ID); audit и решение фиксируют переданного администратора.
func (s *Service) ApproveRegistration(ctx context.Context, r *http.Request, ac *shared.AuthContext, regID, note string, groupIDs []string) (int, map[string]any, string, *httpapi.Error) {
	now := s.Now()
	var opID string
	var appliedGroups []string
	err := s.DB().WithTx(ctx, func(tx store.Store) error {
		reg, err := tx.GetRegistration(ctx, regID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return httpapi.ErrNotFound("REGISTRATION_NOT_FOUND")
			}
			return err
		}
		if reg.Status != "pending" {
			return httpapi.ErrF(http.StatusConflict, "REGISTRATION_ALREADY_DECIDED", "Registration is already decided")
		}
		user, err := tx.GetUserByID(ctx, reg.UserID)
		if err != nil {
			return err
		}
		if _, err := tx.DecideRegistration(ctx, regID, true, note, ac.User.ID, now); err != nil {
			if errors.Is(err, store.ErrConflict) {
				return httpapi.ErrF(http.StatusConflict, "REGISTRATION_ALREADY_DECIDED", "Registration is already decided")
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
		ids, ae := s.validateGroupIDs(ctx, tx, groupIDs)
		if ae != nil {
			return ae
		}
		if len(ids) == 0 {
			return httpapi.ErrF(http.StatusBadRequest, "GROUP_REQUIRED", "Select at least one access group")
		}
		if err := tx.AddUserAccessGroups(ctx, user.ID, ids, now); err != nil {
			return err
		}
		appliedGroups = ids
		// Bootstrap AWG Direct: при отсутствии узла заявка всё равно одобрена,
		// bootstrap.status=awaiting_node без частичных записей.
		node, ae := s.selectBootstrapNode(ctx, tx, user, "awg")
		if ae != nil {
			return tx.UpdateRegistrationBootstrap(ctx, regID, "awaiting_node", "", "", ae.Code, now)
		}
		profile, op, ae := s.Profiles.CreateProfileTx(ctx, tx, user, profiles.CreateProfileInput{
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
		var ae *httpapi.Error
		if errors.As(err, &ae) {
			return 0, nil, "", ae
		}
		s.Log.Error("approve registration failed", "error", err.Error(), "request_id", httpapi.RequestIDFrom(ctx))
		return 0, nil, "", httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error")
	}
	reg, _ := s.DB().GetRegistration(ctx, regID)
	boot := s.BootstrapJSON(ctx, reg)
	if reg.BootstrapOperationID != nil {
		opID = *reg.BootstrapOperationID
	}
	var outOp any
	if opID != "" {
		outOp = opID
	}
	s.Audit(ctx, r, ac, "registration.approve", "registration", regID, opID, "success", shared.AuditMeta{
		"user_id": reg.UserID, "bootstrap_status": boot["status"], "reason": boot["reason"], "group_ids": appliedGroups,
	})
	return http.StatusAccepted, map[string]any{
		"registration": shared.RegistrationJSON(reg),
		"bootstrap":    boot,
		"operation_id": outOp,
	}, opID, nil
}

func (s *Service) handleAdminBootstrapRegistration(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireAdmin(w, r, ac) {
		return
	}
	var req struct {
		Confirm bool   `json:"confirm"`
		Reason  string `json:"reason"`
	}
	body, e := httpapi.DecodeJSONBody(r, &req, false)
	if e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	if len(req.Reason) > 500 {
		httpapi.WriteError(w, r, httpapi.BadRequest("reason too long"))
		return
	}
	if !s.Guard.RequireStepUp(w, r, ac, req.Confirm) {
		return
	}
	regID := r.PathValue("registration_id")
	s.RunIdempotent(w, r, ac, body, true, func() (int, any, string, *httpapi.Error) {
		ctx := r.Context()
		now := s.Now()
		var existing bool
		var opID string
		err := s.DB().WithTx(ctx, func(tx store.Store) error {
			reg, err := tx.GetRegistration(ctx, regID)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return httpapi.ErrNotFound("REGISTRATION_NOT_FOUND")
				}
				return err
			}
			if reg.Status != "approved" {
				return httpapi.ErrF(http.StatusConflict, "REGISTRATION_NOT_APPROVED", "Registration is not approved")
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
			node, ae := s.selectBootstrapNode(ctx, tx, user, "awg")
			if ae != nil {
				return ae
			}
			profile, op, ae := s.Profiles.CreateProfileTx(ctx, tx, user, profiles.CreateProfileInput{
				Protocol: "awg", Route: "direct", NodeID: node.Node.ID,
			}, "", now)
			if ae != nil {
				return ae
			}
			opID = op.ID
			return tx.UpdateRegistrationBootstrap(ctx, regID, "provisioning", profile.ID, op.ID, "", now)
		})
		if err != nil {
			var ae *httpapi.Error
			if errors.As(err, &ae) {
				return 0, nil, "", ae
			}
			s.Log.Error("bootstrap registration failed", "error", err.Error(), "request_id", httpapi.RequestIDFrom(ctx))
			return 0, nil, "", httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error")
		}
		reg, _ := s.DB().GetRegistration(ctx, regID)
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
			s.Audit(ctx, r, ac, "registration.bootstrap", "registration", regID, opID, "success", shared.AuditMeta{"user_id": reg.UserID, "reason": req.Reason})
		}
		return status, map[string]any{
			"registration": shared.RegistrationJSON(reg),
			"bootstrap":    s.BootstrapJSON(ctx, reg),
			"operation_id": outOp,
		}, opID, nil
	})
}

func (s *Service) handleAdminRejectRegistration(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireAdmin(w, r, ac) {
		return
	}
	var req struct {
		Confirm bool   `json:"confirm"`
		Reason  string `json:"reason"`
	}
	body, e := httpapi.DecodeJSONBody(r, &req, false)
	if e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	if !req.Confirm || strings.TrimSpace(req.Reason) == "" || len(req.Reason) > 500 {
		httpapi.WriteError(w, r, httpapi.BadRequest("confirm=true and non-empty reason (<=500) are required"))
		return
	}
	if !s.Guard.RequireStepUp(w, r, ac, req.Confirm) {
		return
	}
	regID := r.PathValue("registration_id")
	s.RunIdempotent(w, r, ac, body, true, func() (int, any, string, *httpapi.Error) {
		status, resp, opID, ae := s.RejectRegistration(r.Context(), r, ac, regID, req.Reason)
		return status, resp, opID, ae
	})
}

// rejectRegistration отклоняет pending-заявку и переводит пользователя в
// rejected. Используется веб-админкой и bot API.
func (s *Service) RejectRegistration(ctx context.Context, r *http.Request, ac *shared.AuthContext, regID, reason string) (int, map[string]any, string, *httpapi.Error) {
	now := s.Now()
	var reg *store.Registration
	err := s.DB().WithTx(ctx, func(tx store.Store) error {
		existing, err := tx.GetRegistration(ctx, regID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return httpapi.ErrNotFound("REGISTRATION_NOT_FOUND")
			}
			return err
		}
		if existing.Status != "pending" {
			return httpapi.ErrF(http.StatusConflict, "REGISTRATION_ALREADY_DECIDED", "Registration is already decided")
		}
		reg, err = tx.DecideRegistration(ctx, regID, false, reason, ac.User.ID, now)
		if err != nil {
			if errors.Is(err, store.ErrConflict) {
				return httpapi.ErrF(http.StatusConflict, "REGISTRATION_ALREADY_DECIDED", "Registration is already decided")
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
		var ae *httpapi.Error
		if errors.As(err, &ae) {
			return 0, nil, "", ae
		}
		return 0, nil, "", httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
	}
	s.Audit(ctx, r, ac, "registration.reject", "registration", regID, "", "success", shared.AuditMeta{"user_id": reg.UserID, "reason": reason})
	return http.StatusOK, shared.RegistrationJSON(reg), "", nil
}

// selectBootstrapNode выбирает здоровый direct-узел с AWG по политике размещения.
// Mithlond (admin_only) исключён для обычного пользователя и не fallback.
func (s *Service) selectBootstrapNode(ctx context.Context, tx store.Store, user *store.User, protocol string) (*store.NodeWithCapabilities, *httpapi.Error) {
	nodes, err := tx.ListNodesWithCapabilities(ctx)
	if err != nil {
		return nil, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error")
	}
	nodes = shared.ApplyEffectiveNodeList(ctx, tx, nodes)
	accessible, err := shared.LoadAccessibleNodeIDs(ctx, tx, user)
	if err != nil {
		return nil, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error")
	}
	type cand struct {
		nw  store.NodeWithCapabilities
		cap store.NodeCapability
	}
	var configured, healthy []cand
	for _, nw := range nodes {
		if !nw.Node.Enabled || !shared.NodeVisibleToUser(user, &nw.Node, accessible) {
			continue
		}
		for _, c := range nw.Capabilities {
			if c.Protocol == protocol && c.Direct {
				configured = append(configured, cand{nw, c})
				if shared.NodeHealthUsable(nw.Node.Health) {
					healthy = append(healthy, cand{nw, c})
				}
				break
			}
		}
	}
	if len(configured) == 0 {
		return nil, httpapi.ErrF(http.StatusConflict, "NO_ELIGIBLE_NODE", "No eligible bootstrap node")
	}
	if len(healthy) == 0 {
		return nil, httpapi.ErrF(http.StatusServiceUnavailable, "NODE_UNAVAILABLE", "No healthy bootstrap node")
	}
	var best *cand
	bestCur := int(^uint(0) >> 1)
	anyCap := false
	for i := range healthy {
		cur, _ := tx.CountNodeProfiles(ctx, healthy[i].nw.Node.ID, protocol)
		if cur >= shared.MaxCredentialsFor(protocol, healthy[i].cap) {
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
		return nil, httpapi.ErrF(http.StatusUnprocessableEntity, "NODE_CAPACITY_EXCEEDED", "Bootstrap node capacity exceeded")
	}
	return &best.nw, nil
}

// --- Admin users ---

func (s *Service) handleAdminListUsers(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireAdmin(w, r, ac) {
		return
	}
	q := r.URL.Query()
	role, status := q.Get("role"), q.Get("status")
	if role != "" && role != "user" && role != "admin" || status != "" && !shared.ValidUserStatus(status) {
		httpapi.WriteError(w, r, httpapi.BadRequest("invalid filter"))
		return
	}
	items, next, err := s.DB().ListUsers(r.Context(), store.UserFilter{Role: role, Status: status, Query: q.Get("q"), Cursor: q.Get("cursor"), Limit: shared.ParseLimit(q.Get("limit"), 20)})
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	out := make([]map[string]any, 0, len(items))
	for i := range items {
		out = append(out, s.AdminUserJSON(r.Context(), &items[i]))
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"items": out, "next_cursor": shared.NilIfEmpty(next)})
}

func (s *Service) handleAdminGetUser(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireAdmin(w, r, ac) {
		return
	}
	u, err := s.DB().GetUserByID(r.Context(), r.PathValue("user_id"))
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrNotFound("USER_NOT_FOUND"))
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, s.AdminUserJSON(r.Context(), u))
}

func (s *Service) handleAdminUpdateUser(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireAdmin(w, r, ac) {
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
	body, e := httpapi.DecodeJSONBody(r, &req, false)
	if e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	if req.ExpectedRevision < 1 {
		httpapi.WriteError(w, r, httpapi.BadRequest("expected_revision is required"))
		return
	}
	if req.Role != nil && *req.Role != "user" && *req.Role != "admin" {
		httpapi.WriteError(w, r, httpapi.BadRequest("invalid role"))
		return
	}
	if req.Status != nil && !shared.ValidUserStatus(*req.Status) {
		httpapi.WriteError(w, r, httpapi.BadRequest("invalid status"))
		return
	}
	if req.BillingRole != nil && !billingdomain.ValidRole(*req.BillingRole) {
		httpapi.WriteError(w, r, httpapi.BadRequest("invalid billing_role"))
		return
	}
	if req.QuotaOverride != nil {
		if req.QuotaOverride.MaxActiveProfiles != nil && (*req.QuotaOverride.MaxActiveProfiles < 1 || *req.QuotaOverride.MaxActiveProfiles > 100) {
			httpapi.WriteError(w, r, httpapi.BadRequest("invalid quota_override.max_active_profiles"))
			return
		}
		if req.QuotaOverride.MaxPerProtocol != nil && (*req.QuotaOverride.MaxPerProtocol < 1 || *req.QuotaOverride.MaxPerProtocol > 100) {
			httpapi.WriteError(w, r, httpapi.BadRequest("invalid quota_override.max_per_protocol"))
			return
		}
	}
	if !s.Guard.RequireStepUp(w, r, ac, req.Confirm) {
		return
	}
	userID := r.PathValue("user_id")
	s.RunIdempotent(w, r, ac, body, true, func() (int, any, string, *httpapi.Error) {
		ctx := r.Context()
		now := s.Now()
		err := s.DB().WithTx(ctx, func(tx store.Store) error {
			u, err := tx.GetUserByID(ctx, userID)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return httpapi.ErrNotFound("USER_NOT_FOUND")
				}
				return err
			}
			if u.Revision != req.ExpectedRevision {
				return httpapi.ErrF(http.StatusConflict, "REVISION_CONFLICT", "User revision conflict")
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
					return httpapi.ErrF(http.StatusConflict, "USERNAME_TAKEN", "Username is taken")
				}
				if errors.Is(err, store.ErrRevisionConflict) {
					return httpapi.ErrF(http.StatusConflict, "REVISION_CONFLICT", "User revision conflict")
				}
				return err
			}
			if u.Status == "suspended" || u.Status == "rejected" {
				_, _ = tx.RevokeAllUserSessions(ctx, u.ID, now)
			}
			return nil
		})
		if err != nil {
			var ae *httpapi.Error
			if errors.As(err, &ae) {
				return 0, nil, "", ae
			}
			return 0, nil, "", httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		u, _ := s.DB().GetUserByID(ctx, userID)
		s.Audit(ctx, r, ac, "admin.user.updated", "user", userID, "", "success", shared.AuditMeta{
			"role": u.Role, "billing_role": u.BillingRole, "status": u.Status,
		})
		return http.StatusOK, s.AdminUserJSON(ctx, u), "", nil
	})
}

func (s *Service) handleAdminIssueRecoveryCode(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireAdmin(w, r, ac) {
		return
	}
	var req struct {
		Confirm bool   `json:"confirm"`
		Reason  string `json:"reason"`
	}
	if _, e := httpapi.DecodeJSONBody(r, &req, false); e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	if len(req.Reason) > 500 {
		httpapi.WriteError(w, r, httpapi.BadRequest("reason too long"))
		return
	}
	if !s.Guard.RequireStepUp(w, r, ac, req.Confirm) {
		return
	}
	if e := shared.RequireIdempotencyKeyHeader(w, r, true); e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	userID := r.PathValue("user_id")
	ctx := r.Context()
	now := s.Now()
	user, err := s.DB().GetUserByID(ctx, userID)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrNotFound("USER_NOT_FOUND"))
		return
	}
	code, expiresAt, err := s.IssuePasswordResetCode(ctx, user, now)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	_ = s.DB().ResolvePendingRecoveryRequests(ctx, user.ID, now)
	s.EnqueueAdminNotification(ctx, shared.AdminNotificationInput{
		Kind:   shared.AdminNotifPasswordResetOTP,
		UserID: user.ID,
		Login:  user.Login,
		Payload: map[string]any{
			"user_id": user.ID,
		},
		Code: code,
		TTL:  expiresAt.Sub(now),
	})
	s.Audit(ctx, r, ac, "admin.user.recovery_code_issued", "user", userID, "", "success", shared.AuditMeta{"reason": req.Reason})
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusCreated, map[string]any{"user_id": user.ID, "code": code, "expires_at": shared.FmtTS(expiresAt)})
}

func (s *Service) handleAdminRevokeUserSessions(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireAdmin(w, r, ac) {
		return
	}
	var req struct {
		Confirm bool   `json:"confirm"`
		Reason  string `json:"reason"`
	}
	body, e := httpapi.DecodeJSONBody(r, &req, false)
	if e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	if !s.Guard.RequireStepUp(w, r, ac, req.Confirm) {
		return
	}
	userID := r.PathValue("user_id")
	s.RunIdempotent(w, r, ac, body, true, func() (int, any, string, *httpapi.Error) {
		ctx := r.Context()
		now := s.Now()
		if _, err := s.DB().GetUserByID(ctx, userID); err != nil {
			return 0, nil, "", httpapi.ErrNotFound("USER_NOT_FOUND")
		}
		revoked, err := s.DB().RevokeAllUserSessions(ctx, userID, now)
		if err != nil {
			return 0, nil, "", httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error")
		}
		s.Audit(ctx, r, ac, "admin.user.sessions_revoked", "user", userID, "", "success", shared.AuditMeta{"revoked_sessions": revoked, "reason": req.Reason})
		return http.StatusOK, map[string]any{"revoked_sessions": revoked}, "", nil
	})
}

// --- Admin nodes ---

func (s *Service) handleAdminListNodes(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireAdmin(w, r, ac) {
		return
	}
	nodes, err := s.DB().ListNodesWithCapabilities(r.Context())
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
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
		items = append(items, s.NodeJSON(r.Context(), nw))
	}
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"items": items, "next_cursor": nil})
}

func (s *Service) handleAdminGetNode(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireAdmin(w, r, ac) {
		return
	}
	nw, err := s.DB().GetNodeWithCapabilities(r.Context(), r.PathValue("node_id"))
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrNotFound("NODE_NOT_FOUND"))
		return
	}
	httpapi.SetNoStore(w)
	httpapi.WriteJSON(w, http.StatusOK, s.NodeJSON(r.Context(), *nw))
}

var gateExitIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

func (s *Service) handleAdminUpdateNode(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireAdmin(w, r, ac) {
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
	body, e := httpapi.DecodeJSONBody(r, &req, false)
	if e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	if req.ExpectedRevision < 1 {
		httpapi.WriteError(w, r, httpapi.BadRequest("expected_revision is required"))
		return
	}
	if req.DisplayName != nil && (len(*req.DisplayName) < 1 || len(*req.DisplayName) > 64) {
		httpapi.WriteError(w, r, httpapi.BadRequest("display_name must be 1..64 characters"))
		return
	}
	if req.Country != nil && len(*req.Country) != 2 {
		httpapi.WriteError(w, r, httpapi.BadRequest("country must be 2 characters"))
		return
	}
	var gateExitID *string
	if req.GateExitID != nil {
		v := strings.TrimSpace(*req.GateExitID)
		if v != "" && !gateExitIDRe.MatchString(v) {
			httpapi.WriteError(w, r, httpapi.BadRequest("gate_exit_id must match ^[a-z0-9][a-z0-9_-]{0,31}$ or be empty"))
			return
		}
		gateExitID = &v
	}
	if req.MonthlyCostLMT != nil && (*req.MonthlyCostLMT < 0 || *req.MonthlyCostLMT > 1_000_000_000) {
		httpapi.WriteError(w, r, httpapi.BadRequest("monthly_cost_lmt must be between 0 and 1000000000"))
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
				httpapi.WriteError(w, r, httpapi.BadRequest("probe_tcp_ports must be an array of ports or null"))
				return
			}
			if raw == nil {
				raw = []int{}
			}
			normalized, nerr := shared.NormalizeProbeTCPPorts(&raw)
			if nerr != nil {
				httpapi.WriteError(w, r, httpapi.BadRequest(nerr.Error()))
				return
			}
			probePorts = normalized
		}
	}
	if !s.Guard.RequireStepUp(w, r, ac, req.Confirm) {
		return
	}
	nodeID := r.PathValue("node_id")
	s.RunIdempotent(w, r, ac, body, true, func() (int, any, string, *httpapi.Error) {
		ctx := r.Context()
		now := s.Now()
		err := s.DB().WithTx(ctx, func(tx store.Store) error {
			n, err := tx.GetNode(ctx, nodeID)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return httpapi.ErrNotFound("NODE_NOT_FOUND")
				}
				return err
			}
			if n.Revision != req.ExpectedRevision {
				return httpapi.ErrF(http.StatusConflict, "REVISION_CONFLICT", "Node revision conflict")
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
					return httpapi.ErrF(http.StatusConflict, "REVISION_CONFLICT", "Node revision conflict")
				}
				return err
			}
			return nil
		})
		if err != nil {
			var ae *httpapi.Error
			if errors.As(err, &ae) {
				return 0, nil, "", ae
			}
			return 0, nil, "", httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		nw, _ := s.DB().GetNodeWithCapabilities(ctx, nodeID)
		s.Audit(ctx, r, ac, "admin.node.updated", "node", nodeID, "", "success", shared.AuditMeta{
			"display_name": nw.Node.DisplayName, "country": nw.Node.Country,
			"gate_exit_id": nw.Node.GateExitID,
			"enabled":      nw.Node.Enabled, "admin_only": nw.Node.AdminOnly,
			"billing_exclusive": nw.Node.BillingExclusive, "monthly_cost_lmt": nw.Node.MonthlyCostLMT,
		})
		return http.StatusOK, s.NodeJSON(ctx, *nw), "", nil
	})
}

func (s *Service) handleAdminPutCapabilities(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireAdmin(w, r, ac) {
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
	body, e := httpapi.DecodeJSONBody(r, &req, false)
	if e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	if req.ExpectedRevision < 1 || len(req.Capabilities) == 0 {
		httpapi.WriteError(w, r, httpapi.BadRequest("expected_revision and capabilities are required"))
		return
	}
	seen := map[string]bool{}
	caps := make([]store.NodeCapability, 0, len(req.Capabilities))
	for _, c := range req.Capabilities {
		if !shared.ValidProtocols[c.Protocol] || seen[c.Protocol] || c.MaxCredentials < 0 {
			httpapi.WriteError(w, r, httpapi.BadRequest("invalid capabilities"))
			return
		}
		seen[c.Protocol] = true
		caps = append(caps, store.NodeCapability{
			Protocol: c.Protocol, Direct: c.Direct, CascadeEntry: c.CascadeEntry,
			CascadeExit: c.CascadeExit, SplitEnabled: c.SplitEnabled, MaxCredentials: c.MaxCredentials,
			CapacityWarningPercent: 80,
		})
	}
	if !s.Guard.RequireStepUp(w, r, ac, req.Confirm) {
		return
	}
	nodeID := r.PathValue("node_id")
	s.RunIdempotent(w, r, ac, body, true, func() (int, any, string, *httpapi.Error) {
		ctx := r.Context()
		now := s.Now()
		err := s.DB().WithTx(ctx, func(tx store.Store) error {
			n, err := tx.GetNode(ctx, nodeID)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return httpapi.ErrNotFound("NODE_NOT_FOUND")
				}
				return err
			}
			if n.Revision != req.ExpectedRevision {
				return httpapi.ErrF(http.StatusConflict, "REVISION_CONFLICT", "Node revision conflict")
			}
			oldRev := n.Revision
			n.Revision++
			n.UpdatedAt = now
			if err := tx.UpdateNode(ctx, n, oldRev); err != nil {
				if errors.Is(err, store.ErrRevisionConflict) {
					return httpapi.ErrF(http.StatusConflict, "REVISION_CONFLICT", "Node revision conflict")
				}
				return err
			}
			return tx.ReplaceCapabilities(ctx, nodeID, caps)
		})
		if err != nil {
			var ae *httpapi.Error
			if errors.As(err, &ae) {
				return 0, nil, "", ae
			}
			return 0, nil, "", httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		nw, _ := s.DB().GetNodeWithCapabilities(ctx, nodeID)
		s.Audit(ctx, r, ac, "admin.node.capabilities_updated", "node", nodeID, "", "success", shared.AuditMeta{"protocols": keysOf(seen)})
		return http.StatusOK, s.NodeJSON(ctx, *nw), "", nil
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

func (s *Service) handleAdminListOperations(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireAdmin(w, r, ac) {
		return
	}
	q := r.URL.Query()
	f := store.OperationFilter{Status: q.Get("status"), UserID: q.Get("user_id"), Type: q.Get("type"), Query: q.Get("q"), Cursor: q.Get("cursor"), Limit: shared.ParseLimit(q.Get("limit"), 20)}
	if f.Status != "" && !shared.ValidOperationStatus(f.Status) || f.Type != "" && !shared.ValidOperationType(f.Type) {
		httpapi.WriteError(w, r, httpapi.BadRequest("invalid filter"))
		return
	}
	items, next, err := s.DB().ListOperations(r.Context(), f)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	out := make([]map[string]any, 0, len(items))
	for i := range items {
		out = append(out, shared.OperationJSON(&items[i]))
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"items": out, "next_cursor": shared.NilIfEmpty(next)})
}

func (s *Service) handleAdminListAudit(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireAdmin(w, r, ac) {
		return
	}
	q := r.URL.Query()
	f := store.AuditFilter{ActorID: q.Get("actor_id"), Action: q.Get("action"), Query: q.Get("q"), Cursor: q.Get("cursor"), Limit: shared.ParseLimit(q.Get("limit"), 20)}
	if s := q.Get("from"); s != "" {
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			httpapi.WriteError(w, r, httpapi.BadRequest("invalid from"))
			return
		}
		f.From = &t
	}
	if s := q.Get("to"); s != "" {
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			httpapi.WriteError(w, r, httpapi.BadRequest("invalid to"))
			return
		}
		f.To = &t
	}
	items, next, err := s.DB().ListAudit(r.Context(), f)
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	out := make([]map[string]any, 0, len(items))
	for i := range items {
		out = append(out, shared.AuditJSON(&items[i]))
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"items": out, "next_cursor": shared.NilIfEmpty(next)})
}
