package tui

import (
	"strings"
	"testing"

	"avari-server-gate/internal/service"
	apihttp "avari-server-gate/internal/transport/http"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

func TestTUI_ResponsiveLayout80x24(t *testing.T) {
	client := apihttp.NewClient("http://127.0.0.1:9081/v1", "dummy")
	model := NewModel(client)

	// Test 80x24 resize
	resizeMsg := tea.WindowSizeMsg{Width: 80, Height: 24}
	updated, _ := model.Update(resizeMsg)
	m := updated.(Model)

	if m.width != 80 || m.height != 24 {
		t.Errorf("expected 80x24 size, got %dx%d", m.width, m.height)
	}

	viewStr := m.View()
	if !strings.Contains(viewStr, "AVARI SERVER GATE") {
		t.Errorf("expected title in view: %s", viewStr)
	}
	if !strings.Contains(viewStr, "Меню управления") {
		t.Errorf("expected menu header in view: %s", viewStr)
	}
}

func TestTUI_PasswordMasking(t *testing.T) {
	client := apihttp.NewClient("http://127.0.0.1:9081/v1", "dummy")
	model := NewModel(client)

	// Start wizard
	updated, _ := model.startWizard()
	m := updated.(Model)

	// Check wizard password input
	if m.input3.EchoMode != textinput.EchoPassword {
		t.Errorf("expected EchoPassword for password input in wizard, got %v", m.input3.EchoMode)
	}

	// Start export screen
	updated, _ = m.startExportScreen()
	m = updated.(Model)
	if m.input2.EchoMode != textinput.EchoPassword {
		t.Errorf("expected EchoPassword for password input in export screen, got %v", m.input2.EchoMode)
	}
}

func TestTUI_NavigationAndEscCtrlC(t *testing.T) {
	client := apihttp.NewClient("http://127.0.0.1:9081/v1", "dummy")
	model := NewModel(client)

	// Press 5 (Service screen)
	updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'5'}})
	m := updated.(Model)
	if m.screen != ScreenService {
		t.Errorf("expected ScreenService, got %v", m.screen)
	}

	// Press Esc -> back to Dashboard
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = updated.(Model)
	if m.screen != ScreenDashboard {
		t.Errorf("expected ScreenDashboard after Esc, got %v", m.screen)
	}

	// Press Ctrl+C -> tea.Quit cmd
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if cmd == nil {
		t.Errorf("expected Quit cmd on Ctrl+C")
	}
}

func TestTUI_ProtocolsNavigationAndScreens(t *testing.T) {
	client := apihttp.NewClient("http://127.0.0.1:9081/v1", "dummy")
	model := NewModel(client)

	// 1. Install Protocols screen (key '7')
	u, _ := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'7'}})
	m := u.(Model)
	if m.screen != ScreenInstallProtocols {
		t.Errorf("expected ScreenInstallProtocols on key '7', got %v", m.screen)
	}
	v := m.View()
	if !strings.Contains(v, "Mieru") || !strings.Contains(v, "Hysteria 2") || !strings.Contains(v, "AmneziaWG") {
		t.Errorf("expected all 3 protocols in install view: %s", v)
	}

	// Esc back
	u, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = u.(Model)
	if m.screen != ScreenDashboard {
		t.Errorf("expected ScreenDashboard after Esc")
	}

	// 2. Hysteria 2 screen (key '8')
	u, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'8'}})
	m = u.(Model)
	if m.screen != ScreenHysteria {
		t.Errorf("expected ScreenHysteria on key '8', got %v", m.screen)
	}
	v = m.View()
	if !strings.Contains(v, "Hysteria 2") {
		t.Errorf("expected Hysteria 2 title: %s", v)
	}

	// Esc back
	u, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = u.(Model)
	if m.screen != ScreenDashboard {
		t.Errorf("expected ScreenDashboard after Esc")
	}

	// 3. AmneziaWG screen (key '9')
	u, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'9'}})
	m = u.(Model)
	if m.screen != ScreenAmneziaWG {
		t.Errorf("expected ScreenAmneziaWG on key '9', got %v", m.screen)
	}
	v = m.View()
	if !strings.Contains(v, "AmneziaWG") {
		t.Errorf("expected AmneziaWG title: %s", v)
	}

	// Esc back
	u, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = u.(Model)
	if m.screen != ScreenDashboard {
		t.Errorf("expected ScreenDashboard after Esc")
	}
}

func TestTUI_AmneziaWGInstallPausedState(t *testing.T) {
	client := apihttp.NewClient("http://127.0.0.1:9081/v1", "dummy")
	model := NewModel(client)
	model.width = 100
	model.height = 40
	model.screen = ScreenAmneziaWG
	model.status = &service.StatusResult{
		AmneziaWG: service.AmneziaWGStatus{
			Installed:       false,
			Interface:       "awg0",
			Port:            51820,
			Protocol:        "3.1",
			InstallPhase:    service.AWGInstallPhasePausedRebootRequired,
			InstallMessage:  "AmneziaWG installation paused: server reboot is required.",
			RebootRequired:  true,
			ResumeAvailable: true,
			NextAction:      "Reboot the server, then retry AmneziaWG installation.",
		},
	}
	view := model.View()
	if !strings.Contains(view, "paused_reboot_required") || !strings.Contains(view, "ТРЕБУЕТСЯ") ||
		!strings.Contains(view, "Reboot the server") {
		t.Fatalf("paused state is not shown clearly: %s", view)
	}

	msg := awgInstallResultMsg(&service.AmneziaWGInstallResult{
		Success:         false,
		Message:         "AmneziaWG installation paused: server reboot is required.",
		Phase:           service.AWGInstallPhasePausedRebootRequired,
		RebootRequired:  true,
		ResumeAvailable: true,
		NextAction:      "Reboot the server, then retry AmneziaWG installation.",
	}, nil)
	if msg.err != nil || msg.message != "" || !strings.Contains(msg.warning, "Reboot the server") || !msg.refreshAWG {
		t.Fatalf("paused install result treated as success: %+v", msg)
	}
}
