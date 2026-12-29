package shared

import (
	"strconv"
	"strings"

	"avari-control-plane/internal/store"
)

var (
	ValidProtocols       = map[string]bool{"mieru": true, "hy2": true, "awg": true}
	ValidRoutes          = map[string]bool{"direct": true, "cascade": true}
	ValidProfileStatuses = map[string]bool{
		"provisioning": true, "active": true, "unavailable": true,
		"rotation_pending": true, "revocation_pending": true,
		"revoked": true, "failed": true,
	}
	DefaultMaxCredentials = map[string]int{"awg": 100, "mieru": 500, "hy2": 500}
)

func MaxCredentialsFor(protocol string, cap store.NodeCapability) int {
	if cap.MaxCredentials > 0 {
		return cap.MaxCredentials
	}
	return DefaultMaxCredentials[protocol]
}

func ParseLimit(s string, def int) int {
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > 100 {
		return def
	}
	return n
}

func ValidUserStatus(s string) bool {
	return strings.TrimSpace(s) != "" && (s == "pending_approval" || s == "active" || s == "rejected" || s == "suspended")
}

func ValidOperationStatus(s string) bool {
	switch s {
	case "pending", "dispatched", "applied", "failed", "unknown":
		return true
	}
	return false
}

func ValidOperationType(s string) bool {
	switch s {
	case "create_profile", "rotate_profile", "revoke_profile", "approve_registration", "switch_cascade_exit", "gate_bootstrap":
		return true
	}
	return false
}
