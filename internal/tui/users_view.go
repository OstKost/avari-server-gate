package tui

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

func (m Model) startUsersScreen() (tea.Model, tea.Cmd) {
	m.screen = ScreenUsers
	m.selectedUser = 0
	m.infoMessage = ""
	m.errorMessage = ""
	return m, m.fetchUsersCmd()
}

func (m Model) handleUsersKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.screen = ScreenDashboard
		return m, nil
	case "up", "k":
		if m.selectedUser > 0 {
			m.selectedUser--
		}
	case "down", "j":
		if m.selectedUser < len(m.users)-1 {
			m.selectedUser++
		}
	case "e", "E", "enter", "p", "P":
		if len(m.users) == 0 {
			return m, nil
		}
		return m.startUserProfileScreen()
	case "a", "A":
		// Add user
		m.screen = ScreenAddUser
		m.input1.Reset()
		m.input1.Placeholder = "Имя пользователя (email)"
		m.input1.Focus()
		m.input2.Reset()
		m.input2.Placeholder = "Пароль"
		m.input2.EchoMode = textinput.EchoPassword
		m.activeInput = 0
		m.errorMessage = ""
		return m, nil
	case "r", "R":
		// Reset password
		if len(m.users) == 0 {
			return m, nil
		}
		m.screen = ScreenResetPass
		m.input1.Reset()
		m.input1.Placeholder = "Новый пароль"
		m.input1.EchoMode = textinput.EchoPassword
		m.input1.Focus()
		m.errorMessage = ""
		return m, nil
	case "d", "D":
		// Delete user
		if len(m.users) == 0 {
			return m, nil
		}
		m.screen = ScreenDeleteUser
		m.confirmInput.Reset()
		m.confirmInput.Focus()
		m.errorMessage = ""
		return m, nil
	}
	return m, nil
}

func (m Model) handleAddUserKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.Type == tea.KeyEsc {
		m.screen = ScreenUsers
		return m, nil
	}
	if msg.Type == tea.KeyTab {
		if m.activeInput == 0 {
			m.activeInput = 1
			m.input1.Blur()
			m.input2.Focus()
		} else {
			m.activeInput = 0
			m.input2.Blur()
			m.input1.Focus()
		}
		return m, nil
	}
	if msg.Type == tea.KeyEnter {
		name := strings.TrimSpace(m.input1.Value())
		pass := m.input2.Value()
		if name == "" || pass == "" {
			m.errorMessage = "Имя пользователя и пароль обязательны"
			return m, nil
		}
		m.isLoading = true
		return m, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_, err := m.client.AddUser(ctx, name, pass)
			if err != nil {
				return actionResultMsg{err: err}
			}
			// Automatically export profile & QR
			savePath := fmt.Sprintf("./mieru-%s.json", sanitizeFilename(name))
			profile, pErr := m.client.ExportProfile(ctx, name, pass, "", 0)
			if pErr == nil && profile != nil {
				if jsonData, jErr := profile.ToJSON(); jErr == nil {
					_ = os.WriteFile(savePath, jsonData, 0600)
				}
				qrStr, _ := profile.GenerateQR(false)
				return userProfileExportedMsg{
					profile:  profile,
					qrStr:    qrStr,
					savePath: savePath,
				}
			}
			return actionResultMsg{message: fmt.Sprintf("Пользователь %s успешно добавлен!", name)}
		}
	}
	var cmd tea.Cmd
	if m.activeInput == 0 {
		m.input1, cmd = m.input1.Update(msg)
	} else {
		m.input2, cmd = m.input2.Update(msg)
	}
	return m, cmd
}

func (m Model) handleResetPassKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.Type == tea.KeyEsc {
		m.screen = ScreenUsers
		return m, nil
	}
	if msg.Type == tea.KeyEnter {
		pass := m.input1.Value()
		if pass == "" {
			m.errorMessage = "Пароль не может быть пустым"
			return m, nil
		}
		user := m.users[m.selectedUser].Name
		m.isLoading = true
		m.screen = ScreenUsers
		return m, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			rev, err := m.client.ResetUserPassword(ctx, user, pass)
			if err != nil {
				return actionResultMsg{err: err}
			}
			return actionResultMsg{message: fmt.Sprintf("Пароль пользователя %s успешно изменён! Ревизия: %s", user, rev)}
		}
	}
	var cmd tea.Cmd
	m.input1, cmd = m.input1.Update(msg)
	return m, cmd
}

func (m Model) handleDeleteUserKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.Type == tea.KeyEsc {
		m.screen = ScreenUsers
		return m, nil
	}
	if msg.Type == tea.KeyEnter {
		ans := strings.ToLower(strings.TrimSpace(m.confirmInput.Value()))
		if ans != "y" && ans != "yes" && ans != "д" && ans != "да" {
			m.infoMessage = "Удаление отменено"
			m.screen = ScreenUsers
			return m, nil
		}
		user := m.users[m.selectedUser].Name
		m.isLoading = true
		m.screen = ScreenUsers
		return m, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			rev, err := m.client.DeleteUser(ctx, user)
			if err != nil {
				return actionResultMsg{err: err}
			}
			return actionResultMsg{message: fmt.Sprintf("Пользователь %s успешно удалён! Ревизия: %s", user, rev)}
		}
	}
	var cmd tea.Cmd
	m.confirmInput, cmd = m.confirmInput.Update(msg)
	return m, cmd
}
