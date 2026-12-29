# Telegram-бот Avari Keys: админка, deep-link и MCP

Дата: 2026-12-24. Документ фиксирует текущее состояние и план развития
`avari-bot` + Control Plane API. Контракт `api/control-plane.openapi.yaml`
обновляется по мере реализации этапов.

## 1. Текущее состояние

Реализовано и выкачено:

- `avari-bot` 0.2.0 в репозитории `avari-server-gate` (`cmd/avari-bot`,
  `internal/telegrambot`): команды `/start`, `/help`, `/url`, ответ на
  неизвестный текст, `typing` + фирменный стикер-лоадер, профиль через
  `setup-profile`.
- Control Plane на Moria (`https://cp.avari.dev`), бот на Mithlond: только
  Mithlond из проверенных узлов одновременно достаёт `api.telegram.org` и
  `cp.avari.dev`. Bree видит Telegram, но не CP; Moria не видит Telegram.
  Старый сервис на Bree остановлен и удалён.
- Админские команды бота: `/status`, `/requests`, `/approve`, `/reject`.
- Разграничение: `telegram_bot.allowed_user_ids` в конфиге CP (сейчас
  `[132058094]`) и `admin.allowed_user_ids` в конфиге бота (тоже
  `[132058094]`). CP — эшелон безопасности: отклоняет чужие Telegram ID даже
  при ошибке в конфиге бота.
- Bot API CP: `/v1/bot/admin/status`, `/v1/bot/admin/registrations`,
  `/v1/bot/admin/registrations/{id}/approve|reject`.
- Deep-link привязка Telegram: `POST /v1/me/telegram/link-token` +
  `POST /v1/bot/telegram/link/claim`, обработка `/start link_<token>` в боте,
  кнопка «Привязать через Telegram» в Web ЛК.
- Deep-link вход через бота: `/v1/auth/telegram/bot/start|exchange`,
  `/v1/bot/telegram/login/claim|cancel`, миграция `0002_telegram_bot_login`,
  inline-кнопки «Подтвердить вход»/«Отмена» в боте, кнопка «Войти через
  Telegram» на `/login`.
- Пользовательские Telegram-уведомления о доступности и восстановлении
  серверов: всем active-пользователям с привязанным Telegram, безопасная
  причина без `block_type`, признак затронутых профилей (direct и cascade),
  inline-кнопки статистики только затронутым, агрегат в сообщениях и
  админской диагностике, переключатель в Web ЛК. События:
  `availability_events`, `telegram_user_notifications`,
  `availability_feedback`, `user_notification_settings` (миграция `0016`).

Не реализовано (этот план):

1. `/mcp` в боте и подтверждения через Telegram. MCP MVP в CP уже реализован
   отдельным модулем `mcp/` (`avari-server-gate-mcp`): токены, read-only
   инструменты и `prepare_create_profile` с подтверждением в Web ЛК
   (`/app/agents`); см. [`MCP.md`](MCP.md). Telegram-подтверждения и `/mcp`
   остаются следующим этапом.

## 2. Общие принципы Bot API CP

- Заголовок `X-Avari-Bot-Key: hex(HMAC-SHA256(key=bot_token, msg="avari-control-plane:bot-api:v1"))`.
  Bot Token на CP не передаётся и не логируется; ключ уже реализован в
  `control-plane/internal/domain/bot/bot_api.go` и
  `internal/telegrambot/controlplane.go`.
- Заголовок `X-Telegram-User-Id` — числовой Telegram ID из апдейта Telegram.
  Бот никогда не берёт его из текста команды. Для новых deep-link методов
  дополнительно передаётся `X-Telegram-Username` (необязательный, только для
  отображения; не является доказательством личности).
- Любой `/v1/bot/*` требует HTTPS; CORS-заголовки не открывают доступ к
  `X-Avari-Bot-Key` из браузера. Ответы `Cache-Control: no-store`.
- Для админских/пользовательских действий CP проверяет Telegram ID по
  `telegram_bot.allowed_user_ids` либо по привязанному active-аккаунту CP.
- Все действия пишутся в `audit_events`; токены, initData и ключи не попадают
  в audit, логи и тексты ошибок.
- Rate limit: админские вызовы — 120/мин на Telegram ID; login/link-вызовы —
  отдельные лимиты по IP и Telegram ID.

## 3. Deep-link привязка Telegram

### UX

1. Пользователь в Web ЛК (`/app/security`) нажимает «Привязать через
   Telegram».
2. CP создаёт одноразовый токен (TTL 10 минут) и отдаёт
   `https://t.me/AvariKeysBot?start=link_<token>`.
3. Браузер открывает ссылку в Telegram (или пользователь копирует её).
4. Бот получает `/start link_<token>`, вызывает
   `POST /v1/bot/telegram/link/claim` и отвечает:
   «Telegram привязан к аккаунту `<login>`» + кнопка Mini App.
5. Web ЛК обновляет `GET /v1/me` (или ждёт polling) и показывает привязанный
   Telegram ID.

Токен нельзя восстановить из БД: хранится только SHA-256. Повторное
использование и истёкший токен отклоняются. Автопривязка по `username` или по
контакту из заявки по-прежнему запрещена.

### API

| Метод | Назначение | Ошибки |
|---|---|---|
| `POST /v1/me/telegram/link-token` | Сессия пользователя + active. Создаёт одноразовый deep-link токен. Ответ `201 {token, deep_link, expires_at}`. `Cache-Control: no-store`. | `401`, `403 APPROVAL_REQUIRED`, `429 RATE_LIMITED` |
| `POST /v1/bot/telegram/link/claim` | Bot API. Тело `{token, telegram_user_id, telegram_username?}` (ID также в заголовке и должен совпадать с телом, если тело содержит ID). Потребляет токен и привязывает Telegram ID. | `404 LINK_TOKEN_INVALID`, `410 LINK_TOKEN_EXPIRED`, `409 TELEGRAM_ALREADY_LINKED`, `409 TELEGRAM_ACCOUNT_CONFLICT`, `403 ACCOUNT_NOT_ACTIVE` |

Хранение: существующая таблица `one_time_codes`:

- `purpose = "telegram_link_deeplink"`;
- `user_id` — владелец токена;
- `code_hash = cpsec.HashToken("telegram_link_deeplink", token)`;
- `metadata_json = "{}"`; новых миграций не требуется.

Конфиг CP: `telegram_bot.username` (например `AvariKeysBot`) — нужен для
формирования `deep_link`. Если поле пустое, endpoint возвращает `503
TELEGRAM_BOT_NOT_CONFIGURED`, чтобы не отдавать битую ссылку.

### Бот

- В `parseCommand` уже сохраняются `args`; добавить ветку `/start link_<token>`
  до обычного приветствия.
- Валидировать токен `^[A-Za-z0-9_-]{20,128}$`; вызывать CP claim; не логировать
  токен; отвечать безопасным текстом и кнопкой Mini App.
- Ошибки CP маппить в понятные сообщения (ссылка недействительна/истекла,
  Telegram уже привязан к другому аккаунту, аккаунт не активен).
- `/start` без payload и `/start` с неизвестным payload остаются приветствием.

### Web ЛК

- `SecurityPage`: кнопка «Привязать через Telegram» рядом с текущим кодом
  привязки; открыть deep-link, опрашивать `GET /v1/me` до появления
  `telegram.linked=true` или истечения TTL; показывать состояние ожидания и
  кнопку копирования ссылки.
- Старый сценарий с одноразовым кодом и вводом в TMA сохраняется для
  совместимости.

### Безопасность и тесты

- Токен ≥ 32 случайных байт (base64url), TTL 10 минут, одноразовый.
- Claim не требует веб-сессии: владение токеном + Telegram-аккаунт,
  открывший ссылку, доказывают право на привязку. Это тот же уровень, что
  одноразовый код, но без ручного ввода.
- Тесты CP: создание токена только с сессией; успешный claim; повторный claim;
  истёкший токен; занятый Telegram ID; конфликт аккаунта; audit без токена;
  отсутствие токена в логах.
- Тесты бота: `/start link_<token>` успех/ошибки, отсутствие токена в логах,
  токен не попадает в `/help` и обычные сообщения.

## 4. Deep-link вход через Telegram-бота

### UX

1. На `/login` кнопка «Войти через Telegram».
2. `POST /v1/auth/telegram/bot/start` (без сессии) создаёт запрос входа и
   возвращает `deep_link` + `poll_token` (оба секрета живут только в памяти
   вкладки/бота).
3. Браузер открывает `https://t.me/AvariKeysBot?start=login_<token>` и
   опрашивает `POST /v1/auth/telegram/bot/exchange` с `poll_token` (202, пока
   ожидает решения).
4. Бот по `/start login_<token>` присылает карточку:
   «Подтвердите вход в Avari Keys» + inline-кнопки «Подтвердить вход» /
   «Отмена».
5. По нажатию «Подтвердить вход» бот вызывает
   `POST /v1/bot/telegram/login/claim`. CP проверяет, что Telegram ID привязан
   к active-аккаунту, и переводит запрос в `approved`. Бот редактирует
   сообщение на «Вход подтверждён».
6. Браузер получает `200 SessionResponse`, `avari_refresh` cookie и
   `avari_csrf` cookie — тот же контракт, что у обычного входа.

Аккаунт с непривязанным Telegram получает в боте подсказку «Привяжите Telegram
в разделе Профиль Web ЛК» и не может подтвердить вход. Неактивный/заблокированный
аккаунт отклоняется.

### Хранение

Новая миграция `0002_telegram_bot_login.sql`:

```sql
CREATE TABLE IF NOT EXISTS telegram_bot_login_requests (
    id TEXT PRIMARY KEY,
    token_hash TEXT NOT NULL UNIQUE,
    poll_token_hash TEXT NOT NULL UNIQUE,
    status TEXT NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'approved', 'consumed', 'cancelled', 'expired')),
    user_id TEXT REFERENCES users(id),
    telegram_user_id TEXT,
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    approved_at TEXT,
    consumed_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_tg_login_status ON telegram_bot_login_requests(status, expires_at);
```

Сырые `token` и `poll_token` не хранятся. TTL — `telegram_link_ttl_minutes`
(10 минут) или отдельная настройка `telegram_login_ttl_minutes`.

Store-методы (SQLite + интерфейс `store.Store`):

- `CreateTelegramBotLogin(ctx, req) error`;
- `GetTelegramBotLoginByTokenHash(ctx, hash)` / `ByPollTokenHash`;
- `ApproveTelegramBotLogin(ctx, id, userID, telegramUserID, now) (bool, error)`;
- `CancelTelegramBotLogin(ctx, id, now) (bool, error)`;
- `ConsumeTelegramBotLogin(ctx, id, now) (bool, error)` — атомарно только из
  `approved`.

### API

| Метод | Назначение | Ответы |
|---|---|---|
| `POST /v1/auth/telegram/bot/start` | Публичный, rate limit по IP. Создаёт запрос входа. | `201 {deep_link, poll_token, expires_at}`; `Cache-Control: no-store` |
| `POST /v1/bot/telegram/login/claim` | Bot API. Заголовки Telegram ID/username; тело `{token}`. | `200 {approved:true, account:{user_id, login, role, telegram_user_id}}`; `403 ACCOUNT_NOT_LINKED` / `ACCOUNT_NOT_ACTIVE`; `404 LOGIN_REQUEST_INVALID`; `410 LOGIN_REQUEST_EXPIRED`; `409 LOGIN_REQUEST_CANCELLED` / `LOGIN_REQUEST_CONFLICT` |
| `POST /v1/bot/telegram/login/cancel` | Bot API. Тело `{token}`. Отменяет pending-запрос. | `200 {cancelled:true}` или `409` |
| `POST /v1/auth/telegram/bot/exchange` | Публичный, rate limit по IP. Тело `{poll_token}`. | `202 {status:"pending"}`; `200 SessionResponse` + cookies; `404 LOGIN_REQUEST_INVALID`; `410 LOGIN_REQUEST_EXPIRED`; `409 LOGIN_REQUEST_CONSUMED`; `403 LOGIN_REQUEST_CANCELLED` |

`exchange` при успехе вызывает существующий `issueSession`, выставляет
`avari_refresh`/`avari_csrf` как при password-login, пишет аудит
`auth.telegram_bot_login` и не раскрывает существование аккаунта на `/start`.
Повторный `claim` тем же Telegram ID идемпотентен; другим ID — `409`.

### Бот

- Расширить `allowed_updates` до `["message", "callback_query"]`.
- Обработать `/start login_<token>`: отправить сообщение с inline-кнопками
  `login:ok:<token>` и `login:no` (длина callback_data ≤ 64 байт; токен 32
  байта base64url + префикс помещаются).
- `handleCallbackQuery`:
  - `login:ok:<token>` → `admin?` нет: вызвать CP claim; `answerCallbackQuery`
    и `editMessageText` с итогом; при ошибке — безопасный текст;
  - `login:no` → CP cancel, ответ «Вход отменён. Браузер не получит сессию».
- Только private chat, только `from.id > 0`; чужие/просроченные сообщения
  игнорировать по `max_update_age`.
- Токены и `poll_token` не логировать; в логах только `user_id` и статус.

### Web

- `AuthContext`/`api.endpoints`: методы `startTelegramBotLogin()` и
  `pollTelegramBotLogin(pollToken)`; после `200` установить сессию в памяти
  (как после `login()`), перейти в `/app`.
- `LoginPage`: кнопка «Войти через Telegram», состояние ожидания, кнопка
  «Открыть Telegram ещё раз», отмена/истечение, обработка 202/403/404/410.
- `poll_token` не класть в URL, localStorage или логи; хранить только в
  состоянии компонента.

### Безопасность и тесты

- Одноразовость: `exchange` атомарно потребляет только `approved`-запрос;
  повторный вызов — `409`/`404`.
- Истечение: `expires_at` проверяется на claim, cancel и exchange.
- Привязка Telegram к аккаунту обязательна; контакт из заявки не считается
  привязкой.
- CSRF/cookies и `Cache-Control: no-store` как у password-login.
- Тесты CP: start → pending → claim → exchange 200; повторный exchange; cancel;
  истечение; непривязанный Telegram; suspended/rejected; rate limit; audit;
  отсутствие токенов в логах/аудите; разные IP/UA не ломают сессию.
- Тесты бота: `/start login_<token>`; callback ok/no; ошибки claim; токен не
  попадает в логи; group/чужой чат игнорируются.

## 5. `/mcp`: MCP-доступ и подтверждения

В текущем Control Plane нет MCP-сервера, MCP-токенов и очереди подтверждений,
поэтому `/mcp` пока не включён в меню команд. Ниже — предлагаемый контур,
который нужно реализовать в CP до появления команды.

### Этапы

1. **M1. Токены и read-only MCP.** Таблица `mcp_tokens` (`id`, `user_id`,
   `name`, `token_hash`, `scopes_json`, `created_at`, `expires_at`,
   `revoked_at`, `last_used_at`), управление из Web ЛК:
   `GET/POST /v1/me/mcp/tokens`, `DELETE /v1/me/mcp/tokens/{id}`. Токен
   показывается один раз, в БД только хеш. MCP-сервер на CP (Streamable HTTP,
   `POST /mcp` JSON-RPC 2.0, `Authorization: Bearer <mcp_token>`), scopes:
   `read:account`, `read:profiles`, `read:availability`, `read:operations`.
   Инструменты: `me`, `list_profiles`, `availability`, `get_operation`.
2. **M2. Двухфазные write-действия и Telegram-подтверждения.** Таблица
   `mcp_pending_actions`: `id`, `user_id`, `token_id`, `tool`, `summary`,
   `payload_redacted_json`, `status` (`pending|approved|rejected|expired|executed|failed`),
   `created_at`, `expires_at`, `decided_at`, `decided_by`, `operation_id`.
   MCP-инструменты `prepare_create_profile`, `prepare_rotate_profile`,
   `prepare_revoke_profile` только создают pending-действие и возвращают
   `action_id`; исполнение — после подтверждения в Telegram или Web Admin.
   Бот `/mcp`:
   - объясняет, где создать токен (Web ЛК → Профиль/Настройки), сам токен не
     создаёт и не печатает;
   - показывает pending-подтверждения с inline-кнопками
     `mcp:<action_id>:a|r`;
   - периодически опрашивает CP `GET /v1/bot/mcp/confirmations/pending`,
     отправляет уведомления привязанному Telegram ID и отмечает
     `notified`; по кнопке вызывает
     `POST /v1/bot/mcp/confirmations/{id}/decision`.
   - CP: `GET /v1/bot/mcp/confirmations/pending`,
     `POST .../{id}/notified`, `POST .../{id}/decision`.
3. **M3. Безопасный экспорт.** `prepare_export_profile` создаёт pending;
   после approve CP отдаёт боту одноразовый артефакт (файл `.conf` + PNG QR)
   через отдельный защищённый ответ; бот отправляет документ/фото в private
   chat и удаляет/помечает артефакт использованным. Содержимое конфигурации,
   QR, base64 и токены не попадают в тексты, логи и audit.
4. **M4. UI, аудит, лимиты.** Web ЛК: список/создание/отзыв MCP-токенов,
   просмотр pending-действий; audit события; rate limits; интеграционные
   тесты MCP-клиента и бота; обновление OpenAPI и SDK/типов.

### Почему не в первом этапе

MCP требует новых доменных сущностей CP (токены, scopes, JSON-RPC сервер,
очередь подтверждений, безопасная доставка секретов), отдельного threat model
и UI. До готовности CP `/mcp` остаётся вне меню, чтобы не показывать
несуществующий функционал. При этом `/help` и документация могут ссылаться на
будущий раздел только после включения M1.

## 6. Порядок реализации и критерии приёмки

1. **Deep-link привязка** (небольшой объём): миграция не нужна; CP endpoints +
   бот + Web кнопка; тесты. Критерий: пользователь привязывает Telegram из
   Web ЛК без ввода кода, бот подтверждает, повторная ссылка не работает.
2. **Deep-link вход**: миграция `0002`, store-методы, CP endpoints, бот
   callbacks, Login UI, тесты. Критерий: вход из браузера подтверждается
   кнопкой в Telegram; повторный/просроченный/отменённый запрос не даёт
   сессию; непривязанный Telegram получает понятный отказ.
3. **MCP M1**: токены + read-only сервер + Web UI + OpenAPI. Критерий: токен
   показывается один раз, read-only инструменты работают, отозванный токен
   получает 401.
4. **MCP M2**: pending-действия, `/mcp`, подтверждения. Критерий: без
   подтверждения в Telegram/Web действие не исполняется; повтор/истечение
   безопасны; секреты не логируются.
5. **MCP M3–M4**: экспорт, аудит, лимиты, UI-полировка.

После каждого этапа: `go test -race ./...` в обоих Go-модулях, обновление
`api/control-plane.openapi.yaml`, `web` тесты/сборка, деплой CP на Moria,
деплой бота на Mithlond, живой smoke в Telegram Desktop.

## 7. Открытые решения (нужны до старта MCP)

- Нужен ли write-MCP в первом релизе MCP или начать только с read-only?
- Какие tools нужны агентам: только профили/доступность или ещё админские
  read-only метрики?
- Нужен ли экспорт секрета через бота (M3) или оставить секреты только в Web
  ЛК/TMA?
- Оставлять ли текущие прямые `/approve`/`/reject` или добавить inline-
  подтверждение в боте после внедрения callback-инфраструктуры?
