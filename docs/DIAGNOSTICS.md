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
- TCP-порт Mieru Direct `28443` из `diagnostics.tcp_ports` (по умолчанию `[28443]`);
- TLS-handshake с SNI домена узла для `diagnostics.tls_probes` (по умолчанию пусто;
  указывайте только реальный TLS-over-TCP порт — Hysteria 2 использует UDP/QUIC 8443
  и проверяется внешним `protocol`-сенсором);
- Gate через существующий health-poll (`layer=gate`, `vantage=control`).

### Mieru Direct lazy-idle

Перед пробами CP для каждого узла запрашивает Gate `GET /v1/status` и использует
только блок `mita` (без секретов); ошибка запроса статуса не прерывает диагностику.
Если у узла есть capability `mieru`, а mita установлена/готова (`daemon_running=true`
или `installed && systemd_active`), `proxy_running=false` и `users_count=0`, это
штатный lazy-idle: mita не запускает прокси без пользователей. В таком состоянии
TCP-порт Mieru Direct (`mita.port`, по умолчанию `28443`) исключается из
control-пробы и из списка `ports` для внешних сенсоров; пропуск не добавляет
`ok`/`fail` check, а остальные порты, TLS-пробы и сенсоры проверяются как обычно.
При `proxy_running=true` или `users_count>0`, а также если статус Gate получить не
удалось, порт проверяется штатно — отказ по-прежнему классифицируется как
`degraded/service`.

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
  "ports": [28443, 8443],
  "timeout_ms": 1500
}
```

Сенсор отвечает `{"checks":[{"layer":"tcp","target":"192.0.2.12:28443","protocol":"mieru","outcome":"ok","latency_ms":24,"checked_at":"2026-12-27T00:00:00Z"}]}`.
`layer`: `tcp|tls|protocol`; `outcome`: `ok|timeout|reset|refused|blocked|error`.
`vantage` и `vantage_kind` принудительно берутся из конфига CP; `layer=sensor` с
`outcome=error` фиксирует недоступность самого сенсора и не участвует в классификации.
Токен читается из `token_file` (`0600`) и передаётся только заголовком `Authorization`
(не логируется и не возвращается в API).

### Сервис сенсора `avari-probe-sensor`

В репозитории есть готовый Go-сервис (`cmd/avari-probe-sensor`,
`internal/probesensor`): `POST /probe` с Bearer-токеном из файла `0600` и
открытый `GET /healthz` только для локального мониторинга. Сенсор выполняет
только TCP-подключения к `ip:port` из запроса (без изменения состояния узла),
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

Покрыто: чистая классификация IP/DPI/ТСПУ/service/degraded, включая пограничные
случаи partial/жёлтый (Gate ok + `refused` со всех точек, смешанные `ok`/`refused` по
портам, часть vantage-точек видит узел, Gate down при работающих пробах и красный только
при полном отказе), реальные TCP/TLS-пробы через локальный TLS-listener и DPI-reset сразу
после TCP-connect, effective health (`degraded` в пользовательской доступности и
топологии) без утечки `block_type`/probe-деталей, админский GET/recheck и история,
контракт внешнего сенсора и `GET /v1/admin/diagnostics` без утечки токенов/`token_file`,
сервис сенсора (`401` без токена, `healthz`, TCP `ok/refused/timeout`, allowlist портов,
`0600` токен-файл), Telegram-уведомления `node_unavailable`/`node_recovered` только при
полном отказе с cooldown и подавлением флаппинга и ручного recheck, формат сообщений
`avari-bot`, жёлтые/зелёные/красные статусы на схеме «Архитектура» и карточках узлов,
блок «Диагностика и сенсоры»/вклад точек на странице узлов, детальная админ-панель и
mock-сценарий.
