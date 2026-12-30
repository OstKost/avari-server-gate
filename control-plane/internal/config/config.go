// Package config загружает конфигурацию Control Plane (YAML) с безопасными
// значениями по умолчанию. Секреты (bot token) читаются только из файла/env.
package config

import (
	"fmt"
	"net/netip"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	ListenAddr               string            `yaml:"listen_addr"`
	DBPath                   string            `yaml:"db_path"`
	MasterKeyFile            string            `yaml:"master_key_file"`
	JWTKeyFile               string            `yaml:"jwt_key_file"`
	PublicBaseURL            string            `yaml:"public_base_url"`
	AllowedOrigins           []string          `yaml:"allowed_origins"`
	WebAuthnRPID             string            `yaml:"webauthn_rp_id"`
	WebAuthnRPName           string            `yaml:"webauthn_rp_name"`
	TelegramBotTokenFile     string            `yaml:"telegram_bot_token_file"`
	TelegramBot              TelegramBot       `yaml:"telegram_bot"`
	BootstrapAdminTelegramID string            `yaml:"bootstrap_admin_telegram_id"`
	BootstrapAdminLogin      string            `yaml:"bootstrap_admin_login"`
	Settings                 Settings          `yaml:"settings"`
	Gate                     GateConfig        `yaml:"gate"`
	Worker                   WorkerConfig      `yaml:"worker"`
	Argon2                   Argon2Config      `yaml:"argon2"`
	MCP                      MCPConfig         `yaml:"mcp"`
	Billing                  BillingConfig     `yaml:"billing"`
	Diagnostics              DiagnosticsConfig `yaml:"diagnostics"`
	SSHJump                  SSHJumpConfig     `yaml:"ssh_jump"`

	// Не сериализуются в YAML; заполняются Load.
	TelegramBotToken string `yaml:"-"`
	JWTKey           []byte `yaml:"-"`
}

// TelegramBot configures the CP side of the standalone Telegram bot API.
// The bot authenticates with a key derived from the Bot Token; admin actions
// are additionally limited to explicitly allowed Telegram user IDs.
type TelegramBot struct {
	Username       string  `yaml:"username"`
	AllowedUserIDs []int64 `yaml:"allowed_user_ids"`
	// Delivery controls password-recovery OTP delivery: "direct" sends via
	// Telegram Bot API from CP, "poll" stores pending notifications encrypted
	// for avari-bot to claim and deliver from a host with Telegram access.
	Delivery string `yaml:"delivery"`
}

type Settings struct {
	MaxActiveProfiles            int `yaml:"max_active_profiles"`
	MaxPerProtocol               int `yaml:"max_per_protocol"`
	AdminMaxActiveProfiles       int `yaml:"admin_max_active_profiles"`
	AdminMaxPerProtocol          int `yaml:"admin_max_per_protocol"`
	PendingRegistrationLimit     int `yaml:"pending_registration_limit"`
	RegistrationPerIPPerHour     int `yaml:"registration_per_ip_per_hour"`
	AuthAttemptsPerIPPerMinute   int `yaml:"auth_attempts_per_ip_per_minute"`
	AuthAttemptsPerLoginPerMin   int `yaml:"auth_attempts_per_login_per_minute"`
	SecretRequestsPerUserPerMin  int `yaml:"secret_requests_per_user_per_minute"`
	GeneralRequestsPerUserPerMin int `yaml:"general_requests_per_user_per_minute"`
	OrphanGraceHours             int `yaml:"orphan_grace_hours"`
	AuthDateMaxAgeSeconds        int `yaml:"auth_date_max_age_seconds"`
	AccessTTLMinutes             int `yaml:"access_ttl_minutes"`
	RefreshTTLHours              int `yaml:"refresh_ttl_hours"`
	StepUpMaxAgeMinutes          int `yaml:"step_up_max_age_minutes"`
	StepUpOTPTTLMinutes          int `yaml:"step_up_otp_ttl_minutes"`
	OTPTTLMinutes                int `yaml:"otp_ttl_minutes"`
	AdminCodeTTLMinutes          int `yaml:"admin_code_ttl_minutes"`
	TelegramLinkTTLMinutes       int `yaml:"telegram_link_ttl_minutes"`
	PasskeyChallengeTTLMinutes   int `yaml:"passkey_challenge_ttl_minutes"`
}

type GateConfig struct {
	RemoteAddr             string `yaml:"remote_addr"`
	ConnectTimeoutMS       int    `yaml:"connect_timeout_ms"`
	RequestTimeoutMS       int    `yaml:"request_timeout_ms"`
	SecretTimeoutMS        int    `yaml:"secret_timeout_ms"`
	ResponseMaxBytes       int64  `yaml:"response_max_bytes"`
	MaxConcurrency         int    `yaml:"max_concurrency"`
	HealthIntervalSeconds  int    `yaml:"health_interval_seconds"`
	ReconcileIntervalSecs  int    `yaml:"reconcile_interval_seconds"`
	HealthFailureThreshold int    `yaml:"health_failure_threshold"`
	HealthSuccessThreshold int    `yaml:"health_success_threshold"`
	BreakerFailureThresh   int    `yaml:"breaker_failure_threshold"`
	BreakerCooldownSeconds int    `yaml:"breaker_cooldown_seconds"`
	BreakerSuccessThresh   int    `yaml:"breaker_success_threshold"`
	PollJitterPercent      int    `yaml:"poll_jitter_percent"`
	// UseJumpFallback разрешает альтернативный SSH-транспорт к узлам через
	// ssh_jump (например M1nas) при ошибке прямого подключения до отправки запроса.
	UseJumpFallback bool `yaml:"use_jump_fallback"`
}

// SSHJumpConfig описывает опциональный jump-хост (SSH), через который CP
// открывает direct-tcpip каналы к узлам: для health-poll/Gate API и/или
// диагностических TCP-проб. Секреты — только key_file (0600), host key pin
// обязателен, auto-accept запрещён.
type SSHJumpConfig struct {
	Host             string `yaml:"host"`
	Port             int    `yaml:"port"`
	User             string `yaml:"user"`
	KeyFile          string `yaml:"key_file"`
	HostKeyPin       string `yaml:"host_key_pin"`
	ConnectTimeoutMS int    `yaml:"connect_timeout_ms"`
}

type WorkerConfig struct {
	PollIntervalMS int `yaml:"poll_interval_ms"`
	LeaseSeconds   int `yaml:"lease_seconds"`
	BaseBackoffMS  int `yaml:"base_backoff_ms"`
	MaxBackoffMS   int `yaml:"max_backoff_ms"`
	BatchSize      int `yaml:"batch_size"`
}

type MCPConfig struct {
	Enabled          bool `yaml:"enabled"`
	TokenTTLDays     int  `yaml:"token_ttl_days"`
	ActionTTLMinutes int  `yaml:"action_ttl_minutes"`
	MaxPending       int  `yaml:"max_pending_actions"`
	RatePerMinute    int  `yaml:"rate_per_minute"`
}

type BillingConfig struct {
	Enabled                    bool `yaml:"enabled"`
	UsagePollIntervalSeconds   int  `yaml:"usage_poll_interval_seconds"`
	BillingPollIntervalSeconds int  `yaml:"billing_poll_interval_seconds"`
}

type Argon2Config struct {
	MemoryKiB   uint32 `yaml:"memory_kib"`
	Iterations  uint32 `yaml:"iterations"`
	Parallelism uint8  `yaml:"parallelism"`
}

// DiagnosticsConfig управляет активной проверкой доступности узлов:
// TCP/TLS-пробы с Control Plane и опциональные внешние точки (ru/global).
type DiagnosticsConfig struct {
	HealthMatrixCutover          bool                           `yaml:"health_matrix_cutover"`
	HealthMatrixReviewFrom       *time.Time                     `yaml:"health_matrix_review_from"`
	HealthMatrixShadow           bool                           `yaml:"health_matrix_shadow"`
	HealthProbeOverrides         map[string][]HealthProbeTarget `yaml:"health_probe_overrides"`
	HealthInventory              map[string]HealthInventoryNode `yaml:"health_inventory"`
	HealthDNSResolvers           []string                       `yaml:"health_dns_resolvers"`
	HealthParallelism            int                            `yaml:"health_parallelism"`
	HealthMatrixLatencyMS        int                            `yaml:"health_matrix_latency_ms"`
	HealthCertificateWarningDays int                            `yaml:"health_certificate_warning_days"`
	HealthResources              HealthResourceConfig           `yaml:"health_resources"`
	Enabled                      bool                           `yaml:"enabled"`
	IntervalSeconds              int                            `yaml:"interval_seconds"`
	TimeoutMS                    int                            `yaml:"timeout_ms"`
	StaleAfterSeconds            int                            `yaml:"stale_after_seconds"`
	NotifyCooldownMinutes        int                            `yaml:"notify_cooldown_minutes"`
	TCPPorts                     []int                          `yaml:"tcp_ports"`
	TLSProbes                    []TLSProbeConfig               `yaml:"tls_probes"`
	ExternalProbes               []ExternalProbeConfig          `yaml:"external_probes"`
	ProbeFallback                ProbeFallbackConfig            `yaml:"probe_fallback"`
}

type HealthProbeTarget struct {
	Protocol  string `yaml:"protocol" json:"protocol"`
	Transport string `yaml:"transport" json:"transport"`
	Port      int    `yaml:"port" json:"port"`
}

type HealthInventoryNode struct {
	IP        string `yaml:"ip"`
	Enabled   *bool  `yaml:"enabled"`
	AdminOnly *bool  `yaml:"admin_only"`
}

type HealthResourceConfig struct {
	CPUWarningPercent       int `yaml:"cpu_warning_percent"`
	CPUCriticalPercent      int `yaml:"cpu_critical_percent"`
	MemoryWarningPercent    int `yaml:"memory_warning_percent"`
	MemoryCriticalPercent   int `yaml:"memory_critical_percent"`
	DiskWarningPercent      int `yaml:"disk_warning_percent"`
	DiskCriticalPercent     int `yaml:"disk_critical_percent"`
	InodesWarningPercent    int `yaml:"inodes_warning_percent"`
	ConntrackWarningPercent int `yaml:"conntrack_warning_percent"`
}

// ProbeFallbackConfig — дополнительная контрольная проба тех же TCP-портов
// через ssh_jump, если прямой TCP-probe с Moria завершился timeout/error/reset
// (не ok и не refused). Результаты помечаются отдельным vantage (id).
type ProbeFallbackConfig struct {
	Enabled     bool   `yaml:"enabled"`
	ID          string `yaml:"id"`
	VantageKind string `yaml:"vantage_kind"`
	TimeoutMS   int    `yaml:"timeout_ms"`
}

type TLSProbeConfig struct {
	Protocol string `yaml:"protocol"`
	Port     int    `yaml:"port"`
}

type ExternalProbeConfig struct {
	ID              string `yaml:"id"`
	VantageKind     string `yaml:"vantage_kind"` // ru|global
	URL             string `yaml:"url"`
	TokenFile       string `yaml:"token_file"`
	TimeoutMS       int    `yaml:"timeout_ms"`
	ContractVersion int    `yaml:"contract_version"`
}

func Default() *Config {
	return &Config{
		ListenAddr:    "127.0.0.1:8099",
		DBPath:        "/var/lib/avari-control-plane/cp.db",
		MasterKeyFile: "/etc/avari-control-plane/master.key",
		JWTKeyFile:    "/etc/avari-control-plane/jwt.key",
		// Пользовательский адрес — keys.avari.dev; cp.avari.dev остаётся вторым
		// адресом приложения и origin для passkey (WebAuthn RP ID).
		PublicBaseURL:  "https://cp.avari.dev",
		AllowedOrigins: []string{"https://keys.avari.dev", "https://cp.avari.dev"},
		WebAuthnRPID:   "cp.avari.dev",
		WebAuthnRPName: "Avari Keys",
		TelegramBot:    TelegramBot{Delivery: "direct"},
		Settings: Settings{
			MaxActiveProfiles:            99,
			MaxPerProtocol:               99,
			AdminMaxActiveProfiles:       99,
			AdminMaxPerProtocol:          99,
			PendingRegistrationLimit:     100,
			RegistrationPerIPPerHour:     10,
			AuthAttemptsPerIPPerMinute:   30,
			AuthAttemptsPerLoginPerMin:   10,
			SecretRequestsPerUserPerMin:  30,
			GeneralRequestsPerUserPerMin: 240,
			OrphanGraceHours:             24,
			AuthDateMaxAgeSeconds:        900,
			AccessTTLMinutes:             15,
			RefreshTTLHours:              720,
			StepUpMaxAgeMinutes:          10,
			StepUpOTPTTLMinutes:          10,
			OTPTTLMinutes:                10,
			AdminCodeTTLMinutes:          30,
			TelegramLinkTTLMinutes:       10,
			PasskeyChallengeTTLMinutes:   5,
		},
		Gate: GateConfig{
			RemoteAddr:             "127.0.0.1:9081",
			ConnectTimeoutMS:       3000,
			RequestTimeoutMS:       10000,
			SecretTimeoutMS:        15000,
			ResponseMaxBytes:       1 << 20,
			MaxConcurrency:         10,
			HealthIntervalSeconds:  30,
			ReconcileIntervalSecs:  60,
			HealthFailureThreshold: 3,
			HealthSuccessThreshold: 2,
			BreakerFailureThresh:   3,
			BreakerCooldownSeconds: 30,
			BreakerSuccessThresh:   2,
			PollJitterPercent:      20,
		},
		Worker: WorkerConfig{
			PollIntervalMS: 500,
			LeaseSeconds:   30,
			BaseBackoffMS:  500,
			MaxBackoffMS:   30000,
			BatchSize:      10,
		},
		Argon2: Argon2Config{MemoryKiB: 64 * 1024, Iterations: 1, Parallelism: 4},
		Billing: BillingConfig{
			Enabled:                    false,
			UsagePollIntervalSeconds:   60,
			BillingPollIntervalSeconds: 60,
		},
		MCP: MCPConfig{
			Enabled:          false,
			TokenTTLDays:     90,
			ActionTTLMinutes: 10,
			MaxPending:       5,
			RatePerMinute:    60,
		},
		Diagnostics: DiagnosticsConfig{
			Enabled:               true,
			IntervalSeconds:       120,
			TimeoutMS:             1500,
			StaleAfterSeconds:     600,
			NotifyCooldownMinutes: 60,
			// Mieru Direct использует TCP 28443. Hysteria 2 — UDP/QUIC 8443,
			// поэтому TCP/TLS-проба по 8443 по умолчанию не выполняется.
			TCPPorts:  []int{28443},
			TLSProbes: []TLSProbeConfig{},
		},
		SSHJump: SSHJumpConfig{
			Port:             22,
			User:             "avari-cp",
			ConnectTimeoutMS: 3000,
		},
	}
}

func Load(path string) (*Config, error) {
	cfg := Default()
	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read config: %w", err)
		}
		if err := yaml.Unmarshal(data, cfg); err != nil {
			return nil, fmt.Errorf("parse config: %w", err)
		}
	}
	seenTG := map[int64]bool{}
	if cfg.TelegramBot.Username != "" {
		u := cfg.TelegramBot.Username
		if len(u) > 32 || strings.HasPrefix(u, "@") || strings.ContainsAny(u, " \t\r\n/?&#") {
			return nil, fmt.Errorf("telegram_bot.username must be a bot username without @")
		}
	}
	switch cfg.TelegramBot.Delivery {
	case "direct", "poll":
	case "":
		cfg.TelegramBot.Delivery = "direct"
	default:
		return nil, fmt.Errorf("telegram_bot.delivery must be direct or poll")
	}
	for _, id := range cfg.TelegramBot.AllowedUserIDs {
		if id <= 0 {
			return nil, fmt.Errorf("telegram_bot.allowed_user_ids must contain positive Telegram user IDs")
		}
		if seenTG[id] {
			return nil, fmt.Errorf("telegram_bot.allowed_user_ids contains duplicate ID")
		}
		seenTG[id] = true
	}
	if v := os.Getenv("AVARI_CP_MASTER_KEY_FILE"); v != "" {
		cfg.MasterKeyFile = v
	}
	if v := os.Getenv("AVARI_CP_DB_PATH"); v != "" {
		cfg.DBPath = v
	}
	if v := os.Getenv("AVARI_CP_LISTEN_ADDR"); v != "" {
		cfg.ListenAddr = v
	}
	if cfg.MCP.TokenTTLDays == 0 {
		cfg.MCP.TokenTTLDays = 90
	}
	if cfg.MCP.TokenTTLDays < 1 || cfg.MCP.TokenTTLDays > 365 {
		return nil, fmt.Errorf("mcp.token_ttl_days must be between 1 and 365")
	}
	if cfg.MCP.ActionTTLMinutes == 0 {
		cfg.MCP.ActionTTLMinutes = 10
	}
	if cfg.MCP.ActionTTLMinutes < 1 || cfg.MCP.ActionTTLMinutes > 60 {
		return nil, fmt.Errorf("mcp.action_ttl_minutes must be between 1 and 60")
	}
	if cfg.MCP.MaxPending == 0 {
		cfg.MCP.MaxPending = 5
	}
	if cfg.MCP.MaxPending < 1 || cfg.MCP.MaxPending > 50 {
		return nil, fmt.Errorf("mcp.max_pending_actions must be between 1 and 50")
	}
	if cfg.MCP.RatePerMinute == 0 {
		cfg.MCP.RatePerMinute = 60
	}
	if cfg.MCP.RatePerMinute < 1 || cfg.MCP.RatePerMinute > 6000 {
		return nil, fmt.Errorf("mcp.rate_per_minute must be between 1 and 6000")
	}
	if v := os.Getenv("AVARI_CP_MCP_ENABLED"); v != "" {
		switch strings.ToLower(v) {
		case "1", "true", "yes":
			cfg.MCP.Enabled = true
		case "0", "false", "no":
			cfg.MCP.Enabled = false
		default:
			return nil, fmt.Errorf("AVARI_CP_MCP_ENABLED must be true or false")
		}
	}
	if cfg.TelegramBotToken == "" {
		if v := os.Getenv("AVARI_CP_TELEGRAM_BOT_TOKEN"); v != "" {
			cfg.TelegramBotToken = v
		} else if cfg.TelegramBotTokenFile != "" {
			b, err := os.ReadFile(cfg.TelegramBotTokenFile)
			if err != nil && !os.IsNotExist(err) {
				return nil, fmt.Errorf("read telegram bot token: %w", err)
			}
			if err == nil {
				cfg.TelegramBotToken = strings.TrimSpace(string(b))
			}
		}
	}
	if cfg.JWTKey == nil && cfg.JWTKeyFile != "" {
		b, err := os.ReadFile(cfg.JWTKeyFile)
		if err != nil {
			return nil, fmt.Errorf("read jwt key: %w", err)
		}
		key := []byte(strings.TrimSpace(string(b)))
		if len(key) < 32 {
			return nil, fmt.Errorf("jwt key must be at least 32 bytes")
		}
		cfg.JWTKey = key
	}
	if cfg.Diagnostics.IntervalSeconds <= 0 {
		cfg.Diagnostics.IntervalSeconds = 120
	}
	if cfg.Diagnostics.TimeoutMS <= 0 {
		cfg.Diagnostics.TimeoutMS = 1500
	}
	if cfg.Diagnostics.StaleAfterSeconds <= 0 {
		cfg.Diagnostics.StaleAfterSeconds = 600
	}
	if cfg.Diagnostics.NotifyCooldownMinutes <= 0 {
		cfg.Diagnostics.NotifyCooldownMinutes = 60
	}
	seenProbes := map[string]bool{}
	if cfg.Diagnostics.HealthParallelism < 0 || cfg.Diagnostics.HealthParallelism > 8 {
		return nil, fmt.Errorf("diagnostics.health_parallelism must be between 0 and 8")
	}
	if len(cfg.Diagnostics.HealthDNSResolvers) > 3 {
		return nil, fmt.Errorf("diagnostics.health_dns_resolvers accepts at most three additional resolvers")
	}
	for _, address := range cfg.Diagnostics.HealthDNSResolvers {
		if addr, err := netip.ParseAddrPort(address); err != nil || addr.Port() == 0 {
			return nil, fmt.Errorf("diagnostics.health_dns_resolvers requires IP:port addresses")
		}
	}
	for i := range cfg.Diagnostics.ExternalProbes {
		p := &cfg.Diagnostics.ExternalProbes[i]
		if p.ID == "" || len(p.ID) > 64 {
			return nil, fmt.Errorf("diagnostics.external_probes[%d].id must be 1..64 characters", i)
		}
		if seenProbes[p.ID] {
			return nil, fmt.Errorf("diagnostics.external_probes contains duplicate id %q", p.ID)
		}
		seenProbes[p.ID] = true
		if p.VantageKind != "ru" && p.VantageKind != "global" {
			return nil, fmt.Errorf("diagnostics.external_probes[%d].vantage_kind must be ru or global", i)
		}
		if strings.TrimSpace(p.URL) == "" {
			return nil, fmt.Errorf("diagnostics.external_probes[%d].url is required", i)
		}
		if p.TimeoutMS <= 0 {
			p.TimeoutMS = cfg.Diagnostics.TimeoutMS
		}
		if p.ContractVersion < 0 || p.ContractVersion > 2 {
			return nil, fmt.Errorf("diagnostics.external_probes[%d].contract_version must be 1 or 2 when set", i)
		}
	}
	if cfg.Gate.HealthFailureThreshold <= 0 {
		return nil, fmt.Errorf("gate.health_failure_threshold must be > 0")
	}
	if cfg.Gate.HealthSuccessThreshold <= 0 {
		return nil, fmt.Errorf("gate.health_success_threshold must be > 0")
	}
	if cfg.SSHJump.Port <= 0 {
		cfg.SSHJump.Port = 22
	}
	if cfg.SSHJump.User == "" {
		cfg.SSHJump.User = "avari-cp"
	}
	if cfg.SSHJump.ConnectTimeoutMS <= 0 {
		cfg.SSHJump.ConnectTimeoutMS = 3000
	}
	fallbackProbe := &cfg.Diagnostics.ProbeFallback
	if fallbackProbe.Enabled {
		if fallbackProbe.ID == "" {
			fallbackProbe.ID = "m1nas"
		}
		if len(fallbackProbe.ID) > 64 {
			return nil, fmt.Errorf("diagnostics.probe_fallback.id must be 1..64 characters")
		}
		if fallbackProbe.VantageKind == "" {
			fallbackProbe.VantageKind = "ru"
		}
		if fallbackProbe.VantageKind != "ru" && fallbackProbe.VantageKind != "global" {
			return nil, fmt.Errorf("diagnostics.probe_fallback.vantage_kind must be ru or global")
		}
		if fallbackProbe.TimeoutMS <= 0 {
			fallbackProbe.TimeoutMS = cfg.Diagnostics.TimeoutMS
		}
	}
	if cfg.Gate.UseJumpFallback || fallbackProbe.Enabled {
		if strings.TrimSpace(cfg.SSHJump.Host) == "" || strings.TrimSpace(cfg.SSHJump.KeyFile) == "" || strings.TrimSpace(cfg.SSHJump.HostKeyPin) == "" {
			return nil, fmt.Errorf("ssh_jump.host, ssh_jump.key_file and ssh_jump.host_key_pin are required when jump fallback is enabled")
		}
	}
	return cfg, nil
}

func (c *Config) AccessTTL() time.Duration {
	return time.Duration(c.Settings.AccessTTLMinutes) * time.Minute
}
func (c *Config) RefreshTTL() time.Duration {
	return time.Duration(c.Settings.RefreshTTLHours) * time.Hour
}
func (c *Config) StepUpMaxAge() time.Duration {
	return time.Duration(c.Settings.StepUpMaxAgeMinutes) * time.Minute
}
func (c *Config) StepUpOTPTTL() time.Duration {
	return time.Duration(c.Settings.StepUpOTPTTLMinutes) * time.Minute
}
func (c *Config) AuthDateMaxAge() time.Duration {
	return time.Duration(c.Settings.AuthDateMaxAgeSeconds) * time.Second
}
func (c *Config) OrphanGrace() time.Duration {
	return time.Duration(c.Settings.OrphanGraceHours) * time.Hour
}

func (c *Config) TelegramBotAdminAllowed(tgID int64) bool {
	if tgID <= 0 {
		return false
	}
	for _, id := range c.TelegramBot.AllowedUserIDs {
		if id == tgID {
			return true
		}
	}
	return false
}
