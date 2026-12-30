package diagnostics

import (
	"testing"
	"time"
)

func TestCascadeAssessmentDistinguishesReserveAndEgress(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name      string
		gateState string
		active    string
		age       time.Duration
		available bool
		reserve   int
		reason    string
		want      healthStatus
	}{
		{name: "serving with no reserve", gateState: "known", active: "healthy", available: true, reserve: 1, reason: "SINGLE_EXIT_NO_RESERVE", want: healthAttention},
		{name: "confirmed active egress failure with reserve", gateState: "known", active: "unhealthy", available: true, reserve: 1, reason: "SINGLE_EXIT_NO_RESERVE", want: healthDegraded},
		{name: "confirmed active egress failure without reserve", gateState: "known", active: "unhealthy", available: false, reason: "NO_HEALTHY_EXIT", want: healthUnhealthy},
		{name: "no Gate evidence", gateState: "unknown", active: "unknown", reason: "GATE_UNREACHABLE", want: healthUnknown},
		{name: "stale Gate", gateState: "known", age: time.Hour, active: "unhealthy", reason: "NO_HEALTHY_EXIT", want: healthUnknown},
		{name: "missing active exit fields", gateState: "known", available: true, reserve: 2, want: healthAttention},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			view := map[string]any{
				"last_checked": now.Add(-tt.age).Format(time.RFC3339), "gate_state": tt.gateState, "available": tt.available,
				"active_exit": map[string]any{"egress_health": tt.active}, "exit_pool": map[string]any{"healthy_count": tt.reserve},
				"reason": map[string]any{"code": tt.reason},
			}
			if got := assessCascade(view, now, 90*time.Second); got.Status != tt.want {
				t.Fatalf("assessment = %+v, want %s", got, tt.want)
			}
		})
	}
}
