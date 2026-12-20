package tui

import (
	"fmt"
	"strings"

	"avari-server-gate/internal/service"
)

func (m Model) View() string {
	var s strings.Builder

	// Top title bar
	title := " ✦ AVARI SERVER GATE  |  Добро пожаловать "
	if m.width > 0 && m.width < 48 {
		title = " AVARI SERVER GATE "
	}
	if (m.width == 0 || m.width >= 60) && m.status != nil && m.status.MieruAdmin.Version != "" {
		title += "v" + m.status.MieruAdmin.Version + " "
	}
	s.WriteString(titleStyle.Render(title) + "\n\n")

	// Info / Error banners
	if m.errorMessage != "" {
		s.WriteString(errorStyle.Render("ОШИБКА: "+m.errorMessage) + "\n\n")
	}
	if m.infoMessage != "" {
		s.WriteString(successStyle.Render("ИНФО: "+m.infoMessage) + "\n\n")
	}
	if m.warningMessage != "" {
		s.WriteString(warningStyle.Render("ВНИМАНИЕ: "+m.warningMessage) + "\n\n")
	}
	if m.isLoading {
		s.WriteString(warningStyle.Render("⏳ Выполняется запрос к API...") + "\n\n")
	}

	switch m.screen {
	case ScreenDashboard:
		s.WriteString(m.viewDashboard())
	case ScreenWizard:
		s.WriteString(m.viewWizard())
	case ScreenPort:
		s.WriteString(m.viewPort())
	case ScreenUsers:
		s.WriteString(m.viewUsers())
	case ScreenAddUser:
		s.WriteString(m.viewAddUser())
	case ScreenResetPass:
		s.WriteString(m.viewResetPass())
	case ScreenDeleteUser:
		s.WriteString(m.viewDeleteUser())
	case ScreenService:
		s.WriteString(m.viewService())
	case ScreenLogs:
		s.WriteString(m.viewLogs())
	case ScreenExport:
		s.WriteString(m.viewExport())
	case ScreenInstallProtocols:
		s.WriteString(m.viewInstallProtocols())
	case ScreenHysteria:
		s.WriteString(m.viewHysteria())
	case ScreenAmneziaWG:
		s.WriteString(m.viewAmneziaWG())
	case ScreenOverview:
		s.WriteString(m.viewOverview())
	}

	return s.String()
}

func (m Model) viewDashboard() string {
	var s strings.Builder

	// Status card
	var statusContent strings.Builder
	if m.status != nil {
		statusContent.WriteString(fmt.Sprintf("• ОС: %s (%s, %s)  |  IP: %s\n\n", m.status.OS.Name, m.status.OS.Arch, m.status.OS.Version, m.status.OS.PublicIP))

		// Mieru
		mitaInstalled := errorStyle.Render("НЕТ")
		if m.status.Mita.Installed {
			mitaInstalled = successStyle.Render("Установлен (" + m.status.Mita.Version + ")")
		}
		mitaSys := errorStyle.Render("inactive")
		if m.status.Mita.SystemdActive {
			mitaSys = successStyle.Render("active")
		}
		statusContent.WriteString(fmt.Sprintf("1. Mieru (mita):     %s | Служба: %s | TCP: %d | Польз: %d\n",
			mitaInstalled, mitaSys, m.status.Mita.Port, m.status.Mita.UsersCount))

		// Hysteria 2
		hyInstalled := errorStyle.Render("НЕТ")
		if m.status.Hysteria.Installed {
			ver := m.status.Hysteria.Version
			if ver == "" {
				ver = "v2"
			}
			hyInstalled = successStyle.Render("Установлен (" + ver + ")")
		}
		hySys := errorStyle.Render("inactive")
		if m.status.Hysteria.SystemdActive {
			hySys = successStyle.Render("active")
		}
		hyPort := 8443
		if m.status.Hysteria.Port > 0 {
			hyPort = m.status.Hysteria.Port
		}
		statusContent.WriteString(fmt.Sprintf("2. Hysteria 2:      %s | Служба: %s | UDP: %d | TLS: %t\n",
			hyInstalled, hySys, hyPort, m.status.Hysteria.HasCert))

		// AmneziaWG
		awgInstalled := errorStyle.Render("НЕТ")
		if m.status.AmneziaWG.Installed {
			awgInstalled = successStyle.Render("Установлен (awg0)")
		}
		awgSys := errorStyle.Render("inactive")
		if m.status.AmneziaWG.SystemdActive {
			awgSys = successStyle.Render("active")
		}
		awgPort := 51820
		if m.status.AmneziaWG.Port > 0 {
			awgPort = m.status.AmneziaWG.Port
		}
		statusContent.WriteString(fmt.Sprintf("3. AmneziaWG:       %s | Служба: %s | UDP: %d | Клиентов: %d\n",
			awgInstalled, awgSys, awgPort, m.status.AmneziaWG.ClientsCount))
		if m.status.AmneziaWG.RebootRequired || m.status.AmneziaWG.InstallPhase == service.AWGInstallPhasePausedRebootRequired {
			statusContent.WriteString(fmt.Sprintf("   AmneziaWG: %s", warningStyle.Render("требуется перезагрузка сервера; затем повторите установку")))
			if m.status.AmneziaWG.NextAction != "" {
				statusContent.WriteString(" — " + m.status.AmneziaWG.NextAction)
			}
			statusContent.WriteString("\n")
		} else if m.status.AmneziaWG.InstallPhase == service.AWGInstallPhaseFailed && m.status.AmneziaWG.InstallMessage != "" {
			statusContent.WriteString(fmt.Sprintf("   AmneziaWG: %s\n", errorStyle.Render(m.status.AmneziaWG.InstallMessage)))
		}

	} else {
		statusContent.WriteString("Загрузка статуса сервера...\n")
	}

	s.WriteString(cardStyle.Render(statusContent.String()) + "\n")

	// Menu
	s.WriteString(headerStyle.Render("Меню управления:") + "\n")
	for i, item := range m.menuItems {
		if i == m.menuIndex {
			s.WriteString(activeItemStyle.Render("▸ "+item) + "\n")
		} else {
			s.WriteString(inactiveItemStyle.Render("  "+item) + "\n")
		}
	}

	s.WriteString(helpStyle.Render("↑/↓: выбор пункта  •  Enter: открыть  •  1..6: Mieru  •  7: Установка  •  8: Hysteria  •  9: AmneziaWG  •  q/Esc: выход") + "\n")
	return s.String()
}

func (m Model) viewWizard() string {
	var s strings.Builder
	s.WriteString(headerStyle.Render("Мастер первичной настройки Mieru") + "\n")

	switch m.wizardStep {
	case 1:
		s.WriteString("Шаг 1 из 5: Внешний IP или домен сервера\n")
		s.WriteString(subHeaderStyle.Render("Укажите IP или имя хоста, к которому будут подключаться клиенты:") + "\n\n")
		s.WriteString(m.input1.View() + "\n\n")
		s.WriteString(helpStyle.Render("Enter: продолжить  •  Esc: назад в меню"))
	case 2:
		s.WriteString("Шаг 2 из 5: TCP Порт\n")
		s.WriteString(subHeaderStyle.Render("Укажите входящий TCP порт прокси (по умолчанию 28443):") + "\n\n")
		s.WriteString(m.input2.View() + "\n\n")
		s.WriteString(helpStyle.Render("Enter: продолжить  •  Esc: назад в меню"))
	case 3:
		s.WriteString("Шаг 3 из 5: Первый пользователь\n")
		s.WriteString(subHeaderStyle.Render("Логин (обычно email):") + "\n\n")
		s.WriteString(m.input1.View() + "\n\n")
		s.WriteString(helpStyle.Render("Enter: продолжить  •  Esc: назад в меню"))
	case 4:
		s.WriteString("Шаг 4 из 5: Пароль пользователя\n")
		s.WriteString(subHeaderStyle.Render("Пароль маскируется. Сервер сохранит только криптографический хеш:") + "\n\n")
		s.WriteString(m.input3.View() + "\n\n")
		s.WriteString(helpStyle.Render("Enter: сформировать конфигурацию  •  Esc: отмена"))
	case 5:
		s.WriteString("Шаг 5 из 5: Предпросмотр изменений и подтверждение\n")
		if m.previewData != nil {
			s.WriteString(cardStyle.Render(m.previewData.Diff) + "\n")
		}
		s.WriteString(successStyle.Render("Нажмите Enter для применения конфигурации и запуска службы.") + "\n")
		s.WriteString(helpStyle.Render("Enter: применить  •  Esc: отмена"))
	case 6:
		s.WriteString(successStyle.Render("✓ Настройка успешно завершена!") + "\n\n")
		s.WriteString(fmt.Sprintf("• Сервер: %s\n", m.wizardIP))
		s.WriteString(fmt.Sprintf("• Порт: %d (TCP)\n", m.wizardPort))
		s.WriteString(fmt.Sprintf("• Пользователь: %s\n\n", m.wizardUser))
		s.WriteString(helpStyle.Render("Нажмите Enter или Esc для возврата в главное меню."))
	}

	return s.String()
}

func (m Model) viewPort() string {
	var s strings.Builder
	s.WriteString(headerStyle.Render("Управление TCP-портом") + "\n")

	if m.previewData == nil {
		s.WriteString("Введите новый номер TCP-порта (1..65535):\n\n")
		s.WriteString(m.input1.View() + "\n\n")
		s.WriteString(helpStyle.Render("Enter: предпросмотр изменений  •  Esc: отмена"))
	} else {
		s.WriteString("Предпросмотр изменений конфигурации:\n")
		s.WriteString(cardStyle.Render(m.previewData.Diff) + "\n")
		s.WriteString(warningStyle.Render("Применить изменения и перезапустить mita?") + "\n\n")
		s.WriteString(helpStyle.Render("Enter: применить  •  Esc: отмена"))
	}
	return s.String()
}

func (m Model) viewUsers() string {
	var s strings.Builder
	s.WriteString(headerStyle.Render("Управление пользователями и выгрузка профилей") + "\n")

	if len(m.users) == 0 {
		s.WriteString("Пользователи пока не созданы.\n\n")
	} else {
		for i, u := range m.users {
			if i == m.selectedUser {
				s.WriteString(activeItemStyle.Render(fmt.Sprintf("▸ [%d] %s", i+1, u.Name)) + "\n")
			} else {
				s.WriteString(inactiveItemStyle.Render(fmt.Sprintf("  [%d] %s", i+1, u.Name)) + "\n")
			}
		}
		s.WriteString("\n")
	}

	s.WriteString(helpStyle.Render("e/Enter: Выгрузка профиля & QR  •  a: Добавить  •  r: Сменить пароль  •  d: Удалить  •  Esc: Назад"))
	return s.String()
}

func (m Model) viewAddUser() string {
	var s strings.Builder
	s.WriteString(headerStyle.Render("Добавление пользователя") + "\n")
	s.WriteString("Логин (email):\n")
	s.WriteString(m.input1.View() + "\n\n")
	s.WriteString("Пароль (маскируется):\n")
	s.WriteString(m.input2.View() + "\n\n")
	s.WriteString(helpStyle.Render("Tab: переключение полей  •  Enter: сохранить  •  Esc: отмена"))
	return s.String()
}

func (m Model) viewResetPass() string {
	var s strings.Builder
	user := ""
	if len(m.users) > m.selectedUser {
		user = m.users[m.selectedUser].Name
	}
	s.WriteString(headerStyle.Render(fmt.Sprintf("Смена пароля пользователя %s", user)) + "\n")
	s.WriteString("Новый пароль:\n")
	s.WriteString(m.input1.View() + "\n\n")
	s.WriteString(helpStyle.Render("Enter: сохранить пароль  •  Esc: отмена"))
	return s.String()
}

func (m Model) viewDeleteUser() string {
	var s strings.Builder
	user := ""
	if len(m.users) > m.selectedUser {
		user = m.users[m.selectedUser].Name
	}
	s.WriteString(headerStyle.Render(fmt.Sprintf("Удаление пользователя %s", user)) + "\n")
	s.WriteString(warningStyle.Render(fmt.Sprintf("Вы уверены, что хотите удалить пользователя %s? (y/N)", user)) + "\n\n")
	s.WriteString(m.confirmInput.View() + "\n\n")
	s.WriteString(helpStyle.Render("Enter: подтвердить  •  Esc: отмена"))
	return s.String()
}

func (m Model) viewService() string {
	var s strings.Builder
	s.WriteString(headerStyle.Render("Управление службами VPN и прокси") + "\n")

	serviceNames := []string{"Mieru (mita)", "Hysteria 2 (hysteria-server)", "AmneziaWG (awg-quick@awg0)"}

	s.WriteString("Выберите службу для управления:\n")
	for i, name := range serviceNames {
		statusStr := "inactive"
		if m.status != nil {
			switch i {
			case 0:
				if m.status.Mita.SystemdActive {
					statusStr = "active (running)"
				}
			case 1:
				if m.status.Hysteria.SystemdActive {
					statusStr = "active (running)"
				}
			case 2:
				if m.status.AmneziaWG.SystemdActive {
					statusStr = "active (running)"
				}
			}
		}
		prefix := "  "
		if i == m.selectedService {
			prefix = "▸ "
			s.WriteString(activeItemStyle.Render(fmt.Sprintf("%s[%d] %s — %s", prefix, i+1, name, statusStr)) + "\n")
		} else {
			s.WriteString(inactiveItemStyle.Render(fmt.Sprintf("%s[%d] %s — %s", prefix, i+1, name, statusStr)) + "\n")
		}
	}
	s.WriteString("\n")

	s.WriteString("[s] Запустить выбранную службу (Start)\n")
	s.WriteString("[t] Остановить выбранную службу (Stop)\n")
	s.WriteString("[r] Перезапустить выбранную службу (Restart)\n\n")
	s.WriteString(helpStyle.Render("1/2/3: переключение службы  •  s/t/r: действие  •  Esc: назад в меню"))
	return s.String()
}

func (m Model) viewLogs() string {
	var s strings.Builder
	s.WriteString(headerStyle.Render("Журнал событий (очищенный от секретов)") + "\n")

	if len(m.logs) == 0 {
		s.WriteString("Логов пока нет.\n")
	} else {
		maxLines := 15
		start := 0
		if len(m.logs) > maxLines {
			start = len(m.logs) - maxLines
		}
		for _, l := range m.logs[start:] {
			s.WriteString(" " + l + "\n")
		}
	}
	s.WriteString("\n" + helpStyle.Render("r: обновить логи  •  q/Esc: назад в меню"))
	return s.String()
}

func (m Model) viewExport() string {
	var s strings.Builder

	// Step 1: Render exported profile with QR code
	if m.exportStep == 1 && m.exportedProfile != nil {
		s.WriteString(headerStyle.Render(fmt.Sprintf("Профиль и QR-код: %s", m.exportedProfile.Username)) + "\n")
		if m.exportedPath != "" {
			s.WriteString(successStyle.Render(fmt.Sprintf("✓ Профиль сохранён: %s (права 0600)", m.exportedPath)) + "\n\n")
		}
		s.WriteString(fmt.Sprintf("Сервер: %s:%d  |  Транспорт: TCP\n\n", m.exportedProfile.Server, m.exportedProfile.ServerPort))

		jsonBytes, _ := m.exportedProfile.ToJSON()
		s.WriteString("JSON-профиль клиента:\n")
		s.WriteString(cardStyle.Render(string(jsonBytes)) + "\n\n")

		if m.exportedQR != "" {
			s.WriteString("QR-код для импорта конфигурации (мобильный клиент):\n")
			s.WriteString(m.exportedQR + "\n\n")
		}

		s.WriteString(helpStyle.Render("Esc / Enter / q: вернуться к списку пользователей"))
		return s.String()
	}

	// Step 0: Input password to verify and export
	user := ""
	if len(m.users) > m.selectedUser {
		user = m.users[m.selectedUser].Name
	} else {
		user = strings.TrimSpace(m.input1.Value())
	}
	s.WriteString(headerStyle.Render(fmt.Sprintf("Выгрузка профиля пользователя '%s'", user)) + "\n")
	s.WriteString(subHeaderStyle.Render("Введите пароль для проверки хеша и генерации профиля:") + "\n\n")

	s.WriteString("Пароль пользователя:\n")
	s.WriteString(m.input2.View() + "\n\n")

	s.WriteString("Путь сохранения файла (права 0600):\n")
	s.WriteString(m.input3.View() + "\n\n")

	s.WriteString(helpStyle.Render("Tab: переключение полей  •  Enter: выгрузить профиль и показать QR  •  Esc: назад"))
	return s.String()
}
