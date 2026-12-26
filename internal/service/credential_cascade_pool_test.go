package service

import (
	"context"
	"strings"
	"testing"
)

func TestSystemCascadeAWGActuatorAcceptCascadePoolSubnet(t *testing.T) {
	cfg := systemCascadeTestConfig()
	cfg.AWG.PeerCIDR = awgCascadeNetwork
	path := writeSystemCascadeConfig(t, cfg, 0600)
	loaded, err := loadSystemCascadeConfig(path)
	if err != nil {
		t.Fatalf("cascade /25 config rejected: %v", err)
	}
	if loaded.AWG.PeerCIDR != awgCascadeNetwork {
		t.Fatalf("normalized peer_cidr = %q", loaded.AWG.PeerCIDR)
	}
	runner := newFakeSystemRunner()
	actuator := &SystemCascadeActuator{ConfigPath: path, NftPath: "nft", IPPath: "ip", runner: runner}
	ctx := context.Background()
	if err := actuator.ApplyCascadeRoute(ctx, CascadeProtocolAmneziaWG, "narsil"); err != nil {
		t.Fatalf("apply cascade pool: %v", err)
	}
	runner.mu.Lock()
	rule := runner.rules[2199]
	runner.mu.Unlock()
	if !strings.Contains(rule, "from "+awgCascadeNetwork+" lookup 2199") {
		t.Fatalf("AWG policy rule does not match cascade pool: %q", rule)
	}
	if observed, err := actuator.ObserveCascadeRoute(ctx, CascadeProtocolAmneziaWG); err != nil || observed != "narsil" {
		t.Fatalf("observe cascade pool = %q, %v", observed, err)
	}
	if err := actuator.ApplyCascadeRoute(ctx, CascadeProtocolAmneziaWG, ""); err != nil {
		t.Fatalf("block cascade pool: %v", err)
	}
	runner.mu.Lock()
	blockedRule := runner.rules[2199]
	unreachable := runner.unreachable[2199]
	runner.mu.Unlock()
	if !unreachable || !strings.Contains(blockedRule, awgCascadeNetwork) {
		t.Fatalf("blocked cascade pool state missing: unreachable=%v rule=%q", unreachable, blockedRule)
	}
}
