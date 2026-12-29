# Эксплуатация: порты, пути, секреты, проверки

Дата снимка: **2026-12-26**.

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
go test -race ./...
go vet ./...
make package          # linux/amd64 tar.gz + systemd unit

# Control Plane
cd control-plane && go test ./... && go vet ./...

# Внешний probe-сенсор (корневой модуль)
go test ./internal/probesensor ./cmd/avari-probe-sensor
go vet ./internal/probesensor ./cmd/avari-probe-sensor

# MCP-шлюз
cd mcp && go test ./... && go vet ./...

# Web (если менялся интерфейс)
cd web && npm test && npm run build
```

Проверка документации выполняется из корня:

```bash
python3 scripts/check_docs.py
```

## Установка и обновление: общие правила

- Gate собирается как отдельный бинарник; установка выполняется через `avari-server-gate setup` (root), токен создаётся в `/etc/avari-server-gate/token` с режимом `0600`. Подробности CLI — в [`README.md`](../README.md).
- Gate остаётся единственным писателем своих конфигов. Не редактируй одновременно `mita`, Hysteria, AWG или VLESS-конфиги вручную, пока Gate управляет сервисом.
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
| Конфиг `mita` | `/etc/mita/server_config.json` и авторитетный `/etc/mita/server.conf.pb` |
| Конфиг и ключи CP | `/etc/avari-control-plane/config.yaml`, `master.key`, `jwt.key`, `ssh/<slug>.key`, `ssh/jump.key` (fallback/jump-хост) — `0600`; токены внешних probe-сенсоров — отдельные файлы `0600` в `/etc/avari-control-plane/probes/` (`diagnostics.external_probes[].token_file`) |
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
2. Применяй изменение через Gate/CP-контур, а не ручной правкой управляемого файла; для конфигов используй backup и атомарную замену.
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
