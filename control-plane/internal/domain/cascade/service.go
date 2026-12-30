package cascade

import (
	"sync"

	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/httpapi"
)

const Quarter = quarter

// Computation is the availability projection returned by ComputeCascade.
type Computation = cascadeComputation

// Service owns cascade state, availability projection, node health polling
// and availability notification queuing.
type Service struct {
	*shared.Runtime
	Guard shared.AuthGuard

	gateCapsMu    sync.RWMutex
	gateCaps      map[string]gateCapabilityObservation
	matrixCascade map[string]matrixCascadeMetadata

	splitMu           sync.RWMutex
	splitObservations map[string]entrySplitObservation
}

func New(runtime *shared.Runtime, guard shared.AuthGuard) *Service {
	return &Service{
		Runtime:           runtime,
		Guard:             guard,
		gateCaps:          map[string]gateCapabilityObservation{},
		splitObservations: map[string]entrySplitObservation{},
	}
}

func (s *Service) Register(rt *httpapi.Router) {
	rt.HandleFunc("GET /v1/availability", s.handleAvailability)
	rt.HandleFunc("GET /v1/availability/history", s.handleAvailabilityHistory)
	rt.HandleFunc("GET /v1/public/topology", s.handlePublicTopology)
	rt.HandleFunc("GET /v1/me/availability-notifications", s.handleGetMyAvailabilityNotifications)
	rt.HandleFunc("PATCH /v1/me/availability-notifications", s.handleUpdateMyAvailabilityNotifications)
	rt.HandleFunc("GET /v1/admin/cascades", s.handleAdminGetCascades)
	rt.HandleFunc("POST /v1/admin/cascades/{protocol}/switch", s.handleAdminSwitchCascade)
}
