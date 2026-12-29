package service

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"avari-server-gate/internal/platform/sys"
)

const (
	DefaultVlessBinaryPath  = "/usr/local/bin/xray"
	DefaultVlessConfigPath  = "/etc/xray/config.json"
	DefaultVlessServicePath = "/etc/systemd/system/xray.service"
	DefaultVlessServiceName = "xray"
	DefaultVlessPort        = 443
	DefaultVlessSNI         = "dl.google.com"
	DefaultVlessFlow        = "xtls-rprx-vision"
	DefaultVlessFingerprint = "chrome"

	// PinnedVlessXrayVersion is the Xray release installed by Gate. It is
	// compatible with mbox 1.14.9 for both classic and X25519MLKEM768 targets;
	// do not float to latest.
	PinnedVlessXrayVersion = "v26.11.9"
	VlessXrayInstallURL    = "https://github.com/XTLS/Xray-install/raw/main/install-release.sh"
)

// verifiedVlessXrayVersions is the tested server compatibility matrix for
// AvariGate clients. New versions require the cross-project REALITY smoke test.
// v25.10.15 is a legacy entry verified with non-PQ targets (github.com, dl.google.com).
var verifiedVlessXrayVersions = []string{"v26.11.9", "v25.10.15"}

var vlessXrayVersionPattern = regexp.MustCompile(`(?m)\bXray\s+v?(\d+\.\d+\.\d+)\b`)

var (
	ErrVlessNotInstalled  = errors.New("vless/xray is not installed")
	ErrVlessNotConfigured = errors.New("vless is not configured")
)

// VlessStatus represents runtime status and metadata of VLESS + Reality service
type VlessStatus struct {
	BinaryPath    string `json:"binary_path,omitempty"`
	Installed     bool   `json:"installed"`
	Version       string `json:"version,omitempty"`
	SystemdActive bool   `json:"systemd_active"`
	Port          int    `json:"port"`
	SNI           string `json:"sni,omitempty"`
	Configured    bool   `json:"configured"`
	PublicKey     string `json:"public_key,omitempty"`
}

// VlessConfig represents server and protocol configuration for VLESS + Reality
type VlessConfig struct {
	EmptyClients bool   `json:"empty_clients,omitempty"`
	Port         int    `json:"port"`
	UUID         string `json:"uuid"`
	PrivateKey   string `json:"private_key"`
	PublicKey    string `json:"public_key"`
	ShortID      string `json:"short_id"`
	SNI          string `json:"sni"`
	Dest         string `json:"dest,omitempty"`
	Flow         string `json:"flow,omitempty"`
	Fingerprint  string `json:"fingerprint,omitempty"`
}

// VlessClientExport holds exported client configuration and URI
type VlessClientExport struct {
	URI         string `json:"uri"`
	ConfigJSON  string `json:"config_json,omitempty"`
	ServerHost  string `json:"server_host"`
	Port        int    `json:"port"`
	UUID        string `json:"uuid"`
	PublicKey   string `json:"public_key"`
	ShortID     string `json:"short_id"`
	SNI         string `json:"sni"`
	Flow        string `json:"flow"`
	Fingerprint string `json:"fingerprint"`
}

// VlessController defines management and key generation operations for VLESS + Reality
type VlessController interface {
	IsInstalled() bool
	GetStatus() (*VlessStatus, error)
	Install() error
	GetConfig() (*VlessConfig, error)
	SaveConfig(cfg *VlessConfig) error
	Start() error
	Stop() error
	Restart() error
	GenerateKeys() (privateKey, publicKey, shortId string, err error)
	ExportClient(username, serverHost string) (*VlessClientExport, error)
}

// SystemVlessController implements VlessController for standard Linux systemd + Xray installations
type SystemVlessController struct {
	BinaryPath          string
	ConfigPath          string
	LegacyConfigPath    string
	ServicePath         string
	ServiceName         string
	recoveryLockTimeout time.Duration
	commandRunner       func(context.Context, string, ...string) (string, error)
	Runner              sys.Runner
	FileOps             *sys.FileOps
}

func NewSystemVlessController() *SystemVlessController {
	bin, _ := exec.LookPath("xray")
	if bin == "" {
		bin = DefaultVlessBinaryPath
	}
	return &SystemVlessController{
		BinaryPath:       bin,
		ConfigPath:       DefaultVlessConfigPath,
		LegacyConfigPath: legacyVlessPath,
		ServicePath:      DefaultVlessServicePath,
		ServiceName:      DefaultVlessServiceName,
	}
}

func (c *SystemVlessController) runner() sys.Runner {
	if c.commandRunner != nil {
		fn := c.commandRunner
		return sys.RunnerFunc(func(ctx context.Context, _ string, name string, args ...string) (string, error) {
			return fn(ctx, name, args...)
		})
	}
	return sys.DefaultRunner(c.Runner)
}

func (c *SystemVlessController) systemd() *sys.Systemd {
	return sys.NewSystemd(c.runner(), "")
}

func (c *SystemVlessController) runCmd(ctx context.Context, name string, args ...string) (string, error) {
	return c.runner().Run(ctx, "", name, args...)
}

func (c *SystemVlessController) IsInstalled() bool {
	if _, err := os.Stat(c.BinaryPath); err == nil {
		return true
	}
	_, err := exec.LookPath("xray")
	return err == nil
}

func (c *SystemVlessController) GetVersion() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := c.runCmd(ctx, c.BinaryPath, "version")
	if err != nil {
		return "", err
	}
	lines := strings.Split(out, "\n")
	for _, l := range lines {
		if strings.Contains(l, "Xray") || strings.Contains(l, "version") {
			return strings.TrimSpace(l), nil
		}
	}
	if len(lines) > 0 {
		return strings.TrimSpace(lines[0]), nil
	}
	return out, nil
}

func parseVlessXrayVersion(versionOutput string) (string, error) {
	match := vlessXrayVersionPattern.FindStringSubmatch(versionOutput)
	if len(match) != 2 {
		return "", fmt.Errorf("cannot determine Xray version from %q", strings.TrimSpace(versionOutput))
	}
	return "v" + match[1], nil
}

func vlessXrayInstallCommand() string {
	return fmt.Sprintf("curl -fsSL %s | bash -s -- install --version %s", VlessXrayInstallURL, PinnedVlessXrayVersion)
}

func checkVlessXrayCompatibility(versionOutput string) error {
	version, err := parseVlessXrayVersion(versionOutput)
	if err != nil {
		return err
	}
	for _, verified := range verifiedVlessXrayVersions {
		if version == verified {
			return nil
		}
	}
	return fmt.Errorf(
		"Xray %s is not in the verified compatibility matrix (%s); install a verified version with: %s",
		version,
		strings.Join(verifiedVlessXrayVersions, ", "),
		vlessXrayInstallCommand(),
	)
}

func (c *SystemVlessController) verifyInstalledVersion() error {
	output, err := c.GetVersion()
	if err != nil {
		return fmt.Errorf("read Xray version: %w", err)
	}
	return checkVlessXrayCompatibility(output)
}

func (c *SystemVlessController) IsSystemdActive() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for _, svc := range []string{c.ServiceName, "xray", "xray-core", "vless"} {
		active, err := c.systemd().IsActive(ctx, svc)
		if err == nil && active {
			return true
		}
	}
	return false
}

func (c *SystemVlessController) GetStatus() (*VlessStatus, error) {
	status := &VlessStatus{
		BinaryPath:    c.BinaryPath,
		Installed:     c.IsInstalled(),
		SystemdActive: c.IsSystemdActive(),
		Port:          DefaultVlessPort,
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
		status.SNI = cfg.SNI
		status.PublicKey = cfg.PublicKey
	}
	return status, nil
}

// GenerateVlessKeys generates a Curve25519 keypair encoded as base64.RawURLEncoding
// and a random 8-byte hex string for shortId.
func GenerateVlessKeys() (privateKey, publicKey, shortId string, err error) {
	curve := ecdh.X25519()
	priv, err := curve.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", "", fmt.Errorf("generate X25519 private key failed: %w", err)
	}
	pub := priv.PublicKey()

	privateKey = base64.RawURLEncoding.EncodeToString(priv.Bytes())
	publicKey = base64.RawURLEncoding.EncodeToString(pub.Bytes())

	sidBytes := make([]byte, 8)
	if _, err := rand.Read(sidBytes); err != nil {
		return "", "", "", fmt.Errorf("generate shortId failed: %w", err)
	}
	shortId = hex.EncodeToString(sidBytes)

	return privateKey, publicKey, shortId, nil
}

// DerivePublicKeyFromPrivate computes the Curve25519 public key from a base64-encoded private key.
func DerivePublicKeyFromPrivate(privKeyB64 string) (string, error) {
	privBytes, err := base64.RawURLEncoding.DecodeString(privKeyB64)
	if err != nil {
		privBytes, err = base64.StdEncoding.DecodeString(privKeyB64)
		if err != nil {
			return "", fmt.Errorf("decode private key failed: %w", err)
		}
	}
	curve := ecdh.X25519()
	priv, err := curve.NewPrivateKey(privBytes)
	if err != nil {
		return "", fmt.Errorf("parse X25519 private key failed: %w", err)
	}
	pub := priv.PublicKey()
	return base64.RawURLEncoding.EncodeToString(pub.Bytes()), nil
}

// GenerateUUID generates a random RFC 4122 v4 UUID.
func GenerateUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("crypto rand UUID failed: %w", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

func (c *SystemVlessController) GenerateKeys() (privateKey, publicKey, shortId string, err error) {
	return GenerateVlessKeys()
}

// xray structures for config marshaling / unmarshaling
type xrayClientItem struct {
	ID   string `json:"id"`
	Flow string `json:"flow,omitempty"`
}

type xrayRealitySettings struct {
	Show        bool     `json:"show"`
	Dest        string   `json:"dest"`
	Xver        int      `json:"xver"`
	ServerNames []string `json:"serverNames"`
	PrivateKey  string   `json:"privateKey"`
	ShortIds    []string `json:"shortIds"`
}

type xrayStreamSettings struct {
	Network         string              `json:"network"`
	Security        string              `json:"security"`
	RealitySettings xrayRealitySettings `json:"realitySettings"`
}

type xrayInboundSettings struct {
	Clients    []xrayClientItem `json:"clients"`
	Decryption string           `json:"decryption"`
}

type xrayInbound struct {
	Port           int                 `json:"port"`
	Protocol       string              `json:"protocol"`
	Settings       xrayInboundSettings `json:"settings"`
	StreamSettings xrayStreamSettings  `json:"streamSettings"`
	Sniffing       map[string]any      `json:"sniffing,omitempty"`
}

type xrayServerConfig struct {
	Log       map[string]any `json:"log,omitempty"`
	Inbounds  []xrayInbound  `json:"inbounds"`
	Outbounds []any          `json:"outbounds,omitempty"`
	VlessMeta *VlessConfig   `json:"_vless_meta,omitempty"`
}

func (c *SystemVlessController) GetConfig() (*VlessConfig, error) {
	data, err := os.ReadFile(c.ConfigPath)
	if err != nil {
		return nil, err
	}

	// 1. Try reading as Xray server configuration
	var xrayCfg xrayServerConfig
	if err := json.Unmarshal(data, &xrayCfg); err == nil {
		if xrayCfg.VlessMeta != nil {
			return xrayCfg.VlessMeta, nil
		}
		if len(xrayCfg.Inbounds) > 0 {
			inb := xrayCfg.Inbounds[0]
			cfg := &VlessConfig{
				Port:        inb.Port,
				SNI:         DefaultVlessSNI,
				Dest:        inb.StreamSettings.RealitySettings.Dest,
				PrivateKey:  inb.StreamSettings.RealitySettings.PrivateKey,
				Flow:        DefaultVlessFlow,
				Fingerprint: DefaultVlessFingerprint,
			}
			if len(inb.Settings.Clients) > 0 {
				cfg.UUID = inb.Settings.Clients[0].ID
				if inb.Settings.Clients[0].Flow != "" {
					cfg.Flow = inb.Settings.Clients[0].Flow
				}
			}
			if len(inb.StreamSettings.RealitySettings.ShortIds) > 0 {
				cfg.ShortID = inb.StreamSettings.RealitySettings.ShortIds[0]
			}
			if len(inb.StreamSettings.RealitySettings.ServerNames) > 0 {
				cfg.SNI = inb.StreamSettings.RealitySettings.ServerNames[0]
			}
			if cfg.PrivateKey != "" {
				pub, err := DerivePublicKeyFromPrivate(cfg.PrivateKey)
				if err == nil {
					cfg.PublicKey = pub
				}
			}
			return cfg, nil
		}
	}

	// 2. Fallback: try raw VlessConfig JSON
	var directCfg VlessConfig
	if err := json.Unmarshal(data, &directCfg); err == nil && (directCfg.UUID != "" || directCfg.Port > 0) {
		if directCfg.PublicKey == "" && directCfg.PrivateKey != "" {
			if pub, err := DerivePublicKeyFromPrivate(directCfg.PrivateKey); err == nil {
				directCfg.PublicKey = pub
			}
		}
		return &directCfg, nil
	}

	return nil, errors.New("unrecognized vless configuration format")
}

// CheckStartupRecovery verifies that VLESS mutations are not blocked by an
// ambiguous migration journal. It is part of the VlessController contract via
// the optional startup recovery interface.
func (c *SystemVlessController) CheckStartupRecovery() error {
	return c.withVlessMutationLock(func() error { return nil })
}

func (c *SystemVlessController) SaveConfig(cfg *VlessConfig) error {
	return c.withVlessMutationLock(func() error { return c.saveConfig(cfg) })
}

func (c *SystemVlessController) saveConfig(cfg *VlessConfig) error {
	if _, err := os.Stat(c.ConfigPath); err == nil {
		return errors.New("refusing to overwrite existing VLESS config; use client API")
	} else if !os.IsNotExist(err) {
		return err
	}
	if cfg.Port <= 0 || cfg.Port > 65535 {
		cfg.Port = DefaultVlessPort
	}
	if cfg.EmptyClients && strings.TrimSpace(cfg.UUID) != "" {
		return errors.New("empty_clients cannot be combined with uuid")
	}
	if !cfg.EmptyClients && strings.TrimSpace(cfg.UUID) == "" {
		uuid, err := GenerateUUID()
		if err != nil {
			return fmt.Errorf("auto-generate UUID failed: %w", err)
		}
		cfg.UUID = uuid
	}
	if strings.TrimSpace(cfg.PrivateKey) == "" || strings.TrimSpace(cfg.PublicKey) == "" || strings.TrimSpace(cfg.ShortID) == "" {
		priv, pub, sid, err := GenerateVlessKeys()
		if err != nil {
			return fmt.Errorf("auto-generate keys failed: %w", err)
		}
		if cfg.PrivateKey == "" {
			cfg.PrivateKey = priv
		}
		if cfg.PublicKey == "" {
			cfg.PublicKey = pub
		}
		if cfg.ShortID == "" {
			cfg.ShortID = sid
		}
	}
	if cfg.PublicKey == "" && cfg.PrivateKey != "" {
		if pub, err := DerivePublicKeyFromPrivate(cfg.PrivateKey); err == nil {
			cfg.PublicKey = pub
		}
	}
	if strings.TrimSpace(cfg.SNI) == "" {
		cfg.SNI = DefaultVlessSNI
	}
	if strings.TrimSpace(cfg.Dest) == "" {
		cfg.Dest = cfg.SNI + ":443"
	}
	if strings.TrimSpace(cfg.Flow) == "" {
		cfg.Flow = DefaultVlessFlow
	}
	if strings.TrimSpace(cfg.Fingerprint) == "" {
		cfg.Fingerprint = DefaultVlessFingerprint
	}

	clients := []xrayClientItem{}
	if !cfg.EmptyClients {
		clients = append(clients, xrayClientItem{ID: cfg.UUID, Flow: cfg.Flow})
	}
	xrayCfg := xrayServerConfig{
		Log: map[string]any{
			"loglevel": "warning",
		},
		Inbounds: []xrayInbound{
			{
				Port:     cfg.Port,
				Protocol: "vless",
				Settings: xrayInboundSettings{
					Clients:    clients,
					Decryption: "none",
				},
				StreamSettings: xrayStreamSettings{
					Network:  "tcp",
					Security: "reality",
					RealitySettings: xrayRealitySettings{
						Show:        false,
						Dest:        cfg.Dest,
						Xver:        0,
						ServerNames: []string{cfg.SNI},
						PrivateKey:  cfg.PrivateKey,
						ShortIds:    []string{cfg.ShortID},
					},
				},
				Sniffing: map[string]any{
					"enabled":      true,
					"destOverride": []string{"http", "tls", "quic"},
				},
			},
		},
		Outbounds: []any{
			map[string]any{
				"protocol": "freedom",
				"tag":      "direct",
			},
			map[string]any{
				"protocol": "blackhole",
				"tag":      "block",
			},
		},
		VlessMeta: cfg,
	}

	data, err := json.MarshalIndent(xrayCfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal xray config failed: %w", err)
	}

	if err := os.MkdirAll(filepath.Dir(c.ConfigPath), 0755); err != nil {
		return fmt.Errorf("create config dir failed: %w", err)
	}
	candidate, err := sys.WriteTempFile(filepath.Dir(c.ConfigPath), ".vless-initial-*.json", data, 0600)
	if err != nil {
		return err
	}
	defer os.Remove(candidate)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, err := c.runner().Run(ctx, "", c.BinaryPath, "run", "-test", "-config", candidate); err != nil {
		return errors.New("Xray rejected initial configuration")
	}
	if err := os.Link(candidate, c.ConfigPath); err != nil {
		return fmt.Errorf("install initial VLESS configuration: %w", err)
	}
	return nil
}

func (c *SystemVlessController) Start() error {
	return c.withVlessMutationLock(c.startService)
}

func (c *SystemVlessController) startService() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return c.systemd().Start(ctx, c.ServiceName)
}

func (c *SystemVlessController) Stop() error {
	return c.withVlessMutationLock(c.stopService)
}

func (c *SystemVlessController) stopService() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return c.systemd().Stop(ctx, c.ServiceName)
}

func (c *SystemVlessController) Restart() error {
	return c.withVlessMutationLock(c.restartService)
}

func (c *SystemVlessController) restartService() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return c.systemd().Restart(ctx, c.ServiceName)
}

func (c *SystemVlessController) Install() error {
	return c.withVlessMutationLock(c.installService)
}

func (c *SystemVlessController) installService() error {
	if c.IsInstalled() {
		return c.verifyInstalledVersion()
	}

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", "-c", vlessXrayInstallCommand())
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("Xray installation failed (pinned %s): %w: %s", PinnedVlessXrayVersion, err, out)
	}
	if !c.IsInstalled() {
		return errors.New("Xray installer completed without installing the binary")
	}
	versionOutput, err := c.GetVersion()
	if err != nil {
		return fmt.Errorf("Xray installed but version check failed: %w", err)
	}
	installedVersion, err := parseVlessXrayVersion(versionOutput)
	if err != nil {
		return err
	}
	if installedVersion != PinnedVlessXrayVersion {
		return fmt.Errorf("Xray installer installed %s, expected pinned %s; check %s", installedVersion, PinnedVlessXrayVersion, VlessXrayInstallURL)
	}
	if err := checkVlessXrayCompatibility(versionOutput); err != nil {
		return err
	}

	unitContent := `[Unit]
Description=Xray Service
Documentation=https://github.com/xtls
After=network.target nss-lookup.target

[Service]
User=root
CapabilityBoundingSet=CAP_NET_ADMIN CAP_NET_BIND_SERVICE
AmbientCapabilities=CAP_NET_ADMIN CAP_NET_BIND_SERVICE
NoNewPrivileges=true
ExecStart=/usr/local/bin/xray run -config /etc/xray/config.json
Restart=on-failure
RestartPreventExitStatus=23
LimitNPROC=10000
LimitNOFILE=1000000

[Install]
WantedBy=multi-user.target
`
	if err := sys.WriteFileAtomic(c.ServicePath, []byte(unitContent), sys.FileDefaults{Mode: 0644}, c.FileOps); err != nil {
		return err
	}
	dropIn := c.ServicePath + ".d"
	if err := os.MkdirAll(dropIn, 0755); err != nil {
		return err
	}
	override := fmt.Sprintf("[Service]\nExecStart=\nExecStart=%s run -config %s\n", c.BinaryPath, c.ConfigPath)
	if err := sys.WriteFileAtomic(filepath.Join(dropIn, "90-avari.conf"), []byte(override), sys.FileDefaults{Mode: 0644}, c.FileOps); err != nil {
		return err
	}
	sctx, scancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer scancel()
	if err := c.systemd().DaemonReload(sctx); err != nil {
		return err
	}
	if err := c.systemd().Enable(sctx, c.ServiceName); err != nil {
		return err
	}

	return nil
}

func (c *SystemVlessController) ExportClient(username, serverHost string) (*VlessClientExport, error) {
	cfg, err := c.GetConfig()
	if err != nil {
		return nil, fmt.Errorf("load vless config failed: %w", err)
	}
	if cfg.UUID == "" {
		return nil, errors.New("no default VLESS client; use the client API")
	}
	if serverHost == "" {
		serverHost = "127.0.0.1"
	}
	name := username
	if name == "" {
		name = "VLESS-Reality"
	}

	flow := cfg.Flow
	if flow == "" {
		flow = DefaultVlessFlow
	}
	fp := cfg.Fingerprint
	if fp == "" {
		fp = DefaultVlessFingerprint
	}
	sni := cfg.SNI
	if sni == "" {
		sni = DefaultVlessSNI
	}

	uri := fmt.Sprintf("vless://%s@%s:%d?security=reality&encryption=none&pbk=%s&fp=%s&sni=%s&sid=%s&flow=%s#%s",
		cfg.UUID,
		serverHost,
		cfg.Port,
		cfg.PublicKey,
		fp,
		sni,
		cfg.ShortID,
		flow,
		name,
	)

	jsonMap := map[string]any{
		"protocol_type":      "vless",
		"server":             serverHost,
		"server_port":        cfg.Port,
		"uuid":               cfg.UUID,
		"flow":               flow,
		"sni":                sni,
		"reality_public_key": cfg.PublicKey,
		"reality_short_id":   cfg.ShortID,
		"fingerprint":        fp,
	}
	jsonBytes, _ := json.MarshalIndent(jsonMap, "", "  ")

	return &VlessClientExport{
		URI:         uri,
		ConfigJSON:  string(jsonBytes),
		ServerHost:  serverHost,
		Port:        cfg.Port,
		UUID:        cfg.UUID,
		PublicKey:   cfg.PublicKey,
		ShortID:     cfg.ShortID,
		SNI:         sni,
		Flow:        flow,
		Fingerprint: fp,
	}, nil
}
