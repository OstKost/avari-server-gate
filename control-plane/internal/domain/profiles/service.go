package profiles

import (
	"context"
	"time"

	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/gate"
	"avari-control-plane/internal/httpapi"
)

// CascadeOps is the narrow cascade boundary needed by profile creation,
// outbox delivery and reconcile.
type CascadeOps interface {
	NodeSupportsAWGCascadeModes(nodeID string, now time.Time) bool
	SyncCascadeFromGate(ctx context.Context, protocol string, c gate.Cascade, now time.Time) error
}

// Service owns profile quotas, profile mutations, outbox operations and
// reconcile against Gate credentials.
type Service struct {
	*shared.Runtime
	Guard   shared.AuthGuard
	Cascade CascadeOps
}

func New(runtime *shared.Runtime, guard shared.AuthGuard, cascade CascadeOps) *Service {
	return &Service{Runtime: runtime, Guard: guard, Cascade: cascade}
}

func (s *Service) Register(rt *httpapi.Router) {
	rt.HandleFunc("GET /v1/profiles", s.handleListProfiles)
	rt.HandleFunc("POST /v1/profiles", s.handleCreateProfile)
	rt.HandleFunc("GET /v1/profiles/{profile_id}", s.handleGetProfile)
	rt.HandleFunc("POST /v1/profiles/{profile_id}/rotate", s.handleRotateProfile)
	rt.HandleFunc("POST /v1/profiles/{profile_id}/revoke", s.handleRevokeProfile)
	rt.HandleFunc("POST /v1/profiles/{profile_id}/secret", s.handleProfileSecret)
	rt.HandleFunc("GET /v1/operations/{operation_id}", s.handleGetOperation)
	rt.HandleFunc("GET /v1/admin/profiles", s.handleAdminListProfiles)
}
