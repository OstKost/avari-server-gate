package cascade

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const awgProtocol = CascadeProtocolAmneziaWG

type awgMonitorFixture struct {
	ctrl    *CascadeController
	monitor *CascadeMonitor
	probe   *fakeCascadeProbe
	runner  *fakeSystemRunner
	now     time.Time
}

func newAWGMonitorFixture(t *testing.T, binding *CascadeAWGBinding, initialTarget string) *awgMonitorFixture {
	t.Helper()
	runner := newFakeSystemRunner()
	actuator := &SystemCascadeActuator{
		ConfigPath: writeSystemCascadeConfig(t, SystemCascadeConfig{AWG: binding}, 0600),
		runner:     runner,
	}
	ctrl := NewCascadeController(NewCascadeStore(filepathJoinTemp(t, "cascades.json")), actuator)
	f := &awgMonitorFixture{ctrl: ctrl, monitor: NewCascadeMonitor(ctrl), probe: newFakeCascadeProbe(), runner: runner,
		now: time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)}
	f.monitor.now = func() time.Time { return f.now }
	ctrl.now = f.monitor.now
	ctrl.SetProbe(f.probe)
	def := CascadeDefinition{
		Protocol: awgProtocol,
		Exits: []CascadeExit{
			{ID: "narsil", Endpoint: "narsil.example.net:51820", Priority: 1, Enabled: true},
			{ID: "bree", Endpoint: "bree.example.net:51820", Priority: 2, Enabled: true},
		},
		HealthPolicy: &CascadeHealthPolicy{
			IntervalSeconds: 5, TimeoutSeconds: 2, FailureThreshold: 1, SuccessThreshold: 1, CooldownSeconds: 30,
		},
	}
	if _, err := ctrl.SetPool(def); err != nil {
		t.Fatal(err)
	}
	if initialTarget != "" {
		if _, err := ctrl.SwitchExit(context.Background(), awgProtocol, initialTarget); err != nil {
			t.Fatal(err)
		}
	}
	runner.calls = nil
	return f
}

func launchAWGBinding() *CascadeAWGBinding {
	binding := systemCascadeTestConfig().AWG
	binding.PeerCIDR = awgCascadeNetwork
	mark := 81
	binding.RUMark = &mark
	return binding
}

func (f *awgMonitorFixture) step(t *testing.T, wantState string, wantErr bool) {
	t.Helper()
	results, err := f.monitor.Step(context.Background())
	if err != nil || len(results) != 1 || results[0].Protocol != awgProtocol || !results[0].Checked {
		t.Fatalf("Step = %+v, %v", results, err)
	}
	if (results[0].Err != nil) != wantErr {
		t.Fatalf("check = %v, want error %v", results[0].Err, wantErr)
	}
	if state, checkedAt := f.ctrl.AWGRouteStatus(); state != wantState || !checkedAt.Equal(f.now) {
		t.Fatalf("AWGRouteStatus = %q at %v, want %q at %v", state, checkedAt, wantState, f.now)
	}
}

func awgWrites(runner *fakeSystemRunner) []string {
	runner.mu.Lock()
	defer runner.mu.Unlock()
	var writes []string
	for _, call := range runner.calls {
		if !strings.Contains(call, " show ") {
			writes = append(writes, call)
		}
	}
	return writes
}

func TestAWGMonitorRepairsRoutesForHealthyExit(t *testing.T) {
	const addGuard = "ip -4 route add unreachable default table 2199 metric 1000"
	const addDefault = "ip -4 route add default dev awg-bree table 2199 metric 100"
	tests := []struct {
		name   string
		damage func(*fakeSystemRunner)
		writes []string
	}{
		{"missing default", func(r *fakeSystemRunner) { delete(r.defaults, 2199) }, []string{addDefault}},
		{"missing peer rule", func(r *fakeSystemRunner) { delete(r.rules, 2199) }, []string{
			"ip -4 rule add from 10.66.66.128/25 lookup 2199 pref 2199",
		}},
		{"missing RU rule", func(r *fakeSystemRunner) { delete(r.rules, 2198) }, []string{
			"ip -4 rule add fwmark 0x51 lookup main pref 2198",
		}},
		{"missing guard", func(r *fakeSystemRunner) { delete(r.unreachable, 2199) }, []string{addGuard}},
		{"wrong managed interface", func(r *fakeSystemRunner) { r.defaults[2199] = map[string]bool{"awg-narsil": true} }, []string{
			"ip -4 route del default dev awg-narsil proto boot scope link table 2199 metric 100", addDefault,
		}},
		{"missing table and rules", func(r *fakeSystemRunner) {
			delete(r.unreachable, 2199)
			delete(r.defaults, 2199)
			delete(r.rules, 2198)
			delete(r.rules, 2199)
		}, []string{
			addGuard, "ip -4 rule add fwmark 0x51 lookup main pref 2198",
			"ip -4 rule add from 10.66.66.128/25 lookup 2199 pref 2199", addDefault,
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newAWGMonitorFixture(t, launchAWGBinding(), "bree")
			if status, checkedAt := f.ctrl.AWGRouteStatus(); status != awgRouteUnknown || !checkedAt.IsZero() {
				t.Fatalf("initial status = %q at %v", status, checkedAt)
			}
			// A recovering reserve keeps its cooldown through checks and repair.
			recordHealthFailure(t, f.ctrl, awgProtocol, "narsil", 1, f.now)
			before, err := f.ctrl.Status(awgProtocol)
			if err != nil {
				t.Fatal(err)
			}
			tt.damage(f.runner)
			f.step(t, awgRouteOK, false)
			if writes := awgWrites(f.runner); !slices.Equal(writes, tt.writes) {
				t.Fatalf("writes = %v, want %v", writes, tt.writes)
			}
			if f.probe.callCount() != 2 || strings.Count(strings.Join(f.runner.calls, "\n"), "route show table 2199") != 2 {
				t.Fatalf("expected probes and verification, calls = %v", f.runner.calls)
			}
			after, err := f.ctrl.Status(awgProtocol)
			if err != nil {
				t.Fatal(err)
			}
			prevHealth, _ := findCascadeHealth(before, "narsil")
			nextHealth, _ := findCascadeHealth(after, "narsil")
			if after.Phase != CascadePhaseActive || after.ActiveExit != "bree" ||
				!reflect.DeepEqual(before.LastSwitch, after.LastSwitch) ||
				before.SplitPolicy.Version != after.SplitPolicy.Version ||
				!reflect.DeepEqual(prevHealth.CooldownUntil, nextHealth.CooldownUntil) {
				t.Fatalf("route repair changed confirmed state: before=%+v after=%+v", before, after)
			}
			f.runner.calls = nil
			f.now = f.now.Add(5 * time.Second)
			f.step(t, awgRouteOK, false)
			if writes := awgWrites(f.runner); len(writes) != 0 {
				t.Fatalf("healthy cycle wrote %v", writes)
			}
		})
	}
}

func TestAWGMonitorBlocksAfterUpstreamLossAndRepairsUnavailable(t *testing.T) {
	f := newAWGMonitorFixture(t, launchAWGBinding(), "bree")
	f.probe.fail(awgProtocol, "bree")
	f.probe.fail(awgProtocol, "narsil")
	delete(f.runner.defaults, 2199) // The tunnel disappeared before failover ran.
	f.step(t, awgRouteOK, false)
	before, err := f.ctrl.Status(awgProtocol)
	if err != nil || before.Phase != CascadePhaseUnavailable || before.LastSwitch.Reason != "fail_closed" {
		t.Fatalf("failover result = %+v, %v", before, err)
	}
	f.runner.calls = nil
	f.runner.defaults[2199] = map[string]bool{"awg-narsil": true}
	delete(f.runner.unreachable, 2199)
	delete(f.runner.rules, 2199)
	f.now = f.now.Add(5 * time.Second)
	f.step(t, awgRouteOK, false)
	want := []string{
		"ip -4 route add unreachable default table 2199 metric 1000",
		"ip -4 route del default dev awg-narsil proto boot scope link table 2199 metric 100",
		"ip -4 rule add from 10.66.66.128/25 lookup 2199 pref 2199",
	}
	if writes := awgWrites(f.runner); !slices.Equal(writes, want) {
		t.Fatalf("unavailable writes = %v, want %v", writes, want)
	}
	after, err := f.ctrl.Status(awgProtocol)
	if err != nil || after.Phase != CascadePhaseUnavailable || !reflect.DeepEqual(before.LastSwitch, after.LastSwitch) {
		t.Fatalf("repair result = %+v, %v", after, err)
	}
}

type awgRunnerFunc func(context.Context, string, string, ...string) (string, error)

func (fn awgRunnerFunc) Run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	return fn(ctx, stdin, name, args...)
}

func TestAWGMonitorDeclinesAmbiguousDatapath(t *testing.T) {
	tests := []struct {
		name, command, output string
	}{
		{"foreign peer rule", "-4 -N rule show pref 2199", "2199: from 10.66.66.128/25 iif awg0 lookup 2199"},
		{"duplicate priority", "-4 -N rule show pref 2199", "2199: from 10.66.66.128/25 lookup 2199\n2199: from all lookup 254"},
		{"foreign RU mask", "-4 -N rule show pref 2198", "2198: from all fwmark 0x51/0xff lookup 254"},
		{"foreign interface", "-4 route show table 2199", "default dev eth0 scope link metric 100"},
		{"foreign route via known interface", "-4 route show table 2199", "default via 192.0.2.1 dev awg-bree metric 100"},
		{"foreign metric", "-4 route show table 2199", "default dev awg-bree scope link metric 50"},
		{"foreign guard metric", "-4 route show table 2199", "unreachable default metric 1200"},
		{"competing defaults", "-4 route show table 2199", "default dev awg-bree scope link metric 100\ndefault dev awg-narsil scope link metric 100"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newAWGMonitorFixture(t, launchAWGBinding(), "bree")
			delete(f.runner.unreachable, 2199)
			f.ctrl.actuator.(*SystemCascadeActuator).runner = awgRunnerFunc(func(ctx context.Context, stdin, name string, args ...string) (string, error) {
				if strings.Join(args, " ") == tt.command {
					return tt.output, nil
				}
				return f.runner.Run(ctx, stdin, name, args...)
			})
			f.step(t, awgRouteDrift, true)
			if writes := awgWrites(f.runner); len(writes) != 0 {
				t.Fatalf("conflicting dataptath wrote %v", writes)
			}
		})
	}
}

func TestAWGMonitorReadAndWriteFailure(t *testing.T) {
	f := newAWGMonitorFixture(t, launchAWGBinding(), "bree")
	delete(f.runner.defaults, 2199)
	delete(f.runner.unreachable, 2199)
	f.runner.setFail("rule show pref 2199")
	f.step(t, awgRouteUnknown, true)
	if writes := awgWrites(f.runner); len(writes) != 0 {
		t.Fatalf("read failure wrote %v", writes)
	}
	f.runner.setFail("route add default")
	f.now = f.now.Add(5 * time.Second)
	f.step(t, awgRouteDrift, true)
	if !f.runner.unreachable[2199] || len(f.runner.defaults[2199]) != 0 {
		t.Fatal("write failure did not leave the guard in place")
	}
	f.runner.setFail("")
	if results, err := f.monitor.Step(context.Background()); err != nil || len(results) != 0 {
		t.Fatalf("early retry = %+v, %v", results, err)
	}
	f.now = f.now.Add(5 * time.Second)
	f.step(t, awgRouteOK, false)
}

func TestAWGMonitorLegacyBindingAndMissingTable(t *testing.T) {
	binding := systemCascadeTestConfig().AWG
	binding.Table = 2269
	f := newAWGMonitorFixture(t, binding, "bree")
	f.runner.rules[2269] = "2269: from 10.66.66.99 lookup 2269"
	delete(f.runner.unreachable, 2269)
	delete(f.runner.defaults, 2269)
	f.ctrl.actuator.(*SystemCascadeActuator).runner = awgRunnerFunc(func(ctx context.Context, stdin, name string, args ...string) (string, error) {
		if !f.runner.unreachable[2269] && strings.Join(args, " ") == "-4 route show table 2269" {
			return "", fmt.Errorf("%w: Error: ipv4: FIB table does not exist.\nDump terminated", &exec.ExitError{})
		}
		return f.runner.Run(ctx, stdin, name, args...)
	})
	f.step(t, awgRouteOK, false)
	if strings.Contains(strings.Join(f.runner.calls, "\n"), "2268") {
		t.Fatal("legacy binding inspected or managed a RU rule")
	}
	want := []string{
		"ip -4 route add unreachable default table 2269 metric 1000",
		"ip -4 route add default dev awg-bree table 2269 metric 100",
	}
	if writes := awgWrites(f.runner); !slices.Equal(writes, want) {
		t.Fatalf("legacy writes = %v, want %v", writes, want)
	}
}

func TestAWGMonitorSerializesRepairWithManualSwitch(t *testing.T) {
	f := newAWGMonitorFixture(t, launchAWGBinding(), "bree")
	delete(f.runner.defaults, 2199)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	f.ctrl.actuator.(*SystemCascadeActuator).runner = awgRunnerFunc(func(ctx context.Context, stdin, name string, args ...string) (string, error) {
		if strings.Join(args, " ") == "-4 route show table 2199" {
			once.Do(func() {
				close(entered)
				select {
				case <-release:
				case <-ctx.Done():
				}
			})
		}
		return f.runner.Run(ctx, stdin, name, args...)
	})
	monitorDone := make(chan error, 1)
	go func() { monitorDone <- f.ctrl.monitorAWGCycle(context.Background()) }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("AWG check never reached route read")
	}
	if f.ctrl.mu.TryLock() {
		f.ctrl.mu.Unlock()
		close(release)
		t.Fatal("route repair does not hold the controller operation lock")
	}
	switchDone := make(chan error, 1)
	go func() {
		_, err := f.ctrl.ManualSwitch(context.Background(), awgProtocol, "narsil", false)
		switchDone <- err
	}()
	close(release)
	for _, done := range []chan error{monitorDone, switchDone} {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("concurrent cycle or switch deadlocked")
		}
	}
	cascade, err := f.ctrl.Status(awgProtocol)
	if err != nil || cascade.ActiveExit != "narsil" || !cascade.LastSwitch.Manual ||
		!reflect.DeepEqual(f.runner.defaults[2199], map[string]bool{"awg-narsil": true}) {
		t.Fatalf("manual switch result = %+v, %v, routes = %v", cascade, err, f.runner.defaults)
	}
}

func TestAWGRUMarkConfiguration(t *testing.T) {
	binding := launchAWGBinding()
	path := writeSystemCascadeConfig(t, SystemCascadeConfig{AWG: binding}, 0600)
	cfg, err := loadSystemCascadeConfig(path)
	if err != nil || cfg.AWG.RUMark == nil || *cfg.AWG.RUMark != 81 {
		t.Fatalf("launch binding = %+v, %v", cfg, err)
	}
	for _, mark := range []int{0, -1, 82} {
		binding.RUMark = &mark
		if _, err := normalizeAWGBinding(binding); !errors.Is(err, ErrCascadeSystemConfig) {
			t.Fatalf("ru_mark %d: %v", mark, err)
		}
	}
}
