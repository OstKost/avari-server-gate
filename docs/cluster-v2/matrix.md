# Матрица проверок

Внешние проверки выполнены с отдельного клиента (macOS, mbox/sing-box 1.14.3 для Mieru/Hysteria 2/VLESS и реальный клиент AmneziaWG 3.1 в изолированном Linux netns для AWG). Каждая проверка подтверждала публичный IP выхода, а не только установку соединения. Сырые обезличенные выводы — в [evidence](evidence/).

| Протокол | Путь | Ожидаемый egress | Результат | Примечание |
|---|---|---|---|---|
| Mieru | прямой moria | 62.173.150.20 | PASS | TCP, DNS, HTTPS |
| Mieru | прямой narsil | 48.102.170.106 | PASS | TCP, DNS, HTTPS |
| Mieru | прямой bree | 31.76.11.189 | PASS | TCP, DNS, HTTPS |
| Mieru | каскад moria → narsil | 48.102.170.106 | PASS | отдельный listener и UID, fail-closed |
| Mieru | каскад moria → bree | 31.76.11.189 | PASS | отдельный listener и UID, fail-closed |
| Hysteria 2 | прямой moria | 62.173.150.20 | PASS | доверенный сертификат moria.avari.dev |
| Hysteria 2 | прямой narsil | 48.102.170.106 | PASS | доверенный сертификат narsil.avari.dev |
| Hysteria 2 | прямой bree | 31.76.11.189 | PASS | доверенный сертификат bree.avari.dev |
| Hysteria 2 | каскад moria → narsil | 48.102.170.106 | PASS | TLS до exit проверяется, fail-closed |
| Hysteria 2 | каскад moria → bree | 31.76.11.189 | PASS | TLS до exit проверяется, fail-closed |
| AmneziaWG | прямой moria | 62.173.150.20 | PASS | handshake, HTTPS |
| AmneziaWG | прямой narsil | 48.102.170.106 | PASS | handshake, HTTPS |
| AmneziaWG | прямой bree | 31.76.11.189 | PASS | handshake, HTTPS |
| AmneziaWG | каскад moria → narsil | 48.102.170.106 | PASS | policy routing, NAT, MSS clamp |
| AmneziaWG | каскад moria → bree | 31.76.11.189 | PASS | policy routing, NAT, MSS clamp |
| VLESS + REALITY | прямой moria | 62.173.150.20 | PASS | SNI www.github.com, не Play2Go |
| VLESS + REALITY | прямой narsil | — | ОТКЛЮЧЕНО | Play2Go, Xray удалён, каталог has_vless=false |
| VLESS + REALITY | прямой bree | — | ОТКЛЮЧЕНО | Play2Go, Xray удалён, каталог has_vless=false |
| Mieru | прямой fangorn | 13.143.234.80 | PASS | TCP, DNS, HTTPS |
| Mieru | прямой angmar | 179.253.183.133 | PASS | TCP, DNS, HTTPS |
| Mieru | каскад moria → fangorn | 13.143.234.80 | PASS | через relay `awg-bree`, обход маршрута |
| Mieru | каскад moria → angmar | 179.253.183.133 | PASS | отдельный listener и UID |
| Hysteria 2 | прямой fangorn | 13.143.234.80 | PASS | клиент Hysteria 2, доверенный сертификат |
| Hysteria 2 | прямой angmar | 179.253.183.133 | PASS | клиент Hysteria 2, доверенный сертификат |
| Hysteria 2 | каскад moria → fangorn | 13.143.234.80 | PASS | MTU 1400 служебного туннеля |
| Hysteria 2 | каскад moria → angmar | 179.253.183.133 | PASS | MTU 1400 служебного туннеля |
| AmneziaWG | прямой fangorn | 13.143.234.80 | PASS | handshake, HTTPS в netns |
| AmneziaWG | прямой angmar | 179.253.183.133 | PASS | handshake, HTTPS в netns |
| AmneziaWG | каскад moria → fangorn | 13.143.234.80 | PASS | через `awg-bree`, MTU 1400 |
| AmneziaWG | каскад moria → angmar | 179.253.183.133 | PASS | policy routing, NAT |
| VLESS + REALITY | прямой fangorn | 13.143.234.80 | PASS | SNI www.github.com, Xray 25.10.15 |
| VLESS + REALITY | прямой angmar | 179.253.183.133 | PASS | SNI www.github.com, Xray 25.10.15 |

## Дополнительные проверки

- **Неверные учётные данные:** Mieru и Hysteria 2 (прямые и каскадные), VLESS с чужим UUID — отклонены.
- **Fail-closed:** остановка egress-клиента Mieru или интерфейса `awg-bree` переводит таблицу в `unreachable`, каскадный запрос завершается ошибкой без выхода через IP moria; прямой профиль moria продолжает работать.
- **Изоляция портов:** служебные порты exit с адреса bree недоступны, публичный прямой порт доступен; UFW активен на всех узлах.
- **Перезагрузка:** `moria`, `narsil`, `bree` перезагружены в исходном прогоне; после добавления `fangorn` и `angmar` полный перезапуск новых узлов не выполнялся, службы включены в автозапуск.
- **После отключения VLESS на Play2Go:** moria VLESS работает; старые профили narsil/bree не подключаются; TCP/443 на bree/narsil отвечает HTTPS с собственными доверенными сертификатами узлов (Let's Encrypt/ZeroSSL), без сертификата чужого домена. Mieru, Hysteria 2 и AWG, включая каскады через bree, проходят внешнюю проверку. См. [vless-disable.md](vless-disable.md).
- **Сертификаты:** Hysteria 2 использует доверенные сертификаты Let's Encrypt/ZeroSSL на домены узлов, без `insecure`. Mieru и AWG не используют TLS.

## Совместимость Xray / mbox (VLESS + REALITY)

Проверено 2026-12-20 с клиентом AvariGate на mbox 1.14.9 (`4a94ac69`):

| Xray-сервер | Цель / SNI | Результат |
|---|---|---|
| 26.11.9 | `www.microsoft.com` (PQ X25519MLKEM768) | PASS |
| 26.11.9 | `www.github.com` (non-PQ) | PASS |
| 25.10.15 | `www.github.com` (non-PQ) | PASS (регрессия, текущий профиль `moria`) |
| 25.10.15 | `dl.google.com` | PASS |
| 25.10.15 | `www.microsoft.com` (PQ) | FAIL: старый Xray несовместим с PQ-целью нового клиента |

Gate закрепляет установку на `v26.11.9`; версия существующего Xray проверяется по матрице (`v26.11.9`, legacy `v25.10.15` для non-PQ целей). Полная матрица и ограничения платформ — `avari-gate-core/docs/REALITY_COMPAT.md`.

## Целевые каскады (standalone Gate, 21 декабря 2026)

- **Синтетические проверки:** `go test -race ./...`, `go vet ./...`, `python3 ops/cluster-v2/test_target_cascade.py` — PASS. Проверены versioned `ApplyCascade`/switch/block/refresh, потеря ответа, рестарт/`Recover`, sticky failover без failback, cooldown, break-glass, fail closed, изоляция протоколов, отсутствие секретов в API/state/логах и `no-store`.
- **Изолированная Linux VM (Debian 13 arm64, QEMU, временный overlay):** приняты реальные `nft`-правила `inet avari_cascade` (map + drop), реальный `SystemCascadeActuator` применил/наблюдал/заблокировал Mieru, Hy2 и AWG (veth + `ip rule`/`ip route`), проверен `SO_MARK` и реальный probe к локальному TCP listener/закрытой цели. Лог: [cascade-linux-vm.txt](evidence/cascade-linux-vm.txt).
- **Security/isolation synthetic:** `verify_security.py` и `test_target_cascade.py` подтвердили отсутствие Exit endpoints/секретов в 3 target-профилях, строгий `0600` actuator-конфиг, fail-closed таблицы и source-restricted UFW для service-портов Exit. Лог: [cascade-security.txt](evidence/cascade-security.txt).
- **Ограничение:** полный POC-001/004/005 с реальными двумя AWG-клиентами и боевыми Exit, а также применение целевых конфигов на production VPS остаются отдельным эксплуатационным шагом/приёмкой `avari-cluster`.

## Ограничение

Проверка TUN-подключения в GUI AvariGate на macOS и Avari на Android не выполнялась автоматически: для этого нужны действия пользователя на устройстве и подтверждение установки VPN-профиля. Профили проверены на уровне протокольных клиентов; ручной мини-сценарий — в [device-scenario.md](device-scenario.md).
