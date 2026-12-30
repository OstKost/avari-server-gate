package diagnostics

import (
	"encoding/json"
	"slices"
	"testing"

	"avari-control-plane/internal/config"
	"avari-control-plane/internal/gate/generated"
	"avari-control-plane/internal/store"
)

func TestHealthProbePlanIsApplicableAndUsesConfiguredPorts(t *testing.T) {
	var gate generated.StatusResponse
	if err := json.Unmarshal([]byte(`{"mita":{"installed":true,"daemon_running":true,"port":38443,"users_count":0},
		"hysteria":{"configured":true,"port":9443},"host_health":{"awg_interfaces":[{"name":"awg0","listen_port":49100},{"name":"awg1","listen_port":49101}]}}`), &gate); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default().Diagnostics
	cfg.HealthProbeOverrides = map[string][]config.HealthProbeTarget{
		"rivendell": {{Protocol: "mieru", Transport: "tcp", Port: 38443}},
	}
	empty := []int{}
	rivendell := store.NodeWithCapabilities{Node: store.Node{Slug: "rivendell", ProbeTCPPorts: &empty},
		Capabilities: []store.NodeCapability{{Protocol: "hy2", Direct: true}}}
	plan, local := nodeProbePlan(rivendell, &gate, cfg, true)
	if len(local) != 0 || !slices.Equal(plan, []config.HealthProbeTarget{{Protocol: "hy2", Transport: "quic", Port: 9443}}) {
		t.Fatalf("Hy2-only node received unrelated probes: %v, %v", plan, local)
	}
	dale := store.NodeWithCapabilities{Node: store.Node{Slug: "dale"},
		Capabilities: []store.NodeCapability{{Protocol: "mieru", Direct: true}}}
	plan, local = nodeProbePlan(dale, &gate, cfg, true)
	if len(plan) != 0 || len(local) != 1 || local[0].ErrorClass != "lazy_idle" {
		t.Fatalf("lazy-idle Mieru was not excluded: %v, %v", plan, local)
	}
	*gate.Mita.UsersCount = 1
	plan, local = nodeProbePlan(dale, &gate, cfg, true)
	if len(plan) != 1 || plan[0].Port != 38443 || len(local) != 1 || local[0].Outcome != "refused" {
		t.Fatalf("active Mieru without proxy was not checked: %v, %v", plan, local)
	}
	awg := store.NodeWithCapabilities{Capabilities: []store.NodeCapability{{Protocol: "awg", CascadeEntry: true}}}
	plan, _ = nodeProbePlan(awg, &gate, cfg, true)
	if len(plan) != 2 || plan[0].Port != 49100 || plan[1].Port != 49101 {
		t.Fatalf("AWG interface listen ports lost: %v", plan)
	}
	plan, _ = nodeProbePlan(awg, nil, cfg, false)
	if len(plan) != 0 {
		t.Fatalf("probed a guessed AWG port on old Gate: %v", plan)
	}
}
