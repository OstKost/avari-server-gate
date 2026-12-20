package service

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func filepathJoinTemp(t *testing.T, name string) string {
	t.Helper()
	return filepath.Join(t.TempDir(), name)
}

func applyCascadeTestSpec(version uint64, exits ...CascadeExit) CascadeApplySpec {
	policy := DefaultCascadeHealthPolicy()
	return CascadeApplySpec{
		Version:      version,
		Exits:        exits,
		HealthPolicy: &policy,
	}
}

func TestApplyCascadeVersioningAndIdempotency(t *testing.T) {
	store := NewCascadeStore(filepathJoinTemp(t, "cascades.json"))
	actuator := newFakeCascadeActuator()
	ctrl := NewCascadeController(store, actuator)
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	ctrl.now = func() time.Time { return now }

	exitsV1 := []CascadeExit{
		{ID: "bree", Endpoint: "bree.example.net:28621", Priority: 2, Enabled: true},
		{ID: "narsil", Endpoint: "narsil.example.net:28621", Priority: 1, Enabled: true},
	}
	first, err := ctrl.ApplyCascade("op-create-0001", CascadeProtocolMieru, applyCascadeTestSpec(1, exitsV1...))
	if err != nil {
		t.Fatalf("first apply: %v", err)
	}
	if first.Version != 1 || first.Phase != CascadePhaseConfigured || len(first.Exits) != 2 || first.Exits[0].ID != "narsil" {
		t.Fatalf("first result = %+v", first)
	}
	if len(actuator.calls()) != 0 {
		t.Fatalf("ApplyCascade touched data plane: %+v", actuator.calls())
	}
	state, _ := store.Load()
	if state.Generation != 1 || len(state.Operations) != 1 || state.Operations[0].OperationID != "op-create-0001" {
		t.Fatalf("state after first apply = %+v", state)
	}

	// Same operation and content returns the recorded result without another write.
	repeated, err := ctrl.ApplyCascade("op-create-0001", CascadeProtocolMieru, applyCascadeTestSpec(1, exitsV1...))
	if err != nil {
		t.Fatalf("repeat apply: %v", err)
	}
	if repeated.Version != 1 || repeated.Phase != CascadePhaseConfigured {
		t.Fatalf("repeat result = %+v", repeated)
	}
	stateAfterRepeat, _ := store.Load()
	if stateAfterRepeat.Generation != state.Generation {
		t.Fatalf("idempotent repeat changed generation: %d -> %d", state.Generation, stateAfterRepeat.Generation)
	}

	// Same operation ID with different content or version conflicts.
	if _, err := ctrl.ApplyCascade("op-create-0001", CascadeProtocolMieru, applyCascadeTestSpec(2, exitsV1...)); !errors.Is(err, ErrCascadeOperationConflict) {
		t.Fatalf("operation conflict = %v", err)
	}
	changed := []CascadeExit{{ID: "narsil", Endpoint: "narsil.example.net:28621", Priority: 1, Enabled: true}}
	if _, err := ctrl.ApplyCascade("op-create-0001", CascadeProtocolMieru, applyCascadeTestSpec(1, changed...)); !errors.Is(err, ErrCascadeOperationConflict) {
		t.Fatalf("operation content conflict = %v", err)
	}

	// Stale or conflicting versions are rejected.
	if _, err := ctrl.ApplyCascade("op-same-version-diff", CascadeProtocolMieru, applyCascadeTestSpec(1, changed...)); !errors.Is(err, ErrCascadeVersionConflict) {
		t.Fatalf("same version different definition = %v", err)
	}
	if _, err := ctrl.ApplyCascade("op-invalid-0000", CascadeProtocolMieru, applyCascadeTestSpec(0, exitsV1...)); !errors.Is(err, ErrCascadeInvalid) {
		t.Fatalf("zero version = %v", err)
	}
	if _, err := ctrl.ApplyCascade("bad id!", CascadeProtocolMieru, applyCascadeTestSpec(1, exitsV1...)); !errors.Is(err, ErrCascadeInvalid) {
		t.Fatalf("bad operation id = %v", err)
	}

	// New version changes definition and resets runtime state.
	exitsV2 := []CascadeExit{{ID: "narsil", Endpoint: "narsil.example.net:28621", Priority: 1, Enabled: true}}
	policy := &CascadeHealthPolicy{IntervalSeconds: 5, TimeoutSeconds: 2, FailureThreshold: 2, SuccessThreshold: 2, CooldownSeconds: 15}
	specV2 := CascadeApplySpec{Version: 2, Exits: exitsV2, HealthPolicy: policy}
	second, err := ctrl.ApplyCascade("op-update-0002", CascadeProtocolMieru, specV2)
	if err != nil {
		t.Fatalf("version 2 apply: %v", err)
	}
	if second.Version != 2 || len(second.Exits) != 1 || second.HealthPolicy.FailureThreshold != 2 {
		t.Fatalf("version 2 result = %+v", second)
	}
	if _, err := ctrl.ApplyCascade("op-stale-0001", CascadeProtocolMieru, applyCascadeTestSpec(1, exitsV1...)); !errors.Is(err, ErrCascadeVersionConflict) {
		t.Fatalf("stale version = %v", err)
	}
	state, _ = store.Load()
	if len(state.Operations) != 2 {
		t.Fatalf("operation log = %+v", state.Operations)
	}
}

func TestApplyCascadePreservesConfirmedStateAndRejectsRecovery(t *testing.T) {
	store := NewCascadeStore(filepathJoinTemp(t, "cascades.json"))
	actuator := newFakeCascadeActuator()
	ctrl := NewCascadeController(store, actuator)
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	ctrl.now = func() time.Time { return now }
	exits := []CascadeExit{
		{ID: "narsil", Endpoint: "narsil.example.net:28621", Priority: 1, Enabled: true},
		{ID: "bree", Endpoint: "bree.example.net:28621", Priority: 2, Enabled: true},
	}
	health := &CascadeHealthPolicy{IntervalSeconds: 5, TimeoutSeconds: 2, FailureThreshold: 1, SuccessThreshold: 1, CooldownSeconds: 30}
	if _, err := ctrl.ApplyCascade("op-create-0001", CascadeProtocolMieru, CascadeApplySpec{Version: 1, Exits: exits, HealthPolicy: health}); err != nil {
		t.Fatal(err)
	}
	if _, err := ctrl.RecordHealth(CascadeProtocolMieru, "narsil", true, now); err != nil {
		t.Fatal(err)
	}
	if _, err := ctrl.ManualSwitch(context.Background(), CascadeProtocolMieru, "narsil", false); err != nil {
		t.Fatal(err)
	}

	// Version bump with identical definition keeps confirmed runtime state.
	same, err := ctrl.ApplyCascade("op-version-0002", CascadeProtocolMieru, CascadeApplySpec{Version: 2, Exits: exits, HealthPolicy: health})
	if err != nil {
		t.Fatalf("version bump: %v", err)
	}
	if same.Phase != CascadePhaseActive || same.ActiveExit != "narsil" || same.Version != 2 {
		t.Fatalf("version bump lost confirmed state: %+v", same)
	}

	// Policy change at a new version is a new desired configuration.
	split := &CascadeSplitPolicy{
		Version: 1, DefaultAction: CascadeSplitActionCascade,
		Rules: []CascadeSplitRule{{ID: "direct-example", DomainSuffix: "example.com", Action: CascadeSplitActionDirect}},
	}
	changed, err := ctrl.ApplyCascade("op-policy-0003", CascadeProtocolMieru, CascadeApplySpec{
		Version: 3, Exits: exits, HealthPolicy: health, SplitPolicy: split,
	})
	if err != nil {
		t.Fatalf("policy change: %v", err)
	}
	if changed.Phase != CascadePhaseConfigured || changed.ActiveExit != "" || changed.SplitPolicy.Version != 1 {
		t.Fatalf("policy change state = %+v", changed)
	}

	// An in-flight switch requires reconciliation before a new desired state.
	state, _ := store.Load()
	if _, err := store.Update(state.Generation, func(state *CascadeState) error {
		cascade, _ := findCascade(state, CascadeProtocolMieru)
		cascade.Phase = CascadePhaseApplying
		cascade.PendingExit = "narsil"
		cascade.UpdatedAt = now
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := ctrl.ApplyCascade("op-blocked-0004", CascadeProtocolMieru, CascadeApplySpec{Version: 4, Exits: exits, HealthPolicy: health, SplitPolicy: split}); !errors.Is(err, ErrCascadeRecoveryRequired) {
		t.Fatalf("apply over in-flight switch = %v", err)
	}
}

func TestApplyCascadePersistsBoundedOperationLog(t *testing.T) {
	store := NewCascadeStore(filepathJoinTemp(t, "cascades.json"))
	ctrl := NewCascadeController(store, newFakeCascadeActuator())
	exits := []CascadeExit{{ID: "narsil", Endpoint: "narsil.example.net:28621", Priority: 1, Enabled: true}}
	for version := uint64(1); version <= maxCascadeOperations+3; version++ {
		opID := fmt.Sprintf("op-version-%03d", version)
		if _, err := ctrl.ApplyCascade(opID, CascadeProtocolMieru, applyCascadeTestSpec(version, exits...)); err != nil {
			t.Fatalf("apply version %d: %v", version, err)
		}
	}
	state, err := NewCascadeStore(store.Path()).Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Operations) != maxCascadeOperations {
		t.Fatalf("operation log length = %d", len(state.Operations))
	}
	if state.Operations[len(state.Operations)-1].Version != maxCascadeOperations+3 {
		t.Fatalf("last operation = %+v", state.Operations[len(state.Operations)-1])
	}
	if state.Cascades[0].Version != maxCascadeOperations+3 {
		t.Fatalf("cascade version = %d", state.Cascades[0].Version)
	}
}

func TestSwitchBlockRefreshOperationsAreIdempotentAndVersioned(t *testing.T) {
	store := NewCascadeStore(filepathJoinTemp(t, "cascades.json"))
	actuator := newFakeCascadeActuator()
	probe := newFakeCascadeProbe()
	ctrl := NewCascadeController(store, actuator)
	ctrl.SetProbe(probe)
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	ctrl.now = func() time.Time { return now }
	policy := &CascadeHealthPolicy{IntervalSeconds: 5, TimeoutSeconds: 2, FailureThreshold: 1, SuccessThreshold: 1, CooldownSeconds: 30}
	exits := []CascadeExit{
		{ID: "narsil", Endpoint: "narsil.example.net:28621", Priority: 1, Enabled: true},
		{ID: "bree", Endpoint: "bree.example.net:28621", Priority: 2, Enabled: true},
	}
	if _, err := ctrl.ApplyCascade("op-create-0001", CascadeProtocolMieru, CascadeApplySpec{Version: 1, Exits: exits, HealthPolicy: policy}); err != nil {
		t.Fatal(err)
	}
	for _, exit := range []string{"narsil", "bree"} {
		if _, err := ctrl.RecordHealth(CascadeProtocolMieru, exit, true, now); err != nil {
			t.Fatal(err)
		}
	}

	switched, err := ctrl.ManualSwitchOperation(context.Background(), "op-switch-0001", CascadeProtocolMieru, "narsil", false, 1)
	if err != nil {
		t.Fatalf("switch operation: %v", err)
	}
	if switched.Phase != CascadePhaseActive || switched.ActiveExit != "narsil" || switched.LastSwitch == nil || switched.LastSwitch.OperationID != "op-switch-0001" {
		t.Fatalf("switch result = %+v switch=%+v", switched, switched.LastSwitch)
	}
	state, _ := store.Load()
	generation := state.Generation
	calls := len(actuator.calls())
	replayed, err := ctrl.ManualSwitchOperation(context.Background(), "op-switch-0001", CascadeProtocolMieru, "narsil", false, 1)
	if err != nil || replayed.ActiveExit != "narsil" {
		t.Fatalf("switch replay = %+v, %v", replayed, err)
	}
	stateAfter, _ := store.Load()
	if stateAfter.Generation != generation || len(actuator.calls()) != calls {
		t.Fatalf("switch replay mutated state/actuator: gen=%d/%d calls=%d/%d", generation, stateAfter.Generation, calls, len(actuator.calls()))
	}
	if _, err := ctrl.ManualSwitchOperation(context.Background(), "op-switch-0001", CascadeProtocolMieru, "bree", false, 1); !errors.Is(err, ErrCascadeOperationConflict) {
		t.Fatalf("switch operation conflict = %v", err)
	}
	if _, err := ctrl.ManualSwitchOperation(context.Background(), "op-switch-0002", CascadeProtocolMieru, "narsil", false, 2); !errors.Is(err, ErrCascadeVersionConflict) {
		t.Fatalf("switch version conflict = %v", err)
	}

	blocked, err := ctrl.BlockOperation(context.Background(), "op-block-0001", CascadeProtocolMieru, 1)
	if err != nil || blocked.Phase != CascadePhaseUnavailable || blocked.ActiveExit != "" {
		t.Fatalf("block operation = %+v, %v", blocked, err)
	}
	if blocked.LastSwitch == nil || blocked.LastSwitch.OperationID != "op-block-0001" {
		t.Fatalf("block switch record = %+v", blocked.LastSwitch)
	}
	calls = len(actuator.calls())
	replayBlock, err := ctrl.BlockOperation(context.Background(), "op-block-0001", CascadeProtocolMieru, 1)
	if err != nil || replayBlock.Phase != CascadePhaseUnavailable || len(actuator.calls()) != calls {
		t.Fatalf("block replay = %+v, %v calls=%d/%d", replayBlock, err, calls, len(actuator.calls()))
	}
	if _, err := ctrl.BlockOperation(context.Background(), "op-block-0001", CascadeProtocolMieru, 2); !errors.Is(err, ErrCascadeOperationConflict) {
		t.Fatalf("block operation conflict = %v", err)
	}
	if _, err := ctrl.BlockOperation(context.Background(), "op-block-0002", CascadeProtocolMieru, 2); !errors.Is(err, ErrCascadeVersionConflict) {
		t.Fatalf("block version conflict = %v", err)
	}

	probe.fail(CascadeProtocolMieru, "narsil")
	refreshed, err := ctrl.RefreshOperation(context.Background(), "op-refresh-0001", CascadeProtocolMieru, 1)
	if err != nil {
		t.Fatalf("refresh operation: %v", err)
	}
	if refreshed.Phase != CascadePhaseActive || refreshed.ActiveExit != "bree" {
		t.Fatalf("refresh result = %+v", refreshed)
	}
	if refreshed.LastSwitch == nil || refreshed.LastSwitch.OperationID != "op-refresh-0001" {
		t.Fatalf("refresh switch record = %+v", refreshed.LastSwitch)
	}
	probeCalls := probe.callCount()
	replayRefresh, err := ctrl.RefreshOperation(context.Background(), "op-refresh-0001", CascadeProtocolMieru, 1)
	if err != nil || replayRefresh.ActiveExit != "bree" || probe.callCount() != probeCalls {
		t.Fatalf("refresh replay = %+v, %v probes=%d/%d", replayRefresh, err, probeCalls, probe.callCount())
	}
	if _, err := ctrl.RefreshOperation(context.Background(), "op-refresh-0002", CascadeProtocolMieru, 2); !errors.Is(err, ErrCascadeVersionConflict) {
		t.Fatalf("refresh version conflict = %v", err)
	}

	state, _ = store.Load()
	actions := map[string]bool{}
	for _, op := range state.Operations {
		actions[op.Action] = true
	}
	for _, action := range []string{"apply", "switch", "block", "refresh"} {
		if !actions[action] {
			t.Fatalf("operation log missing action %q: %+v", action, state.Operations)
		}
	}
}
