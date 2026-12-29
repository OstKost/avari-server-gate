package sys

import (
	"context"
	"fmt"
	"strings"
)

// Systemd executes systemctl actions through an injected Runner so fakes work
// the same way as production command execution.
type Systemd struct {
	Runner Runner
	Binary string
}

// NewSystemd returns a Systemd helper. A nil runner uses ExecRunner and an
// empty binary resolves "systemctl" through PATH.
func NewSystemd(runner Runner, binary string) *Systemd {
	return &Systemd{Runner: runner, Binary: binary}
}

func (s *Systemd) runner() Runner {
	if s == nil {
		return ExecRunner{}
	}
	return DefaultRunner(s.Runner)
}

func (s *Systemd) binary() string {
	if s != nil && s.Binary != "" {
		return s.Binary
	}
	return "systemctl"
}

// Run invokes one systemctl action.
func (s *Systemd) Run(ctx context.Context, action string, args ...string) (string, error) {
	all := make([]string, 0, len(args)+1)
	all = append(all, action)
	all = append(all, args...)
	return s.runner().Run(ctx, "", s.binary(), all...)
}

// IsActive reports whether unit is active. Errors are returned with the output.
func (s *Systemd) IsActive(ctx context.Context, unit string) (bool, error) {
	out, err := s.Run(ctx, "is-active", unit)
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) == "active", nil
}

// Start starts a unit.
func (s *Systemd) Start(ctx context.Context, unit string) error {
	_, err := s.Run(ctx, "start", unit)
	return err
}

// Stop stops a unit.
func (s *Systemd) Stop(ctx context.Context, unit string) error {
	_, err := s.Run(ctx, "stop", unit)
	return err
}

// Restart restarts a unit.
func (s *Systemd) Restart(ctx context.Context, unit string) error {
	_, err := s.Run(ctx, "restart", unit)
	return err
}

// Enable enables a unit.
func (s *Systemd) Enable(ctx context.Context, unit string) error {
	_, err := s.Run(ctx, "enable", unit)
	return err
}

// DaemonReload reloads systemd unit files.
func (s *Systemd) DaemonReload(ctx context.Context) error {
	_, err := s.Run(ctx, "daemon-reload")
	return err
}

// EnsureBinary returns an error when the binary path is empty like the legacy
// mita controller did before invoking systemctl.
func (s *Systemd) EnsureBinary() error {
	if s == nil || s.Binary == "" {
		return fmt.Errorf("systemctl not found")
	}
	return nil
}
