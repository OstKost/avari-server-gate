# Эксплуатация: порты, пути, секреты, проверки

Дата снимка: **2026-12-29**.

Это эксплуатационный минимум и карта ссылок. Детали протоколов — в [`PROTOCOLS.md`](PROTOCOLS.md), развёртывание Control Plane — в [`control-plane/README.md`](../control-plane/README.md), MCP — в [`MCP.md`](MCP.md). Лабораторные скрипты `ops/cluster-v2` и отчёты `docs/cluster-v2` не являются production-runbook.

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

## Сборка и проверки

```bash
# Gate (корневой Go-модуль)
go test -race -count=1 ./...
go vet ./...
make package          # linux/amd64 tar.gz + systemd unit

# Control Plane
make cp-build
cd control-plane && go test -race -count=1 ./... && go vet ./...

# Внешний probe-сенсор (корневой модуль)
make probe-build
go test -race -count=1 ./internal/probesensor ./cmd/avari-probe-sensor
go vet ./internal/probesensor ./cmd/avari-probe-sensor

# MCP-шлюз
make mcp-build
cd mcp && go test -race -count=1 ./... && go vet ./...

# Web (если менялся интерфейс)
cd web && npm test && npm run build
```

Проверка документации и согласованности выполняется из корня:

```bash
make sync-version     # обновить сгенерированные версии из VERSION
make fmt-check        # gofmt всех модулей; ошибка gofmt роняет проверку
python3 scripts/check_docs.py
make check-repo
```

## Установка и обновление: общие правила

- Gate собирается как отдельный бинарник; установка выполняется через `avari-server-gate setup` (root), токен создаётся в `/etc/avari-server-gate/token` с режимом `0600`. Подробности CLI — в [`README.md`](../README.md).
- Gate остаётся единственным писателем своих конфигов. Не редактируй одновременно `mita`, Hysteria, AWG или VLESS-конфиги вручную, пока Gate управляет сервисом. Legacy- и credential-писатели одного файла сериализуются единой канонической блокировкой (`internal/platform/lock`, in-process + flock), а запись, права/владелец, backup и восстановление выполняются через `internal/platform/sys`.
- Control Plane разворачивается по шагам из [`control-plane/README.md`](../control-plane/README.md): `init`, миграции, SSH-ключи и токены узлов, systemd, nginx, backup. Миграции аддитивные и применяются при старте/`migrate`.
- MCP включается отдельным флагом `mcp.enabled` и не обязателен для работы Gate/CP. Порядок включения и откат — в [`MCP.md`](MCP.md).
- Перед обновлением сохраняй текущий бинарник, unit и конфиги вне управляемого каталога; после обновления проверяй не только `systemctl active`, но и readiness протокола.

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
| Конфиг и ключи CP | `/etc/avari-control-plane/config.yaml`, `master.key`, `jwt.key`, `ssh/<slug>.key` — `0600`; токены внешних probe-сенсоров — отдельные файлы `0600` в `/etc/avari-control-plane/probes/` (`diagnostics.external_probes[].token_file`) |
| Сенсор | бинарь `/usr/local/bin/avari-probe-sensor`, unit `avari-probe-sensor.service`, токен `/etc/avari-probe-sensor/token` (`0600`); наружу — только nginx `location = /probe` |
| База CP | `/var/lib/avari-control-plane/cp.db` (SQLite WAL) |
| MCP-шлюз | своего состояния и секретов не хранит |

Конкретные пути протокольных конфигов и TLS-файлов зависят от установленного адаптера; проверяй их в коде/логах применения и не копируй пути из исторических отчётов без сверки.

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
| Диагностика блокировки узла | Админка `GET /v1/admin/nodes/{id}/diagnostics`, ручной recheck `POST .../diagnostics/recheck`, состояние сенсоров `GET /v1/admin/diagnostics`; типы `ip`/`dpi`/`tspu`/`service`, статусы `healthy` (зелёный) / `degraded` (жёлтый, частично доступен) / `unhealthy` (красный, только при полном отказе); пользователи видят только итоговый `health`. Настройка точек — `diagnostics` в `config.yaml`, блок «Диагностика и сенсоры» на странице «Узлы и каскады»; подробности и установка сенсора — [`DIAGNOSTICS.md`](DIAGNOSTICS.md) |
| Внешний probe-сенсор | На узле: `systemctl is-active avari-probe-sensor`, локально `curl http://127.0.0.1:9100/healthz`; через nginx `POST /probe` без токена → 401, с токеном из файла → 200 `{"checks":...}`; в CP — `GET /v1/admin/diagnostics` (`status=ok`, `last_ok_at`, `error_class`) |

`systemctl is-active` недостаточен: сервис может быть запущен со старым конфигом или не принимать клиентов. Для новых протоколов критерий готовности должен включать реальную проверку, а не только флаг установки.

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
- Решения: [`adr/`](adr/)
- История и доказательства: [`cluster-release/`](cluster-release/), [`cluster-v2/`](cluster-v2/)
