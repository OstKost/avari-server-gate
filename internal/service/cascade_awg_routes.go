package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	awgRUMark       = 0x51
	awgRouteTimeout = 3 * time.Second
	awgRouteOK      = "ok"
	awgRouteDrift   = "drift"
	awgRouteUnknown = "unknown"
)

var (
	awgGuardRoute = regexp.MustCompile(`^unreachable default(?: proto boot)?(?: scope global)? metric 1000$`)
	awgExitRoute  = regexp.MustCompile(`^default dev ([^ ]+)(?: proto boot)? scope link metric 100( linkdown)?$`)
)

type awgRouteStatus struct {
	state     string
	checkedAt time.Time
}

// AWGRouteStatus returns the last scheduled datapath check without running
// commands or waiting for the controller's operation lock.
func (c *CascadeController) AWGRouteStatus() (state string, checkedAt time.Time) {
	if c != nil {
		if status := c.awgRouteStatus.Load(); status != nil {
			return status.state, status.checkedAt
		}
	}
	return awgRouteUnknown, time.Time{}
}

func (c *CascadeController) reconcileAWGRoutesLocked(ctx context.Context) error {
	status := awgRouteUnknown
	defer func() {
		c.awgRouteStatus.Store(&awgRouteStatus{state: status, checkedAt: c.currentTime()})
	}()
	actuator, ok := c.actuator.(interface {
		reconcileAWGRoutes(context.Context, string) (string, error)
	})
	if !ok {
		return nil
	}
	state, err := c.store.Load()
	if err != nil {
		return err
	}
	cascade, ok := findCascade(state, CascadeProtocolAmneziaWG)
	if !ok {
		return nil
	}
	var target string
	switch cascade.Phase {
	case CascadePhaseActive:
		target = cascade.ActiveExit
		if target == "" {
			return ErrCascadeNotConfirmed
		}
	case CascadePhaseUnavailable:
	default:
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, awgRouteTimeout)
	defer cancel()
	status, err = actuator.reconcileAWGRoutes(ctx, target)
	return err
}

type awgRoutes struct {
	peerRule bool
	ruRule   bool
	guard    bool
	iface    string
	linkDown bool
	conflict string
}

func (r awgRoutes) drift(iface string) string {
	switch {
	case r.conflict != "":
		return r.conflict
	case !r.guard:
		return "missing unreachable default"
	case !r.peerRule:
		return "missing peer policy rule"
	case !r.ruRule:
		return "missing RU mark rule"
	case r.iface != iface && r.iface == "":
		return "missing working default"
	case r.iface != iface:
		return "unexpected working default"
	case r.linkDown:
		return "upstream interface is down"
	default:
		return ""
	}
}

func (a *SystemCascadeActuator) readAWGRule(ctx context.Context, pref int, expected ...string) (present, conflict bool, err error) {
	priority := strconv.Itoa(pref)
	out, err := a.run(ctx, "", a.ipPath(), "-4", "-N", "rule", "show", "pref", priority)
	if err != nil {
		return false, false, fmt.Errorf("%w: AWG policy rule read failed", ErrCascadeSystemConfig)
	}
	line := strings.TrimSpace(out)
	if line == "" {
		return false, false, nil
	}
	if !strings.Contains(line, "\n") {
		line = strings.Join(strings.Fields(line), " ")
		for _, rule := range expected {
			if line == priority+": "+rule {
				return true, false, nil
			}
		}
	}
	return false, true, nil
}

func (a *SystemCascadeActuator) readAWGRoutes(ctx context.Context, binding *CascadeAWGBinding) (awgRoutes, error) {
	var routes awgRoutes
	table := strconv.Itoa(binding.Table)
	peer := binding.PeerCIDR
	present, conflict, err := a.readAWGRule(ctx, binding.Table,
		"from "+peer+" lookup "+table, "from "+strings.TrimSuffix(peer, "/32")+" lookup "+table)
	if err != nil {
		return routes, err
	}
	routes.peerRule = present
	if conflict {
		routes.conflict = "conflicting peer policy rule"
	}
	routes.ruRule = binding.RUMark == nil
	if binding.RUMark != nil {
		mark := fmt.Sprintf("0x%x", *binding.RUMark)
		present, conflict, err = a.readAWGRule(ctx, binding.Table-1,
			"from all fwmark "+mark+" lookup 254", "from all fwmark "+mark+"/0xffffffff lookup 254")
		if err != nil {
			return routes, err
		}
		routes.ruRule = present
		if conflict {
			routes.conflict = "conflicting RU mark rule"
		}
	}
	out, err := a.run(ctx, "", a.ipPath(), "-4", "route", "show", "table", table)
	if err != nil {
		// An entirely absent IPv4 table can be reported as ENOENT by the kernel.
		var exitErr *exec.ExitError
		if out == "" && errors.As(err, &exitErr) && strings.Contains(err.Error(), "ipv4: FIB table does not exist") {
			return routes, nil
		}
		return routes, fmt.Errorf("%w: AWG route table read failed", ErrCascadeSystemConfig)
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.Join(strings.Fields(line), " ")
		switch {
		case line == "":
		case awgGuardRoute.MatchString(line) && !routes.guard:
			routes.guard = true
		default:
			match := awgExitRoute.FindStringSubmatch(line)
			if match == nil || routes.iface != "" || awgExitForInterface(binding, match[1]) == "" {
				routes.conflict = "unexpected or ambiguous route in AWG table"
				continue
			}
			routes.iface = match[1]
			routes.linkDown = match[2] != ""
		}
	}
	return routes, nil
}

func awgExitForInterface(binding *CascadeAWGBinding, iface string) string {
	for exit, configured := range binding.ExitInterfaces {
		if configured == iface {
			return exit
		}
	}
	return ""
}

func (a *SystemCascadeActuator) repairAWGRoutes(ctx context.Context, binding *CascadeAWGBinding, routes awgRoutes, iface string) error {
	if routes.conflict != "" {
		return fmt.Errorf("%w: %s", ErrCascadeSystemConfig, routes.conflict)
	}
	table := strconv.Itoa(binding.Table)
	run := func(step string, args ...string) error {
		if _, err := a.run(ctx, "", a.ipPath(), append([]string{"-4"}, args...)...); err != nil {
			return fmt.Errorf("%w: %s", ErrCascadeActuationFailed, step)
		}
		return nil
	}
	// This protects lookups that reach the AWG table. WAN isolation when the
	// policy rule is absent depends on the independent datapath kill switch.
	if !routes.guard {
		if err := run("add AWG guard", "route", "add", "unreachable", "default", "table", table, "metric", "1000"); err != nil {
			return err
		}
	}
	if routes.iface != "" && routes.iface != iface {
		if err := run("remove stale AWG default", "route", "del", "default", "dev", routes.iface, "proto", "boot", "scope", "link", "table", table, "metric", "100"); err != nil {
			return err
		}
	}
	if !routes.ruRule {
		if err := run("add RU mark rule", "rule", "add", "fwmark", fmt.Sprintf("0x%x", *binding.RUMark), "lookup", "main", "pref", strconv.Itoa(binding.Table-1)); err != nil {
			return err
		}
	}
	if !routes.peerRule {
		if err := run("add AWG policy rule", "rule", "add", "from", binding.PeerCIDR, "lookup", table, "pref", table); err != nil {
			return err
		}
	}
	if iface != "" && routes.iface != iface {
		return run("add AWG exit default", "route", "add", "default", "dev", iface, "table", table, "metric", "100")
	}
	return nil
}

func (a *SystemCascadeActuator) applyAWG(ctx context.Context, binding *CascadeAWGBinding, target string) error {
	if binding == nil {
		return ErrCascadeSystemConfig
	}
	iface := binding.ExitInterfaces[target]
	if target != "" && iface == "" {
		return ErrCascadeSystemConfig
	}
	ctx, cancel := context.WithTimeout(ctx, awgRouteTimeout)
	defer cancel()
	routes, err := a.readAWGRoutes(ctx, binding)
	if err != nil {
		return err
	}
	return a.repairAWGRoutes(ctx, binding, routes, iface)
}

func (a *SystemCascadeActuator) observeAWG(ctx context.Context, binding *CascadeAWGBinding) (string, error) {
	if binding == nil {
		return "", ErrCascadeSystemConfig
	}
	ctx, cancel := context.WithTimeout(ctx, awgRouteTimeout)
	defer cancel()
	routes, err := a.readAWGRoutes(ctx, binding)
	if err != nil {
		return "", err
	}
	if reason := routes.drift(routes.iface); reason != "" {
		return "", fmt.Errorf("%w: %s", ErrCascadeSystemConfig, reason)
	}
	return awgExitForInterface(binding, routes.iface), nil
}

func (a *SystemCascadeActuator) reconcileAWGRoutes(ctx context.Context, target string) (string, error) {
	cfg, err := a.loadConfiguration()
	if err != nil {
		return awgRouteUnknown, err
	}
	binding := cfg.AWG
	if binding == nil {
		return awgRouteUnknown, ErrCascadeSystemConfig
	}
	iface := binding.ExitInterfaces[target]
	if target != "" && iface == "" {
		return awgRouteUnknown, ErrCascadeSystemConfig
	}
	routes, err := a.readAWGRoutes(ctx, binding)
	if err != nil {
		return awgRouteUnknown, err
	}
	reason := routes.drift(iface)
	if reason == "" {
		return awgRouteOK, nil
	}
	if routes.conflict != "" {
		slog.Warn("AWG route drift", "reason", reason, "result", "conflict")
		return awgRouteDrift, fmt.Errorf("%w: %s", ErrCascadeSystemConfig, reason)
	}
	repairErr := a.repairAWGRoutes(ctx, binding, routes, iface)
	verified, verifyErr := a.readAWGRoutes(ctx, binding)
	if verifyErr != nil {
		slog.Warn("AWG route repair", "reason", reason, "result", "verification_failed", "error", errors.Join(repairErr, verifyErr))
		return awgRouteUnknown, errors.Join(repairErr, verifyErr)
	}
	if remaining := verified.drift(iface); remaining != "" {
		err := errors.Join(repairErr, fmt.Errorf("%w: %s", ErrCascadeNotConfirmed, remaining))
		slog.Warn("AWG route repair", "reason", reason, "result", "drift", "error", err)
		return awgRouteDrift, err
	}
	slog.Info("AWG route repair", "reason", reason, "result", "confirmed")
	return awgRouteOK, nil
}
