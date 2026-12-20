package service

import (
	"context"
	"errors"
	"fmt"
	"net"
	"syscall"
	"time"
)

var ErrCascadeProbeFailed = errors.New("cascade egress probe failed")

// SystemCascadeProbe checks the real egress path through one configured Exit.
// On Linux it marks probe sockets with SO_MARK so existing policy routing sends
// them through that Exit's dedicated table; a probe succeeds only when at least
// one configured TCP target accepts the connection.
type SystemCascadeProbe struct {
	ConfigPath string
	Targets    []string
	Timeout    time.Duration
	dial       func(ctx context.Context, address string, mark int, timeout time.Duration) error
}

func NewSystemCascadeProbe() *SystemCascadeProbe {
	return &SystemCascadeProbe{
		ConfigPath: DefaultCascadeActuatorConfigPath,
		Timeout:    2 * time.Second,
	}
}

func (p *SystemCascadeProbe) configPath() string {
	if p != nil && p.ConfigPath != "" {
		return p.ConfigPath
	}
	return DefaultCascadeActuatorConfigPath
}

func (p *SystemCascadeProbe) timeout() time.Duration {
	if p != nil && p.Timeout > 0 {
		return p.Timeout
	}
	return 2 * time.Second
}

func systemCascadeExitMark(cfg *SystemCascadeConfig, protocol CascadeProtocol, exitID string) (int, error) {
	var table int
	var ok bool
	switch protocol {
	case CascadeProtocolMieru:
		if cfg.Mieru == nil {
			return 0, ErrCascadeSystemConfig
		}
		table, ok = cfg.Mieru.ExitTables[exitID]
	case CascadeProtocolHysteria2:
		if cfg.Hy2 == nil {
			return 0, ErrCascadeSystemConfig
		}
		table, ok = cfg.Hy2.ExitTables[exitID]
	case CascadeProtocolAmneziaWG:
		if cfg.AWG == nil {
			return 0, ErrCascadeSystemConfig
		}
		table, ok = cfg.AWG.ExitTables[exitID]
	default:
		return 0, ErrCascadeSystemConfig
	}
	if !ok || table < 1 || table > 1<<31-1 {
		return 0, ErrCascadeSystemConfig
	}
	return table, nil
}

func defaultProbeDial(ctx context.Context, address string, mark int, timeout time.Duration) error {
	dialer := net.Dialer{Timeout: timeout}
	dialer.Control = func(network, addr string, raw syscall.RawConn) error {
		var markErr error
		if err := raw.Control(func(fd uintptr) {
			markErr = setCascadeSocketMark(int(fd), mark)
		}); err != nil {
			return err
		}
		return markErr
	}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return err
	}
	return conn.Close()
}

func (p *SystemCascadeProbe) ProbeCascadeExit(ctx context.Context, protocol CascadeProtocol, exit CascadeExit) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if p == nil {
		return ErrCascadeProbeUnavailable
	}
	cfg, err := loadSystemCascadeConfig(p.configPath())
	if err != nil {
		return err
	}
	mark, err := systemCascadeExitMark(cfg, protocol, exit.ID)
	if err != nil {
		return err
	}
	targets := p.Targets
	if len(targets) == 0 {
		targets = cfg.ProbeTargets
	}
	if len(targets) == 0 {
		targets = DefaultCascadeProbeTargets
	}
	dial := p.dial
	if dial == nil {
		dial = defaultProbeDial
	}
	var lastErr error
	for _, target := range targets {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		err := dial(ctx, target, mark, p.timeout())
		if err == nil {
			return nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("no probe targets configured")
	}
	return fmt.Errorf("%w: %v", ErrCascadeProbeFailed, lastErr)
}
