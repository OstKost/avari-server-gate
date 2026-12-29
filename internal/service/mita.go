package service

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"avari-server-gate/internal/platform/sys"
)

// MitaController defines operations performed against mita and systemd
type MitaController interface {
	IsInstalled() bool
	GetVersion() (string, error)
	IsSystemdActive() bool
	GetMitaStatus() (daemonRunning bool, proxyRunning bool, err error)
	ReplaceConfig(configFilePath string) error
	Start() error
	Stop() error
	Reload() error
	Restart() error
	StartSystemd() error
	StopSystemd() error
}

// SystemMitaController implements MitaController using system exec (systemctl, mita)
type SystemMitaController struct {
	MitaPath      string
	SystemctlPath string
	Runner        sys.Runner
}

func NewSystemMitaController() *SystemMitaController {
	mitaPath, _ := exec.LookPath("mita")
	if mitaPath == "" {
		mitaPath = "/usr/bin/mita"
	}
	sysPath, _ := exec.LookPath("systemctl")
	return &SystemMitaController{
		MitaPath:      mitaPath,
		SystemctlPath: sysPath,
	}
}

func (c *SystemMitaController) runner() sys.Runner {
	return sys.DefaultRunner(c.Runner)
}

func (c *SystemMitaController) systemd() *sys.Systemd {
	return sys.NewSystemd(c.runner(), c.SystemctlPath)
}

func (c *SystemMitaController) runCmd(ctx context.Context, name string, args ...string) (string, error) {
	return c.runner().Run(ctx, "", name, args...)
}

func (c *SystemMitaController) IsInstalled() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err := exec.LookPath("mita")
	if err == nil {
		return true
	}
	// Also check fixed path
	_, err = c.runCmd(ctx, c.MitaPath, "version")
	return err == nil
}

func (c *SystemMitaController) GetVersion() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := c.runCmd(ctx, c.MitaPath, "version")
	if err != nil {
		return "", err
	}
	// Output is typically like "mita version 3.38.0" or "3.38.0"
	lines := strings.Split(out, "\n")
	if len(lines) > 0 {
		return strings.TrimSpace(lines[0]), nil
	}
	return out, nil
}

func (c *SystemMitaController) IsSystemdActive() bool {
	if c.SystemctlPath == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	active, err := c.systemd().IsActive(ctx, "mita")
	return err == nil && active
}

func (c *SystemMitaController) GetMitaStatus() (bool, bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := c.runCmd(ctx, c.MitaPath, "status")
	if err != nil {
		// If connection refused, daemon is not running
		if strings.Contains(err.Error(), "connection refused") || strings.Contains(out, "connection refused") {
			return false, false, nil
		}
		// If daemon is running but proxy is not running:
		if strings.Contains(out, "proxy is not running") || strings.Contains(err.Error(), "proxy is not running") {
			return true, false, nil
		}
		return false, false, err
	}
	if strings.Contains(out, "RUNNING") {
		return true, true, nil
	}
	return true, false, nil
}

func (c *SystemMitaController) ReplaceConfig(configFilePath string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := c.runCmd(ctx, c.MitaPath, "replace", "config", configFilePath)
	return err
}

func (c *SystemMitaController) Start() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := c.runCmd(ctx, c.MitaPath, "start")
	return err
}

func (c *SystemMitaController) Stop() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := c.runCmd(ctx, c.MitaPath, "stop")
	return err
}

func (c *SystemMitaController) Reload() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := c.runCmd(ctx, c.MitaPath, "reload")
	return err
}

func (c *SystemMitaController) StartSystemd() error {
	if c.SystemctlPath == "" {
		return fmt.Errorf("systemctl not found")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return c.systemd().Start(ctx, "mita")
}

func (c *SystemMitaController) StopSystemd() error {
	if c.SystemctlPath == "" {
		return fmt.Errorf("systemctl not found")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return c.systemd().Stop(ctx, "mita")
}

func (c *SystemMitaController) Restart() error {
	if c.SystemctlPath != "" && c.IsSystemdActive() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return c.systemd().Restart(ctx, "mita")
	}
	_ = c.Stop()
	return c.Start()
}
