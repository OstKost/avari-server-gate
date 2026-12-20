package tui

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"avari-server-gate/internal/domain"
	"avari-server-gate/internal/service"
	apihttp "avari-server-gate/internal/transport/http"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

type Screen int

const (
	ScreenDashboard Screen = iota
	ScreenWizard
	ScreenPort
	ScreenUsers
	ScreenAddUser
	ScreenResetPass
	ScreenDeleteUser
	ScreenService
	ScreenLogs
	ScreenExport
	ScreenInstallProtocols
	ScreenHysteria
	ScreenAmneziaWG
	ScreenOverview
)

type statusMsg struct {
	status *service.StatusResult
	err    error
}

type configMsg struct {
	config *service.ConfigResult
	err    error
}

type usersMsg struct {
	users []domain.UserSummary
	err   error
}

type previewMsg struct {
	preview *service.PreviewResult
	err     error
}

type actionResultMsg struct {
	message    string
	warning    string
	err        error
	refreshAWG bool
}

type logsMsg struct {
	lines []string
	err   error
}

type hysteriaConfigMsg struct {
	cfg *service.HysteriaConfig
	err error
}

type hysteriaExportMsg struct {
	export *service.HysteriaClientExport
	err    error
}

type awgStatusMsg struct {
	status *service.AmneziaWGStatus
	err    error
}

type awgClientsMsg struct {
	clients []string
	err     error
}

type awgClientDetailMsg struct {
	client *service.AmneziaWGClient
	err    error
}

type userProfileExportedMsg struct {
	profile  *domain.ClientProfile
	qrStr    string
	savePath string
}

type Model struct {
	client         *apihttp.Client
	screen         Screen
	previousScreen Screen
	width          int
	height         int

	menuIndex int
	menuItems []string

	status       *service.StatusResult
	config       *service.ConfigResult
	users        []domain.UserSummary
	selectedUser int
	logs         []string

	// Inputs
	input1       textinput.Model
	input2       textinput.Model
	input3       textinput.Model
	confirmInput textinput.Model
	activeInput  int

	// Wizard state
	wizardStep int
	wizardIP   string
	wizardPort int
	wizardUser string
	wizardPass string

	// Preview / Diff state
	previewData *service.PreviewResult

	// User Profile & QR export state
	exportedProfile *domain.ClientProfile
	exportedQR      string
	exportedPath    string
	exportStep      int // 0: enter password/save path, 1: show profile & QR

	// Protocol states
	selectedService   int // 0: Mita, 1: Hysteria 2, 2: AmneziaWG
	selectedInstall   int // 0: Mita, 1: Hysteria 2, 2: AmneziaWG
	hysteriaStep      int // 0: menu, 1: port, 2: pass, 3: sni, 4: export
	hysteriaPort      int
	hysteriaPass      string
	hysteriaSNI       string
	hysteriaConfig    *service.HysteriaConfig
	hysteriaExport    *service.HysteriaClientExport
	awgStep           int // 0: menu, 1: add client, 2: view client
	awgPort           int
	awgProtocol       string
	awgStatus         *service.AmneziaWGStatus
	awgClients        []string
	selectedAWGClient int
	awgClientDetail   *service.AmneziaWGClient

	infoMessage    string
	warningMessage string
	errorMessage   string
	isLoading      bool
}

func NewModel(client *apihttp.Client) Model {
	t1 := textinput.New()
	t1.Focus()

	t2 := textinput.New()
	t3 := textinput.New()

	conf := textinput.New()
	conf.Placeholder = "y/N"

	m := Model{
		client: client,
		screen: ScreenDashboard,
		menuItems: []string{
			"1. Детальный обзор и состояние (System Overview)",
			"2. Мастер первичной настройки Mieru (Setup Wizard)",
			"3. Управление портом TCP Mieru (Port Management)",
			"4. Управление пользователями и профилями Mieru (User & Profile Management)",
			"5. Управление службами (Service Control)",
			"6. Журнал событий (Logs)",
			"7. Установка протоколов (Install Protocols: Mieru, Hysteria 2, AmneziaWG)",
			"8. Настройка Hysteria 2 (Hysteria 2 Setup & Export)",
			"9. Настройка AmneziaWG (AmneziaWG Setup & Clients)",
			"q. Выход (Exit)",
		},
		input1:       t1,
		input2:       t2,
		input3:       t3,
		confirmInput: conf,
	}
	return m
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(
		m.fetchStatusCmd(),
		m.fetchConfigCmd(),
		m.fetchUsersCmd(),
	)
}

func (m Model) fetchStatusCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		status, err := m.client.GetStatus(ctx)
		return statusMsg{status: status, err: err}
	}
}

func (m Model) fetchConfigCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		cfg, err := m.client.GetConfig(ctx)
		return configMsg{config: cfg, err: err}
	}
}

func (m Model) fetchUsersCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		users, err := m.client.ListUsers(ctx)
		return usersMsg{users: users, err: err}
	}
}

func (m Model) fetchLogsCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		lines, err := m.client.GetLogs(ctx, 100)
		return logsMsg{lines: lines, err: err}
	}
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case statusMsg:
		m.isLoading = false
		if msg.err != nil {
			m.errorMessage = fmt.Sprintf("Ошибка получения статуса: %v", msg.err)
		} else {
			m.status = msg.status
		}
		return m, nil

	case configMsg:
		m.isLoading = false
		if msg.err != nil {
			m.errorMessage = fmt.Sprintf("Ошибка получения конфигурации: %v", msg.err)
		} else {
			m.config = msg.config
		}
		return m, nil

	case usersMsg:
		m.isLoading = false
		if msg.err != nil {
			m.errorMessage = fmt.Sprintf("Ошибка получения пользователей: %v", msg.err)
		} else {
			m.users = msg.users
		}
		return m, nil

	case logsMsg:
		m.isLoading = false
		if msg.err != nil {
			m.errorMessage = fmt.Sprintf("Ошибка получения логов: %v", msg.err)
		} else {
			m.logs = msg.lines
		}
		return m, nil

	case previewMsg:
		m.isLoading = false
		if msg.err != nil {
			m.errorMessage = fmt.Sprintf("Ошибка предпросмотра: %v", msg.err)
		} else {
			m.previewData = msg.preview
		}
		return m, nil

	case hysteriaConfigMsg:
		m.isLoading = false
		if msg.err != nil {
			m.errorMessage = fmt.Sprintf("Ошибка Hysteria 2: %v", msg.err)
		} else {
			m.hysteriaConfig = msg.cfg
			if msg.cfg != nil {
				m.hysteriaPort = msg.cfg.Port
				m.hysteriaPass = msg.cfg.Password
				m.hysteriaSNI = msg.cfg.MasqueradeURL
			}
		}
		return m, nil

	case hysteriaExportMsg:
		m.isLoading = false
		if msg.err != nil {
			m.errorMessage = fmt.Sprintf("Ошибка экспорта Hysteria 2: %v", msg.err)
		} else {
			m.hysteriaExport = msg.export
		}
		return m, nil

	case awgStatusMsg:
		m.isLoading = false
		if msg.err != nil {
			m.errorMessage = fmt.Sprintf("Ошибка AmneziaWG: %v", msg.err)
		} else {
			m.awgStatus = msg.status
		}
		return m, nil

	case awgClientsMsg:
		m.isLoading = false
		if msg.err != nil {
			m.errorMessage = fmt.Sprintf("Ошибка списка клиентов AmneziaWG: %v", msg.err)
		} else {
			m.awgClients = msg.clients
		}
		return m, nil

	case awgClientDetailMsg:
		m.isLoading = false
		if msg.err != nil {
			m.errorMessage = fmt.Sprintf("Ошибка клиента AmneziaWG: %v", msg.err)
		} else {
			m.awgClientDetail = msg.client
		}
		return m, nil

	case actionResultMsg:
		m.isLoading = false
		if msg.refreshAWG {
			cmds = append(cmds, m.fetchAmneziaWGStatusCmd(), m.fetchAmneziaWGClientsCmd())
		}
		if msg.err != nil {
			m.errorMessage = fmt.Sprintf("Ошибка выполнения: %v", msg.err)
			m.warningMessage = ""
			m.infoMessage = ""
		} else if msg.warning != "" {
			m.warningMessage = msg.warning
			m.errorMessage = ""
			m.infoMessage = ""
			cmds = append(cmds, m.fetchStatusCmd(), m.fetchConfigCmd(), m.fetchUsersCmd())
		} else {
			m.infoMessage = msg.message
			m.warningMessage = ""
			m.errorMessage = ""
			// Refresh
			cmds = append(cmds, m.fetchStatusCmd(), m.fetchConfigCmd(), m.fetchUsersCmd())
		}
		return m, tea.Batch(cmds...)

	case userProfileExportedMsg:
		m.isLoading = false
		m.exportedProfile = msg.profile
		m.exportedQR = msg.qrStr
		m.exportedPath = msg.savePath
		m.exportStep = 1
		m.screen = ScreenExport
		m.errorMessage = ""
		m.infoMessage = fmt.Sprintf("Профиль успешно выгружен в %s (права 0600)!", msg.savePath)
		return m, nil

	case tea.KeyMsg:
		// Global exit on Ctrl+C
		if msg.Type == tea.KeyCtrlC {
			return m, tea.Quit
		}

		// Handle screens
		switch m.screen {
		case ScreenDashboard:
			return m.handleDashboardKeys(msg)
		case ScreenWizard:
			return m.handleWizardKeys(msg)
		case ScreenPort:
			return m.handlePortKeys(msg)
		case ScreenUsers:
			return m.handleUsersKeys(msg)
		case ScreenAddUser:
			return m.handleAddUserKeys(msg)
		case ScreenResetPass:
			return m.handleResetPassKeys(msg)
		case ScreenDeleteUser:
			return m.handleDeleteUserKeys(msg)
		case ScreenService:
			return m.handleServiceKeys(msg)
		case ScreenLogs:
			return m.handleLogsKeys(msg)
		case ScreenExport:
			return m.handleExportKeys(msg)
		case ScreenInstallProtocols:
			return m.handleInstallProtocolsKeys(msg)
		case ScreenHysteria:
			return m.handleHysteriaKeys(msg)
		case ScreenAmneziaWG:
			return m.handleAmneziaWGKeys(msg)
		case ScreenOverview:
			return m.handleOverviewKeys(msg)
		}
	}

	return m, nil
}

func (m Model) handleDashboardKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q", "Q", "esc":
		return m, tea.Quit
	case "up", "k":
		if m.menuIndex > 0 {
			m.menuIndex--
		}
	case "down", "j":
		if m.menuIndex < len(m.menuItems)-1 {
			m.menuIndex++
		}
	case "1":
		m.menuIndex = 0
		return m.startOverviewScreen()
	case "r", "R":
		m.isLoading = true
		m.infoMessage = fmt.Sprintf("Обновление данных сервера (%s)...", time.Now().Format("15:04:05"))
		return m, tea.Batch(m.fetchStatusCmd(), m.fetchConfigCmd(), m.fetchUsersCmd(), m.fetchAmneziaWGClientsCmd())
	case "2":
		m.menuIndex = 1
		return m.startWizard()
	case "3":
		m.menuIndex = 2
		return m.startPortScreen()
	case "4":
		m.menuIndex = 3
		return m.startUsersScreen()
	case "5":
		m.menuIndex = 4
		m.screen = ScreenService
		return m, m.fetchStatusCmd()
	case "6":
		m.menuIndex = 5
		m.screen = ScreenLogs
		return m, m.fetchLogsCmd()
	case "7":
		m.menuIndex = 6
		m.screen = ScreenInstallProtocols
		return m, m.fetchStatusCmd()
	case "8":
		m.menuIndex = 7
		return m.startHysteriaScreen()
	case "9", "0":
		m.menuIndex = 8
		return m.startAmneziaWGScreen()
	case "enter":
		switch m.menuIndex {
		case 0: // Overview
			return m.startOverviewScreen()
		case 1:
			return m.startWizard()
		case 2:
			return m.startPortScreen()
		case 3:
			return m.startUsersScreen()
		case 4:
			m.screen = ScreenService
			return m, m.fetchStatusCmd()
		case 5:
			m.screen = ScreenLogs
			return m, m.fetchLogsCmd()
		case 6:
			m.screen = ScreenInstallProtocols
			return m, m.fetchStatusCmd()
		case 7:
			return m.startHysteriaScreen()
		case 8:
			return m.startAmneziaWGScreen()
		case 9:
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m Model) startPortScreen() (tea.Model, tea.Cmd) {
	m.screen = ScreenPort
	m.input1.Reset()
	currentPort := 28443
	if m.config != nil {
		for _, bAny := range m.config.PortBindings {
			if bMap, ok := bAny.(map[string]any); ok {
				if proto, ok := bMap["protocol"].(string); ok && strings.EqualFold(proto, "TCP") {
					if pFloat, ok := bMap["port"].(float64); ok {
						currentPort = int(pFloat)
					}
				}
			}
		}
	}
	m.input1.SetValue(strconv.Itoa(currentPort))
	m.input1.Placeholder = "Новый TCP порт"
	m.input1.Focus()
	m.previewData = nil
	m.infoMessage = ""
	m.errorMessage = ""
	return m, nil
}

func (m Model) handlePortKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.Type == tea.KeyEsc {
		m.screen = ScreenDashboard
		return m, nil
	}

	if m.previewData == nil {
		if msg.Type == tea.KeyEnter {
			val := strings.TrimSpace(m.input1.Value())
			p, err := strconv.Atoi(val)
			if err != nil || p < 1 || p > 65535 {
				m.errorMessage = "Некорректный номер порта (1..65535)"
				return m, nil
			}
			// Preview change
			return m, func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				patch := map[string]any{
					"portBindings": []any{map[string]any{"port": float64(p), "protocol": "TCP"}},
				}
				prev, err := m.client.PreviewConfig(ctx, patch)
				return previewMsg{preview: prev, err: err}
			}
		}
		var cmd tea.Cmd
		m.input1, cmd = m.input1.Update(msg)
		return m, cmd
	}

	// Confirm preview and apply
	if msg.Type == tea.KeyEnter {
		m.isLoading = true
		val := strings.TrimSpace(m.input1.Value())
		p, _ := strconv.Atoi(val)
		baseRev := ""
		if m.config != nil {
			baseRev = m.config.Revision
		}

		return m, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			patch := map[string]any{
				"portBindings": []any{map[string]any{"port": float64(p), "protocol": "TCP"}},
			}
			res, err := m.client.ApplyConfig(ctx, baseRev, patch)
			if err != nil {
				return actionResultMsg{err: err}
			}
			return actionResultMsg{message: fmt.Sprintf("Порт TCP успешно изменён на %d! Ревизия: %s", p, res.Revision)}
		}
	}

	return m, nil
}

func (m Model) handleServiceKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.screen = ScreenDashboard
		return m, nil
	case "m", "M":
		m.selectedService = 0
		return m, nil
	case "h", "H":
		m.selectedService = 1
		return m, nil
	case "w", "W":
		m.selectedService = 2
		return m, nil
	case "up", "down", "tab":
		m.selectedService = (m.selectedService + 1) % 3
		return m, nil
	case "1", "s", "S": // Start selected service
		m.isLoading = true
		svcIdx := m.selectedService
		return m, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			switch svcIdx {
			case 1:
				err := m.client.ControlHysteria(ctx, "start")
				if err != nil {
					return actionResultMsg{err: err}
				}
				return actionResultMsg{message: "Служба Hysteria 2 успешно запущена"}
			case 2:
				err := m.client.ControlAmneziaWG(ctx, "start")
				if err != nil {
					return actionResultMsg{err: err}
				}
				return actionResultMsg{message: "Служба AmneziaWG (awg-quick@awg0) успешно запущена"}
			default:
				res, err := m.client.ControlService(ctx, "start")
				if err != nil {
					return actionResultMsg{err: err}
				}
				return actionResultMsg{message: res.Message}
			}
		}
	case "2", "t", "T": // Stop selected service
		m.isLoading = true
		svcIdx := m.selectedService
		return m, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			switch svcIdx {
			case 1:
				err := m.client.ControlHysteria(ctx, "stop")
				if err != nil {
					return actionResultMsg{err: err}
				}
				return actionResultMsg{message: "Служба Hysteria 2 остановлена"}
			case 2:
				err := m.client.ControlAmneziaWG(ctx, "stop")
				if err != nil {
					return actionResultMsg{err: err}
				}
				return actionResultMsg{message: "Служба AmneziaWG остановлена"}
			default:
				res, err := m.client.ControlService(ctx, "stop")
				if err != nil {
					return actionResultMsg{err: err}
				}
				return actionResultMsg{message: res.Message}
			}
		}
	case "3", "r", "R": // Restart selected service
		m.isLoading = true
		svcIdx := m.selectedService
		return m, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			switch svcIdx {
			case 1:
				err := m.client.ControlHysteria(ctx, "restart")
				if err != nil {
					return actionResultMsg{err: err}
				}
				return actionResultMsg{message: "Служба Hysteria 2 успешно перезапущена"}
			case 2:
				err := m.client.ControlAmneziaWG(ctx, "restart")
				if err != nil {
					return actionResultMsg{err: err}
				}
				return actionResultMsg{message: "Служба AmneziaWG перезапущена"}
			default:
				res, err := m.client.ControlService(ctx, "restart")
				if err != nil {
					return actionResultMsg{err: err}
				}
				return actionResultMsg{message: res.Message}
			}
		}
	}
	return m, nil
}

func (m Model) handleLogsKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.Type == tea.KeyEsc || msg.String() == "q" {
		m.screen = ScreenDashboard
		return m, nil
	}
	if msg.String() == "r" {
		return m, m.fetchLogsCmd()
	}
	return m, nil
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

func (m Model) startUserProfileScreen() (tea.Model, tea.Cmd) {
	user := ""
	if len(m.users) > 0 && m.selectedUser < len(m.users) {
		user = m.users[m.selectedUser].Name
	}
	m.screen = ScreenExport
	m.exportStep = 0
	m.exportedProfile = nil
	m.exportedQR = ""
	m.exportedPath = ""

	m.input1.Reset()
	m.input1.SetValue(user)

	m.input2.Reset()
	m.input2.Placeholder = "Пароль пользователя (для сверки с хешем)"
	m.input2.EchoMode = textinput.EchoPassword
	m.input2.Focus()

	defaultFilename := fmt.Sprintf("./mieru-%s.json", sanitizeFilename(user))
	m.input3.Reset()
	m.input3.SetValue(defaultFilename)
	m.input3.Placeholder = "Путь сохранения (0600)"

	m.activeInput = 1
	m.infoMessage = ""
	m.errorMessage = ""
	return m, nil
}

func (m Model) startExportScreen() (tea.Model, tea.Cmd) {
	return m.startUserProfileScreen()
}

func (m Model) handleExportKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.exportStep == 1 {
		switch msg.String() {
		case "esc", "enter", "q", "backspace":
			m.screen = ScreenUsers
			m.exportStep = 0
			m.infoMessage = ""
			m.errorMessage = ""
			return m, m.fetchUsersCmd()
		}
		return m, nil
	}

	if msg.Type == tea.KeyEsc {
		m.screen = ScreenUsers
		return m, nil
	}
	if msg.Type == tea.KeyTab {
		if m.activeInput == 1 {
			m.activeInput = 2
			m.input2.Blur()
			m.input3.Focus()
		} else {
			m.activeInput = 1
			m.input3.Blur()
			m.input2.Focus()
		}
		return m, nil
	}
	if msg.Type == tea.KeyEnter {
		user := ""
		if len(m.users) > m.selectedUser {
			user = m.users[m.selectedUser].Name
		} else {
			user = strings.TrimSpace(m.input1.Value())
		}
		pass := m.input2.Value()
		savePath := strings.TrimSpace(m.input3.Value())
		if savePath == "" {
			savePath = fmt.Sprintf("./mieru-%s.json", sanitizeFilename(user))
		}
		if user == "" || pass == "" {
			m.errorMessage = "Пароль обязателен для проверки и генерации профиля"
			return m, nil
		}

		m.isLoading = true
		return m, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			profile, err := m.client.ExportProfile(ctx, user, pass, "", 0)
			if err != nil {
				return actionResultMsg{err: err}
			}
			jsonData, err := profile.ToJSON()
			if err != nil {
				return actionResultMsg{err: err}
			}
			if err := os.WriteFile(savePath, jsonData, 0600); err != nil {
				return actionResultMsg{err: fmt.Errorf("ошибка записи в файл %s: %w", savePath, err)}
			}
			qrStr, _ := profile.GenerateQR(false)
			return userProfileExportedMsg{
				profile:  profile,
				qrStr:    qrStr,
				savePath: savePath,
			}
		}
	}

	var cmd tea.Cmd
	if m.activeInput == 1 {
		m.input2, cmd = m.input2.Update(msg)
	} else {
		m.input3, cmd = m.input3.Update(msg)
	}
	return m, cmd
}

func (m Model) startHysteriaScreen() (tea.Model, tea.Cmd) {
	m.screen = ScreenHysteria
	m.hysteriaStep = 0
	m.infoMessage = ""
	m.errorMessage = ""
	return m, tea.Batch(m.fetchStatusCmd(), m.fetchHysteriaConfigCmd())
}

func (m Model) startAmneziaWGScreen() (tea.Model, tea.Cmd) {
	m.screen = ScreenAmneziaWG
	m.awgStep = 0
	m.selectedAWGClient = 0
	m.infoMessage = ""
	m.warningMessage = ""
	m.errorMessage = ""
	return m, tea.Batch(m.fetchStatusCmd(), m.fetchAmneziaWGStatusCmd(), m.fetchAmneziaWGClientsCmd())
}

func awgInstallResultMsg(res *service.AmneziaWGInstallResult, err error) actionResultMsg {
	if err != nil {
		return actionResultMsg{err: err, refreshAWG: true}
	}
	if res == nil {
		return actionResultMsg{warning: "Состояние установки AmneziaWG недоступно", refreshAWG: true}
	}
	if res.RebootRequired || res.Phase == service.AWGInstallPhasePausedRebootRequired {
		text := res.Message
		if res.NextAction != "" {
			text += " " + res.NextAction
		}
		return actionResultMsg{warning: text, refreshAWG: true}
	}
	if !res.Success {
		return actionResultMsg{warning: res.Message, refreshAWG: true}
	}
	return actionResultMsg{message: res.Message, refreshAWG: true}
}

func (m Model) handleInstallProtocolsKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.Type == tea.KeyEsc {
		m.screen = ScreenDashboard
		return m, nil
	}
	switch msg.String() {
	case "1": // Install Mieru
		m.isLoading = true
		m.screen = ScreenDashboard
		return m, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
			defer cancel()
			ver, err := m.client.InstallMita(ctx, "")
			if err != nil {
				return actionResultMsg{err: err}
			}
			return actionResultMsg{message: fmt.Sprintf("Mieru (mita %s) успешно установлен!", ver)}
		}
	case "2": // Install Hysteria 2
		m.isLoading = true
		m.screen = ScreenDashboard
		return m, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
			defer cancel()
			ver, err := m.client.InstallHysteria(ctx, "")
			if err != nil {
				return actionResultMsg{err: err}
			}
			return actionResultMsg{message: fmt.Sprintf("Hysteria 2 (%s) успешно установлена!", ver)}
		}
	case "3": // Install AmneziaWG
		m.isLoading = true
		m.screen = ScreenDashboard
		return m, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), service.DefaultAWGInstallTimeout+time.Minute)
			defer cancel()
			res, err := m.client.InstallAmneziaWG(ctx, 51820, "3.1")
			return awgInstallResultMsg(res, err)
		}
	case "4": // Install VLESS + Reality
		m.isLoading = true
		m.screen = ScreenDashboard
		return m, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
			defer cancel()
			message, err := m.client.InstallVless(ctx)
			if err != nil {
				return actionResultMsg{err: err}
			}
			return actionResultMsg{message: message}
		}

	}
	return m, nil
}

func (m Model) handleHysteriaKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.Type == tea.KeyEsc {
		if m.hysteriaStep != 0 {
			m.hysteriaStep = 0
			return m, nil
		}
		m.screen = ScreenDashboard
		return m, nil
	}

	switch m.hysteriaStep {
	case 1: // Port input
		if msg.Type == tea.KeyEnter {
			val := strings.TrimSpace(m.input1.Value())
			p, err := strconv.Atoi(val)
			if err != nil || p < 1 || p > 65535 {
				m.errorMessage = "Некорректный UDP-порт (1..65535)"
				return m, nil
			}
			m.hysteriaPort = p
			m.hysteriaStep = 2
			m.input2.Reset()
			m.input2.Placeholder = "Пароль (мин. 6 символов)"
			m.input2.EchoMode = textinput.EchoNormal
			m.input2.Focus()
			m.errorMessage = ""
			return m, nil
		}
		var cmd tea.Cmd
		m.input1, cmd = m.input1.Update(msg)
		return m, cmd

	case 2: // Password input
		if msg.Type == tea.KeyEnter {
			val := strings.TrimSpace(m.input2.Value())
			if len(val) < 6 {
				m.errorMessage = "Пароль должен содержать не менее 6 символов"
				return m, nil
			}
			m.hysteriaPass = val
			m.hysteriaStep = 3
			m.input3.Reset()
			m.input3.SetValue("bing.com")
			m.input3.Placeholder = "SNI / Masquerade (например, bing.com)"
			m.input3.Focus()
			m.errorMessage = ""
			return m, nil
		}
		var cmd tea.Cmd
		m.input2, cmd = m.input2.Update(msg)
		return m, cmd

	case 3: // SNI input & apply
		if msg.Type == tea.KeyEnter {
			sni := strings.TrimSpace(m.input3.Value())
			if sni == "" {
				sni = "bing.com"
			}
			m.hysteriaSNI = sni
			m.hysteriaStep = 0
			m.isLoading = true

			cfg := &service.HysteriaConfig{
				Port:          m.hysteriaPort,
				Password:      m.hysteriaPass,
				MasqueradeURL: "https://" + sni,
				CertPath:      service.DefaultHysteriaCertPath,
				KeyPath:       service.DefaultHysteriaKeyPath,
			}
			return m, func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				err := m.client.SaveHysteriaConfig(ctx, cfg)
				if err != nil {
					return actionResultMsg{err: err}
				}
				return actionResultMsg{message: fmt.Sprintf("Конфигурация Hysteria 2 успешно сохранена (UDP %d)! Сертификат сгенерирован, служба перезапущена.", m.hysteriaPort)}
			}
		}
		var cmd tea.Cmd
		m.input3, cmd = m.input3.Update(msg)
		return m, cmd

	default: // Main actions in ScreenHysteria
		switch msg.String() {
		case "i", "I": // Install
			m.isLoading = true
			return m, func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
				defer cancel()
				ver, err := m.client.InstallHysteria(ctx, "")
				if err != nil {
					return actionResultMsg{err: err}
				}
				return actionResultMsg{message: fmt.Sprintf("Hysteria 2 (%s) успешно установлена!", ver)}
			}
		case "c", "C": // Configure
			m.hysteriaStep = 1
			m.input1.Reset()
			portVal := "8443"
			if m.status != nil && m.status.Hysteria.Port > 0 {
				portVal = strconv.Itoa(m.status.Hysteria.Port)
			}
			m.input1.SetValue(portVal)
			m.input1.Placeholder = "UDP порт (по умолчанию 8443)"
			m.input1.Focus()
			m.errorMessage = ""
			return m, nil
		case "e", "E": // Export
			m.hysteriaStep = 4
			m.isLoading = true
			return m, m.fetchHysteriaExportCmd()
		case "s", "S": // Start
			m.isLoading = true
			return m, func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				err := m.client.ControlHysteria(ctx, "start")
				if err != nil {
					return actionResultMsg{err: err}
				}
				return actionResultMsg{message: "Служба Hysteria 2 успешно запущена"}
			}
		case "t", "T": // Stop
			m.isLoading = true
			return m, func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				err := m.client.ControlHysteria(ctx, "stop")
				if err != nil {
					return actionResultMsg{err: err}
				}
				return actionResultMsg{message: "Служба Hysteria 2 остановлена"}
			}
		case "r", "R": // Restart
			m.isLoading = true
			return m, func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				err := m.client.ControlHysteria(ctx, "restart")
				if err != nil {
					return actionResultMsg{err: err}
				}
				return actionResultMsg{message: "Служба Hysteria 2 успешно перезапущена"}
			}
		}
	}
	return m, nil
}

func (m Model) handleAmneziaWGKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.Type == tea.KeyEsc {
		if m.awgStep != 0 {
			m.awgStep = 0
			return m, nil
		}
		m.screen = ScreenDashboard
		return m, nil
	}

	switch m.awgStep {
	case 1: // Add client input
		if msg.Type == tea.KeyEnter {
			clientName := strings.TrimSpace(m.input1.Value())
			if clientName == "" {
				m.errorMessage = "Имя клиента не может быть пустым"
				return m, nil
			}
			m.isLoading = true
			m.awgStep = 0
			return m, func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				cl, err := m.client.AddAmneziaWGClient(ctx, clientName)
				if err != nil {
					return actionResultMsg{err: err}
				}
				return actionResultMsg{message: fmt.Sprintf("Клиент AmneziaWG %q успешно добавлен!", cl.Name)}
			}
		}
		var cmd tea.Cmd
		m.input1, cmd = m.input1.Update(msg)
		return m, cmd

	case 2: // View client config
		if msg.Type == tea.KeyEsc || msg.Type == tea.KeyEnter {
			m.awgStep = 0
			return m, nil
		}
		return m, nil

	default: // Main AWG menu
		switch msg.String() {
		case "up", "k":
			if m.selectedAWGClient > 0 {
				m.selectedAWGClient--
			}
		case "down", "j":
			if m.selectedAWGClient < len(m.awgClients)-1 {
				m.selectedAWGClient++
			}
		case "i", "I": // Install
			m.isLoading = true
			return m, func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), service.DefaultAWGInstallTimeout+time.Minute)
				defer cancel()
				res, err := m.client.InstallAmneziaWG(ctx, 51820, "3.1")
				return awgInstallResultMsg(res, err)
			}
		case "a", "A": // Add client
			m.awgStep = 1
			m.input1.Reset()
			m.input1.Placeholder = "Имя клиента (например, phone-wg1)"
			m.input1.Focus()
			m.errorMessage = ""
			return m, nil
		case "v", "V", "enter": // View client
			if len(m.awgClients) > 0 && m.selectedAWGClient < len(m.awgClients) {
				name := m.awgClients[m.selectedAWGClient]
				m.awgStep = 2
				m.isLoading = true
				return m, m.fetchAmneziaWGClientDetailCmd(name)
			}
		case "s", "S": // Start
			m.isLoading = true
			return m, func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				err := m.client.ControlAmneziaWG(ctx, "start")
				if err != nil {
					return actionResultMsg{err: err}
				}
				return actionResultMsg{message: "Служба AmneziaWG (awg-quick@awg0) запущена"}
			}
		case "t", "T": // Stop
			m.isLoading = true
			return m, func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				err := m.client.ControlAmneziaWG(ctx, "stop")
				if err != nil {
					return actionResultMsg{err: err}
				}
				return actionResultMsg{message: "Служба AmneziaWG остановлена"}
			}
		case "r", "R": // Restart
			m.isLoading = true
			return m, func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				err := m.client.ControlAmneziaWG(ctx, "restart")
				if err != nil {
					return actionResultMsg{err: err}
				}
				return actionResultMsg{message: "Служба AmneziaWG перезапущена"}
			}
		}
	}
	return m, nil
}

func (m Model) fetchHysteriaConfigCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		cfg, err := m.client.GetHysteriaConfig(ctx)
		return hysteriaConfigMsg{cfg: cfg, err: err}
	}
}

func (m Model) fetchHysteriaExportCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		exp, err := m.client.ExportHysteria(ctx)
		return hysteriaExportMsg{export: exp, err: err}
	}
}

func (m Model) fetchAmneziaWGStatusCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		st, err := m.client.GetAmneziaWGStatus(ctx)
		return awgStatusMsg{status: st, err: err}
	}
}

func (m Model) fetchAmneziaWGClientsCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		cls, err := m.client.ListAmneziaWGClients(ctx)
		return awgClientsMsg{clients: cls, err: err}
	}
}

func (m Model) fetchAmneziaWGClientDetailCmd(name string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		cl, err := m.client.GetAmneziaWGClient(ctx, name)
		return awgClientDetailMsg{client: cl, err: err}
	}
}

func (m Model) startOverviewScreen() (tea.Model, tea.Cmd) {
	m.screen = ScreenOverview
	m.isLoading = true
	m.errorMessage = ""
	return m, tea.Batch(
		m.fetchStatusCmd(),
		m.fetchConfigCmd(),
		m.fetchUsersCmd(),
		m.fetchAmneziaWGClientsCmd(),
	)
}

func (m Model) handleOverviewKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "q", "enter":
		m.screen = ScreenDashboard
		return m, nil
	case "r", "R":
		m.isLoading = true
		m.infoMessage = fmt.Sprintf("Обновление данных (%s)...", time.Now().Format("15:04:05"))
		return m, tea.Batch(
			m.fetchStatusCmd(),
			m.fetchConfigCmd(),
			m.fetchUsersCmd(),
			m.fetchAmneziaWGClientsCmd(),
		)
	}
	return m, nil
}
