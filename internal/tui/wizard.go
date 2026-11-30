package tui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"avari-server-gate/internal/domain"
)

func (m Model) startWizard() (tea.Model, tea.Cmd) {
	m.screen = ScreenWizard
	m.wizardStep = 1
	m.wizardIP = ""
	if m.status != nil && m.status.OS.PublicIP != "" {
		m.wizardIP = m.status.OS.PublicIP
	} else {
		m.wizardIP = "127.0.0.1"
	}
	m.wizardPort = 28443

	m.input1.Reset()
	m.input1.SetValue(m.wizardIP)
	m.input1.Placeholder = "Внешний IP / домен"
	m.input1.Focus()

	m.input2.Reset()
	m.input2.SetValue("28443")
	m.input2.Placeholder = "TCP порт"

	m.input3.Reset()
	m.input3.Placeholder = "Пароль (мин. 8 символов)"
	m.input3.EchoMode = textinput.EchoPassword

	m.infoMessage = ""
	m.errorMessage = ""
	return m, nil
}

func (m Model) handleWizardKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.Type == tea.KeyEsc {
		m.screen = ScreenDashboard
		return m, nil
	}

	switch m.wizardStep {
	case 1: // IP input
		if msg.Type == tea.KeyEnter {
			val := strings.TrimSpace(m.input1.Value())
			if val == "" {
				m.errorMessage = "IP-адрес или домен не может быть пустым"
				return m, nil
			}
			m.wizardIP = val
			m.wizardStep = 2
			m.input2.Focus()
			m.errorMessage = ""
			return m, nil
		}
		var cmd tea.Cmd
		m.input1, cmd = m.input1.Update(msg)
		return m, cmd

	case 2: // Port input
		if msg.Type == tea.KeyEnter {
			val := strings.TrimSpace(m.input2.Value())
			p, err := strconv.Atoi(val)
			if err != nil || p < 1 || p > 65535 {
				m.errorMessage = "Некорректный TCP-порт (от 1 до 65535)"
				return m, nil
			}
			m.wizardPort = p
			m.wizardStep = 3
			m.input1.Reset()
			m.input1.Placeholder = "Логин первого пользователя (email / имя)"
			m.input1.Focus()
			m.errorMessage = ""
			return m, nil
		}
		var cmd tea.Cmd
		m.input2, cmd = m.input2.Update(msg)
		return m, cmd

	case 3: // Username
		if msg.Type == tea.KeyEnter {
			val := strings.TrimSpace(m.input1.Value())
			if val == "" {
				m.errorMessage = "Имя пользователя не может быть пустым"
				return m, nil
			}
			m.wizardUser = val
			m.wizardStep = 4
			m.input3.Focus()
			m.errorMessage = ""
			return m, nil
		}
		var cmd tea.Cmd
		m.input1, cmd = m.input1.Update(msg)
		return m, cmd

	case 4: // Password
		if msg.Type == tea.KeyEnter {
			pass := m.input3.Value()
			if len(pass) < 6 {
				m.errorMessage = "Пароль должен содержать не менее 6 символов"
				return m, nil
			}
			m.wizardPass = pass
			m.wizardStep = 5

			// Request preview
			candMap := map[string]any{
				"portBindings": []any{map[string]any{"port": float64(m.wizardPort), "protocol": "TCP"}},
				"users": []any{
					map[string]any{
						"name":           m.wizardUser,
						"hashedPassword": domain.HashPassword(m.wizardPass, m.wizardUser),
					},
				},
				"loggingLevel": "INFO",
				"mtu":          float64(1400),
			}
			m.errorMessage = ""
			return m, func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				prev, err := m.client.PreviewConfig(ctx, candMap)
				return previewMsg{preview: prev, err: err}
			}
		}
		var cmd tea.Cmd
		m.input3, cmd = m.input3.Update(msg)
		return m, cmd

	case 5: // Preview & Apply confirmation
		if msg.Type == tea.KeyEnter {
			// Apply config
			m.isLoading = true
			m.wizardStep = 6
			candMap := map[string]any{
				"portBindings": []any{map[string]any{"port": float64(m.wizardPort), "protocol": "TCP"}},
				"users": []any{
					map[string]any{
						"name":           m.wizardUser,
						"hashedPassword": domain.HashPassword(m.wizardPass, m.wizardUser),
					},
				},
				"loggingLevel": "INFO",
				"mtu":          float64(1400),
			}
			baseRev := ""
			if m.config != nil {
				baseRev = m.config.Revision
			}
			return m, func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				res, err := m.client.ApplyConfig(ctx, baseRev, candMap)
				if err != nil {
					return actionResultMsg{err: err}
				}
				// Start mita service
				_, _ = m.client.ControlService(ctx, "start")
				return actionResultMsg{message: fmt.Sprintf("Конфигурация успешно создана! Ревизия: %s", res.Revision)}
			}
		}
	case 6: // Finished
		if msg.Type == tea.KeyEnter || msg.Type == tea.KeyEsc {
			m.screen = ScreenDashboard
			return m, nil
		}
	}

	return m, nil
}
