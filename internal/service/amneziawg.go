package service

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed scripts/install_amneziawg.sh
var amneziaWGInstaller []byte

const (
	amneziaWGInstallerSHA256 = "2ed8fc00ef8a8e484006e1dc2b7a3c50591498f26155e9e15a5dbfb6361e1ef8"
	DefaultAWGDir            = "/root/awg"
	DefaultAWGManageScript   = "/root/awg/manage_amneziawg.sh"
	DefaultAWGServerConfig   = "/etc/amnezia/amneziawg/awg0.conf"
	DefaultAWGPort           = 51820
	DefaultAWGProtocol       = "3.1"
	DefaultAWGInstallState   = "/var/lib/avari-server-gate/awg-install-state.json"
)

const (
	AWGInstallPhaseIdle                 = "idle"
	AWGInstallPhaseInstalling           = "installing"
	AWGInstallPhasePausedRebootRequired = "paused_reboot_required"
	AWGInstallPhaseVerifying            = "verifying"
	AWGInstallPhaseInstalled            = "installed"
	AWGInstallPhaseFailed               = "failed"
)

type AmneziaWGInstallResult struct {
	Success         bool   `json:"success"`
	Message         string `json:"message"`
	Phase           string `json:"phase"`
	RebootRequired  bool   `json:"reboot_required"`
	ResumeAvailable bool   `json:"resume_available"`
	NextAction      string `json:"next_action,omitempty"`
}

type AmneziaWGStatus struct {
	Installed       bool     `json:"installed"`
	SystemdActive   bool     `json:"systemd_active"`
	Interface       string   `json:"interface"`
	Port            int      `json:"port"`
	Protocol        string   `json:"protocol"`
	PeersObserved   bool     `json:"peers_observed"`
	ClientsCount    int      `json:"clients_count"`
	Clients         []string `json:"clients"`
	InstallPhase    string   `json:"install_phase"`
	InstallMessage  string   `json:"install_message,omitempty"`
	RebootRequired  bool     `json:"reboot_required"`
	ResumeAvailable bool     `json:"resume_available"`
	NextAction      string   `json:"next_action,omitempty"`
}

type AmneziaWGClient struct {
	Name          string `json:"name"`
	ConfigPath    string `json:"config_path,omitempty"`
	ConfigContent string `json:"config_content"`
	VpnURI        string `json:"vpn_uri,omitempty"`
}

type AmneziaWGController interface {
	IsInstalled() bool
	IsSystemdActive() bool
	GetStatus() (*AmneziaWGStatus, error)
	Install(port int, protocol string) (*AmneziaWGInstallResult, error)
	AddClient(name string) (*AmneziaWGClient, error)
	GetClient(name string) (*AmneziaWGClient, error)
	DeleteClient(name string) error
	ListClients() ([]string, error)
	Start() error
	Stop() error
	Restart() error
}

type SystemAmneziaWGController struct {
	clientsMu sync.Mutex

	ManageScriptPath string
	ServerConfigPath string
	AwgDir           string

	InstallStatePath string
	InstallTimeout   time.Duration

	installGuard   sync.Mutex
	installStateMu sync.Mutex
	installRunner  func(ctx context.Context, port int, protocol string) error
	verifyInstall  func(ctx context.Context, port int, protocol string) error
}

func NewSystemAmneziaWGController() *SystemAmneziaWGController {
	return &SystemAmneziaWGController{
		ManageScriptPath: DefaultAWGManageScript,
		ServerConfigPath: DefaultAWGServerConfig,
		AwgDir:           DefaultAWGDir,
	}
}

func (c *SystemAmneziaWGController) runCmd(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	outStr := strings.TrimSpace(stdout.String())
	if err != nil {
		errStr := strings.TrimSpace(stderr.String())
		if errStr != "" {
			return outStr, fmt.Errorf("%w: %s", err, errStr)
		}
		return outStr, err
	}
	return outStr, nil
}

func (c *SystemAmneziaWGController) IsInstalled() bool {
	if _, err := os.Stat(c.ManageScriptPath); err == nil {
		return true
	}
	if _, err := os.Stat(c.ServerConfigPath); err == nil {
		return true
	}
	_, err := exec.LookPath("awg")
	return err == nil
}

func (c *SystemAmneziaWGController) IsSystemdActive() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := c.runCmd(ctx, "systemctl", "is-active", "awg-quick@awg0")
	if err == nil && strings.TrimSpace(out) == "active" {
		return true
	}
	// Fallback check generic wg / awg
	out, err = c.runCmd(ctx, "systemctl", "is-active", "awg0")
	return err == nil && strings.TrimSpace(out) == "active"
}

func (c *SystemAmneziaWGController) GetStatus() (*AmneziaWGStatus, error) {
	status := &AmneziaWGStatus{
		Installed:     c.IsInstalled(),
		SystemdActive: c.IsSystemdActive(),
		Interface:     "awg0",
		Port:          DefaultAWGPort,
		Protocol:      c.configuredProtocol(),
		Clients:       []string{},
	}
	c.applyInstallState(status)

	if !status.Installed {
		return status, nil
	}

	// Try reading port & protocol from server config
	if data, err := readAWGProfileFile(filepath.Dir(c.ServerConfigPath), filepath.Base(c.ServerConfigPath)); err == nil {
		lines := strings.Split(string(data), "\n")
		for _, l := range lines {
			trimmed := strings.TrimSpace(l)
			if strings.HasPrefix(trimmed, "ListenPort") {
				parts := strings.Split(trimmed, "=")
				if len(parts) >= 2 {
					if p, err := strconv.Atoi(strings.TrimSpace(parts[1])); err == nil {
						status.Port = p
					}
				}
			}
		}
	}

	if clients, err := c.ListClients(); err == nil {
		status.PeersObserved = true
		status.Clients = clients
		status.ClientsCount = len(clients)
	}

	return status, nil
}

func (c *SystemAmneziaWGController) Start() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := c.runCmd(ctx, "systemctl", "start", "awg-quick@awg0")
	return err
}

func (c *SystemAmneziaWGController) Stop() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := c.runCmd(ctx, "systemctl", "stop", "awg-quick@awg0")
	return err
}

func (c *SystemAmneziaWGController) Restart() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := c.runCmd(ctx, "systemctl", "restart", "awg-quick@awg0")
	return err
}
