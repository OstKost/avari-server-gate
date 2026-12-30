// Package app is the Control Plane composition root. Transport lives in
// internal/httpapi, bounded-context handlers/services live in internal/domain/*
// and this package only wires dependencies, lifecycle adapters and the legacy
// package surface used by existing CP tests and command wiring.
package app

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	authcore "avari-control-plane/internal/auth"
	"avari-control-plane/internal/config"
	"avari-control-plane/internal/cpsec"
	"avari-control-plane/internal/domain/admin"
	authdomain "avari-control-plane/internal/domain/auth"
	"avari-control-plane/internal/domain/billing"
	"avari-control-plane/internal/domain/bot"
	"avari-control-plane/internal/domain/cascade"
	"avari-control-plane/internal/domain/diagnostics"
	"avari-control-plane/internal/domain/mcp"
	"avari-control-plane/internal/domain/profiles"
	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/gate"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
)

type App struct {
	Cfg      *config.Config
	Store    store.Store
	Gate     *gate.Client
	Cipher   *cpsec.TokenCipher
	JWT      *authcore.JWT
	Notifier shared.Notifier
	Log      *slog.Logger

	// DiagnosticProber performs active node availability probes. Tests replace
	// it with a deterministic implementation through the provider closure
	// wired into the diagnostics domain.
	DiagnosticProber diagnostics.DiagnosticProber

	Now        func() time.Time
	Argon2     cpsec.Argon2Params
	MCPExports *mcp.MCPExportStore

	runtime     *shared.Runtime
	authSvc     *authdomain.Service
	profilesSvc *profiles.Service
	billingSvc  *billing.Service
	diagSvc     *diagnostics.Service
	cascadeSvc  *cascade.Service
	adminSvc    *admin.Service
	mcpSvc      *mcp.Service
	botSvc      *bot.Service

	handler http.Handler
}

// New creates the Control Plane application and wires transport + domains.
func New(cfg *config.Config, st store.Store, cipher *cpsec.TokenCipher, jwtSvc *authcore.JWT, notifier shared.Notifier, logger *slog.Logger) *App {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if notifier == nil {
		notifier = shared.NoopNotifier{}
	}
	var gc *gate.Client
	if cipher != nil {
		connectTimeout := time.Duration(cfg.Gate.ConnectTimeoutMS) * time.Millisecond
		httpT := &gate.HTTPTransport{MaxBytes: cfg.Gate.ResponseMaxBytes}
		sshT := gate.NewSSHTransport(cfg.Gate.RemoteAddr, connectTimeout, cfg.Gate.ResponseMaxBytes)
		if cfg.Gate.UseJumpFallback {
			if jd := newJumpDialer(cfg.SSHJump); jd != nil {
				sshT = gate.NewSSHTransportWithFallback(cfg.Gate.RemoteAddr, connectTimeout, cfg.Gate.ResponseMaxBytes, jd)
			}
		}
		tr := &hybridTransport{http: httpT, ssh: sshT}
		gc = gate.NewClient(tr, gate.Options{
			RequestTimeout:       time.Duration(cfg.Gate.RequestTimeoutMS) * time.Millisecond,
			SecretTimeout:        time.Duration(cfg.Gate.SecretTimeoutMS) * time.Millisecond,
			MaxConcurrency:       cfg.Gate.MaxConcurrency,
			BreakerFailureThresh: cfg.Gate.BreakerFailureThresh,
			BreakerSuccessThresh: cfg.Gate.BreakerSuccessThresh,
			BreakerCooldown:      time.Duration(cfg.Gate.BreakerCooldownSeconds) * time.Second,
		}, nil)
	}
	a := &App{
		Cfg:      cfg,
		Store:    st,
		Gate:     gc,
		Cipher:   cipher,
		JWT:      jwtSvc,
		Notifier: notifier,
		Log:      logger,
		Now:      func() time.Time { return time.Now().UTC() },
		Argon2: cpsec.Argon2Params{
			Memory:      cfg.Argon2.MemoryKiB,
			Iterations:  cfg.Argon2.Iterations,
			Parallelism: cfg.Argon2.Parallelism,
			SaltLength:  16,
			KeyLength:   32,
		},
	}
	a.DiagnosticProber = diagnostics.NewDefaultDiagnosticProber(cfg.Diagnostics)
	if cfg.Diagnostics.ProbeFallback.Enabled {
		if jd := newJumpDialer(cfg.SSHJump); jd != nil {
			a.DiagnosticProber = diagnostics.NewDefaultDiagnosticProberWithFallback(cfg.Diagnostics, jd)
		}
	}

	deps := shared.NewDeps(cfg, st, cipher, jwtSvc, notifier, logger)
	deps.StoreProvider = func() store.Store { return a.Store }
	deps.Argon2Provider = func() cpsec.Argon2Params { return a.Argon2 }
	deps.Gate = gc
	deps.Clock = func() time.Time { return a.Now() }
	deps.Limiter = httpapi.NewRateLimiter(func() time.Time { return a.Now() })
	deps.Origins = httpapi.NewOriginPolicy(cfg.AllowedOrigins)
	deps.Argon2 = a.Argon2
	deps.WorkerID = "worker-" + uuid.NewString()
	rt := shared.NewRuntime(deps)
	a.runtime = rt

	a.authSvc = authdomain.New(rt)
	a.cascadeSvc = cascade.New(rt, a.authSvc)
	a.profilesSvc = profiles.New(rt, a.authSvc, a.cascadeSvc)
	a.billingSvc = billing.New(rt, a.authSvc)
	a.diagSvc = diagnostics.New(rt, a.authSvc, func() diagnostics.DiagnosticProber { return a.DiagnosticProber })
	a.diagSvc.Cascade = a.cascadeSvc
	a.adminSvc = admin.New(rt, a.authSvc, a.profilesSvc)
	a.diagSvc.Notifier = a.adminSvc
	a.authSvc.Admin = a.adminSvc
	a.MCPExports = mcp.NewDefaultMCPExportStore()
	a.mcpSvc = mcp.New(rt, a.authSvc, a.profilesSvc, a.cascadeSvc, a.MCPExports)
	a.mcpSvc.ExportProvider = func() *mcp.MCPExportStore { return a.MCPExports }
	a.botSvc = bot.New(rt, a.authSvc, a.adminSvc, a.mcpSvc)
	a.authSvc.Recovery = a.botSvc

	rt.Serializer.EffectiveCascadeMode = cascade.EffectiveCascadeMode
	rt.Serializer.DiagnosticsSummary = func(ctx context.Context, node store.Node) any {
		return a.diagSvc.SummaryFor(ctx, node)
	}

	a.handler = a.routes()
	return a
}

// newJumpDialer создаёт jump dialer только при полном наборе обязательных
// полей (host/key_file/host_key_pin). Неполный конфиг = fallback выключен.
func newJumpDialer(cfg config.SSHJumpConfig) *gate.JumpDialer {
	if strings.TrimSpace(cfg.Host) == "" || strings.TrimSpace(cfg.KeyFile) == "" || strings.TrimSpace(cfg.HostKeyPin) == "" {
		return nil
	}
	return gate.NewJumpDialer(gate.JumpConfig{
		Host: cfg.Host, Port: cfg.Port, User: cfg.User, KeyFile: cfg.KeyFile,
		HostKeyPin: cfg.HostKeyPin, ConnectTimeout: time.Duration(cfg.ConnectTimeoutMS) * time.Millisecond,
	})
}

// hybridTransport uses HTTP for nodes with an explicit gate_url (fake/dev) and
// SSH otherwise.
type hybridTransport struct {
	http *gate.HTTPTransport
	ssh  *gate.SSHTransport
}

func (h *hybridTransport) Do(ctx context.Context, node gate.NodeEndpoint, method, path string, body []byte) (*http.Response, []byte, error) {
	if node.GateURL != "" {
		return h.http.Do(ctx, node, method, path, body)
	}
	return h.ssh.Do(ctx, node, method, path, body)
}

func (h *hybridTransport) Close(nodeID string) {
	h.http.Close(nodeID)
	h.ssh.Close(nodeID)
}

// SeedNode creates or updates a node idempotently by slug.
func (a *App) SeedNode(ctx context.Context, n *store.Node, token string, caps []store.NodeCapability) (*store.Node, error) {
	return a.runtime.SeedNode(ctx, n, token, caps)
}

// Endpoint decrypts a node Gate token and returns connection parameters.
func (a *App) Endpoint(ctx context.Context, n *store.Node) (gate.NodeEndpoint, error) {
	return a.runtime.Endpoint(ctx, n)
}

// Lifecycle/background adapters keep cmd and internal/background bound to the
// existing App surface while actual domain logic lives in internal/domain/*.
func (a *App) ProcessOnce(ctx context.Context) (int, error) {
	return a.profilesSvc.ProcessOnce(ctx)
}

func (a *App) ReconcileOnce(ctx context.Context) (int, error) {
	return a.profilesSvc.ReconcileOnce(ctx)
}

func (a *App) HealthCheckOnce(ctx context.Context) (int, error) {
	return a.cascadeSvc.HealthCheckOnce(ctx)
}

func (a *App) RecordAvailability(ctx context.Context, slot int64) error {
	return a.cascadeSvc.RecordAvailability(ctx, slot)
}

func (a *App) RunNodeDiagnostics(ctx context.Context, nodeID, source string, refreshGate bool) (*store.NodeDiagnostic, error) {
	return a.diagSvc.RunNodeDiagnostics(ctx, nodeID, source, refreshGate)
}

func (a *App) RunDiagnosticsOnce(ctx context.Context) (int, error) {
	return a.diagSvc.RunDiagnosticsOnce(ctx)
}

func (a *App) RunHealthRechecks(ctx context.Context) {
	a.diagSvc.RunHealthRechecks(ctx)
}

func (a *App) RunHealthMatrixOnce(ctx context.Context) (int, error) {
	return a.diagSvc.RunHealthMatrixOnce(ctx)
}

func (a *App) RunBillingOnce(ctx context.Context, now time.Time) (BillingRunResult, error) {
	return a.billingSvc.RunBillingOnce(ctx, now)
}

func (a *App) PollUsageOnce(ctx context.Context, now time.Time) (int, error) {
	return a.billingSvc.PollUsageOnce(ctx, now)
}

func (a *App) ExpireMCPActionsOnce(ctx context.Context) error {
	return a.mcpSvc.ExpireMCPActionsOnce(ctx)
}

func (a *App) ExpireStepUpOnce(ctx context.Context) error {
	return a.authSvc.ExpireStepUpOnce(ctx)
}
