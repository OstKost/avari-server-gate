# Avari MCP (AI-агенты)

MVP-контур: пользователь создаёт персональный bearer-токен в Web ЛК (`/app/agents`)
и подключает MCP-клиент (Claude Code, Cursor, собственный агент) к
`https://keys.avari.dev/mcp`. `https://cp.avari.dev/mcp` остаётся рабочим вторым
адресом для уже настроенных клиентов. Агент может читать свои профили/доступность и
**запросить** создание профиля; сам профиль создаётся только после подтверждения
владельцем в Web ЛК.

## Архитектура

- `avari-server-gate-mcp` (`mcp/`) — отдельный Go-модуль и бинарник. Stateless
  адаптер MCP Streamable HTTP (JSON-RPC 2.0, только POST `/mcp`, без SSE, без
  resources/prompts). Своей БД и секретов не имеет.
- Control Plane: токены, pending-заявки, подтверждение и создание профиля.
  Публичные endpoints Web ЛК: `/v1/me/mcp/tokens*`, `/v1/me/mcp/actions*`.
  Внутренний agent API: `/agent/v1/*` — слушает `127.0.0.1:8099`, наружу через
  nginx **не проксируется** (`location ^~ /agent/ { return 404; }`).
- Шлюз ходит в CP по loopback `http://127.0.0.1:8099/agent/v1/*`, передавая
  исходный `Authorization: Bearer avm_...`. CP проверяет токен на каждом
  запросе: отзыв и блокировка пользователя действуют сразу.
- Включается флагом `mcp.enabled: true` (или `AVARI_CP_MCP_ENABLED=true`).
  По умолчанию выключено: management endpoints отвечают 404, `/agent/v1/*` тоже.

## Токены

- Формат: `avm_` + 32 случайных байта base64url. В БД только SHA-256
  (`cpsec.HashToken("mcp_token", raw)`), сырой токен показывается один раз в
  ответе `POST /v1/me/mcp/tokens`.
- TTL по умолчанию 90 дней (`mcp.token_ttl_days`, 1..365), ручной отзыв.
- Один тип токена без scopes: чтение своих данных + подготовка заявки на
  создание своего профиля. Токен **не принимается** на `/v1/*` и не даёт
  доступа к секретам, ротации, отзыву, экспорту или админке.
- Отзыв токена сразу отзывает доступ и переводит его pending-заявки в `expired`.

## MCP-инструменты (`api/tools-v2.json`)

| Инструмент | Аргументы | Результат |
|---|---|---|
| `get_me` | — | логин, роль, статус, квоты, метаданные токена |
| `list_profiles` | — | профили владельца без секретов |
| `get_availability` | — | доступность протоколов/маршрутов/узлов |
| `get_operation` | `operation_id` | статус своей операции |
| `prepare_create_profile` | `protocol` (`mieru\|hy2\|awg`), `route` (`direct\|cascade`), `label` (1..64), `node_id?`, `request_id?` | `action_id`, `status: pending`, `summary`, `expires_at` |
| `get_action` | `action_id` | статус заявки, `profile_id`/`operation_id`, метаданные экспорта или безопасная ошибка |
| `prepare_rotate_profile` | `profile_id`, `reason?`, `request_id?` | pending-заявка на ротацию секрета |
| `prepare_revoke_profile` | `profile_id`, `reason?`, `request_id?` | pending-заявка на отзыв профиля |
| `prepare_export_profile` | `profile_id`, `request_id?` | pending-заявка на одноразовый экспорт конфигурации и QR |
| `admin_get_metrics` | — (только role=admin) | метрики MCP: токены, запросы, заявки, использование методов |
| `admin_list_users` | `role?`, `status?`, `limit?` (только admin) | безопасный список пользователей |
| `admin_list_nodes` | — (только admin) | узлы, health, capabilities (без ключа `ip`) |
| `admin_list_operations` | `status?`, `user_id?`, `type?`, `limit?` (только admin) | последние операции |

Все `prepare_*` ничего не меняют: они создают заявку в `mcp_actions`
(TTL 10 минут, не больше 5 pending на пользователя, `request_id` — идемпотентность
по `(user_id, request_id)` и digest параметров). Просроченные pending-заявки
переводит в `expired` фоновый воркер CP (`internal/background.MCPActionsLoop`), а GET
`/v1/me/mcp/actions` и `/v1/me/notifications` остаются read-only: overdue
pending проецируется как `expired` в фильтрах `pending`/`expired`/all с
пагинацией, а `CountPendingMCPActions` учитывает только неистёкшие заявки. Подтверждение — в Web ЛК
(`/app/agents`) или inline-кнопкой в Telegram, если аккаунт привязан к боту.
При подтверждении CP в одной транзакции переводит заявку `pending → accepted`
и выполняет действие теми же проверками, что обычный API (квоты, доступность,
ёмкость узлов, отсутствие параллельной операции). Ошибка переводит заявку в
`failed` с безопасным кодом; частичных изменений нет. Повторное подтверждение
идемпотентно. Подтверждать может только владелец; агент подтвердить заявку не
может. Админские инструменты доступны только токенам роли `admin`, ничего не
меняют и фильтруются из `tools/list` для обычных пользователей.

### Экспорт конфигурации, скачивание и QR

`prepare_export_profile` разрешён только для активного своего профиля. После
подтверждения CP получает секрет у Gate по требованию и кладёт его в
process-local хранилище `MCPExportStore` (TTL 5 минут, максимум 64 записи,
байты затираются при потреблении/истечении; в БД, аудит и логи не пишутся):

- `get_action` показывает только безопасные метаданные `export`
  (`artifact_id`, `filename`, `size`, `sha256`, `qr_available`, `expires_at`);
- MCP-ресурсы: `resources/list` возвращает `avari://exports/<artifact_id>`,
  `resources/read` одноразово отдаёт `content` с base64 `blob` конфигурации и
  (если QR поместился) `avari://exports/<id>#qr` с PNG QR;
- если пользователь привязал Telegram, подтверждение в боте сразу присылает
  файл конфигурации документом и QR фотографией; доставка ботом не потребляет
  MCP-ресурс;
- в любой момент пользователь может скачать конфиг и посмотреть QR в Web ЛК:
  «Мои ключи» → «Подключиться» / «Подробнее» → «Показать QR и скачать».

### Telegram-подтверждения

Бот (`avari-bot`) в цикле опроса CP забирает новые pending-заявки через
`POST /v1/bot/mcp/confirmations/claim` (HMAC Bot API, без Telegram-заголовка) и
отправляет привязанному `telegram_user_id` сообщение с summary и кнопками
`✅ Подтвердить` / `❌ Отклонить` (`callback_data mcp:<action_id>:a|r`).
Нажатие вызывает `POST /v1/bot/mcp/confirmations/decision` с HMAC и
`X-Telegram-User-Id`; CP проверяет, что действие принадлежит аккаунту с этим
Telegram ID, и выполняет approve/reject. Claim атомарно ставит `notified_at`,
поэтому одна заявка отправляется один раз. Для экспорта ответ decision несёт
одноразовый artifact, бот строго проверяет base64/размер/SHA-256/имя файла/PNG
перед `sendDocument` и `sendPhoto`.

## Подключение клиентов

URL: `https://keys.avari.dev/mcp`, заголовок `Authorization: Bearer <токен>`.

Claude Code:

```bash
claude mcp add --transport http avari https://keys.avari.dev/mcp \
  --header "Authorization: Bearer avm_..."
```

Cursor / общий JSON-конфиг MCP-клиента:

```json
{
  "mcpServers": {
    "avari": {
      "url": "https://keys.avari.dev/mcp",
      "headers": { "Authorization": "Bearer avm_..." }
    }
  }
}
```

Проверка через curl (тело — один JSON-RPC объект):

```bash
curl -sS https://keys.avari.dev/mcp \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  -H "Authorization: Bearer $AVARI_MCP_TOKEN" \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
```

Транспорт: `POST /mcp`, `Content-Type: application/json`, тело ≤ 256 KiB.
Поддерживаются версии MCP `2025-06-18`, `2025-03-26`, `2024-11-05`
(negotiation в `initialize`, проверка заголовка `MCP-Protocol-Version`).
`GET /mcp` → 405 (SSE отключён), запросы с `Origin` → 403.
Ошибки: отсутствующий/неверный/отозванный токен → HTTP 401; неверный JSON →
400; превышение тела → 413; tool-level ошибки → `result.isError=true` с
`{"error":{"code","message"}}` без внутренних деталей.

## Развёртывание на Moria

1. Собрать: `make mcp-build` (или вручную
   `cd mcp && go build -o ../dist/avari-server-gate-mcp ./cmd/avari-server-gate-mcp`).
2. Установить бинарь в `/usr/local/bin/avari-server-gate-mcp`, юнит
   `mcp/ops/systemd/avari-server-gate-mcp.service` → `/etc/systemd/system/`,
   создать пользователя `avari-mcp` без домашней директории и войти в
   `avari-control-plane.service`.
3. В CP: применить миграцию (`avari-control-plane migrate` при старте/вручную),
   включить `mcp.enabled: true` в `/etc/avari-control-plane/config.yaml`,
   перезапустить CP.
4. Запустить `avari-server-gate-mcp.service` (слушает `127.0.0.1:9082`,
   `--cp-url http://127.0.0.1:8099`).
5. В nginx vhost `cp.avari.dev` добавить `location = /mcp` и `location ^~ /agent/`
   из `mcp/ops/nginx/mcp-location.conf`, `nginx -t && systemctl reload nginx`.
6. Проверить: `curl https://keys.avari.dev/mcp` без токена → 401;
   `curl https://keys.avari.dev/agent/v1/me` → 404.

Откат: убрать `location = /mcp`, остановить/disable `avari-server-gate-mcp`;
выключить `mcp.enabled` (management API и agent API начнут отвечать 404).
Таблицы аддитивные, откат схемы не требуется.

## Переменные и флаги

CP (`config.yaml` / env):

```yaml
mcp:
  enabled: false
  token_ttl_days: 90
  action_ttl_minutes: 10
  max_pending_actions: 5
  rate_per_minute: 60
```

`AVARI_CP_MCP_ENABLED=true|false` переопределяет `enabled`.

Шлюз: `--listen` (`AVARI_MCP_LISTEN`, по умолчанию `127.0.0.1:9082`),
`--cp-url` (`AVARI_MCP_CP_URL`, `http://127.0.0.1:8099`),
`--max-body` (256 KiB), `--upstream-timeout` (10s).

## Проверки

```sh
cd control-plane && go test ./internal/app -run TestMCP && go test ./...
cd mcp && go test ./... && go vet ./... && go build ./cmd/avari-server-gate-mcp
cd web && npm test && npm run build
```

Аудит CP: `mcp_token.issue`, `mcp_token.revoke`, `mcp_agent.call`,
`mcp_action.prepare`, `mcp_action.approve`, `mcp_action.reject`,
`profile.create` (source=mcp). Сырые токены, тела запросов и секреты в логи и
аудит не попадают; ответы `no-store`.


## Страница и меню

Все действия MCP для пользователя вынесены в отдельную страницу кабинета
`/app/agents` («AI-агенты») и отдельный пункт меню в боковой навигации и
мобильном таббаре ЛК: токены, заявки на подтверждение, промпт, ссылки на
инструкцию и статус. Старая страница `/app/security` отвечает только за
Passkey/Telegram и не содержит MCP-действий.

## Админка: контроль токенов и статистика

В админ-панели есть раздел **«MCP-агенты»** (`/admin/mcp`, пункт в меню
«Контур»):

- сводные метрики: активные/отозванные/истёкшие токены, всего запросов
  агентов и за 24 часа, заявки (создание/ротация/отзыв/экспорт: всего, за 24
  часа, ждут подтверждения, подтверждены, ошибки, отклонены, истекли), а также
  разбивка вызовов по методам/инструментам (`tool_usage`);
- таблица всех MCP-токенов пользователей: владелец (логин, роль, статус
  аккаунта), имя и id токена, статус, сроки, последнее использование,
  количество запросов, разбивка заявок по статусам;
- поиск по логину/имени/id и фильтр по статусу токена;
- отзыв любого токена (`POST /v1/admin/mcp/tokens/{id}/revoke`): требует
  `role=admin`, step-up, `confirm: true` и `Idempotency-Key`; отзыв идемпотентен,
  сразу закрывает доступ агента и переводит pending-заявки токена в `expired`.
  Действие пишется в аудит как `admin.mcp_token.revoke`.

API: `GET /v1/admin/mcp/overview` возвращает `{generated_at, stats, items}`;
сырые токены и хеши не отдаются. Счётчик запросов (`mcp_tokens.call_count`,
миграция `0007_mcp_usage_stats.sql`) инкрементируется при каждом
аутентифицированном запросе к `/agent/v1/*`. Миграция
`0008_mcp_notifications.sql` добавляет `mcp_actions.notified_at` для
Telegram-доставки. Эти же метрики доступны админскому агенту через
`admin_get_metrics`.

Внутренний agent API `GET /agent/v1/admin/nodes` (и инструмент
`admin_list_nodes`) намеренно не содержит ключ `ip` в элементах узлов. Настроенный
IP сервера по-прежнему возвращается только в административном API CP
`/v1/admin/nodes*` при чтении и изменении узлов; отдельные публичные
маршруты для IP не добавляются.

## Telegram Mini App (TMA) без новых вкладок

Нижнее меню TMA остаётся прежним (4 вкладки: Ключи, Мониторинг, Оплата,
Профиль). Вход в MCP — внутри шторки «Профиль» → пункт **«AI-агенты (MCP)»**;
он открывает отдельную шторку `TmaMcpSheet` поверх текущего экрана:
создание/отзыв токенов, подтверждение и отклонение заявок, ссылки на
инструкцию и копирование промпта. Отдельной вкладки в таббаре нет.

## Инструкция для агента (онлайн)

- Публичная страница-инструкция: `https://keys.avari.dev/mcp-guide` (SPA-маршрут
  Web ЛК, доступен без входа).
- Текст промпта для агента: `https://keys.avari.dev/mcp-agent-prompt.txt`
  (статический файл из `web/public/mcp-agent-prompt.txt`, копируется в
  `web/dist` при `npm run build`).
- В блоке «MCP-токен» на `/app/agents`: кнопки «Открыть инструкцию» и
  «Скопировать промпт для агента», а также раскрываемый текст промпта.

Исходники: [`MCP_AGENT_PROMPT.md`](MCP_AGENT_PROMPT.md) и
`web/src/lib/mcpAgentPrompt.ts` (идентичны `web/public/mcp-agent-prompt.txt`,
синхронность проверяется тестом `web/tests/mcp-guide.test.tsx`). При деплое
статики убедитесь, что `/mcp-agent-prompt.txt` отдаётся как файл, а
`/mcp-guide` отдаёт собранный `mcp-guide.html` (отдельные title/OG для превью
ссылки); для остальных экранов остаётся SPA fallback на `index.html`.
