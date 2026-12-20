package service

import (
	"fmt"
	"net"
	"regexp"
	"slices"
	"strings"
)

const (
	maxCascadeSplitRules = 256
	maxCascadeSeconds    = 86400
	maxCascadeThreshold  = 1000
)

// CascadeHealthPolicy mirrors the versioned health rules adopted in ADR-036.
// Values are explicit and validated; the defaults are the starting values for
// PoC-001/004/005 and remain tunable through a new policy version.
type CascadeHealthPolicy struct {
	IntervalSeconds  int `json:"interval_seconds"`
	TimeoutSeconds   int `json:"timeout_seconds"`
	FailureThreshold int `json:"failure_threshold"`
	SuccessThreshold int `json:"success_threshold"`
	CooldownSeconds  int `json:"cooldown_seconds"`
}

func DefaultCascadeHealthPolicy() CascadeHealthPolicy {
	return CascadeHealthPolicy{
		IntervalSeconds:  5,
		TimeoutSeconds:   2,
		FailureThreshold: 3,
		SuccessThreshold: 2,
		CooldownSeconds:  30,
	}
}

func normalizeCascadeHealthPolicy(policy CascadeHealthPolicy) (CascadeHealthPolicy, error) {
	if policy == (CascadeHealthPolicy{}) {
		return DefaultCascadeHealthPolicy(), nil
	}
	if policy.IntervalSeconds < 1 || policy.IntervalSeconds > maxCascadeSeconds ||
		policy.TimeoutSeconds < 1 || policy.TimeoutSeconds > maxCascadeSeconds ||
		policy.TimeoutSeconds > policy.IntervalSeconds ||
		policy.FailureThreshold < 1 || policy.FailureThreshold > maxCascadeThreshold ||
		policy.SuccessThreshold < 1 || policy.SuccessThreshold > maxCascadeThreshold ||
		policy.CooldownSeconds < 0 || policy.CooldownSeconds > maxCascadeSeconds {
		return CascadeHealthPolicy{}, fmt.Errorf("%w: invalid health policy", ErrCascadeInvalid)
	}
	return policy, nil
}

type CascadeSplitAction string

const (
	CascadeSplitActionDirect  CascadeSplitAction = "direct"
	CascadeSplitActionCascade CascadeSplitAction = "cascade"
)

func (a CascadeSplitAction) Valid() bool {
	return a == CascadeSplitActionDirect || a == CascadeSplitActionCascade
}

type CascadeSplitRule struct {
	ID           string             `json:"id"`
	DomainSuffix string             `json:"domain_suffix,omitempty"`
	CIDR         string             `json:"cidr,omitempty"`
	Port         int                `json:"port,omitempty"`
	Transport    string             `json:"transport,omitempty"`
	Action       CascadeSplitAction `json:"action"`
}

type CascadeSplitPolicy struct {
	Version       uint64             `json:"version"`
	DefaultAction CascadeSplitAction `json:"default_action"`
	Rules         []CascadeSplitRule `json:"rules"`
}

var cascadeSplitRuleIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func DefaultCascadeSplitPolicy() CascadeSplitPolicy {
	return CascadeSplitPolicy{
		Version:       1,
		DefaultAction: CascadeSplitActionCascade,
		Rules:         []CascadeSplitRule{},
	}
}

func normalizeCascadeDomainSuffix(value string) (string, error) {
	if value == "" || strings.TrimSpace(value) != value || strings.ContainsAny(value, " \t\r\n/@?#\\") {
		return "", fmt.Errorf("%w: invalid domain suffix", ErrCascadeInvalid)
	}
	value = strings.ToLower(value)
	if strings.HasPrefix(value, ".") || strings.HasSuffix(value, ".") || len(value) > 253 {
		return "", fmt.Errorf("%w: invalid domain suffix", ErrCascadeInvalid)
	}
	for _, label := range strings.Split(value, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", fmt.Errorf("%w: invalid domain suffix", ErrCascadeInvalid)
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				return "", fmt.Errorf("%w: invalid domain suffix", ErrCascadeInvalid)
			}
		}
	}
	return value, nil
}

func normalizeCascadeSplitPolicy(policy CascadeSplitPolicy) (CascadeSplitPolicy, error) {
	if policy.Version == 0 && policy.DefaultAction == "" && len(policy.Rules) == 0 {
		return DefaultCascadeSplitPolicy(), nil
	}
	if policy.Version == 0 {
		return CascadeSplitPolicy{}, fmt.Errorf("%w: split policy version is required", ErrCascadeInvalid)
	}
	if !policy.DefaultAction.Valid() || policy.DefaultAction != CascadeSplitActionCascade {
		return CascadeSplitPolicy{}, fmt.Errorf("%w: split policy default must be cascade", ErrCascadeInvalid)
	}
	if len(policy.Rules) > maxCascadeSplitRules {
		return CascadeSplitPolicy{}, fmt.Errorf("%w: too many split rules", ErrCascadeInvalid)
	}
	rules := make([]CascadeSplitRule, len(policy.Rules))
	copy(rules, policy.Rules)
	ids := make(map[string]bool, len(rules))
	for i := range rules {
		rule := &rules[i]
		if !cascadeSplitRuleIDPattern.MatchString(rule.ID) || ids[rule.ID] {
			return CascadeSplitPolicy{}, fmt.Errorf("%w: invalid or duplicate split rule id", ErrCascadeInvalid)
		}
		ids[rule.ID] = true
		if (rule.DomainSuffix == "") == (rule.CIDR == "") {
			return CascadeSplitPolicy{}, fmt.Errorf("%w: split rule must have exactly one destination matcher", ErrCascadeInvalid)
		}
		if rule.DomainSuffix != "" {
			normalized, err := normalizeCascadeDomainSuffix(rule.DomainSuffix)
			if err != nil {
				return CascadeSplitPolicy{}, err
			}
			rule.DomainSuffix = normalized
		}
		if rule.CIDR != "" {
			if strings.TrimSpace(rule.CIDR) != rule.CIDR {
				return CascadeSplitPolicy{}, fmt.Errorf("%w: invalid split rule CIDR", ErrCascadeInvalid)
			}
			_, network, err := net.ParseCIDR(rule.CIDR)
			if err != nil {
				return CascadeSplitPolicy{}, fmt.Errorf("%w: invalid split rule CIDR", ErrCascadeInvalid)
			}
			rule.CIDR = network.String()
		}
		if rule.Port < 0 || rule.Port > 65535 {
			return CascadeSplitPolicy{}, fmt.Errorf("%w: invalid split rule port", ErrCascadeInvalid)
		}
		rule.Transport = strings.ToLower(rule.Transport)
		if rule.Transport != "" && rule.Transport != "tcp" && rule.Transport != "udp" {
			return CascadeSplitPolicy{}, fmt.Errorf("%w: invalid split rule transport", ErrCascadeInvalid)
		}
		if !rule.Action.Valid() {
			return CascadeSplitPolicy{}, fmt.Errorf("%w: invalid split rule action", ErrCascadeInvalid)
		}
	}
	return CascadeSplitPolicy{Version: policy.Version, DefaultAction: policy.DefaultAction, Rules: rules}, nil
}

type CascadeDestination struct {
	Domain    string `json:"domain,omitempty"`
	IP        string `json:"ip,omitempty"`
	Port      int    `json:"port,omitempty"`
	Transport string `json:"transport,omitempty"`
}

func normalizeCascadeDestination(dest CascadeDestination) (CascadeDestination, error) {
	dest.Domain = strings.ToLower(strings.TrimSuffix(dest.Domain, "."))
	if dest.Transport != "" {
		dest.Transport = strings.ToLower(dest.Transport)
		if dest.Transport != "tcp" && dest.Transport != "udp" {
			return CascadeDestination{}, fmt.Errorf("%w: invalid destination transport", ErrCascadeInvalid)
		}
	}
	if dest.Port < 0 || dest.Port > 65535 {
		return CascadeDestination{}, fmt.Errorf("%w: invalid destination port", ErrCascadeInvalid)
	}
	if dest.IP != "" {
		ip := net.ParseIP(dest.IP)
		if ip == nil {
			return CascadeDestination{}, fmt.Errorf("%w: invalid destination IP", ErrCascadeInvalid)
		}
		dest.IP = ip.String()
	}
	return dest, nil
}

func cascadeRuleMatches(rule CascadeSplitRule, dest CascadeDestination) bool {
	if rule.Port != 0 && dest.Port != rule.Port {
		return false
	}
	if rule.Transport != "" && dest.Transport != rule.Transport {
		return false
	}
	if rule.DomainSuffix != "" {
		if dest.Domain == "" {
			return false
		}
		return dest.Domain == rule.DomainSuffix || strings.HasSuffix(dest.Domain, "."+rule.DomainSuffix)
	}
	if dest.IP == "" {
		return false
	}
	ip := net.ParseIP(dest.IP)
	_, network, err := net.ParseCIDR(rule.CIDR)
	return err == nil && ip != nil && network.Contains(ip)
}

// EvaluateCascadeSplit applies the ordered split policy. Invalid policies or
// destinations fail closed with an error; only an explicitly matched rule may
// produce Direct, otherwise the mandatory safe default is Cascade.
func EvaluateCascadeSplit(policy CascadeSplitPolicy, dest CascadeDestination) (CascadeSplitAction, error) {
	normalizedPolicy, err := normalizeCascadeSplitPolicy(policy)
	if err != nil {
		return "", err
	}
	normalizedDest, err := normalizeCascadeDestination(dest)
	if err != nil {
		return "", err
	}
	for _, rule := range normalizedPolicy.Rules {
		if cascadeRuleMatches(rule, normalizedDest) {
			return rule.Action, nil
		}
	}
	return normalizedPolicy.DefaultAction, nil
}

func cascadeSplitRulesEqual(a, b []CascadeSplitRule) bool {
	return slices.Equal(a, b)
}
