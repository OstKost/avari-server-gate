package store

import "time"

type HealthMatrixSample struct {
	NodeID        string
	Source        string
	CheckedAt     time.Time
	Status        string
	LegacyHealth  string
	Reason        string
	ChecksJSON    string
	ResourcesJSON *string
	CPU           *float64
	Memory        *float64
	Disk          *float64
}

type HealthMatrixHour struct {
	Hour      time.Time `json:"hour"`
	Healthy   int       `json:"healthy"`
	Attention int       `json:"attention"`
	Degraded  int       `json:"degraded"`
	Unhealthy int       `json:"unhealthy"`
	Unknown   int       `json:"unknown"`
	CPUMax    *float64  `json:"cpu_max_percent,omitempty"`
	MemoryMax *float64  `json:"memory_max_percent,omitempty"`
	DiskMax   *float64  `json:"disk_max_percent,omitempty"`
}

type HealthMatrixAvailability struct {
	NodeID    string
	Available int
	Measured  int
	Unknown   int
}

type HealthMatrixIncident struct {
	OpenedAt   time.Time  `json:"opened_at"`
	LastSeenAt time.Time  `json:"last_seen_at"`
	ResolvedAt *time.Time `json:"resolved_at"`
	Status     string     `json:"status"`
	Reason     string     `json:"reason"`
}

type HealthMatrixComparison struct {
	NodeID       string    `json:"node_id"`
	LegacyHealth string    `json:"legacy_health"`
	MatrixHealth string    `json:"matrix_health"`
	Reason       string    `json:"reason"`
	Samples      int       `json:"samples"`
	FirstSample  time.Time `json:"first_sample_at"`
	LastSample   time.Time `json:"last_sample_at"`
}
