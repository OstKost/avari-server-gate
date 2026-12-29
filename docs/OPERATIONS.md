# Эксплуатация: порты, пути, секреты, проверки, обновление и откат

Дата снимка: **2026-12-30**, версия **3.7.0**.

Это эксплуатационный минимум и карта ссылок. Детали протоколов — в [`PROTOCOLS.md`](PROTOCOLS.md), развёртывание Control Plane — в [`control-plane/README.md`](../control-plane/README.md), MCP — в [`MCP.md`](MCP.md), архитектура — в [`okf/index.md`](okf/index.md). Лабораторные скрипты `ops/cluster-v2` и отчёты [`archive/cluster-v2`](archive/cluster-v2/README.md) не являются production-runbook.

## Компоненты и слушающие адреса

| Компонент | Где запускается | Адрес | Назначение |
|---|---|---|---|
| `avari-server-gate` | на управляемом узле | `127.0.0.1:9081` | Gate management API и TUI-бэкенд |
| Hysteria 2 HTTP auth | на узле с Hysteria | `127.0.0.1:8081` по умолчанию | Loopback auth-endpoint Gate для Hysteria 2 |
| `avari-control-plane` | на Moria/центральном узле | `127.0.0.1:8099` за nginx TLS | Control Plane API |
| `avari-probe-sensor` | на узле-сенсоре (внешняя/RU точка) | `127.0.0.1:9100` за nginx `POST /probe` | Внешние TCP-пробы для диагностики CP |
| `avari-server-gate-mcp` | рядом с CP, опционально | `127.0.0.1:9082` по умолчанию | MCP-шлюз за nginx `/mcp` |
| `avari-bot` | узел с доступом к Telegram | исходящий HTTPS | Telegram-бот, локальный API не слушает |

Публичного bind у Gate API нет. Доступ к узлу — через SSH-туннель или настроенный Control Plane-клиент; не открывай `9081` в интернет.

## Сборка, артефакты и проверки

```bash
# Gate (корневой Go-модуль)
go test -race -count=1 ./...
go vet ./...
make package          # linux/amd64 tar.gz Gate + systemd unit (совместимый ассет)
make release-build TAG=v3.7.0 REPO=OstKost/avari-server-gate
                      # все шесть linux/amd64 артефактов + version-манифест, локально, без публикации

# Control Plane
make cp-build
cd control-plane && go test -race -count=1 ./... && go vet ./...

# Внешний probe-сенсор (корневой модуль)
make probe-build
go test -race -count=1 ./internal/probesensor ./cmd/avari-probe-sensor
go vet ./internal/probesensor ./cmd/avari-probe-sensor

# Bot
make bot-build

# MCP-шлюз
make mcp-build
cd mcp && go test -race -count=1 ./... && go vet ./...

# Web (если менялся интерфейс)
cd web && npm ci && npm run typecheck && npm test && npm run build
```

`make release-build` собирает Gate, CP, MCP, bot, probe-sensor и web для `linux/amd64` в `dist/`, нормализует архивы и пишет `dist/latest-avari-server-gate.json` (сохраняет поля `version`, `url`, `sha256`, `notes` для self-update и добавляет `artifacts` с SHA-256/URL всех шести архивов). Версия берётся из корневого `VERSION`; `scripts/release.py` в обоих режимах (`build` и `--manifest-only`) до любой записи проверяет, что переданные `--version`/`VERSION` совпадают с корневым `VERSION`, а `--tag`/`TAG` строго равен `vX.Y.Z`. Команда не обращается к GitHub API, не пушь и не публикуй её результат без явного разрешения. Полный CI-релиз `.github/workflows/release.yml` запускается только тегом `v*`, до любых `make` проверяет точное равенство `GITHUB_REF_NAME == v$(cat VERSION)`, не переопределяет `VERSION` из тега, затем выполняет полный `make check`, `make release-build` и публикует все шесть архивов и манифест.

Проверка документации и согласованности выполняется из корня:

```bash
make sync-version     # обновить сгенерированные версии из VERSION
make fmt-check        # gofmt всех модулей; ошибка gofmt роняет проверку
make check-generated  # drift-check генератов + synthetic contracts_integration (после npm ci)
make check-docs      # ссылки + негативные тесты malformed Markdown-ссылок
python3 scripts/check_no_secrets.py
make check-okf        # OKF-бандл docs/okf (концепты stable, ссылки и sources)
make check-repo       # VERSION, web-метаданные, Makefile, миграции и release-контракт
make check-release    # позитивные/негативные проверки release-манифеста
```

## Установка и обновление: общие правила

- Gate собирается как отдельный бинарник; установка выполняется через `avari-server-gate setup` (root), токен создаётся в `/etc/avari-server-gate/token` с режимом `0600`. Подробности CLI — в [`README.md`](../README.md).
- Gate остаётся единственным писателем своих конфигов. Не редактируй одновременно `mita`, Hysteria, AWG или VLESS-конфиги вручную, пока Gate управляет сервисом. Legacy- и credential-писатели одного файла сериализуются единой канонической блокировкой (`internal/platform/lock`, in-process + flock), а запись, права/владелец, backup и восстановление выполняются через `internal/platform/sys`.
- Control Plane разворачивается по шагам из [`control-plane/README.md`](../control-plane/README.md): `init`, миграции, SSH-ключи и токены узлов, systemd, nginx, backup. Миграции аддитивные и применяются при старте/`migrate`.
- MCP включается отдельным флагом `mcp.enabled` и не обязателен для работы Gate/CP. Порядок включения и откат — в [`MCP.md`](MCP.md).
- Веб-статика (`web/dist`) поставляется архивом `avari-web-linux-amd64.tar.gz` (или собирается `npm run build`) и раздаётся тем же reverse proxy; mock в production-сборку не входит.
- Перед обновлением сохраняй текущий бинарник, unit и конфиги вне управляемого каталога; после обновления проверяй не только `systemctl active`, но и readiness протокола.

## Совместимость обновления 3.7.0: группы доступа, direct-протоколы и откат

Миграция CP `0018_access_groups.sql` аддитивная: создаёт `access_groups`, `access_group_nodes`, `access_group_members` и заполняет редактируемые группы «Базовый доступ»/«Эксклюзивный доступ», сохраняя прежний доступ существующих обычных пользователей. `admin_only`-серверы и администраторы в группы не попадают. Доступ обычных пользователей к новым выдачам теперь определяется только объединением их групп; без группы новые ключи не выдаются, существующие профили не отзываются. `billing_exclusive` и `billing_role=exclusive` больше не ограничивают доступ и остаются только биллинговыми атрибутами. Порядок выката: CP с миграцией, затем Web/TMA/бот с выбором групп при одобрении. Старый CP игнорирует новые таблицы; при откате CP прежние флаги снова начинают действовать, поэтому не удаляй их и не откатывай миграцию вручную.

Миграция CP `0019_direct_protocols.sql` сохраняет все строки и индексы `profiles` и `node_capabilities`, но пересобирает эти таблицы без фиксированного CHECK протокола, чтобы принимать Qeli, TrustTunnel и будущие записи каталога. CP приложения валидирует протокол и маршрут по `api/protocols.yaml`; старый CP с новой схемой продолжает читать прежние строки. Порядок выката для новых direct-протоколов: сначала CP с 0019, затем Gate с адаптерами Qeli/TrustTunnel и новыми capability-флагами, затем включение capability-строк `qeli`/`trusttunnel` на узлах. Откат — вернуть предыдущие бинарники CP/Gate; таблицы не откатывать вручную. Уже созданные профили Qeli/TrustTunnel старый CP не сможет корректно обслуживать, поэтому перед откатом убедись, что таких профилей нет или они отозваны.

## Совместимость обновления 3.6.2: CP→Gate и откат

Миграции CP `0015_availability.sql` (таблица `availability_history`), `0016_user_availability_notifications.sql` (таблицы событий/очередей уведомлений, отзывов и настроек), `0017_availability_history_index.sql` (индекс `(audience, slot)`) и `0017_node_probe_tcp_ports.sql` (колонка `nodes.probe_tcp_ports_json`) **аддитивные**: они не переписывают существующие таблицы и данные и не меняют применённые миграции. В БД, обновлённой веткой `cp-probe-ports-m1nas`, `0017_node_probe_tcp_ports` уже применена; при первом старте 3.6.1/3.6.2 применится `0017_availability_history_index`. Повторный запуск `Migrate` безопасен на уровне фреймворка: `schema_migrations` пропускает уже применённые версии; сами SQL-файлы не обязаны быть повторно исполняемыми (в `0015_availability.sql` используется обычный `CREATE TABLE` без `IF NOT EXISTS`). Список и порядок сверяются `make check-repo`.

Порядок выката — сначала Control Plane, затем Gate:

1. **Резервная копия.** Останови или согласованно зафиксируй CP, сохрани копию `cp.db` (с WAL) и проверь её восстановление на отдельной копии; сохрани текущие бинарники, unit-файлы, конфиги и ключи CP и Gate вне управляемого каталога. Зафиксируй версии, ревизии и SHA-256 артефактов.
2. **Control Plane.** Установи новый бинарник CP и примени миграции (`avari-control-plane migrate --config …` либо штатный запуск). Убедись, что 0015/0016/0017 применились, `/healthz` и `/readyz` отвечают, существующие пользователи/профили/операции читаются, а старые данные и outbox не повреждены. Старый бинарник CP совместим с новой аддитивной схемой; не откатывай применённые миграции вручную.
3. **Gate.** После успешного CP обнови Gate на узлах новым пакетом/бинарником (с сохранением конфигов, токена, unit и прав), перезапусти сервис и проверь `GET /v1/status`, `GET /v1/capabilities`, готовность протоколов и реальный экспорт/подключение. CP проверяет capability узла и деградирует безопасно, если старый Gate ещё не обновлён.
4. **Клиенты.** После CP и Gate обнови Web/TMA/MCP/бота при необходимости; включи уведомления о доступности и проверь создание/ротацию/отзыв профиля и доставку операции. Наблюдай ошибки outbox, lease, health и уведомлений.

Откат:

- **Откат CP.** Останови CP, верни предыдущий бинарник, unit и конфиг из резервной копии и запусти его. Аддитивные таблицы/индекс 0015–0017 можно оставить — старый CP их игнорирует; применённые миграции не редактируй и не удаляй вручную. Восстанавливай `cp.db` из резервной копии только при повреждении данных, понимая потерю изменений после снимка, и только при остановленном CP. После запуска проверь `/readyz`, вход, список профилей и операции.
- **Откат Gate.** Останови Gate, верни предыдущий бинарник/пакет, unit и конфиги из резервной копии, перезапусти и проверь активные сервисы протоколов, `capabilities`, `/v1/status` и экспорт. CP остаётся совместимым: он опирается на capability и не должен считать отсутствие нового поля ошибкой. Не откатывай CP и Gate одновременно без проверки согласованности операций; не восстанавливай устаревшие секреты/профили поверх новых отзывов и ротаций.
- **Артефакты.** Для отката используй предыдущий подписанный/сохранённый релизный архив и сверь его SHA-256 с `latest-avari-server-gate.json`; новые релизные ассеты и теги не перезаписывай.

## Пути и состояние

| Что | Путь / правило |
|---|---|
| Токен Gate | `/etc/avari-server-gate/token`, `0600`, root; symlink запрещён |
| Общее хранилище credentials Gate | `/var/lib/avari-server-gate/credentials.json`, `0600` |
| Durable-состояние каскадов | `/var/lib/avari-server-gate/cascades.json`, `0600` |
| Конфиг системного cascade actuator | `/etc/avari-server-gate/cascade-actuator.json`, `0600`, без секретов |
| Состояние установки AWG | `/var/lib/avari-server-gate/awg-install-state.json`, `0600` |
| Блокировки записи | Рядом с целевым файлом `<canonical>.lock` / явный `.operation.lock` / `.writer-lock`, `0600`; единый in-process и файловый lock для CLI/демона |
| Конфиг `mita` | `/etc/mita/server_config.json` и авторитетный `/etc/mita/server.conf.pb` |
| Конфиг и ключи CP | `/etc/avari-control-plane/config.yaml`, `master.key`, `jwt.key`, `ssh/<slug>.key`, `ssh/jump.key` (fallback/jump-хост) — `0600`; токены внешних probe-сенсоров — отдельные файлы `0600` в `/etc/avari-control-plane/probes/` (`diagnostics.external_probes[].token_file`) |
| Сенсор | бинарь `/usr/local/bin/avari-probe-sensor`, unit `avari-probe-sensor.service`, токен `/etc/avari-probe-sensor/token` (`0600`); наружу — только nginx `location = /probe` |
| База CP | `/var/lib/avari-control-plane/cp.db` (SQLite WAL) |
| Qeli API-токен Gate | `/etc/avari-server-gate/qeli-api.token`, `0600`, root; токен Qeli integration API |
| TrustTunnel credentials | `/etc/avari-trusttunnel/credentials.toml`, `0600`, root; Gate-owned |
| MCP-шлюз | своего состояния и секретов не хранит |

Конкретные пути протокольных конфигов и TLS-файлов зависят от установленного адаптера; проверяй их в коде/логах применения и не копируй пути из исторических отчётов без сверки.

## Qeli Direct

Qeli добавлен только как Direct-протокол (`qeli_direct`). Gate управляет пользователями через локальный Qeli integration API: `POST/PUT/DELETE /api/v1/users` и `POST /api/v1/share`; `users.conf` и хеши паролей остаются во владении Qeli.

Предусловия на узле:

- Установленный и запущенный Qeli с настроенным профилем (по умолчанию Gate использует профиль `default`; альтернативное имя можно передать в `spec.listener` credential).
- Integration API доступен только на loopback; по умолчанию Gate обращается к `https://127.0.0.1:8080/api/v1` (флаги `serve`: `--qeli-api-url`, `--qeli-token-file`, `--qeli-profile`, `--qeli-port`). Для loopback HTTPS допускается self-signed сертификат Qeli; не-loopback URL обязан иметь доверенный системный сертификат.
- Токен Qeli с правами на пользователей и выдачу ссылок лежит в `/etc/avari-server-gate/qeli-api.token` (`0600`). Без файла/токена операции fail-closed.
- Публичный порт профиля по умолчанию в каталоге/адаптере — `4553` (probe-порт каталога); фактический порт должен совпадать с настроенным у Qeli и доступным для клиентов.
- Gate — единственный писатель пользователей в этом контуре. Не редактируй одновременно тех же пользователей через панель Qeli: это может привести к конфликту ревизии и отклонению операции.

Экспорт `qeli_uri` вызывает `POST /api/v1/share` для конкретного пользователя и профиля; ссылка содержит секрет и отдаётся только с `no-store`. Readiness проверяй реальным экспортом/подключением официальным клиентом, а не только статусом сервиса Qeli.

## TrustTunnel Direct

TrustTunnel добавлен только как Direct-протокол (`trusttunnel_direct`). Gate не устанавливает endpoint и не генерирует его основной конфиг: оператор заранее готовит TrustTunnel с `forward_protocol.direct = {}`, TLS-сертификатом и main host.

Gate владеет и управляет:

- каталогом `/etc/avari-trusttunnel` (флаг `serve --trusttunnel-dir`) и файлом `credentials.toml` (`0600`, root);
- перезапуском unit `avari-trusttunnel` (`--trusttunnel-unit`) после каждого изменения состава пользователей;
- экспортом клиентских профилей бинарником `/opt/trusttunnel/trusttunnel_endpoint` (`--trusttunnel-endpoint`) с файлами `vpn.toml` и `hosts.toml` из того же каталога; порт в экспорте задаёт `--trusttunnel-port`.

Требования и ограничения:

- `vpn.toml` и `hosts.toml` должны указывать на Gate-owned `credentials.toml` (и при необходимости `rules.toml`), а systemd-unit должен запускать endpoint с этими файлами.
- Порт по умолчанию в каталоге/адаптере — `8444`; он должен совпадать с `listen_address` в `vpn.toml` и быть свободен. Не занимай им порт VLESS/HTTPS без явного решения.
- TrustTunnel не перезагружает credentials по SIGHUP. Поэтому добавление, ротация и отзыв пользователя перезапускают unit и разрывают активные сессии TrustTunnel. При ошибке рестарта Gate восстанавливает прежний `credentials.toml` и повторно перезапускает unit. Когда отозван последний managed-пользователь, Gate оставляет `credentials.toml` пустым и останавливает unit: endpoint не запускается с пустым списком клиентов. В unit полезно добавить `ConditionFileNotEmpty=/etc/avari-trusttunnel/credentials.toml`, чтобы пустой файл не приводил к циклу падений при загрузке; после создания первого ключа Gate снова запускает unit.
- Клиентские форматы: `trusttunnel_uri` (`tt://` deep-link, по умолчанию) и `trusttunnel_toml`. Payload — секрет, отдаётся только с `no-store`.
- Readiness проверяй фактическим подключением официального клиента и экспортом обоих форматов.

## Секреты

- Токены и пароли не передаются через argv, query string, URL или логи; только через файл `0600` и HTTP-заголовки.
- Пароли пользователей не хранятся в открытом виде там, где протокол это позволяет; хеши и секреты не попадают в ответы списков и аудит.
- Экспорт клиентского секрета — отдельное действие с `Cache-Control: no-store`. Не логируй и не кэшируй его payload; QR/ссылку передавай пользователю напрямую.
- Состояния `cascades.json` и `cascade-actuator.json` не должны содержать секретов; при добавлении полей проверяй это тестами.
- Реальные адреса, ключи и локальные заметки не коммитятся. `.vps.md` — локальная заметка, а не публичная документация.

## Проверка здоровья и готовности

| Что проверять | Как |
|---|---|
| Gate API жив | авторизованный `GET /v1/status`; токен читается только из файла |
| Capability узла | `GET /v1/capabilities`; сверяй с [`PROTOCOLS.md`](PROTOCOLS.md) |
| Протокол реально готов | установленный бинарник ожидаемой версии, активный systemd-юнит, валидный конфиг и фактический экспорт/подключение |
| Control Plane | `/healthz` (liveness), `/readyz` (проверка БД); health-loop и состояние узлов видны в админ-API |
| MCP | запрос `POST /mcp` без токена → 401; `/agent/v1/*` снаружи → 404 |
| Доступность профиля | `GET /v1/profiles/{id}` / availability в CP; не путать `active` профиля с доступностью узла |
| Диагностика блокировки узла | Админка `GET /v1/admin/nodes/{id}/diagnostics`, ручной recheck `POST .../diagnostics/recheck`, состояние сенсоров `GET /v1/admin/diagnostics`; типы `ip`/`dpi`/`tspu`/`service`, статусы `healthy` (зелёный) / `degraded` (жёлтый, частично доступен) / `unhealthy` (красный, только при полном отказе); пользователи видят только итоговый `health`. TCP-порты — per-node `probe_tcp_ports` в `nodes.yaml` (omitted → глобальный `diagnostics.tcp_ports`, `[]` → TCP-пробы отключены), fallback через `diagnostics.probe_fallback`/`ssh_jump`; блок «Диагностика и сенсоры» на странице «Узлы и каскады»; подробности и установка сенсора — [`DIAGNOSTICS.md`](DIAGNOSTICS.md) |
| Внешний probe-сенсор | На узле: `systemctl is-active avari-probe-sensor`, локально `curl http://127.0.0.1:9100/healthz`; через nginx `POST /probe` без токена → 401, с токеном из файла → 200 `{"checks":...}`; в CP — `GET /v1/admin/diagnostics` (`status=ok`, `last_ok_at`, `error_class`) |
| Fallback через M1nas (SSH jump) | С Moria: `ssh -i /etc/avari-control-plane/ssh/jump.key avari-cp@<M1NAS_IP>` не даёт shell; health-poll и диагностика видят узел `vantage=m1nas` при `gate.use_jump_fallback`/`diagnostics.probe_fallback.enabled`; в `nodes.yaml` у Hy2-only Rivendell `probe_tcp_ports: []`, у остальных `[28443]` |

`systemctl is-active` недостаточен: сервис может быть запущен со старым конфигом или не принимать клиентов. Для новых протоколов критерий готовности должен включать реальную проверку, а не только флаг установки.

## Fallback-транспорт и пробы через M1nas

Транспорт health-poll/Gate API и диагностические пробы могут идти через отдельный
SSH jump-хост (M1nas), если прямой путь Moria→узел заблокирован по IP/протоколу.
Условия и ограничения:

- Конфиг: `ssh_jump` (host/port/user/key_file/host_key_pin/connect_timeout_ms),
  `gate.use_jump_fallback: true` и/или `diagnostics.probe_fallback.enabled: true`.
  IP/ключи в коде не зашиты; ключ только файлом `0600` (symlink/group/other
  отклоняются), host key pin обязателен для jump-хоста и для каждого узла,
  auto-accept запрещён.
- Gate API: прямой SSH пробуется первым; fallback открывает
  `CP → M1nas → direct-tcpip node:22 → SSH узла (pin + ключ узла) → direct-tcpip
  127.0.0.1:9081`. Fallback/повтор выполняются только при ошибке подключения до
  отправки HTTP-запроса; после отправки запроса повторов нет (outbox разрешает
  неопределённость по `operation_id`/`GetOperation`). `HTTPTransport`/`gate_url`
  не меняется. На jump-пути CP сначала читает server SSH banner с таймаутом
  `gate.connect_timeout_ms` и лишь затем запускает SSH handshake (клиентский
  version string не уходит раньше server banner; фиксированного sleep нет).
- Health-poll дебаунсится: `healthy → unhealthy` только после
  `gate.health_failure_threshold` (default 3) подряд сбоев, возврат в `healthy` —
  после `gate.health_success_threshold` (default 2) подряд успехов;
  `circuit_open` счётчики не меняет, аудит `node.unreachable`/`node.healthy` — только
  по фактическому переходу.
- Диагностика: fallback-проба запускается при `timeout`/`error`/`reset` прямого
  control TCP-probe (не при `ok`/`refused`), идёт к тем же эффективным портам и
  помечается `vantage=m1nas`, `vantage_kind=ru`. Если Moria не видит, а M1nas
  видит — это проблема пути/блокировки со стороны Moria (`degraded`, не
  `blocked/ip`); если не видит и M1nas — основание для `blocked/ip`/недоступности.

Ops-шаги (выполняет эксплуатация/координатор; в репозитории только примеры с
заполнителями):

```bash
# 1) Moria: отдельный ключ jump-хоста, 0600, без пароля
install -d -o avari-control-plane -g avari-control-plane -m 0700 /etc/avari-control-plane/ssh
ssh-keygen -t ed25519 -N '' -f /etc/avari-control-plane/ssh/jump.key
chmod 0600 /etc/avari-control-plane/ssh/jump.key
# host key pin M1nas — из ssh-keyscan/известного ключа, не auto-accept
ssh-keyscan -t ed25519 <M1NAS_IP>    # сверить отпечаток, прописать ssh_jump.host_key_pin

# 2) M1nas: публичный ключ CP (jump.key.pub) в ~avari-cp/.ssh/authorized_keys
#    restrict,port-forwarding,permitopen="<NODE_IP>:22",permitopen="<NODE_IP>:<PROBE_PORT>"
#    (по строке/набору permitopen на каждый узел; shell/pty/agent/X11 запрещены)

# 3) Узел: вторая строка в authorized_keys с тем же публичным ключом CP (ключа узла)
#    restrict,port-forwarding,permitopen="127.0.0.1:9081",from="<M1NAS_IP>" ssh-ed25519 AAAA... <slug>
#    (первая строка с from="<MORIA_IP>" остаётся для прямого пути)

# 4) Moria: применить конфиг (gate.use_jump_fallback / diagnostics.probe_fallback)
#    и перезапустить avari-control-plane; проверить health-poll и node diagnostics.
```

Проверка: `GET /v1/admin/nodes/{id}/diagnostics` показывает checks с
`vantage=m1nas`; при ошибке jump-хоста появляется `layer=sensor`,
`outcome=error`, `error_class=fallback_*`, который не классифицирует узел как
заблокированный. Токены и приватные ключи не передаются в argv, URL и логи.

## Изменение, откат и восстановление

1. Зафиксируй текущее состояние: версия бинарника, unit, конфиги, хеши/ревизии.
2. Применяй изменение через Gate/CP-контур, а не ручной правкой управляемого файла; для конфигов используй backup, атомарную замену и общую каноническую блокировку писателей (`internal/platform/lock`, `internal/platform/sys`).
3. При ошибке применения Gate обязан откатить конфиг и состояние службы. Если откат не подтверждён наблюдением, не считай операцию успешной и не запускай второй писатель.
4. В CP потеря ответа не означает отмену: операция остаётся в outbox и сверяется по `operation_id`/credential; не создавай дубликат вручную.
5. После отката проверь: сервис активен, конфиг соответствует прежней ревизии, capability и экспорт работают, секреты не раскрыты в логах.
6. Для изменения протокола или datapath добавь датированное evidence (VM/стенд, версии, команды, результат) и обнови [`PROTOCOLS.md`](PROTOCOLS.md).

## Где искать дальше

- Протоколы и ограничения: [`PROTOCOLS.md`](PROTOCOLS.md)
- Код и модули: [`APP_MAP_SERVER.md`](APP_MAP_SERVER.md)
- API: [`API.md`](API.md)
- Архитектура и инварианты: [`okf/index.md`](okf/index.md)
- Решения: [`adr/`](adr/)
- История и доказательства: [`archive/cluster-release/`](archive/cluster-release/), [`archive/cluster-v2/`](archive/cluster-v2/), [`archive/`](archive/README.md)
