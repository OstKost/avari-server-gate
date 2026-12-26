package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"
)

type cascadeApplyCall struct {
	protocol CascadeProtocol
	target   string
}

type fakeCascadeActuator struct {
	mu           sync.Mutex
	routes       map[CascadeProtocol]string
	applyCalls   []cascadeApplyCall
	applyErr     error
	applyMutates bool
	observeErr   error
}

func newFakeCascadeActuator() *fakeCascadeActuator {
	return &fakeCascadeActuator{routes: make(map[CascadeProtocol]string)}
}

func (f *fakeCascadeActuator) ApplyCascadeRoute(_ context.Context, protocol CascadeProtocol, target string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.applyCalls = append(f.applyCalls, cascadeApplyCall{protocol: protocol, target: target})
	if f.applyErr != nil {
		if f.applyMutates {
			f.routes[protocol] = target
		}
		return f.applyErr
	}
	f.routes[protocol] = target
	return nil
}

func (f *fakeCascadeActuator) ObserveCascadeRoute(_ context.Context, protocol CascadeProtocol) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.observeErr != nil {
		return "", f.observeErr
	}
	return f.routes[protocol], nil
}

func (f *fakeCascadeActuator) setRoute(protocol CascadeProtocol, target string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routes[protocol] = target
}

func (f *fakeCascadeActuator) route(protocol CascadeProtocol) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.routes[protocol]
}

func (f *fakeCascadeActuator) calls() []cascadeApplyCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]cascadeApplyCall(nil), f.applyCalls...)
}

func (f *fakeCascadeActuator) setApplyErr(err error, mutates bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.applyErr = err
	f.applyMutates = mutates
}

func (f *fakeCascadeActuator) setObserveErr(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.observeErr = err
}

func cascadeControllerFixture(t *testing.T) (*CascadeController, *fakeCascadeActuator, *CascadeStore) {
	t.Helper()
	store := NewCascadeStore(filepath.Join(t.TempDir(), "cascades.json"))
	actuator := newFakeCascadeActuator()
	return NewCascadeController(store, actuator), actuator, store
}

func cascadeControllerPool(t *testing.T, ctrl *CascadeController, protocol CascadeProtocol, exitIDs ...string) {
	t.Helper()
	exits := make([]CascadeExit, 0, len(exitIDs))
	for i, id := range exitIDs {
		exits = append(exits, CascadeExit{
			ID:       id,
			Endpoint: id + ".example.net:" + []string{"28621", "8461", "51821"}[i%3],
			Priority: i + 1,
			Enabled:  true,
		})
	}
	if _, err := ctrl.SetPool(CascadeDefinition{Protocol: protocol, Exits: exits}); err != nil {
		t.Fatalf("SetPool(%s): %v", protocol, err)
	}
}

func TestCascadeControllerSetPoolDoesNotTouchDataPlane(t *testing.T) {
	ctrl, actuator, store := cascadeControllerFixture(t)
	if _, err := ctrl.SwitchExit(context.Background(), CascadeProtocolMieru, "narsil"); !errors.Is(err, ErrCascadeNotConfigured) {
		t.Fatalf("switch before pool = %v", err)
	}
	if _, err := ctrl.Block(context.Background(), CascadeProtocolMieru); !errors.Is(err, ErrCascadeNotConfigured) {
		t.Fatalf("block before pool = %v", err)
	}

	cascadeControllerPool(t, ctrl, CascadeProtocolMieru, "bree", "narsil")
	state, err := ctrl.List()
	if err != nil || state.Generation != 1 || len(state.Cascades) != 1 {
		t.Fatalf("state = %+v, %v", state, err)
	}
	cascade, err := ctrl.Status(CascadeProtocolMieru)
	if err != nil || cascade.Phase != CascadePhaseConfigured || cascade.ActiveExit != "" {
		t.Fatalf("status = %+v, %v", cascade, err)
	}
	if len(actuator.calls()) != 0 || actuator.route(CascadeProtocolMieru) != "" {
		t.Fatalf("SetPool touched the data plane: %+v route=%q", actuator.calls(), actuator.route(CascadeProtocolMieru))
	}

	// A returned status is a copy and cannot mutate durable state.
	cascade.Phase = CascadePhaseActive
	cascade.ActiveExit = "narsil"
	reloaded, err := ctrl.Status(CascadeProtocolMieru)
	if err != nil || reloaded.Phase != CascadePhaseConfigured || reloaded.ActiveExit != "" {
		t.Fatalf("status mutation leaked into store: %+v, %v", reloaded, err)
	}

	// Repeating the same pool is idempotent.
	if _, err := ctrl.SetPool(CascadeDefinition{Protocol: CascadeProtocolMieru, Exits: reloaded.Exits}); err != nil {
		t.Fatal(err)
	}
	state, _ = store.Load()
	if state.Generation != 1 {
		t.Fatalf("idempotent SetPool bumped generation to %d", state.Generation)
	}

	// Without an actuator, operations that would change runtime must fail
	// without writing an intent.
	noActuator := NewCascadeController(store, nil)
	for _, run := range []func() error{
		func() error {
			_, err := noActuator.SwitchExit(context.Background(), CascadeProtocolMieru, "narsil")
			return err
		},
		func() error {
			_, err := noActuator.Block(context.Background(), CascadeProtocolMieru)
			return err
		},
	} {
		if err := run(); !errors.Is(err, ErrCascadeActuationUnavailable) {
			t.Fatalf("operation without actuator = %v", err)
		}
	}
	state, _ = store.Load()
	if state.Generation != 1 || state.Cascades[0].Phase != CascadePhaseConfigured {
		t.Fatalf("failed operation changed state: %+v", state)
	}
}

func TestCascadeControllerSwitchExitConfirmedAndIdempotent(t *testing.T) {
	ctrl, actuator, store := cascadeControllerFixture(t)
	cascadeControllerPool(t, ctrl, CascadeProtocolMieru, "narsil", "bree")
	exits := []CascadeExit{
		{ID: "narsil", Endpoint: "narsil.example.net:28621", Priority: 1, Enabled: true},
		{ID: "bree", Endpoint: "bree.example.net:8461", Priority: 2, Enabled: false},
	}
	if _, err := ctrl.SetPool(CascadeDefinition{Protocol: CascadeProtocolMieru, Exits: exits}); err != nil {
		t.Fatal(err)
	}

	if _, err := ctrl.SwitchExit(context.Background(), CascadeProtocolMieru, "missing"); !errors.Is(err, ErrCascadeInvalid) {
		t.Fatalf("unknown target = %v", err)
	}
	if _, err := ctrl.SwitchExit(context.Background(), CascadeProtocolMieru, "bree"); !errors.Is(err, ErrCascadeExitUnavailable) {
		t.Fatalf("disabled target = %v", err)
	}
	if len(actuator.calls()) != 0 {
		t.Fatalf("invalid target reached actuator: %+v", actuator.calls())
	}

	cascade, err := ctrl.SwitchExit(context.Background(), CascadeProtocolMieru, "narsil")
	if err != nil {
		t.Fatalf("switch: %v", err)
	}
	if cascade.Phase != CascadePhaseActive || cascade.ActiveExit != "narsil" || cascade.PendingExit != "" || cascade.PendingBlocked {
		t.Fatalf("unexpected confirmed state: %+v", cascade)
	}
	if actuator.route(CascadeProtocolMieru) != "narsil" {
		t.Fatalf("actuator route = %q", actuator.route(CascadeProtocolMieru))
	}
	if !reflect.DeepEqual(actuator.calls(), []cascadeApplyCall{{protocol: CascadeProtocolMieru, target: "narsil"}}) {
		t.Fatalf("calls = %+v", actuator.calls())
	}

	// Schema prohibits a disabled exit in the pool? This pool replaced bree as
	// disabled, so Block remains allowed and idempotent on repeated calls.
	state, _ := store.Load()
	generation := state.Generation
	repeated, err := ctrl.SwitchExit(context.Background(), CascadeProtocolMieru, "narsil")
	if err != nil || repeated.Phase != CascadePhaseActive || repeated.ActiveExit != "narsil" {
		t.Fatalf("repeat switch = %+v, %v", repeated, err)
	}
	state, _ = store.Load()
	if state.Generation != generation || len(actuator.calls()) != 1 {
		t.Fatalf("repeat switch mutated state/actuator: gen=%d calls=%+v", state.Generation, actuator.calls())
	}
}

func TestCascadeControllerLostReplyConfirmedOrFailedSafely(t *testing.T) {
	t.Run("lost reply confirmed by observation", func(t *testing.T) {
		ctrl, actuator, _ := cascadeControllerFixture(t)
		cascadeControllerPool(t, ctrl, CascadeProtocolHysteria2, "narsil", "bree")
		actuator.setApplyErr(errors.New("synthetic timeout"), true)

		cascade, err := ctrl.SwitchExit(context.Background(), CascadeProtocolHysteria2, "narsil")
		if err != nil {
			t.Fatalf("confirmed lost reply returned error: %v", err)
		}
		if cascade.Phase != CascadePhaseActive || cascade.ActiveExit != "narsil" {
			t.Fatalf("state = %+v", cascade)
		}
		if actuator.route(CascadeProtocolHysteria2) != "narsil" || len(actuator.calls()) != 1 {
			t.Fatalf("actuator state = %q calls=%+v", actuator.route(CascadeProtocolHysteria2), actuator.calls())
		}
	})

	t.Run("apply failure restores previous confirmed exit", func(t *testing.T) {
		ctrl, actuator, _ := cascadeControllerFixture(t)
		cascadeControllerPool(t, ctrl, CascadeProtocolAmneziaWG, "narsil", "bree")
		if _, err := ctrl.SwitchExit(context.Background(), CascadeProtocolAmneziaWG, "narsil"); err != nil {
			t.Fatal(err)
		}
		actuator.setApplyErr(errors.New("synthetic failure"), false)
		cascade, err := ctrl.SwitchExit(context.Background(), CascadeProtocolAmneziaWG, "bree")
		if !errors.Is(err, ErrCascadeActuationFailed) {
			t.Fatalf("failed switch error = %v", err)
		}
		if cascade == nil || cascade.Phase != CascadePhaseActive || cascade.ActiveExit != "narsil" || cascade.PendingExit != "" {
			t.Fatalf("state after failure = %+v", cascade)
		}
		if actuator.route(CascadeProtocolAmneziaWG) != "narsil" {
			t.Fatalf("route changed after failed apply: %q", actuator.route(CascadeProtocolAmneziaWG))
		}
	})

	t.Run("observation failure marks unknown and requires recovery", func(t *testing.T) {
		ctrl, actuator, _ := cascadeControllerFixture(t)
		cascadeControllerPool(t, ctrl, CascadeProtocolMieru, "narsil", "bree")
		if _, err := ctrl.SwitchExit(context.Background(), CascadeProtocolMieru, "narsil"); err != nil {
			t.Fatal(err)
		}
		actuator.setObserveErr(errors.New("synthetic observation failure"))
		cascade, err := ctrl.SwitchExit(context.Background(), CascadeProtocolMieru, "bree")
		if !errors.Is(err, ErrCascadeObservationFailed) {
			t.Fatalf("observation failure error = %v", err)
		}
		if cascade == nil || cascade.Phase != CascadePhaseUnknown || cascade.PendingExit != "bree" || cascade.ActiveExit != "narsil" {
			t.Fatalf("unknown state = %+v", cascade)
		}
		if _, err := ctrl.SwitchExit(context.Background(), CascadeProtocolMieru, "narsil"); !errors.Is(err, ErrCascadeRecoveryRequired) {
			t.Fatalf("switch over unknown state = %v", err)
		}

		actuator.setObserveErr(nil)
		results, err := ctrl.Recover(context.Background())
		if err != nil || len(results) != 1 || results[0].Outcome != CascadeRecoveryConfirmed {
			t.Fatalf("recover = %+v, %v", results, err)
		}
		reconciled, _ := ctrl.Status(CascadeProtocolMieru)
		if reconciled.Phase != CascadePhaseActive || reconciled.ActiveExit != "bree" || reconciled.PendingExit != "" {
			t.Fatalf("reconciled state = %+v", reconciled)
		}
	})
}

func TestCascadeControllerRestoreRuntimeReappliesConfirmedState(t *testing.T) {
	ctrl, actuator, _ := cascadeControllerFixture(t)
	cascadeControllerPool(t, ctrl, CascadeProtocolMieru, "narsil", "bree")
	cascadeControllerPool(t, ctrl, CascadeProtocolHysteria2, "narsil", "bree")
	cascadeControllerPool(t, ctrl, CascadeProtocolAmneziaWG, "narsil", "bree")
	if _, err := ctrl.SwitchExit(context.Background(), CascadeProtocolMieru, "narsil"); err != nil {
		t.Fatal(err)
	}
	if _, err := ctrl.Block(context.Background(), CascadeProtocolHysteria2); err != nil {
		t.Fatal(err)
	}
	// Simulate reboot defaults overwriting the datapath.
	actuator.setRoute(CascadeProtocolMieru, "bree")
	actuator.setRoute(CascadeProtocolHysteria2, "bree")
	actuator.setRoute(CascadeProtocolAmneziaWG, "bree")

	results, err := ctrl.RestoreRuntime(context.Background())
	if err != nil {
		t.Fatalf("RestoreRuntime: %v", err)
	}
	if len(results) != 3 {
		t.Fatalf("results = %+v", results)
	}
	if actuator.route(CascadeProtocolMieru) != "narsil" {
		t.Fatalf("mieru route = %q", actuator.route(CascadeProtocolMieru))
	}
	if actuator.route(CascadeProtocolHysteria2) != "" {
		t.Fatalf("hy2 route = %q", actuator.route(CascadeProtocolHysteria2))
	}
	if actuator.route(CascadeProtocolAmneziaWG) != "bree" {
		t.Fatalf("configured awg route touched: %q", actuator.route(CascadeProtocolAmneziaWG))
	}
	mieru, _ := ctrl.Status(CascadeProtocolMieru)
	hy2, _ := ctrl.Status(CascadeProtocolHysteria2)
	awg, _ := ctrl.Status(CascadeProtocolAmneziaWG)
	if mieru.Phase != CascadePhaseActive || mieru.ActiveExit != "narsil" {
		t.Fatalf("mieru = %+v", mieru)
	}
	if hy2.Phase != CascadePhaseUnavailable || hy2.ActiveExit != "" {
		t.Fatalf("hy2 = %+v", hy2)
	}
	if awg.Phase != CascadePhaseConfigured {
		t.Fatalf("awg = %+v", awg)
	}

	// Unknown state with a durable last active exit and no in-flight intent is
	// restored to that exit instead of remaining permanently unrecoverable.
	ctrl3, actuator3, store3 := cascadeControllerFixture(t)
	cascadeControllerPool(t, ctrl3, CascadeProtocolMieru, "narsil")
	if _, err := ctrl3.SwitchExit(context.Background(), CascadeProtocolMieru, "narsil"); err != nil {
		t.Fatal(err)
	}
	st, _ := store3.Load()
	if _, err := store3.Update(st.Generation, func(state *CascadeState) error {
		cs, _ := findCascade(state, CascadeProtocolMieru)
		cs.Phase = CascadePhaseUnknown
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	actuator3.setRoute(CascadeProtocolMieru, "bree")
	results, err = ctrl3.RestoreRuntime(context.Background())
	if err != nil || len(results) != 1 || results[0].Outcome != CascadeRecoveryRestored || results[0].Phase != CascadePhaseActive {
		t.Fatalf("unknown restore = %+v, %v", results, err)
	}
	restored, _ := ctrl3.Status(CascadeProtocolMieru)
	if restored.Phase != CascadePhaseActive || restored.ActiveExit != "narsil" || actuator3.route(CascadeProtocolMieru) != "narsil" {
		t.Fatalf("restored unknown = %+v route=%q", restored, actuator3.route(CascadeProtocolMieru))
	}

	// A restore failure must not claim success: active becomes unknown.
	ctrl2, actuator2, _ := cascadeControllerFixture(t)
	cascadeControllerPool(t, ctrl2, CascadeProtocolMieru, "narsil")
	if _, err := ctrl2.SwitchExit(context.Background(), CascadeProtocolMieru, "narsil"); err != nil {
		t.Fatal(err)
	}
	actuator2.setApplyErr(errors.New("synthetic restore failure"), false)
	if _, err := ctrl2.RestoreRuntime(context.Background()); !errors.Is(err, ErrCascadeNotConfirmed) {
		t.Fatalf("failed restore error = %v", err)
	}
	state, _ := ctrl2.Status(CascadeProtocolMieru)
	if state.Phase != CascadePhaseUnknown {
		t.Fatalf("state after failed restore = %+v", state)
	}
}

func TestCascadeControllerRecoverCrashStates(t *testing.T) {
	t.Run("applying rollout confirmed", func(t *testing.T) {
		ctrl, actuator, store := cascadeControllerFixture(t)
		cascadeControllerPool(t, ctrl, CascadeProtocolMieru, "narsil", "bree")
		if _, err := ctrl.SwitchExit(context.Background(), CascadeProtocolMieru, "narsil"); err != nil {
			t.Fatal(err)
		}
		// Simulate crash after the durable intent was written and the actuator
		// applied bree, before the confirmation write.
		state, _ := store.Load()
		if _, err := store.Update(state.Generation, func(state *CascadeState) error {
			cascade, _ := findCascade(state, CascadeProtocolMieru)
			cascade.Phase = CascadePhaseApplying
			cascade.PendingExit = "bree"
			cascade.PendingBlocked = false
			cascade.UpdatedAt = time.Date(2026, 12, 20, 13, 0, 0, 0, time.UTC)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		actuator.setRoute(CascadeProtocolMieru, "bree")

		restarted := NewCascadeController(store, actuator)
		results, err := restarted.Recover(context.Background())
		if err != nil || len(results) != 1 || results[0].Outcome != CascadeRecoveryConfirmed || results[0].Phase != CascadePhaseActive {
			t.Fatalf("recover = %+v, %v", results, err)
		}
		reconciled, _ := restarted.Status(CascadeProtocolMieru)
		if reconciled.ActiveExit != "bree" || reconciled.PendingExit != "" {
			t.Fatalf("state = %+v", reconciled)
		}
	})

	t.Run("applying not applied restores previous", func(t *testing.T) {
		ctrl, actuator, store := cascadeControllerFixture(t)
		cascadeControllerPool(t, ctrl, CascadeProtocolMieru, "narsil", "bree")
		if _, err := ctrl.SwitchExit(context.Background(), CascadeProtocolMieru, "narsil"); err != nil {
			t.Fatal(err)
		}
		state, _ := store.Load()
		if _, err := store.Update(state.Generation, func(state *CascadeState) error {
			cascade, _ := findCascade(state, CascadeProtocolMieru)
			cascade.Phase = CascadePhaseApplying
			cascade.PendingExit = "bree"
			cascade.UpdatedAt = time.Date(2026, 12, 20, 13, 0, 0, 0, time.UTC)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		// Actuator still reports the previous exit.
		results, err := NewCascadeController(store, actuator).Recover(context.Background())
		if err != nil || len(results) != 1 || results[0].Outcome != CascadeRecoveryRestored || results[0].Phase != CascadePhaseActive {
			t.Fatalf("recover = %+v, %v", results, err)
		}
		reconciled, _ := ctrl.Status(CascadeProtocolMieru)
		if reconciled.ActiveExit != "narsil" || reconciled.PendingExit != "" {
			t.Fatalf("state = %+v", reconciled)
		}
	})

	t.Run("unexpected runtime exit stays unknown", func(t *testing.T) {
		ctrl, actuator, store := cascadeControllerFixture(t)
		cascadeControllerPool(t, ctrl, CascadeProtocolMieru, "narsil", "bree")
		if _, err := ctrl.SwitchExit(context.Background(), CascadeProtocolMieru, "narsil"); err != nil {
			t.Fatal(err)
		}
		actuator.setRoute(CascadeProtocolMieru, "bree")
		results, err := NewCascadeController(store, actuator).Recover(context.Background())
		if !errors.Is(err, ErrCascadeNotConfirmed) || len(results) != 1 || results[0].Outcome != CascadeRecoveryUnknown {
			t.Fatalf("recover = %+v, %v", results, err)
		}
		reconciled, _ := ctrl.Status(CascadeProtocolMieru)
		if reconciled.Phase != CascadePhaseUnknown {
			t.Fatalf("active with unexpected runtime was not marked unknown: %+v", reconciled)
		}
	})

	t.Run("observation failure during recovery marks unknown", func(t *testing.T) {
		ctrl, actuator, store := cascadeControllerFixture(t)
		cascadeControllerPool(t, ctrl, CascadeProtocolMieru, "narsil")
		if _, err := ctrl.SwitchExit(context.Background(), CascadeProtocolMieru, "narsil"); err != nil {
			t.Fatal(err)
		}
		actuator.setObserveErr(errors.New("synthetic"))
		restarted := NewCascadeController(store, actuator)
		results, err := restarted.Recover(context.Background())
		if !errors.Is(err, ErrCascadeObservationFailed) || len(results) != 1 || results[0].Outcome != CascadeRecoveryUnknown {
			t.Fatalf("recover = %+v, %v", results, err)
		}
		reconciled, _ := ctrl.Status(CascadeProtocolMieru)
		if reconciled.Phase != CascadePhaseUnknown || reconciled.ActiveExit != "narsil" {
			t.Fatalf("state = %+v", reconciled)
		}
	})
}

func TestCascadeControllerBlockAndRecall(t *testing.T) {
	ctrl, actuator, store := cascadeControllerFixture(t)
	cascadeControllerPool(t, ctrl, CascadeProtocolAmneziaWG, "narsil", "bree")
	if _, err := ctrl.SwitchExit(context.Background(), CascadeProtocolAmneziaWG, "narsil"); err != nil {
		t.Fatal(err)
	}
	cascade, err := ctrl.Block(context.Background(), CascadeProtocolAmneziaWG)
	if err != nil {
		t.Fatalf("block: %v", err)
	}
	if cascade.Phase != CascadePhaseUnavailable || cascade.ActiveExit != "" || cascade.PendingExit != "" || cascade.PendingBlocked {
		t.Fatalf("blocked state = %+v", cascade)
	}
	if actuator.route(CascadeProtocolAmneziaWG) != "" {
		t.Fatalf("route not blocked: %q", actuator.route(CascadeProtocolAmneziaWG))
	}
	state, _ := store.Load()
	generation := state.Generation
	calls := len(actuator.calls())
	if _, err := ctrl.Block(context.Background(), CascadeProtocolAmneziaWG); err != nil {
		t.Fatalf("repeat block: %v", err)
	}
	state, _ = store.Load()
	if state.Generation != generation || len(actuator.calls()) != calls {
		t.Fatalf("repeat block mutated state/actuator: gen=%d calls=%d", state.Generation, len(actuator.calls()))
	}

	// Crash after durable fail-closed intent but before actuator applied it.
	if _, err := ctrl.SwitchExit(context.Background(), CascadeProtocolAmneziaWG, "narsil"); err != nil {
		t.Fatal(err)
	}
	state, _ = store.Load()
	if _, err := store.Update(state.Generation, func(state *CascadeState) error {
		cascade, _ := findCascade(state, CascadeProtocolAmneziaWG)
		cascade.Phase = CascadePhaseApplying
		cascade.PendingExit = ""
		cascade.PendingBlocked = true
		cascade.UpdatedAt = time.Date(2026, 12, 20, 13, 0, 0, 0, time.UTC)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	results, err := NewCascadeController(store, actuator).Recover(context.Background())
	if err != nil || len(results) != 1 || results[0].Outcome != CascadeRecoveryRestored || results[0].Phase != CascadePhaseActive {
		t.Fatalf("recover unapplied block = %+v, %v", results, err)
	}

	state, _ = store.Load()
	if _, err := store.Update(state.Generation, func(state *CascadeState) error {
		cascade, _ := findCascade(state, CascadeProtocolAmneziaWG)
		cascade.Phase = CascadePhaseApplying
		cascade.PendingExit = ""
		cascade.PendingBlocked = true
		cascade.UpdatedAt = time.Date(2026, 12, 20, 13, 0, 0, 0, time.UTC)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	actuator.setRoute(CascadeProtocolAmneziaWG, "")
	results, err = NewCascadeController(store, actuator).Recover(context.Background())
	if err != nil || len(results) != 1 || results[0].Outcome != CascadeRecoveryConfirmed || results[0].Phase != CascadePhaseUnavailable {
		t.Fatalf("recover applied block = %+v, %v", results, err)
	}
}

func TestCascadeControllerProtocolIsolationAndOperationLock(t *testing.T) {
	ctrl, actuator, store := cascadeControllerFixture(t)
	cascadeControllerPool(t, ctrl, CascadeProtocolMieru, "narsil", "bree")
	cascadeControllerPool(t, ctrl, CascadeProtocolHysteria2, "narsil", "bree")
	cascadeControllerPool(t, ctrl, CascadeProtocolAmneziaWG, "narsil", "bree")

	if _, err := ctrl.SwitchExit(context.Background(), CascadeProtocolMieru, "narsil"); err != nil {
		t.Fatal(err)
	}
	hy2, _ := ctrl.Status(CascadeProtocolHysteria2)
	awg, _ := ctrl.Status(CascadeProtocolAmneziaWG)
	if hy2.Phase != CascadePhaseConfigured || awg.Phase != CascadePhaseConfigured {
		t.Fatalf("switching mieru changed other protocols: hy2=%+v awg=%+v", hy2, awg)
	}
	if actuator.route(CascadeProtocolMieru) != "narsil" || actuator.route(CascadeProtocolHysteria2) != "" || actuator.route(CascadeProtocolAmneziaWG) != "" {
		t.Fatalf("routes leaked across protocols: %+v", actuator.routes)
	}
	if _, err := ctrl.Block(context.Background(), CascadeProtocolAmneziaWG); err != nil {
		t.Fatal(err)
	}
	mieru, _ := ctrl.Status(CascadeProtocolMieru)
	hy2, _ = ctrl.Status(CascadeProtocolHysteria2)
	if mieru.Phase != CascadePhaseActive || mieru.ActiveExit != "narsil" || hy2.Phase != CascadePhaseConfigured {
		t.Fatalf("blocking awg changed other protocols: mieru=%+v hy2=%+v", mieru, hy2)
	}

	lock, err := acquireCascadeLockFile(store.path + ".operation.lock")
	if err != nil {
		t.Fatal(err)
	}
	defer releaseCascadeStateLock(lock)
	if _, err := ctrl.SwitchExit(context.Background(), CascadeProtocolMieru, "bree"); !errors.Is(err, ErrCascadeStateBusy) {
		t.Fatalf("operation while another writer holds lock = %v", err)
	}
	mieruAfter, _ := ctrl.Status(CascadeProtocolMieru)
	if !reflect.DeepEqual(mieru, mieruAfter) {
		t.Fatalf("busy operation changed state: before=%+v after=%+v", mieru, mieruAfter)
	}
}

func TestCascadeControllerRecoverWithoutActuator(t *testing.T) {
	ctrl, _, store := cascadeControllerFixture(t)
	cascadeControllerPool(t, ctrl, CascadeProtocolMieru, "narsil")
	results, err := NewCascadeController(store, nil).Recover(context.Background())
	if err != nil || len(results) != 1 || results[0].Outcome != CascadeRecoverySkipped {
		t.Fatalf("configured recover = %+v, %v", results, err)
	}
	if _, err := ctrl.SwitchExit(context.Background(), CascadeProtocolMieru, "narsil"); err != nil {
		t.Fatal(err)
	}
	before, _ := store.Load()
	results, err = NewCascadeController(store, nil).Recover(context.Background())
	if !errors.Is(err, ErrCascadeActuationUnavailable) || len(results) != 1 || results[0].Outcome != CascadeRecoveryUnknown {
		t.Fatalf("active recover without actuator = %+v, %v", results, err)
	}
	after, _ := store.Load()
	if after.Generation != before.Generation || !reflect.DeepEqual(after.Cascades, before.Cascades) {
		t.Fatalf("recover without actuator mutated state: before=%+v after=%+v", before, after)
	}
}

func TestCascadeStatePendingBlockedValidation(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	state := CascadeState{Cascades: []Cascade{}}
	if err := state.Configure(CascadeDefinition{
		Protocol: CascadeProtocolAmneziaWG,
		Exits:    []CascadeExit{{ID: "narsil", Endpoint: "narsil.example.net:51821", Priority: 1, Enabled: true}},
	}, now); err != nil {
		t.Fatal(err)
	}
	state.Cascades[0].Phase = CascadePhaseApplying
	state.Cascades[0].PendingBlocked = true
	if err := state.Validate(); err != nil {
		t.Fatalf("pending blocked applying state rejected: %v", err)
	}
	state.Cascades[0].PendingExit = "narsil"
	if err := state.Validate(); !errors.Is(err, ErrCascadeStateInvalid) {
		t.Fatalf("both pending targets accepted: %v", err)
	}
	state.Cascades[0].PendingExit = ""
	state.Cascades[0].Phase = CascadePhaseActive
	state.Cascades[0].ActiveExit = "narsil"
	if err := state.Validate(); !errors.Is(err, ErrCascadeStateInvalid) {
		t.Fatalf("active state kept pending block: %v", err)
	}
}

func TestCascadeStoreRejectsSymlinkOperationLock(t *testing.T) {
	dir := t.TempDir()
	store := NewCascadeStore(filepath.Join(dir, "cascades.json"))
	ctrl := NewCascadeController(store, newFakeCascadeActuator())
	if _, err := ctrl.SetPool(CascadeDefinition{
		Protocol: CascadeProtocolMieru,
		Exits:    []CascadeExit{{ID: "narsil", Endpoint: "narsil.example.net:28621", Priority: 1, Enabled: true}},
	}); err != nil {
		t.Fatal(err)
	}
	lockPath := store.path + ".operation.lock"
	if err := os.Remove(lockPath); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, lockPath); err != nil {
		t.Fatal(err)
	}
	if _, err := ctrl.SwitchExit(context.Background(), CascadeProtocolMieru, "narsil"); !errors.Is(err, ErrCascadeStateUnsafe) {
		t.Fatalf("symlink operation lock = %v", err)
	}
}
