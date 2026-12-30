package diagnostics

import (
	"time"

	"avari-control-plane/internal/config"
	"avari-control-plane/internal/gate/generated"
)

type resourceSummary struct {
	CheckedAt     time.Time `json:"checked_at"`
	Fresh         bool      `json:"fresh"`
	CPUPercent    *float64  `json:"cpu_percent,omitempty"`
	MemoryPercent *float64  `json:"memory_percent,omitempty"`
	DiskPercent   *float64  `json:"disk_percent,omitempty"`
	UptimeSeconds *float64  `json:"uptime_seconds,omitempty"`
}

func (s *Service) gateObservation(id string, now time.Time) *generated.StatusResponse {
	if source, ok := s.Cascade.(interface {
		GateObservation(string, time.Time) *generated.StatusResponse
	}); ok {
		return source.GateObservation(id, now)
	}
	return nil
}

func (s *Service) hostSample(id string, now time.Time) *generated.HostHealth {
	if status := s.gateObservation(id, now); status != nil && status.HostHealth != nil && !status.HostHealth.CheckedAt.IsZero() {
		return status.HostHealth
	}
	return nil
}

func resourceSnapshot(host *generated.HostHealth, now time.Time) *resourceSummary {
	if host == nil {
		return nil
	}
	window := assessment(healthUnknown, "", &host.CheckedAt, now, 3*time.Minute)
	return &resourceSummary{
		CheckedAt: host.CheckedAt, Fresh: window.Freshness == "fresh",
		CPUPercent: host.CpuPercent, MemoryPercent: host.MemoryPercent, DiskPercent: host.DiskPercent,
		UptimeSeconds: host.UptimeSeconds,
	}
}

func (a *healthAssessment) applyResources(host *generated.HostHealth, cfg config.HealthResourceConfig) {
	type threshold struct {
		value      *float64
		warn, high int
		code       string
	}
	thresholds := []threshold{
		{host.Cpu5mMinPercent, positiveInt(cfg.CPUWarningPercent, 80), positiveInt(cfg.CPUCriticalPercent, 95), "CPU_PRESSURE"},
		{host.Memory5mMinPercent, positiveInt(cfg.MemoryWarningPercent, 80), positiveInt(cfg.MemoryCriticalPercent, 95), "MEMORY_PRESSURE"},
		{host.DiskPercent, positiveInt(cfg.DiskWarningPercent, 80), positiveInt(cfg.DiskCriticalPercent, 90), "DISK_PRESSURE"},
		{host.InodesPercent, positiveInt(cfg.InodesWarningPercent, 80), 100, "INODE_PRESSURE"},
		{host.ConntrackPercent, positiveInt(cfg.ConntrackWarningPercent, 80), 100, "CONNTRACK_PRESSURE"},
	}
	for _, metric := range thresholds {
		if metric.value == nil || *metric.value < float64(min(metric.warn, metric.high)) {
			continue
		}
		a.warn(metric.code)
		if *metric.value >= float64(metric.high) && a.Status == healthAttention {
			a.Status, a.Reason = healthDegraded, metric.code
		}
	}
	if host.RebootRequired != nil && *host.RebootRequired {
		a.warn("REBOOT_REQUIRED")
	}
	if host.NtpSynchronized != nil && !*host.NtpSynchronized {
		a.warn("NTP_UNSYNCHRONIZED")
	}
	if host.FailedUnitCount != nil && *host.FailedUnitCount > 0 {
		a.warn("SYSTEMD_FAILED_UNITS")
	}
}
