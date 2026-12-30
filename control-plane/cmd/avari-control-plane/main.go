// Command avari-control-plane — Control Plane Avari Server Gate.
package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"gopkg.in/yaml.v3"

	"avari-control-plane/internal/app"
	"avari-control-plane/internal/auth"
	"avari-control-plane/internal/background"
	"avari-control-plane/internal/buildinfo"
	"avari-control-plane/internal/config"
	"avari-control-plane/internal/cpsec"
	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/store"
	"avari-control-plane/internal/store/sqlite"
)

var version = buildinfo.Default

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 1 && (args[0] == "version" || args[0] == "--version" || args[0] == "-v") {
		fmt.Printf("avari-control-plane %s\n", version)
		return nil
	}
	cmd := "serve"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd = args[0]
		args = args[1:]
	}
	switch cmd {
	case "serve":
		return cmdServe(args)
	case "migrate":
		return cmdMigrate(args)
	case "admin":
		return cmdAdmin(args)
	case "node":
		return cmdNode(args)
	case "keys":
		return cmdKeys(args)
	case "init":
		return cmdInit(args)
	default:
		return fmt.Errorf("unknown command %q (available: serve, migrate, admin, node, keys, init, version)", cmd)
	}
}

func defaultConfigPath() string {
	if v := os.Getenv("AVARI_CP_CONFIG"); v != "" {
		return v
	}
	return "/etc/avari-control-plane/config.yaml"
}

func logger() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
}

func openStore(path string) (*sqlite.DB, error) {
	if path != ":memory:" && !strings.HasPrefix(path, "file:") {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, err
		}
	}
	return sqlite.Open(path)
}

func loadRuntime(cfgPath string) (*config.Config, *sqlite.DB, *cpsec.TokenCipher, *auth.JWT, error) {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	st, err := openStore(cfg.DBPath)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	if err := st.Migrate(context.Background()); err != nil {
		st.Close()
		return nil, nil, nil, nil, err
	}
	cipher, err := cpsec.LoadTokenCipher(cfg.MasterKeyFile)
	if err != nil {
		st.Close()
		return nil, nil, nil, nil, fmt.Errorf("load master key: %w", err)
	}
	if len(cfg.JWTKey) < 32 {
		st.Close()
		return nil, nil, nil, nil, errors.New("jwt key is not configured")
	}
	return cfg, st, cipher, auth.NewJWT(cfg.JWTKey), nil
}

func cmdServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	cfgPath := fs.String("config", defaultConfigPath(), "path to config.yaml")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, st, cipher, jwtSvc, err := loadRuntime(*cfgPath)
	if err != nil {
		return err
	}
	defer st.Close()
	log := logger()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if cfg.Diagnostics.HealthMatrixCutover {
		nodes, err := st.ListNodes(ctx)
		if err != nil {
			return err
		}
		if err := shared.ValidateHealthCutover(ctx, cfg.Diagnostics, st, nodes, time.Now()); err != nil {
			return err
		}
	}

	var notifier app.Notifier = app.NoopNotifier{}
	if cfg.TelegramBotToken != "" {
		notifier = app.NewTelegramBotNotifier(cfg.TelegramBotToken)
	}
	a := app.New(cfg, st, cipher, jwtSvc, notifier, log)
	if err := bootstrapAdminFromEnv(ctx, a, st); err != nil {
		return err
	}

	// Стартовые reconcile/health/outbox прогоны (не блокируют запуск).
	workers := []func(context.Context){
		func(ctx context.Context) {
			if _, err := a.HealthCheckOnce(ctx); err != nil {
				log.Error("startup health check failed", "error", err.Error())
			}
			if _, err := a.ReconcileOnce(ctx); err != nil {
				log.Error("startup reconcile failed", "error", err.Error())
			}
		},
		(&background.OutboxLoop{
			Runner:   a,
			Interval: time.Duration(cfg.Worker.PollIntervalMS) * time.Millisecond,
			Log:      log,
		}).Run,
		(&background.HealthLoop{
			Runner:        a,
			Interval:      time.Duration(cfg.Gate.HealthIntervalSeconds) * time.Second,
			JitterPercent: cfg.Gate.PollJitterPercent,
			Log:           log,
		}).Run,
		(&background.AvailabilityLoop{
			Recorder: a,
			Log:      log,
		}).Run,
		(&background.ReconcileLoop{
			Runner:        a,
			Interval:      time.Duration(cfg.Gate.ReconcileIntervalSecs) * time.Second,
			JitterPercent: cfg.Gate.PollJitterPercent,
			Log:           log,
		}).Run,
		(&background.StepUpLoop{
			Runner: a,
			Log:    log,
		}).Run,
		(&background.MCPActionsLoop{
			Expirer:  st,
			Interval: background.MCPActionCleanupInterval,
			Now:      a.Now,
			Log:      log,
		}).Run,
		(&background.UsageLoop{
			Poller:   a,
			Enabled:  cfg.Billing.Enabled,
			Interval: time.Duration(cfg.Billing.UsagePollIntervalSeconds) * time.Second,
			Now:      a.Now,
			Log:      log,
		}).Run,
		(&background.BillingLoop{
			Runner:   a,
			Enabled:  cfg.Billing.Enabled,
			Interval: time.Duration(cfg.Billing.BillingPollIntervalSeconds) * time.Second,
			Now:      a.Now,
			Log:      log,
		}).Run,
	}
	workers = append(workers, a.RunHealthRechecks)
	if cfg.Diagnostics.HealthMatrixShadow {
		workers = append(workers, (&background.DiagnosticsLoop{
			Runner:        background.DiagnosticsFunc(a.RunHealthMatrixOnce),
			Interval:      time.Duration(cfg.Diagnostics.IntervalSeconds) * time.Second,
			JitterPercent: cfg.Gate.PollJitterPercent,
			Log:           log,
		}).Run)
	}
	if cfg.Diagnostics.Enabled {
		workers = append(workers, (&background.DiagnosticsLoop{
			Runner:        a,
			Interval:      time.Duration(cfg.Diagnostics.IntervalSeconds) * time.Second,
			JitterPercent: cfg.Gate.PollJitterPercent,
			Log:           log,
		}).Run)
	}

	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           a.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	errCh := make(chan error, 1)
	go func() {
		log.Info("control plane listening", "addr", cfg.ListenAddr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()
	var closeGate func()
	if a.Gate != nil {
		closeGate = a.Gate.Close
	}
	return runServeLifecycle(
		ctx,
		workers,
		errCh,
		func() { log.Info("shutting down") },
		srv.Shutdown,
		closeGate,
	)
}

func bootstrapAdminFromEnv(ctx context.Context, a *app.App, st store.Store) error {
	tg := strings.TrimSpace(a.Cfg.BootstrapAdminTelegramID)
	if tg == "" {
		return nil
	}
	n, err := st.CountUsers(ctx)
	if err != nil || n > 0 {
		return err
	}
	password := os.Getenv("AVARI_CP_BOOTSTRAP_ADMIN_PASSWORD")
	if err := cpsec.ValidatePasswordPolicy(password); err != nil {
		a.Log.Warn("bootstrap admin skipped: AVARI_CP_BOOTSTRAP_ADMIN_PASSWORD is missing or does not meet policy (6..256 characters, at least one letter and one digit)")
		return nil
	}
	login := a.Cfg.BootstrapAdminLogin
	if login == "" {
		login = "admin"
	}
	now := a.Now()
	hash, err := cpsec.HashPassword(password, a.Argon2)
	if err != nil {
		return err
	}
	u := &store.User{
		ID: newUUID(), Login: login, PasswordHash: hash, Role: "admin", Status: "active",
		TelegramUserID: &tg, TelegramLinkedAt: &now, Revision: 1, CreatedAt: now, UpdatedAt: now,
	}
	if err := st.CreateUser(ctx, u); err != nil {
		return err
	}
	a.Log.Info("bootstrap admin created", "user_id", u.ID, "login", login)
	return nil
}

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x70
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

func cmdMigrate(args []string) error {
	fs := flag.NewFlagSet("migrate", flag.ContinueOnError)
	cfgPath := fs.String("config", defaultConfigPath(), "path to config.yaml")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	st, err := openStore(cfg.DBPath)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.Migrate(context.Background()); err != nil {
		return err
	}
	fmt.Println("migrations applied")
	return nil
}

func cmdAdmin(args []string) error {
	if len(args) == 0 || args[0] != "add" {
		return errors.New("usage: avari-control-plane admin add [--login ...] [--password-file ...] [--telegram-id ...]")
	}
	fs := flag.NewFlagSet("admin add", flag.ContinueOnError)
	cfgPath := fs.String("config", defaultConfigPath(), "path to config.yaml")
	login := fs.String("login", "admin", "admin login")
	passwordFile := fs.String("password-file", "", "file with password (preferred, not argv)")
	telegramID := fs.String("telegram-id", "", "confirmed Telegram user id")
	role := fs.String("role", "admin", "user|admin")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	st, err := openStore(cfg.DBPath)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.Migrate(context.Background()); err != nil {
		return err
	}
	password := os.Getenv("AVARI_CP_ADMIN_PASSWORD")
	if password == "" && *passwordFile != "" {
		b, err := os.ReadFile(*passwordFile)
		if err != nil {
			return err
		}
		password = strings.TrimSpace(string(b))
	}
	if password == "" {
		// читаем из stdin (одна строка), пароль не попадает в argv/историю
		sc := bufio.NewScanner(os.Stdin)
		if sc.Scan() {
			password = strings.TrimSpace(sc.Text())
		}
	}
	if err := cpsec.ValidatePasswordPolicy(password); err != nil {
		return fmt.Errorf("%w (set AVARI_CP_ADMIN_PASSWORD, --password-file, or stdin)", err)
	}
	if *role != "user" && *role != "admin" {
		return errors.New("role must be user or admin")
	}
	if _, err := st.GetUserByLogin(context.Background(), *login); err == nil {
		return fmt.Errorf("login %q already exists", *login)
	}
	argon := cpsec.DefaultArgon2Params()
	argon.Memory = cfg.Argon2.MemoryKiB
	argon.Iterations = cfg.Argon2.Iterations
	argon.Parallelism = cfg.Argon2.Parallelism
	hash, err := cpsec.HashPassword(password, argon)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	u := &store.User{ID: newUUID(), Login: *login, PasswordHash: hash, Role: *role, Status: "active", Revision: 1, CreatedAt: now, UpdatedAt: now}
	if *telegramID != "" {
		tg := *telegramID
		u.TelegramUserID = &tg
		u.TelegramLinkedAt = &now
	}
	if err := st.CreateUser(context.Background(), u); err != nil {
		return err
	}
	fmt.Printf("created user %s (login=%s role=%s)\n", u.ID, u.Login, u.Role)
	return nil
}

type nodeSeedFile struct {
	Nodes []nodeSeed `yaml:"nodes"`
}

type nodeSeed struct {
	Slug          string        `yaml:"slug"`
	DisplayName   string        `yaml:"display_name"`
	Country       string        `yaml:"country"`
	Domain        string        `yaml:"domain"`
	IP            string        `yaml:"ip"`
	WANIface      string        `yaml:"wan_iface"`
	Enabled       *bool         `yaml:"enabled"`
	AdminOnly     bool          `yaml:"admin_only"`
	GateURL       string        `yaml:"gate_url"`
	SSHHost       string        `yaml:"ssh_host"`
	SSHPort       int           `yaml:"ssh_port"`
	SSHUser       string        `yaml:"ssh_user"`
	SSHKeyRef     string        `yaml:"ssh_key_ref"`
	HostKeyPin    string        `yaml:"host_key_pin"`
	GateExitID    string        `yaml:"gate_exit_id"`
	TokenFile     string        `yaml:"token_file"`
	ProbeTCPPorts *[]int        `yaml:"probe_tcp_ports"`
	Capabilities  []nodeSeedCap `yaml:"capabilities"`
}

type nodeSeedCap struct {
	Protocol               string `yaml:"protocol"`
	Direct                 bool   `yaml:"direct"`
	CascadeEntry           bool   `yaml:"cascade_entry"`
	CascadeExit            bool   `yaml:"cascade_exit"`
	SplitEnabled           bool   `yaml:"split_enabled"`
	MaxCredentials         int    `yaml:"max_credentials"`
	CapacityWarningPercent int    `yaml:"capacity_warning_percent"`
}

func cmdNode(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: avari-control-plane node seed --file nodes.yaml | node set-token --slug <slug> --token-file <path>")
	}
	switch args[0] {
	case "seed":
		fs := flag.NewFlagSet("node seed", flag.ContinueOnError)
		cfgPath := fs.String("config", defaultConfigPath(), "path to config.yaml")
		file := fs.String("file", "", "nodes yaml file")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *file == "" {
			return errors.New("--file is required")
		}
		cfg, st, cipher, jwtSvc, err := loadRuntime(*cfgPath)
		if err != nil {
			return err
		}
		defer st.Close()
		_ = jwtSvc
		data, err := os.ReadFile(*file)
		if err != nil {
			return err
		}
		var sf nodeSeedFile
		if err := yaml.Unmarshal(data, &sf); err != nil {
			return err
		}
		a := app.New(cfg, st, cipher, jwtSvc, nil, logger())
		ctx := context.Background()
		for _, n := range sf.Nodes {
			token := ""
			if n.TokenFile != "" {
				b, err := os.ReadFile(n.TokenFile)
				if err != nil {
					return fmt.Errorf("node %s token file: %w", n.Slug, err)
				}
				token = strings.TrimSpace(string(b))
			}
			enabled := true
			if n.Enabled != nil {
				enabled = *n.Enabled
			}
			node := &store.Node{
				Slug: n.Slug, DisplayName: n.DisplayName, Country: n.Country, Domain: n.Domain,
				IP: n.IP, WANIface: n.WANIface, Enabled: enabled, AdminOnly: n.AdminOnly,
				GateURL: n.GateURL, SSHHost: n.SSHHost, SSHPort: n.SSHPort, SSHUser: n.SSHUser,
				SSHKeyRef: n.SSHKeyRef, HostKeyPin: n.HostKeyPin, GateExitID: n.GateExitID,
				ProbeTCPPorts: n.ProbeTCPPorts,
			}
			var caps []store.NodeCapability
			for _, c := range n.Capabilities {
				caps = append(caps, store.NodeCapability{
					Protocol: c.Protocol, Direct: c.Direct, CascadeEntry: c.CascadeEntry, CascadeExit: c.CascadeExit,
					SplitEnabled: c.SplitEnabled, MaxCredentials: c.MaxCredentials, CapacityWarningPercent: c.CapacityWarningPercent,
				})
			}
			if _, err := a.SeedNode(ctx, node, token, caps); err != nil {
				return fmt.Errorf("seed node %s: %w", n.Slug, err)
			}
			fmt.Printf("seeded node %s\n", n.Slug)
		}
		return nil
	case "set-token":
		fs := flag.NewFlagSet("node set-token", flag.ContinueOnError)
		cfgPath := fs.String("config", defaultConfigPath(), "path to config.yaml")
		slug := fs.String("slug", "", "node slug")
		tokenFile := fs.String("token-file", "", "file containing Gate bearer token (0600)")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *slug == "" || *tokenFile == "" {
			return errors.New("--slug and --token-file are required")
		}
		cfg, st, cipher, jwtSvc, err := loadRuntime(*cfgPath)
		if err != nil {
			return err
		}
		defer st.Close()
		_ = jwtSvc
		n, err := st.GetNodeBySlug(context.Background(), *slug)
		if err != nil {
			return err
		}
		b, err := os.ReadFile(*tokenFile)
		if err != nil {
			return err
		}
		token := strings.TrimSpace(string(b))
		if token == "" {
			return errors.New("token file is empty")
		}
		_ = cfg
		newVersion := n.TokenVersion + 1
		ct, err := cipher.EncryptToken(n.ID, newVersion, token, "")
		if err != nil {
			return err
		}
		if err := st.UpdateNodeToken(context.Background(), n.ID, ct, newVersion, time.Now().UTC()); err != nil {
			return err
		}
		fmt.Printf("token updated for node %s (token_version=%d)\n", n.Slug, newVersion)
		return nil
	default:
		return fmt.Errorf("unknown node command %q", args[0])
	}
}

func cmdKeys(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: avari-control-plane keys reencrypt --config ...")
	}
	switch args[0] {
	case "reencrypt":
		fs := flag.NewFlagSet("keys reencrypt", flag.ContinueOnError)
		cfgPath := fs.String("config", defaultConfigPath(), "path to config.yaml")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		cfg, st, cipher, jwtSvc, err := loadRuntime(*cfgPath)
		if err != nil {
			return err
		}
		defer st.Close()
		_ = jwtSvc
		nodes, err := st.ListNodes(context.Background())
		if err != nil {
			return err
		}
		count := 0
		for _, n := range nodes {
			if len(n.GateTokenCiphertext) == 0 {
				continue
			}
			token, err := cipher.DecryptToken(n.ID, n.TokenVersion, n.GateTokenCiphertext)
			if err != nil {
				return fmt.Errorf("decrypt token for node %s: %w", n.Slug, err)
			}
			ct, err := cipher.EncryptToken(n.ID, n.TokenVersion, token, cipher.PrimaryKeyID())
			if err != nil {
				return err
			}
			if err := st.UpdateNodeToken(context.Background(), n.ID, ct, n.TokenVersion, time.Now().UTC()); err != nil {
				return err
			}
			count++
		}
		_ = cfg
		fmt.Printf("re-encrypted %d node tokens with key_id=%s\n", count, cipher.PrimaryKeyID())
		return nil
	default:
		return fmt.Errorf("unknown keys command %q", args[0])
	}
}

func cmdInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	cfgPath := fs.String("config", defaultConfigPath(), "path to config.yaml")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		// init допускает отсутствие config-файла: используем defaults + env
		cfg = config.Default()
		if v := os.Getenv("AVARI_CP_MASTER_KEY_FILE"); v != "" {
			cfg.MasterKeyFile = v
		}
	}
	dir := filepath.Dir(cfg.MasterKeyFile)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	_ = os.Chmod(dir, 0o700)
	key := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return err
	}
	if err := writeFileExclusive(cfg.MasterKeyFile, key, 0o600); err != nil {
		return err
	}
	jwtKey := make([]byte, 48)
	if _, err := io.ReadFull(rand.Reader, jwtKey); err != nil {
		return err
	}
	jwtText := []byte(hex.EncodeToString(jwtKey))
	if err := writeFileExclusive(cfg.JWTKeyFile, jwtText, 0o600); err != nil {
		return err
	}
	fmt.Printf("generated %s and %s (0600)\n", cfg.MasterKeyFile, cfg.JWTKeyFile)
	return nil
}

func writeFileExclusive(path string, data []byte, perm os.FileMode) error {
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("%s already exists; refusing to overwrite", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write(data); err != nil {
		return err
	}
	return f.Sync()
}
