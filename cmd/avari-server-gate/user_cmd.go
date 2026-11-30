package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"
	"github.com/skip2/go-qrcode"
	"avari-server-gate/internal/domain"
	"avari-server-gate/internal/service"
	apihttp "avari-server-gate/internal/transport/http"
)

func runUser(args []string) {
	if len(args) == 0 {
		printUserUsage()
		os.Exit(1)
	}

	subcommand := args[0]
	subArgs := args[1:]

	switch subcommand {
	case "add":
		runUserAdd(subArgs)
	case "export", "qr", "show":
		runUserExport(subArgs)
	case "list", "ls":
		runUserList(subArgs)
	case "help", "--help", "-h":
		printUserUsage()
	default:
		// If first argument is not a subcommand, assume it might be a username for 'add'
		if !strings.HasPrefix(subcommand, "-") {
			runUserAdd(args)
			return
		}
		fmt.Fprintf(os.Stderr, "Неизвестная подкоманда 'user %s'\n\n", subcommand)
		printUserUsage()
		os.Exit(1)
	}
}

func printUserUsage() {
	fmt.Println(`Управление пользователями Mieru:

Использование:
  avari-server-gate user add <username> [flags]
  avari-server-gate add-user <username> [flags]
  avari-server-gate user export <username> [flags]
  avari-server-gate user list [flags]

Флаги для 'add':
  -p, --password <pass>    Пароль пользователя (если не указан, генерируется автоматически)
  -o, --out <path>         Путь для сохранения файла профиля (по умолчанию: ./mieru-<username>.json)
      --no-save            Не сохранять профиль в файл (только вывод в терминал)
      --no-qr              Не выводить QR-код в терминал
      --host <host>        Внешний IP или домен сервера (по умолчанию автоопределение)
      --port <port>        TCP-порт Mieru (по умолчанию из активной конфигурации)
      --token-file <path>  Путь к файлу токена API (по умолчанию: /etc/avari-server-gate/token)
      --api-url <url>      URL API-демона (по умолчанию: http://127.0.0.1:9081/v1)
      --config-file <path> Путь к файлу конфигурации (по умолчанию: /etc/mita/server_config.json)

Флаги для 'export':
  -p, --password <pass>    Пароль пользователя для сверки с хешем
  -o, --out <path>         Путь для сохранения файла профиля (по умолчанию: ./mieru-<username>.json)
      --bundle             Экспорт мульти-протокольного бандла (Mieru, VLESS Reality, Hysteria 2, AmneziaWG)
      --vless              Экспорт профиля VLESS + Reality
      --protocol <proto>   Протокол для экспорта (mieru, vless, hysteria2, awg)
      --no-save            Не сохранять профиль в файл
      --no-qr              Не выводить QR-код
      --host <host>        Внешний IP или домен сервера
      --port <port>        TCP-порт Mieru
      --token-file <path>  Путь к файлу токена API
      --api-url <url>      URL API-демона

Примеры:
  avari-server-gate user add alex
  avari-server-gate user add alex -p SecretPass123! -o /home/alex/mieru.json
  avari-server-gate user export alex -p SecretPass123!
  avari-server-gate user list`)
}

func sanitizeFilename(name string) string {
	var sb strings.Builder
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			sb.WriteRune(r)
		} else {
			sb.WriteRune('_')
		}
	}
	res := sb.String()
	if res == "" {
		return "user"
	}
	return res
}

func detectServerHost(apiHost string) string {
	if apiHost != "" && apiHost != "127.0.0.1" && apiHost != "0.0.0.0" {
		return apiHost
	}

	// Try querying external IP service with quick timeout
	client := &http.Client{Timeout: 2 * time.Second}
	for _, endpoint := range []string{"https://api.ipify.org", "https://ifconfig.me/ip", "https://icanhazip.com"} {
		resp, err := client.Get(endpoint)
		if err == nil && resp.StatusCode == http.StatusOK {
			buf := make([]byte, 64)
			n, _ := resp.Body.Read(buf)
			resp.Body.Close()
			ipStr := strings.TrimSpace(string(buf[:n]))
			if net.ParseIP(ipStr) != nil {
				return ipStr
			}
		}
	}

	return "127.0.0.1"
}

func extractFlagsAndArgs(args []string) (flags []string, positional []string) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if strings.HasPrefix(arg, "-") {
			flags = append(flags, arg)
			if !strings.Contains(arg, "=") && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				flagName := strings.TrimLeft(arg, "-")
				switch flagName {
				case "p", "password", "o", "out", "host", "port", "token-file", "api-url", "config-file", "protocol":
					flags = append(flags, args[i+1])
					i++
				}
			}
		} else {
			positional = append(positional, arg)
		}
	}
	return flags, positional
}

func runUserAdd(args []string) {
	fs := flag.NewFlagSet("user add", flag.ExitOnError)
	password := fs.String("password", "", "User password")
	fs.StringVar(password, "p", "", "User password (shorthand)")
	outPath := fs.String("out", "", "Output path for profile JSON")
	fs.StringVar(outPath, "o", "", "Output path (shorthand)")
	noSave := fs.Bool("no-save", false, "Do not write profile to file")
	noQR := fs.Bool("no-qr", false, "Do not output terminal QR code")
	hostFlag := fs.String("host", "", "Public server host or IP")
	portFlag := fs.Int("port", 0, "Server port")
	tokenPath := fs.String("token-file", "/etc/avari-server-gate/token", "Token file path")
	apiURL := fs.String("api-url", "http://127.0.0.1:9081/v1", "API URL")
	configPath := fs.String("config-file", "/etc/mita/server_config.json", "Config file path")

	flagArgs, posArgs := extractFlagsAndArgs(args)
	_ = fs.Parse(flagArgs)

	username := ""
	if len(posArgs) > 0 {
		username = posArgs[0]
	}
	if username == "" {
		fmt.Fprintf(os.Stderr, "Ошибка: не указано имя пользователя.\nПример использования: avari-server-gate user add alex\n")
		os.Exit(1)
	}

	rawPass := *password
	generated := false
	if rawPass == "" {
		rawPass = domain.GenerateRandomPassword(16)
		generated = true
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	var serverHost string
	var serverPort int

	// 1. Try via API client first
	token := os.Getenv("AVARI_SERVER_GATE_TOKEN")
	if token == "" {
		if data, err := os.ReadFile(*tokenPath); err == nil {
			token = strings.TrimSpace(string(data))
		}
	}

	apiSuccess := false
	if token != "" {
		client := apihttp.NewClient(*apiURL, token)
		status, err := client.GetStatus(ctx)
		if err == nil {
			if _, addErr := client.AddUser(ctx, username, rawPass); addErr == nil {
				apiSuccess = true
				if status.OS.PublicIP != "" {
					serverHost = status.OS.PublicIP
				}
				if status.Mita.Port > 0 {
					serverPort = status.Mita.Port
				}
			} else {
				fmt.Fprintf(os.Stderr, "Ошибка добавления пользователя через API: %v\n", addErr)
				os.Exit(1)
			}
		}
	}

	// 2. Direct domain fallback if API daemon not running
	if !apiSuccess {
		cfgMgr := domain.NewConfigManager(*configPath)
		mitaCtrl := service.NewSystemMitaController()
		installer := service.NewInstallerService(mitaCtrl)
		logsSvc := service.NewLogsService()
		adminSvc := service.NewAdminService(cfgMgr, mitaCtrl, installer, logsSvc, Version, Commit)

		_, err := adminSvc.AddUser(ctx, username, rawPass, nil, nil)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Ошибка добавления пользователя: %v\n", err)
			os.Exit(1)
		}

		cfg, _ := cfgMgr.LoadConfig()
		if cfg != nil {
			serverPort = cfg.GetPrimaryTCPPort()
		}
	}

	// Finalize host and port
	if *hostFlag != "" {
		serverHost = *hostFlag
	} else {
		serverHost = detectServerHost(serverHost)
	}

	if *portFlag > 0 && *portFlag <= 65535 {
		serverPort = *portFlag
	}
	if serverPort == 0 {
		serverPort = 28443
	}

	profile := &domain.ClientProfile{
		Server:     serverHost,
		ServerPort: serverPort,
		Transport:  "TCP",
		Username:   username,
		Password:   rawPass,
	}

	// Save profile to file
	targetFile := *outPath
	if targetFile == "" {
		targetFile = fmt.Sprintf("./mieru-%s.json", sanitizeFilename(username))
	}

	if !*noSave {
		jsonBytes, err := profile.ToJSON()
		if err != nil {
			fmt.Fprintf(os.Stderr, "Ошибка сериализации профиля: %v\n", err)
			os.Exit(1)
		}
		if err := os.WriteFile(targetFile, jsonBytes, 0600); err != nil {
			fmt.Fprintf(os.Stderr, "Предупреждение: не удалось сохранить файл %s: %v\n", targetFile, err)
		}
	}

	// Output
	fmt.Println("================================================================================")
	fmt.Printf("  ✓ Пользователь Mieru '%s' успешно создан!\n", username)
	fmt.Println("================================================================================")
	fmt.Printf("  Пользователь:     %s\n", username)
	if generated {
		fmt.Printf("  Пароль (авт.):    %s\n", rawPass)
	} else {
		fmt.Printf("  Пароль:           %s\n", rawPass)
	}
	fmt.Printf("  Сервер:           %s:%d\n", serverHost, serverPort)
	fmt.Printf("  Транспорт:        TCP\n")
	if !*noSave {
		absPath, _ := filepath.Abs(targetFile)
		fmt.Printf("  Файл профиля:     %s (права 0600)\n", absPath)
	}
	fmt.Println("================================================================================")
	fmt.Println("JSON-профиль клиента (для AvariGate / Sing-box / Mieru):")
	jsonOut, _ := profile.ToJSON()
	fmt.Println(string(jsonOut))
	fmt.Println("================================================================================")

	if !*noQR {
		qrStr, err := profile.GenerateQR(false)
		if err == nil {
			fmt.Println("QR-код для импорта конфигурации (мобильный клиент):")
			fmt.Println(qrStr)
			fmt.Println("================================================================================")
		}
	}
}

func runUserExport(args []string) {
	fs := flag.NewFlagSet("user export", flag.ExitOnError)
	bundleFlag := fs.Bool("bundle", false, "Export unified multi-protocol bundle")
	vlessFlag := fs.Bool("vless", false, "Export VLESS Reality profile")
	protocolFlag := fs.String("protocol", "", "Protocol to export (mieru, vless, hysteria2, awg)")
	password := fs.String("password", "", "User password")
	fs.StringVar(password, "p", "", "User password (shorthand)")
	outPath := fs.String("out", "", "Output path for profile JSON")
	fs.StringVar(outPath, "o", "", "Output path (shorthand)")
	noSave := fs.Bool("no-save", false, "Do not write profile to file")
	noQR := fs.Bool("no-qr", false, "Do not output terminal QR code")
	hostFlag := fs.String("host", "", "Public server host or IP")
	portFlag := fs.Int("port", 0, "Server port")
	tokenPath := fs.String("token-file", "/etc/avari-server-gate/token", "Token file path")
	apiURL := fs.String("api-url", "http://127.0.0.1:9081/v1", "API URL")
	configPath := fs.String("config-file", "/etc/mita/server_config.json", "Config file path")

	flagArgs, posArgs := extractFlagsAndArgs(args)
	_ = fs.Parse(flagArgs)

	username := ""
	if len(posArgs) > 0 {
		username = posArgs[0]
	}
	if username == "" {
		fmt.Fprintf(os.Stderr, "Ошибка: укажите имя пользователя.\nПример: avari-server-gate user export alex\n")
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	token := os.Getenv("AVARI_SERVER_GATE_TOKEN")
	if token == "" {
		if data, err := os.ReadFile(*tokenPath); err == nil {
			token = strings.TrimSpace(string(data))
		}
	}

	// Direct VLESS + Reality export
	if *vlessFlag || strings.EqualFold(*protocolFlag, "vless") {
		host := *hostFlag
		if host == "" {
			host = detectServerHost("")
		}
		var vlessExp *service.VlessClientExport
		if token != "" {
			client := apihttp.NewClient(*apiURL, token)
			exp, err := client.ExportVless(ctx, username, host)
			if err == nil {
				vlessExp = exp
			}
		}
		if vlessExp == nil {
			ctrl := service.NewSystemVlessController()
			exp, err := ctrl.ExportClient(username, host)
			if err == nil {
				vlessExp = exp
			}
		}
		if vlessExp != nil {
			targetFile := *outPath
			if targetFile == "" {
				targetFile = fmt.Sprintf("./vless-%s.json", sanitizeFilename(username))
			}
			if !*noSave {
				_ = os.WriteFile(targetFile, []byte(vlessExp.ConfigJSON), 0600)
			}
			fmt.Println("================================================================================")
			fmt.Printf("  Профиль пользователя VLESS + Reality: %s\n", username)
			fmt.Println("================================================================================")
			fmt.Printf("  Сервер:       %s:%d\n", vlessExp.ServerHost, vlessExp.Port)
			fmt.Printf("  UUID:         %s\n", vlessExp.UUID)
			fmt.Printf("  SNI:          %s\n", vlessExp.SNI)
			fmt.Printf("  Public Key:   %s\n", vlessExp.PublicKey)
			if !*noSave {
				absPath, _ := filepath.Abs(targetFile)
				fmt.Printf("  Сохранён в:   %s (права 0600)\n", absPath)
			}
			fmt.Println("================================================================================")
			fmt.Println("Ссылка подключения (vless://):")
			fmt.Println(vlessExp.URI)
			fmt.Println("================================================================================")
			fmt.Println("JSON-профиль клиента:")
			fmt.Println(vlessExp.ConfigJSON)
			fmt.Println("================================================================================")
			if !*noQR {
				qr, err := qrcode.New(vlessExp.URI, qrcode.Medium)
				if err == nil {
					fmt.Println("QR-код для импорта конфигурации VLESS:")
					fmt.Println(qr.ToSmallString(false))
					fmt.Println("================================================================================")
				}
			}
			return
		}
		fmt.Fprintf(os.Stderr, "Ошибка: не удалось экспортировать профиль VLESS. Убедитесь, что VLESS установлен и настроен.\n")
		os.Exit(1)
	}

	rawPass := *password
	if rawPass == "" {
		fmt.Printf("Введите пароль пользователя %s: ", username)
		bytePass, err := term.ReadPassword(int(syscall.Stdin))
		fmt.Println()
		if err != nil {
			fmt.Fprintf(os.Stderr, "Ошибка ввода пароля: %v\n", err)
			os.Exit(1)
		}
		rawPass = strings.TrimSpace(string(bytePass))
		if rawPass == "" {
			fmt.Fprintf(os.Stderr, "Ошибка: пароль не может быть пустым.\n")
			os.Exit(1)
		}
	}

	var profile *domain.ClientProfile

	if token != "" {
		client := apihttp.NewClient(*apiURL, token)
		if *bundleFlag {
			b, err := client.ExportBundle(ctx, username, rawPass, *hostFlag, *portFlag)
			if err == nil && b != nil {
				targetFile := *outPath
				if targetFile == "" {
					targetFile = fmt.Sprintf("./mieru-%s-bundle.json", sanitizeFilename(username))
				}
				if !*noSave {
					jsonBytes, err := b.ToJSON()
					if err == nil {
						_ = os.WriteFile(targetFile, jsonBytes, 0600)
					}
				}
				fmt.Println("================================================================================")
				fmt.Printf("  Мульти-протокольный бандл пользователя: %s\n", username)
				fmt.Printf("  Включено протоколов: %d\n", len(b.Profiles))
				if !*noSave {
					absPath, _ := filepath.Abs(targetFile)
					fmt.Printf("  Сохранён в:   %s (права 0600)\n", absPath)
				}
				fmt.Println("================================================================================")
				jsonOut, _ := b.ToJSON()
				fmt.Println(string(jsonOut))
				fmt.Println("================================================================================")
				if !*noQR {
					qrStr, err := b.GenerateQR(false)
					if err == nil {
						fmt.Println("QR-код для подключения (все протоколы):")
						fmt.Println(qrStr)
						fmt.Println("================================================================================")
					}
				}
				return
			}
		}
		p, err := client.ExportProfile(ctx, username, rawPass, *hostFlag, *portFlag)
		if err == nil {
			profile = p
		}
	}

	if profile == nil {
		cfgMgr := domain.NewConfigManager(*configPath)
		rc, err := cfgMgr.LoadConfig()
		if err != nil {
			fmt.Fprintf(os.Stderr, "Ошибка чтения конфигурации: %v\n", err)
			os.Exit(1)
		}
		p, err := rc.ExportProfile(username, rawPass, *hostFlag, *portFlag)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Ошибка экспорта: %v\n", err)
			os.Exit(1)
		}
		profile = p
	}

	if profile.Server == "" || profile.Server == "127.0.0.1" {
		profile.Server = detectServerHost(profile.Server)
	}

	targetFile := *outPath
	if targetFile == "" {
		targetFile = fmt.Sprintf("./mieru-%s.json", sanitizeFilename(username))
	}

	if !*noSave {
		jsonBytes, err := profile.ToJSON()
		if err != nil {
			fmt.Fprintf(os.Stderr, "Ошибка сериализации: %v\n", err)
			os.Exit(1)
		}
		_ = os.WriteFile(targetFile, jsonBytes, 0600)
	}

	fmt.Println("================================================================================")
	fmt.Printf("  Профиль пользователя Mieru: %s\n", username)
	fmt.Println("================================================================================")
	fmt.Printf("  Сервер:       %s:%d\n", profile.Server, profile.ServerPort)
	fmt.Printf("  Транспорт:    %s\n", profile.Transport)
	if !*noSave {
		absPath, _ := filepath.Abs(targetFile)
		fmt.Printf("  Сохранён в:   %s (права 0600)\n", absPath)
	}
	fmt.Println("================================================================================")
	jsonOut, _ := profile.ToJSON()
	fmt.Println(string(jsonOut))
	fmt.Println("================================================================================")

	if !*noQR {
		qrStr, err := profile.GenerateQR(false)
		if err == nil {
			fmt.Println("QR-код для подключения:")
			fmt.Println(qrStr)
			fmt.Println("================================================================================")
		}
	}
}

func runUserList(args []string) {
	fs := flag.NewFlagSet("user list", flag.ExitOnError)
	tokenPath := fs.String("token-file", "/etc/avari-server-gate/token", "Token file path")
	apiURL := fs.String("api-url", "http://127.0.0.1:9081/v1", "API URL")
	configPath := fs.String("config-file", "/etc/mita/server_config.json", "Config file path")
	_ = fs.Parse(args)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var users []domain.UserSummary

	token := os.Getenv("AVARI_SERVER_GATE_TOKEN")
	if token == "" {
		if data, err := os.ReadFile(*tokenPath); err == nil {
			token = strings.TrimSpace(string(data))
		}
	}

	if token != "" {
		client := apihttp.NewClient(*apiURL, token)
		u, err := client.ListUsers(ctx)
		if err == nil {
			users = u
		}
	}

	if users == nil {
		cfgMgr := domain.NewConfigManager(*configPath)
		rc, err := cfgMgr.LoadConfig()
		if err == nil && rc != nil {
			users = rc.ListUsers()
		}
	}

	fmt.Printf("Зарегистрированные пользователи Mieru (%d):\n", len(users))
	for i, u := range users {
		fmt.Printf("  %d. %s\n", i+1, u.Name)
	}
}
