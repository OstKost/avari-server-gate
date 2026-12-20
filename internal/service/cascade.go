package service

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Cascade state is the Gate-local durable model for the planned three-entry
// cascade topology. It stores only public identifiers, endpoint metadata and
// observed/desired control state. Exit credentials are intentionally absent:
// their provisioning and storage depend on the still-open OQ-12 and the Data
// Plane ADR (E05-S01-T01). This model does not mutate the data plane.
const (
	DefaultCascadeStatePath = "/var/lib/avari-server-gate/cascades.json"
	cascadeStateVersion     = 1
	maxCascadeStateBytes    = 1 << 20
	maxCascadeExits         = 32
	maxCascadePriority      = 10000
)

var (
	ErrCascadeInvalid          = errors.New("invalid cascade definition")
	ErrCascadeStateInvalid     = errors.New("invalid cascade state")
	ErrCascadeStateUnsafe      = errors.New("unsafe cascade state file")
	ErrCascadeStateCorrupt     = errors.New("corrupt cascade state")
	ErrCascadeStateConflict    = errors.New("cascade state generation conflict")
	ErrCascadeStateBusy        = errors.New("cascade state writer busy")
	ErrCascadeRecoveryRequired = errors.New("cascade switch requires runtime reconciliation")
)

type CascadeProtocol string

const (
	CascadeProtocolMieru     CascadeProtocol = "mieru"
	CascadeProtocolHysteria2 CascadeProtocol = "hy2"
	CascadeProtocolAmneziaWG CascadeProtocol = "awg"
)

func (p CascadeProtocol) Valid() bool {
	return p == CascadeProtocolMieru || p == CascadeProtocolHysteria2 || p == CascadeProtocolAmneziaWG
}

func cascadeProtocolRank(p CascadeProtocol) int {
	switch p {
	case CascadeProtocolMieru:
		return 0
	case CascadeProtocolHysteria2:
		return 1
	case CascadeProtocolAmneziaWG:
		return 2
	default:
		return 3
	}
}

type CascadeExit struct {
	ID       string `json:"id"`
	Endpoint string `json:"endpoint"`
	Priority int    `json:"priority"`
	Enabled  bool   `json:"enabled"`
}

type CascadeDefinition struct {
	Protocol     CascadeProtocol      `json:"protocol"`
	Exits        []CascadeExit        `json:"exits"`
	HealthPolicy *CascadeHealthPolicy `json:"health_policy,omitempty"`
	SplitPolicy  *CascadeSplitPolicy  `json:"split_policy,omitempty"`
}

type CascadePhase string

const (
	CascadePhaseConfigured  CascadePhase = "configured"
	CascadePhaseApplying    CascadePhase = "applying"
	CascadePhaseActive      CascadePhase = "active"
	CascadePhaseUnavailable CascadePhase = "unavailable"
	CascadePhaseUnknown     CascadePhase = "unknown"
)

func (p CascadePhase) Valid() bool {
	switch p {
	case CascadePhaseConfigured, CascadePhaseApplying, CascadePhaseActive, CascadePhaseUnavailable, CascadePhaseUnknown:
		return true
	default:
		return false
	}
}

type CascadeExitHealthState string

const (
	CascadeHealthUnknown   CascadeExitHealthState = "unknown"
	CascadeHealthHealthy   CascadeExitHealthState = "healthy"
	CascadeHealthUnhealthy CascadeExitHealthState = "unhealthy"
)

func (h CascadeExitHealthState) Valid() bool {
	return h == CascadeHealthUnknown || h == CascadeHealthHealthy || h == CascadeHealthUnhealthy
}

type CascadeExitHealth struct {
	ExitID               string                 `json:"exit_id"`
	State                CascadeExitHealthState `json:"state"`
	ConsecutiveFailures  int                    `json:"consecutive_failures"`
	ConsecutiveSuccesses int                    `json:"consecutive_successes"`
	CooldownUntil        *time.Time             `json:"cooldown_until,omitempty"`
	CheckedAt            *time.Time             `json:"checked_at,omitempty"`
}

type CascadeSwitchRecord struct {
	OperationID string    `json:"operation_id,omitempty"`
	From        string    `json:"from,omitempty"`
	To          string    `json:"to,omitempty"`
	Reason      string    `json:"reason"`
	Manual      bool      `json:"manual,omitempty"`
	Forced      bool      `json:"forced,omitempty"`
	At          time.Time `json:"at"`
}

type Cascade struct {
	Protocol       CascadeProtocol      `json:"protocol"`
	Version        uint64               `json:"version"`
	Exits          []CascadeExit        `json:"exits"`
	Phase          CascadePhase         `json:"phase"`
	ActiveExit     string               `json:"active_exit,omitempty"`
	PendingExit    string               `json:"pending_exit,omitempty"`
	PendingBlocked bool                 `json:"pending_blocked,omitempty"`
	ManualExit     string               `json:"manual_exit,omitempty"`
	HealthPolicy   CascadeHealthPolicy  `json:"health_policy"`
	SplitPolicy    CascadeSplitPolicy   `json:"split_policy"`
	ExitHealth     []CascadeExitHealth  `json:"exit_health"`
	LastSwitch     *CascadeSwitchRecord `json:"last_switch,omitempty"`
	UpdatedAt      time.Time            `json:"updated_at"`
}

type CascadeOperationRecord struct {
	OperationID string          `json:"operation_id"`
	Action      string          `json:"action"`
	Protocol    CascadeProtocol `json:"protocol"`
	RequestHash string          `json:"request_hash"`
	Version     uint64          `json:"version"`
	Result      Cascade         `json:"result"`
	At          time.Time       `json:"at"`
}

type CascadeState struct {
	Generation uint64                   `json:"generation"`
	Cascades   []Cascade                `json:"cascades"`
	Operations []CascadeOperationRecord `json:"operations"`
}

type cascadeStateEnvelope struct {
	Version  int          `json:"version"`
	Checksum string       `json:"checksum"`
	State    CascadeState `json:"state"`
}

var cascadeExitIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

func validateCascadeExitID(id string) error {
	if !cascadeExitIDPattern.MatchString(id) {
		return fmt.Errorf("%w: invalid exit identifier", ErrCascadeInvalid)
	}
	return nil
}

func validateCascadeHost(host string) error {
	if host == "" || len(host) > 253 {
		return fmt.Errorf("%w: invalid exit endpoint host", ErrCascadeInvalid)
	}
	if ip := net.ParseIP(host); ip != nil {
		if strings.Contains(host, "%") {
			return fmt.Errorf("%w: endpoint zones are not allowed", ErrCascadeInvalid)
		}
		return nil
	}
	labels := strings.Split(host, ".")
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return fmt.Errorf("%w: invalid exit endpoint host", ErrCascadeInvalid)
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-' {
				return fmt.Errorf("%w: invalid exit endpoint host", ErrCascadeInvalid)
			}
		}
	}
	return nil
}

func validateCascadeEndpoint(endpoint string) error {
	if endpoint == "" || strings.TrimSpace(endpoint) != endpoint || strings.ContainsAny(endpoint, " \t\r\n/@?#\\") {
		return fmt.Errorf("%w: invalid exit endpoint", ErrCascadeInvalid)
	}
	host, portText, err := net.SplitHostPort(endpoint)
	if err != nil {
		return fmt.Errorf("%w: invalid exit endpoint", ErrCascadeInvalid)
	}
	if err := validateCascadeHost(host); err != nil {
		return err
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 || strconv.Itoa(port) != portText {
		return fmt.Errorf("%w: invalid exit endpoint port", ErrCascadeInvalid)
	}
	return nil
}

func normalizeCascadeDefinition(def CascadeDefinition) (CascadeDefinition, error) {
	if !def.Protocol.Valid() {
		return CascadeDefinition{}, fmt.Errorf("%w: unsupported protocol", ErrCascadeInvalid)
	}
	if len(def.Exits) == 0 || len(def.Exits) > maxCascadeExits {
		return CascadeDefinition{}, fmt.Errorf("%w: exit pool size is out of range", ErrCascadeInvalid)
	}
	exits := make([]CascadeExit, len(def.Exits))
	copy(exits, def.Exits)
	ids := make(map[string]bool, len(exits))
	endpoints := make(map[string]bool, len(exits))
	priorities := make(map[int]bool, len(exits))
	enabled := 0
	for i := range exits {
		exit := &exits[i]
		if err := validateCascadeExitID(exit.ID); err != nil {
			return CascadeDefinition{}, err
		}
		if ids[exit.ID] {
			return CascadeDefinition{}, fmt.Errorf("%w: duplicate exit identifier", ErrCascadeInvalid)
		}
		ids[exit.ID] = true
		if err := validateCascadeEndpoint(exit.Endpoint); err != nil {
			return CascadeDefinition{}, err
		}
		endpointKey := strings.ToLower(exit.Endpoint)
		if endpoints[endpointKey] {
			return CascadeDefinition{}, fmt.Errorf("%w: duplicate exit endpoint", ErrCascadeInvalid)
		}
		endpoints[endpointKey] = true
		if exit.Priority < 1 || exit.Priority > maxCascadePriority {
			return CascadeDefinition{}, fmt.Errorf("%w: exit priority is out of range", ErrCascadeInvalid)
		}
		if priorities[exit.Priority] {
			return CascadeDefinition{}, fmt.Errorf("%w: duplicate exit priority", ErrCascadeInvalid)
		}
		priorities[exit.Priority] = true
		if exit.Enabled {
			enabled++
		}
	}
	if enabled == 0 {
		return CascadeDefinition{}, fmt.Errorf("%w: exit pool has no enabled exits", ErrCascadeInvalid)
	}
	slices.SortFunc(exits, func(a, b CascadeExit) int {
		if a.Priority != b.Priority {
			return a.Priority - b.Priority
		}
		return strings.Compare(a.ID, b.ID)
	})
	healthPolicy, err := normalizeCascadeHealthPolicy(func() CascadeHealthPolicy {
		if def.HealthPolicy != nil {
			return *def.HealthPolicy
		}
		return CascadeHealthPolicy{}
	}())
	if err != nil {
		return CascadeDefinition{}, err
	}
	splitPolicy, err := normalizeCascadeSplitPolicy(func() CascadeSplitPolicy {
		if def.SplitPolicy != nil {
			return *def.SplitPolicy
		}
		return CascadeSplitPolicy{}
	}())
	if err != nil {
		return CascadeDefinition{}, err
	}
	return CascadeDefinition{
		Protocol:     def.Protocol,
		Exits:        exits,
		HealthPolicy: &healthPolicy,
		SplitPolicy:  &splitPolicy,
	}, nil
}

func newConfiguredCascade(def CascadeDefinition, now time.Time) Cascade {
	health := make([]CascadeExitHealth, len(def.Exits))
	for i, exit := range def.Exits {
		health[i] = CascadeExitHealth{ExitID: exit.ID, State: CascadeHealthUnknown}
	}
	slices.SortFunc(health, func(a, b CascadeExitHealth) int { return strings.Compare(a.ExitID, b.ExitID) })
	healthPolicy := DefaultCascadeHealthPolicy()
	if def.HealthPolicy != nil {
		healthPolicy = *def.HealthPolicy
	}
	splitPolicy := DefaultCascadeSplitPolicy()
	if def.SplitPolicy != nil {
		splitPolicy = *def.SplitPolicy
		splitPolicy.Rules = slices.Clone(splitPolicy.Rules)
	}
	return Cascade{
		Protocol:     def.Protocol,
		Version:      1,
		Exits:        slices.Clone(def.Exits),
		Phase:        CascadePhaseConfigured,
		HealthPolicy: healthPolicy,
		SplitPolicy:  splitPolicy,
		ExitHealth:   health,
		UpdatedAt:    now.UTC(),
	}
}

func cascadeDefinitionMatches(c Cascade, def CascadeDefinition) bool {
	if c.Protocol != def.Protocol || !slices.Equal(c.Exits, def.Exits) {
		return false
	}
	if def.HealthPolicy == nil || def.SplitPolicy == nil {
		return false
	}
	return c.HealthPolicy == *def.HealthPolicy && cascadeSplitRulesEqual(c.SplitPolicy.Rules, def.SplitPolicy.Rules) &&
		c.SplitPolicy.Version == def.SplitPolicy.Version && c.SplitPolicy.DefaultAction == def.SplitPolicy.DefaultAction
}

// Configure stores or replaces one protocol pool. Repeating the identical
// definition is a no-op. Replacing a pool clears runtime observations because
// they no longer describe the configured exit set. It refuses to discard a
// durable in-flight switch until runtime reconciliation has resolved it.
func (s *CascadeState) Configure(def CascadeDefinition, now time.Time) error {
	if s == nil {
		return ErrCascadeStateInvalid
	}
	normalized, err := normalizeCascadeDefinition(def)
	if err != nil {
		return err
	}
	if now.IsZero() {
		now = time.Now()
	}
	for i := range s.Cascades {
		existing := &s.Cascades[i]
		if existing.Protocol != normalized.Protocol {
			continue
		}
		if existing.Phase == CascadePhaseApplying {
			return ErrCascadeRecoveryRequired
		}
		if cascadeDefinitionMatches(*existing, normalized) {
			return nil
		}
		version := existing.Version + 1
		if version == 0 {
			version = 1
		}
		replacement := newConfiguredCascade(normalized, now)
		replacement.Version = version
		s.Cascades[i] = replacement
		return validateAndNormalizeCascadeState(s)
	}
	s.Cascades = append(s.Cascades, newConfiguredCascade(normalized, now))
	return validateAndNormalizeCascadeState(s)
}

func normalizeCascadeHealth(health []CascadeExitHealth, exits []CascadeExit) ([]CascadeExitHealth, error) {
	byID := make(map[string]CascadeExit, len(exits))
	for _, exit := range exits {
		byID[exit.ID] = exit
	}
	if len(health) != len(exits) {
		return nil, fmt.Errorf("%w: exit health must cover the full pool", ErrCascadeStateInvalid)
	}
	out := make([]CascadeExitHealth, len(health))
	copy(out, health)
	seen := make(map[string]bool, len(out))
	for i := range out {
		item := &out[i]
		if _, ok := byID[item.ExitID]; !ok || seen[item.ExitID] {
			return nil, fmt.Errorf("%w: invalid or duplicate exit health entry", ErrCascadeStateInvalid)
		}
		seen[item.ExitID] = true
		if !item.State.Valid() || item.ConsecutiveFailures < 0 || item.ConsecutiveSuccesses < 0 {
			return nil, fmt.Errorf("%w: invalid exit health state", ErrCascadeStateInvalid)
		}
		if item.CheckedAt != nil {
			if item.CheckedAt.IsZero() {
				return nil, fmt.Errorf("%w: invalid health timestamp", ErrCascadeStateInvalid)
			}
			checked := item.CheckedAt.UTC()
			item.CheckedAt = &checked
		}
		if item.CooldownUntil != nil {
			if item.CooldownUntil.IsZero() {
				return nil, fmt.Errorf("%w: invalid cooldown timestamp", ErrCascadeStateInvalid)
			}
			cooldown := item.CooldownUntil.UTC()
			item.CooldownUntil = &cooldown
		}
	}
	slices.SortFunc(out, func(a, b CascadeExitHealth) int { return strings.Compare(a.ExitID, b.ExitID) })
	return out, nil
}

func normalizeCascade(c Cascade) (Cascade, error) {
	def, err := normalizeCascadeDefinition(CascadeDefinition{
		Protocol:     c.Protocol,
		Exits:        c.Exits,
		HealthPolicy: &c.HealthPolicy,
		SplitPolicy:  &c.SplitPolicy,
	})
	if err != nil {
		return Cascade{}, err
	}
	if !c.Phase.Valid() || c.UpdatedAt.IsZero() {
		return Cascade{}, fmt.Errorf("%w: invalid phase or timestamp", ErrCascadeStateInvalid)
	}
	if c.HealthPolicy != (CascadeHealthPolicy{}) {
		if _, err := normalizeCascadeHealthPolicy(c.HealthPolicy); err != nil {
			return Cascade{}, err
		}
	}
	enabled := make(map[string]bool, len(def.Exits))
	for _, exit := range def.Exits {
		enabled[exit.ID] = exit.Enabled
	}
	requireExit := func(field, id string, needEnabled bool) error {
		if id == "" {
			return nil
		}
		isEnabled, ok := enabled[id]
		if !ok || (needEnabled && !isEnabled) {
			return fmt.Errorf("%w: %s references an unknown or disabled exit", ErrCascadeStateInvalid, field)
		}
		return nil
	}
	if err := requireExit("active_exit", c.ActiveExit, false); err != nil {
		return Cascade{}, err
	}
	if err := requireExit("pending_exit", c.PendingExit, true); err != nil {
		return Cascade{}, err
	}
	if err := requireExit("manual_exit", c.ManualExit, true); err != nil {
		return Cascade{}, err
	}
	if c.PendingBlocked && c.PendingExit != "" {
		return Cascade{}, fmt.Errorf("%w: pending exit and pending block are mutually exclusive", ErrCascadeStateInvalid)
	}
	switch c.Phase {
	case CascadePhaseConfigured:
		if c.ActiveExit != "" || c.PendingExit != "" || c.PendingBlocked {
			return Cascade{}, fmt.Errorf("%w: configured cascade has runtime state", ErrCascadeStateInvalid)
		}
	case CascadePhaseApplying:
		if (c.PendingExit == "") == !c.PendingBlocked {
			return Cascade{}, fmt.Errorf("%w: applying cascade must have one pending target", ErrCascadeStateInvalid)
		}
	case CascadePhaseActive:
		if c.ActiveExit == "" || c.PendingExit != "" || c.PendingBlocked {
			return Cascade{}, fmt.Errorf("%w: active cascade has inconsistent exits", ErrCascadeStateInvalid)
		}
	case CascadePhaseUnavailable:
		if c.ActiveExit != "" || c.PendingExit != "" || c.PendingBlocked {
			return Cascade{}, fmt.Errorf("%w: unavailable cascade has active state", ErrCascadeStateInvalid)
		}
	}
	if c.LastSwitch != nil {
		if c.LastSwitch.At.IsZero() || len(c.LastSwitch.Reason) == 0 || len(c.LastSwitch.Reason) > 32 {
			return Cascade{}, fmt.Errorf("%w: invalid switch record", ErrCascadeStateInvalid)
		}
		if c.LastSwitch.OperationID != "" && !cascadeOperationIDPattern.MatchString(c.LastSwitch.OperationID) {
			return Cascade{}, fmt.Errorf("%w: invalid switch operation id", ErrCascadeStateInvalid)
		}
		for _, r := range c.LastSwitch.Reason {
			if (r < 'a' || r > 'z') && r != '_' {
				return Cascade{}, fmt.Errorf("%w: invalid switch reason", ErrCascadeStateInvalid)
			}
		}
		if c.LastSwitch.From != "" {
			if _, ok := enabled[c.LastSwitch.From]; !ok {
				return Cascade{}, fmt.Errorf("%w: unknown previous exit in switch record", ErrCascadeStateInvalid)
			}
		}
		if c.LastSwitch.To != "" {
			if _, ok := enabled[c.LastSwitch.To]; !ok {
				return Cascade{}, fmt.Errorf("%w: unknown target exit in switch record", ErrCascadeStateInvalid)
			}
		}
		at := c.LastSwitch.At.UTC()
		c.LastSwitch.At = at
	}
	health, err := normalizeCascadeHealth(c.ExitHealth, def.Exits)
	if err != nil {
		return Cascade{}, err
	}
	if c.Version == 0 {
		c.Version = 1
	}
	c.Exits = def.Exits
	c.HealthPolicy = *def.HealthPolicy
	c.SplitPolicy = *def.SplitPolicy
	c.SplitPolicy.Rules = slices.Clone(def.SplitPolicy.Rules)
	c.ExitHealth = health
	c.UpdatedAt = c.UpdatedAt.UTC()
	return c, nil
}

func validateAndNormalizeCascadeState(state *CascadeState) error {
	if state.Cascades == nil {
		state.Cascades = []Cascade{}
	}
	if state.Operations == nil {
		state.Operations = []CascadeOperationRecord{}
	}
	seenOps := make(map[string]bool, len(state.Operations))
	for i := range state.Operations {
		op := &state.Operations[i]
		if op.Action == "" {
			op.Action = "apply"
		}
		switch op.Action {
		case "apply", "switch", "block", "refresh":
		default:
			return fmt.Errorf("%w: invalid cascade operation action", ErrCascadeStateInvalid)
		}
		if op.OperationID == "" || seenOps[op.OperationID] || !op.Protocol.Valid() ||
			len(op.RequestHash) != sha256.Size*2 || op.Version == 0 || op.At.IsZero() {
			return fmt.Errorf("%w: invalid cascade operation record", ErrCascadeStateInvalid)
		}
		if _, err := hex.DecodeString(op.RequestHash); err != nil {
			return fmt.Errorf("%w: invalid cascade operation hash", ErrCascadeStateInvalid)
		}
		seenOps[op.OperationID] = true
		result, err := normalizeCascade(op.Result)
		if err != nil || result.Protocol != op.Protocol || result.Version != op.Version {
			return fmt.Errorf("%w: invalid cascade operation result", ErrCascadeStateInvalid)
		}
		op.Result = result
		op.At = op.At.UTC()
	}
	seen := make(map[CascadeProtocol]bool, len(state.Cascades))
	out := make([]Cascade, len(state.Cascades))
	for i, c := range state.Cascades {
		if seen[c.Protocol] {
			return fmt.Errorf("%w: duplicate cascade protocol", ErrCascadeStateInvalid)
		}
		seen[c.Protocol] = true
		normalized, err := normalizeCascade(c)
		if err != nil {
			return err
		}
		out[i] = normalized
	}
	slices.SortFunc(out, func(a, b Cascade) int {
		return cascadeProtocolRank(a.Protocol) - cascadeProtocolRank(b.Protocol)
	})
	state.Cascades = out
	return nil
}

func (s *CascadeState) Validate() error {
	if s == nil {
		return ErrCascadeStateInvalid
	}
	cp := cloneCascadeState(*s)
	return validateAndNormalizeCascadeState(&cp)
}

func cloneCascadeState(state CascadeState) CascadeState {
	cp := CascadeState{
		Generation: state.Generation,
		Cascades:   make([]Cascade, len(state.Cascades)),
		Operations: make([]CascadeOperationRecord, len(state.Operations)),
	}
	copy(cp.Cascades, state.Cascades)
	copy(cp.Operations, state.Operations)
	for i := range cp.Operations {
		op := &cp.Operations[i]
		op.Result = cloneCascade(op.Result)
	}
	for i := range cp.Cascades {
		c := &cp.Cascades[i]
		c.Exits = slices.Clone(c.Exits)
		c.SplitPolicy.Rules = slices.Clone(c.SplitPolicy.Rules)
		if c.LastSwitch != nil {
			last := *c.LastSwitch
			c.LastSwitch = &last
		}
		c.ExitHealth = slices.Clone(c.ExitHealth)
		for j := range c.ExitHealth {
			if c.ExitHealth[j].CheckedAt != nil {
				v := *c.ExitHealth[j].CheckedAt
				c.ExitHealth[j].CheckedAt = &v
			}
			if c.ExitHealth[j].CooldownUntil != nil {
				v := *c.ExitHealth[j].CooldownUntil
				c.ExitHealth[j].CooldownUntil = &v
			}
		}
	}
	return cp
}

func cascadeStateChecksum(state CascadeState) (string, error) {
	data, err := json.Marshal(state)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func decodeStrictCascadeJSON(data []byte, out any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(out); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("unexpected trailing JSON")
		}
		return err
	}
	return nil
}

type CascadeStore struct {
	path  string
	mu    sync.Mutex
	fault func(stage string) error
}

func NewCascadeStore(path string) *CascadeStore {
	if path == "" {
		path = DefaultCascadeStatePath
	}
	return &CascadeStore{path: path}
}

func (s *CascadeStore) Path() string {
	return s.path
}

func validateCascadeStatePath(path string) error {
	if path == "" || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return ErrCascadeStateUnsafe
	}
	return nil
}

func ensureCascadeStateDir(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("prepare cascade state directory: %w", err)
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return ErrCascadeStateUnsafe
	}
	return nil
}

func (s *CascadeStore) Load() (*CascadeState, error) {
	if err := validateCascadeStatePath(s.path); err != nil {
		return nil, err
	}
	state, err := readCascadeState(s.path)
	if err != nil {
		return nil, err
	}
	return &state, nil
}

func readCascadeState(path string) (CascadeState, error) {
	dirInfo, err := os.Lstat(filepath.Dir(path))
	if err == nil {
		if !dirInfo.IsDir() || dirInfo.Mode()&os.ModeSymlink != 0 {
			return CascadeState{}, ErrCascadeStateUnsafe
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return CascadeState{}, err
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return CascadeState{Cascades: []Cascade{}, Operations: []CascadeOperationRecord{}}, nil
	}
	if err != nil {
		return CascadeState{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return CascadeState{}, ErrCascadeStateUnsafe
	}
	if os.Geteuid() == 0 {
		if stat, ok := info.Sys().(*syscall.Stat_t); ok && stat.Uid != 0 {
			return CascadeState{}, ErrCascadeStateUnsafe
		}
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return CascadeState{}, ErrCascadeStateUnsafe
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return CascadeState{}, ErrCascadeStateUnsafe
	}
	data, err := io.ReadAll(io.LimitReader(file, maxCascadeStateBytes+1))
	if err != nil || len(data) > maxCascadeStateBytes {
		return CascadeState{}, fmt.Errorf("%w: state size is out of bounds", ErrCascadeStateCorrupt)
	}
	var envelope cascadeStateEnvelope
	if err := decodeStrictCascadeJSON(data, &envelope); err != nil {
		return CascadeState{}, fmt.Errorf("%w: %v", ErrCascadeStateCorrupt, err)
	}
	if envelope.Version != cascadeStateVersion {
		return CascadeState{}, fmt.Errorf("%w: unsupported version", ErrCascadeStateCorrupt)
	}
	if err := validateAndNormalizeCascadeState(&envelope.State); err != nil {
		return CascadeState{}, err
	}
	checksum, err := cascadeStateChecksum(envelope.State)
	if err != nil || len(envelope.Checksum) != sha256.Size*2 ||
		subtle.ConstantTimeCompare([]byte(checksum), []byte(envelope.Checksum)) != 1 {
		return CascadeState{}, fmt.Errorf("%w: integrity check failed", ErrCascadeStateCorrupt)
	}
	return envelope.State, nil
}

func writeCascadeState(path string, state CascadeState) error {
	if err := validateAndNormalizeCascadeState(&state); err != nil {
		return err
	}
	checksum, err := cascadeStateChecksum(state)
	if err != nil {
		return err
	}
	data, err := json.Marshal(cascadeStateEnvelope{Version: cascadeStateVersion, Checksum: checksum, State: state})
	if err != nil {
		return err
	}
	if len(data) > maxCascadeStateBytes {
		return fmt.Errorf("%w: state size is out of bounds", ErrCascadeStateCorrupt)
	}
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return ErrCascadeStateUnsafe
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := ensureCascadeStateDir(path); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	file, err := os.CreateTemp(dir, ".cascade-state-*")
	if err != nil {
		return err
	}
	tmp := file.Name()
	defer os.Remove(tmp)
	if err := file.Chmod(0600); err != nil {
		file.Close()
		return err
	}
	if err := writeAll(file, data); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	return syncDirectory(dir)
}

func acquireCascadeLockFile(lockPath string) (*os.File, error) {
	if err := ensureCascadeStateDir(lockPath); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, ErrCascadeStateUnsafe
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		file.Close()
		return nil, ErrCascadeStateUnsafe
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, ErrCascadeStateBusy
		}
		return nil, err
	}
	return file, nil
}

func acquireCascadeStateLock(path string) (*os.File, error) {
	return acquireCascadeLockFile(path + ".lock")
}

func releaseCascadeStateLock(file *os.File) {
	if file == nil {
		return
	}
	_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
	_ = file.Close()
}

// Update performs an optimistic-concurrency update under an exclusive file
// lock. Mutations are validated and persisted atomically; a failed mutation or
// write leaves the previous file intact. Identical results are not rewritten
// and keep the same generation.
func (s *CascadeStore) Update(expectedGeneration uint64, mutate func(*CascadeState) error) (*CascadeState, error) {
	if mutate == nil {
		return nil, fmt.Errorf("%w: missing mutation", ErrCascadeInvalid)
	}
	if err := validateCascadeStatePath(s.path); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	lock, err := acquireCascadeStateLock(s.path)
	if err != nil {
		return nil, err
	}
	defer releaseCascadeStateLock(lock)

	current, err := readCascadeState(s.path)
	if err != nil {
		return nil, err
	}
	if current.Generation != expectedGeneration {
		return nil, ErrCascadeStateConflict
	}
	next := cloneCascadeState(current)
	if err := mutate(&next); err != nil {
		return nil, err
	}
	if err := validateAndNormalizeCascadeState(&next); err != nil {
		return nil, err
	}
	if equalCascadeState(next, current) {
		return &current, nil
	}
	next.Generation = current.Generation + 1
	if err := s.write(next); err != nil {
		return nil, err
	}
	cp := cloneCascadeState(next)
	return &cp, nil
}

func equalCascadeState(a, b CascadeState) bool {
	ja, errA := json.Marshal(a)
	jb, errB := json.Marshal(b)
	return errA == nil && errB == nil && bytes.Equal(ja, jb)
}

func (s *CascadeStore) write(state CascadeState) error {
	if s.fault != nil {
		if err := s.fault("before_write"); err != nil {
			return err
		}
	}
	if err := writeCascadeState(s.path, state); err != nil {
		return err
	}
	if s.fault != nil {
		return s.fault("after_write")
	}
	return nil
}
