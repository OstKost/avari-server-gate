// Package gate реализует клиент CP → Gate: SSH-транспорт с pin host key,
// таймауты, circuit breaker, лимит конкурентности и идемпотентные операции.
package gate

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// NodeEndpoint — параметры подключения CP к Gate узла. Token передаётся в
// памяти и никогда не логируется.
type NodeEndpoint struct {
	NodeID     string
	GateURL    string
	SSHHost    string
	SSHPort    int
	SSHUser    string
	SSHKeyRef  string
	HostKeyPin string
	Token      string
}

type CredentialSpec struct {
	Username    string `json:"username,omitempty"`
	Listener    string `json:"listener,omitempty"`
	ClientIP    string `json:"client_ip,omitempty"`
	CascadeMode string `json:"cascade_mode,omitempty"`
}

type Credential struct {
	CredentialID  string          `json:"credential_id"`
	Revision      int64           `json:"revision"`
	Protocol      string          `json:"protocol"`
	Route         string          `json:"route"`
	Kind          string          `json:"kind"`
	State         string          `json:"state"`
	SecretVersion int64           `json:"secret_version"`
	Label         *string         `json:"label,omitempty"`
	Spec          json.RawMessage `json:"spec,omitempty"`
	CreatedAt     string          `json:"created_at"`
	UpdatedAt     string          `json:"updated_at"`
	LastAppliedAt *string         `json:"last_applied_at,omitempty"`
}

type GateOperation struct {
	OperationID        string `json:"operation_id"`
	CredentialID       string `json:"credential_id"`
	Type               string `json:"type"`
	State              string `json:"state"`
	RevisionAfter      *int64 `json:"revision_after,omitempty"`
	SecretVersionAfter *int64 `json:"secret_version_after,omitempty"`
	Error              *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

type CredentialMutation struct {
	Credential Credential    `json:"credential"`
	Operation  GateOperation `json:"operation"`
}

type CredentialList struct {
	Items      []Credential `json:"items"`
	NextCursor *string      `json:"next_cursor"`
}

type SecretResponse struct {
	Format      string `json:"format"`
	ContentType string `json:"content_type"`
	Payload     string `json:"payload"`
}

type CreateCredentialRequest struct {
	CredentialID string         `json:"credential_id"`
	OperationID  string         `json:"operation_id"`
	Protocol     string         `json:"protocol"`
	Route        string         `json:"route"`
	Label        string         `json:"label,omitempty"`
	Spec         CredentialSpec `json:"spec,omitempty"`
}

type RotateCredentialRequest struct {
	OperationID      string `json:"operation_id"`
	ExpectedRevision int64  `json:"expected_revision"`
	Reason           string `json:"reason,omitempty"`
	CascadeMode      string `json:"cascade_mode,omitempty"`
}

type RevokeCredentialRequest struct {
	OperationID      string `json:"operation_id"`
	ExpectedRevision int64  `json:"expected_revision"`
	Reason           string `json:"reason,omitempty"`
}

type Capabilities struct {
	CredentialAPI     int      `json:"credential_api"`
	HysteriaHTTPAuth  int      `json:"hysteria_http_auth"`
	MieruCascade      int      `json:"mieru_cascade"`
	AWGPools          int      `json:"awg_pools"`
	AWGCascadeModes   int      `json:"awg_cascade_modes"`
	Cascade           int      `json:"cascade"`
	AWGDirectClients  int      `json:"awg_direct_clients"`
	VLESS             int      `json:"vless_clients"`
	VLESSEmpty        int      `json:"vless_empty_clients"`
	QeliDirect        int      `json:"qeli_direct"`
	TrustTunnelDirect int      `json:"trusttunnel_direct"`
	UsageCounters     int      `json:"usage_counters"`
	GateVersion       string   `json:"gate_version"`
	SupportedFormats  []string `json:"supported_formats"`
}

type CascadeExit struct {
	ID       string `json:"id"`
	Endpoint string `json:"endpoint,omitempty"`
	Priority int    `json:"priority,omitempty"`
	Enabled  bool   `json:"enabled"`
}

type CascadeExitHealth struct {
	ExitID               string `json:"exit_id"`
	State                string `json:"state"`
	ConsecutiveFailures  int    `json:"consecutive_failures"`
	ConsecutiveSuccesses int    `json:"consecutive_successes"`
	CooldownUntil        string `json:"cooldown_until,omitempty"`
	CheckedAt            string `json:"checked_at,omitempty"`
}

type CascadeHealthPolicy struct {
	IntervalSeconds  int `json:"interval_seconds"`
	TimeoutSeconds   int `json:"timeout_seconds"`
	FailureThreshold int `json:"failure_threshold"`
	SuccessThreshold int `json:"success_threshold"`
	CooldownSeconds  int `json:"cooldown_seconds"`
}

type Cascade struct {
	Protocol     string               `json:"protocol"`
	Version      int64                `json:"version"`
	Exits        []CascadeExit        `json:"exits"`
	Phase        string               `json:"phase"`
	ActiveExit   string               `json:"active_exit,omitempty"`
	PendingExit  string               `json:"pending_exit,omitempty"`
	ManualExit   string               `json:"manual_exit,omitempty"`
	HealthPolicy *CascadeHealthPolicy `json:"health_policy,omitempty"`
	ExitHealth   []CascadeExitHealth  `json:"exit_health,omitempty"`
	UpdatedAt    string               `json:"updated_at,omitempty"`
	SplitStatus  *AWGSplitStatus      `json:"split_status,omitempty"`
	LastSwitch   *struct {
		From   string `json:"from"`
		To     string `json:"to"`
		Reason string `json:"reason"`
		Manual bool   `json:"manual"`
		Forced bool   `json:"forced"`
		At     string `json:"at"`
	} `json:"last_switch,omitempty"`
}

type AWGSplitStatus struct {
	State          string     `json:"state"`
	SetsState      string     `json:"sets_state"`
	CheckedAt      *time.Time `json:"checked_at,omitempty"`
	LastAttemptAt  *time.Time `json:"last_attempt_at,omitempty"`
	LastAppliedAt  *time.Time `json:"last_applied_at,omitempty"`
	DataAt         *time.Time `json:"data_at,omitempty"`
	Source         string     `json:"source,omitempty"`
	LoadedPrefixes int        `json:"loaded_prefixes,omitempty"`
	LastError      string     `json:"last_error,omitempty"`
	RouteState     string     `json:"route_state"`
	RouteCheckedAt *time.Time `json:"route_checked_at,omitempty"`
}

type CascadeList struct {
	Generation int       `json:"generation"`
	Cascades   []Cascade `json:"cascades"`
}

type CascadeSwitchRequest struct {
	OperationID string `json:"operation_id"`
	Version     int64  `json:"version"`
	TargetExit  string `json:"target_exit"`
	Force       bool   `json:"force,omitempty"`
}

// APIError — типизированная ошибка Gate API (4xx/5xx с телом ErrorResponse).
type APIError struct {
	StatusCode int
	Code       string
	Message    string
	RequestID  string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("gate api error: status=%d code=%s", e.StatusCode, e.Code)
}

// TransportError — ошибка канала/транспорта до Gate (без секретов).
type TransportError struct {
	Class string // timeout|connect_failed|host_key_mismatch|circuit_open|bad_response|response_too_large
	Err   error
}

func (e *TransportError) Error() string {
	if e.Err == nil {
		return "gate transport error: " + e.Class
	}
	return fmt.Sprintf("gate transport error: %s: %v", e.Class, e.Err)
}

func (e *TransportError) Unwrap() error { return e.Err }

func IsHostKeyMismatch(err error) bool {
	var te *TransportError
	if errors.As(err, &te) && te.Class == "host_key_mismatch" {
		return true
	}
	return errors.Is(err, ErrHostKeyMismatch)
}

func IsCircuitOpen(err error) bool {
	var te *TransportError
	return errors.As(err, &te) && te.Class == "circuit_open"
}

// IsRetryable показывает, имеет ли смысл повторять идемпотентную операцию.
func IsRetryable(err error) bool {
	if err == nil {
		return false
	}
	var te *TransportError
	if errors.As(err, &te) {
		return te.Class != "response_too_large"
	}
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.StatusCode >= 500 || ae.StatusCode == 429 || ae.StatusCode == 408
	}
	return false
}

func ErrorCode(err error) string {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.Code
	}
	var te *TransportError
	if errors.As(err, &te) {
		return "TRANSPORT_" + te.Class
	}
	return "TRANSPORT_ERROR"
}

type UsageEntry struct {
	CredentialID string `json:"credential_id"`
	Protocol     string `json:"protocol"`
	Route        string `json:"route"`
	RxBytes      int64  `json:"rx_bytes"`
	TxBytes      int64  `json:"tx_bytes"`
	UpdatedAt    string `json:"updated_at"`
}

type UsageSnapshot struct {
	ContractVersion int          `json:"contract_version"`
	Generation      string       `json:"generation"`
	CapturedAt      string       `json:"captured_at"`
	Entries         []UsageEntry `json:"entries"`
}
