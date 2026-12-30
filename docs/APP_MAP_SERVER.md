# Карта: сервер (`avari-server-gate`)

[Документация](README.md) · [OKF](okf/index.md) · [Протоколы](PROTOCOLS.md) · [API](API.md) · [Эксплуатация](OPERATIONS.md)

Снимок: **2026-12-30**, версия **3.7.0**. Перед изменением серверного кода прочитай эту карту. После задачи обнови затронутые модули, API-спецификации, матрицу протоколов, OKF-концепты и журнал знаний.

## Область

Go-модуль в корне — управляющий демон `avari-server-gate` и TUI для Mieru (`mita` 3.38.0), Hysteria 2, AmneziaWG и VLESS + REALITY. Рядом живут отдельные модули `control-plane/` (CP) и `mcp/` (MCP-шлюз), а также `cmd/avari-bot` и `cmd/avari-probe-sensor`.

Gate API слушает только loopback и требует Bearer-токен. TUI ходит в API по HTTP. Control Plane общается с Gate узлов по SSH (`direct-tcpip` к `127.0.0.1:9081`) и не импортирует Go-пакеты Gate.

## CLI Gate

| Команда | Назначение |
|---|---|
| `asg` | Короткая команда запуска TUI после установки |
| `avari-server-gate setup [--no-tui] [--token-file …] [--config-file …]` | Установка бинарника, токена, systemd, запуск TUI |
| `avari-server-gate serve --listen 127.0.0.1:9081 --token-file …` | HTTP API-демон |
| `avari-server-gate tui` | Bubble Tea TUI |
| `avari-server-gate user add|export|list` | Пользователи, экспорт профиля с QR и мультипротокольный бандл |
| `avari-server-gate add-user <name>` | Быстрое создание пользователя |
| `avari-server-gate update …` | Самообновление (`internal/service/selfupdate.go`) |
| `avari-server-gate version` | Версия, commit, время, архитектура |

## Модули Gate

| Путь | Ответственность |
|---|---|
| `cmd/avari-server-gate/main.go` | CLI, `setup`, `serve`, `tui`, `update`, systemd unit; composition root с явной сборкой `AdminDependencies`, протокольных контроллеров, cascade и единого `CredentialService` |
| `cmd/avari-server-gate/user_cmd.go` | `user`/`add-user`, экспорт, QR, список |
| `internal/domain/config.go` | Авторитетный конфиг `mita`, backup/rollback, ревизия SHA256, хеши паролей |
| `internal/domain/user.go` | Пользователи, TCP-порт, `ClientProfile` |
| `internal/service/admin.go`, `vless_admin.go`, `logs.go`, `selfupdate.go` | Тонкий admin/orchestration-фасад: статус, конфиг, пользователи, сервис, экспорт, VLESS-клиенты/миграции, журналы с редакцией секретов и self-update; зависимости передаются конструктором, без создания системных путей внутри сервиса |
| `internal/service/facade_*.go` | Временные type-alias/обёртки, сохраняющие внешние импорты `internal/service` для вынесенных пакетов; реализации здесь отсутствуют |
| `internal/credential/` | Общий Credential API: модель, хранилище, адаптеры, сервис, операции, AWG cascade modes и сборщик трафика (`UsageCollector`). `credential_qeli.go` управляет пользователями через Qeli integration API и выпускает `qeli://`; `credential_trusttunnel.go` ведёт `credentials.toml`, перезапускает TrustTunnel unit и рендерит `tt://`/TOML через `trusttunnel_endpoint` |
| `internal/cascade/` | Durable-состояние, контроллер, политика, failover, Linux actuator/probe, split-статус, API-операции |
| `internal/protocol/mieru/` | Mieru: `mita replace config`, старт/стоп/рестарт, systemd, установка официального deb 3.38.0 и SHA256 |
| `internal/protocol/hysteria/` | Hysteria 2: установка, конфиг, TLS, сервис, экспорт |
| `internal/protocol/awg/` | AmneziaWG: установка с resume, статус, клиенты, пулы, сервис; встроенный и testdata установщика |
| `internal/protocol/vless/` | VLESS + Reality: конфиг, клиенты, миграции и журнал, pinned Xray и проверка версии |
| `internal/architecture/` | Архитектурный тест границ: протокольные пакеты независимы друг от друга и от HTTP-транспорта; резолвит алиасы импортов и проверяет, что реальный wiring конструкторов и системных путей выполняется только в `cmd` |
| `internal/platform/lock` | Единая блокировка по каноническому пути файла: in-process + flock для CLI/демона, алиасы и явные lock-файлы 0600 |
| `internal/platform/sys` | Атомарная запись с правами/владельцем, backup/restore, общий exec runner и systemd-операции |
| `internal/protocolcatalog/` | Сгенерированные из `api/protocols.yaml` константы и проверки протоколов/маршрутов/capabilities/квот Gate |
| `internal/contractsgen/`, `scripts/contracts/` | Детерминированный генератор протокольных констант, OpenAPI enum'ов, MCP-манифестов и клиентов; drift-check (`-check`) для всех генератов и synthetic e2e |
| `internal/gateclient/` | Сгенерированный клиент и генератор для Gate API (`oapi-codegen v2.5.1`) |
| `internal/transport/http/server.go`, `handlers.go`, `credential_handlers.go`, `cascade_handlers.go`, `usage_handlers.go`, `hysteria_auth.go` | Маршруты, Bearer-auth, legacy/credentials/cascade/usage API и loopback Hysteria auth; зависимости, включая `AWGSplitObserver`, внедряются через `ServerConfig`; интеграционный тест запускает CP-клиент против реального handler в `httptest` |
| `internal/transport/http/client.go` | HTTP-клиент TUI |
| `internal/tui/` | Bubble Tea: dashboard, мастер, пользователи, протоколы |
| `api/protocols.yaml` | Канонический каталог ID протоколов, маршрутов, capabilities, форматов, квот и probe-портов |
| `api/openapi.yaml`, `api/gate-credentials.openapi.yaml` | Gate-контракты; enum'ы протоколов/маршрутов/форматов синхронизированы с каталогом |
| `internal/telegrambot/` | Логика Telegram-бота и клиент CP Bot API |
| `internal/probesensor/`, `cmd/avari-probe-sensor` | Внешний probe-сенсор диагностики CP |
| `test/` | PTY/live-проверки TUI |

## Control Plane и MCP

| Путь | Ответственность |
|---|---|
| `control-plane/cmd/avari-control-plane/` | CLI: serve, migrate, admin, node, keys, init; composition root фоновых воркеров с отменой и join до закрытия БД/Gate |
| `control-plane/internal/httpapi/` | HTTP-транспорт CP: `Router`/маршрутизация, middleware, request ID, error envelope, CORS/Origin, cookie-origin, CSRF cookie/header и сравнение хэша, JSON-декодирование, rate limiter, healthz/readyz |
| `control-plane/internal/domain/` | Bounded contexts CP: `auth`, `profiles` (профили/квоты/outbox/reconcile), `billing` (Ł/LMT/usage), `diagnostics` (пробы DPI/ТСПУ/IP, effective health), `cascade` (availability/topology/история/уведомления), `admin` (заявки/пользователи/узлы/аудит/уведомления), `mcp` (токены/заявки/agent API/экспорт), `bot` (Bot API HMAC, Telegram outbox/уведомления); общий kernel `internal/domain/shared`; cross-domain зависимости через явные интерфейсы, динамические зависимости `App` — через провайдеры |
| `control-plane/internal/app/` | Композиционный слой и совместимый surface: `New`/`Handler`, регистрация маршрутов доменов, адаптеры одноразовых операций (`ProcessOnce`, health/reconcile/diagnostics/billing/usage once), harness существующих тестов; `app.go`/`http.go` без доменной логики |
| `control-plane/internal/testutil/domaintest/` | Изолированная сборка SQLite/runtime/fake-зависимостей для доменных тестов без полного `App` |
| `control-plane/internal/background/` | Фоновые циклы `Run(ctx)` с узкими зависимостями: outbox, health, availability, diagnostics, reconcile, step-up, MCP cleanup, usage, billing; без зависимостей от `app.App` и композитного `store.Store` |
| `control-plane/internal/gate/` | Обёртка CP→Gate: SSH/HTTP-транспорт, circuit breaker, таймауты, лимит конкурентности, идемпотентные операции и `GetUsage` |
| `control-plane/internal/gate/generated/` | Сгенерированный CP→Gate клиент из `api/openapi.yaml`; вручную не редактируется, helper-тест против strict HTTP double и сквозной тест из root `internal/transport/http` против реального Gate handler в `httptest` (env-only подпроцесс CP) |
| `control-plane/internal/protocolcatalog/` | Сгенерированные константы протоколов/маршрутов/capabilities/квот CP из `api/protocols.yaml` |
| `control-plane/internal/billing/` | Чистая формула «Лимит» (Ł/LMT): доли, наценка, округление, расчёт и оценка 20-го |
| `control-plane/internal/store/` | Доменные типы и ролевые интерфейсы Store (User/Registration/Profile/Node/Availability/Operation/Billing/Usage/Diagnostics/MCP/Audit/Session/StepUp и др.); композитный `Store` для совместимости и `WithTx`; SQLite WAL в `store/sqlite` |
| `control-plane/migrations/` | Встроенные миграции `0001_init.sql` … `0021_health_matrix_cutover.sql`; 0019 сохраняет данные и снимает фиксированный CHECK протокола, 0020 аддитивно добавляет сырые наблюдения, сводки и инциденты Health Matrix; порядок обновления CP→Gate и откат — в [`OPERATIONS.md`](OPERATIONS.md) |
| `mcp/` | Отдельный MCP-шлюз (JSON-RPC, `POST /mcp`), без своей БД и секретов; enum'ы и описание инструментов берутся из `mcp/internal/protocolcatalog/`, а манифесты v1/v2 (legacy v1 без новых tools) синхронизируются генератором |
| `web/src/generated/protocols.ts` | Сгенерированные наборы протоколов, маршрутов, меток, форматов, content-type и `CASCADE_ROUTE` из `api/protocols.yaml`; Web-тест проверяет инварианты без hardcoded списка каталога |
| `web/mock/` | Mock Control Plane (`engine.ts`, `fixtures.ts`, `mockFetch.ts`), Vite-плагин dev/preview и standalone Node-сервер; вне `web/src` и production-графа, использует `supportsRoute` и метаданные форматов каталога |
| `web/src/ds/` | Единственный рантайм-источник дизайн-системы: токены, шрифты, ассеты, CSS и React-компоненты; `docs/design/` — исторический архив прототипов |
| `web/src/components/admin/{infra,monitoring}/` | Секции крупных страниц админки (`AdminInfraPage`, `AdminMonitoringPage`) без изменения UI/поведения |
| `api/control-plane.openapi.yaml` | Контракт CP, MCP и Bot API |
| `control-plane/README.md`, `docs/MCP.md`, `docs/TELEGRAM_BOT.md` | Актуальные описания CP, MCP и бота |

## Потоки

- **Gate и локальный протокол:** TUI/CLI или Control Plane → Gate API → service/domain → internal/credential или internal/protocol/* → валидация, backup и атомарное применение → при ошибке откат конфига и состояния службы. Параллельные правки отклоняются конфликтом ревизии; писатели одного файла (`server_config.json`, `awg0.conf`, credential/cascade state) сериализуются канонической блокировкой `internal/platform/lock`, а запись/восстановление идут через `internal/platform/sys`.
- **Общий Credential API:** CP создаёт/ротирует/отзывает credential через Gate; Gate хранит метаданные и секреты локально, обновляет конфиг нужного протокола под той же канонической блокировкой, что и legacy-писатель, и отдаёт секрет только по отдельному запросу с `no-store`.
- **Cascade:** CP/оператор задаёт версионируемое состояние через `/v1/cascades*`; Gate хранит намерение в durable state, применяет Exit через actuator и подтверждает только наблюдением. Split-политика валидируется/вычисляется, но реальная per-adapter split-маршрутизация остаётся ограничением.
- **Control Plane:** Web/TMA/бот/MCP → `internal/httpapi.Router` → доменный обработчик (`internal/domain/*`) → профиль и операция в outbox → идемпотентный вызов Gate по SSH → наблюдение и аудит. Секреты профилей в CP не хранятся; транспортные/auth-границы разделены, внешние маршруты и JSON сохранены.
- **Биллинг и трафик:** CP опрашивает `GET /v1/usage` узлов → `usage_counter_state`/`usage_daily`; 1-го числа фиксирует план по прошлому месяцу и ежедневно списывает Ł, 20-го сохраняет оценку; реквизиты/формула/наценка/стоимость серверов настраиваются в админке. Пользователь видит только баланс и примерные факторы расчёта без формулы.

## Безопасность и пути

| Что | Путь/правило |
|---|---|
| Токен Gate | `/etc/avari-server-gate/token`, `0600`, root, symlink запрещён |
| Токен в argv/логах | запрещён; только HTTP-header |
| Конфиг `mita` | `/etc/mita/server.conf.pb` — авторитетен; `/etc/mita/server_config.json` — JSON-представление |
| Хранилище credentials | `/var/lib/avari-server-gate/credentials.json`, `0600`; lock-файл рядом `0600` |
| Состояние каскадов | `/var/lib/avari-server-gate/cascades.json` (`0600`) с lock/operation-lock `0600`, actuator-конфиг `/etc/avari-server-gate/cascade-actuator.json` (`0600`, без секретов) |
| Блокировки записи | Канонический путь целевого файла + `.lock` (или явный `.writer-lock`/`.operation.lock`), `0600`; общий in-process и flock для CLI/демона |
| Systemd Gate | `avari-server-gate.service`, не конкурирует с `mita.service` |
| API Gate | только loopback, CORS/публичный bind отключены |
| CP | loopback `127.0.0.1:8099` за nginx TLS; секреты и ключи в `/etc/avari-control-plane` (`0600`) |
| MCP | отдельный bearer-токен `avm_…`, только `POST /mcp`; agent API наружу не проксируется |

Пароли `mita` не хранятся в открытом виде; хеш — `sha256(password + 0x00 + username)`. Логи и ответы редактируют секреты. Подробнее — [`OPERATIONS.md`](OPERATIONS.md).

## Сборка, релиз и проверки

```bash
make build            # нативный бинарник Gate
make sync-version     # сгенерированные версии Go и web package/lock из VERSION
make generate-contracts # протокольные константы, OpenAPI enum'ы, MCP-манифесты, клиенты и web-типы
make check-generated  # drift-check всех генератов (входит в make check и CI)
make build-all        # Gate, CP, MCP, bot, probe с VERSION через -ldflags
make package          # linux/amd64 tar.gz Gate + systemd unit
make release-build    # все шесть linux/amd64 артефактов + latest-avari-server-gate.json, без публикации
make fmt-check        # gofmt для всех Go-модулей (ошибка gofmt роняет проверку)
make test             # go test -race -count=1 ./...
make vet
make check-repo       # VERSION, web-метаданные, Makefile, миграции и release-контракт
make check-release    # негативные/позитивные проверки release-манифеста
make check-okf        # валидация OKF-бандла docs/okf
python3 scripts/check_docs.py
```

`make release-build TAG=v3.7.0 REPO=<owner>/<repo>` собирает Gate, CP, MCP, bot, probe-sensor и web в `dist/` и пишет version-манифест `dist/latest-avari-server-gate.json` локально, без GitHub API и публикации. Версия и тег проверяются по корневому `VERSION` до любой записи в обоих режимах `scripts/release.py`. В CI релиз запускается только тегом `v*` из `.github/workflows/release.yml`, который до `make` требует точного `v$(cat VERSION)` и не переопределяет `VERSION` из тега, затем выполняет полный `make check`.

Для локальной генерации на свежем checkout сначала выполни `cd web && npm ci` (нужен `openapi-typescript`); `make check` ставит web-зависимости сам.

Дополнительно:

```bash
cd control-plane && go test -race -count=1 ./... && go vet ./...
cd mcp && go test -race -count=1 ./... && go vet ./...
python3 test/live_pty_test.py   # PTY 80x24
```

## Статус и ограничения

- Gate принят под systemd на Ubuntu 24.04 x86_64; Debian 13 проверен в изолированной VM/контейнере. Исторические детали — в [`archive/cluster-release/`](archive/cluster-release/) и [`archive/cluster-v2/`](archive/cluster-v2/).
- Поддержка протоколов и маршрутов — единая матрица [`PROTOCOLS.md`](PROTOCOLS.md): Mieru/Hysteria 2/AmneziaWG поддерживают Direct и Cascade; VLESS + REALITY — только Direct и вне профильного контура CP.
- **Ограничение cascade:** per-adapter split-маршрутизация на datapath не завершена; наличие модели/поля не равно готовому разделению трафика.
- **VLESS:** конфигурация существующего VLESS не перезаписывается через `PUT /v1/vless/config`; миграции `prepare`/`commit` имеют ограничения, `commit` возвращает `503` до реализации durable recovery/exclusion. Актуальные детали — в OpenAPI и тестах.
- **Qeli и TrustTunnel:** реализованы только как Direct через общий Credential API (`qeli_direct`, `trusttunnel_direct`, форматы `qeli_uri`, `trusttunnel_uri`, `trusttunnel_toml`). Cascade/split не реализованы; prerequisites — в [`OPERATIONS.md`](OPERATIONS.md), история плана — в [`archive/plans/qeli-trusttunnel.md`](archive/plans/qeli-trusttunnel.md).
- Завершённые планы и исторические отчёты находятся в [`archive/`](archive/README.md); активная навигация — [`README.md`](README.md).

## Что обновить после задачи

1. Затронутые модули и пути в этой карте.
2. [`PROTOCOLS.md`](PROTOCOLS.md), если менялись протоколы, маршруты, capability или форматы.
3. [`API.md`](API.md) и нужные OpenAPI-спецификации; сгенерированные клиенты.
4. [`OPERATIONS.md`](OPERATIONS.md), если менялись порты, пути, секреты, health-check, обновление или откат.
5. План/ADR и датированное evidence для новой возможности; завершённый план — в [`archive/`](archive/README.md).
6. OKF-концепты, `sources` и [`okf/log.md`](okf/log.md).
7. Пройди [`templates/protocol-checklist.md`](templates/protocol-checklist.md).
