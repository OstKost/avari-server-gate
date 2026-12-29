package bot

import (
	"context"
	"net/http"
	"regexp"
	"time"

	"avari-control-plane/internal/domain/mcp"
	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
)

const (
	BotAPIKeyHeader      = botAPIKeyHeader
	TelegramUserIDHeader = telegramUserIDHeader
)

var (
	botSecretTokenRe         = regexp.MustCompile(`^[A-Za-z0-9_-]{20,128}$`)
	digitsRe                 = regexp.MustCompile(`^[0-9]{1,32}$`)
	availabilityCallbackIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)
)

const (
	availabilityFeedbackVoteWorks        = "works"
	availabilityFeedbackVoteNotWorks     = "not_works"
	availabilityNotificationClaimLease   = time.Minute
	defaultAvailabilityNotificationTries = 5
)

// AuthService is the narrow auth boundary used by bot delivery endpoints.
type AuthService interface {
	NotifyStepUpFailure(ctx context.Context, ch *store.StepUpChallenge, now time.Time)
	ExpireStepUpChallenges(ctx context.Context, now time.Time) error
}

// AdminService is the narrow admin boundary used by bot commands.
type AdminService interface {
	IssuePasswordResetCode(ctx context.Context, user *store.User, now time.Time) (string, time.Time, error)
	ApproveRegistration(ctx context.Context, r *http.Request, ac *shared.AuthContext, regID, note string, groupIDs []string) (int, map[string]any, string, *httpapi.Error)
	RejectRegistration(ctx context.Context, r *http.Request, ac *shared.AuthContext, regID, reason string) (int, map[string]any, string, *httpapi.Error)
}

// MCPService is the narrow MCP boundary used by bot confirmation endpoints.
type MCPService interface {
	Enabled() bool
	ActionJSON(x *store.MCPAction) map[string]any
	ApproveMCPActionForUser(ctx context.Context, r *http.Request, user *store.User, actionID, decidedBy string, now time.Time) (*mcp.ActionResult, *httpapi.Error)
	RejectMCPActionForUser(ctx context.Context, r *http.Request, user *store.User, actionID, decidedBy string, now time.Time) (*store.MCPAction, *httpapi.Error)
}

// Service owns the authenticated Telegram bot API surface and Telegram
// delivery outbox endpoints. It delegates domain decisions to narrow
// interfaces implemented by auth/admin/mcp services.
type Service struct {
	*shared.Runtime
	Auth  AuthService
	Admin AdminService
	MCP   MCPService
}

func New(runtime *shared.Runtime, authSvc AuthService, adminSvc AdminService, mcpSvc MCPService) *Service {
	return &Service{Runtime: runtime, Auth: authSvc, Admin: adminSvc, MCP: mcpSvc}
}

func (s *Service) Register(rt *httpapi.Router) {
	rt.HandleFunc("GET /v1/bot/admin/status", s.handleBotAdminStatus)
	rt.HandleFunc("GET /v1/bot/admin/registrations", s.handleBotAdminListRegistrations)
	rt.HandleFunc("GET /v1/bot/admin/groups", s.handleBotAdminListGroups)
	rt.HandleFunc("POST /v1/bot/admin/registrations/{registration_id}/approve", s.handleBotAdminApproveRegistration)
	rt.HandleFunc("POST /v1/bot/admin/registrations/{registration_id}/reject", s.handleBotAdminRejectRegistration)
	rt.HandleFunc("POST /v1/bot/admin/notifications/claim", s.handleBotAdminNotificationClaim)
	rt.HandleFunc("POST /v1/bot/admin/notifications/{notification_id}/sent", s.handleBotAdminNotificationSent)
	rt.HandleFunc("POST /v1/bot/admin/notifications/{notification_id}/failed", s.handleBotAdminNotificationFailed)
	rt.HandleFunc("POST /v1/bot/availability/notifications/claim", s.handleBotAvailabilityNotificationClaim)
	rt.HandleFunc("POST /v1/bot/availability/notifications/{notification_id}/sent", s.handleBotAvailabilityNotificationSent)
	rt.HandleFunc("POST /v1/bot/availability/notifications/{notification_id}/failed", s.handleBotAvailabilityNotificationFailed)
	rt.HandleFunc("POST /v1/bot/availability/feedback", s.handleBotAvailabilityFeedback)
	rt.HandleFunc("POST /v1/bot/admin/users/{user_id}/reset-code", s.handleBotAdminIssueResetCode)
	rt.HandleFunc("POST /v1/bot/telegram/link/claim", s.handleBotTelegramLinkClaim)
	rt.HandleFunc("POST /v1/bot/telegram/login/claim", s.handleBotTelegramLoginClaim)
	rt.HandleFunc("POST /v1/bot/telegram/login/cancel", s.handleBotTelegramLoginCancel)
	rt.HandleFunc("POST /v1/bot/recovery/claim", s.handleBotRecoveryClaim)
	rt.HandleFunc("POST /v1/bot/recovery/{notification_id}/sent", s.handleBotRecoverySent)
	rt.HandleFunc("POST /v1/bot/recovery/{notification_id}/failed", s.handleBotRecoveryFailed)
	rt.HandleFunc("POST /v1/bot/mcp/confirmations/claim", s.handleBotMCPConfirmationClaim)
	rt.HandleFunc("POST /v1/bot/mcp/confirmations/decision", s.handleBotMCPConfirmationDecision)
	rt.HandleFunc("POST /v1/bot/step-up/claim", s.handleBotStepUpClaim)
	rt.HandleFunc("POST /v1/bot/step-up/confirm", s.handleBotStepUpConfirm)
	rt.HandleFunc("POST /v1/bot/step-up/{notification_id}/sent", s.handleBotStepUpSent)
	rt.HandleFunc("POST /v1/bot/step-up/{notification_id}/failed", s.handleBotStepUpFailed)
	rt.HandleFunc("POST /v1/bot/message-actions/claim", s.handleBotMessageActionClaim)
	rt.HandleFunc("POST /v1/bot/message-actions/{action_id}/done", s.handleBotMessageActionDone)
	rt.HandleFunc("POST /v1/bot/message-actions/{action_id}/failed", s.handleBotMessageActionFailed)
}
