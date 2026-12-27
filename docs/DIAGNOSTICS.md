# Диагностика недоступности серверов (DPI / ТСПУ / IP)

Дата снимка: **2026-12-27**. Статус: **актуально**.

## Назначение

Control Plane отделяет сетевое наблюдение Gate от клиентской доступности узла. Активные
TCP/TLS/протокольные пробы и данные внешних точек классифицируют причину недоступности:

| `block_type` | Что означает | Типичная картина проб |
|---|---|---|
| `none` | Узел доступен | TCP/TLS/протокол `ok`, Gate отвечает |
| `ip` | IP/порт недоступен со всех точек | TCP `timeout`/`refused`/`reset` на всех vantage |
| `dpi` | TCP соединяется, но TLS/протокол режется | TCP `ok`, TLS/протокол `reset`/`blocked` |
| `tspu` | Блокировка ТСПУ на сетях РФ | RU-точка `timeout`/`blocked`, внешняя или контрольная `ok` |
| `unknown` (`verdict=degraded`) | Сбой только с одной точки / недостаточно данных | Например, TCP `timeout` только с `control`: нельзя отличить блокировку от локального маршрута CP; уведомления не отправляются |
| `service` | Сеть доступна, но Gate/сервис узла не отвечает | TCP `ok`, Gate `unreachable`; либо Gate `ok`, но клиентские порты закрыты везде |
| `unknown` | Недостаточно данных / частичные сбои | смешанные результаты без однозначной картины (`verdict=degraded`) |

Итог классификации: `verdict` (`available|blocked|degraded|unknown`), `block_type`,
`confidence` (`low|medium|high`), `summary` и `effective_health`.

## Кому что видно

- **Администратор:** `GET /v1/admin/nodes` → `Node.diagnostics`; детальная история —
  `GET /v1/admin/nodes/{node_id}/diagnostics`; ручной запуск —
  `POST /v1/admin/nodes/{node_id}/diagnostics/recheck`. В админке:
  «Мониторинг» → инспектор/«Детальная проверка», а также карточки узлов в
  «Узлы и каскады» и подсказка в пульте маршрутов. Видны `block_type`, сырые `checks`
  (vantage, layer, outcome, latency), история и рекомендации.
- **Пользователь:** только итоговый статус `health` в `/v1/availability` и
  `/v1/public/topology` (без `block_type`, `checks` и `vantage`). Заблокированный узел
  отдаётся как `unhealthy`. На схеме «Архитектура» при наведении на сервер показывается
  минимальная подсказка: имя, итоговый статус и время проверки.

## Точки наблюдения

Встроенный `NetworkDiagnosticProber` с Control Plane проверяет:
- TCP-порт Mieru Direct `28443` из `diagnostics.tcp_ports` (по умолчанию `[28443]`);
- TLS-handshake с SNI домена узла для `diagnostics.tls_probes` (по умолчанию пусто;
  указывайте только реальный TLS-over-TCP порт — Hysteria 2 использует UDP/QUIC 8443
  и проверяется внешним `protocol`-сенсором);
- Gate через существующий health-poll (`layer=gate`, `vantage=control`).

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

## Хранение и жизненный цикл

- Миграции `0012_node_diagnostics.sql` и `0013_node_diagnostic_notifications.sql`:
  `node_diagnostics` (последний снимок на узел), `node_diagnostic_runs` (история,
  `source=auto|manual`) и `node_diagnostic_notify_state` (антиспам уведомлений).
- `RunDiagnosticsLoop` запускается в `serve` при `diagnostics.enabled: true`
  (`interval_seconds` ± jitter); ручной recheck обновляет Gate health и выполняет пробы
  синхронно.
- Смена `verdict`/`block_type` пишется в аудит как `node.diagnostics_changed`; ручной
  запуск — `node.diagnostics_recheck`.
- Фоновые переходы `up → down` и `down → up` ставят админам (`telegram_bot.allowed_user_ids`)
  уведомления в Telegram-аутбокс `node_unavailable` / `node_recovered` (доставляет `avari-bot`).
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

Покрыто: чистая классификация IP/DPI/ТСПУ/service/degraded, реальные TCP/TLS-пробы
через локальный TLS-listener и DPI-reset сразу после TCP-connect, effective health только
для пользователя, отсутствие `block_type`/probe-деталей в `/v1/availability` и
`/v1/public/topology`, админский GET/recheck и история, контракт внешнего сенсора,
Telegram-уведомления `node_unavailable`/`node_recovered` с cooldown и подавлением
флаппинга и ручного recheck, формат сообщений `avari-bot`, hover-подсказка на схеме
«Архитектура», детальная админ-панель и mock-сценарий.
