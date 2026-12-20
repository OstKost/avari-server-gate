package service

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestCascadeHealthPolicyValidation(t *testing.T) {
	defaults := DefaultCascadeHealthPolicy()
	if defaults != (CascadeHealthPolicy{IntervalSeconds: 5, TimeoutSeconds: 2, FailureThreshold: 3, SuccessThreshold: 2, CooldownSeconds: 30}) {
		t.Fatalf("defaults = %+v", defaults)
	}
	normalized, err := normalizeCascadeHealthPolicy(CascadeHealthPolicy{})
	if err != nil || normalized != defaults {
		t.Fatalf("zero policy = %+v, %v", normalized, err)
	}
	custom := CascadeHealthPolicy{IntervalSeconds: 10, TimeoutSeconds: 3, FailureThreshold: 4, SuccessThreshold: 2, CooldownSeconds: 0}
	if got, err := normalizeCascadeHealthPolicy(custom); err != nil || got != custom {
		t.Fatalf("custom policy = %+v, %v", got, err)
	}
	bad := []CascadeHealthPolicy{
		{IntervalSeconds: 0, TimeoutSeconds: 1, FailureThreshold: 1, SuccessThreshold: 1},
		{IntervalSeconds: 5, TimeoutSeconds: 0, FailureThreshold: 1, SuccessThreshold: 1},
		{IntervalSeconds: 5, TimeoutSeconds: 6, FailureThreshold: 1, SuccessThreshold: 1},
		{IntervalSeconds: 5, TimeoutSeconds: 2, FailureThreshold: 0, SuccessThreshold: 1},
		{IntervalSeconds: 5, TimeoutSeconds: 2, FailureThreshold: 1, SuccessThreshold: 0},
		{IntervalSeconds: 5, TimeoutSeconds: 2, FailureThreshold: 1, SuccessThreshold: 1, CooldownSeconds: -1},
		{IntervalSeconds: maxCascadeSeconds + 1, TimeoutSeconds: 2, FailureThreshold: 1, SuccessThreshold: 1},
		{IntervalSeconds: 5, TimeoutSeconds: 2, FailureThreshold: maxCascadeThreshold + 1, SuccessThreshold: 1},
	}
	for i, policy := range bad {
		if _, err := normalizeCascadeHealthPolicy(policy); !errors.Is(err, ErrCascadeInvalid) {
			t.Errorf("bad health policy %d accepted: %v", i, err)
		}
	}
}

func TestCascadeSplitPolicyValidation(t *testing.T) {
	defaults := DefaultCascadeSplitPolicy()
	if defaults.Version != 1 || defaults.DefaultAction != CascadeSplitActionCascade || len(defaults.Rules) != 0 {
		t.Fatalf("defaults = %+v", defaults)
	}
	policy := CascadeSplitPolicy{
		Version:       3,
		DefaultAction: CascadeSplitActionCascade,
		Rules: []CascadeSplitRule{
			{ID: "local-ip", CIDR: "10.0.0.7/8", Action: CascadeSplitActionDirect},
			{ID: "example", DomainSuffix: "Example.COM", Transport: "TCP", Action: CascadeSplitActionDirect},
		},
	}
	normalized, err := normalizeCascadeSplitPolicy(policy)
	if err != nil {
		t.Fatalf("valid split policy: %v", err)
	}
	if normalized.Rules[0].CIDR != "10.0.0.0/8" || normalized.Rules[1].DomainSuffix != "example.com" || normalized.Rules[1].Transport != "tcp" {
		t.Fatalf("policy was not canonicalized: %+v", normalized.Rules)
	}

	bad := []CascadeSplitPolicy{
		{Version: 0, DefaultAction: CascadeSplitActionCascade, Rules: []CascadeSplitRule{}},
		{Version: 1, DefaultAction: CascadeSplitActionDirect, Rules: []CascadeSplitRule{}},
		{Version: 1, DefaultAction: "", Rules: []CascadeSplitRule{}},
		{Version: 1, DefaultAction: CascadeSplitActionCascade, Rules: []CascadeSplitRule{{ID: "x", Action: CascadeSplitActionDirect}}},
		{Version: 1, DefaultAction: CascadeSplitActionCascade, Rules: []CascadeSplitRule{{ID: "x", DomainSuffix: "example.com", CIDR: "192.0.2.0/24", Action: CascadeSplitActionDirect}}},
		{Version: 1, DefaultAction: CascadeSplitActionCascade, Rules: []CascadeSplitRule{{ID: "Bad ID", CIDR: "192.0.2.0/24", Action: CascadeSplitActionDirect}}},
		{Version: 1, DefaultAction: CascadeSplitActionCascade, Rules: []CascadeSplitRule{{ID: "dup", CIDR: "192.0.2.0/24", Action: CascadeSplitActionDirect}, {ID: "dup", CIDR: "198.51.100.0/24", Action: CascadeSplitActionCascade}}},
		{Version: 1, DefaultAction: CascadeSplitActionCascade, Rules: []CascadeSplitRule{{ID: "x", DomainSuffix: ".example.com", Action: CascadeSplitActionDirect}}},
		{Version: 1, DefaultAction: CascadeSplitActionCascade, Rules: []CascadeSplitRule{{ID: "x", DomainSuffix: "exa_mple.com", Action: CascadeSplitActionDirect}}},
		{Version: 1, DefaultAction: CascadeSplitActionCascade, Rules: []CascadeSplitRule{{ID: "x", CIDR: "192.0.2.1", Action: CascadeSplitActionDirect}}},
		{Version: 1, DefaultAction: CascadeSplitActionCascade, Rules: []CascadeSplitRule{{ID: "x", CIDR: "192.0.2.0/24", Port: 70000, Action: CascadeSplitActionDirect}}},
		{Version: 1, DefaultAction: CascadeSplitActionCascade, Rules: []CascadeSplitRule{{ID: "x", CIDR: "192.0.2.0/24", Transport: "icmp", Action: CascadeSplitActionDirect}}},
		{Version: 1, DefaultAction: CascadeSplitActionCascade, Rules: []CascadeSplitRule{{ID: "x", CIDR: "192.0.2.0/24", Action: "block"}}},
	}
	for i, p := range bad {
		if _, err := normalizeCascadeSplitPolicy(p); !errors.Is(err, ErrCascadeInvalid) {
			t.Errorf("bad split policy %d accepted: %v", i, err)
		}
	}
}

func TestEvaluateCascadeSplitOrderedRulesAndFailClosed(t *testing.T) {
	policy := CascadeSplitPolicy{
		Version:       2,
		DefaultAction: CascadeSplitActionCascade,
		Rules: []CascadeSplitRule{
			{ID: "direct-domain", DomainSuffix: "example.com", Action: CascadeSplitActionDirect},
			{ID: "direct-net", CIDR: "192.0.2.0/24", Port: 443, Transport: "tcp", Action: CascadeSplitActionDirect},
			{ID: "cascade-sub", DomainSuffix: "cascade.example.com", Action: CascadeSplitActionCascade},
		},
	}
	cases := []struct {
		name string
		dest CascadeDestination
		want CascadeSplitAction
	}{
		{"domain exact", CascadeDestination{Domain: "example.com"}, CascadeSplitActionDirect},
		{"domain sub", CascadeDestination{Domain: "API.Example.COM."}, CascadeSplitActionDirect},
		{"domain boundary", CascadeDestination{Domain: "badexample.com"}, CascadeSplitActionCascade},
		{"cidr match", CascadeDestination{IP: "192.0.2.55", Port: 443, Transport: "TCP"}, CascadeSplitActionDirect},
		{"cidr wrong port", CascadeDestination{IP: "192.0.2.55", Port: 8443, Transport: "tcp"}, CascadeSplitActionCascade},
		{"cidr wrong transport", CascadeDestination{IP: "192.0.2.55", Port: 443, Transport: "udp"}, CascadeSplitActionCascade},
		{"default cascade", CascadeDestination{Domain: "unmatched.org", Port: 443, Transport: "tcp"}, CascadeSplitActionCascade},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := EvaluateCascadeSplit(policy, tc.dest)
			if err != nil || got != tc.want {
				t.Fatalf("EvaluateCascadeSplit = %q, %v; want %q", got, err, tc.want)
			}
		})
	}

	if _, err := EvaluateCascadeSplit(CascadeSplitPolicy{Version: 1, DefaultAction: CascadeSplitActionDirect}, CascadeDestination{Domain: "example.com"}); !errors.Is(err, ErrCascadeInvalid) {
		t.Fatalf("invalid policy did not fail closed: %v", err)
	}
	if _, err := EvaluateCascadeSplit(DefaultCascadeSplitPolicy(), CascadeDestination{IP: "not-an-ip"}); !errors.Is(err, ErrCascadeInvalid) {
		t.Fatalf("invalid destination did not fail closed: %v", err)
	}
}

func TestCascadeStateStoresPolicyAndLastSwitch(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	policy := &CascadeHealthPolicy{IntervalSeconds: 10, TimeoutSeconds: 3, FailureThreshold: 4, SuccessThreshold: 2, CooldownSeconds: 45}
	split := &CascadeSplitPolicy{
		Version:       2,
		DefaultAction: CascadeSplitActionCascade,
		Rules: []CascadeSplitRule{
			{ID: "direct-example", DomainSuffix: "example.com", Action: CascadeSplitActionDirect},
		},
	}
	state := CascadeState{Cascades: []Cascade{}}
	def := CascadeDefinition{
		Protocol:     CascadeProtocolMieru,
		Exits:        []CascadeExit{{ID: "narsil", Endpoint: "narsil.example.net:28621", Priority: 1, Enabled: true}},
		HealthPolicy: policy,
		SplitPolicy:  split,
	}
	if err := state.Configure(def, now); err != nil {
		t.Fatalf("configure: %v", err)
	}
	if state.Cascades[0].HealthPolicy != *policy {
		t.Fatalf("health policy = %+v", state.Cascades[0].HealthPolicy)
	}
	if !reflect.DeepEqual(state.Cascades[0].SplitPolicy, *split) {
		t.Fatalf("split policy = %+v", state.Cascades[0].SplitPolicy)
	}
	state.Cascades[0].Phase = CascadePhaseActive
	state.Cascades[0].ActiveExit = "narsil"
	state.Cascades[0].LastSwitch = &CascadeSwitchRecord{
		From: "", To: "narsil", Reason: "manual", Manual: true, At: now,
	}
	if err := state.Validate(); err != nil {
		t.Fatalf("valid state rejected: %v", err)
	}

	// Round-trip through the durable store preserves policy and switch record.
	path := filepath.Join(t.TempDir(), "cascades.json")
	store := NewCascadeStore(path)
	if _, err := store.Update(0, func(s *CascadeState) error {
		*s = cloneCascadeState(state)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	loaded, err := NewCascadeStore(path).Load()
	state.Generation = 1
	if err != nil || !equalCascadeState(*loaded, state) {
		t.Fatalf("round-trip = %+v, %v", loaded, err)
	}

	// Changing only a policy is a real configuration change and resets stale
	// runtime observations; repeating it is idempotent.
	def.SplitPolicy = &CascadeSplitPolicy{
		Version:       3,
		DefaultAction: CascadeSplitActionCascade,
		Rules:         []CascadeSplitRule{{ID: "direct-example", DomainSuffix: "example.com", Action: CascadeSplitActionDirect}},
	}
	if err := state.Configure(def, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if state.Cascades[0].Phase != CascadePhaseConfigured || state.Cascades[0].LastSwitch != nil || state.Cascades[0].SplitPolicy.Version != 3 {
		t.Fatalf("policy change did not reset state: %+v", state.Cascades[0])
	}
	before := cloneCascadeState(state)
	if err := state.Configure(def, now.Add(2*time.Minute)); err != nil || !equalCascadeState(before, state) {
		t.Fatalf("repeat policy configure changed state: %v", err)
	}

	// Invalid policies and switch records are rejected.
	badHealth := cloneCascadeState(state)
	badHealth.Cascades[0].HealthPolicy.FailureThreshold = 0
	if err := badHealth.Validate(); !errors.Is(err, ErrCascadeInvalid) && !errors.Is(err, ErrCascadeStateInvalid) {
		t.Fatalf("invalid health policy accepted: %v", err)
	}
	badSplit := cloneCascadeState(state)
	badSplit.Cascades[0].SplitPolicy.DefaultAction = CascadeSplitActionDirect
	if err := badSplit.Validate(); !errors.Is(err, ErrCascadeInvalid) && !errors.Is(err, ErrCascadeStateInvalid) {
		t.Fatalf("invalid split policy accepted: %v", err)
	}
	badSwitch := cloneCascadeState(state)
	badSwitch.Cascades[0].LastSwitch = &CascadeSwitchRecord{From: "missing", To: "narsil", Reason: "manual", At: now}
	if err := badSwitch.Validate(); !errors.Is(err, ErrCascadeStateInvalid) {
		t.Fatalf("invalid switch record accepted: %v", err)
	}
}

func TestCascadePolicyNoSecretsInSerializedState(t *testing.T) {
	state := CascadeState{Cascades: []Cascade{}}
	if err := state.Configure(CascadeDefinition{
		Protocol: CascadeProtocolHysteria2,
		Exits:    []CascadeExit{{ID: "narsil", Endpoint: "narsil.example.net:8461", Priority: 1, Enabled: true}},
		SplitPolicy: &CascadeSplitPolicy{
			Version: 1, DefaultAction: CascadeSplitActionCascade,
			Rules: []CascadeSplitRule{{ID: "direct", DomainSuffix: "example.com", Action: CascadeSplitActionDirect}},
		},
	}, time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, forbidden := range []string{"password", "private", "credential", "secret"} {
		if containsFold(text, forbidden) {
			t.Fatalf("serialized policy contains %q: %s", forbidden, text)
		}
	}
}

func containsFold(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if equalFoldASCII(s[i:i+len(sub)], sub) {
			return true
		}
	}
	return false
}

func equalFoldASCII(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		ca, cb := a[i], b[i]
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}

func TestCascadeStateFilePermissionsWithPolicies(t *testing.T) {
	// Keep the state path private even after adding split rules and policy data.
	path := filepath.Join(t.TempDir(), "cascades.json")
	store := NewCascadeStore(path)
	if _, err := store.Update(0, func(s *CascadeState) error {
		return s.Configure(CascadeDefinition{
			Protocol: CascadeProtocolAmneziaWG,
			Exits:    []CascadeExit{{ID: "narsil", Endpoint: "narsil.example.net:51821", Priority: 1, Enabled: true}},
			SplitPolicy: &CascadeSplitPolicy{
				Version: 1, DefaultAction: CascadeSplitActionCascade,
				Rules: []CascadeSplitRule{{ID: "direct", CIDR: "192.0.2.0/24", Action: CascadeSplitActionDirect}},
			},
		}, time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC))
	}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("state mode = %v, %v", info, err)
	}
}
