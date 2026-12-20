package tui

import (
	"fmt"
	"strings"

	"avari-server-gate/internal/service"
)

func (m Model) viewInstallProtocols() string {
	var s strings.Builder
	s.WriteString(headerStyle.Render("Установка серверных протоколов VPN и прокси") + "\n")
	s.WriteString("Выберите протокол для автоматической установки на сервер:\n\n")

	// 1. Mieru (mita)
	mitaStatus := errorStyle.Render("[НЕ УСТАНОВЛЕН]")
	if m.status != nil && m.status.Mita.Installed {
		mitaStatus = successStyle.Render(fmt.Sprintf("[УСТАНОВЛЕН %s]", m.status.Mita.Version))
	}
	s.WriteString(fmt.Sprintf("[1] Mieru (mita v3.38.0) %s\n", mitaStatus))
	s.WriteString(helpStyle.Render("    Официальный deb-пакет mita 3.38.0 с проверкой SHA256 и systemd unit") + "\n\n")

	// 2. Hysteria 2
	hyStatus := errorStyle.Render("[НЕ УСТАНОВЛЕН]")
	if m.status != nil && m.status.Hysteria.Installed {
		ver := m.status.Hysteria.Version
		if ver == "" {
			ver = "Hysteria 2"
		}
		hyStatus = successStyle.Render(fmt.Sprintf("[УСТАНОВЛЕН %s]", ver))
	}
	s.WriteString(fmt.Sprintf("[2] Hysteria 2 %s\n", hyStatus))
	s.WriteString(helpStyle.Render("    Скоростной UDP-прокси на базе QUIC с обфускацией и TLS-сертификатом") + "\n\n")

	// 3. AmneziaWG
	awgStatus := errorStyle.Render("[НЕ УСТАНОВЛЕН]")
	if m.status != nil && m.status.AmneziaWG.Installed {
		awgStatus = successStyle.Render("[УСТАНОВЛЕН]")
	}
	if m.status != nil {
		switch m.status.AmneziaWG.InstallPhase {
		case service.AWGInstallPhasePausedRebootRequired:
			awgStatus = warningStyle.Render("[ТРЕБУЕТСЯ ПЕРЕЗАГРУЗКА]")
		case service.AWGInstallPhaseInstalling, service.AWGInstallPhaseVerifying:
			awgStatus = warningStyle.Render("[УСТАНОВКА ИДЕТ]")
		case service.AWGInstallPhaseFailed:
			awgStatus = errorStyle.Render("[ОШИБКА УСТАНОВКИ]")
		}
	}
	s.WriteString(fmt.Sprintf("[3] AmneziaWG %s\n", awgStatus))
	s.WriteString(helpStyle.Render("    Установка без обновления ядра и перезагрузки; при паузе перезагрузите сервер и повторите") + "\n\n")

	// 4. VLESS + Reality
	vlessStatus := errorStyle.Render("[НЕ УСТАНОВЛЕН]")
	if m.status != nil && m.status.Vless.Installed {
		ver := m.status.Vless.Version
		if ver == "" {
			ver = "Xray Reality"
		}
		vlessStatus = successStyle.Render(fmt.Sprintf("[УСТАНОВЛЕН %s]", ver))
	}
	s.WriteString(fmt.Sprintf("[4] VLESS + Reality %s\n", vlessStatus))
	s.WriteString(helpStyle.Render("    Протокол VLESS с маскировкой XTLS Reality (Curve25519, Vision, Chrome FP)") + "\n\n")

	s.WriteString(helpStyle.Render("1/2/3/4: запуск установки выбранного протокола  •  Esc: назад в главное меню"))
	return s.String()
}

func (m Model) viewHysteria() string {
	var s strings.Builder
	s.WriteString(headerStyle.Render("Управление и настройка Hysteria 2") + "\n")

	// Status block
	var sc strings.Builder
	instStr := errorStyle.Render("НЕТ")
	sysStr := errorStyle.Render("inactive")
	portStr := "8443 (UDP)"
	certStr := warningStyle.Render("Отсутствует")
	sniStr := "bing.com"

	if m.status != nil {
		if m.status.Hysteria.Installed {
			ver := m.status.Hysteria.Version
			if ver == "" {
				ver = "v2"
			}
			instStr = successStyle.Render("Установлен (" + ver + ")")
		}
		if m.status.Hysteria.SystemdActive {
			sysStr = successStyle.Render("active (running)")
		}
		if m.status.Hysteria.Port > 0 {
			portStr = fmt.Sprintf("%d (UDP)", m.status.Hysteria.Port)
		}
		if m.status.Hysteria.HasCert {
			certStr = successStyle.Render("Настроен (ECDSA P-256 self-signed)")
		}
		if m.status.Hysteria.MasqueradeURL != "" {
			sniStr = m.status.Hysteria.MasqueradeURL
		}
	}
	sc.WriteString(fmt.Sprintf("• Пакет Hysteria 2: %s\n", instStr))
	sc.WriteString(fmt.Sprintf("• Systemd служба: %s\n", sysStr))
	sc.WriteString(fmt.Sprintf("• Слушающий UDP порт: %s\n", portStr))
	sc.WriteString(fmt.Sprintf("• TLS Сертификат: %s\n", certStr))
	sc.WriteString(fmt.Sprintf("• Маскировка (SNI / URL): %s\n", sniStr))

	s.WriteString(cardStyle.Render(sc.String()) + "\n")

	switch m.hysteriaStep {
	case 1: // Configuration: Port input
		s.WriteString(subHeaderStyle.Render("Шаг 1 из 3: Входящий UDP-порт для Hysteria 2:") + "\n\n")
		s.WriteString(m.input1.View() + "\n\n")
		s.WriteString(helpStyle.Render("Enter: продолжить  •  Esc: отмена"))
		return s.String()

	case 2: // Configuration: Password input
		s.WriteString(subHeaderStyle.Render("Шаг 2 из 3: Пароль аутентификации клиентов:") + "\n\n")
		s.WriteString(m.input2.View() + "\n\n")
		s.WriteString(helpStyle.Render("Enter: продолжить  •  Esc: отмена"))
		return s.String()

	case 3: // Configuration: SNI Masquerade
		s.WriteString(subHeaderStyle.Render("Шаг 3 из 3: Маскировка (SNI / URL, по умолчанию bing.com):") + "\n\n")
		s.WriteString(m.input3.View() + "\n\n")
		s.WriteString(helpStyle.Render("Enter: сохранить и применить  •  Esc: отмена"))
		return s.String()

	case 4: // Export View
		s.WriteString(subHeaderStyle.Render("Экспорт клиентской конфигурации Hysteria 2:") + "\n\n")
		if m.hysteriaExport != nil {
			s.WriteString(cardStyle.Render(fmt.Sprintf("• Ссылка подключения:\n%s\n\n• Конфигурация YAML:\n%s", m.hysteriaExport.URI, m.hysteriaExport.ConfigYAML)) + "\n")
		} else {
			s.WriteString("Загрузка данных для экспорта...\n\n")
		}
		s.WriteString(helpStyle.Render("Esc: назад в меню Hysteria 2"))
		return s.String()

	default: // Main Hysteria Menu
		s.WriteString("[i] Установить Hysteria 2 на сервер\n")
		s.WriteString("[c] Настроить (Порт, Пароль, SNI, Генерация TLS-сертификата)\n")
		s.WriteString("[e] Экспорт конфигурации / hysteria2:// ссылки\n")
		s.WriteString("[s] Запустить службу (Start)\n")
		s.WriteString("[t] Остановить службу (Stop)\n")
		s.WriteString("[r] Перезапустить службу (Restart)\n\n")
		s.WriteString(helpStyle.Render("i/c/e/s/t/r: действия  •  Esc: главное меню"))
		return s.String()
	}
}

func (m Model) viewAmneziaWG() string {
	var s strings.Builder
	s.WriteString(headerStyle.Render("Управление и настройка AmneziaWG") + "\n")

	// Status block
	var sc strings.Builder
	instStr := errorStyle.Render("НЕТ")
	sysStr := errorStyle.Render("inactive")
	portStr := "51820 (UDP)"
	protoStr := "3.1"
	clientsCount := 0

	var installPhase, installMessage, nextAction string
	rebootRequired := false
	if m.status != nil {
		if m.status.AmneziaWG.Installed {
			instStr = successStyle.Render("Установлен (awg0)")
		}
		if m.status.AmneziaWG.SystemdActive {
			sysStr = successStyle.Render("active (running)")
		}
		if m.status.AmneziaWG.Port > 0 {
			portStr = fmt.Sprintf("%d (UDP)", m.status.AmneziaWG.Port)
		}
		if m.status.AmneziaWG.Protocol != "" {
			protoStr = m.status.AmneziaWG.Protocol
		}
		clientsCount = m.status.AmneziaWG.ClientsCount
		installPhase = m.status.AmneziaWG.InstallPhase
		installMessage = m.status.AmneziaWG.InstallMessage
		nextAction = m.status.AmneziaWG.NextAction
		rebootRequired = m.status.AmneziaWG.RebootRequired || installPhase == service.AWGInstallPhasePausedRebootRequired
	}
	sc.WriteString(fmt.Sprintf("• Модуль AmneziaWG: %s\n", instStr))
	sc.WriteString(fmt.Sprintf("• Systemd служба (awg-quick@awg0): %s\n", sysStr))
	sc.WriteString(fmt.Sprintf("• Слушающий UDP порт: %s\n", portStr))
	sc.WriteString(fmt.Sprintf("• Версия протокола AWG: %s\n", protoStr))
	sc.WriteString(fmt.Sprintf("• Создано клиентов: %d\n", clientsCount))
	if installPhase != "" && installPhase != service.AWGInstallPhaseIdle {
		phaseStr := installPhase
		switch installPhase {
		case service.AWGInstallPhasePausedRebootRequired:
			phaseStr = warningStyle.Render("Требуется перезагрузка (paused_reboot_required)")
		case service.AWGInstallPhaseInstalling, service.AWGInstallPhaseVerifying:
			phaseStr = warningStyle.Render("Выполняется (" + installPhase + ")")
		case service.AWGInstallPhaseInstalled:
			phaseStr = successStyle.Render("Установлено (installed)")
		case service.AWGInstallPhaseFailed:
			phaseStr = errorStyle.Render("Ошибка (failed)")
		}
		sc.WriteString(fmt.Sprintf("• Этап установки: %s\n", phaseStr))
	}
	if rebootRequired {
		sc.WriteString(fmt.Sprintf("• Перезагрузка: %s\n", warningStyle.Render("ТРЕБУЕТСЯ")))
	}
	if installMessage != "" {
		sc.WriteString(fmt.Sprintf("• Сообщение установки: %s\n", installMessage))
	}
	if nextAction != "" {
		sc.WriteString(fmt.Sprintf("• Следующее действие: %s\n", warningStyle.Render(nextAction)))
	}

	s.WriteString(cardStyle.Render(sc.String()) + "\n")

	switch m.awgStep {
	case 1: // Add client input
		s.WriteString(subHeaderStyle.Render("Добавление нового клиента AmneziaWG:") + "\n")
		s.WriteString("Введите имя клиента (только латинские буквы, цифры, дефис):\n\n")
		s.WriteString(m.input1.View() + "\n\n")
		s.WriteString(helpStyle.Render("Enter: добавить клиента  •  Esc: отмена"))
		return s.String()

	case 2: // View client config
		s.WriteString(subHeaderStyle.Render("Конфигурация клиента AmneziaWG:") + "\n\n")
		if m.awgClientDetail != nil {
			s.WriteString(fmt.Sprintf("Клиент: %s\n", m.awgClientDetail.Name))
			if m.awgClientDetail.VpnURI != "" {
				s.WriteString(fmt.Sprintf("VPN URI: %s\n\n", m.awgClientDetail.VpnURI))
			}
			s.WriteString(cardStyle.Render(m.awgClientDetail.ConfigContent) + "\n")
		} else {
			s.WriteString("Загрузка конфигурации клиента...\n\n")
		}
		s.WriteString(helpStyle.Render("Esc: назад в список"))
		return s.String()

	default: // Main AWG Menu & Clients List
		s.WriteString(headerStyle.Render("Список клиентов:") + "\n")
		if len(m.awgClients) == 0 {
			s.WriteString(inactiveItemStyle.Render("  (Клиенты пока не добавлены)\n\n"))
		} else {
			for i, cl := range m.awgClients {
				if i == m.selectedAWGClient {
					s.WriteString(activeItemStyle.Render(fmt.Sprintf("▸ [%d] %s", i+1, cl)) + "\n")
				} else {
					s.WriteString(inactiveItemStyle.Render(fmt.Sprintf("  [%d] %s", i+1, cl)) + "\n")
				}
			}
			s.WriteString("\n")
		}

		s.WriteString("[i] Установить AmneziaWG через GitHub installer\n")
		s.WriteString("[a] Добавить нового клиента\n")
		s.WriteString("[v / Enter] Просмотреть конфигурацию выбранного клиента\n")
		s.WriteString("[s] Запустить службу  [t] Остановить службу  [r] Перезапустить службу\n\n")
		s.WriteString(helpStyle.Render("↑/↓: выбор клиента  •  i/a/v/s/t/r: действия  •  Esc: главное меню"))
		return s.String()
	}
}

func (m Model) viewVless() string {
	var s strings.Builder
	s.WriteString(headerStyle.Render("Управление и настройка VLESS + Reality") + "\n")

	// Status block
	var sc strings.Builder
	instStr := errorStyle.Render("НЕТ")
	sysStr := errorStyle.Render("inactive")
	portStr := "443 (TCP)"
	sniStr := "dl.google.com"
	keyStr := warningStyle.Render("Не сгенерирован")

	if m.status != nil {
		if m.status.Vless.Installed {
			ver := m.status.Vless.Version
			if ver == "" {
				ver = "Xray Reality"
			}
			instStr = successStyle.Render("Установлен (" + ver + ")")
		}
		if m.status.Vless.SystemdActive {
			sysStr = successStyle.Render("active (running)")
		}
		if m.status.Vless.Port > 0 {
			portStr = fmt.Sprintf("%d (TCP)", m.status.Vless.Port)
		}
		if m.status.Vless.SNI != "" {
			sniStr = m.status.Vless.SNI
		}
		if m.status.Vless.PublicKey != "" {
			keyStr = successStyle.Render(m.status.Vless.PublicKey)
		}
	}
	sc.WriteString(fmt.Sprintf("• Пакет / Ядро VLESS: %s\n", instStr))
	sc.WriteString(fmt.Sprintf("• Systemd служба (xray): %s\n", sysStr))
	sc.WriteString(fmt.Sprintf("• Слушающий TCP порт: %s\n", portStr))
	sc.WriteString(fmt.Sprintf("• Маскировка (SNI / Dest): %s\n", sniStr))
	sc.WriteString(fmt.Sprintf("• Reality Public Key: %s\n", keyStr))

	s.WriteString(cardStyle.Render(sc.String()) + "\n\n")

	s.WriteString("[i] Установить Xray / VLESS на сервер\n")
	s.WriteString("[c] Настроить (Порт, SNI, Генерация Curve25519 Reality ключей)\n")
	s.WriteString("[e] Экспорт конфигурации / vless:// ссылки\n")
	s.WriteString("[s] Запустить службу (Start)\n")
	s.WriteString("[t] Остановить службу (Stop)\n")
	s.WriteString("[r] Перезапустить службу (Restart)\n\n")
	s.WriteString(helpStyle.Render("i/c/e/s/t/r: действия  •  Esc: главное меню"))
	return s.String()
}

func (m Model) ViewVless() string {
	return m.viewVless()
}

func (m Model) viewOverview() string {
	var s strings.Builder
	s.WriteString(headerStyle.Render("Детальный обзор системы и протоколов") + "\n\n")

	// Host info
	var hostContent strings.Builder
	if m.status != nil {
		hostContent.WriteString(fmt.Sprintf("• ОС: %s (%s, %s)\n", m.status.OS.Name, m.status.OS.Arch, m.status.OS.Version))
		hostContent.WriteString(fmt.Sprintf("• Внешний / локальный IP: %s\n", m.status.OS.PublicIP))
		sysd := errorStyle.Render("НЕТ")
		if m.status.OS.Systemd {
			sysd = successStyle.Render("ДА")
		}
		hostContent.WriteString(fmt.Sprintf("• Systemd доступен: %s\n", sysd))
		hostContent.WriteString(fmt.Sprintf("• Uptime демона: %d сек\n", m.status.MieruAdmin.UptimeSeconds))
		hostContent.WriteString(fmt.Sprintf("• Версия avari-server-gate: %s (%s)\n", m.status.MieruAdmin.Version, m.status.MieruAdmin.Commit))
	} else {
		hostContent.WriteString("Загрузка данных системы...\n")
	}
	s.WriteString(cardStyle.Render(hostContent.String()) + "\n\n")

	// Protocols breakdown
	var protoContent strings.Builder
	protoContent.WriteString(subHeaderStyle.Render("Состояние протоколов:") + "\n\n")

	// Mieru
	protoContent.WriteString("1. Mieru (mita):\n")
	if m.status != nil && m.status.Mita.Installed {
		protoContent.WriteString(fmt.Sprintf("   - Пакет: %s\n", successStyle.Render("Установлен ("+m.status.Mita.Version+")")))
		mitaRun := errorStyle.Render("STOPPED")
		if m.status.Mita.ProxyRunning {
			mitaRun = successStyle.Render("RUNNING")
		}
		protoContent.WriteString(fmt.Sprintf("   - Прокси-процесс: %s | Служба systemd: %t\n", mitaRun, m.status.Mita.SystemdActive))
		protoContent.WriteString(fmt.Sprintf("   - Основной порт TCP: %d\n", m.status.Mita.Port))
		protoContent.WriteString(fmt.Sprintf("   - Число пользователей: %d\n\n", m.status.Mita.UsersCount))
	} else {
		protoContent.WriteString(fmt.Sprintf("   - Статус: %s (для установки нажмите 8 в меню)\n\n", errorStyle.Render("НЕ УСТАНОВЛЕН")))
	}

	// Hysteria 2
	protoContent.WriteString("2. Hysteria 2:\n")
	if m.status != nil && m.status.Hysteria.Installed {
		ver := m.status.Hysteria.Version
		if ver == "" {
			ver = "v2"
		}
		protoContent.WriteString(fmt.Sprintf("   - Пакет: %s\n", successStyle.Render("Установлен ("+ver+")")))
		hySys := errorStyle.Render("inactive")
		if m.status.Hysteria.SystemdActive {
			hySys = successStyle.Render("active (running)")
		}
		protoContent.WriteString(fmt.Sprintf("   - Служба systemd (hysteria-server): %s\n", hySys))
		protoContent.WriteString(fmt.Sprintf("   - Слушающий UDP порт: %d\n", m.status.Hysteria.Port))
		certStatus := warningStyle.Render("Отсутствует")
		if m.status.Hysteria.HasCert {
			certStatus = successStyle.Render("Настроен (ECDSA P-256 self-signed)")
		}
		protoContent.WriteString(fmt.Sprintf("   - TLS Сертификат: %s\n", certStatus))
		protoContent.WriteString(fmt.Sprintf("   - Маскировка SNI: %s\n\n", m.status.Hysteria.MasqueradeURL))
	} else {
		protoContent.WriteString(fmt.Sprintf("   - Статус: %s (для установки нажмите 8 в меню)\n\n", errorStyle.Render("НЕ УСТАНОВЛЕН")))
	}

	// AmneziaWG
	protoContent.WriteString("3. AmneziaWG:\n")
	if m.status != nil && m.status.AmneziaWG.Installed {
		protoContent.WriteString(fmt.Sprintf("   - Ядро/Интерфейс: %s\n", successStyle.Render("Установлен (awg0)")))
		awgSys := errorStyle.Render("inactive")
		if m.status.AmneziaWG.SystemdActive {
			awgSys = successStyle.Render("active (running)")
		}
		protoContent.WriteString(fmt.Sprintf("   - Служба systemd (awg-quick@awg0): %s\n", awgSys))
		protoContent.WriteString(fmt.Sprintf("   - Слушающий UDP порт: %d\n", m.status.AmneziaWG.Port))
		protoContent.WriteString(fmt.Sprintf("   - Протокол: %s\n", m.status.AmneziaWG.Protocol))
		protoContent.WriteString(fmt.Sprintf("   - Активных клиентов: %d\n\n", m.status.AmneziaWG.ClientsCount))
	} else {
		protoContent.WriteString(fmt.Sprintf("   - Статус: %s (для установки нажмите 7 в меню)\n", errorStyle.Render("НЕ УСТАНОВЛЕН")))
		if m.status != nil && m.status.AmneziaWG.InstallPhase != "" && m.status.AmneziaWG.InstallPhase != service.AWGInstallPhaseIdle {
			protoContent.WriteString(fmt.Sprintf("   - Этап установки: %s\n", m.status.AmneziaWG.InstallPhase))
			if m.status.AmneziaWG.RebootRequired || m.status.AmneziaWG.InstallPhase == service.AWGInstallPhasePausedRebootRequired {
				protoContent.WriteString(fmt.Sprintf("   - Перезагрузка: %s\n", warningStyle.Render("ТРЕБУЕТСЯ")))
			}
			if m.status.AmneziaWG.NextAction != "" {
				protoContent.WriteString(fmt.Sprintf("   - Следующее действие: %s\n", m.status.AmneziaWG.NextAction))
			}
		}
		protoContent.WriteString("\n")
	}

	// VLESS + Reality
	protoContent.WriteString("4. VLESS + Reality:\n")
	if m.status != nil && m.status.Vless.Installed {
		ver := m.status.Vless.Version
		if ver == "" {
			ver = "Xray Reality"
		}
		protoContent.WriteString(fmt.Sprintf("   - Пакет/Ядро: %s\n", successStyle.Render("Установлен ("+ver+")")))
		vlessSys := errorStyle.Render("inactive")
		if m.status.Vless.SystemdActive {
			vlessSys = successStyle.Render("active (running)")
		}
		protoContent.WriteString(fmt.Sprintf("   - Служба systemd (xray): %s\n", vlessSys))
		protoContent.WriteString(fmt.Sprintf("   - Слушающий TCP порт: %d\n", m.status.Vless.Port))
		protoContent.WriteString(fmt.Sprintf("   - Маскировка SNI: %s\n", m.status.Vless.SNI))
		if m.status.Vless.PublicKey != "" {
			protoContent.WriteString(fmt.Sprintf("   - Reality Public Key: %s\n\n", m.status.Vless.PublicKey))
		} else {
			protoContent.WriteString("\n")
		}
	} else {
		protoContent.WriteString(fmt.Sprintf("   - Статус: %s (для установки нажмите 7 в меню)\n\n", errorStyle.Render("НЕ УСТАНОВЛЕН")))
	}

	s.WriteString(cardStyle.Render(protoContent.String()) + "\n\n")

	s.WriteString(helpStyle.Render("r: обновить данные сервера  •  Esc / Enter: вернуться в главное меню"))
	return s.String()
}
