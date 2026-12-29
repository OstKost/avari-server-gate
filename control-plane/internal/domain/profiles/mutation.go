package profiles

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"avari-control-plane/internal/domain/cascade"
	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
)

// profileMutationTx — общая транзакционная часть ротации/отзыва профиля для
// обычного API и подтверждения MCP-заявки.
func (s *Service) ProfileMutationTx(ctx context.Context, tx store.Store, user *store.User, profileID, opType, pendingStatus, reason, idemKey, cascadeMode string, expectedRevision int64, now time.Time) (*store.Profile, *store.Operation, *httpapi.Error) {
	p, err := tx.GetProfile(ctx, profileID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil, httpapi.ErrNotFound("PROFILE_NOT_FOUND")
		}
		return nil, nil, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
	}
	if p.UserID != user.ID {
		return nil, nil, httpapi.ErrF(http.StatusForbidden, "FORBIDDEN", "Profile belongs to another user")
	}
	if expectedRevision > 0 && p.Revision != expectedRevision {
		return nil, nil, httpapi.ErrF(http.StatusConflict, "REVISION_CONFLICT", "Profile revision conflict")
	}
	if opType == "rotate_profile" {
		accessible, ae := shared.LoadAccessibleNodeIDs(ctx, tx, user)
		if ae != nil {
			return nil, nil, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		node, err := tx.GetNode(ctx, p.NodeID)
		if err != nil {
			return nil, nil, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
		}
		if !shared.NodeVisibleToUser(user, node, accessible) {
			return nil, nil, httpapi.ErrF(http.StatusForbidden, "NODE_ACCESS_DENIED", "Node is not available to this user")
		}
		if p.Route == "cascade" {
			nodes, err := tx.ListNodesWithCapabilities(ctx)
			if err != nil {
				return nil, nil, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
			}
			nodes = shared.ApplyEffectiveNodeList(ctx, tx, nodes)
			if !s.hasHealthyExit(nodes, p.Protocol, user, accessible) {
				return nil, nil, httpapi.ErrF(http.StatusForbidden, "NODE_ACCESS_DENIED", "No accessible cascade exit is available")
			}
		}
	}
	if cascadeMode != "" {
		if opType != "rotate_profile" {
			return nil, nil, httpapi.BadRequest("cascade_mode is only supported for profile rotation")
		}
		if ae := cascade.ValidateRotateCascadeMode(p.Protocol, p.Route, cascadeMode); ae != nil {
			return nil, nil, ae
		}
		if cascadeMode == cascade.CascadeModeFull && !s.Cascade.NodeSupportsAWGCascadeModes(p.NodeID, now) {
			return nil, nil, httpapi.ErrF(http.StatusConflict, "CASCADE_UNAVAILABLE", "AWG cascade full mode is not available on selected node")
		}
	}
	switch p.Status {
	case "revoked":
		return nil, nil, httpapi.ErrF(http.StatusConflict, "CREDENTIAL_CONFLICT", "Profile is revoked")
	case "provisioning", "rotation_pending", "revocation_pending":
		return nil, nil, httpapi.ErrF(http.StatusConflict, "OPERATION_PENDING", "Another operation is in progress")
	case "failed":
		return nil, nil, httpapi.ErrF(http.StatusConflict, "CREDENTIAL_CONFLICT", "Profile is failed")
	}
	pending, err := tx.HasPendingOperation(ctx, p.ID)
	if err != nil {
		return nil, nil, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
	}
	if pending {
		return nil, nil, httpapi.ErrF(http.StatusConflict, "OPERATION_PENDING", "Another operation is in progress")
	}
	cred, err := tx.GetCredentialByProfileID(ctx, p.ID)
	if err != nil {
		return nil, nil, httpapi.ErrF(http.StatusConflict, "CREDENTIAL_CONFLICT", "Credential reference is missing")
	}
	opID := shared.NewID()
	payloadMap := map[string]any{
		"expected_revision": p.Revision,
		"reason":            reason,
		"protocol":          p.Protocol,
		"route":             p.Route,
		"node_id":           p.NodeID,
		"gate_revision":     cred.GateRevision,
	}
	if cascadeMode != "" {
		payloadMap["cascade_mode"] = cascadeMode
	}
	payload, _ := json.Marshal(payloadMap)
	actor := user.ID
	op := &store.Operation{
		ID: opID, IdempotencyKey: idemKey, ActorID: &actor, Type: opType,
		ProfileID: &p.ID, CredentialID: &p.CredentialID, NodeID: &p.NodeID, Protocol: &p.Protocol,
		PayloadJSON: string(payload), State: "pending", CreatedAt: now, UpdatedAt: now,
	}
	oldRev := p.Revision
	p.Status = pendingStatus
	p.Revision++
	p.UpdatedAt = now
	if err := tx.UpdateProfile(ctx, p, oldRev); err != nil {
		if errors.Is(err, store.ErrRevisionConflict) {
			return nil, nil, httpapi.ErrF(http.StatusConflict, "REVISION_CONFLICT", "Profile revision conflict")
		}
		return nil, nil, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
	}
	if err := tx.CreateOperation(ctx, op); err != nil {
		return nil, nil, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error")
	}
	return p, op, nil
}
