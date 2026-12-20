package service

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

type fakeCascadeProbe struct {
	mu       sync.Mutex
	failures map[CascadeProtocol]map[string]bool
	calls    []cascadeApplyCall
}

func newFakeCascadeProbe() *fakeCascadeProbe {
	return &fakeCascadeProbe{failures: make(map[CascadeProtocol]map[string]bool)}
}

func (p *fakeCascadeProbe) fail(protocol CascadeProtocol, exitID string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.failures[protocol] == nil {
		p.failures[protocol] = make(map[string]bool)
	}
	p.failures[protocol][exitID] = true
}

func (p *fakeCascadeProbe) ProbeCascadeExit(ctx context.Context, protocol CascadeProtocol, exit CascadeExit) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, cascadeApplyCall{protocol: protocol, target: exit.ID})
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if p.failures[protocol][exit.ID] {
		return errors.New("synthetic egress probe failed")
	}
	return nil
}

func (p *fakeCascadeProbe) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.calls)
}

func failoverTestController(t *testing.T, policy CascadeHealthPolicy, exits ...string) (*CascadeController, *fakeCascadeActuator, time.Time) {
	t.Helper()
	ctrl, actuator, _ := cascadeControllerFixture(t)
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	ctrl.now = func() time.Time { return now }
	def := CascadeDefinition{
		Protocol:     CascadeProtocolMieru,
		HealthPolicy: &policy,
		Exits:        make([]CascadeExit, 0, len(exits)),
	}
	for i, id := range exits {
		def.Exits = append(def.Exits, CascadeExit{
			ID:       id,
			Endpoint: id + ".example.net:" + []string{"28621", "8461", "51821"}[i%3],
			Priority: i + 1,
			Enabled:  true,
		})
	}
	if _, err := ctrl.SetPool(def); err != nil {
		t.Fatalf("SetPool: %v", err)
	}
	return ctrl, actuator, now
}

func recordHealthSuccess(t *testing.T, ctrl *CascadeController, protocol CascadeProtocol, exitID string, count int, at time.Time) {
	t.Helper()
	for i := 0; i < count; i++ {
		if _, err := ctrl.RecordHealth(protocol, exitID, true, at); err != nil {
			t.Fatalf("RecordHealth success %d: %v", i+1, err)
		}
	}
}

func recordHealthFailure(t *testing.T, ctrl *CascadeController, protocol CascadeProtocol, exitID string, count int, at time.Time) {
	t.Helper()
	for i := 0; i < count; i++ {
		if _, err := ctrl.RecordHealth(protocol, exitID, false, at); err != nil {
			t.Fatalf("RecordHealth failure %d: %v", i+1, err)
		}
	}
}

func TestCascadeRecordHealthHysteresisAndStaleObservation(t *testing.T) {
	policy := CascadeHealthPolicy{IntervalSeconds: 5, TimeoutSeconds: 2, FailureThreshold: 3, SuccessThreshold: 2, CooldownSeconds: 30}
	ctrl, _, now := failoverTestController(t, policy, "narsil")
	protocol := CascadeProtocolMieru

	// Below failure threshold the exit stays unknown, never healthy.
	recordHealthFailure(t, ctrl, protocol, "narsil", 2, now)
	cascade, err := ctrl.Status(protocol)
	if err != nil {
		t.Fatal(err)
	}
	h := cascade.ExitHealth[0]
	if h.State != CascadeHealthUnknown || h.ConsecutiveFailures != 2 || h.CooldownUntil != nil {
		t.Fatalf("health after two failures = %+v", h)
	}
	recordHealthFailure(t, ctrl, protocol, "narsil", 1, now)
	cascade, _ = ctrl.Status(protocol)
	h = cascade.ExitHealth[0]
	if h.State != CascadeHealthUnhealthy || h.ConsecutiveFailures != 3 || h.CooldownUntil == nil || !h.CooldownUntil.Equal(now.Add(30*time.Second)) {
		t.Fatalf("health after threshold = %+v", h)
	}

	// Recovery requires the success threshold; one success is not enough.
	recordHealthSuccess(t, ctrl, protocol, "narsil", 1, now.Add(time.Second))
	cascade, _ = ctrl.Status(protocol)
	h = cascade.ExitHealth[0]
	if h.State != CascadeHealthUnhealthy || h.ConsecutiveSuccesses != 1 || h.ConsecutiveFailures != 0 {
		t.Fatalf("health after one success = %+v", h)
	}
	recordHealthSuccess(t, ctrl, protocol, "narsil", 1, now.Add(2*time.Second))
	cascade, _ = ctrl.Status(protocol)
	h = cascade.ExitHealth[0]
	if h.State != CascadeHealthHealthy || h.ConsecutiveSuccesses != 2 {
		t.Fatalf("health after two successes = %+v", h)
	}
	if h.CooldownUntil == nil || !h.CooldownUntil.Equal(now.Add(30*time.Second)) {
		t.Fatalf("cooldown was dropped before expiry: %+v", h)
	}

	if _, err := ctrl.RecordHealth(protocol, "narsil", true, now.Add(time.Second)); !errors.Is(err, ErrCascadeStaleObservation) {
		t.Fatalf("stale observation accepted: %v", err)
	}
	if _, err := ctrl.RecordHealth(protocol, "missing", true, now.Add(time.Minute)); !errors.Is(err, ErrCascadeInvalid) {
		t.Fatalf("unknown exit accepted: %v", err)
	}
}

func TestCascadeFailoverStickyNoFailbackAndFailClosed(t *testing.T) {
	policy := CascadeHealthPolicy{IntervalSeconds: 5, TimeoutSeconds: 2, FailureThreshold: 2, SuccessThreshold: 2, CooldownSeconds: 30}
	ctrl, actuator, now := failoverTestController(t, policy, "narsil", "bree", "fangorn")
	protocol := CascadeProtocolMieru

	for _, exit := range []string{"narsil", "bree", "fangorn"} {
		recordHealthSuccess(t, ctrl, protocol, exit, 2, now)
	}
	cascade, err := ctrl.Failover(context.Background(), protocol)
	if err != nil {
		t.Fatalf("initial failover: %v", err)
	}
	if cascade.Phase != CascadePhaseActive || cascade.ActiveExit != "narsil" {
		t.Fatalf("initial active = %+v", cascade)
	}
	if cascade.LastSwitch == nil || cascade.LastSwitch.Reason != "failover" || cascade.LastSwitch.To != "narsil" {
		t.Fatalf("last switch = %+v", cascade.LastSwitch)
	}
	if actuator.route(protocol) != "narsil" || len(actuator.calls()) != 1 {
		t.Fatalf("actuator after initial failover route=%q calls=%+v", actuator.route(protocol), actuator.calls())
	}

	// Healthy active Exit is sticky even when another Exit has better priority.
	recordHealthFailure(t, ctrl, protocol, "bree", 0, now)
	if _, err := ctrl.Failover(context.Background(), protocol); err != nil {
		t.Fatal(err)
	}
	if len(actuator.calls()) != 1 {
		t.Fatalf("sticky healthy active caused switch: %+v", actuator.calls())
	}

	// Active fails: choose the next priority healthy Exit.
	recordHealthFailure(t, ctrl, protocol, "narsil", 2, now.Add(time.Second))
	cascade, err = ctrl.Failover(context.Background(), protocol)
	if err != nil {
		t.Fatalf("failover after active failure: %v", err)
	}
	if cascade.ActiveExit != "bree" || actuator.route(protocol) != "bree" {
		t.Fatalf("failover chose %q / route %q", cascade.ActiveExit, actuator.route(protocol))
	}
	if cascade.LastSwitch.Reason != "failover" || cascade.LastSwitch.From != "narsil" {
		t.Fatalf("failover record = %+v", cascade.LastSwitch)
	}

	// Priority Exit recovers after cooldown: no automatic failback.
	recordHealthSuccess(t, ctrl, protocol, "narsil", 2, now.Add(40*time.Second))
	callsBefore := len(actuator.calls())
	cascade, err = ctrl.Failover(context.Background(), protocol)
	if err != nil {
		t.Fatal(err)
	}
	if cascade.ActiveExit != "bree" || len(actuator.calls()) != callsBefore {
		t.Fatalf("automatic failback happened: active=%q calls=%+v", cascade.ActiveExit, actuator.calls())
	}

	// Active fails again: the healthy recovered narsil is now the only
	// eligible reserve and is selected because the active is unhealthy.
	recordHealthFailure(t, ctrl, protocol, "bree", 2, now.Add(45*time.Second))
	recordHealthFailure(t, ctrl, protocol, "fangorn", 2, now.Add(45*time.Second))
	cascade, err = ctrl.Failover(context.Background(), protocol)
	if err != nil {
		t.Fatalf("failover after active failure: %v", err)
	}
	if cascade.ActiveExit != "narsil" || actuator.route(protocol) != "narsil" {
		t.Fatalf("expected recovery of healthy reserve, got active=%q route=%q", cascade.ActiveExit, actuator.route(protocol))
	}

	// Active fails and all remaining exits are unhealthy -> fail closed.
	recordHealthFailure(t, ctrl, protocol, "narsil", 2, now.Add(50*time.Second))
	cascade, err = ctrl.Failover(context.Background(), protocol)
	if err != nil {
		t.Fatalf("fail closed: %v", err)
	}
	if cascade.Phase != CascadePhaseUnavailable || cascade.ActiveExit != "" || actuator.route(protocol) != "" {
		t.Fatalf("fail closed state = %+v route=%q", cascade, actuator.route(protocol))
	}
	if cascade.LastSwitch == nil || cascade.LastSwitch.Reason != "fail_closed" || cascade.LastSwitch.To != "" {
		t.Fatalf("fail closed record = %+v", cascade.LastSwitch)
	}
	callsBefore = len(actuator.calls())
	if _, err := ctrl.Failover(context.Background(), protocol); err != nil {
		t.Fatal(err)
	}
	if len(actuator.calls()) != callsBefore {
		t.Fatalf("repeated fail closed called actuator again: %+v", actuator.calls())
	}
}

func TestCascadeFailoverRespectsCooldownUntilExpiry(t *testing.T) {
	policy := CascadeHealthPolicy{IntervalSeconds: 5, TimeoutSeconds: 2, FailureThreshold: 1, SuccessThreshold: 1, CooldownSeconds: 30}
	ctrl, actuator, now := failoverTestController(t, policy, "narsil", "bree")
	protocol := CascadeProtocolMieru

	recordHealthFailure(t, ctrl, protocol, "narsil", 1, now)
	recordHealthSuccess(t, ctrl, protocol, "bree", 1, now)
	if _, err := ctrl.Failover(context.Background(), protocol); err != nil {
		t.Fatal(err)
	}
	if actuator.route(protocol) != "bree" {
		t.Fatalf("route = %q", actuator.route(protocol))
	}

	// narsil recovers health but its cooldown has not expired. If bree fails,
	// there is no eligible Exit yet, so cascade must fail closed.
	recordHealthSuccess(t, ctrl, protocol, "narsil", 1, now.Add(5*time.Second))
	recordHealthFailure(t, ctrl, protocol, "bree", 1, now.Add(5*time.Second))
	cascade, err := ctrl.Failover(context.Background(), protocol)
	if err != nil {
		t.Fatal(err)
	}
	if cascade.Phase != CascadePhaseUnavailable || actuator.route(protocol) != "" {
		t.Fatalf("cooldown ignored: state=%+v route=%q", cascade, actuator.route(protocol))
	}

	// After cooldown expiry the healthy narsil becomes eligible again.
	ctrl.now = func() time.Time { return now.Add(31 * time.Second) }
	cascade, err = ctrl.Failover(context.Background(), protocol)
	if err != nil {
		t.Fatal(err)
	}
	if cascade.Phase != CascadePhaseActive || cascade.ActiveExit != "narsil" || actuator.route(protocol) != "narsil" {
		t.Fatalf("after cooldown = %+v route=%q", cascade, actuator.route(protocol))
	}
}

func TestCascadeManualSwitchRequiresHealthyUnlessForced(t *testing.T) {
	policy := CascadeHealthPolicy{IntervalSeconds: 5, TimeoutSeconds: 2, FailureThreshold: 1, SuccessThreshold: 1, CooldownSeconds: 30}
	ctrl, actuator, now := failoverTestController(t, policy, "narsil", "bree")
	protocol := CascadeProtocolMieru

	if _, err := ctrl.ManualSwitch(context.Background(), protocol, "narsil", false); !errors.Is(err, ErrCascadeExitNotHealthy) {
		t.Fatalf("manual switch to unknown-health exit = %v", err)
	}
	if len(actuator.calls()) != 0 {
		t.Fatalf("rejected manual switch reached actuator: %+v", actuator.calls())
	}
	recordHealthSuccess(t, ctrl, protocol, "narsil", 1, now)
	recordHealthSuccess(t, ctrl, protocol, "bree", 1, now)
	cascade, err := ctrl.ManualSwitch(context.Background(), protocol, "bree", false)
	if err != nil {
		t.Fatalf("healthy manual switch: %v", err)
	}
	if cascade.ActiveExit != "bree" || cascade.ManualExit != "bree" || !cascade.LastSwitch.Manual || cascade.LastSwitch.Reason != "manual" {
		t.Fatalf("manual state = %+v switch=%+v", cascade, cascade.LastSwitch)
	}

	// Force allows an unhealthy enabled exit, but still confirms via observe.
	recordHealthFailure(t, ctrl, protocol, "narsil", 1, now.Add(time.Second))
	cascade, err = ctrl.ManualSwitch(context.Background(), protocol, "narsil", true)
	if err != nil {
		t.Fatalf("forced manual switch: %v", err)
	}
	if cascade.ActiveExit != "narsil" || !cascade.LastSwitch.Manual || !cascade.LastSwitch.Forced || cascade.LastSwitch.Reason != "manual_forced" {
		t.Fatalf("forced state = %+v switch=%+v", cascade, cascade.LastSwitch)
	}

	// Force never selects a disabled exit.
	exits := make([]CascadeExit, 0, 2)
	for _, id := range []string{"narsil", "bree"} {
		exits = append(exits, CascadeExit{ID: id, Endpoint: id + ".example.net:28621", Priority: len(exits) + 1, Enabled: id == "narsil"})
	}
	if _, err := ctrl.SetPool(CascadeDefinition{Protocol: protocol, Exits: exits, HealthPolicy: &policy}); err != nil {
		t.Fatal(err)
	}
	if _, err := ctrl.ManualSwitch(context.Background(), protocol, "bree", true); !errors.Is(err, ErrCascadeExitUnavailable) {
		t.Fatalf("forced switch to disabled exit = %v", err)
	}
}

func TestCascadeProbeAndFailover(t *testing.T) {
	policy := CascadeHealthPolicy{IntervalSeconds: 5, TimeoutSeconds: 2, FailureThreshold: 1, SuccessThreshold: 1, CooldownSeconds: 30}
	ctrl, actuator, _ := failoverTestController(t, policy, "narsil", "bree")
	protocol := CascadeProtocolMieru
	if _, err := ctrl.ProbeAndFailover(context.Background(), protocol); !errors.Is(err, ErrCascadeProbeUnavailable) {
		t.Fatalf("missing probe = %v", err)
	}
	probe := newFakeCascadeProbe()
	probe.fail(protocol, "narsil")
	ctrl.SetProbe(probe)
	cascade, err := ctrl.ProbeAndFailover(context.Background(), protocol)
	if err != nil {
		t.Fatalf("probe and failover: %v", err)
	}
	if probe.callCount() != 2 {
		t.Fatalf("probe calls = %d", probe.callCount())
	}
	if cascade.ActiveExit != "bree" || actuator.route(protocol) != "bree" {
		t.Fatalf("probe failover chose active=%q route=%q", cascade.ActiveExit, actuator.route(protocol))
	}
	// The failed exit is unhealthy and has cooldown; the healthy active stays sticky.
	status, _ := ctrl.Status(protocol)
	healthByID := map[string]CascadeExitHealth{}
	for _, h := range status.ExitHealth {
		healthByID[h.ExitID] = h
	}
	if healthByID["narsil"].State != CascadeHealthUnhealthy || healthByID["bree"].State != CascadeHealthHealthy {
		t.Fatalf("health after probe = %+v", status.ExitHealth)
	}
}

func TestCascadeHealthAndFailoverIsolation(t *testing.T) {
	ctrl, actuator, now := failoverTestController(t, CascadeHealthPolicy{IntervalSeconds: 5, TimeoutSeconds: 2, FailureThreshold: 1, SuccessThreshold: 1, CooldownSeconds: 30}, "narsil")
	// Add a second protocol pool and verify health/failover is per-protocol.
	if _, err := ctrl.SetPool(CascadeDefinition{
		Protocol:     CascadeProtocolHysteria2,
		HealthPolicy: &CascadeHealthPolicy{IntervalSeconds: 5, TimeoutSeconds: 2, FailureThreshold: 1, SuccessThreshold: 1, CooldownSeconds: 30},
		Exits:        []CascadeExit{{ID: "narsil", Endpoint: "narsil.example.net:8461", Priority: 1, Enabled: true}},
	}); err != nil {
		t.Fatal(err)
	}
	recordHealthSuccess(t, ctrl, CascadeProtocolMieru, "narsil", 1, now)
	if _, err := ctrl.Failover(context.Background(), CascadeProtocolMieru); err != nil {
		t.Fatal(err)
	}
	hy2, _ := ctrl.Status(CascadeProtocolHysteria2)
	if hy2.Phase != CascadePhaseConfigured || hy2.ActiveExit != "" {
		t.Fatalf("mieru failover changed hy2: %+v", hy2)
	}
	if actuator.route(CascadeProtocolMieru) != "narsil" || actuator.route(CascadeProtocolHysteria2) != "" {
		t.Fatalf("routes leaked: %+v", actuator.routes)
	}
}
