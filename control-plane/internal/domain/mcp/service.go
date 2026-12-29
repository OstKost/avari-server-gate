package mcp

import (
	"context"
	"time"

	"avari-control-plane/internal/domain/cascade"
	"avari-control-plane/internal/domain/profiles"
	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
)

// ProfileOps is the narrow profile boundary needed by MCP actions.
type ProfileOps interface {
	CreateProfileTx(ctx context.Context, tx store.Store, user *store.User, req profiles.CreateProfileInput, idemKey string, now time.Time) (*store.Profile, *store.Operation, *httpapi.Error)
	ProfileMutationTx(ctx context.Context, tx store.Store, user *store.User, profileID, opType, pendingStatus, reason, idemKey, cascadeMode string, expectedRevision int64, now time.Time) (*store.Profile, *store.Operation, *httpapi.Error)
	HandleGateFailure(ctx context.Context, node *store.Node, err error, action string)
}

// CascadeAvailability is the narrow cascade boundary used by MCP availability
// and agent endpoints.
type CascadeAvailability interface {
	ComputeCascade(ctx context.Context, protocol string, nodes []store.NodeWithCapabilities, state *store.CascadeState, allowAdminOnly bool, now time.Time) cascade.Computation
	DirectAvailability(protocol string, nodes []store.NodeWithCapabilities, allowAdminOnly bool) map[string]any
}

// Service owns MCP tokens, pending actions, export artifacts, the loopback
// agent API and MCP admin overview.
type Service struct {
	*shared.Runtime
	Guard          shared.AuthGuard
	Profiles       ProfileOps
	Cascade        CascadeAvailability
	MCPExports     *MCPExportStore
	ExportProvider func() *MCPExportStore
}

func New(runtime *shared.Runtime, guard shared.AuthGuard, profiles ProfileOps, cascade CascadeAvailability, exports *MCPExportStore) *Service {
	return &Service{Runtime: runtime, Guard: guard, Profiles: profiles, Cascade: cascade, MCPExports: exports}
}

func (s *Service) exports() *MCPExportStore {
	if s.ExportProvider != nil {
		return s.ExportProvider()
	}
	return s.MCPExports
}

// CurrentExports exposes the active export store for composition/test wiring.
func (s *Service) CurrentExports() *MCPExportStore { return s.exports() }

func (s *Service) Register(rt *httpapi.Router) {
	rt.HandleFunc("GET /v1/me/mcp/tokens", s.handleListMCPTokens)
	rt.HandleFunc("POST /v1/me/mcp/tokens", s.handleCreateMCPToken)
	rt.HandleFunc("DELETE /v1/me/mcp/tokens/{token_id}", s.handleRevokeMCPToken)
	rt.HandleFunc("GET /v1/me/mcp/actions", s.handleListMCPActions)
	rt.HandleFunc("POST /v1/me/mcp/actions/{action_id}/approve", s.handleApproveMCPAction)
	rt.HandleFunc("POST /v1/me/mcp/actions/{action_id}/reject", s.handleRejectMCPAction)

	rt.HandleFunc("GET /agent/v1/me", s.handleAgentMe)
	rt.HandleFunc("GET /agent/v1/profiles", s.handleAgentListProfiles)
	rt.HandleFunc("GET /agent/v1/availability", s.handleAgentAvailability)
	rt.HandleFunc("GET /agent/v1/operations/{operation_id}", s.handleAgentGetOperation)
	rt.HandleFunc("POST /agent/v1/actions/create-profile", s.handleAgentCreateProfileAction)
	rt.HandleFunc("POST /agent/v1/actions/rotate-profile", s.handleAgentProfileAction("prepare_rotate_profile"))
	rt.HandleFunc("POST /agent/v1/actions/revoke-profile", s.handleAgentProfileAction("prepare_revoke_profile"))
	rt.HandleFunc("POST /agent/v1/actions/export-profile", s.handleAgentProfileAction("prepare_export_profile"))
	rt.HandleFunc("GET /agent/v1/actions/{action_id}", s.handleAgentGetAction)
	rt.HandleFunc("GET /agent/v1/exports", s.handleAgentListExports)
	rt.HandleFunc("GET /agent/v1/exports/{artifact_id}", s.handleAgentConsumeExport)
	rt.HandleFunc("GET /agent/v1/admin/overview", s.handleAgentAdminOverview)
	rt.HandleFunc("GET /agent/v1/admin/users", s.handleAgentAdminUsers)
	rt.HandleFunc("GET /agent/v1/admin/nodes", s.handleAgentAdminNodes)
	rt.HandleFunc("GET /agent/v1/admin/operations", s.handleAgentAdminOperations)

	rt.HandleFunc("GET /v1/admin/mcp/overview", s.handleAdminMCPOverview)
	rt.HandleFunc("POST /v1/admin/mcp/tokens/{token_id}/revoke", s.handleAdminRevokeMCPToken)
}
