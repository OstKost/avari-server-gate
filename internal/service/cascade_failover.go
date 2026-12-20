package service

import (
	"context"
	"errors"
	"fmt"
	"time"
)

var (
	ErrCascadeProbeUnavailable  = errors.New("cascade health probe is unavailable")
	ErrCascadeExitNotHealthy    = errors.New("cascade exit is not healthy")
	ErrCascadeStaleObservation  = errors.New("cascade health observation is stale")
	ErrCascadePolicyUnavailable = errors.New("cascade split policy evaluation failed")
)

// CascadeProbe checks the real datapath of one Exit for one protocol. A nil
// error means the probe target was actually reached through that Exit.
type CascadeProbe interface {
	ProbeCascadeExit(ctx context.Context, protocol CascadeProtocol, exit CascadeExit) error
}

func (c *CascadeController) SetProbe(probe CascadeProbe) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.probe = probe
	c.mu.Unlock()
}

func (c *CascadeController) getProbe() CascadeProbe {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.probe
}

func findCascadeHealth(cascade *Cascade, exitID string) (*CascadeExitHealth, bool) {
	for i := range cascade.ExitHealth {
		if cascade.ExitHealth[i].ExitID == exitID {
			return &cascade.ExitHealth[i], true
		}
	}
	return nil, false
}

// RecordHealth applies one probe result using the cascade's versioned health
// policy. Hysteresis is explicit: failures become unhealthy only after the
// configured threshold, recovery becomes healthy only after the success
// threshold, and unknown is never treated as healthy.
func (c *CascadeController) RecordHealth(protocol CascadeProtocol, exitID string, success bool, at time.Time) (*Cascade, error) {
	if c == nil {
		return nil, ErrCascadeActuationUnavailable
	}
	if !protocol.Valid() {
		return nil, fmt.Errorf("%w: unsupported protocol", ErrCascadeInvalid)
	}
	if exitID == "" {
		return nil, fmt.Errorf("%w: exit id is required", ErrCascadeInvalid)
	}
	if at.IsZero() {
		at = c.currentTime()
	} else {
		at = at.UTC()
	}
	var result *Cascade
	err := c.withOperationLock(func() error {
		state, err := c.mutateCurrent(func(state *CascadeState) error {
			cascade, ok := findCascade(state, protocol)
			if !ok {
				return ErrCascadeNotConfigured
			}
			if _, ok := cascadeExitByID(*cascade, exitID); !ok {
				return fmt.Errorf("%w: unknown exit", ErrCascadeInvalid)
			}
			health, ok := findCascadeHealth(cascade, exitID)
			if !ok {
				return ErrCascadeStateInvalid
			}
			if health.CheckedAt != nil && at.Before(*health.CheckedAt) {
				return ErrCascadeStaleObservation
			}
			policy := cascade.HealthPolicy
			checked := at
			health.CheckedAt = &checked
			if success {
				health.ConsecutiveFailures = 0
				health.ConsecutiveSuccesses++
				if health.State != CascadeHealthHealthy && health.ConsecutiveSuccesses >= policy.SuccessThreshold {
					health.State = CascadeHealthHealthy
				}
				if health.CooldownUntil != nil && !health.CooldownUntil.After(at) {
					health.CooldownUntil = nil
				}
			} else {
				health.ConsecutiveSuccesses = 0
				health.ConsecutiveFailures++
				if health.ConsecutiveFailures >= policy.FailureThreshold {
					health.State = CascadeHealthUnhealthy
					until := at.Add(time.Duration(policy.CooldownSeconds) * time.Second)
					health.CooldownUntil = &until
				}
			}
			cascade.UpdatedAt = at
			return nil
		})
		if err != nil {
			return err
		}
		if cascade, ok := findCascade(state, protocol); ok {
			cp := cloneCascade(*cascade)
			result = &cp
		}
		return nil
	})
	return result, err
}

// ManualSwitch applies an operator-selected Exit only when it is enabled and
// currently healthy, unless an explicit audited force is requested. A forced
// switch still requires observation confirmation before success is reported.
func (c *CascadeController) ManualSwitch(ctx context.Context, protocol CascadeProtocol, target string, force bool) (*Cascade, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if target == "" {
		return nil, fmt.Errorf("%w: target exit is required", ErrCascadeInvalid)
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
		state, err := c.store.Load()
		if err != nil {
			return err
		}
		cascade, ok := findCascade(state, protocol)
		if !ok {
			return ErrCascadeNotConfigured
		}
		if cascade.Phase == CascadePhaseApplying || cascade.Phase == CascadePhaseUnknown {
			return ErrCascadeRecoveryRequired
		}
		exit, exists := cascadeExitByID(*cascade, target)
		if !exists {
			return fmt.Errorf("%w: unknown target exit", ErrCascadeInvalid)
		}
		if !exit.Enabled {
			return fmt.Errorf("%w: target exit is disabled", ErrCascadeExitUnavailable)
		}
		health, hasHealth := findCascadeHealth(cascade, target)
		now := c.currentTime()
		healthy := hasHealth && health.State == CascadeHealthHealthy &&
			(health.CooldownUntil == nil || !health.CooldownUntil.After(now))
		if !force && !healthy {
			resultErr = ErrCascadeExitNotHealthy
			cp := cloneCascade(*cascade)
			result = &cp
			return nil
		}
		reason := "manual"
		if force {
			reason = "manual_forced"
		}
		result, resultErr = c.applyTargetLocked(ctx, protocol, target, reason, true, force)
		return nil
	})
	if err != nil {
		return result, err
	}
	return result, resultErr
}

// Failover selects the next allowed Exit from observed health. It keeps a
// healthy active Exit (sticky, no automatic failback), selects the lowest
// priority healthy enabled Exit outside cooldown otherwise, and blocks cascade
// traffic when no Exit qualifies.
func (c *CascadeController) Failover(ctx context.Context, protocol CascadeProtocol) (*Cascade, error) {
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
		state, err := c.store.Load()
		if err != nil {
			return err
		}
		cascade, ok := findCascade(state, protocol)
		if !ok {
			return ErrCascadeNotConfigured
		}
		if cascade.Phase == CascadePhaseApplying || cascade.Phase == CascadePhaseUnknown {
			return ErrCascadeRecoveryRequired
		}
		now := c.currentTime()
		if cascade.Phase == CascadePhaseActive && cascade.ActiveExit != "" {
			if exit, ok := cascadeExitByID(*cascade, cascade.ActiveExit); ok && exit.Enabled {
				if health, ok := findCascadeHealth(cascade, exit.ID); ok && health.State == CascadeHealthHealthy {
					cp := cloneCascade(*cascade)
					result = &cp
					return nil
				}
			}
		}
		target := ""
		for _, exit := range cascade.Exits {
			if !exit.Enabled {
				continue
			}
			health, ok := findCascadeHealth(cascade, exit.ID)
			if !ok || health.State != CascadeHealthHealthy {
				continue
			}
			if health.CooldownUntil != nil && health.CooldownUntil.After(now) {
				continue
			}
			target = exit.ID
			break
		}
		if cascade.Phase == CascadePhaseUnavailable && target == "" {
			cp := cloneCascade(*cascade)
			result = &cp
			return nil
		}
		reason := "failover"
		if target == "" {
			reason = "fail_closed"
		}
		result, resultErr = c.applyTargetLocked(ctx, protocol, target, reason, false, false)
		return nil
	})
	if err != nil {
		return result, err
	}
	return result, resultErr
}

// ProbeAndFailover runs the configured probe for every enabled Exit, records
// the observed health and then applies the resulting sticky decision.
func (c *CascadeController) ProbeAndFailover(ctx context.Context, protocol CascadeProtocol) (*Cascade, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if c == nil {
		return nil, ErrCascadeActuationUnavailable
	}
	if !protocol.Valid() {
		return nil, fmt.Errorf("%w: unsupported protocol", ErrCascadeInvalid)
	}
	probe := c.getProbe()
	if probe == nil {
		return nil, ErrCascadeProbeUnavailable
	}
	state, err := c.store.Load()
	if err != nil {
		return nil, err
	}
	cascade, ok := findCascade(state, protocol)
	if !ok {
		return nil, ErrCascadeNotConfigured
	}
	exits := append([]CascadeExit(nil), cascade.Exits...)
	for _, exit := range exits {
		if !exit.Enabled {
			continue
		}
		probeErr := probe.ProbeCascadeExit(ctx, protocol, exit)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		at := c.currentTime()
		if _, err := c.RecordHealth(protocol, exit.ID, probeErr == nil, at); err != nil {
			return nil, err
		}
	}
	return c.Failover(ctx, protocol)
}
