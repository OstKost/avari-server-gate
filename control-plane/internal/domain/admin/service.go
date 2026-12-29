package admin

import (
	"context"
	"time"

	"avari-control-plane/internal/domain/profiles"
	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
)

// ProfileCreator is the narrow profile boundary used by registration approval
// bootstrap.
type ProfileCreator interface {
	CreateProfileTx(ctx context.Context, tx store.Store, user *store.User, req profiles.CreateProfileInput, idemKey string, now time.Time) (*store.Profile, *store.Operation, *httpapi.Error)
}

// Service owns registrations, users, nodes, audit, admin notifications and
// admin/user notification feeds.
type Service struct {
	*shared.Runtime
	Guard    shared.AuthGuard
	Profiles ProfileCreator
}

func New(runtime *shared.Runtime, guard shared.AuthGuard, profiles ProfileCreator) *Service {
	return &Service{Runtime: runtime, Guard: guard, Profiles: profiles}
}

func (s *Service) Register(rt *httpapi.Router) {
	rt.HandleFunc("GET /v1/admin/notifications", s.handleGetAdminNotifications)
	rt.HandleFunc("GET /v1/me/notifications", s.handleGetMyNotifications)
	rt.HandleFunc("GET /v1/admin/registrations", s.handleAdminListRegistrations)
	rt.HandleFunc("POST /v1/admin/registrations/{registration_id}/approve", s.handleAdminApproveRegistration)
	rt.HandleFunc("POST /v1/admin/registrations/{registration_id}/bootstrap", s.handleAdminBootstrapRegistration)
	rt.HandleFunc("POST /v1/admin/registrations/{registration_id}/reject", s.handleAdminRejectRegistration)
	rt.HandleFunc("GET /v1/admin/users", s.handleAdminListUsers)
	rt.HandleFunc("GET /v1/admin/groups", s.handleAdminListGroups)
	rt.HandleFunc("POST /v1/admin/groups", s.handleAdminCreateGroup)
	rt.HandleFunc("GET /v1/admin/groups/{group_id}", s.handleAdminGetGroup)
	rt.HandleFunc("PATCH /v1/admin/groups/{group_id}", s.handleAdminUpdateGroup)
	rt.HandleFunc("DELETE /v1/admin/groups/{group_id}", s.handleAdminDeleteGroup)
	rt.HandleFunc("PUT /v1/admin/users/{user_id}/groups", s.handleAdminSetUserGroups)
	rt.HandleFunc("GET /v1/admin/users/{user_id}", s.handleAdminGetUser)
	rt.HandleFunc("PATCH /v1/admin/users/{user_id}", s.handleAdminUpdateUser)
	rt.HandleFunc("POST /v1/admin/users/{user_id}/reset-code", s.handleAdminIssueRecoveryCode)
	rt.HandleFunc("POST /v1/admin/users/{user_id}/revoke-sessions", s.handleAdminRevokeUserSessions)
	rt.HandleFunc("GET /v1/admin/nodes", s.handleAdminListNodes)
	rt.HandleFunc("GET /v1/admin/nodes/{node_id}", s.handleAdminGetNode)
	rt.HandleFunc("PATCH /v1/admin/nodes/{node_id}", s.handleAdminUpdateNode)
	rt.HandleFunc("PUT /v1/admin/nodes/{node_id}/capabilities", s.handleAdminPutCapabilities)
	rt.HandleFunc("GET /v1/admin/operations", s.handleAdminListOperations)
	rt.HandleFunc("GET /v1/admin/audit", s.handleAdminListAudit)
}
