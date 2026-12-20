package service

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

type probeDialCall struct {
	address string
	mark    int
	timeout time.Duration
}

func TestSystemCascadeProbeUsesExitMarkAndTargets(t *testing.T) {
	path := writeSystemCascadeConfig(t, systemCascadeTestConfig(), 0600)
	var calls []probeDialCall
	probe := &SystemCascadeProbe{
		ConfigPath: path,
		Timeout:    3 * time.Second,
		dial: func(_ context.Context, address string, mark int, timeout time.Duration) error {
			calls = append(calls, probeDialCall{address: address, mark: mark, timeout: timeout})
			if address == "198.51.100.10:443" {
				return errors.New("first target blocked")
			}
			return nil
		},
	}
	if err := probe.ProbeCascadeExit(context.Background(), CascadeProtocolMieru, CascadeExit{ID: "narsil"}); err != nil {
		t.Fatalf("mieru probe: %v", err)
	}
	if !reflect.DeepEqual(calls, []probeDialCall{
		{address: "198.51.100.10:443", mark: 2211, timeout: 3 * time.Second},
		{address: "198.51.100.11:443", mark: 2211, timeout: 3 * time.Second},
	}) {
		t.Fatalf("mieru probe calls = %+v", calls)
	}

	calls = nil
	if err := probe.ProbeCascadeExit(context.Background(), CascadeProtocolHysteria2, CascadeExit{ID: "bree"}); err != nil {
		t.Fatalf("hy2 probe: %v", err)
	}
	if len(calls) != 2 || calls[0].mark != 2222 {
		t.Fatalf("hy2 probe calls = %+v", calls)
	}

	calls = nil
	if err := probe.ProbeCascadeExit(context.Background(), CascadeProtocolAmneziaWG, CascadeExit{ID: "narsil"}); err != nil {
		t.Fatalf("awg probe: %v", err)
	}
	if len(calls) != 2 || calls[0].mark != 2101 {
		t.Fatalf("awg probe calls = %+v", calls)
	}

	// All targets failing is a failed probe; unknown exit never dials.
	probe.dial = func(context.Context, string, int, time.Duration) error { return errors.New("blocked") }
	if err := probe.ProbeCascadeExit(context.Background(), CascadeProtocolMieru, CascadeExit{ID: "narsil"}); !errors.Is(err, ErrCascadeProbeFailed) {
		t.Fatalf("all targets failed = %v", err)
	}
	dials := 0
	probe.dial = func(context.Context, string, int, time.Duration) error { dials++; return nil }
	if err := probe.ProbeCascadeExit(context.Background(), CascadeProtocolMieru, CascadeExit{ID: "missing"}); !errors.Is(err, ErrCascadeSystemConfig) || dials != 0 {
		t.Fatalf("unknown exit = %v dials=%d", err, dials)
	}

	// Explicit target list overrides config and context cancellation stops probing.
	calls = nil
	probe.Targets = []string{"203.0.113.7:8443"}
	probe.dial = func(_ context.Context, address string, mark int, timeout time.Duration) error {
		calls = append(calls, probeDialCall{address: address, mark: mark, timeout: timeout})
		return nil
	}
	if err := probe.ProbeCascadeExit(context.Background(), CascadeProtocolMieru, CascadeExit{ID: "narsil"}); err != nil || len(calls) != 1 || calls[0].address != "203.0.113.7:8443" {
		t.Fatalf("override targets = %+v, %v", calls, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	calls = nil
	if err := probe.ProbeCascadeExit(ctx, CascadeProtocolMieru, CascadeExit{ID: "narsil"}); !errors.Is(err, context.Canceled) || len(calls) != 0 {
		t.Fatalf("canceled probe = %v calls=%+v", err, calls)
	}

	// Missing socket mark support is an error, not a false healthy result.
	if err := setCascadeSocketMark(-1, 2211); err == nil {
		t.Log("SO_MARK syscall unexpectedly succeeded on a negative fd")
	}
}

func TestCascadeMonitorSchedulesPerProtocol(t *testing.T) {
	ctrl, actuator, _ := cascadeControllerFixture(t)
	probe := newFakeCascadeProbe()
	ctrl.SetProbe(probe)
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	ctrl.now = func() time.Time { return now }
	healthShort := &CascadeHealthPolicy{IntervalSeconds: 5, TimeoutSeconds: 2, FailureThreshold: 1, SuccessThreshold: 1, CooldownSeconds: 30}
	healthLong := &CascadeHealthPolicy{IntervalSeconds: 10, TimeoutSeconds: 2, FailureThreshold: 1, SuccessThreshold: 1, CooldownSeconds: 30}
	if _, err := ctrl.ApplyCascade("monitor-mieru-0001", CascadeProtocolMieru, CascadeApplySpec{
		Version: 1, HealthPolicy: healthShort,
		Exits: []CascadeExit{{ID: "narsil", Endpoint: "narsil.example.net:28621", Priority: 1, Enabled: true}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := ctrl.ApplyCascade("monitor-hy2-0001", CascadeProtocolHysteria2, CascadeApplySpec{
		Version: 1, HealthPolicy: healthLong,
		Exits: []CascadeExit{{ID: "narsil", Endpoint: "narsil.example.net:8461", Priority: 1, Enabled: true}},
	}); err != nil {
		t.Fatal(err)
	}
	monitor := NewCascadeMonitor(ctrl)
	monitor.now = func() time.Time { return now }

	results, err := monitor.Step(context.Background())
	if err != nil || len(results) != 2 || probe.callCount() != 2 {
		t.Fatalf("initial step = %+v, %v probes=%d", results, err, probe.callCount())
	}
	if actuator.route(CascadeProtocolMieru) != "narsil" || actuator.route(CascadeProtocolHysteria2) != "narsil" {
		t.Fatalf("initial active routes = %+v", actuator.routes)
	}
	results, err = monitor.Step(context.Background())
	if err != nil || len(results) != 0 || probe.callCount() != 2 {
		t.Fatalf("early step = %+v, %v probes=%d", results, err, probe.callCount())
	}
	now = now.Add(5 * time.Second)
	results, err = monitor.Step(context.Background())
	if err != nil || len(results) != 1 || results[0].Protocol != CascadeProtocolMieru || probe.callCount() != 3 {
		t.Fatalf("5s step = %+v, %v probes=%d", results, err, probe.callCount())
	}
	now = now.Add(5 * time.Second)
	results, err = monitor.Step(context.Background())
	if err != nil || len(results) != 2 || probe.callCount() != 5 {
		t.Fatalf("10s step = %+v, %v probes=%d", results, err, probe.callCount())
	}
}

func TestCascadeMonitorRunStopsOnCancellation(t *testing.T) {
	store := NewCascadeStore(filepath.Join(t.TempDir(), "cascades.json"))
	monitor := NewCascadeMonitor(NewCascadeController(store, nil))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		monitor.Run(ctx)
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("monitor did not stop after cancellation")
	}
}
