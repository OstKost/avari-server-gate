package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"

	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"avari-server-gate/internal/buildinfo"
	"avari-server-gate/internal/domain"
	"avari-server-gate/internal/hosthealth"
	"avari-server-gate/internal/platform/sys"
	"avari-server-gate/internal/service"
	apihttp "avari-server-gate/internal/transport/http"
	"avari-server-gate/internal/tui"
	tea "github.com/charmbracelet/bubbletea"
)

var (
	Version   = buildinfo.Default
	Commit    = "dev"
	BuildTime = time.Now().UTC().Format(time.RFC3339)
)

const systemdUnitContent = `[Unit]
Description=Avari Server Gate Management Daemon
After=network.target

[Service]
Type=simple
ExecStart=/usr/local/bin/avari-server-gate serve
Restart=always
RestartSec=5
User=root
LimitNOFILE=65535
StandardOutput=journal
StandardError=journal

[Install]
WantedBy=multi-user.target
`

func main() {
	if len(os.Args) < 2 {
		if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
			printUsage()
			return
		}
		runTUI(nil)
		return
	}

	command := os.Args[1]
	args := os.Args[2:]

	switch command {
	case "setup":
		runSetup(args)
	case "serve":
		runServe(args)
	case "vless-recovery-archive":
		runVlessRecoveryArchive(args)
	case "tui":
		runTUI(args)
	case "user":
		runUser(args)
	case "add-user":
		runUser(append([]string{"add"}, args...))
	case "version", "--version", "-v":
		runVersion()
	case "update":
		runUpdate(args)
	case "help", "--help", "-h":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "Unknown command: %s\n\n", command)
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Printf(`Avari Server Gate CLI (%s) - Management daemon & TUI for Mieru (mita)

Usage:
  avari-server-gate <command> [flags]

Commands:
  setup     Install daemon binary, token, systemd unit and start service (requires root)
  serve     Run management HTTP API daemon on 127.0.0.1:9081
  vless-recovery-archive  Archive a verified recovered_noop VLESS journal locally
  tui       Launch interactive terminal user interface
  user      Manage users: add with QR profile, export, list
  add-user  Quick user creation shorthand (equivalent to 'user add')
  update    Check for and install a newer avari-server-gate build (requires root)
  version   Show version and build info

Flags for 'user add' / 'add-user':
  avari-server-gate user add <username> [-p <password>] [-o <profile.json>] [--no-qr]

Flags for 'update':
  --check         Only report whether a newer version exists
  --yes           Install without the interactive confirmation
  --manifest-url  Override the release manifest URL (https only)


Flags for 'setup':
  --no-tui          Do not launch TUI after successful setup
  --token-file      Custom token file path (default: /etc/avari-server-gate/token)
  --config-file     Custom server config path (default: /etc/mita/server_config.json)

Flags for 'serve':
  --listen          Listen address (strictly loopback, default: 127.0.0.1:9081)
  --token-file      Token file path (default: /etc/avari-server-gate/token)
  --config-file     Server config path (default: /etc/mita/server_config.json)
  --credentials-file  Credential state path (default: /var/lib/avari-server-gate/credentials.json)
  --node-domain     Public node domain or IPv4 address used in client profiles (required for export)
  --hysteria-auth-listen  Loopback Hysteria 2 HTTP auth address (default: 127.0.0.1:8081)
  --breakglass-file Optional bootstrap breakglass seed JSON (outside API)
  --service-hy2-file Optional bootstrap service Hysteria token JSON (outside API)

Flags for 'tui':
  --api-url         Avari Server Gate API URL (default: http://127.0.0.1:9081/v1)
  --token-file      Token file to read from under sudo/root (default: /etc/avari-server-gate/token)

`, Version)
}

func runVlessRecoveryArchive(args []string) {
	fs := flag.NewFlagSet("vless-recovery-archive", flag.ExitOnError)
	legacyPath := fs.String("legacy-config", "/etc/avari-vless/config.json", "Legacy VLESS config path")
	gatePath := fs.String("gate-config", service.DefaultVlessConfigPath, "Gate VLESS config path")
	planID := fs.String("plan-id", "", "Expected terminal recovered_noop plan ID")
	legacySHA := fs.String("legacy-sha256", "", "Expected fenced legacy config SHA-256")
	gateSHA := fs.String("gate-sha256", "", "Expected current Gate config SHA-256")
	_ = fs.Parse(args)
	if runtime.GOOS == "linux" && os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "Error: vless-recovery-archive requires root privileges")
		os.Exit(1)
	}
	if *planID == "" || *legacySHA == "" || *gateSHA == "" {
		fmt.Fprintln(os.Stderr, "Error: --plan-id, --legacy-sha256 and --gate-sha256 are required")
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	archive, err := service.ArchiveRecoveredNoopJournal(ctx, *legacyPath, *gatePath, *planID, *legacySHA, *gateSHA)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Recovery journal not archived: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Verified no-op journal archived at %s; backups retained. This does not prove old writers are stopped.\n", archive)
	fmt.Printf("If every legacy writer has been independently stopped or upgraded, Slave fence cancellation may use --legacy-sha256=%s.\n", *legacySHA)
}

func runVersion() {
	fmt.Printf("avari-server-gate version %s (%s)\n", Version, Commit)
	fmt.Printf("built at: %s\n", BuildTime)
	fmt.Printf("go version: %s\n", runtime.Version())
	fmt.Printf("os/arch: %s/%s\n", runtime.GOOS, runtime.GOARCH)
}

func runUpdate(args []string) {
	fs := flag.NewFlagSet("update", flag.ExitOnError)
	checkOnly := fs.Bool("check", false, "Only report whether a newer version exists")
	assumeYes := fs.Bool("yes", false, "Install without the interactive confirmation")
	defaultManifest := os.Getenv("AVARI_SERVER_GATE_UPDATE_URL")
	if defaultManifest == "" {
		defaultManifest = service.DefaultSelfUpdateManifest
	}
	manifestURL := fs.String("manifest-url", defaultManifest, "Release manifest URL (https only)")
	_ = fs.Parse(args)

	if runtime.GOOS == "linux" && os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "Error: the update command requires root privileges (sudo avari-server-gate update)")
		os.Exit(1)
	}

	selfPath, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: unable to determine executable path: %v\n", err)
		os.Exit(1)
	}

	updater := service.NewSelfUpdater(Version, selfPath)
	updater.ManifestURL = *manifestURL

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	manifest, newer, err := updater.Check(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
	if !newer {
		fmt.Printf("avari-server-gate %s is up to date (installed: %s)\n", Version, selfPath)
		return
	}

	fmt.Printf("New version available: %s (installed: %s)\n", manifest.Version, Version)
	if strings.TrimSpace(manifest.Notes) != "" {
		fmt.Println()
		fmt.Println(strings.TrimSpace(manifest.Notes))
		fmt.Println()
	}
	if *checkOnly {
		return
	}
	if !*assumeYes {
		fmt.Printf("Replace %s and restart %s? [y/N]: ", selfPath, service.SelfUpdateServiceUnit)
		var answer string
		_, _ = fmt.Scanln(&answer)
		answer = strings.ToLower(strings.TrimSpace(answer))
		if answer != "y" && answer != "yes" && answer != "д" && answer != "да" {
			fmt.Println("Update cancelled.")
			return
		}
	}

	backup, err := updater.Apply(ctx, manifest)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		if backup != "" {
			fmt.Fprintf(os.Stderr, "Previous binary kept at %s\n", backup)
		}
		os.Exit(1)
	}
	fmt.Printf("✓ avari-server-gate updated to %s; previous binary kept at %s\n", manifest.Version, backup)
}

func runSetup(args []string) {
	fs := flag.NewFlagSet("setup", flag.ExitOnError)
	noTUI := fs.Bool("no-tui", false, "Do not launch TUI after setup")
	tokenPath := fs.String("token-file", "/etc/avari-server-gate/token", "Path to token file")
	configPath := fs.String("config-file", "/etc/mita/server_config.json", "Path to config file")
	_ = fs.Parse(args)

	fmt.Println("=== Avari Server Gate Setup ===")

	// 1. Check root privileges
	if os.Geteuid() != 0 && runtime.GOOS == "linux" {
		fmt.Fprintf(os.Stderr, "Error: setup command requires root privileges (sudo avari-server-gate setup)\n")
		os.Exit(1)
	}

	// 2. Preflight verification for Linux: architecture, OS distro, real systemd
	if runtime.GOOS == "linux" {
		if runtime.GOARCH != "amd64" {
			fmt.Fprintf(os.Stderr, "Error: unsupported architecture %s (amd64 required)\n", runtime.GOARCH)
			os.Exit(1)
		}

		distro := ""
		if data, err := os.ReadFile("/etc/os-release"); err == nil {
			lines := strings.Split(string(data), "\n")
			for _, l := range lines {
				if strings.HasPrefix(l, "ID=") {
					distro = strings.Trim(strings.TrimPrefix(l, "ID="), `"`)
				}
			}
		}
		if distro != "ubuntu" && distro != "debian" {
			fmt.Fprintf(os.Stderr, "Error: unsupported distribution %q (Ubuntu 24.04 or Debian 13 required)\n", distro)
			os.Exit(1)
		}

		// Verify real systemd
		if _, err := os.Stat("/run/systemd/system"); err != nil {
			fmt.Fprintf(os.Stderr, "Error: systemd is required but not active (/run/systemd/system missing)\n")
			os.Exit(1)
		}
	}

	// Refuse a conflicting command before modifying the installed binary.
	alias := "/usr/local/bin/asg"
	if destination, err := os.Readlink(alias); err == nil && destination == "/usr/local/bin/avari-server-gate" {
		// Existing alias belongs to this installation.
	} else if _, err := os.Lstat(alias); !os.IsNotExist(err) {
		fmt.Fprintf(os.Stderr, "Error: %s already exists and is not the Avari Server Gate alias\n", alias)
		os.Exit(1)
	}

	// 3. Install binary to /usr/local/bin/avari-server-gate
	selfPath, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: unable to determine executable path: %v\n", err)
		os.Exit(1)
	}
	targetBin := "/usr/local/bin/avari-server-gate"
	if selfPath != targetBin {
		fmt.Printf("Installing binary to %s...\n", targetBin)
		if err := copyBinary(selfPath, targetBin); err != nil {
			fmt.Fprintf(os.Stderr, "Error: failed to copy binary to %s: %v\n", targetBin, err)
			os.Exit(1)
		}
		fmt.Printf("Binary installed to %s successfully\n", targetBin)
	}

	if destination, err := os.Readlink(alias); err == nil && destination == targetBin {
		// The alias already points to this installation.
	} else if _, err := os.Lstat(alias); os.IsNotExist(err) {
		if err := os.Symlink(targetBin, alias); err != nil {
			fmt.Fprintf(os.Stderr, "Error creating asg alias: %v\n", err)
			os.Exit(1)
		}
	} else {
		fmt.Fprintf(os.Stderr, "Error: %s already exists and is not the Avari Server Gate alias\n", alias)
		os.Exit(1)
	}

	// 4. Generate or ensure token exists with 0600 mode and root ownership
	fmt.Printf("Configuring authentication token at %s...\n", *tokenPath)
	_, err = apihttp.GenerateOrReadToken(*tokenPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error configuring token: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("Authentication token configured (permissions 0600, root owned)")

	// 5. Ensure config directory exists with 0755 permissions
	confDir := filepath.Dir(*configPath)
	if err := os.MkdirAll(confDir, 0755); err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to create config directory %s: %v\n", confDir, err)
		os.Exit(1)
	}

	// 6. Install systemd unit (refusing unexpected foreign units)
	unitPath := "/etc/systemd/system/avari-server-gate.service"
	if runtime.GOOS == "linux" {
		if existing, err := os.ReadFile(unitPath); err == nil {
			if !strings.Contains(string(existing), "Description=Avari Server Gate Management Daemon") {
				fmt.Fprintf(os.Stderr, "Error: unexpected foreign unit found at %s. Refusing to overwrite.\n", unitPath)
				os.Exit(1)
			}
		}

		unitContent := fmt.Sprintf(`[Unit]
Description=Avari Server Gate Management Daemon
After=network.target

[Service]
Type=simple
ExecStart=/usr/local/bin/avari-server-gate serve --token-file=%s --config-file=%s
Restart=always
RestartSec=5
User=root
LimitNOFILE=65535
StandardOutput=journal
StandardError=journal

[Install]
WantedBy=multi-user.target
`, *tokenPath, *configPath)

		fmt.Printf("Installing systemd unit at %s...\n", unitPath)
		if err := os.WriteFile(unitPath, []byte(unitContent), 0644); err != nil {
			fmt.Fprintf(os.Stderr, "Error: failed to write systemd unit: %v\n", err)
			os.Exit(1)
		}

		if out, err := exec.Command("systemctl", "daemon-reload").CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "Error: systemctl daemon-reload failed: %v (%s)\n", err, string(out))
			os.Exit(1)
		}
		if out, err := exec.Command("systemctl", "enable", "avari-server-gate").CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "Error: systemctl enable avari-server-gate failed: %v (%s)\n", err, string(out))
			os.Exit(1)
		}
		if out, err := exec.Command("systemctl", "restart", "avari-server-gate").CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "Error: systemctl restart avari-server-gate failed: %v (%s)\n", err, string(out))
			os.Exit(1)
		}

		// Verify service readiness
		time.Sleep(1 * time.Second)
		activeOut, err := exec.Command("systemctl", "is-active", "avari-server-gate").CombinedOutput()
		if err != nil || strings.TrimSpace(string(activeOut)) != "active" {
			fmt.Fprintf(os.Stderr, "Error: avari-server-gate service is not active after start (status: %s)\n", strings.TrimSpace(string(activeOut)))
			os.Exit(1)
		}
		fmt.Println("Systemd service enabled, started, and verified active")
	}

	fmt.Println("Setup completed successfully!")

	if !*noTUI {
		fmt.Println("Launching TUI...")
		runTUI([]string{
			"--token-file=" + *tokenPath,
		})
	}
}

func copyBinary(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}

	tmpDst := dst + ".tmp"
	out, err := os.OpenFile(tmpDst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)
	if err != nil {
		return err
	}
	defer out.Close()

	if _, err := io.Copy(out, in); err != nil {
		_ = os.Remove(tmpDst)
		return err
	}
	_ = out.Close()

	return os.Rename(tmpDst, dst)
}

func loadBreakglassSeeds(ctx context.Context, svc *service.CredentialService, path string) {
	if path == "" || svc == nil {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("Breakglass seed file is unreadable: %v", err)
		}
		return
	}
	var seeds []struct {
		CredentialID string `json:"credential_id"`
		Protocol     string `json:"protocol"`
		Route        string `json:"route"`
		Label        string `json:"label"`
		Username     string `json:"username"`
		ClientIP     string `json:"client_ip"`
		Password     string `json:"password"`
		PrivateKey   string `json:"private_key"`
		PresharedKey string `json:"preshared_key"`
	}
	if err := json.Unmarshal(data, &seeds); err != nil {
		log.Printf("Breakglass seed file is invalid JSON")
		return
	}
	for _, seed := range seeds {
		var label *string
		if seed.Label != "" {
			v := seed.Label
			label = &v
		}
		sec := &service.BreakglassSecret{
			Password:     seed.Password,
			PrivateKey:   seed.PrivateKey,
			PresharedKey: seed.PresharedKey,
		}
		if seed.Password == "" && seed.PrivateKey == "" && seed.PresharedKey == "" {
			sec = nil
		}
		_, err := svc.SeedBreakglass(service.BreakglassSeed{
			CredentialID: seed.CredentialID,
			Protocol:     service.CredentialProtocol(seed.Protocol),
			Route:        service.CredentialRoute(seed.Route),
			Label:        label,
			Spec:         service.CredentialSpec{Username: seed.Username, ClientIP: seed.ClientIP},
			Secret:       sec,
		})
		if err != nil {
			log.Printf("Breakglass seed %s was not applied: %v", seed.CredentialID, err)
		}
	}
	_ = ctx
}

func loadServiceHy2Tokens(svc *service.CredentialService, path string) {
	if path == "" || svc == nil {
		return
	}
	if err := svc.LoadServiceHysteriaTokensFile(path); err != nil {
		log.Printf("Service Hysteria token file was not applied: %v", err)
	}
}

func runServe(args []string) {
	defaultNodeCfg := service.DefaultCredentialNodeConfig()
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	listenAddr := fs.String("listen", "127.0.0.1:9081", "Listen address (loopback only)")
	tokenPath := fs.String("token-file", "/etc/avari-server-gate/token", "Path to token file")
	configPath := fs.String("config-file", "/etc/mita/server_config.json", "Path to server config file")
	credentialsPath := fs.String("credentials-file", service.DefaultCredentialPath, "Path to Gate credential state file")
	usagePath := fs.String("usage-file", service.DefaultUsageStatePath, "Path to durable traffic usage state file")
	nodeDomain := fs.String("node-domain", os.Getenv("AVARI_NODE_DOMAIN"), "Public node domain or IPv4 address used in client profiles")
	hysteriaAuthListen := fs.String("hysteria-auth-listen", "127.0.0.1:8081", "Loopback address for Hysteria 2 HTTP auth endpoint")
	breakglassFile := fs.String("breakglass-file", "/etc/avari-server-gate/breakglass.json", "Optional bootstrap breakglass seed file")
	serviceHy2File := fs.String("service-hy2-file", service.DefaultServiceHysteriaTokensPath, "Optional bootstrap service Hysteria token file")
	qeliAPIURL := fs.String("qeli-api-url", defaultNodeCfg.QeliAPIURL, "Qeli integration API base URL")
	qeliTokenFile := fs.String("qeli-token-file", defaultNodeCfg.QeliTokenFile, "Qeli integration API token file")
	qeliProfile := fs.String("qeli-profile", defaultNodeCfg.QeliProfile, "Default Qeli profile name")
	qeliPort := fs.Int("qeli-port", defaultNodeCfg.QeliPort, "Qeli direct listener port used in exported links")
	trustTunnelDir := fs.String("trusttunnel-dir", defaultNodeCfg.TrustTunnelDir, "TrustTunnel Gate-owned config directory")
	trustTunnelEndpoint := fs.String("trusttunnel-endpoint", defaultNodeCfg.TrustTunnelEndpointBin, "TrustTunnel endpoint binary used for client export")
	trustTunnelPort := fs.Int("trusttunnel-port", defaultNodeCfg.TrustTunnelPort, "TrustTunnel direct listener port used in exported profiles")
	trustTunnelUnit := fs.String("trusttunnel-unit", defaultNodeCfg.TrustTunnelUnit, "TrustTunnel systemd unit restarted on credential changes")
	_ = fs.Parse(args)

	cfgMgr := domain.NewConfigManager(*configPath)
	mitaCtrl := service.NewSystemMitaController()
	installer := service.NewInstallerService(mitaCtrl)
	logsSvc := service.NewLogsService()
	cascadeCtrl := service.NewCascadeController(
		service.NewCascadeStore(service.DefaultCascadeStatePath),
		service.NewSystemCascadeActuator(),
	)
	cascadeCtrl.SetProbe(service.NewSystemCascadeProbe())
	nodeCfg := defaultNodeCfg
	nodeCfg.Domain = strings.TrimSpace(*nodeDomain)
	nodeCfg.QeliAPIURL = strings.TrimSpace(*qeliAPIURL)
	nodeCfg.QeliTokenFile = strings.TrimSpace(*qeliTokenFile)
	nodeCfg.QeliProfile = strings.TrimSpace(*qeliProfile)
	nodeCfg.QeliPort = *qeliPort
	nodeCfg.TrustTunnelDir = strings.TrimSpace(*trustTunnelDir)
	nodeCfg.TrustTunnelEndpointBin = strings.TrimSpace(*trustTunnelEndpoint)
	nodeCfg.TrustTunnelPort = *trustTunnelPort
	nodeCfg.TrustTunnelUnit = strings.TrimSpace(*trustTunnelUnit)
	if err := service.ValidateCredentialNodeDomain(nodeCfg.Domain); err != nil {
		log.Printf("WARNING: client profile export disabled: %v", err)
	}
	credSvc := service.NewCredentialService(
		service.NewCredentialStore(*credentialsPath),
		service.NewSystemCredentialAdapters(nodeCfg, nil),
	)
	hysteriaCtrl := service.NewSystemHysteriaController()
	awgCtrl := service.NewSystemAmneziaWGController()
	vlessCtrl := service.NewSystemVlessController()
	adminSvc := service.NewAdminServiceWithDependencies(service.AdminDependencies{
		ConfigManager:       cfgMgr,
		MitaController:      mitaCtrl,
		Installer:           installer,
		LogsService:         logsSvc,
		HysteriaController:  hysteriaCtrl,
		AmneziaWGController: awgCtrl,
		VlessController:     vlessCtrl,
		CascadeController:   cascadeCtrl,
		CredentialService:   credSvc,
		Version:             Version,
		Commit:              Commit,
	})
	if err := adminSvc.CheckVlessStartupRecovery(); err != nil {
		log.Printf("VLESS recovery is ambiguous; keeping VLESS mutations disabled: %v", err)
	}
	if results, err := cascadeCtrl.RestoreRuntime(context.Background()); err != nil {
		log.Printf("cascade startup restore incomplete: %v", err)
	} else {
		for _, result := range results {
			log.Printf("cascade startup restore: protocol=%s outcome=%s phase=%s", result.Protocol, result.Outcome, result.Phase)
		}
	}
	results, err := cascadeCtrl.Recover(context.Background())
	if err != nil {
		log.Printf("cascade startup recovery incomplete: %v", err)
	}
	for _, result := range results {
		log.Printf("cascade startup recovery: protocol=%s outcome=%s phase=%s", result.Protocol, result.Outcome, result.Phase)
	}
	loadBreakglassSeeds(context.Background(), credSvc, *breakglassFile)
	loadServiceHy2Tokens(credSvc, *serviceHy2File)
	if err := credSvc.SyncAWGCascadeModes(context.Background()); err != nil {
		log.Printf("AWG cascade modes startup sync incomplete: %v", err)
	}

	// Ensure token exists with strict permissions
	_, err = apihttp.GenerateOrReadToken(*tokenPath)
	if err != nil {
		log.Fatalf("Token error: %v", err)
	}

	usageCtl := service.NewUsageCollector(*usagePath, credSvc, nil, nodeCfg)
	hostCollector := hosthealth.NewCollector(hosthealth.Config{
		Units: []string{
			"avari-server-gate.service", "mita.service", "avari-mieru-cascade.service",
			nodeCfg.HysteriaDirectUnit + ".service", nodeCfg.HysteriaCascadeUnit + ".service",
			nodeCfg.HysteriaServiceUnit + ".service", "awg-quick@awg0.service", "awg-quick@awg1.service",
			"avari-awg-guard.service", "avari-nftables.service", "nginx.service", "qeli.service",
			strings.TrimSuffix(nodeCfg.TrustTunnelUnit, ".service") + ".service",
		},
		QeliPort: nodeCfg.QeliPort, TrustTunnelPort: nodeCfg.TrustTunnelPort,
	}, sys.ExecRunner{})
	srv := apihttp.NewServer(apihttp.ServerConfig{
		Addr:          *listenAddr,
		TokenPath:     *tokenPath,
		CredentialSvc: credSvc,
		UsageCtl:      usageCtl,
		SplitObserver: service.NewAWGSplitObserver(),
		HostSample:    hostCollector.Latest,
	}, adminSvc)
	hysteriaAuth := apihttp.NewHysteriaAuthServer(*hysteriaAuthListen, credSvc)

	// Start the server before handling shutdown so an early signal cannot be lost.
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigChan)
	serverDone := make(chan error, 1)
	log.Printf("Starting Avari Server Gate Management Daemon on %s", *listenAddr)
	monitor := service.NewCascadeMonitor(cascadeCtrl)
	monitorCtx, cancelMonitor := context.WithCancel(context.Background())
	defer cancelMonitor()
	go monitor.Run(monitorCtx)
	go hostCollector.Run(monitorCtx)
	repairCtx, cancelRepair := context.WithCancel(context.Background())
	defer cancelRepair()
	go func() {
		ticker := time.NewTicker(service.DefaultAWGCascadeModesRepairInterval)
		defer ticker.Stop()
		for {
			select {
			case <-repairCtx.Done():
				return
			case <-ticker.C:
				ctx, cancel := context.WithTimeout(repairCtx, 10*time.Second)
				if err := credSvc.RepairAWGCascadeModes(ctx); err != nil {
					log.Printf("AWG cascade modes repair incomplete: %v", err)
				}
				cancel()
			}
		}
	}()
	hysteriaDone := make(chan error, 1)
	go func() {
		log.Printf("Starting Gate Hysteria HTTP auth endpoint on %s", *hysteriaAuthListen)
		hysteriaDone <- hysteriaAuth.Start()
	}()
	go func() { serverDone <- srv.Start() }()
	select {
	case err := <-serverDone:
		if err != nil && err != http.ErrServerClosed {
			log.Fatalf("Server failed: %v", err)
		}
	case err := <-hysteriaDone:
		if err != nil && err != http.ErrServerClosed {
			log.Fatalf("Hysteria auth server failed: %v", err)
		}
		log.Fatalf("Hysteria auth server stopped unexpectedly")
	case <-sigChan:
		log.Println("Shutting down management daemon...")
		cancelMonitor()
		cancelRepair()
		// Start may still be preparing its listener. A signal is re-delivered
		// using the default action rather than silently losing the shutdown.
		signal.Stop(sigChan)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		_ = hysteriaAuth.Shutdown(ctx)
		select {
		case <-serverDone:
		case <-ctx.Done():
		}
	}

}

func runTUI(args []string) {
	fs := flag.NewFlagSet("tui", flag.ExitOnError)
	apiURL := fs.String("api-url", "http://127.0.0.1:9081/v1", "Avari Server Gate API URL")
	tokenPath := fs.String("token-file", "/etc/avari-server-gate/token", "Path to token file")
	_ = fs.Parse(args)

	token := os.Getenv("AVARI_SERVER_GATE_TOKEN")
	if token == "" {
		if data, err := os.ReadFile(*tokenPath); err == nil {
			token = strings.TrimSpace(string(data))
		}
	}

	if token == "" {
		fmt.Fprintf(os.Stderr, "Error: unable to read authentication token from %s. Run under sudo/root or set AVARI_SERVER_GATE_TOKEN.\n", *tokenPath)
		os.Exit(1)
	}

	client := apihttp.NewClient(*apiURL, token)
	model := tui.NewModel(client)

	p := tea.NewProgram(model, tea.WithAltScreen())
	if _, err := p.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "TUI error: %v\n", err)
		os.Exit(1)
	}
}
