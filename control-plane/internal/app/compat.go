package app

import (
	"context"
	"net/http"
	"time"

	"avari-control-plane/internal/background"
	"avari-control-plane/internal/config"
	"avari-control-plane/internal/cpsec"
	authdomain "avari-control-plane/internal/domain/auth"
	"avari-control-plane/internal/domain/billing"
	"avari-control-plane/internal/domain/bot"
	"avari-control-plane/internal/domain/cascade"
	"avari-control-plane/internal/domain/diagnostics"
	"avari-control-plane/internal/domain/mcp"
	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
)

// Compatibility aliases keep existing in-package CP tests and command wiring
// source-compatible after moving implementations into bounded-context packages.
type Notifier = shared.Notifier
type NoopNotifier = shared.NoopNotifier
type TelegramBotNotifier = bot.TelegramBotNotifier
type BillingRunResult = background.BillingRunResult
type MCPExportStore = mcp.MCPExportStore
type MCPExportArtifact = mcp.MCPExportArtifact
type MCPExportMeta = mcp.MCPExportMeta
type DiagnosticProber = diagnostics.DiagnosticProber
type DiagnosticTarget = diagnostics.DiagnosticTarget
type ProbeCheck = diagnostics.ProbeCheck
type MitaStatus = diagnostics.MitaStatus
type NetworkDiagnosticProber = diagnostics.NetworkDiagnosticProber
type authContext = shared.AuthContext
type auditMeta = shared.AuditMeta
type apiError = httpapi.Error
type adminNotificationInput = shared.AdminNotificationInput
type externalProbeRequest = diagnostics.ExternalProbeRequest

const (
	refreshCookieName = "avari_refresh"
	csrfCookieName    = httpapi.CSRFCookieName

	adminNotifRegistrationNew           = shared.AdminNotifRegistrationNew
	adminNotifPasswordResetRequest      = shared.AdminNotifPasswordResetRequest
	adminNotifPasswordResetOTP          = shared.AdminNotifPasswordResetOTP
	adminNotifRecoveryOTPSent           = shared.AdminNotifRecoveryOTPSent
	adminNotifNodeUnavailable           = shared.AdminNotifNodeUnavailable
	adminNotifNodeRecovered             = shared.AdminNotifNodeRecovered
	adminNotifCabinetFirstVisit         = shared.AdminNotifCabinetFirstVisit
	adminNotifTMAFirstVisit             = shared.AdminNotifTMAFirstVisit
	adminNotificationAADPrefix          = "telegram_admin_notification:"
	defaultAdminNotificationLifetime    = shared.DefaultAdminNotificationLifetime
	availabilityFeedbackWindow          = shared.AvailabilityFeedbackWindow
	availabilityFeedbackKindUnavailable = shared.AdminNotifNodeUnavailable
	availabilityFeedbackKindRecovered   = shared.AdminNotifNodeRecovered
	botAPIKeyHeader                     = bot.BotAPIKeyHeader
	telegramUserIDHeader                = bot.TelegramUserIDHeader
	quarter                             = cascade.Quarter
	stepUpMaxAttempts                   = authdomain.StepUpMaxAttempts
)

func NewTelegramBotNotifier(token string) *TelegramBotNotifier {
	return bot.NewTelegramBotNotifier(token)
}

func NewDefaultDiagnosticProber(cfg config.DiagnosticsConfig) *NetworkDiagnosticProber {
	return diagnostics.NewDefaultDiagnosticProber(cfg)
}

func NewDefaultDiagnosticProberWithFallback(cfg config.DiagnosticsConfig, fallback diagnostics.TCPDialer) *NetworkDiagnosticProber {
	return diagnostics.NewDefaultDiagnosticProberWithFallback(cfg, fallback)
}

func NewMCPExportStore(ttl time.Duration, max int) *MCPExportStore {
	return mcp.NewMCPExportStore(ttl, max)
}

func NewDefaultMCPExportStore() *MCPExportStore { return mcp.NewDefaultMCPExportStore() }

func ClassifyNodeDiagnostic(gateHealthy bool, checks []ProbeCheck) (verdict, blockType, confidence, summary string) {
	return diagnostics.ClassifyNodeDiagnostic(gateHealthy, checks)
}

func DecodeProbeChecks(raw string) []ProbeCheck { return diagnostics.DecodeProbeChecks(raw) }
func portFromTarget(target string) (int, bool)  { return diagnostics.PortFromTarget(target) }
func tcpPortsForTarget(cfgPorts []int, probePorts *[]int, skipPorts []int) []int {
	return diagnostics.TCPPortsForTarget(cfgPorts, probePorts, skipPorts)
}
func decodeProbeChecks(raw string) []ProbeCheck { return diagnostics.DecodeProbeChecks(raw) }
func effectiveHealthFor(node store.Node, d *store.NodeDiagnostic) string {
	return shared.EffectiveHealthFor(node, d)
}
func effectiveCheckedAt(node store.Node, d *store.NodeDiagnostic) *time.Time {
	return shared.EffectiveCheckedAt(node, d)
}
func nodeHealthUsable(health string) bool { return shared.NodeHealthUsable(health) }
func applyEffectiveNodeList(ctx context.Context, st store.Store, nodes []store.NodeWithCapabilities) []store.NodeWithCapabilities {
	return shared.ApplyEffectiveNodeList(ctx, st, nodes)
}

func (a *App) now() time.Time                  { return a.Now().UTC() }
func (a *App) argonParams() cpsec.Argon2Params { return a.Argon2 }
func (a *App) stepUpCodeHash(challengeID, code string) string {
	return a.authSvc.StepUpCodeHash(challengeID, code)
}
func (a *App) availabilityAffectedCounts(ctx context.Context, node store.Node, recipients []store.AvailabilityRecipient) map[string]int {
	return a.cascadeSvc.AvailabilityAffectedCounts(ctx, node, recipients)
}
func (a *App) recordAvailability(ctx context.Context, slot int64) error {
	return a.cascadeSvc.RecordAvailability(ctx, slot)
}
func (a *App) handleGateFailure(ctx context.Context, node *store.Node, err error, action string) {
	a.profilesSvc.HandleGateFailure(ctx, node, err, action)
}

func newID() string                                           { return shared.NewID() }
func clientIP(r *http.Request) string                         { return httpapi.ClientIP(r) }
func (a *App) originAllowed(origin string) bool               { return a.runtime.Origins.Allowed(origin) }
func errf(status int, code, msg string) *apiError             { return httpapi.ErrF(status, code, msg) }
func badRequest(msg string) *apiError                         { return httpapi.BadRequest(msg) }
func errNotFound(code string) *apiError                       { return httpapi.ErrNotFound(code) }
func rateError(retry int) *apiError                           { return httpapi.RateError(retry) }
func requestIDFrom(ctx context.Context) string                { return httpapi.RequestIDFrom(ctx) }
func auditJSON(e *store.AuditEvent) map[string]any            { return shared.AuditJSON(e) }
func operationJSON(op *store.Operation) map[string]any        { return shared.OperationJSON(op) }
func registrationJSON(reg *store.Registration) map[string]any { return shared.RegistrationJSON(reg) }
func passkeyJSON(p *store.Passkey) map[string]any             { return shared.PasskeyJSON(p) }
func fmtTS(t time.Time) string                                { return shared.FmtTS(t) }
func fmtTSP(t *time.Time) any                                 { return shared.FmtTSP(t) }
func strPtrVal(p *string) any                                 { return shared.StrPtrVal(p) }
func nilIfEmpty(s string) any                                 { return shared.NilIfEmpty(s) }
func parseTimeValue(s string) (time.Time, error)              { return shared.ParseTimeValue(s) }
func maxCredentialsFor(protocol string, cap store.NodeCapability) int {
	return shared.MaxCredentialsFor(protocol, cap)
}
func parseLimit(s string, def int) int                    { return shared.ParseLimit(s, def) }
func deriveBotAPIKey(token string) string                 { return bot.DeriveBotAPIKey(token) }
func billingPeriodFor(t time.Time) string                 { return billing.PeriodFor(t) }
func billingDateFor(t time.Time) string                   { return billing.DateFor(t) }
func billingDaysInMonth(period string) int                { return billing.DaysInMonth(period) }
func billingPrevPeriod(period string) string              { return billing.PrevPeriod(period) }
func billingPeriodRange(period string) (string, string)   { return billing.PeriodRange(period) }
func planDailyAmount(p *store.BillingPlan, day int) int64 { return billing.PlanDailyAmount(p, day) }
func maxInt(a, b int) int                                 { return billing.MaxInt(a, b) }
func validCascadeMode(mode string) bool                   { return cascade.ValidCascadeMode(mode) }
