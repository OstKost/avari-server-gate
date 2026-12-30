package diagnostics

import (
	"context"
	"time"

	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
	"golang.org/x/sync/singleflight"
)

// ExternalProbeRequest mirrors the sensor contract payload for tests.
type ExternalProbeRequest = externalProbeRequest

func PortFromTarget(target string) (int, bool) { return portFromTarget(target) }

// CascadeHealth is the narrow boundary diagnostics needs from the cascade
// domain: refresh node health/probes and queue availability notifications.
type CascadeHealth interface {
	CheckNodeHealth(ctx context.Context, nw store.NodeWithCapabilities, now time.Time)
	EnqueueUserAvailabilityOutage(ctx context.Context, node store.Node, diag *store.NodeDiagnostic, now time.Time) (*store.AvailabilityEvent, int)
	EnqueueUserAvailabilityRecovery(ctx context.Context, node store.Node, now time.Time) (*store.AvailabilityEvent, int)
}

// Service owns active node probes, DPI/block classification, diagnostic
// history/status and effective health summaries.
type Service struct {
	*shared.Runtime
	Guard       shared.AuthGuard
	Prober      func() DiagnosticProber
	Cascade     CascadeHealth
	Notifier    shared.AdminNotifier
	rechecks    healthRechecks
	matrixRuns  singleflight.Group
	matrixSlots chan struct{}
}

func New(runtime *shared.Runtime, guard shared.AuthGuard, prober func() DiagnosticProber) *Service {
	return &Service{
		Runtime: runtime, Guard: guard, Prober: prober,
		rechecks:    healthRechecks{pending: make(chan healthRecheck, 64), latest: make(map[string]healthRecheck)},
		matrixSlots: make(chan struct{}, min(8, positiveInt(runtime.Cfg.Diagnostics.HealthParallelism, 3))),
	}
}

func (s *Service) prober() DiagnosticProber {
	if s.Prober == nil {
		return nil
	}
	return s.Prober()
}

func (s *Service) Register(rt *httpapi.Router) {
	rt.HandleFunc("GET /v1/admin/nodes/{node_id}/diagnostics", s.handleAdminGetNodeDiagnostics)
	rt.HandleFunc("POST /v1/admin/nodes/{node_id}/diagnostics/recheck", s.handleAdminRecheckNodeDiagnostics)
	rt.HandleFunc("GET /v1/admin/diagnostics", s.handleAdminGetDiagnosticsStatus)
	rt.HandleFunc("GET /v1/admin/health", s.handleHealthMatrix)
	rt.HandleFunc("GET /v1/admin/health/shadow-report", s.handleHealthMatrixShadow)
	rt.HandleFunc("GET /v1/admin/nodes/{node_id}/health", s.handleHealthMatrixNode)
	rt.HandleFunc("POST /v1/admin/nodes/{node_id}/health/recheck", s.handleHealthMatrixRecheck)
}
