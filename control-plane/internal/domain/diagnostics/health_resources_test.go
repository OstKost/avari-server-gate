package diagnostics

import (
	"testing"

	"avari-control-plane/internal/config"
	"avari-control-plane/internal/gate/generated"
)

func TestResourceThresholdsUseSustainedSamples(t *testing.T) {
	saturation, warning := 97.0, 83.0
	tests := []struct {
		name string
		host generated.HostHealth
		cfg  config.HealthResourceConfig
		want healthStatus
	}{
		{name: "spike", host: generated.HostHealth{CpuPercent: &saturation, MemoryPercent: &saturation}, want: healthHealthy},
		{name: "sustained warning", host: generated.HostHealth{Cpu5mMinPercent: &warning}, want: healthAttention},
		{name: "sustained critical", host: generated.HostHealth{Memory5mMinPercent: &saturation}, want: healthDegraded},
		{name: "custom threshold", host: generated.HostHealth{Cpu5mMinPercent: &warning}, cfg: config.HealthResourceConfig{CPUWarningPercent: 90}, want: healthHealthy},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			health := healthAssessment{Status: healthHealthy}
			health.applyResources(&tt.host, tt.cfg)
			if health.Status != tt.want {
				t.Fatalf("health = %+v, want %s", health, tt.want)
			}
		})
	}
}
