package main

import (
	"testing"

	"gopkg.in/yaml.v3"
)

func TestNodeSeedProbeTCPPortsYAML(t *testing.T) {
	data := []byte(`nodes:
  - slug: omitted
    ip: 192.0.2.10
  - slug: list
    ip: 192.0.2.11
    probe_tcp_ports: [28443, 8443]
  - slug: empty
    ip: 192.0.2.12
    probe_tcp_ports: []
`)
	var sf nodeSeedFile
	if err := yaml.Unmarshal(data, &sf); err != nil {
		t.Fatal(err)
	}
	if len(sf.Nodes) != 3 {
		t.Fatalf("nodes = %d", len(sf.Nodes))
	}
	if sf.Nodes[0].ProbeTCPPorts != nil {
		t.Fatalf("omitted probe_tcp_ports should be nil, got %+v", sf.Nodes[0].ProbeTCPPorts)
	}
	if sf.Nodes[1].ProbeTCPPorts == nil || len(*sf.Nodes[1].ProbeTCPPorts) != 2 || (*sf.Nodes[1].ProbeTCPPorts)[0] != 28443 || (*sf.Nodes[1].ProbeTCPPorts)[1] != 8443 {
		t.Fatalf("list probe_tcp_ports = %+v", sf.Nodes[1].ProbeTCPPorts)
	}
	if sf.Nodes[2].ProbeTCPPorts == nil || len(*sf.Nodes[2].ProbeTCPPorts) != 0 {
		t.Fatalf("empty probe_tcp_ports = %+v, want non-nil empty slice", sf.Nodes[2].ProbeTCPPorts)
	}
}
