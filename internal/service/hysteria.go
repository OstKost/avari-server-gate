package service

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultHysteriaBinaryPath  = "/usr/local/bin/hysteria"
	DefaultHysteriaConfigPath  = "/etc/hysteria/config.yaml"
	DefaultHysteriaServicePath = "/etc/systemd/system/hysteria-server.service"
	DefaultHysteriaCertPath   = "/etc/hysteria/server.crt"
	DefaultHysteriaKeyPath    = "/etc/hysteria/server.key"
	OfficialHysteriaBinaryURL  = "https://github.com/apernet/hysteria/releases/latest/download/hysteria-linux-amd64"
	OfficialHysteriaScriptURL  = "https://get.hy2.sh/"
)

var (
	ErrHysteriaNotInstalled = errors.New("hysteria is not installed")
	ErrHysteriaAlreadySetup = errors.New("hysteria is already installed")
)

type HysteriaStatus struct {
	Installed       bool   `json:"installed"`
	Version         string `json:"version,omitempty"`
	SystemdActive   bool   `json:"systemd_active"`
	Port            int    `json:"port"`
	HasCert         bool   `json:"has_cert"`
	MasqueradeURL   string `json:"masquerade_url,omitempty"`
	Configured      bool   `json:"configured"`
}

type HysteriaConfig struct {
	Port          int    `json:"port"`
	Password      string `json:"password"`
	MasqueradeURL string `json:"masquerade_url"`
	CertPath      string `json:"cert_path"`
	KeyPath       string `json:"key_path"`
}

type HysteriaClientExport struct {
	URI        string `json:"uri"`
	ConfigYAML string `json:"config_yaml"`
	ServerIP   string `json:"server_ip"`
	Port       int    `json:"port"`
	SNI        string `json:"sni"`
	Password   string `json:"password"`
}

type HysteriaController interface {
	IsInstalled() bool
	GetVersion() (string, error)
	IsSystemdActive() bool
	GetStatus() (*HysteriaStatus, error)
	GetConfig() (*HysteriaConfig, error)
	SaveConfig(cfg *HysteriaConfig) error
	Start() error
	Stop() error
	Restart() error
	Install(binaryOrPath string) (string, error)
	ExportClient(serverIP string) (*HysteriaClientExport, error)
}

type SystemHysteriaController struct {
	BinaryPath  string
	ConfigPath  string
	ServicePath string
}

func NewSystemHysteriaController() *SystemHysteriaController {
	bin, _ := exec.LookPath("hysteria")
	if bin == "" {
		bin = DefaultHysteriaBinaryPath
	}
	return &SystemHysteriaController{
		BinaryPath:  bin,
		ConfigPath:  DefaultHysteriaConfigPath,
		ServicePath: DefaultHysteriaServicePath,
	}
}

func (c *SystemHysteriaController) runCmd(ctx context.Context, name string, args ...string) (string, error) {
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

func (c *SystemHysteriaController) IsInstalled() bool {
	if _, err := os.Stat(c.BinaryPath); err == nil {
		return true
	}
	_, err := exec.LookPath("hysteria")
	return err == nil
}

func (c *SystemHysteriaController) GetVersion() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := c.runCmd(ctx, c.BinaryPath, "version")
	if err != nil {
		return "", err
	}
	lines := strings.Split(out, "\n")
	for _, l := range lines {
		if strings.Contains(l, "Version:") || strings.Contains(l, "version") {
			return strings.TrimSpace(l), nil
		}
	}
	if len(lines) > 0 {
		return strings.TrimSpace(lines[0]), nil
	}
	return out, nil
}

func (c *SystemHysteriaController) IsSystemdActive() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for _, svc := range []string{"hysteria-server", "hysteria", "hysteria2"} {
		out, err := c.runCmd(ctx, "systemctl", "is-active", svc)
		if err == nil && strings.TrimSpace(out) == "active" {
			return true
		}
	}
	return false
}

func (c *SystemHysteriaController) GetStatus() (*HysteriaStatus, error) {
	status := &HysteriaStatus{
		Installed:     c.IsInstalled(),
		SystemdActive: c.IsSystemdActive(),
		Port:          8443,
	}
	if status.Installed {
		ver, err := c.GetVersion()
		if err == nil {
			status.Version = ver
		}
	}

	cfg, err := c.GetConfig()
	if err == nil && cfg != nil {
		status.Configured = true
		status.Port = cfg.Port
		status.MasqueradeURL = cfg.MasqueradeURL
		if _, err := os.Stat(cfg.CertPath); err == nil {
			status.HasCert = true
		}
	}
	return status, nil
}

func (c *SystemHysteriaController) GetConfig() (*HysteriaConfig, error) {
	data, err := os.ReadFile(c.ConfigPath)
	if err != nil {
		return nil, err
	}
	cfg := &HysteriaConfig{
		Port:          8443,
		MasqueradeURL: "https://bing.com",
		CertPath:      DefaultHysteriaCertPath,
		KeyPath:       DefaultHysteriaKeyPath,
	}

	// Simple YAML parsing
	lines := strings.Split(string(data), "\n")
	inAuth := false
	inTLS := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "listen:") {
			val := strings.TrimSpace(strings.TrimPrefix(trimmed, "listen:"))
			val = strings.Trim(val, `"'`)
			val = strings.TrimPrefix(val, ":")
			if p, err := strconv.Atoi(val); err == nil {
				cfg.Port = p
			}
		} else if trimmed == "auth:" {
			inAuth = true
			inTLS = false
		} else if trimmed == "tls:" {
			inTLS = true
			inAuth = false
		} else if strings.HasPrefix(trimmed, "cert:") && inTLS {
			cfg.CertPath = strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "cert:")), `"'`)
		} else if strings.HasPrefix(trimmed, "key:") && inTLS {
			cfg.KeyPath = strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "key:")), `"'`)
		} else if strings.HasPrefix(trimmed, "password:") && inAuth {
			cfg.Password = strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "password:")), `"'`)
		} else if strings.HasPrefix(trimmed, "url:") {
			cfg.MasqueradeURL = strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "url:")), `"'`)
		}
	}
	return cfg, nil
}

func GenerateSelfSignedCert(certPath, keyPath, hostname string) error {
	if hostname == "" {
		hostname = "bing.com"
	}
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return fmt.Errorf("generate ECDSA key failed: %w", err)
	}

	serialNumberLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serialNumber, err := rand.Int(rand.Reader, serialNumberLimit)
	if err != nil {
		return fmt.Errorf("generate serial number failed: %w", err)
	}

	template := x509.Certificate{
		SerialNumber: serialNumber,
		Subject: pkix.Name{
			Organization: []string{"Hysteria Server"},
			CommonName:   hostname,
		},
		NotBefore:             time.Now().Add(-1 * time.Hour),
		NotAfter:              time.Now().Add(10 * 365 * 24 * time.Hour), // 10 years
		KeyUsage:              x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}

	if ip := net.ParseIP(hostname); ip != nil {
		template.IPAddresses = append(template.IPAddresses, ip)
	} else {
		template.DNSNames = append(template.DNSNames, hostname)
	}

	derBytes, err := x509.CreateCertificate(rand.Reader, &template, &template, &priv.PublicKey, priv)
	if err != nil {
		return fmt.Errorf("create certificate failed: %w", err)
	}

	if err := os.MkdirAll(filepath.Dir(certPath), 0755); err != nil {
		return fmt.Errorf("mkdir cert dir failed: %w", err)
	}

	certFile, err := os.OpenFile(certPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0644)
	if err != nil {
		return fmt.Errorf("create cert file failed: %w", err)
	}
	defer certFile.Close()

	if err := pem.Encode(certFile, &pem.Block{Type: "CERTIFICATE", Bytes: derBytes}); err != nil {
		return fmt.Errorf("pem encode cert failed: %w", err)
	}

	keyBytes, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		return fmt.Errorf("marshal EC key failed: %w", err)
	}

	keyFile, err := os.OpenFile(keyPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return fmt.Errorf("create key file failed: %w", err)
	}
	defer keyFile.Close()

	if err := pem.Encode(keyFile, &pem.Block{Type: "EC PRIVATE KEY", Bytes: keyBytes}); err != nil {
		return fmt.Errorf("pem encode key failed: %w", err)
	}

	return nil
}

func (c *SystemHysteriaController) SaveConfig(cfg *HysteriaConfig) error {
	if cfg.Port <= 0 || cfg.Port > 65535 {
		return fmt.Errorf("invalid port %d", cfg.Port)
	}
	if strings.TrimSpace(cfg.Password) == "" {
		return errors.New("password cannot be empty")
	}
	if cfg.CertPath == "" {
		cfg.CertPath = DefaultHysteriaCertPath
	}
	if cfg.KeyPath == "" {
		cfg.KeyPath = DefaultHysteriaKeyPath
	}
	if cfg.MasqueradeURL == "" {
		cfg.MasqueradeURL = "https://bing.com"
	}

	// Generate cert if it doesn't exist
	if _, err := os.Stat(cfg.CertPath); os.IsNotExist(err) {
		if err := GenerateSelfSignedCert(cfg.CertPath, cfg.KeyPath, "bing.com"); err != nil {
			return fmt.Errorf("auto-generate TLS cert failed: %w", err)
		}
	}

	yamlContent := fmt.Sprintf(`listen: :%d

tls:
  cert: %s
  key: %s

auth:
  type: password
  password: %q

masquerade:
  type: proxy
  proxy:
    url: %q
    rewriteHost: true
`, cfg.Port, cfg.CertPath, cfg.KeyPath, cfg.Password, cfg.MasqueradeURL)

	if err := os.MkdirAll(filepath.Dir(c.ConfigPath), 0755); err != nil {
		return fmt.Errorf("create config dir failed: %w", err)
	}
	if err := os.WriteFile(c.ConfigPath, []byte(yamlContent), 0600); err != nil {
		return fmt.Errorf("write hysteria config failed: %w", err)
	}

	return nil
}

func (c *SystemHysteriaController) Start() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := c.runCmd(ctx, "systemctl", "start", "hysteria-server")
	return err
}

func (c *SystemHysteriaController) Stop() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := c.runCmd(ctx, "systemctl", "stop", "hysteria-server")
	return err
}

func (c *SystemHysteriaController) Restart() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := c.runCmd(ctx, "systemctl", "restart", "hysteria-server")
	return err
}

func (c *SystemHysteriaController) Install(binaryOrPath string) (string, error) {
	if c.IsInstalled() {
		ver, err := c.GetVersion()
		if err == nil && ver != "" {
			return ver, nil
		}
	}

	targetBin := c.BinaryPath
	if targetBin == "" {
		targetBin = DefaultHysteriaBinaryPath
	}

	if binaryOrPath != "" && binaryOrPath != targetBin {
		// Copy local binary
		data, err := os.ReadFile(binaryOrPath)
		if err != nil {
			return "", fmt.Errorf("read binary source failed: %w", err)
		}
		if err := os.WriteFile(targetBin, data, 0755); err != nil {
			return "", fmt.Errorf("write binary failed: %w", err)
		}
	} else {
		// Download from GitHub or run get.hy2.sh
		client := &http.Client{Timeout: 60 * time.Second}
		resp, err := client.Get(OfficialHysteriaBinaryURL)
		if err == nil && resp.StatusCode == http.StatusOK {
			defer resp.Body.Close()
			out, err := os.OpenFile(targetBin, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0755)
			if err != nil {
				return "", fmt.Errorf("create hysteria binary failed: %w", err)
			}
			defer out.Close()
			if _, err := io.Copy(out, resp.Body); err != nil {
				return "", fmt.Errorf("write hysteria binary failed: %w", err)
			}
		} else {
			// Fallback: try script installer
			ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
			defer cancel()
			scriptCmd := exec.CommandContext(ctx, "bash", "-c", "curl -fsSL "+OfficialHysteriaScriptURL+" | bash")
			out, sErr := scriptCmd.CombinedOutput()
			if sErr != nil {
				return "", fmt.Errorf("hysteria install script failed: %v (%s)", sErr, string(out))
			}
		}
	}

	// Ensure systemd unit exists
	unitContent := `[Unit]
Description=Hysteria 2 Server Service
After=network.target

[Service]
Type=simple
User=root
WorkingDirectory=/etc/hysteria
ExecStart=/usr/local/bin/hysteria server -c /etc/hysteria/config.yaml
Restart=on-failure
RestartSec=5
LimitNOFILE=1048576

[Install]
WantedBy=multi-user.target
`
	if err := os.WriteFile(c.ServicePath, []byte(unitContent), 0644); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = c.runCmd(ctx, "systemctl", "daemon-reload")
		_, _ = c.runCmd(ctx, "systemctl", "enable", "hysteria-server")
	}

	return c.GetVersion()
}

func (c *SystemHysteriaController) ExportClient(serverIP string) (*HysteriaClientExport, error) {
	cfg, err := c.GetConfig()
	if err != nil {
		return nil, fmt.Errorf("load hysteria config failed: %w", err)
	}
	if serverIP == "" {
		serverIP = "127.0.0.1"
	}
	sni := "bing.com"
	uri := fmt.Sprintf("hysteria2://%s@%s:%d/?insecure=1&sni=%s#Hysteria2", cfg.Password, serverIP, cfg.Port, sni)

	clientYaml := fmt.Sprintf(`server: %s:%d
auth: %q
tls:
  sni: %s
  insecure: true
bandwidth:
  up: 50 mbps
  down: 200 mbps
fastOpen: true
`, serverIP, cfg.Port, cfg.Password, sni)

	return &HysteriaClientExport{
		URI:        uri,
		ConfigYAML: clientYaml,
		ServerIP:   serverIP,
		Port:       cfg.Port,
		SNI:        sni,
		Password:   cfg.Password,
	}, nil
}
