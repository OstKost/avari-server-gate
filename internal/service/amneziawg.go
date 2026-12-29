package service

import (
	"context"
	_ "embed"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"avari-server-gate/internal/platform/sys"
)

//go:embed scripts/install_amneziawg.sh
var amneziaWGInstaller []byte

const (
	amneziaWGInstallerSHA256 = "db7acdd514688bd3b3946d9e09d21a7e8d1e1c625e77e9405177799786e1e04c"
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
	Runner         sys.Runner
}

func NewSystemAmneziaWGController() *SystemAmneziaWGController {
	return &SystemAmneziaWGController{
		ManageScriptPath: DefaultAWGManageScript,
		ServerConfigPath: DefaultAWGServerConfig,
		AwgDir:           DefaultAWGDir,
	}
}

func (c *SystemAmneziaWGController) runner() sys.Runner {
	return sys.DefaultRunner(c.Runner)
}

func (c *SystemAmneziaWGController) systemd() *sys.Systemd {
	return sys.NewSystemd(c.runner(), "")
}

func (c *SystemAmneziaWGController) runCmd(ctx context.Context, name string, args ...string) (string, error) {
	return c.runner().Run(ctx, "", name, args...)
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
	active, err := c.systemd().IsActive(ctx, "awg-quick@awg0")
	if err == nil && active {
		return true
	}
	// Fallback check generic wg / awg
	active, err = c.systemd().IsActive(ctx, "awg0")
	return err == nil && active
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
	return c.systemd().Start(ctx, "awg-quick@awg0")
}

func (c *SystemAmneziaWGController) Stop() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return c.systemd().Stop(ctx, "awg-quick@awg0")
}

func (c *SystemAmneziaWGController) Restart() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return c.systemd().Restart(ctx, "awg-quick@awg0")
}
