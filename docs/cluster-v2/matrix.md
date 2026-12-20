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

## Дополнительные проверки

- **Неверные учётные данные:** Mieru и Hysteria 2 (прямые и каскадные), VLESS с чужим UUID — отклонены.
- **Fail-closed:** остановка egress-клиента Mieru или интерфейса `awg-bree` переводит таблицу в `unreachable`, каскадный запрос завершается ошибкой без выхода через IP moria; прямой профиль moria продолжает работать.
- **Изоляция портов:** служебные порты exit с адреса bree недоступны, публичный прямой порт доступен; UFW активен на всех узлах.
- **Перезагрузка:** все три узла перезагружены. После загрузки активны протоколы, nftables, policy routing, egress и каскады; проверки Mieru/Hysteria/VLESS и каскадные AWG повторно пройдены.
- **После отключения VLESS на Play2Go:** moria VLESS работает; старые профили narsil/bree не подключаются; TCP/443 на bree/narsil отвечает HTTPS с собственными доверенными сертификатами узлов (Let's Encrypt/ZeroSSL), без сертификата чужого домена. Mieru, Hysteria 2 и AWG, включая каскады через bree, проходят внешнюю проверку. См. [vless-disable.md](vless-disable.md).
- **Сертификаты:** Hysteria 2 использует доверенные сертификаты Let's Encrypt/ZeroSSL на домены узлов, без `insecure`. Mieru и AWG не используют TLS.

## Ограничение

Проверка TUN-подключения в GUI AvariGate на macOS и Avari на Android не выполнялась автоматически: для этого нужны действия пользователя на устройстве и подтверждение установки VPN-профиля. Профили проверены на уровне протокольных клиентов; ручной мини-сценарий — в [device-scenario.md](device-scenario.md).
