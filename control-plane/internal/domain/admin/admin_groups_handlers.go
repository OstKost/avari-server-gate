package admin

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
)

func accessGroupJSON(g *store.AccessGroup) map[string]any {
	nodeIDs := g.NodeIDs
	if nodeIDs == nil {
		nodeIDs = []string{}
	}
	userIDs := g.UserIDs
	if userIDs == nil {
		userIDs = []string{}
	}
	return map[string]any{
		"group_id":     g.ID,
		"name":         g.Name,
		"description":  g.Description,
		"revision":     g.Revision,
		"node_ids":     nodeIDs,
		"user_ids":     userIDs,
		"node_count":   len(g.NodeIDs),
		"member_count": len(g.UserIDs),
		"created_at":   shared.FmtTS(g.CreatedAt),
		"updated_at":   shared.FmtTS(g.UpdatedAt),
	}
}

func (s *Service) handleAdminListGroups(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireAdmin(w, r, ac) {
		return
	}
	groups, err := s.DB().ListAccessGroups(r.Context())
	if err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	items := make([]map[string]any, 0, len(groups))
	for i := range groups {
		items = append(items, accessGroupJSON(&groups[i]))
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Service) handleAdminGetGroup(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireAdmin(w, r, ac) {
		return
	}
	g, err := s.DB().GetAccessGroup(r.Context(), r.PathValue("group_id"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			httpapi.WriteError(w, r, httpapi.ErrNotFound("GROUP_NOT_FOUND"))
			return
		}
		httpapi.WriteError(w, r, httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error"))
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, accessGroupJSON(g))
}

func (s *Service) handleAdminCreateGroup(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireAdmin(w, r, ac) {
		return
	}
	var req struct {
		Confirm     bool     `json:"confirm"`
		Name        string   `json:"name"`
		Description string   `json:"description"`
		NodeIDs     []string `json:"node_ids"`
		UserIDs     []string `json:"user_ids"`
	}
	body, e := httpapi.DecodeJSONBody(r, &req, false)
	if e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len([]rune(req.Name)) > 64 {
		httpapi.WriteError(w, r, httpapi.BadRequest("name must contain 1..64 characters"))
		return
	}
	if len([]rune(req.Description)) > 500 {
		httpapi.WriteError(w, r, httpapi.BadRequest("description too long"))
		return
	}
	if !s.Guard.RequireStepUp(w, r, ac, req.Confirm) {
		return
	}
	s.RunIdempotent(w, r, ac, body, true, func() (int, any, string, *httpapi.Error) {
		ctx := r.Context()
		now := s.Now()
		var created *store.AccessGroup
		err := s.DB().WithTx(ctx, func(tx store.Store) error {
			if ae := s.validateGroupNodes(ctx, tx, req.NodeIDs); ae != nil {
				return ae
			}
			if ae := s.validateGroupUsers(ctx, tx, req.UserIDs); ae != nil {
				return ae
			}
			if ae := s.validateGroupName(ctx, tx, req.Name, ""); ae != nil {
				return ae
			}
			g := &store.AccessGroup{ID: shared.NewID(), Name: req.Name, Description: req.Description, Revision: 1, CreatedAt: now, UpdatedAt: now}
			if err := tx.CreateAccessGroup(ctx, g); err != nil {
				if errors.Is(err, store.ErrConflict) {
					return httpapi.ErrF(http.StatusConflict, "GROUP_NAME_TAKEN", "Group name is already used")
				}
				return err
			}
			if err := tx.ReplaceAccessGroupNodes(ctx, g.ID, req.NodeIDs, now); err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return httpapi.ErrNotFound("NODE_NOT_FOUND")
				}
				return err
			}
			if err := tx.ReplaceAccessGroupUsers(ctx, g.ID, req.UserIDs, now); err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return httpapi.ErrNotFound("USER_NOT_FOUND")
				}
				return err
			}
			g.NodeIDs, g.UserIDs = req.NodeIDs, req.UserIDs
			created = g
			return nil
		})
		if err != nil {
			var ae *httpapi.Error
			if errors.As(err, &ae) {
				return 0, nil, "", ae
			}
			return 0, nil, "", httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error")
		}
		s.Audit(ctx, r, ac, "group.create", "access_group", created.ID, "", "success", shared.AuditMeta{
			"name": created.Name, "node_count": len(created.NodeIDs), "member_count": len(created.UserIDs),
		})
		return http.StatusCreated, accessGroupJSON(created), "", nil
	})
}

func (s *Service) handleAdminUpdateGroup(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireAdmin(w, r, ac) {
		return
	}
	var req struct {
		Confirm          bool      `json:"confirm"`
		ExpectedRevision int64     `json:"expected_revision"`
		Name             *string   `json:"name"`
		Description      *string   `json:"description"`
		NodeIDs          *[]string `json:"node_ids"`
		UserIDs          *[]string `json:"user_ids"`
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
	if req.Name != nil {
		v := strings.TrimSpace(*req.Name)
		if v == "" || len([]rune(v)) > 64 {
			httpapi.WriteError(w, r, httpapi.BadRequest("name must contain 1..64 characters"))
			return
		}
		req.Name = &v
	}
	if req.Description != nil && len([]rune(*req.Description)) > 500 {
		httpapi.WriteError(w, r, httpapi.BadRequest("description too long"))
		return
	}
	if !s.Guard.RequireStepUp(w, r, ac, req.Confirm) {
		return
	}
	groupID := r.PathValue("group_id")
	s.RunIdempotent(w, r, ac, body, true, func() (int, any, string, *httpapi.Error) {
		ctx := r.Context()
		now := s.Now()
		var updated *store.AccessGroup
		err := s.DB().WithTx(ctx, func(tx store.Store) error {
			g, err := tx.GetAccessGroup(ctx, groupID)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return httpapi.ErrNotFound("GROUP_NOT_FOUND")
				}
				return err
			}
			if g.Revision != req.ExpectedRevision {
				return httpapi.ErrF(http.StatusConflict, "REVISION_CONFLICT", "Group revision conflict")
			}
			if req.Name != nil {
				g.Name = *req.Name
			}
			if req.Description != nil {
				g.Description = *req.Description
			}
			if req.NodeIDs != nil {
				if ae := s.validateGroupNodes(ctx, tx, *req.NodeIDs); ae != nil {
					return ae
				}
				g.NodeIDs = *req.NodeIDs
			}
			if req.UserIDs != nil {
				if ae := s.validateGroupUsers(ctx, tx, *req.UserIDs); ae != nil {
					return ae
				}
				g.UserIDs = *req.UserIDs
			}
			if req.Name != nil {
				if ae := s.validateGroupName(ctx, tx, *req.Name, g.ID); ae != nil {
					return ae
				}
			}
			oldRev := g.Revision
			g.Revision++
			g.UpdatedAt = now
			if err := tx.UpdateAccessGroup(ctx, g, oldRev); err != nil {
				if errors.Is(err, store.ErrConflict) {
					return httpapi.ErrF(http.StatusConflict, "GROUP_NAME_TAKEN", "Group name is already used")
				}
				if errors.Is(err, store.ErrRevisionConflict) {
					return httpapi.ErrF(http.StatusConflict, "REVISION_CONFLICT", "Group revision conflict")
				}
				return err
			}
			if req.NodeIDs != nil {
				if err := tx.ReplaceAccessGroupNodes(ctx, g.ID, g.NodeIDs, now); err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return httpapi.ErrNotFound("NODE_NOT_FOUND")
					}
					return err
				}
			}
			if req.UserIDs != nil {
				if err := tx.ReplaceAccessGroupUsers(ctx, g.ID, g.UserIDs, now); err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return httpapi.ErrNotFound("USER_NOT_FOUND")
					}
					return err
				}
			}
			updated = g
			return nil
		})
		if err != nil {
			var ae *httpapi.Error
			if errors.As(err, &ae) {
				return 0, nil, "", ae
			}
			return 0, nil, "", httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error")
		}
		s.Audit(ctx, r, ac, "group.update", "access_group", updated.ID, "", "success", shared.AuditMeta{
			"name": updated.Name, "node_count": len(updated.NodeIDs), "member_count": len(updated.UserIDs),
		})
		return http.StatusOK, accessGroupJSON(updated), "", nil
	})
}

func (s *Service) handleAdminDeleteGroup(w http.ResponseWriter, r *http.Request) {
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
	if !s.Guard.RequireStepUp(w, r, ac, req.Confirm) {
		return
	}
	groupID := r.PathValue("group_id")
	s.RunIdempotent(w, r, ac, body, true, func() (int, any, string, *httpapi.Error) {
		ctx := r.Context()
		var name string
		err := s.DB().WithTx(ctx, func(tx store.Store) error {
			g, err := tx.GetAccessGroup(ctx, groupID)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return httpapi.ErrNotFound("GROUP_NOT_FOUND")
				}
				return err
			}
			if g.Revision != req.ExpectedRevision {
				return httpapi.ErrF(http.StatusConflict, "REVISION_CONFLICT", "Group revision conflict")
			}
			name = g.Name
			if err := tx.DeleteAccessGroup(ctx, groupID, req.ExpectedRevision); err != nil {
				if errors.Is(err, store.ErrRevisionConflict) {
					return httpapi.ErrF(http.StatusConflict, "REVISION_CONFLICT", "Group revision conflict")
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
			return 0, nil, "", httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error")
		}
		s.Audit(ctx, r, ac, "group.delete", "access_group", groupID, "", "success", shared.AuditMeta{"name": name})
		return http.StatusOK, map[string]any{"deleted": true, "group_id": groupID}, "", nil
	})
}

func (s *Service) handleAdminSetUserGroups(w http.ResponseWriter, r *http.Request) {
	ac, ok := s.Guard.RequireAuth(w, r)
	if !ok {
		return
	}
	if !s.Guard.RequireAdmin(w, r, ac) {
		return
	}
	var req struct {
		Confirm  bool     `json:"confirm"`
		GroupIDs []string `json:"group_ids"`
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
		var out []map[string]any
		err := s.DB().WithTx(ctx, func(tx store.Store) error {
			u, err := tx.GetUserByID(ctx, userID)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return httpapi.ErrNotFound("USER_NOT_FOUND")
				}
				return err
			}
			if u.Role == "admin" && len(req.GroupIDs) > 0 {
				return httpapi.ErrF(http.StatusBadRequest, "ADMIN_GROUP_NOT_NEEDED", "Administrators already have access to all nodes")
			}
			ids, ae := s.validateGroupIDs(ctx, tx, req.GroupIDs)
			if ae != nil {
				return ae
			}
			if err := tx.SetUserAccessGroups(ctx, userID, ids, now); err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return httpapi.ErrF(http.StatusBadRequest, "GROUP_NOT_FOUND", "One of the groups does not exist")
				}
				return err
			}
			groups, err := tx.ListAccessGroups(ctx)
			if err != nil {
				return err
			}
			for i := range groups {
				for _, member := range groups[i].UserIDs {
					if member == userID {
						out = append(out, accessGroupJSON(&groups[i]))
						break
					}
				}
			}
			return nil
		})
		if err != nil {
			var ae *httpapi.Error
			if errors.As(err, &ae) {
				return 0, nil, "", ae
			}
			return 0, nil, "", httpapi.ErrF(500, "INTERNAL_ERROR", "Internal error")
		}
		if out == nil {
			out = []map[string]any{}
		}
		s.Audit(ctx, r, ac, "user.groups.update", "user", userID, "", "success", shared.AuditMeta{"group_ids": req.GroupIDs})
		return http.StatusOK, map[string]any{"user_id": userID, "groups": out}, "", nil
	})
}

func (s *Service) validateGroupNodes(ctx context.Context, tx store.Store, nodeIDs []string) *httpapi.Error {
	nodes, err := tx.ListNodesWithCapabilities(ctx)
	if err != nil {
		return httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
	}
	byID := make(map[string]store.Node, len(nodes))
	for i := range nodes {
		byID[nodes[i].Node.ID] = nodes[i].Node
	}
	for _, id := range nodeIDs {
		n, ok := byID[id]
		if !ok {
			return httpapi.ErrNotFound("NODE_NOT_FOUND")
		}
		if n.AdminOnly {
			return httpapi.ErrF(http.StatusBadRequest, "ADMIN_ONLY_NODE", "Administrator-only nodes cannot be assigned to groups")
		}
	}
	return nil
}

func (s *Service) validateGroupUsers(ctx context.Context, tx store.Store, userIDs []string) *httpapi.Error {
	for _, id := range userIDs {
		u, err := tx.GetUserByID(ctx, id)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return httpapi.ErrNotFound("USER_NOT_FOUND")
			}
			return httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		if u.Role == "admin" {
			return httpapi.ErrF(http.StatusBadRequest, "ADMIN_GROUP_NOT_NEEDED", "Administrators already have access to all nodes")
		}
	}
	return nil
}

func (s *Service) validateGroupIDs(ctx context.Context, tx store.Store, groupIDs []string) ([]string, *httpapi.Error) {
	seen := map[string]bool{}
	out := make([]string, 0, len(groupIDs))
	for _, id := range groupIDs {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if _, err := tx.GetAccessGroup(ctx, id); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return nil, httpapi.ErrF(http.StatusBadRequest, "GROUP_NOT_FOUND", "One of the groups does not exist")
			}
			return nil, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		out = append(out, id)
	}
	return out, nil
}

func (s *Service) validateGroupName(ctx context.Context, tx store.Store, name, excludeID string) *httpapi.Error {
	groups, err := tx.ListAccessGroups(ctx)
	if err != nil {
		return httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
	}
	for i := range groups {
		if groups[i].ID != excludeID && strings.EqualFold(strings.TrimSpace(groups[i].Name), strings.TrimSpace(name)) {
			return httpapi.ErrF(http.StatusConflict, "GROUP_NAME_TAKEN", "Group name is already used")
		}
	}
	return nil
}
