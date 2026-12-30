package diagnostics

import (
	"encoding/json"
	"testing"
	"time"

	"avari-control-plane/internal/store"
)

func TestHealthMatrixAssessment(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name          string
		enabled, gate bool
		age           time.Duration
		checks        []ProbeCheck
		want          string
	}{
		{name: "disabled", gate: true, want: "unknown"},
		{name: "unreachable Gate without client evidence", enabled: true, want: "unknown"},
		{name: "sensor failure only reduces confidence", enabled: true, gate: true, checks: []ProbeCheck{{Layer: "sensor", Outcome: "error", VantageKind: "ru"}}, want: "attention"},
		{name: "stale failure is not current", enabled: true, gate: true, age: time.Hour, checks: []ProbeCheck{{Layer: "tcp", Outcome: "refused"}}, want: "unknown"},
		{name: "responsive client port with unavailable Gate", enabled: true, checks: []ProbeCheck{{Layer: "tcp", Outcome: "ok"}}, want: "degraded"},
		{name: "confirmed Gate and client failure", enabled: true, checks: []ProbeCheck{{Layer: "tcp", Outcome: "refused"}}, want: "unhealthy"},
		{name: "AWG timeout is ambiguous", enabled: true, gate: true, checks: []ProbeCheck{{Layer: "udp", Protocol: "awg", Outcome: "timeout"}}, want: "attention"},
		{name: "healthy", enabled: true, gate: true, checks: []ProbeCheck{{Layer: "tcp", Outcome: "ok"}}, want: "healthy"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			at := now.Add(-tt.age)
			state := "unhealthy"
			if tt.gate {
				state = "healthy"
			}
			n := store.Node{Enabled: tt.enabled, Health: state, GateReachable: tt.gate, LastCheckedAt: &at}
			raw, err := json.Marshal(tt.checks)
			if err != nil {
				t.Fatal(err)
			}
			d := store.NodeDiagnostic{CheckedAt: at, ResultsJSON: string(raw)}
			got := assessNode(n, &d, now, 90*time.Second, 6*time.Minute, 500)
			if string(got.Status) != tt.want {
				t.Fatalf("status = %s, want %s: %+v", got.Status, tt.want, got)
			}
		})
	}
}
