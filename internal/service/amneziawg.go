package service

import (
	"bytes"
	"crypto/sha256"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

//go:embed scripts/install_amneziawg.sh
var amneziaWGInstaller []byte

const (
	amneziaWGInstallerSHA256      = "9a79203e2e21198944e7b4b6bc76120c38f956286172e2c6d787deaa73fae1bc"
	DefaultAWGDir                 = "/root/awg"
	DefaultAWGManageScript        = "/root/awg/manage_amneziawg.sh"
	DefaultAWGServerConfig        = "/etc/amnezia/amneziawg/awg0.conf"
	DefaultAWGPort                = 51820
	DefaultAWGProtocol            = "3.1"
)

type AmneziaWGStatus struct {
	Installed     bool     `json:"installed"`
	SystemdActive bool     `json:"systemd_active"`
	Interface     string   `json:"interface"`
	Port          int      `json:"port"`
	Protocol      string   `json:"protocol"`
	ClientsCount  int      `json:"clients_count"`
	Clients       []string `json:"clients"`
}

type AmneziaWGClient struct {
	Name         string `json:"name"`
	ConfigPath   string `json:"config_path,omitempty"`
	ConfigContent string `json:"config_content"`
	VpnURI       string `json:"vpn_uri,omitempty"`
}

type AmneziaWGController interface {
	IsInstalled() bool
	IsSystemdActive() bool
	GetStatus() (*AmneziaWGStatus, error)
	Install(port int, protocol string) (string, error)
	AddClient(name string) (*AmneziaWGClient, error)
	GetClient(name string) (*AmneziaWGClient, error)
	ListClients() ([]string, error)
	Start() error
	Stop() error
	Restart() error
}

type SystemAmneziaWGController struct {
	ManageScriptPath string
	ServerConfigPath string
	AwgDir           string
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
		Protocol:      DefaultAWGProtocol,
		Clients:       []string{},
	}

	if !status.Installed {
		return status, nil
	}

	// Try reading port & protocol from server config
	if data, err := os.ReadFile(c.ServerConfigPath); err == nil {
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

	// List clients
	clients, _ := c.ListClients()
	status.Clients = clients
	status.ClientsCount = len(clients)

	return status, nil
}

func (c *SystemAmneziaWGController) ListClients() ([]string, error) {
	var clients []string
	seen := make(map[string]bool)

	// Scan /root/awg/*.conf and /root/awg/clients/*.conf
	patterns := []string{
		filepath.Join(c.AwgDir, "*.conf"),
		filepath.Join(c.AwgDir, "clients", "*.conf"),
		filepath.Join("/etc/amnezia/amneziawg/clients", "*.conf"),
	}

	for _, pat := range patterns {
		matches, err := filepath.Glob(pat)
		if err == nil {
			for _, m := range matches {
				base := filepath.Base(m)
				if base == "awg0.conf" || base == "server.conf" {
					continue
				}
				name := strings.TrimSuffix(base, ".conf")
				if !seen[name] {
					seen[name] = true
					clients = append(clients, name)
				}
			}
		}
	}

	// Also check manage_amneziawg.sh if present
	if len(clients) == 0 && c.IsInstalled() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := os.Stat(c.ManageScriptPath); err == nil {
			out, err := c.runCmd(ctx, "bash", c.ManageScriptPath, "client", "list")
			if err == nil {
				lines := strings.Split(out, "\n")
				for _, line := range lines {
					t := strings.TrimSpace(line)
					if t != "" && !strings.HasPrefix(t, "---") && !strings.Contains(t, "Client") {
						fields := strings.Fields(t)
						if len(fields) > 0 {
							name := fields[0]
							if !seen[name] {
								seen[name] = true
								clients = append(clients, name)
							}
						}
					}
				}
			}
		}
	}

	return clients, nil
}

func (c *SystemAmneziaWGController) Install(port int, protocol string) (string, error) {
	if port <= 0 || port > 65535 {
		port = DefaultAWGPort
	}
	if protocol == "" {
		protocol = DefaultAWGProtocol
	}

	// 1. Verify the vendored installer before writing or executing it.
	if fmt.Sprintf("%x", sha256.Sum256(amneziaWGInstaller)) != amneziaWGInstallerSHA256 {
		return "", errors.New("vendored AmneziaWG installer SHA-256 mismatch")
	}
	tempScript := filepath.Join(os.TempDir(), "install_amneziawg.sh")
	if err := os.WriteFile(tempScript, amneziaWGInstaller, 0700); err != nil {
		return "", fmt.Errorf("write verified installer script failed: %w", err)
	}

	// 2. Execute script non-interactively with --yes
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()

	args := []string{
		tempScript,
		"--yes",
		fmt.Sprintf("--port=%d", port),
		fmt.Sprintf("--protocol=%s", protocol),
		"--route-all",
	}

	execCmd := exec.CommandContext(ctx, "bash", args...)
	combined, err := execCmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("amneziawg installer execution failed: %w\nOutput: %s", err, string(combined))
	}

	return fmt.Sprintf("AmneziaWG installed successfully on port %d with protocol %s", port, protocol), nil
}

func (c *SystemAmneziaWGController) AddClient(name string) (*AmneziaWGClient, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("client name cannot be empty")
	}
	// Sanitize name: alphanumeric, dash, underscore only
	validName := regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)
	if !validName.MatchString(name) {
		return nil, errors.New("client name must contain only alphanumeric characters, dashes, and underscores")
	}

	if !c.IsInstalled() {
		return nil, errors.New("amneziawg is not installed")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if _, err := os.Stat(c.ManageScriptPath); err == nil {
		_, err := c.runCmd(ctx, "bash", c.ManageScriptPath, "client", "add", name)
		if err != nil {
			// Some versions might use different syntax
			_, _ = c.runCmd(ctx, "bash", c.ManageScriptPath, "add", name)
		}
	}

	return c.GetClient(name)
}

func (c *SystemAmneziaWGController) GetClient(name string) (*AmneziaWGClient, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("client name cannot be empty")
	}

	// Search for client .conf
	candidatePaths := []string{
		filepath.Join(c.AwgDir, name+".conf"),
		filepath.Join(c.AwgDir, "clients", name+".conf"),
		filepath.Join("/etc/amnezia/amneziawg/clients", name+".conf"),
	}

	for _, p := range candidatePaths {
		if data, err := os.ReadFile(p); err == nil {
			content := string(data)
			vpnURI := ""
			// Check if vpn:// file or string exists
			vpnPath := strings.TrimSuffix(p, ".conf") + ".vpn"
			if vData, vErr := os.ReadFile(vpnPath); vErr == nil {
				vpnURI = strings.TrimSpace(string(vData))
			}
			return &AmneziaWGClient{
				Name:          name,
				ConfigPath:    p,
				ConfigContent: content,
				VpnURI:        vpnURI,
			}, nil
		}
	}

	return nil, fmt.Errorf("configuration file for client %q not found", name)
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
