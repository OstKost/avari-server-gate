package credential

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strings"
	"time"

	"avari-server-gate/internal/protocolcatalog"
)

// Credential API contract version constants. They are advertised through
// GET /v1/capabilities and consumed by the Control Plane.
const (
	CredentialAPIv1       = 1
	HysteriaHTTPAuthv1    = 1
	MieruCascadeAPIV1     = 1
	AWGPoolsAPIV1         = 1
	AWGCascadeModesV1     = 1
	QeliDirectV1          = 1
	TrustTunnelDirectV1   = 1
	DefaultCredentialPath = "/var/lib/avari-server-gate/credentials.json"
	maxCredentialFileSize = 4 << 20
	maxCredentialOps      = 2048
	maxCredentialSpecLen  = 128
	maxCredentialLabelLen = 64
)

var (
	ErrCredentialInvalid           = errors.New("invalid credential request")
	ErrCredentialInvalidSpec       = errors.New("invalid credential spec")
	ErrCredentialProtocolUnsupport = errors.New("protocol or route is not supported")
	ErrCredentialCapacity          = errors.New("credential pool capacity exceeded")
	ErrCredentialConflict          = errors.New("credential conflict")
	ErrCredentialRevisionConflict  = errors.New("credential revision conflict")
	ErrCredentialNotFound          = errors.New("credential not found")
	ErrCredentialSecretUnavailable = errors.New("credential secret is unavailable")
	ErrCredentialNodeDomain        = errors.New("node domain is not configured for client profiles")
	ErrCredentialOperationNotFound = errors.New("gate operation not found")
	ErrCredentialApplyFailed       = errors.New("credential apply failed")
	ErrCredentialInternal          = errors.New("credential state unavailable")
	ErrCredentialStateUnsafe       = errors.New("unsafe credential state file")
	ErrCredentialStateCorrupt      = errors.New("corrupt credential state")
	ErrCredentialStateConflict     = errors.New("credential state generation conflict")
	ErrCredentialStateBusy         = errors.New("credential state writer busy")
	ErrCredentialStateAfterCommit  = errors.New("credential state persisted but reply was lost")
	ErrCredentialRevisionRetry     = errors.New("credential state changed concurrently")
)

type CredentialProtocol string

const (
	CredentialProtocolMieru       CredentialProtocol = CredentialProtocol(protocolcatalog.ProtocolMieru)
	CredentialProtocolHy2         CredentialProtocol = CredentialProtocol(protocolcatalog.ProtocolHy2)
	CredentialProtocolAWG         CredentialProtocol = CredentialProtocol(protocolcatalog.ProtocolAwg)
	CredentialProtocolQeli        CredentialProtocol = CredentialProtocol(protocolcatalog.ProtocolQeli)
	CredentialProtocolTrustTunnel CredentialProtocol = CredentialProtocol(protocolcatalog.ProtocolTrusttunnel)
)

func (p CredentialProtocol) Valid() bool {
	return protocolcatalog.IsCredentialProtocol(string(p))
}

type CredentialRoute string

const (
	CredentialRouteDirect  CredentialRoute = CredentialRoute(protocolcatalog.RouteDirect)
	CredentialRouteCascade CredentialRoute = CredentialRoute(protocolcatalog.RouteCascade)
)

func (r CredentialRoute) Valid() bool {
	return protocolcatalog.IsRoute(string(r))
}

type CredentialKind string

const (
	CredentialKindManaged    CredentialKind = "managed"
	CredentialKindBreakglass CredentialKind = "breakglass"
)

func (k CredentialKind) Valid() bool {
	return k == CredentialKindManaged || k == CredentialKindBreakglass
}

type CredentialState string

const (
	CredentialStateActive  CredentialState = "active"
	CredentialStateRevoked CredentialState = "revoked"
)

func (s CredentialState) Valid() bool {
	return s == CredentialStateActive || s == CredentialStateRevoked
}

type AWGCascadeMode string

const (
	AWGCascadeModeSplit AWGCascadeMode = "split"
	AWGCascadeModeFull  AWGCascadeMode = "full"
)

func (m AWGCascadeMode) Valid() bool {
	return m == AWGCascadeModeSplit || m == AWGCascadeModeFull
}

func effectiveAWGCascadeMode(mode AWGCascadeMode) AWGCascadeMode {
	if mode == "" {
		return AWGCascadeModeSplit
	}
	return mode
}

func credentialAWGCascadeMode(c Credential) (AWGCascadeMode, bool) {
	if c.Protocol != CredentialProtocolAWG || c.Route != CredentialRouteCascade {
		return "", false
	}
	return effectiveAWGCascadeMode(c.Spec.CascadeMode), true
}

type CredentialOperationType string

const (
	CredentialOperationCreate CredentialOperationType = "create"
	CredentialOperationRotate CredentialOperationType = "rotate"
	CredentialOperationRevoke CredentialOperationType = "revoke"
)

func (t CredentialOperationType) Valid() bool {
	return t == CredentialOperationCreate || t == CredentialOperationRotate || t == CredentialOperationRevoke
}

type CredentialOperationState string

const (
	CredentialOperationPending CredentialOperationState = "pending"
	CredentialOperationApplied CredentialOperationState = "applied"
	CredentialOperationFailed  CredentialOperationState = "failed"
)

func (s CredentialOperationState) Valid() bool {
	return s == CredentialOperationPending || s == CredentialOperationApplied || s == CredentialOperationFailed
}

type ProfileFormat string

const (
	ProfileFormatMieruJSON       ProfileFormat = ProfileFormat(protocolcatalog.FormatMieruJson)
	ProfileFormatHysteria2URI    ProfileFormat = ProfileFormat(protocolcatalog.FormatHysteria2Uri)
	ProfileFormatHysteria2YAML   ProfileFormat = ProfileFormat(protocolcatalog.FormatHysteria2Yaml)
	ProfileFormatAWGConf         ProfileFormat = ProfileFormat(protocolcatalog.FormatAwgConf)
	ProfileFormatQeliURI         ProfileFormat = ProfileFormat(protocolcatalog.FormatQeliUri)
	ProfileFormatTrustTunnelURI  ProfileFormat = ProfileFormat(protocolcatalog.FormatTrusttunnelUri)
	ProfileFormatTrustTunnelTOML ProfileFormat = ProfileFormat(protocolcatalog.FormatTrusttunnelToml)
)

func (f ProfileFormat) Valid() bool {
	return protocolcatalog.IsCredentialFormat(string(f))
}

// Credential is the secret-free metadata view returned by the public Gate API.
type Credential struct {
	CredentialID  string             `json:"credential_id"`
	Revision      int                `json:"revision"`
	Protocol      CredentialProtocol `json:"protocol"`
	Route         CredentialRoute    `json:"route"`
	Kind          CredentialKind     `json:"kind"`
	State         CredentialState    `json:"state"`
	SecretVersion int                `json:"secret_version"`
	Label         *string            `json:"label"`
	Spec          CredentialSpec     `json:"spec"`
	CreatedAt     time.Time          `json:"created_at"`
	UpdatedAt     time.Time          `json:"updated_at"`
	LastAppliedAt *time.Time         `json:"last_applied_at"`
}

type CredentialSpec struct {
	Username    string         `json:"username,omitempty"`
	Listener    string         `json:"listener,omitempty"`
	ClientIP    string         `json:"client_ip,omitempty"`
	CascadeMode AWGCascadeMode `json:"cascade_mode,omitempty"`
}

// credentialSecret holds generated client material. It is persisted in the
// local 0600 credential store and must never be serialized into API responses
// or logs.
type credentialSecret struct {
	Password     string `json:"password,omitempty"`
	PrivateKey   string `json:"private_key,omitempty"`
	PresharedKey string `json:"preshared_key,omitempty"`
}

func (s credentialSecret) empty() bool {
	return s.Password == "" && s.PrivateKey == "" && s.PresharedKey == ""
}

type credentialRecord struct {
	Credential
	Secret credentialSecret `json:"secret"`
}

func (r credentialRecord) metadata() Credential {
	c := r.Credential
	if c.Spec != (CredentialSpec{}) {
		c.Spec = r.Spec
	}
	if r.CreatedAt.IsZero() || r.UpdatedAt.IsZero() {
		c.CreatedAt = r.CreatedAt
		c.UpdatedAt = r.UpdatedAt
	}
	return c
}

type CredentialOperationError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type GateOperation struct {
	OperationID        string                    `json:"operation_id"`
	CredentialID       string                    `json:"credential_id"`
	Type               CredentialOperationType   `json:"type"`
	State              CredentialOperationState  `json:"state"`
	RevisionAfter      *int                      `json:"revision_after"`
	SecretVersionAfter *int                      `json:"secret_version_after"`
	Error              *CredentialOperationError `json:"error"`
	CreatedAt          time.Time                 `json:"created_at"`
	UpdatedAt          time.Time                 `json:"updated_at"`
}

type credentialOperationRecord struct {
	GateOperation
	RequestHash string      `json:"request_hash"`
	Result      *Credential `json:"result,omitempty"`
}

type CredentialListResponse struct {
	Items      []Credential `json:"items"`
	NextCursor *string      `json:"next_cursor"`
}

type SecretResponse struct {
	Format      ProfileFormat `json:"format"`
	ContentType string        `json:"content_type"`
	Payload     string        `json:"payload"`
}

type CreateCredentialRequest struct {
	CredentialID string             `json:"credential_id"`
	OperationID  string             `json:"operation_id"`
	Protocol     CredentialProtocol `json:"protocol"`
	Route        CredentialRoute    `json:"route"`
	Label        *string            `json:"label"`
	Spec         CredentialSpec     `json:"spec"`
}

type RotateCredentialRequest struct {
	OperationID      string         `json:"operation_id"`
	ExpectedRevision int            `json:"expected_revision"`
	Reason           string         `json:"reason"`
	CascadeMode      AWGCascadeMode `json:"cascade_mode,omitempty"`
}

type RevokeCredentialRequest struct {
	OperationID      string `json:"operation_id"`
	ExpectedRevision int    `json:"expected_revision"`
	Reason           string `json:"reason"`
}

type SecretRequest struct {
	Format ProfileFormat `json:"format"`
}

type CredentialMutationResponse struct {
	Credential Credential    `json:"credential"`
	Operation  GateOperation `json:"operation"`
}

type CredentialListFilter struct {
	Cursor   string
	Limit    int
	Protocol CredentialProtocol
	Route    CredentialRoute
	Kind     CredentialKind
	State    CredentialState
}

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func validCredentialUUID(value string) bool {
	return uuidPattern.MatchString(value)
}

func validateCredentialUUID(field, value string) error {
	if !validCredentialUUID(value) {
		return fmt.Errorf("%w: %s must be a UUID", ErrCredentialInvalid, field)
	}
	return nil
}

func validCredentialText(value string, max int) bool {
	if len(value) > max || strings.TrimSpace(value) != value {
		return false
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

var qeliCredentialNamePattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

func normalizeCredentialSpec(protocol CredentialProtocol, route CredentialRoute, spec CredentialSpec) (CredentialSpec, error) {
	if len(spec.Username) > maxCredentialSpecLen || len(spec.Listener) > maxCredentialSpecLen {
		return CredentialSpec{}, fmt.Errorf("%w: spec text is too long", ErrCredentialInvalidSpec)
	}
	if spec.CascadeMode != "" {
		if protocol != CredentialProtocolAWG || route != CredentialRouteCascade {
			return CredentialSpec{}, fmt.Errorf("%w: cascade_mode is only valid for awg cascade", ErrCredentialInvalidSpec)
		}
		if !spec.CascadeMode.Valid() {
			return CredentialSpec{}, fmt.Errorf("%w: cascade_mode must be split or full", ErrCredentialInvalidSpec)
		}
	}
	if spec.Username != "" && (!validCredentialText(spec.Username, maxCredentialSpecLen) || strings.ContainsAny(spec.Username, "/\\\"'<>")) {
		return CredentialSpec{}, fmt.Errorf("%w: invalid username", ErrCredentialInvalidSpec)
	}
	if (protocol == CredentialProtocolQeli || protocol == CredentialProtocolTrustTunnel) && spec.Username != "" && !qeliCredentialNamePattern.MatchString(spec.Username) {
		return CredentialSpec{}, fmt.Errorf("%w: username must match [A-Za-z0-9._-]{1,64}", ErrCredentialInvalidSpec)
	}
	if spec.Listener != "" && (!validCredentialText(spec.Listener, maxCredentialSpecLen) || strings.ContainsAny(spec.Listener, "/\\")) {
		return CredentialSpec{}, fmt.Errorf("%w: invalid listener", ErrCredentialInvalidSpec)
	}
	if protocol == CredentialProtocolQeli && spec.Listener != "" && !qeliCredentialNamePattern.MatchString(spec.Listener) {
		return CredentialSpec{}, fmt.Errorf("%w: qeli profile name must match [A-Za-z0-9._-]{1,64}", ErrCredentialInvalidSpec)
	}
	if protocol == CredentialProtocolTrustTunnel && spec.Listener != "" {
		return CredentialSpec{}, fmt.Errorf("%w: listener is not used by trusttunnel", ErrCredentialInvalidSpec)
	}
	switch protocol {
	case CredentialProtocolAWG:
		if spec.ClientIP != "" {
			ip := net.ParseIP(spec.ClientIP)
			if ip == nil || ip.To4() == nil || ip.String() != spec.ClientIP {
				return CredentialSpec{}, fmt.Errorf("%w: client_ip must be a canonical IPv4 address", ErrCredentialInvalidSpec)
			}
			if !awgAddressAllowed(route, spec.ClientIP) {
				return CredentialSpec{}, fmt.Errorf("%w: client_ip is outside the allowed pool or reserved", ErrCredentialInvalidSpec)
			}
		}
	default:
		if spec.ClientIP != "" {
			return CredentialSpec{}, fmt.Errorf("%w: client_ip is only valid for awg", ErrCredentialInvalidSpec)
		}
	}
	return spec, nil
}

func normalizeCredentialLabel(label *string) (*string, error) {
	if label == nil {
		return nil, nil
	}
	if len(*label) > maxCredentialLabelLen || !validCredentialText(*label, maxCredentialLabelLen) {
		return nil, fmt.Errorf("%w: invalid label", ErrCredentialInvalid)
	}
	value := *label
	return &value, nil
}

// AWG pools are fixed by the CP-2 contract.
const (
	awgDirectPoolStart  = 32
	awgDirectPoolEnd    = 127
	awgCascadePoolStart = 128
	awgCascadePoolEnd   = 239
	awgCascadeNetwork   = "10.66.66.128/25"
)

var awgReservedOctets = map[int]bool{1: true, 11: true, 21: true, 22: true, 200: true}

func awgOctetFromIP(ip string) (int, bool) {
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return 0, false
	}
	v4 := parsed.To4()
	if v4 == nil || v4[0] != 10 || v4[1] != 66 || v4[2] != 66 {
		return 0, false
	}
	return int(v4[3]), true
}

func awgIPFromOctet(octet int) string {
	return fmt.Sprintf("10.66.66.%d", octet)
}

func awgAddressAllowed(route CredentialRoute, ip string) bool {
	octet, ok := awgOctetFromIP(ip)
	if !ok || awgReservedOctets[octet] {
		return false
	}
	switch route {
	case CredentialRouteDirect:
		return octet >= awgDirectPoolStart && octet <= awgDirectPoolEnd
	case CredentialRouteCascade:
		return octet >= awgCascadePoolStart && octet <= awgCascadePoolEnd
	default:
		return false
	}
}

func awgPoolRange(route CredentialRoute) (int, int, bool) {
	switch route {
	case CredentialRouteDirect:
		return awgDirectPoolStart, awgDirectPoolEnd, true
	case CredentialRouteCascade:
		return awgCascadePoolStart, awgCascadePoolEnd, true
	default:
		return 0, 0, false
	}
}

func publicCredential(c Credential) Credential {
	out := cloneCredential(c)
	if mode, ok := credentialAWGCascadeMode(out); ok {
		// Legacy records omit cascade_mode in storage; expose the effective
		// split mode in API responses without changing their checksum.
		out.Spec.CascadeMode = mode
	}
	return out
}

func cloneCredential(c Credential) Credential {
	if c.Label != nil {
		v := *c.Label
		c.Label = &v
	}
	if c.LastAppliedAt != nil {
		v := *c.LastAppliedAt
		c.LastAppliedAt = &v
	}
	return c
}

func cloneCredentialRecord(r credentialRecord) credentialRecord {
	r.Credential = cloneCredential(r.Credential)
	return r
}

func credentialChecksum(state credentialState) (string, error) {
	data, err := json.Marshal(state)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func marshalJSON(value any) ([]byte, error) {
	return json.Marshal(value)
}

func credentialRequestHash(parts ...any) (string, error) {
	data, err := marshalJSON(parts)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func credentialTimeEqual(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

func normalizeCredentialRecord(rec *credentialRecord) error {
	if rec == nil || !validCredentialUUID(rec.CredentialID) || !rec.Protocol.Valid() || !rec.Route.Valid() ||
		!rec.Kind.Valid() || !rec.State.Valid() || rec.Revision < 1 || rec.SecretVersion < 0 ||
		rec.CreatedAt.IsZero() || rec.UpdatedAt.IsZero() {
		return fmt.Errorf("%w: invalid credential record", ErrCredentialStateCorrupt)
	}
	if rec.Label != nil && (len(*rec.Label) > maxCredentialLabelLen || !validCredentialText(*rec.Label, maxCredentialLabelLen)) {
		return fmt.Errorf("%w: invalid credential label", ErrCredentialStateCorrupt)
	}
	spec, err := normalizeCredentialSpecForKind(rec.Kind, rec.Protocol, rec.Route, rec.Spec)
	if err != nil {
		return fmt.Errorf("%w: invalid credential spec: %v", ErrCredentialStateCorrupt, err)
	}
	rec.Spec = spec
	rec.CreatedAt = rec.CreatedAt.UTC()
	rec.UpdatedAt = rec.UpdatedAt.UTC()
	if rec.LastAppliedAt != nil {
		v := rec.LastAppliedAt.UTC()
		rec.LastAppliedAt = &v
	}
	if rec.Kind == CredentialKindManaged && rec.State == CredentialStateActive {
		if rec.SecretVersion < 1 || rec.Secret.empty() {
			return fmt.Errorf("%w: active managed credential is missing secret material", ErrCredentialStateCorrupt)
		}
	}
	switch rec.Protocol {
	case CredentialProtocolMieru, CredentialProtocolHy2:
		if rec.State == CredentialStateActive && rec.SecretVersion > 0 && rec.Secret.Password == "" {
			return fmt.Errorf("%w: active credential is missing password", ErrCredentialStateCorrupt)
		}
	case CredentialProtocolAWG:
		if rec.State == CredentialStateActive && rec.SecretVersion > 0 && (rec.Secret.PrivateKey == "" || rec.Secret.PresharedKey == "") {
			return fmt.Errorf("%w: active AWG credential is missing keys", ErrCredentialStateCorrupt)
		}
		if rec.Spec.ClientIP == "" {
			return fmt.Errorf("%w: AWG credential is missing client_ip", ErrCredentialStateCorrupt)
		}
	}
	return nil
}

func normalizeGateOperation(op *GateOperation) error {
	if op == nil || !validCredentialUUID(op.OperationID) || !validCredentialUUID(op.CredentialID) ||
		!op.Type.Valid() || !op.State.Valid() || op.CreatedAt.IsZero() || op.UpdatedAt.IsZero() {
		return fmt.Errorf("%w: invalid operation record", ErrCredentialStateCorrupt)
	}
	if op.RevisionAfter != nil && *op.RevisionAfter < 1 {
		return fmt.Errorf("%w: invalid operation revision", ErrCredentialStateCorrupt)
	}
	if op.SecretVersionAfter != nil && *op.SecretVersionAfter < 0 {
		return fmt.Errorf("%w: invalid operation secret version", ErrCredentialStateCorrupt)
	}
	op.CreatedAt = op.CreatedAt.UTC()
	op.UpdatedAt = op.UpdatedAt.UTC()
	return nil
}

type credentialState struct {
	Generation  uint64                      `json:"generation"`
	Credentials []credentialRecord          `json:"credentials"`
	Operations  []credentialOperationRecord `json:"operations"`
}

type credentialStateEnvelope struct {
	Version  int             `json:"version"`
	Checksum string          `json:"checksum"`
	State    credentialState `json:"state"`
}

const credentialStateVersion = 1

func cloneCredentialState(state credentialState) credentialState {
	out := credentialState{
		Generation:  state.Generation,
		Credentials: make([]credentialRecord, len(state.Credentials)),
		Operations:  make([]credentialOperationRecord, len(state.Operations)),
	}
	for i := range state.Credentials {
		out.Credentials[i] = cloneCredentialRecord(state.Credentials[i])
	}
	copy(out.Operations, state.Operations)
	for i := range out.Operations {
		op := &out.Operations[i]
		if op.RevisionAfter != nil {
			v := *op.RevisionAfter
			op.RevisionAfter = &v
		}
		if op.SecretVersionAfter != nil {
			v := *op.SecretVersionAfter
			op.SecretVersionAfter = &v
		}
		if op.Error != nil {
			v := *op.Error
			op.Error = &v
		}
		if op.Result != nil {
			v := cloneCredential(*op.Result)
			op.Result = &v
		}
	}
	return out
}

func validateAndNormalizeCredentialState(state *credentialState) error {
	if state == nil {
		return fmt.Errorf("%w: nil state", ErrCredentialStateCorrupt)
	}
	if state.Credentials == nil {
		state.Credentials = []credentialRecord{}
	}
	if state.Operations == nil {
		state.Operations = []credentialOperationRecord{}
	}
	ids := make(map[string]bool, len(state.Credentials))
	awgIPs := make(map[string]bool, len(state.Credentials))
	credentialByID := make(map[string]credentialRecord, len(state.Credentials))
	for i := range state.Credentials {
		rec := &state.Credentials[i]
		if err := normalizeCredentialRecord(rec); err != nil {
			return err
		}
		if ids[rec.CredentialID] {
			return fmt.Errorf("%w: duplicate credential id", ErrCredentialStateCorrupt)
		}
		ids[rec.CredentialID] = true
		if rec.Kind == CredentialKindManaged && rec.State == CredentialStateActive {
			if rec.Protocol == CredentialProtocolAWG {
				if awgIPs[rec.Spec.ClientIP] {
					return fmt.Errorf("%w: duplicate active AWG address", ErrCredentialStateCorrupt)
				}
				awgIPs[rec.Spec.ClientIP] = true
			}
		}
		credentialByID[rec.CredentialID] = cloneCredentialRecord(*rec)
	}
	slices.SortFunc(state.Credentials, func(a, b credentialRecord) int {
		return strings.Compare(a.CredentialID, b.CredentialID)
	})
	opIDs := make(map[string]bool, len(state.Operations))
	for i := range state.Operations {
		op := &state.Operations[i]
		if err := normalizeGateOperation(&op.GateOperation); err != nil {
			return err
		}
		if opIDs[op.OperationID] || len(op.RequestHash) != len(credentialHashZero) {
			return fmt.Errorf("%w: invalid or duplicate operation", ErrCredentialStateCorrupt)
		}
		if _, err := hex.DecodeString(op.RequestHash); err != nil {
			return fmt.Errorf("%w: invalid operation hash", ErrCredentialStateCorrupt)
		}
		opIDs[op.OperationID] = true
		if op.Result != nil {
			if _, ok := credentialByID[op.CredentialID]; !ok {
				return fmt.Errorf("%w: operation result references missing credential", ErrCredentialStateCorrupt)
			}
			cp := cloneCredential(*op.Result)
			if cp.CredentialID != op.CredentialID {
				return fmt.Errorf("%w: operation result credential mismatch", ErrCredentialStateCorrupt)
			}
			op.Result = &cp
		}
		if op.Error != nil && strings.TrimSpace(op.Error.Code) == "" {
			return fmt.Errorf("%w: invalid operation error", ErrCredentialStateCorrupt)
		}
	}
	if len(state.Operations) > maxCredentialOps {
		state.Operations = slices.Clone(state.Operations[len(state.Operations)-maxCredentialOps:])
	}
	slices.SortFunc(state.Credentials, func(a, b credentialRecord) int {
		return strings.Compare(a.CredentialID, b.CredentialID)
	})
	return nil
}

var credentialHashZero = make([]byte, sha256.Size*2)
