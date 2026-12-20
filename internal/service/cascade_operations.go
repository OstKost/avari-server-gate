package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
)

const maxCascadeOperations = 64

var (
	ErrCascadeOperationConflict = errors.New("cascade operation conflicts with an existing operation")
	ErrCascadeVersionConflict   = errors.New("cascade version conflict")
)

var cascadeOperationIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)

type CascadeApplySpec struct {
	Version      uint64               `json:"version"`
	Exits        []CascadeExit        `json:"exits"`
	HealthPolicy *CascadeHealthPolicy `json:"health_policy,omitempty"`
	SplitPolicy  *CascadeSplitPolicy  `json:"split_policy,omitempty"`
}

// ApplyCascade implements the versioned desired-state operation from ADR-036.
// The same operation ID with the same content is idempotent, the same ID with
// different content conflicts, and an older or conflicting version never
// changes state. Secrets are not part of this request; exit endpoints are
// public metadata and credentials remain locally provisioned.
func (c *CascadeController) ApplyCascade(operationID string, protocol CascadeProtocol, spec CascadeApplySpec) (*Cascade, error) {
	if c == nil {
		return nil, ErrCascadeActuationUnavailable
	}
	if err := validateCascadeOperationID(operationID); err != nil {
		return nil, err
	}
	if !protocol.Valid() {
		return nil, fmt.Errorf("%w: unsupported protocol", ErrCascadeInvalid)
	}
	if spec.Version == 0 {
		return nil, fmt.Errorf("%w: cascade version is required", ErrCascadeInvalid)
	}
	def, err := normalizeCascadeDefinition(CascadeDefinition{
		Protocol:     protocol,
		Exits:        spec.Exits,
		HealthPolicy: spec.HealthPolicy,
		SplitPolicy:  spec.SplitPolicy,
	})
	if err != nil {
		return nil, err
	}
	hashInput, err := json.Marshal(struct {
		Protocol   CascadeProtocol   `json:"protocol"`
		Version    uint64            `json:"version"`
		Definition CascadeDefinition `json:"definition"`
	}{Protocol: protocol, Version: spec.Version, Definition: def})
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(hashInput)
	requestHash := hex.EncodeToString(sum[:])

	var result *Cascade
	err = c.withOperationLock(func() error {
		state, err := c.store.Load()
		if err != nil {
			return err
		}
		for _, op := range state.Operations {
			if op.OperationID != operationID {
				continue
			}
			if op.Action != "apply" || op.RequestHash != requestHash || op.Protocol != protocol || op.Version != spec.Version {
				return ErrCascadeOperationConflict
			}
			cp := cloneCascade(op.Result)
			result = &cp
			return nil
		}
		cascade, existed := findCascade(state, protocol)
		if existed {
			if cascade.Phase == CascadePhaseApplying || cascade.Phase == CascadePhaseUnknown {
				return ErrCascadeRecoveryRequired
			}
			if spec.Version < cascade.Version {
				return ErrCascadeVersionConflict
			}
			if spec.Version == cascade.Version {
				if !cascadeDefinitionMatches(*cascade, def) {
					return ErrCascadeVersionConflict
				}
			}
		}
		now := c.currentTime()
		updated, err := c.store.Update(state.Generation, func(state *CascadeState) error {
			cascade, existed := findCascade(state, protocol)
			if existed {
				if cascade.Phase == CascadePhaseApplying || cascade.Phase == CascadePhaseUnknown {
					return ErrCascadeRecoveryRequired
				}
				if spec.Version < cascade.Version {
					return ErrCascadeVersionConflict
				}
				if spec.Version == cascade.Version && !cascadeDefinitionMatches(*cascade, def) {
					return ErrCascadeVersionConflict
				}
				if cascadeDefinitionMatches(*cascade, def) {
					cascade.Version = spec.Version
					cascade.UpdatedAt = now
				} else {
					replacement := newConfiguredCascade(def, now)
					replacement.Version = spec.Version
					for i := range state.Cascades {
						if state.Cascades[i].Protocol == protocol {
							state.Cascades[i] = replacement
							break
						}
					}
				}
			} else {
				created := newConfiguredCascade(def, now)
				created.Version = spec.Version
				state.Cascades = append(state.Cascades, created)
			}
			if err := validateAndNormalizeCascadeState(state); err != nil {
				return err
			}
			applied, ok := findCascade(state, protocol)
			if !ok {
				return ErrCascadeNotConfigured
			}
			record := CascadeOperationRecord{
				OperationID: operationID,
				Action:      "apply",
				Protocol:    protocol,
				RequestHash: requestHash,
				Version:     spec.Version,
				Result:      cloneCascade(*applied),
				At:          now,
			}
			state.Operations = append(state.Operations, record)
			if len(state.Operations) > maxCascadeOperations {
				state.Operations = slices.Clone(state.Operations[len(state.Operations)-maxCascadeOperations:])
			}
			return nil
		})
		if err != nil {
			return err
		}
		applied, ok := findCascade(updated, protocol)
		if !ok {
			return ErrCascadeNotConfigured
		}
		cp := cloneCascade(*applied)
		result = &cp
		return nil
	})
	return result, err
}

// ObserveCascade returns the public, secret-free runtime/desired snapshot for
// one protocol. Unknown or unconfirmed phases are returned as-is; callers must
// not treat them as success.
func (c *CascadeController) ObserveCascade(protocol CascadeProtocol) (*Cascade, error) {
	return c.Status(protocol)
}

func validateCascadeOperationID(operationID string) error {
	if !cascadeOperationIDPattern.MatchString(operationID) {
		return fmt.Errorf("%w: invalid operation id", ErrCascadeInvalid)
	}
	return nil
}

func cascadeOperationRequestHash(action string, protocol CascadeProtocol, version uint64, payload any) (string, error) {
	input, err := json.Marshal(struct {
		Action   string          `json:"action"`
		Protocol CascadeProtocol `json:"protocol"`
		Version  uint64          `json:"version"`
		Payload  any             `json:"payload"`
	}{Action: action, Protocol: protocol, Version: version, Payload: payload})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(input)
	return hex.EncodeToString(sum[:]), nil
}

func findCascadeOperation(state *CascadeState, operationID string) (*CascadeOperationRecord, bool) {
	for i := range state.Operations {
		if state.Operations[i].OperationID == operationID {
			return &state.Operations[i], true
		}
	}
	return nil, false
}

func checkCascadeOperationReplay(state *CascadeState, operationID, action string, protocol CascadeProtocol, version uint64, requestHash string) (*Cascade, bool, error) {
	record, ok := findCascadeOperation(state, operationID)
	if !ok {
		return nil, false, nil
	}
	if record.Action != action || record.Protocol != protocol || record.Version != version || record.RequestHash != requestHash {
		return nil, false, ErrCascadeOperationConflict
	}
	cp := cloneCascade(record.Result)
	return &cp, true, nil
}

func (c *CascadeController) appendCascadeOperationLocked(protocol CascadeProtocol, operationID, action string, requestHash string, version uint64, result *Cascade) (*CascadeState, error) {
	now := c.currentTime()
	return c.mutateCurrent(func(state *CascadeState) error {
		record := CascadeOperationRecord{
			OperationID: operationID,
			Action:      action,
			Protocol:    protocol,
			RequestHash: requestHash,
			Version:     version,
			Result:      cloneCascade(*result),
			At:          now,
		}
		state.Operations = append(state.Operations, record)
		if len(state.Operations) > maxCascadeOperations {
			state.Operations = slices.Clone(state.Operations[len(state.Operations)-maxCascadeOperations:])
		}
		return nil
	})
}

// ManualSwitchOperation is the versioned idempotent form of ManualSwitch.
// The expected version fences stale operator commands; the same operation ID
// with the same content returns the recorded result without re-applying.
func (c *CascadeController) ManualSwitchOperation(ctx context.Context, operationID string, protocol CascadeProtocol, target string, force bool, expectedVersion uint64) (*Cascade, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if c == nil || c.actuator == nil {
		return nil, ErrCascadeActuationUnavailable
	}
	if err := validateCascadeOperationID(operationID); err != nil {
		return nil, err
	}
	if !protocol.Valid() {
		return nil, fmt.Errorf("%w: unsupported protocol", ErrCascadeInvalid)
	}
	if target == "" {
		return nil, fmt.Errorf("%w: target exit is required", ErrCascadeInvalid)
	}
	if expectedVersion == 0 {
		return nil, fmt.Errorf("%w: cascade version is required", ErrCascadeInvalid)
	}
	requestHash, err := cascadeOperationRequestHash("switch", protocol, expectedVersion, struct {
		Target string `json:"target_exit"`
		Force  bool   `json:"force"`
	}{Target: target, Force: force})
	if err != nil {
		return nil, err
	}
	var result *Cascade
	var resultErr error
	err = c.withOperationLock(func() error {
		state, err := c.store.Load()
		if err != nil {
			return err
		}
		if replay, ok, err := checkCascadeOperationReplay(state, operationID, "switch", protocol, expectedVersion, requestHash); err != nil {
			return err
		} else if ok {
			result = replay
			return nil
		}
		cascade, ok := findCascade(state, protocol)
		if !ok {
			return ErrCascadeNotConfigured
		}
		if cascade.Version != expectedVersion {
			return ErrCascadeVersionConflict
		}
		current, opErr := c.manualSwitchLocked(ctx, protocol, target, force, operationID)
		result = current
		if opErr != nil {
			resultErr = opErr
			return nil
		}
		if current == nil {
			resultErr = ErrCascadeNotConfirmed
			return nil
		}
		updated, err := c.appendCascadeOperationLocked(protocol, operationID, "switch", requestHash, expectedVersion, current)
		if err != nil {
			return err
		}
		if applied, ok := findCascade(updated, protocol); ok {
			cp := cloneCascade(*applied)
			result = &cp
		}
		return nil
	})
	if err != nil {
		return result, err
	}
	return result, resultErr
}

// BlockOperation is the versioned idempotent fail-closed operation.
func (c *CascadeController) BlockOperation(ctx context.Context, operationID string, protocol CascadeProtocol, expectedVersion uint64) (*Cascade, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if c == nil || c.actuator == nil {
		return nil, ErrCascadeActuationUnavailable
	}
	if err := validateCascadeOperationID(operationID); err != nil {
		return nil, err
	}
	if !protocol.Valid() {
		return nil, fmt.Errorf("%w: unsupported protocol", ErrCascadeInvalid)
	}
	if expectedVersion == 0 {
		return nil, fmt.Errorf("%w: cascade version is required", ErrCascadeInvalid)
	}
	requestHash, err := cascadeOperationRequestHash("block", protocol, expectedVersion, struct{}{})
	if err != nil {
		return nil, err
	}
	var result *Cascade
	var resultErr error
	err = c.withOperationLock(func() error {
		state, err := c.store.Load()
		if err != nil {
			return err
		}
		if replay, ok, err := checkCascadeOperationReplay(state, operationID, "block", protocol, expectedVersion, requestHash); err != nil {
			return err
		} else if ok {
			result = replay
			return nil
		}
		cascade, ok := findCascade(state, protocol)
		if !ok {
			return ErrCascadeNotConfigured
		}
		if cascade.Version != expectedVersion {
			return ErrCascadeVersionConflict
		}
		current, opErr := c.applyTargetLocked(ctx, protocol, "", "fail_closed", false, false, operationID)
		result = current
		if opErr != nil {
			resultErr = opErr
			return nil
		}
		if current == nil {
			resultErr = ErrCascadeNotConfirmed
			return nil
		}
		updated, err := c.appendCascadeOperationLocked(protocol, operationID, "block", requestHash, expectedVersion, current)
		if err != nil {
			return err
		}
		if applied, ok := findCascade(updated, protocol); ok {
			cp := cloneCascade(*applied)
			result = &cp
		}
		return nil
	})
	if err != nil {
		return result, err
	}
	return result, resultErr
}

// RefreshOperation is the versioned idempotent probe-and-failover operation.
func (c *CascadeController) RefreshOperation(ctx context.Context, operationID string, protocol CascadeProtocol, expectedVersion uint64) (*Cascade, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if c == nil {
		return nil, ErrCascadeActuationUnavailable
	}
	if err := validateCascadeOperationID(operationID); err != nil {
		return nil, err
	}
	if !protocol.Valid() {
		return nil, fmt.Errorf("%w: unsupported protocol", ErrCascadeInvalid)
	}
	if expectedVersion == 0 {
		return nil, fmt.Errorf("%w: cascade version is required", ErrCascadeInvalid)
	}
	if c.getProbe() == nil {
		return nil, ErrCascadeProbeUnavailable
	}
	requestHash, err := cascadeOperationRequestHash("refresh", protocol, expectedVersion, struct{}{})
	if err != nil {
		return nil, err
	}
	var result *Cascade
	var resultErr error
	err = c.withOperationLock(func() error {
		state, err := c.store.Load()
		if err != nil {
			return err
		}
		if replay, ok, err := checkCascadeOperationReplay(state, operationID, "refresh", protocol, expectedVersion, requestHash); err != nil {
			return err
		} else if ok {
			result = replay
			return nil
		}
		cascade, ok := findCascade(state, protocol)
		if !ok {
			return ErrCascadeNotConfigured
		}
		if cascade.Version != expectedVersion {
			return ErrCascadeVersionConflict
		}
		if cascade.Phase == CascadePhaseApplying || cascade.Phase == CascadePhaseUnknown {
			return ErrCascadeRecoveryRequired
		}
		current, opErr := c.probeAndFailoverLocked(ctx, protocol, operationID)
		result = current
		if opErr != nil {
			resultErr = opErr
			return nil
		}
		if current == nil {
			resultErr = ErrCascadeNotConfirmed
			return nil
		}
		updated, err := c.appendCascadeOperationLocked(protocol, operationID, "refresh", requestHash, expectedVersion, current)
		if err != nil {
			return err
		}
		if applied, ok := findCascade(updated, protocol); ok {
			cp := cloneCascade(*applied)
			result = &cp
		}
		return nil
	})
	if err != nil {
		return result, err
	}
	return result, resultErr
}
