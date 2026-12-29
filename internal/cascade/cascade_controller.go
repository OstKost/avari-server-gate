package cascade

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

var (
	ErrCascadeNotConfigured        = errors.New("cascade is not configured")
	ErrCascadeExitUnavailable      = errors.New("cascade exit is unavailable")
	ErrCascadeActuationUnavailable = errors.New("cascade runtime actuation is unavailable")
	ErrCascadeActuationFailed      = errors.New("cascade actuation failed")
	ErrCascadeObservationFailed    = errors.New("cascade runtime observation failed")
	ErrCascadeNotConfirmed         = errors.New("cascade runtime state could not be confirmed")
)

// CascadeActuator is the boundary between durable cascade intent and a
// concrete datapath implementation. ApplyCascadeRoute must be idempotent for
// the same target, must touch only cascade traffic for protocol, and must leave
// Direct routes untouched. An empty target means fail closed for cascade
// traffic. ObserveCascadeRoute returns the confirmed target (or "" when
// cascade traffic is blocked); an error means the state is unknown.
type CascadeActuator interface {
	ApplyCascadeRoute(ctx context.Context, protocol CascadeProtocol, targetExit string) error
	ObserveCascadeRoute(ctx context.Context, protocol CascadeProtocol) (string, error)
}

// CascadeController persists an intent before calling an actuator and only
// records a confirmed active/unavailable state after observation. It does not
// choose exits, probe health or implement failover policy: those decisions
// remain blocked by the open Data Plane ADR and OQ-12.
type CascadeController struct {
	store          *CascadeStore
	actuator       CascadeActuator
	probe          CascadeProbe
	mu             sync.Mutex
	now            func() time.Time
	awgRouteStatus atomic.Pointer[awgRouteStatus]
}

func NewCascadeController(store *CascadeStore, actuator CascadeActuator) *CascadeController {
	if store == nil {
		store = NewCascadeStore("")
	}
	return &CascadeController{store: store, actuator: actuator, now: time.Now}
}

func (c *CascadeController) storePath() string { return c.store.path }

func (c *CascadeController) currentTime() time.Time {
	if c.now != nil {
		return c.now().UTC()
	}
	return time.Now().UTC()
}

func (c *CascadeController) withOperationLock(fn func() error) error {
	if c == nil {
		return ErrCascadeActuationUnavailable
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := validateCascadeStatePath(c.storePath()); err != nil {
		return err
	}
	lock, err := acquireCascadeLockFile(c.storePath() + ".operation.lock")
	if err != nil {
		return err
	}
	defer releaseCascadeStateLock(lock)
	return fn()
}

func findCascade(state *CascadeState, protocol CascadeProtocol) (*Cascade, bool) {
	if state == nil {
		return nil, false
	}
	for i := range state.Cascades {
		if state.Cascades[i].Protocol == protocol {
			return &state.Cascades[i], true
		}
	}
	return nil, false
}

func cloneCascade(c Cascade) Cascade {
	state := CascadeState{Cascades: []Cascade{c}}
	return cloneCascadeState(state).Cascades[0]
}

func (c *CascadeController) mutateCurrent(fn func(*CascadeState) error) (*CascadeState, error) {
	current, err := c.store.Load()
	if err != nil {
		return nil, err
	}
	return c.store.Update(current.Generation, fn)
}

// SetPool stores or replaces a protocol pool without touching the data plane.
// The returned cascade remains in "configured" until SwitchExit, Block or
// Recover confirms runtime state through an actuator.
func (c *CascadeController) SetPool(def CascadeDefinition) (*CascadeState, error) {
	var result *CascadeState
	err := c.withOperationLock(func() error {
		state, err := c.mutateCurrent(func(state *CascadeState) error {
			return state.Configure(def, c.currentTime())
		})
		if err != nil {
			return err
		}
		result = state
		return nil
	})
	return result, err
}

// List returns a copy of the durable state for read-only status views.
func (c *CascadeController) List() (*CascadeState, error) {
	if c == nil {
		return nil, ErrCascadeActuationUnavailable
	}
	state, err := c.store.Load()
	if err != nil {
		return nil, err
	}
	cp := cloneCascadeState(*state)
	return &cp, nil
}

func (c *CascadeController) Status(protocol CascadeProtocol) (*Cascade, error) {
	state, err := c.List()
	if err != nil {
		return nil, err
	}
	if !protocol.Valid() {
		return nil, fmt.Errorf("%w: unsupported protocol", ErrCascadeInvalid)
	}
	cascade, ok := findCascade(state, protocol)
	if !ok {
		return nil, ErrCascadeNotConfigured
	}
	cp := cloneCascade(*cascade)
	return &cp, nil
}

// SwitchExit durably records intent, applies the requested exit, and only
// reports success after ObserveCascadeRoute confirms it. It is the low-level
// primitive used by tests and controlled reconciliation; manual operator
// requests go through ManualSwitch which enforces the ADR healthy-exit rule.
func (c *CascadeController) SwitchExit(ctx context.Context, protocol CascadeProtocol, target string) (*Cascade, error) {
	if target == "" {
		return nil, fmt.Errorf("%w: target exit is required", ErrCascadeInvalid)
	}
	return c.applyTarget(ctx, protocol, target, "switch", false, false, "")
}

// Block attempts to fail closed cascade traffic for one protocol. Direct
// routes and other protocols are outside this actuator contract.
func (c *CascadeController) Block(ctx context.Context, protocol CascadeProtocol) (*Cascade, error) {
	return c.applyTarget(ctx, protocol, "", "fail_closed", false, false, "")
}

func (c *CascadeController) applyTarget(ctx context.Context, protocol CascadeProtocol, target, reason string, manual, forced bool, operationID string) (*Cascade, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if c == nil || c.actuator == nil {
		return nil, ErrCascadeActuationUnavailable
	}
	if !protocol.Valid() {
		return nil, fmt.Errorf("%w: unsupported protocol", ErrCascadeInvalid)
	}
	var result *Cascade
	var resultErr error
	err := c.withOperationLock(func() error {
		result, resultErr = c.applyTargetLocked(ctx, protocol, target, reason, manual, forced, operationID)
		return nil
	})
	if err != nil {
		return result, err
	}
	return result, resultErr
}

func (c *CascadeController) applyTargetLocked(ctx context.Context, protocol CascadeProtocol, target, reason string, manual, forced bool, operationID string) (*Cascade, error) {
	state, err := c.store.Load()
	if err != nil {
		return nil, err
	}
	cascade, ok := findCascade(state, protocol)
	if !ok {
		return nil, ErrCascadeNotConfigured
	}
	if cascade.Phase == CascadePhaseApplying || cascade.Phase == CascadePhaseUnknown {
		return nil, ErrCascadeRecoveryRequired
	}
	previousPhase := cascade.Phase
	previousActive := cascade.ActiveExit
	previousTarget := previousActive
	if target != "" {
		exit, exists := cascadeExitByID(*cascade, target)
		if !exists {
			return nil, fmt.Errorf("%w: unknown target exit", ErrCascadeInvalid)
		}
		if !exit.Enabled {
			return nil, fmt.Errorf("%w: target exit is disabled", ErrCascadeExitUnavailable)
		}
	}
	if (previousPhase == CascadePhaseActive && previousActive == target) ||
		(previousPhase == CascadePhaseUnavailable && target == "") {
		cp := cloneCascade(*cascade)
		return &cp, nil
	}

	now := c.currentTime()
	_, err = c.store.Update(state.Generation, func(state *CascadeState) error {
		cascade, ok := findCascade(state, protocol)
		if !ok {
			return ErrCascadeNotConfigured
		}
		if cascade.Phase == CascadePhaseApplying || cascade.Phase == CascadePhaseUnknown {
			return ErrCascadeRecoveryRequired
		}
		cascade.Phase = CascadePhaseApplying
		cascade.PendingExit = target
		cascade.PendingBlocked = target == ""
		cascade.UpdatedAt = now
		return nil
	})
	if err != nil {
		return nil, err
	}

	applyErr := c.actuator.ApplyCascadeRoute(ctx, protocol, target)
	observed, observeErr := c.actuator.ObserveCascadeRoute(ctx, protocol)

	current, err := c.store.Load()
	if err != nil {
		return nil, errors.Join(ErrCascadeNotConfirmed, err)
	}
	// Ensure the durable intent still belongs to this operation before
	// changing it. A concurrent external state change must not be masked.
	currentCascade, ok := findCascade(current, protocol)
	if !ok {
		return nil, errors.Join(ErrCascadeNotConfirmed, ErrCascadeNotConfigured)
	}
	if currentCascade.Phase != CascadePhaseApplying ||
		currentCascade.PendingExit != target || currentCascade.PendingBlocked != (target == "") {
		cp := cloneCascade(*currentCascade)
		return &cp, errors.Join(ErrCascadeNotConfirmed, ErrCascadeStateConflict)
	}

	updateNow := c.currentTime()
	if observeErr != nil {
		updated, updateErr := c.store.Update(current.Generation, func(state *CascadeState) error {
			cascade, ok := findCascade(state, protocol)
			if !ok {
				return ErrCascadeNotConfigured
			}
			cascade.Phase = CascadePhaseUnknown
			cascade.UpdatedAt = updateNow
			return nil
		})
		if updateErr != nil {
			return nil, errors.Join(ErrCascadeObservationFailed, updateErr)
		}
		if updatedCascade, ok := findCascade(updated, protocol); ok {
			cp := cloneCascade(*updatedCascade)
			return &cp, ErrCascadeObservationFailed
		}
		return nil, ErrCascadeObservationFailed
	}

	if observed == target {
		updated, updateErr := c.store.Update(current.Generation, func(state *CascadeState) error {
			cascade, ok := findCascade(state, protocol)
			if !ok {
				return ErrCascadeNotConfigured
			}
			confirmCascadeTarget(cascade, target, updateNow)
			cascade.LastSwitch = &CascadeSwitchRecord{
				OperationID: operationID,
				From:        previousTarget,
				To:          target,
				Reason:      reason,
				Manual:      manual,
				Forced:      forced,
				At:          updateNow,
			}
			if manual {
				cascade.ManualExit = target
			} else if target != "" && cascade.ManualExit != "" && cascade.ManualExit != target {
				cascade.ManualExit = ""
			}
			return nil
		})
		if updateErr != nil {
			return nil, errors.Join(ErrCascadeNotConfirmed, updateErr)
		}
		if updatedCascade, ok := findCascade(updated, protocol); ok {
			cp := cloneCascade(*updatedCascade)
			return &cp, nil
		}
		return nil, ErrCascadeNotConfirmed
	}

	if observed == previousTarget {
		updated, updateErr := c.store.Update(current.Generation, func(state *CascadeState) error {
			cascade, ok := findCascade(state, protocol)
			if !ok {
				return ErrCascadeNotConfigured
			}
			restoreCascadeTarget(cascade, previousTarget, updateNow)
			return nil
		})
		if updateErr != nil {
			return nil, errors.Join(ErrCascadeActuationFailed, updateErr)
		}
		cp := cloneCascade(*currentCascade)
		if updatedCascade, ok := findCascade(updated, protocol); ok {
			cp = cloneCascade(*updatedCascade)
		}
		if applyErr == nil {
			return &cp, fmt.Errorf("%w: runtime did not accept target", ErrCascadeActuationFailed)
		}
		return &cp, ErrCascadeActuationFailed
	}

	updated, updateErr := c.store.Update(current.Generation, func(state *CascadeState) error {
		cascade, ok := findCascade(state, protocol)
		if !ok {
			return ErrCascadeNotConfigured
		}
		cascade.Phase = CascadePhaseUnknown
		cascade.UpdatedAt = updateNow
		return nil
	})
	if updateErr != nil {
		return nil, errors.Join(ErrCascadeNotConfirmed, updateErr)
	}
	if updatedCascade, ok := findCascade(updated, protocol); ok {
		cp := cloneCascade(*updatedCascade)
		return &cp, ErrCascadeNotConfirmed
	}
	return nil, ErrCascadeNotConfirmed
}

func cascadeExitByID(cascade Cascade, id string) (CascadeExit, bool) {
	for _, exit := range cascade.Exits {
		if exit.ID == id {
			return exit, true
		}
	}
	return CascadeExit{}, false
}

func confirmCascadeTarget(cascade *Cascade, target string, now time.Time) {
	cascade.PendingExit = ""
	cascade.PendingBlocked = false
	if target == "" {
		cascade.Phase = CascadePhaseUnavailable
		cascade.ActiveExit = ""
	} else {
		cascade.Phase = CascadePhaseActive
		cascade.ActiveExit = target
	}
	cascade.UpdatedAt = now
}

func restoreCascadeTarget(cascade *Cascade, target string, now time.Time) {
	cascade.PendingExit = ""
	cascade.PendingBlocked = false
	if target == "" {
		cascade.Phase = CascadePhaseUnavailable
		cascade.ActiveExit = ""
	} else {
		cascade.Phase = CascadePhaseActive
		cascade.ActiveExit = target
	}
	cascade.UpdatedAt = now
}

func pendingCascadeTarget(cascade Cascade) (string, bool) {
	if cascade.PendingExit != "" {
		return cascade.PendingExit, true
	}
	if cascade.PendingBlocked {
		return "", true
	}
	return "", false
}

type CascadeRecoveryResult struct {
	Protocol CascadeProtocol `json:"protocol"`
	Outcome  string          `json:"outcome"`
	Phase    CascadePhase    `json:"phase"`
}

const (
	CascadeRecoveryConfirmed   = "confirmed"
	CascadeRecoveryRestored    = "restored"
	CascadeRecoveryUnavailable = "observed_unavailable"
	CascadeRecoveryUnknown     = "unknown"
	CascadeRecoverySkipped     = "skipped"
)

// Recover reconciles durable cascade state with observed runtime state. It is
// safe to call after a Gate restart or a lost actuator reply: applying and
// unknown intents are confirmed, restored to the previously observed target,
// or left explicitly unknown. It never guesses an exit or silently fails open.
func (c *CascadeController) Recover(ctx context.Context) ([]CascadeRecoveryResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if c == nil {
		return nil, ErrCascadeActuationUnavailable
	}
	var results []CascadeRecoveryResult
	var recoverErr error
	err := c.withOperationLock(func() error {
		state, err := c.store.Load()
		if err != nil {
			return err
		}
		for _, observedState := range state.Cascades {
			cascade := cloneCascade(observedState)
			if cascade.Phase == CascadePhaseConfigured {
				results = append(results, CascadeRecoveryResult{Protocol: cascade.Protocol, Outcome: CascadeRecoverySkipped, Phase: cascade.Phase})
				continue
			}
			if c.actuator == nil {
				recoverErr = errors.Join(recoverErr, ErrCascadeActuationUnavailable)
				results = append(results, CascadeRecoveryResult{Protocol: cascade.Protocol, Outcome: CascadeRecoveryUnknown, Phase: cascade.Phase})
				continue
			}
			observed, observeErr := c.actuator.ObserveCascadeRoute(ctx, cascade.Protocol)
			if observeErr != nil {
				phase := cascade.Phase
				if cascade.Phase != CascadePhaseUnknown {
					mutationTime := c.currentTime()
					updated, updateErr := c.updateCascadeProtocol(cascade.Protocol, func(cs *Cascade) error {
						cs.Phase = CascadePhaseUnknown
						cs.UpdatedAt = mutationTime
						return nil
					})
					if updateErr != nil {
						recoverErr = errors.Join(recoverErr, updateErr)
					}
					if updated != nil {
						phase = updated.Phase
					}
				}
				results = append(results, CascadeRecoveryResult{Protocol: cascade.Protocol, Outcome: CascadeRecoveryUnknown, Phase: phase})
				recoverErr = errors.Join(recoverErr, ErrCascadeObservationFailed)
				continue
			}

			mutationTime := c.currentTime()
			switch cascade.Phase {
			case CascadePhaseApplying:
				target, _ := pendingCascadeTarget(cascade)
				if observed == target {
					updated, updateErr := c.updateCascadeProtocol(cascade.Protocol, func(cs *Cascade) error {
						confirmCascadeTarget(cs, target, mutationTime)
						return nil
					})
					if updateErr != nil {
						recoverErr = errors.Join(recoverErr, updateErr)
						results = append(results, CascadeRecoveryResult{Protocol: cascade.Protocol, Outcome: CascadeRecoveryUnknown, Phase: CascadePhaseUnknown})
						continue
					}
					results = append(results, CascadeRecoveryResult{Protocol: cascade.Protocol, Outcome: CascadeRecoveryConfirmed, Phase: updated.Phase})
					continue
				}
				if observed == cascade.ActiveExit {
					updated, updateErr := c.updateCascadeProtocol(cascade.Protocol, func(cs *Cascade) error {
						restoreCascadeTarget(cs, cascade.ActiveExit, mutationTime)
						return nil
					})
					if updateErr != nil {
						recoverErr = errors.Join(recoverErr, updateErr)
						results = append(results, CascadeRecoveryResult{Protocol: cascade.Protocol, Outcome: CascadeRecoveryUnknown, Phase: CascadePhaseUnknown})
						continue
					}
					results = append(results, CascadeRecoveryResult{Protocol: cascade.Protocol, Outcome: CascadeRecoveryRestored, Phase: updated.Phase})
					continue
				}
				updated, updateErr := c.updateCascadeProtocol(cascade.Protocol, func(cs *Cascade) error {
					cs.Phase = CascadePhaseUnknown
					cs.UpdatedAt = mutationTime
					return nil
				})
				if updateErr != nil {
					recoverErr = errors.Join(recoverErr, updateErr)
				}
				phase := CascadePhaseUnknown
				if updated != nil {
					phase = updated.Phase
				}
				results = append(results, CascadeRecoveryResult{Protocol: cascade.Protocol, Outcome: CascadeRecoveryUnknown, Phase: phase})
				recoverErr = errors.Join(recoverErr, ErrCascadeNotConfirmed)

			case CascadePhaseActive:
				if observed == cascade.ActiveExit {
					results = append(results, CascadeRecoveryResult{Protocol: cascade.Protocol, Outcome: CascadeRecoveryConfirmed, Phase: CascadePhaseActive})
					continue
				}
				if observed == "" {
					updated, updateErr := c.updateCascadeProtocol(cascade.Protocol, func(cs *Cascade) error {
						confirmCascadeTarget(cs, "", mutationTime)
						return nil
					})
					if updateErr != nil {
						recoverErr = errors.Join(recoverErr, updateErr)
						results = append(results, CascadeRecoveryResult{Protocol: cascade.Protocol, Outcome: CascadeRecoveryUnknown, Phase: CascadePhaseUnknown})
						continue
					}
					results = append(results, CascadeRecoveryResult{Protocol: cascade.Protocol, Outcome: CascadeRecoveryUnavailable, Phase: updated.Phase})
					continue
				}
				updated, updateErr := c.updateCascadeProtocol(cascade.Protocol, func(cs *Cascade) error {
					cs.Phase = CascadePhaseUnknown
					cs.UpdatedAt = mutationTime
					return nil
				})
				if updateErr != nil {
					recoverErr = errors.Join(recoverErr, updateErr)
				}
				phase := CascadePhaseUnknown
				if updated != nil {
					phase = updated.Phase
				}
				results = append(results, CascadeRecoveryResult{Protocol: cascade.Protocol, Outcome: CascadeRecoveryUnknown, Phase: phase})
				recoverErr = errors.Join(recoverErr, ErrCascadeNotConfirmed)

			case CascadePhaseUnavailable:
				if observed == "" {
					results = append(results, CascadeRecoveryResult{Protocol: cascade.Protocol, Outcome: CascadeRecoveryConfirmed, Phase: CascadePhaseUnavailable})
					continue
				}
				updated, updateErr := c.updateCascadeProtocol(cascade.Protocol, func(cs *Cascade) error {
					cs.Phase = CascadePhaseUnknown
					cs.UpdatedAt = mutationTime
					return nil
				})
				if updateErr != nil {
					recoverErr = errors.Join(recoverErr, updateErr)
				}
				phase := CascadePhaseUnknown
				if updated != nil {
					phase = updated.Phase
				}
				results = append(results, CascadeRecoveryResult{Protocol: cascade.Protocol, Outcome: CascadeRecoveryUnknown, Phase: phase})
				recoverErr = errors.Join(recoverErr, ErrCascadeNotConfirmed)

			case CascadePhaseUnknown:
				target, hasTarget := pendingCascadeTarget(cascade)
				if !hasTarget && cascade.ActiveExit != "" {
					target, hasTarget = cascade.ActiveExit, true
				}
				if hasTarget && observed == target {
					updated, updateErr := c.updateCascadeProtocol(cascade.Protocol, func(cs *Cascade) error {
						confirmCascadeTarget(cs, target, mutationTime)
						return nil
					})
					if updateErr != nil {
						recoverErr = errors.Join(recoverErr, updateErr)
						results = append(results, CascadeRecoveryResult{Protocol: cascade.Protocol, Outcome: CascadeRecoveryUnknown, Phase: CascadePhaseUnknown})
						continue
					}
					results = append(results, CascadeRecoveryResult{Protocol: cascade.Protocol, Outcome: CascadeRecoveryConfirmed, Phase: updated.Phase})
					continue
				}
				results = append(results, CascadeRecoveryResult{Protocol: cascade.Protocol, Outcome: CascadeRecoveryUnknown, Phase: CascadePhaseUnknown})
				recoverErr = errors.Join(recoverErr, ErrCascadeNotConfirmed)

			default:
				results = append(results, CascadeRecoveryResult{Protocol: cascade.Protocol, Outcome: CascadeRecoveryUnknown, Phase: cascade.Phase})
				recoverErr = errors.Join(recoverErr, ErrCascadeNotConfirmed)
			}
		}
		return nil
	})
	if err != nil {
		return results, err
	}
	return results, recoverErr
}

// RestoreRuntime re-applies durable confirmed cascade state (active exit or
// fail-closed block) to the live datapath after a Gate or node restart. Boot
// recreates nftables maps and routing tables with defaults, while cascades.json
// still records the last confirmed exit; without this rewrite the monitor's
// healthy active exit is treated as sticky and the runtime stays on defaults.
func (c *CascadeController) RestoreRuntime(ctx context.Context) ([]CascadeRecoveryResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if c == nil {
		return nil, ErrCascadeActuationUnavailable
	}
	if c.actuator == nil {
		return nil, ErrCascadeActuationUnavailable
	}
	var results []CascadeRecoveryResult
	var restoreErr error
	err := c.withOperationLock(func() error {
		state, err := c.store.Load()
		if err != nil {
			return err
		}
		for _, observedState := range state.Cascades {
			cascade := cloneCascade(observedState)
			restoreUnknown := cascade.Phase == CascadePhaseUnknown && cascade.PendingExit == "" &&
				!cascade.PendingBlocked && cascade.ActiveExit != ""
			if cascade.Phase != CascadePhaseActive && cascade.Phase != CascadePhaseUnavailable && !restoreUnknown {
				results = append(results, CascadeRecoveryResult{Protocol: cascade.Protocol, Outcome: CascadeRecoverySkipped, Phase: cascade.Phase})
				continue
			}
			target := ""
			if cascade.Phase == CascadePhaseActive || restoreUnknown {
				target = cascade.ActiveExit
				if target == "" {
					continue
				}
				if _, ok := cascadeExitByID(cascade, target); !ok {
					restoreErr = errors.Join(restoreErr, ErrCascadeNotConfirmed)
					results = append(results, CascadeRecoveryResult{Protocol: cascade.Protocol, Outcome: CascadeRecoveryUnknown, Phase: cascade.Phase})
					continue
				}
			}
			applyErr := c.actuator.ApplyCascadeRoute(ctx, cascade.Protocol, target)
			observed, observeErr := c.actuator.ObserveCascadeRoute(ctx, cascade.Protocol)
			if applyErr != nil || observeErr != nil || observed != target {
				now := c.currentTime()
				updated, updateErr := c.updateCascadeProtocol(cascade.Protocol, func(cs *Cascade) error {
					cs.Phase = CascadePhaseUnknown
					cs.UpdatedAt = now
					return nil
				})
				if updateErr != nil {
					restoreErr = errors.Join(restoreErr, updateErr)
				}
				phase := cascade.Phase
				if updated != nil {
					phase = updated.Phase
				}
				results = append(results, CascadeRecoveryResult{Protocol: cascade.Protocol, Outcome: CascadeRecoveryUnknown, Phase: phase})
				restoreErr = errors.Join(restoreErr, ErrCascadeNotConfirmed)
				continue
			}
			if restoreUnknown {
				now := c.currentTime()
				updated, updateErr := c.updateCascadeProtocol(cascade.Protocol, func(cs *Cascade) error {
					confirmCascadeTarget(cs, target, now)
					return nil
				})
				if updateErr != nil {
					restoreErr = errors.Join(restoreErr, updateErr)
					results = append(results, CascadeRecoveryResult{Protocol: cascade.Protocol, Outcome: CascadeRecoveryUnknown, Phase: CascadePhaseUnknown})
					continue
				}
				phase := CascadePhaseActive
				if updated != nil {
					phase = updated.Phase
				}
				results = append(results, CascadeRecoveryResult{Protocol: cascade.Protocol, Outcome: CascadeRecoveryRestored, Phase: phase})
				continue
			}
			results = append(results, CascadeRecoveryResult{Protocol: cascade.Protocol, Outcome: CascadeRecoveryConfirmed, Phase: cascade.Phase})
		}
		return nil
	})
	if err != nil {
		return results, err
	}
	return results, restoreErr
}

func (c *CascadeController) updateCascadeProtocol(protocol CascadeProtocol, mutate func(*Cascade) error) (*Cascade, error) {
	state, err := c.mutateCurrent(func(state *CascadeState) error {
		cascade, ok := findCascade(state, protocol)
		if !ok {
			return ErrCascadeNotConfigured
		}
		return mutate(cascade)
	})
	if err != nil {
		return nil, err
	}
	cascade, ok := findCascade(state, protocol)
	if !ok {
		return nil, ErrCascadeNotConfigured
	}
	cp := cloneCascade(*cascade)
	return &cp, nil
}
