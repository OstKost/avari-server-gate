package store

import (
	"context"
	"time"
)

// LifecycleStore owns schema migration, transactions and shutdown of the
// repository. WithTx preserves its callback contract and passes the same
// composite Store so existing transactional code continues to work unchanged.
type LifecycleStore interface {
	Migrate(ctx context.Context) error
	WithTx(ctx context.Context, fn func(tx Store) error) error
	Close() error
}

// UserStore owns user accounts and Telegram link state.
type UserStore interface {
	RegisterUser(ctx context.Context, u *User, reg *Registration) error
	CreateUser(ctx context.Context, u *User) error
	GetUserByID(ctx context.Context, id string) (*User, error)
	GetUserByLogin(ctx context.Context, login string) (*User, error)
	GetUserByTelegramID(ctx context.Context, tgID string) (*User, error)
	UpdateUser(ctx context.Context, u *User, expectedRevision int64) error
	UpdateUserLogin(ctx context.Context, id string, at time.Time) error
	MarkUserFirstVisit(ctx context.Context, userID, surface string, at time.Time) (bool, error)
	LinkTelegram(ctx context.Context, userID, tgID, username string, at time.Time) error
	UnlinkTelegram(ctx context.Context, userID string, now time.Time) error
	CountUsers(ctx context.Context) (int, error)
	ListUsers(ctx context.Context, f UserFilter) ([]User, string, error)
}

// RegistrationStore owns registration requests and bootstrap progress.
type RegistrationStore interface {
	GetRegistration(ctx context.Context, id string) (*Registration, error)
	GetRegistrationByUserID(ctx context.Context, userID string) (*Registration, error)
	ListRegistrations(ctx context.Context, status, query, cursor string, limit int) ([]Registration, string, error)
	CountPendingRegistrations(ctx context.Context) (int, error)
	DecideRegistration(ctx context.Context, id string, approve bool, reason, adminID string, now time.Time) (*Registration, error)
	UpdateRegistrationBootstrap(ctx context.Context, id, status, profileID, operationID, reason string, now time.Time) error
}

// PasskeyStore owns WebAuthn credentials and their challenges.
type PasskeyStore interface {
	CreatePasskey(ctx context.Context, p *Passkey) error
	ListPasskeys(ctx context.Context, userID string) ([]Passkey, error)
	CountPasskeys(ctx context.Context, userID string) (int, error)
	GetPasskeyByCredentialID(ctx context.Context, credID string) (*Passkey, error)
	GetPasskeyByID(ctx context.Context, id string) (*Passkey, error)
	UpdatePasskeyUsage(ctx context.Context, id string, signCount int64, at time.Time) error
	DeletePasskey(ctx context.Context, userID, id string) (bool, error)
	CreatePasskeyChallenge(ctx context.Context, c *PasskeyChallenge) error
	GetPasskeyChallenge(ctx context.Context, id string) (*PasskeyChallenge, error)
	MarkPasskeyChallengeUsed(ctx context.Context, id string, now time.Time) (bool, error)
}

// SessionStore owns sessions and refresh token families.
type SessionStore interface {
	CreateSessionWithRefresh(ctx context.Context, s *Session, rt *RefreshToken) error
	GetSession(ctx context.Context, id string) (*Session, error)
	GetRefreshToken(ctx context.Context, jtiHash string) (*RefreshToken, error)
	MarkRefreshTokenUsed(ctx context.Context, jtiHash string, now time.Time) (bool, error)
	CreateRefreshToken(ctx context.Context, rt *RefreshToken) error
	RevokeSessionFamily(ctx context.Context, sessionID string, at time.Time) (int, error)
	RevokeFamily(ctx context.Context, familyID string, at time.Time) (int, error)
	RevokeAllUserSessions(ctx context.Context, userID string, at time.Time) (int, error)
	UpdateSessionAuthTime(ctx context.Context, sessionID string, at time.Time) error
	UpdateSessionCSRF(ctx context.Context, sessionID, csrfHash string) error
	CountActiveSessions(ctx context.Context, userID string, now time.Time) (int, error)
}

// AuthCodeStore owns one-time codes and Telegram initData replay protection.
type AuthCodeStore interface {
	CreateOneTimeCode(ctx context.Context, c *OneTimeCode) error
	InvalidateOneTimeCodes(ctx context.Context, userID, purpose string, now time.Time) error
	ConsumeOneTimeCode(ctx context.Context, userID, purpose, codeHash string, now time.Time) (bool, error)
	ConsumeOneTimeCodeAnyUser(ctx context.Context, purpose, codeHash string, now time.Time) (*OneTimeCode, bool, error)
	UseInitData(ctx context.Context, hash string, expiresAt, now time.Time) (reused bool, err error)
}

// RecoveryStore owns password recovery requests and the Telegram OTP outbox.
type RecoveryStore interface {
	CreateRecoveryRequest(ctx context.Context, r *RecoveryRequest) error
	ResolvePendingRecoveryRequests(ctx context.Context, userID string, now time.Time) error
	CreateRecoveryOutbox(ctx context.Context, item *RecoveryOutbox) error
	ClaimRecoveryOutbox(ctx context.Context, now time.Time, lease time.Duration) (*RecoveryOutbox, error)
	AckRecoveryOutbox(ctx context.Context, id string, now time.Time) (bool, error)
	FailRecoveryOutbox(ctx context.Context, id string, now time.Time, maxAttempts int) (bool, error)
}

// StepUpStore owns step-up challenges, their Telegram delivery outbox and bot
// message actions.
type StepUpStore interface {
	CreateStepUpChallenge(ctx context.Context, c *StepUpChallenge) error
	GetStepUpChallenge(ctx context.Context, id string) (*StepUpChallenge, error)
	ListPendingStepUpChallenges(ctx context.Context, userID, sessionID string) ([]StepUpChallenge, error)
	ConfirmStepUpChallenge(ctx context.Context, id string, now time.Time) (bool, error)
	ConsumeStepUpChallenge(ctx context.Context, id string, requireConfirmed bool, now time.Time) (time.Time, bool, error)
	RecordStepUpFailure(ctx context.Context, id string, now time.Time, maxAttempts int) (attempts int, failed bool, updated bool, err error)
	FailStepUpChallenge(ctx context.Context, id, reason string, now time.Time) (bool, error)
	CancelStepUpChallenge(ctx context.Context, id, reason string, now time.Time) (bool, error)
	ExpireStepUpChallenges(ctx context.Context, now time.Time) ([]StepUpChallenge, error)
	UpdateStepUpMessage(ctx context.Context, id, chatID, messageID string) error

	CreateStepUpOutbox(ctx context.Context, item *StepUpOutbox) error
	DeleteStepUpOutboxByChallenge(ctx context.Context, challengeID string) error
	ClaimStepUpOutbox(ctx context.Context, now time.Time, lease time.Duration) (*StepUpOutbox, error)
	AckStepUpOutbox(ctx context.Context, id, messageID string, now time.Time) (bool, error)
	FailStepUpOutbox(ctx context.Context, id string, now time.Time, maxAttempts int) (finalFailure bool, ok bool, err error)

	CreateTelegramMessageAction(ctx context.Context, a *TelegramMessageAction) error
	ClaimTelegramMessageAction(ctx context.Context, now time.Time, lease time.Duration) (*TelegramMessageAction, error)
	AckTelegramMessageAction(ctx context.Context, id string, now time.Time) (bool, error)
	FailTelegramMessageAction(ctx context.Context, id string, now time.Time, maxAttempts int) (bool, error)
}

// AdminNotificationStore owns the admin Telegram notification outbox.
type AdminNotificationStore interface {
	CreateAdminNotification(ctx context.Context, n *AdminNotification) error
	ClaimAdminNotification(ctx context.Context, now time.Time, lease time.Duration) (*AdminNotification, error)
	AckAdminNotification(ctx context.Context, id string, now time.Time) (bool, error)
	FailAdminNotification(ctx context.Context, id string, now time.Time, maxAttempts int) (bool, error)
}

// AvailabilityStore owns availability snapshots/history, outage episodes,
// user notifications, feedback and notification recipients.
type AvailabilityStore interface {
	SaveAvailability(context.Context, string, AvailabilityPoint) error
	AvailabilityHistory(context.Context, string, int64) ([]AvailabilityPoint, error)

	CreateAvailabilityEvent(ctx context.Context, e *AvailabilityEvent) error
	GetOpenAvailabilityEvent(ctx context.Context, nodeID string) (*AvailabilityEvent, error)
	MarkAvailabilityEventRecovered(ctx context.Context, id string, now time.Time) (bool, error)
	CreateTelegramUserNotification(ctx context.Context, n *TelegramUserNotification) error
	ClaimTelegramUserNotification(ctx context.Context, now time.Time, lease time.Duration) (*TelegramUserNotification, error)
	AckTelegramUserNotification(ctx context.Context, id string, now time.Time) (bool, error)
	FailTelegramUserNotification(ctx context.Context, id string, now time.Time, maxAttempts int) (bool, error)
	GetTelegramUserNotificationForFeedback(ctx context.Context, eventID, kind, userID string) (*TelegramUserNotification, error)
	UpsertAvailabilityFeedback(ctx context.Context, eventID, userID, kind, vote string, now time.Time) error
	AvailabilityFeedbackCounts(ctx context.Context, eventID, kind string) (works, notWorks int, err error)
	AvailabilityFeedbackCountsForNodeSince(ctx context.Context, nodeID string, since time.Time) (works, notWorks int, err error)
	ListAvailabilityNotificationRecipients(ctx context.Context) ([]AvailabilityRecipient, error)
	GetAvailabilityNotificationsEnabled(ctx context.Context, userID string) (bool, error)
	SetAvailabilityNotificationsEnabled(ctx context.Context, userID string, enabled bool, now time.Time) error
	ListNotificationProfiles(ctx context.Context) ([]Profile, error)
}

// TelegramBotLoginStore owns Telegram bot deep-link login requests.
type TelegramBotLoginStore interface {
	CreateTelegramBotLogin(ctx context.Context, req *TelegramBotLogin) error
	GetTelegramBotLoginByTokenHash(ctx context.Context, hash string) (*TelegramBotLogin, error)
	GetTelegramBotLoginByPollTokenHash(ctx context.Context, hash string) (*TelegramBotLogin, error)
	ApproveTelegramBotLogin(ctx context.Context, id, userID, telegramUserID string, now time.Time) (bool, error)
	CancelTelegramBotLogin(ctx context.Context, id string, now time.Time) (bool, error)
	ConsumeTelegramBotLogin(ctx context.Context, id string, now time.Time) (bool, error)
}

// NodeStore owns node configuration, capabilities, health and encrypted tokens.
type NodeStore interface {
	InsertNode(ctx context.Context, n *Node, caps []NodeCapability) error
	UpdateSeedNode(ctx context.Context, n *Node, caps []NodeCapability) error
	GetNode(ctx context.Context, id string) (*Node, error)
	GetNodeBySlug(ctx context.Context, slug string) (*Node, error)
	ListNodes(ctx context.Context) ([]Node, error)
	ListNodesWithCapabilities(ctx context.Context) ([]NodeWithCapabilities, error)
	GetNodeWithCapabilities(ctx context.Context, id string) (*NodeWithCapabilities, error)
	UpdateNode(ctx context.Context, n *Node, expectedRevision int64) error
	ReplaceCapabilities(ctx context.Context, nodeID string, caps []NodeCapability) error
	UpdateNodeHealth(ctx context.Context, id, health string, gateReachable bool, checked time.Time, errClass string) error
	UpdateNodeToken(ctx context.Context, id string, ciphertext []byte, tokenVersion int, now time.Time) error
	CountNodeProfiles(ctx context.Context, nodeID, protocol string) (int, error)
	ListNodeProfileCounts(ctx context.Context) ([]NodeProfileCount, error)
}

// DiagnosticsStore owns reachability diagnostics snapshots, runs and notification state.
type DiagnosticsStore interface {
	UpsertNodeDiagnostic(ctx context.Context, d *NodeDiagnostic) error
	GetNodeDiagnostic(ctx context.Context, nodeID string) (*NodeDiagnostic, error)
	ListNodeDiagnostics(ctx context.Context) ([]NodeDiagnostic, error)
	InsertNodeDiagnosticRun(ctx context.Context, r *NodeDiagnosticRun) error
	ListNodeDiagnosticRuns(ctx context.Context, nodeID string, limit int) ([]NodeDiagnosticRun, error)
	GetNodeDiagnosticNotifyState(ctx context.Context, nodeID string) (*NodeDiagnosticNotifyState, error)
	UpsertNodeDiagnosticNotifyState(ctx context.Context, s *NodeDiagnosticNotifyState) error
}

// HealthMatrixStore owns the independent observation stream and its retention.
type HealthMatrixStore interface {
	RecordHealthMatrixSample(ctx context.Context, sample HealthMatrixSample) error
	LatestAutoHealthMatrixSample(ctx context.Context, nodeID string) (*HealthMatrixSample, error)
	LatestHealthMatrixSample(ctx context.Context, nodeID string) (*HealthMatrixSample, error)
	ListLatestAutoHealthMatrixSamples(ctx context.Context) ([]HealthMatrixSample, error)
	ListLatestHealthMatrixSamples(ctx context.Context) ([]HealthMatrixSample, error)
	ListHealthMatrixHours(ctx context.Context, nodeID string, since time.Time) ([]HealthMatrixHour, error)
	ListHealthMatrixAvailability(ctx context.Context, nodeID string, since time.Time) ([]HealthMatrixAvailability, error)
	ListHealthMatrixIncidents(ctx context.Context, nodeID string, since time.Time) ([]HealthMatrixIncident, error)
	CompareHealthMatrix(ctx context.Context, since, until time.Time) ([]HealthMatrixComparison, error)
	PruneHealthMatrix(ctx context.Context, rawSince, summarySince time.Time) error
}

// ProfileStore owns profiles.
type ProfileStore interface {
	CreateProfileBundle(ctx context.Context, p *Profile, c *Credential, op *Operation) error
	GetProfile(ctx context.Context, id string) (*Profile, error)
	ListProfiles(ctx context.Context, f ProfileFilter) ([]Profile, string, error)
	UpdateProfile(ctx context.Context, p *Profile, expectedRevision int64) error
	ListProfileTechnicalNames(ctx context.Context, userID string) ([]string, error)
	CountUserProfiles(ctx context.Context, userID string) (total int, byProtocol map[string]int, err error)
}

// CredentialStore owns CP mirrors of Gate credentials.
type CredentialStore interface {
	GetCredential(ctx context.Context, id string) (*Credential, error)
	GetCredentialByProfileID(ctx context.Context, profileID string) (*Credential, error)
	UpsertCredential(ctx context.Context, c *Credential) error
	UpdateCredential(ctx context.Context, c *Credential) error
	ListCredentials(ctx context.Context) ([]Credential, error)
	ListOrphanCredentials(ctx context.Context) ([]Credential, error)
	DeleteCredential(ctx context.Context, credentialID string) error
}

// OperationStore owns the operation outbox, leases and retry bookkeeping.
type OperationStore interface {
	CreateOperation(ctx context.Context, op *Operation) error
	GetOperation(ctx context.Context, id string) (*Operation, error)
	ListOperations(ctx context.Context, f OperationFilter) ([]Operation, string, error)
	CountPendingOperations(ctx context.Context) (int, error)
	HasPendingOperation(ctx context.Context, profileID string) (bool, error)
	ClaimOperations(ctx context.Context, owner string, now time.Time, lease time.Duration, limit int) ([]Operation, error)
	UpdateOperation(ctx context.Context, op *Operation) error
}

// IdempotencyStore owns idempotent HTTP request records.
type IdempotencyStore interface {
	GetIdempotency(ctx context.Context, scopeKey string) (*IdempotencyRecord, error)
	SaveIdempotency(ctx context.Context, rec *IdempotencyRecord) error
}

// AuditStore owns the audit trail.
type AuditStore interface {
	InsertAudit(ctx context.Context, e *AuditEvent) error
	ListAudit(ctx context.Context, f AuditFilter) ([]AuditEvent, string, error)
}

// CascadeStore owns cascade state snapshots mirrored from Gate.
type CascadeStore interface {
	GetCascadeState(ctx context.Context, protocol string) (*CascadeState, error)
	ListCascadeStates(ctx context.Context) ([]CascadeState, error)
	UpsertCascadeState(ctx context.Context, s *CascadeState) error
}

// BillingStore owns «Лимит» settings, accounts, transactions, periods,
// plans, estimates, payment notices and node costs.
type BillingStore interface {
	GetBillingSettings(ctx context.Context) (*BillingSettings, error)
	UpdateBillingSettings(ctx context.Context, s *BillingSettings, updatedAt time.Time) error
	EnsureBillingAccount(ctx context.Context, userID string, now time.Time) error
	GetBillingAccount(ctx context.Context, userID string) (*BillingAccount, error)
	ApplyBillingTransaction(ctx context.Context, tx *BillingTransaction, now time.Time) (applied bool, balance int64, err error)
	ListBillingTransactions(ctx context.Context, userID string, limit int) ([]BillingTransaction, error)
	UpdateBillingLowBalanceNotice(ctx context.Context, userID string, at time.Time) error
	GetBillingPeriod(ctx context.Context, period string) (*BillingPeriod, error)
	MarkBillingPeriodPlan(ctx context.Context, period string, now time.Time) error
	MarkBillingPeriodEstimate(ctx context.Context, period string, now time.Time) error
	InsertBillingPlans(ctx context.Context, plans []BillingPlan) error
	GetBillingPlan(ctx context.Context, userID, period string) (*BillingPlan, error)
	ListBillingPlans(ctx context.Context, period string) ([]BillingPlan, error)
	ReplaceBillingEstimates(ctx context.Context, period string, items []BillingEstimate, now time.Time) error
	ListBillingEstimates(ctx context.Context, period string) ([]BillingEstimate, error)
	GetBillingEstimate(ctx context.Context, userID, period string) (*BillingEstimate, error)
	ListBillingUserAccounts(ctx context.Context, period string) ([]BillingUserAccount, error)
	ListBillingNodes(ctx context.Context) ([]BillingNodeCost, error)
	CreateBillingPaymentNotice(ctx context.Context, n *BillingPaymentNotice) error
	GetBillingPaymentNotice(ctx context.Context, id string) (*BillingPaymentNotice, error)
	ListBillingPaymentNotices(ctx context.Context, status string, limit int) ([]BillingPaymentNotice, error)
	ListBillingPaymentNoticesByUser(ctx context.Context, userID string, limit int) ([]BillingPaymentNotice, error)
	ResolveBillingPaymentNotice(ctx context.Context, id, status, resolvedBy, transactionID string, now time.Time) (bool, error)
}

// UsageStore owns traffic counter state, daily aggregates and poll status.
type UsageStore interface {
	GetUsageCounterState(ctx context.Context, nodeID, credentialID string) (*UsageCounterState, error)
	UpsertUsageCounterState(ctx context.Context, st *UsageCounterState) error
	AddUsageDaily(ctx context.Context, day, profileID, userID, nodeID, protocol, route string, rxBytes, txBytes int64, now time.Time) error
	UsageProfileTotals(ctx context.Context, fromDay, toDay string) ([]UsageProfileTotal, error)
	UsageProfileTotalsForUser(ctx context.Context, userID, fromDay, toDay string) ([]UsageProfileTotal, error)
	UpdateUsageNodeStatus(ctx context.Context, nodeID string, success bool, errText string, now time.Time) error
	ListUsageNodeStatuses(ctx context.Context) ([]UsageNodeStatus, error)
}

// SettingsStore owns generic key/value settings.
type SettingsStore interface {
	GetSetting(ctx context.Context, key string) (string, bool, error)
	SetSetting(ctx context.Context, key, value string, now time.Time) error
	ListSettings(ctx context.Context) (map[string]string, error)
}

// MCPStore owns MCP tokens, actions, confirmations and usage statistics.
type MCPStore interface {
	CreateMCPToken(ctx context.Context, t *MCPToken) error
	ListMCPTokens(ctx context.Context, userID string) ([]MCPToken, error)
	GetMCPTokenByID(ctx context.Context, userID, id string) (*MCPToken, error)
	GetMCPTokenByHash(ctx context.Context, hash string) (*MCPToken, error)
	RevokeMCPToken(ctx context.Context, userID, id string, now time.Time) (bool, error)
	RevokeMCPTokenByID(ctx context.Context, id string, now time.Time) (bool, error)
	TouchMCPToken(ctx context.Context, id string, at time.Time) error
	ExpireMCPActionsForToken(ctx context.Context, tokenID string, now time.Time) error

	CreateMCPAction(ctx context.Context, a *MCPAction) error
	GetMCPAction(ctx context.Context, id string) (*MCPAction, error)
	GetMCPActionByClientRequestID(ctx context.Context, userID, requestID string) (*MCPAction, error)
	ListMCPActions(ctx context.Context, userID, status string, limit int, now time.Time) ([]MCPAction, error)
	CountPendingMCPActions(ctx context.Context, userID string, now time.Time) (int, error)
	ExpireOverdueMCPActions(ctx context.Context, userID string, now time.Time) error
	ExpireOverdueMCPActionsAll(ctx context.Context, now time.Time) error
	ResolveMCPAction(ctx context.Context, id, fromStatus, toStatus, decidedBy string, now time.Time, profileID, operationID, errorCode, errorMessage string) (bool, error)
	ListAdminMCPTokens(ctx context.Context, now time.Time) ([]MCPAdminToken, error)
	CountMCPUsageSince(ctx context.Context, since time.Time) (calls int, actions int, err error)
	MCPToolUsage(ctx context.Context) ([]MCPToolUsage, error)
	ClaimMCPConfirmation(ctx context.Context, now time.Time) (*MCPAction, string, error)
}

// Store is the composite repository used by existing HTTP/auth code. New code
// should depend on the narrow role interfaces above instead of this composite.
type Store interface {
	LifecycleStore
	UserStore
	RegistrationStore
	PasskeyStore
	SessionStore
	AuthCodeStore
	RecoveryStore
	StepUpStore
	AdminNotificationStore
	AvailabilityStore
	TelegramBotLoginStore
	NodeStore
	DiagnosticsStore
	HealthMatrixStore
	ProfileStore
	CredentialStore
	OperationStore
	IdempotencyStore
	AuditStore
	CascadeStore
	BillingStore
	UsageStore
	SettingsStore
	MCPStore
	AccessGroupStore
}

type AvailabilityPoint struct {
	Slot      int64 `json:"slot"`
	Healthy   int   `json:"healthy"`
	Degraded  int   `json:"degraded"`
	Unhealthy int   `json:"unhealthy"`
	Unknown   int   `json:"unknown"`
}
