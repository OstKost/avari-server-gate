# Диагностика недоступности серверов (DPI / ТСПУ / IP)

Дата снимка: **2026-12-27**. Статус: **актуально**.

Полная матрица показателей здоровья серверов (сеть и протоколы, сервисы узла, egress/каскады, ёмкость, CP и инвентарь), легенда статусов и правила агрегации — в [`HEALTH_MATRIX.md`](HEALTH_MATRIX.md).

## Назначение

Control Plane отделяет сетевое наблюдение Gate от клиентской доступности узла. Активные
TCP/TLS/протокольные пробы и данные внешних точек классифицируют причину недоступности:

| `block_type` | Что означает | Типичная картина проб |
|---|---|---|
| `none` | Узел доступен | TCP/TLS/протокол `ok`, Gate отвечает |
| `ip` | IP/порт недоступен со всех точек | TCP `timeout`/`refused`/`reset` на всех vantage; полный `blocked`, только если и Gate недоступен |
| `dpi` | TCP соединяется, но TLS/протокол режется | TCP `ok`, TLS/протокол `reset`/`blocked`; при работающем Gate/части точек — `degraded` |
| `tspu` | Блокировка ТСПУ на сетях РФ | RU-точка `timeout`/`blocked`, внешняя или контрольная `ok` — `degraded` (частично доступен) |
| `service` | Сеть/часть сервисов не отвечает | TCP `ok`, Gate `unreachable`; либо Gate `ok`, но клиентские порты закрыты/отказывают (`refused`) — жёлтый `degraded`, а не полный `blocked` |
| `unknown` | Недостаточно данных / частичные сбои | сбой только с одной точки (`control`) или смешанные результаты без однозначной картины (`verdict=degraded`) |

Итог классификации: `verdict` (`available|blocked|degraded|unknown`), `block_type`,
`confidence` (`low|medium|high`), `summary` и `effective_health`.

### Три цвета статусов

| Цвет | `verdict` | `effective_health` | Когда выставляется |
|---|---|---|---|
| Зелёный | `available` | `healthy` | Gate отвечает и все сетевые пробы успешны (либо сетевых проб ещё нет, но Gate доступен) |
| Жёлтый (частично доступен) | `degraded` | `degraded` | Что-то работает, а что-то нет: Gate ok при части/всех неуспешных клиентских портах или протоколах (включая `refused` 28443), часть vantage-точек видит узел, часть нет (`tspu`/`unknown`), смешанные `ok`/`timeout`/`refused`, либо сеть отвечает при недоступном Gate |
| Красный | `blocked` | `unhealthy` | Не работает ничего: Gate недоступен **и** все сетевые пробы неуспешны (либо проб нет и Gate недоступен) |
| — | `unknown` | health из Gate | Проверка ещё не запускалась; недостаточно данных |

`effective_health` — единый итоговый статус для пользователя и админки:
`healthy` → зелёный, `degraded` → жёлтый «Частично доступен», `unhealthy` → красный
«Недоступен». Частично доступный узел (`degraded`) остаётся пригодным для маршрутизации:
он учитывается в availability/каскадах/выборе узла как доступный с предупреждением, а не
исключается из пула, как полностью недоступный (`unhealthy`). В админ-API
`Node.diagnostics.effective_health`, `NodeDisplay.health` и `NodeHealth.state` содержат
`degraded`; сырой `Node.health.state` по-прежнему отражает только доступность Gate.

## Кому что видно

- **Администратор:** `GET /v1/admin/nodes` → `Node.diagnostics`; детальная история —
  `GET /v1/admin/nodes/{node_id}/diagnostics`; ручной запуск —
  `POST /v1/admin/nodes/{node_id}/diagnostics/recheck`; состояние диагностики и
  сенсоров — `GET /v1/admin/diagnostics` (без токенов и `token_file`). В админке:
  страница «Узлы и каскады» → блок «Диагностика и сенсоры» (конфиг, control-точка,
  `external_probes` со статусом работает/ошибка, последним ответом и `error_class`)
  и вклад точек control/ru/global в карточке узла; «Мониторинг» →
  инспектор/«Детальная проверка», а также подсказка в пульте маршрутов. Видны
  `block_type`, сырые `checks` (vantage, layer, outcome, latency), история и рекомендации.
- **Пользователь:** только итоговый статус `health` в `/v1/availability` и
  `/v1/public/topology` (без `block_type`, `checks` и `vantage`). Полностью недоступный
  узел отдаётся как `unhealthy`, частично доступный — как `degraded` (жёлтый), полностью
  рабочий — как `healthy`. На схеме «Архитектура» и в карточках серверов показываются
  зелёный/жёлтый/красный статусы; при наведении на сервер на схеме — минимальная
  подсказка: имя, итоговый статус и время проверки.

## Точки наблюдения

Встроенный `NetworkDiagnosticProber` с Control Plane проверяет:
- TCP-порты узла из эффективного per-node списка `probe_tcp_ports`; если поле у узла
  не задано — глобальный `diagnostics.tcp_ports` (по умолчанию `[28443]`);
- TLS-handshake с SNI домена узла для `diagnostics.tls_probes` (по умолчанию пусто;
  указывайте только реальный TLS-over-TCP порт — Hysteria 2 использует UDP/QUIC 8443
  и проверяется внешним `protocol`-сенсором);
- Gate через существующий health-poll (`layer=gate`, `vantage=control`);
- при `timeout`/`error`/`reset` прямого control TCP-probe — дополнительную контрольную
  пробу тех же портов через `diagnostics.probe_fallback` (SSH jump-хост, например M1nas).

### Per-node список TCP-портов (`probe_tcp_ports`)

У каждого узла в `nodes.yaml`/БД есть опциональное поле `probe_tcp_ports` (tri-state):

| Значение | Смысл |
|---|---|
| поле не задано (`nil` / `null` в admin API) | Используется глобальный `diagnostics.tcp_ports` |
| явный список, например `[28443]` | Проверяются только эти TCP-порты |
| явный пустой список `[]` | TCP-пробы для узла не выполняются (например Hy2-only узел: TCP-порта протокола нет, UDP/QUIC 8443 проверяется отдельным сенсором) |

Эффективный список применяется и к встроенному `NetworkDiagnosticProber`, и к
`externalProbeRequest.ports`, отправляемому внешним сенсорам. Наличие порта `28443`
больше не выводится из capability `mieru`: узел с Hy2-only и `probe_tcp_ports: []`
не получает ложный `refused` по 28443. `nodes.yaml` для всех узлов Moria должен
содержать явное значение: `[]` для Rivendell (Direct Hysteria2 only), `[28443]`
для остальных узлов с Mieru Direct. Админ может изменить список через
`PATCH /v1/admin/nodes/{id}` (`probe_tcp_ports`; `null` сбрасывает override на
глобальный fallback).

### Mieru Direct lazy-idle

Перед пробами CP для каждого узла запрашивает Gate `GET /v1/status` и использует
только блок `mita` (без секретов); ошибка запроса статуса не прерывает диагностику.
Если mita установлена/готова (`daemon_running=true` или `installed && systemd_active`),
`proxy_running=false` и `users_count=0`, это штатный lazy-idle: mita не запускает
прокси без пользователей. В таком состоянии TCP-порт Mieru Direct (`mita.port`,
по умолчанию `28443`) исключается из control-пробы и из списка `ports` для внешних
сенсоров, но только если он входит в эффективный список `probe_tcp_ports`/глобальный
`diagnostics.tcp_ports` этого узла. Пропуск не добавляет `ok`/`fail` check, а
остальные порты, TLS-пробы и сенсоры проверяются как обычно. При
`proxy_running=true` или `users_count>0`, а также если статус Gate получить не
удалось, порт проверяется штатно — отказ по-прежнему классифицируется как
`degraded/service`.

### Fallback-проба через M1nas (подозрение на IP-блокировку Moria)

Если прямой control TCP-probe с Moria вернул `timeout`/`host_unreachable`/`error`/
`reset` (не `ok` и не `refused`), CP дополнительно проверяет **те же эффективные
TCP-порты** через SSH jump-хост (`ssh_jump`, например M1nas): CP открывает SSH к
jump-хосту и делает `direct-tcpip` к `ip:port` узла. Порт на M1nas публиковать не
нужно; секреты — только файл ключа `0600`, host key pin jump-хоста обязателен,
auto-accept запрещён. Результат помечается отдельной точкой `vantage=m1nas`,
`vantage_kind=ru` (id/kind настраиваются). Ошибка самого jump-хоста (недоступен,
неверный pin/ключ, запрет forwarding) фиксируется как `layer=sensor`,
`outcome=error`, `error_class=fallback_*` и не считается отказом узла.

Правила вердикта:

- Moria (`control`) timeout, а `m1nas` видит порт (`ok`) — это **не** `blocked/ip`,
  а `degraded` с `block_type=unknown` и пояснением «проблема пути/блокировки со
  стороны Moria»; узел остаётся частично доступным.
- И Moria, и `m1nas` не видят порт (`timeout`/`error`/`refused`) и Gate недоступен —
  основание для `blocked/ip`/недоступности; если Gate доступен — `degraded/service`.
- `refused` и `ok` прямой пробы fallback не запускают.

```yaml
ssh_jump:
  host: 192.0.2.40            # например M1nas; реальный адрес — вне репозитория
  port: 22
  user: avari-cp
  key_file: /etc/avari-control-plane/ssh/jump.key   # 0600, не symlink
  host_key_pin: "ssh-ed25519 AAAAC3... example"
  connect_timeout_ms: 3000
diagnostics:
  probe_fallback:
    enabled: true
    id: m1nas
    vantage_kind: ru
    timeout_ms: 2000
```

### Health-poll/Gate API через M1nas

Тот же `ssh_jump` может использоваться как альтернативный транспорт Gate API:
`gate.use_jump_fallback: true`. Прямой SSH-путь Moria→узел пробуется первым; только
при ошибке подключения/таймауте **до отправки HTTP-запроса** CP открывает канал
через jump-хост (`CP → M1nas SSH → direct-tcpip node:22 → SSH узла с прежним host
key pin → direct-tcpip 127.0.0.1:9081`). После отправки запроса повторов и fallback
нет (защита от дублей мутаций; outbox по-прежнему сверяет `operation_id`). Host key
pin узла и jump-хоста проверяются всегда; `HTTPTransport` для `gate_url` (fake/dev)
не меняется. Circuit breaker учитывает итог комбинированного пути.

На jump-пути перед `ssh.NewClientConn` CP детерминированно читает server SSH banner
(`SSH-2.0-...\r\n`) с таймаутом `gate.connect_timeout_ms` и только затем передаёт
SSH-клиенту обёртку, которая отдаёт уже прочитанный banner первым `Read`; клиентский
version string уходит после server banner, поэтому гонка handshake на пути
M1nas→узел не зависит от фиксированного sleep. Ошибка/таймаут/EOF при чтении banner
до handshake классифицируются как `timeout`/`connect_failed` (после отправки
HTTP-запроса повторов и fallback по-прежнему нет).

Health-poll дебаунсится (гистерезис): узел в состоянии `healthy` не переводится в
`unhealthy`/`gate_reachable=0` по одиночному `connect_failed`/`timeout`, а только
после `gate.health_failure_threshold` (по умолчанию 3) подряд неуспешных проверок;
возврат в `healthy` — после `gate.health_success_threshold` (по умолчанию 2) подряд
успешных. Оба порога должны быть > 0. Ошибка `circuit_open` (открытый breaker) не
считается отдельным сетевым отказом: она не меняет счётчики и не переводит
healthy-узел в unhealthy. Аудит `node.unreachable`/`node.healthy` пишется только по
фактическому переходу состояния, а не на каждый промах; счётчики хранятся в памяти
CP и сбрасываются при его рестарте.

Ops-шаги на M1nas и узлах (ключи и IP — вне репозитория, потоком/файлами `0600`):

1. На Moria сгенерировать отдельный Ed25519 ключ jump-хоста в
   `/etc/avari-control-plane/ssh/jump.key` (`0600`), прописать `ssh_jump` и pin
   host key M1nas (из `ssh-keyscan`/известного ключа, без auto-accept).
2. На M1nas добавить публичный ключ CP в `authorized_keys` с
   `restrict,port-forwarding` и `permitopen` только на нужные пары
   `node_ip:22` (health/Gate API) и `node_ip:<probe_tcp_port>` (fallback-проба).
3. На каждом узле добавить в `authorized_keys` вторую строку с тем же публичным
   ключом CP: `restrict,port-forwarding,permitopen="127.0.0.1:9081",from="<M1NAS_IP>"`.
4. Проверить с Moria: `ssh -i ... -p 22 avari-cp@<M1NAS_IP>` не даёт shell
   (`restrict`), а health-poll/диагностика видят узел через `m1nas`; токены и
   приватные ключи не попадают в argv/логи.

Внешние точки задаются в конфиге CP и вызываются по HTTP POST. Это позволяет сравнить
российскую и внешнюю сеть для определения ТСПУ:

```yaml
diagnostics:
  enabled: true
  interval_seconds: 120
  timeout_ms: 1500
  stale_after_seconds: 600
  notify_cooldown_minutes: 60
  tcp_ports: [28443]
  tls_probes: []
  external_probes:
    - id: ru-mts
      vantage_kind: ru      # ru | global
      url: http://127.0.0.1:9100/probe
      token_file: /etc/avari-control-plane/probes/ru.token
      timeout_ms: 2000
    - id: global-fra
      vantage_kind: global
      url: http://127.0.0.1:9101/probe
```

Контракт сенсора: CP отправляет JSON:

```json
{
  "node_id": "...",
  "slug": "bree",
  "ip": "192.0.2.12",
  "domain": "bree.example.invalid",
  "protocols": ["mieru", "hy2", "awg"],
  "ports": [28443],
  "timeout_ms": 1500
}
```

Сенсор отвечает `{"checks":[{"layer":"tcp","target":"192.0.2.12:28443","protocol":"mieru","outcome":"ok","latency_ms":24,"checked_at":"2026-12-27T00:00:00Z"}]}`.
`layer`: `tcp|tls|protocol`; `outcome`: `ok|timeout|reset|refused|blocked|error`.
`vantage` и `vantage_kind` принудительно берутся из конфига CP; `layer=sensor` с
`outcome=error` фиксирует недоступность самого сенсора и не участвует в классификации.
Токен читается из `token_file` (`0600`) и передаётся только заголовком `Authorization`
(не логируется и не возвращается в API).

### Health Matrix и контракт сенсора v2

При `diagnostics.health_matrix_shadow: true` CP проверяет только включённые настроенные узлы по их IP и capabilities. Mieru использует TCP и статус mita, Hy2 — QUIC с SNI, AWG — UDP по фактическим listen-port интерфейсов. TrustTunnel поддерживает проверку TLS с ALPN h2 и QUIC по явной настройке. Qeli поддерживает TCP и явно заданные UDP/QUIC endpoints. Для нестандартного транспорта или порта задайте `diagnostics.health_probe_overrides` с ключом slug и элементами `protocol`, `transport`, `port`. Единичный UDP timeout оставляет доступность AWG неопределённой.

Сенсоры по умолчанию получают legacy TCP-запрос. После обновления сенсора и настройки `--targets-file` или `AVARI_PROBE_TARGETS_FILE` укажите `contract_version: 2` в записи `diagnostics.external_probes` CP. Файл содержит явный допуск IP, SNI и допустимых сочетаний протокола, транспорта и порта.

```json
{
  "192.0.2.12": {
    "domain": "node.example.com",
    "targets": [
      {"protocol": "hy2", "transport": "quic", "port": 8443},
      {"protocol": "awg", "transport": "udp", "port": 49100}
    ]
  }
}
```

Для v2 CP отправляет `POST /probe` с тем же Bearer-заголовком, без `ports` или с `ports: null`.

```json
{
  "contract_version": 2,
  "node_id": "example-node-id",
  "slug": "example-node",
  "ip": "192.0.2.12",
  "domain": "node.example.com",
  "targets": [{"protocol": "hy2", "transport": "quic", "port": 8443}],
  "timeout_ms": 1500
}
```

```json
{
  "checks": [{
    "layer": "quic", "target": "192.0.2.12:8443", "protocol": "hy2",
    "outcome": "ok", "latency_ms": 42, "error_class": "quic_initial",
    "checked_at": "2026-12-30T12:00:00Z"
  }]
}
```

Сенсор ограничивает запрос восемью уникальными сочетаниями и проверяет весь список до отправки пакетов. Несовпадение с файлом допуска возвращает `403`. CP проверяет, что результат v2 соответствует запрошенному IP, транспорту, протоколу и порту. Системный DNS и до трёх дополнительных `health_dns_resolvers` формата `IP:port` опрашиваются не чаще раза в пять минут. Настроенные `tls_probes` проверяются с тем же интервалом, срок действия сертификата — раз в шесть часов.

### Сервис сенсора `avari-probe-sensor`

В репозитории есть готовый Go-сервис (`cmd/avari-probe-sensor`,
`internal/probesensor`): `POST /probe` с Bearer-токеном из файла `0600` и
открытый `GET /healthz` только для локального мониторинга. В legacy-режиме сенсор выполняет
TCP-подключения к `ip:port` из запроса,
ограничивает порты фиксированным списком `80, 443, 8443, 28443` и таймаут
верхней границей 3 секунды (по умолчанию `timeout_ms=1500`). Возвращает
`checks` с `layer=tcp`, `target=ip:port`, `protocol` (если порт однозначно
сопоставлен с протоколом из запроса), `outcome`, `latency_ms`, `checked_at`.

Сборка и установка на узле-сенсоре (например, отдельный узел для `global` вне РФ
и узел для `ru` в РФ; адрес и домен берутся из существующего HTTPS-vhost узла,
DNS не меняется):

```bash
# на машине сборки
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath \
  -o dist/avari-probe-sensor ./cmd/avari-probe-sensor

# на узле-сенсоре (root)
install -m 0755 avari-probe-sensor /usr/local/bin/avari-probe-sensor
id avari-probe-sensor >/dev/null 2>&1 || \
  useradd --system --no-create-home --shell /usr/sbin/nologin avari-probe-sensor
install -d -o avari-probe-sensor -g avari-probe-sensor -m 0700 /etc/avari-probe-sensor
install -m 0644 packaging/avari-probe-sensor.service /etc/systemd/system/avari-probe-sensor.service
# токен генерируется случайным и не печатается в лог/argv
umask 077
openssl rand -hex 32 > /etc/avari-probe-sensor/token
chown avari-probe-sensor:avari-probe-sensor /etc/avari-probe-sensor/token
chmod 0600 /etc/avari-probe-sensor/token
systemctl daemon-reload && systemctl enable --now avari-probe-sensor
```

Сенсор слушает `127.0.0.1:9100` (`--listen` / `AVARI_PROBE_LISTEN`), путь к
токену — `/etc/avari-probe-sensor/token` (`--token-file` /
`AVARI_PROBE_TOKEN_FILE`); при старте проверяется, что файл токена `0600` и не
симлинк. Наружу публикуется только `POST /probe` через существующий nginx vhost
узла — пример сниппета: `packaging/avari-probe-sensor.nginx.conf`
(`location = /probe` → `127.0.0.1:9100`, тело ≤ 64 KiB, `Authorization`
проксируется как есть и не пишется в access_log). После правки nginx:
`nginx -t && systemctl reload nginx`.

Токен с узла копируется на Moria в отдельный файл `0600` для CP (потоком по SSH,
не через argv/вывод):

```bash
install -d -o avari-control-plane -g avari-control-plane -m 0700 \
  /etc/avari-control-plane/probes
ssh root@global-sensor.example.invalid cat /etc/avari-probe-sensor/token | \
  ssh root@moria.avari.dev 'umask 077; cat > /etc/avari-control-plane/probes/global.token; \
  chown avari-control-plane:avari-control-plane /etc/avari-control-plane/probes/global.token'
```

В `config.yaml` CP прописываются HTTPS URL сенсоров и их `token_file`:

```yaml
diagnostics:
  enabled: true
  interval_seconds: 120
  timeout_ms: 1500
  stale_after_seconds: 600
  notify_cooldown_minutes: 60
  tcp_ports: [28443]
  tls_probes: []
  external_probes:
    - id: ru-node
      vantage_kind: ru
      url: https://ru-sensor.example.invalid/probe
      token_file: /etc/avari-control-plane/probes/ru.token
      timeout_ms: 2000
    - id: global-node
      vantage_kind: global
      url: https://global-sensor.example.invalid/probe
      token_file: /etc/avari-control-plane/probes/global.token
      timeout_ms: 2000
```

`GET /v1/admin/diagnostics` агрегирует последние снимки диагностики узлов и
показывает по каждому сенсору `status` (`ok|error|unknown`), `working`,
`last_checked_at`, `last_ok_at`, `last_error_at` и `error_class`
(`sensor_timeout`, `token_unavailable`, `sensor_http_401`, `sensor_http_500`,
`sensor_bad_response`, `sensor_empty` и т.п.). Ошибка самого сенсора не
участвует в классификации узла; в этом случае узел остаётся `degraded`, а
в админке видно, что сенсор красный и требует внимания.

## Хранение и жизненный цикл

- Миграции `0012_node_diagnostics.sql` и `0013_node_diagnostic_notifications.sql`:
  `node_diagnostics` (последний снимок на узел), `node_diagnostic_runs` (история,
  `source=auto|manual`) и `node_diagnostic_notify_state` (антиспам уведомлений).
  Миграция `0017_node_probe_tcp_ports.sql` добавляет `nodes.probe_tcp_ports_json`
  (NULL = глобальный fallback, `[]` = TCP-пробы отключены).
- `internal/background.DiagnosticsLoop` запускается в `serve` при `diagnostics.enabled: true`
  (`interval_seconds` ± jitter); ручной recheck обновляет Gate health и выполняет пробы
  синхронно.
- Смена `verdict`/`block_type` пишется в аудит как `node.diagnostics_changed`; ручной
  запуск — `node.diagnostics_recheck`.
- Фоновые переходы `up → down` и `down → up` (полный отказ: `blocked`/`unhealthy`) ставят
  админам (`telegram_bot.allowed_user_ids`) уведомления в Telegram-аутбокс
  `node_unavailable` / `node_recovered` (доставляет `avari-bot`); переход в жёлтый
  `degraded` не считается полной аварией и не вызывает тревогу.
  Те же переходы создают пользовательские уведомления всем active-пользователям с
  привязанным Telegram: в `telegram_user_notifications` попадают только безопасные
  поля (имя, страна, обобщённая причина, агрегат отзывов), `block_type` и детали проб
  остаются в админском контуре. Затронутость профилей рассчитывается по прямым
  узлам и каскадам (entry и активный Exit); кнопки статистики отображаются только
  затронутым, голоса пишутся в `availability_feedback` и не влияют на статус узла.
  Пользователь может отключить уведомления через `GET/PATCH
  /v1/me/availability-notifications`; отключённые и неактивные аккаунты
  пропускаются, узлы `admin_only`/`billing_exclusive` фильтруются по доступу.
  Антиспам: одно событие на переход, `notified_down` и `last_notified_at` хранятся в
  `node_diagnostic_notify_state`; повторные события и флаппинг подавляются окном
  `diagnostics.notify_cooldown_minutes` (по умолчанию 60 минут). Recovery уходит только
  если об outage реально уведомили; ручной recheck не меняет состояние уведомлений.
  Тревоги с `confidence=low` или `block_type=unknown` не отправляются — одиночная
  контрольная точка без внешних сенсоров не должна вызывать ложные срабатывания.
- Секреты и ключи клиентов не попадают в `checks` и ответы; сырые адреса узлов видны
  только в админском контуре.

## Проверки

```bash
cd control-plane && go test ./...
cd web && npm test -- diagnostics.test.tsx && npm run build
```

Покрыто: per-node `probe_tcp_ports` (omitted → глобальный, явный список, явный `[]`,
сериализация в admin API и внешний `ports`, seed/store round-trip), fallback-проба
через `m1nas` (успех/таймаут/недоступность jump-хоста/отсутствие конфига/`refused`
не триггерит) и итоговый вердикт (Moria timeout + M1nas ok → не `blocked/ip`; оба
не видят → `blocked/ip` при недоступном Gate), SSH jump-транспорт с pin обоих хостов,
запрет повторной отправки мутации после отправки запроса, чистая классификация
IP/DPI/ТСПУ/service/degraded, включая пограничные случаи partial/жёлтый (Gate ok +
`refused` со всех точек, смешанные `ok`/`refused` по портам, часть vantage-точек видит
узел, Gate down при работающих пробах и красный только при полном отказе), реальные TCP/TLS-пробы через локальный TLS-listener и DPI-reset сразу
после TCP-connect, effective health (`degraded` в пользовательской доступности и
топологии) без утечки `block_type`/probe-деталей, админский GET/recheck и история,
контракт внешнего сенсора и `GET /v1/admin/diagnostics` без утечки токенов/`token_file`,
сервис сенсора (`401` без токена, `healthz`, TCP `ok/refused/timeout`, allowlist портов,
`0600` токен-файл), Telegram-уведомления `node_unavailable`/`node_recovered` только при
полном отказе с cooldown и подавлением флаппинга и ручного recheck, формат сообщений
`avari-bot`, жёлтые/зелёные/красные статусы на схеме «Архитектура» и карточках узлов,
блок «Диагностика и сенсоры»/вклад точек на странице узлов, детальная админ-панель и
mock-сценарий.
