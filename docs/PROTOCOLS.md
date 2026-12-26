# Протоколы и маршруты

Дата снимка: **2026-12-26**.

Этот документ — единая документационная матрица поддержки протоколов. Точные поля и ошибки HTTP-контрактов находятся в OpenAPI; реализация — в коде и тестах. При добавлении или изменении протокола обнови эту матрицу по [`templates/protocol-checklist.md`](templates/protocol-checklist.md).

## Текущая поддержка

| Протокол | ID | Direct | Cascade | Общий Credential API | Форматы экспорта | Capability-флаги |
|---|---|---:|---:|---:|---|---|
| Mieru (`mita`) | `mieru` | да | Entry + Exit | да, `direct` и `cascade` | `mieru_json` | `credential_api`, `mieru_cascade`, `cascade` |
| Hysteria 2 | `hy2` | да | Entry + Exit | да, `direct` и `cascade` | `hysteria2_uri`, `hysteria2_yaml` | `credential_api`, `hysteria_http_auth`, `cascade` |
| AmneziaWG | `awg` | да | Entry + Exit | да, `direct` и `cascade` | `awg_conf` | `credential_api`, `awg_pools`, `awg_direct_clients`, `cascade` |
| VLESS + REALITY | `vless` | да | нет | нет, отдельный API `/v1/vless/clients` | `vless://` через `/v1/vless/export` | `vless_clients`, `vless_empty_clients` |
| Qeli | `qeli` (план) | план | нет | план | план: `qeli_uri` | пока нет |
| TrustTunnel | `trusttunnel` (план) | план | нет | план | план: `trusttunnel_deeplink`, `trusttunnel_toml` | пока нет |

Обозначения:

- **Direct** — пользовательский профиль подключается к узлу и выходит в сеть с этого узла.
- **Cascade** — Entry принимает пользователя, а исходящий трафик уходит через выбранный Exit; модель и API описаны в [`cluster-release/cascade.md`](cluster-release/cascade.md).
- **Общий Credential API** — `/v1/credentials*` и `/v1/operations/*`; именно его использует Control Plane для профилей `mieru`, `hy2`, `awg`.
- **Форматы экспорта** — значения `ProfileFormat` для общего Credential API. VLESS использует отдельный legacy-контур и в этот enum не входит.

## Общий Credential API

Контракт: [`api/gate-credentials.openapi.yaml`](../api/gate-credentials.openapi.yaml), общая часть Gate API — [`api/openapi.yaml`](../api/openapi.yaml).

- Поддерживаемые протоколы и маршруты: `mieru`, `hy2`, `awg` × `direct`, `cascade`.
- Жизненный цикл: создание `managed` credential, ротация, отзыв, чтение метаданных, одноразовая выдача секрета в поддерживаемом формате, наблюдение за операцией.
- Метаданные не содержат секретов. Секрет отдаётся только отдельным запросом с `Cache-Control: no-store`; логи и аудит не должны содержать payload.
- Хранилище состояния Gate: `/var/lib/avari-server-gate/credentials.json` (`0600`), операции и блокировки — там же по правилам сервиса.
- Повторная идемпотентная операция не должна создавать второго пользователя; конфликт ревизии возвращает конфликт, а не перезапись.

Старые/специализированные контуры (`/v1/amneziawg/*`, `/v1/vless/*`, `/v1/hysteria/*`) остаются в `api/openapi.yaml`. Они не взаимозаменяемы с общим Credential API: при изменении протокола проверяй оба контура, если он присутствует.

### Форматы

| Формат | Протокол | Назначение |
|---|---|---|
| `mieru_json` | Mieru | JSON-профиль клиента Mieru |
| `hysteria2_uri` | Hysteria 2 | URI `hysteria2://…` |
| `hysteria2_yaml` | Hysteria 2 | YAML-конфигурация клиента |
| `awg_conf` | AmneziaWG | Конфигурация peer AmneziaWG |

## Capability-флаги

`GET /v1/capabilities` возвращает числовые версии контрактов, а не просто булевы признаки. Потребитель обязан проверить наличие нужного ненулевого значения; отсутствие поля означает отсутствие поддержки, а не «старую версию, которую можно игнорировать».

| Поле | Смысл |
|---|---|
| `credential_api` | Версия общего per-user Credential API |
| `hysteria_http_auth` | Loopback HTTP auth для Hysteria 2 |
| `mieru_cascade` | Отдельный Gate-managed экземпляр Mieru для каскада |
| `awg_pools` | Пулы адресов и split-правила AWG |
| `cascade` | Версия контракта `ApplyCascade` / `ObserveCascade` |
| `awg_direct_clients` | Standalone lifecycle клиентов AWG Direct |
| `vless_clients` | Per-client lifecycle VLESS |
| `vless_empty_clients` | Контракт пустого/неименованного VLESS-контура |
| `usage_counters` | Версия кумулятивных счётчиков трафика по credential (`GET /v1/usage`) |

Capability не является доказательством здоровья конкретного узла или установленного бинарника: readiness протокола проверяется отдельно (сервис, конфиг, фактическое подключение или экспорт).

## Control Plane

Control Plane создаёт профили только для `mieru`, `hy2`, `awg` и маршрутов `direct`, `cascade`. Доступность определяется capability-строками узла; при отсутствии подходящего узла или маршрута профиль не создаётся.

VLESS + REALITY в текущей версии не входит в профильный контур Control Plane: им управляет Gate через `/v1/vless/*`. Это ограничение нужно учитывать при чтении матрицы и не переносить автоматически на новые протоколы.

## Cascade и фильтрация

- Каскадная модель standalone Gate поддерживает Mieru, Hysteria 2 и AmneziaWG: один пользовательский Entry на протокол, пул Exit, sticky failover без автоматического возврата и fail closed для каскадного класса.
- Политика split-правил версионируется: упорядоченные правила по `domain_suffix`, `CIDR`, `port`, `transport` с действиями `direct` и `cascade`, по умолчанию `cascade`.
- **Ограничение:** валидация и вычисление политики реализованы, но реальная per-adapter split-маршрутизация на datapath остаётся ограничением standalone-среза. Нельзя считать, что наличие split-поля означает готовое серверное разделение трафика для всех протоколов и всех типов правил.
- Доменные правила требуют знания домена. Для L3-туннелей на входе виден IP-адрес назначения; domain-suffix нельзя обещать без отдельного L7/DNS-механизма.
- Новые протоколы не получают `cascade_entry`, `cascade_exit` или `split_enabled`, пока для них не реализован и не проверен соответствующий datapath.

## Qeli и TrustTunnel: только план

Qeli и TrustTunnel **не реализованы** в Gate и Control Plane. Для них пока нет capability-флагов, форматов в enum и маршрутов.

Зафиксированное направление: добавить оба протокола сначала только в режиме **Direct**; не объявлять Cascade и split. Подробности, риски и критерии отдельного Cascade-PoC — в [`plans/qeli-trusttunnel.md`](plans/qeli-trusttunnel.md).

## Если меняешь протокол

1. Определи протокол, маршруты, capability-флаги, credential-модель и форматы.
2. Обнови Gate и/или Control Plane, затем OpenAPI и сгенерированных клиентов.
3. Обнови эту матрицу, [`APP_MAP_SERVER.md`](APP_MAP_SERVER.md), [`OPERATIONS.md`](OPERATIONS.md) и при необходимости [`README.md`](../README.md).
4. Для плановой возможности добавь план/ADR; для реализованной — датированное доказательство проверки.
5. Пройди [`templates/protocol-checklist.md`](templates/protocol-checklist.md).
