// Package store defines the domain model and repository abstraction of the
// Control Plane. The SQLite implementation lives in store/sqlite and can be
// replaced by a PostgreSQL implementation without touching the app layer.
package store

import (
	"errors"
	"time"
)

var (
	ErrNotFound         = errors.New("not found")
	ErrConflict         = errors.New("conflict")
	ErrRevisionConflict = errors.New("revision conflict")
	ErrOperationPending = errors.New("operation pending")
	ErrQuotaExceeded    = errors.New("quota exceeded")
)

type User struct {
	ID                 string
	Login              string
	PasswordHash       string
	Role               string // user|admin
	BillingRole        string // standard|premium|exclusive
	Status             string // pending_approval|active|rejected|suspended
	TelegramUserID     *string
	TelegramUsername   *string
	TelegramLinkedAt   *time.Time
	QuotaOverrideJSON  string
	Revision           int64
	LastLoginAt        *time.Time
	CabinetFirstSeenAt *time.Time
	TMAFirstSeenAt     *time.Time
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

type Registration struct {
	ID                   string
	UserID               string
	Login                string
	Note                 *string
	TelegramUsername     *string
	TelegramUserID       *string
	Status               string // pending|approved|rejected
	Reason               *string
	DecidedBy            *string
	SubmittedAt          time.Time
	DecidedAt            *time.Time
	BootstrapStatus      string // not_started|awaiting_node|provisioning|ready|failed
	BootstrapProfileID   *string
	BootstrapOperationID *string
	BootstrapReason      *string
}

type Passkey struct {
	ID           string
	UserID       string
	CredentialID string
	PublicKey    []byte
	SignCount    int64
	Label        string
	CreatedAt    time.Time
	LastUsedAt   *time.Time
}

type PasskeyChallenge struct {
	ID        string
	UserID    *string
	Kind      string // login|register|stepup
	Challenge string
	ExpiresAt time.Time
	UsedAt    *time.Time
	CreatedAt time.Time
}

type Session struct {
	ID         string
	UserID     string
	FamilyID   string
	CSRFHash   string
	AuthTime   time.Time
	ExpiresAt  time.Time
	RevokedAt  *time.Time
	IP         string
	UserAgent  string
	CreatedAt  time.Time
	LastSeenAt *time.Time
}

type RefreshToken struct {
	JTIHash   string
	SessionID string
	FamilyID  string
	UserID    string
	ExpiresAt time.Time
	UsedAt    *time.Time
	RevokedAt *time.Time
	CreatedAt time.Time
}

type TelegramBotLogin struct {
	ID             string
	TokenHash      string
	PollTokenHash  string
	Status         string // pending|approved|consumed|cancelled
	UserID         *string
	TelegramUserID *string
	CreatedAt      time.Time
	ExpiresAt      time.Time
	ApprovedAt     *time.Time
	ConsumedAt     *time.Time
}

type OneTimeCode struct {
	ID           string
	UserID       string
	Purpose      string
	CodeHash     string
	ExpiresAt    time.Time
	UsedAt       *time.Time
	CreatedAt    time.Time
	MetadataJSON string
}

type Node struct {
	ID                  string
	Slug                string
	DisplayName         string
	Country             string
	Domain              string
	IP                  string
	WANIface            string
	Enabled             bool
	AdminOnly           bool
	BillingExclusive    bool
	MonthlyCostLMT      int64
	GateURL             string
	SSHHost             string
	SSHPort             int
	SSHUser             string
	SSHKeyRef           string
	HostKeyPin          string
	GateExitID          string
	GateTokenCiphertext []byte
	TokenVersion        int
	Revision            int64
	Health              string // healthy|unhealthy|unknown
	GateReachable       bool
	LastCheckedAt       *time.Time
	LastErrorClass      string
	CreatedAt           time.Time
	UpdatedAt           time.Time

	// ProbeTCPPorts — per-node список TCP-портов диагностики.
	// nil = не задан (используется глобальный diagnostics.tcp_ports);
	// непустой указатель на пустой slice = явный [] (TCP-пробы не выполняются).
	ProbeTCPPorts *[]int
}

type NodeCapability struct {
	NodeID                 string
	Protocol               string
	Direct                 bool
	CascadeEntry           bool
	CascadeExit            bool
	SplitEnabled           bool
	MaxCredentials         int
	CapacityWarningPercent int
}

type NodeWithCapabilities struct {
	Node         Node
	Capabilities []NodeCapability
}

type NodeProfileCount struct {
	NodeID   string
	Protocol string
	Count    int
}

type NodeDiagnostic struct {
	NodeID      string
	Verdict     string // available|blocked|degraded|unknown
	BlockType   string // none|ip|dpi|tspu|service|unknown
	Summary     string
	Confidence  string // low|medium|high
	CheckedAt   time.Time
	ResultsJSON string
	UpdatedAt   time.Time
}

type NodeDiagnosticRun struct {
	ID          string
	NodeID      string
	Verdict     string
	BlockType   string
	Summary     string
	Confidence  string
	Source      string // auto|manual|ingest
	CheckedAt   time.Time
	ResultsJSON string
	CreatedAt   time.Time
}

type NodeDiagnosticNotifyState struct {
	HealthSource   string
	AwaitAgreement bool
	NodeID         string
	State          string // up|down|unknown
	BlockType      string
	NotifiedDown   bool
	LastNotifiedAt *time.Time
	UpdatedAt      time.Time
}

type Profile struct {
	ID             string
	UserID         string
	Label          *string
	TechnicalName  string
	Protocol       string
	Route          string
	NodeID         string
	CredentialID   string
	Status         string
	AdminOnly      bool
	Revision       int64
	LastObservedAt *time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

type Credential struct {
	CredentialID string
	NodeID       string
	ProfileID    *string
	Protocol     string
	Route        string
	SpecJSON     string
	GateRevision int64
	State        string // pending|active|revoked|orphan|missing
	OrphanSince  *time.Time
	LastSeenAt   *time.Time
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

type Operation struct {
	ID             string
	IdempotencyKey string
	ActorID        *string
	Type           string
	ProfileID      *string
	CredentialID   *string
	NodeID         *string
	Protocol       *string
	PayloadJSON    string
	State          string // pending|dispatched|applied|failed|unknown
	Attempts       int
	NextAttemptAt  *time.Time
	LeaseOwner     string
	LeaseUntil     *time.Time
	LastErrorClass string
	ErrorCode      string
	ErrorMessage   string
	CreatedAt      time.Time
	UpdatedAt      time.Time
	CompletedAt    *time.Time
}

type AuditEvent struct {
	ID           string
	At           time.Time
	ActorID      string
	ActorLogin   string
	ActorRole    string
	Action       string
	TargetType   string
	TargetID     string
	OperationID  string
	Result       string
	RequestID    string
	MetadataJSON string
}

type CascadeState struct {
	Protocol         string
	GateState        string // known|unknown
	Version          int64
	Phase            string
	ActiveExitNodeID *string
	ExitsJSON        string
	ActiveSource     string
	SplitEnabled     bool
	ObservedAt       *time.Time
	LastCheckedAt    *time.Time
	Reason           string
	UpdatedAt        time.Time
}

type IdempotencyRecord struct {
	ScopeKey     string
	RequestHash  string
	StatusCode   int
	ResponseJSON []byte
	OperationID  string
	CreatedAt    time.Time
}

type RecoveryRequest struct {
	ID         string
	Login      string
	UserID     *string
	Channel    string
	Status     string
	CreatedAt  time.Time
	ResolvedAt *time.Time
}

// RecoveryOutbox — зашифрованный OTP для доставки через avari-bot.
type RecoveryOutbox struct {
	ID             string
	UserID         string
	TelegramUserID string
	CodeCiphertext []byte
	Status         string
	Attempts       int
	ClaimedAt      *time.Time
	LeaseUntil     *time.Time
	CreatedAt      time.Time
	ExpiresAt      time.Time
	SentAt         *time.Time
}

// StepUpChallenge — одноразовый запрос подтверждения личности (кнопка в
// Telegram-боте или код). Хранится только keyed-hash кода.
type StepUpChallenge struct {
	ID             string
	UserID         string
	SessionID      string
	TelegramUserID string
	Summary        string
	CodeHash       string
	Status         string // pending|confirmed|consumed|failed|expired|cancelled
	Attempts       int
	FailureReason  string
	MessageChatID  string
	MessageID      string
	CreatedAt      time.Time
	ExpiresAt      time.Time
	ConfirmedAt    *time.Time
	ConsumedAt     *time.Time
	FailedAt       *time.Time
}

// StepUpOutbox — зашифрованный код подтверждения для доставки avari-bot.
type StepUpOutbox struct {
	ID             string
	ChallengeID    string
	UserID         string
	TelegramUserID string
	Summary        string
	CodeCiphertext []byte
	Status         string // pending|claimed|sent|failed
	Attempts       int
	ClaimedAt      *time.Time
	LeaseUntil     *time.Time
	CreatedAt      time.Time
	ExpiresAt      time.Time
	SentAt         *time.Time
	MessageID      string
}

// TelegramMessageAction — команда боту удалить сообщение подтверждения или
// заменить его на сообщение о неудаче.
type TelegramMessageAction struct {
	ID         string
	ChatID     string
	MessageID  string
	Action     string // delete|fail
	Status     string // pending|claimed|done|failed
	Attempts   int
	ClaimedAt  *time.Time
	LeaseUntil *time.Time
	CreatedAt  time.Time
	DoneAt     *time.Time
}

// AdminNotification — уведомление администратору для доставки через avari-bot.
type AdminNotification struct {
	ID                  string
	RecipientTelegramID string
	Kind                string
	UserID              *string
	RegistrationID      *string
	RecoveryRequestID   *string
	Login               string
	PayloadJSON         string
	CodeCiphertext      []byte
	Status              string
	Attempts            int
	ClaimedAt           *time.Time
	LeaseUntil          *time.Time
	CreatedAt           time.Time
	ExpiresAt           time.Time
	SentAt              *time.Time
}

// AvailabilityEvent — эпизод недоступности узла для пользовательских
// уведомлений. Связывает сообщение о падении, кнопки статистики и сообщение
// о восстановлении.
type AvailabilityEvent struct {
	ID          string
	NodeID      string
	NodeSlug    string
	DisplayName string
	Country     string
	BlockType   string
	Status      string // open|recovered
	StartedAt   time.Time
	RecoveredAt *time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// TelegramUserNotification — пользовательское уведомление о доступности,
// которое забирает avari-bot. Кнопки статистики доступны только при
// AffectedProfiles > 0.
type TelegramUserNotification struct {
	ID                  string
	EventID             string
	UserID              string
	RecipientTelegramID string
	Kind                string // node_unavailable|node_recovered
	AffectedProfiles    int
	PayloadJSON         string
	Status              string // pending|claimed|sent|failed
	Attempts            int
	ClaimedAt           *time.Time
	LeaseUntil          *time.Time
	CreatedAt           time.Time
	ExpiresAt           time.Time
	SentAt              *time.Time
}

// AvailabilityRecipient — active-пользователь с привязанным Telegram,
// которому разрешены уведомления о доступности.
type AvailabilityRecipient struct {
	UserID         string
	Login          string
	Role           string
	BillingRole    string
	TelegramUserID string
	AccessNodeIDs  []string
}

type ProfileFilter struct {
	UserID   string
	Protocol string
	Route    string
	Status   string
	Cursor   string
	Limit    int
}

type OperationFilter struct {
	Status string
	UserID string
	Type   string
	Query  string
	Cursor string
	Limit  int
}

type AuditFilter struct {
	ActorID string
	Action  string
	Query   string
	From    *time.Time
	To      *time.Time
	Cursor  string
	Limit   int
}

type UserFilter struct {
	Role   string
	Status string
	Query  string
	Cursor string
	Limit  int
}

// MCPToken — персональный bearer-токен MCP-агента. Хранится только SHA-256.
type MCPToken struct {
	ID         string
	UserID     string
	Name       string
	TokenHash  string
	CreatedAt  time.Time
	ExpiresAt  time.Time
	RevokedAt  *time.Time
	LastUsedAt *time.Time
	CallCount  int64
}

// MCPAdminToken — строка списка MCP-токенов для админ-панели с владельцем и
// агрегированной статистикой использования.
type MCPAdminToken struct {
	ID              string
	UserID          string
	Login           string
	UserRole        string
	UserStatus      string
	Name            string
	CreatedAt       time.Time
	ExpiresAt       time.Time
	RevokedAt       *time.Time
	LastUsedAt      *time.Time
	CallCount       int64
	ActionsTotal    int
	ActionsPending  int
	ActionsAccepted int
	ActionsFailed   int
	ActionsRejected int
	ActionsExpired  int
}

// MCPAction — двухфазное действие агента (пока только создание профиля).
// Подтверждение в Web ЛК атомарно создаёт профиль и операцию.
type MCPAction struct {
	ID                string
	UserID            string
	TokenID           string
	Tool              string
	ClientRequestID   string
	ParamsJSON        string
	ParamsDigest      string
	Summary           string
	Status            string // pending|accepted|failed|rejected|expired
	CreatedAt         time.Time
	ExpiresAt         time.Time
	DecidedAt         *time.Time
	DecidedBy         string
	ResultProfileID   string
	ResultOperationID string
	ErrorCode         string
	ErrorMessage      string
	NotifiedAt        *time.Time
}

// MCPToolUsage — агрегированное число вызовов agent API по инструменту/методу.
type MCPToolUsage struct {
	Tool  string
	Calls int
}

// --- Billing «Лимит» (Ł / LMT) ---

type BillingSettings struct {
	RequisitesText  string
	ProfileShareBPS int
	ServerShareBPS  int
	TrafficShareBPS int
	MarkupBPS       int
	UpdatedAt       time.Time
	UpdatedBy       string
}

type BillingAccount struct {
	UserID                 string
	BalanceLMT             int64
	LastLowBalanceNoticeAt *time.Time
	UpdatedAt              time.Time
}

type BillingTransaction struct {
	ID         string
	UserID     string
	Kind       string // topup|charge|adjustment
	AmountLMT  int64  // signed: topup > 0, charge < 0, adjustment any non-zero
	Period     string // YYYY-MM for charges
	ChargeDate string // YYYY-MM-DD for daily charge uniqueness
	Comment    string
	ActorID    string
	CreatedAt  time.Time
}

type BillingPeriod struct {
	Period              string
	PlanGeneratedAt     *time.Time
	EstimateGeneratedAt *time.Time
}

type BillingPlan struct {
	UserID              string
	Period              string
	MonthlyAmountLMT    int64
	DaysInMonth         int
	ProfilesWithTraffic int
	TrafficBytes        int64
	FormulaJSON         string
	CreatedAt           time.Time
}

type BillingEstimate struct {
	UserID              string
	Period              string
	EstimatedMonthlyLMT int64
	ProfilesWithTraffic int
	TrafficBytes        int64
	CreatedAt           time.Time
}

type BillingPaymentNotice struct {
	ID            string
	UserID        string
	Login         string
	AmountLMT     int64
	Status        string // new|done|dismissed
	CreatedAt     time.Time
	ResolvedAt    *time.Time
	ResolvedBy    string
	TransactionID string
}

type BillingUserAccount struct {
	UserID               string
	Login                string
	Role                 string
	Status               string
	BillingRole          string
	BalanceLMT           int64
	MonthlyAmountLMT     int64 // plan for current period, 0 if no plan
	PlanProfiles         int
	PlanTrafficBytes     int64
	EstimateMonthlyLMT   int64 // 20th estimate for current period, 0 if none
	EstimateProfiles     int
	EstimateTrafficBytes int64
}

type UsageProfileTotal struct {
	UserID    string
	ProfileID string
	Bytes     int64
}

type UsageCounterState struct {
	NodeID       string
	CredentialID string
	RxBytes      int64
	TxBytes      int64
	Generation   string
	CapturedAt   time.Time
	UpdatedAt    time.Time
}

type UsageNodeStatus struct {
	NodeID        string
	LastSuccessAt *time.Time
	LastError     string
	UpdatedAt     time.Time
}

type BillingNodeCost struct {
	NodeID           string
	Slug             string
	DisplayName      string
	Enabled          bool
	BillingExclusive bool
	MonthlyCostLMT   int64
}
