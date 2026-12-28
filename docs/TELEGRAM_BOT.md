# Telegram-бот Avari Keys (`avari-bot`)

Самостоятельный Go-бот в репозитории `avari-server-gate`. Работает только через
исходящий HTTPS к Telegram Bot API и не требует `avari-cluster` или доступа к
локальному API узлов. Бот ведёт пользователя в Control Plane:
`https://cp.avari.dev/tma` (Mini App) и `https://cp.avari.dev/app` (Web ЛК).

## Что умеет

- Команды `/start`, `/help`, `/url`; `/app` — скрытый алиас `/start`.
- `/start link_<token>` — привязка Telegram к аккаунту CP по deep-link из Web ЛК
  (`POST /v1/me/telegram/link-token`).
- `/start login_<token>` — запрос входа из браузера: бот показывает inline-кнопки
  «Подтвердить вход» / «Отмена»; после подтверждения браузер получает сессию через
  `POST /v1/auth/telegram/bot/exchange`.
- Команды администратора: `/status`, `/requests`, `/approve <ID> [комментарий]`,
  `/reject <ID> <причина>`. Доступны только в private-чате Telegram ID из
  `admin.allowed_user_ids`; CP дополнительно проверяет
  `telegram_bot.allowed_user_ids`. `/approve` и `/reject` понимают полный ID
  заявки и однозначный префикс (минимум 4 символа).
- Подтверждение действий (step-up) на 10 минут: CP через бота отправляет
  сообщение с описанием действия, одноразовым 6-значным кодом, inline-кнопками
  «✅ Подтвердить» и «📋 Скопировать код». Нажатие кнопки или ввод кода
  открывает окно подтверждения на 10 минут (кнопка — без ввода кода); пароль
  и passkey остаются запасным вариантом. После успеха сообщение удаляется, при
  финальной неудаче/таймауте/исчерпании попыток — заменяется на сообщение о
  неудаче. В режиме `delivery: poll` бот забирает заявки из
  `/v1/bot/step-up/claim` и команды на удаление/замену сообщения из
  `/v1/bot/message-actions/claim` с периодом `step_up_poll_interval_seconds`
  (по умолчанию 1 с).
- Доставка OTP восстановления пароля: если на CP включён
  `telegram_bot.delivery: poll`, CP кладёт код в зашифрованный outbox
  (`/v1/bot/recovery/claim`), а бот раз в
  `recovery_poll_interval_seconds` (по умолчанию 30 с) забирает его, отправляет
  в Telegram и подтверждает (`/sent`); при ошибке возвращает в очередь
  (`/failed`). Так OTP работает, даже если у CP нет доступа к
  `api.telegram.org`.
- Уведомления администраторам: CP кладёт события в
  `telegram_admin_notifications` для каждого Telegram ID из
  `telegram_bot.allowed_user_ids`, бот забирает их через
  `POST /v1/bot/admin/notifications/claim` и отправляет сообщения:
  - новая заявка на регистрацию — кнопки «Одобрить»
    (`POST /v1/bot/admin/registrations/{id}/approve`), «Копировать логин» и
    «Копировать ID»;
  - запрос сброса пароля (`channel=admin`) — кнопки «Выдать OTP»
    (`POST /v1/bot/admin/users/{id}/reset-code`) и «Копировать логин»; после
    выдачи бот отдельным сообщением отправляет OTP с кнопкой «Копировать код»;
  - OTP, выданный через Web-админку, — сообщение с кодом и кнопками
    «Копировать код» / «Копировать логин»;
  - запрос восстановления через Telegram-бота — информационное уведомление
    без кода;
  - первый вход пользователя в веб-кабинет (`POST /v1/me/visits`
    `{"surface":"cabinet"}`, `/app*`) или Telegram Mini App
    (`{"surface":"tma"}`, `/tma`) — одно уведомление на пользователя и
    поверхность с логином, ID и привязанным Telegram; повторные входы не
    уведомляют, для администраторов уведомления не создаются;
  - недоступность/восстановление сервера по итогам фоновой диагностики
    (`node_unavailable` / `node_recovered`): тип блокировки (IP/DPI/ТСПУ/сервис),
    сводка, узел и время проверки. Повторы подавляются: уведомление только на
    переход состояния, не чаще `diagnostics.notify_cooldown_minutes` (по умолчанию
    60 мин), recovery отправляется только если об outages реально уведомили.
- Пользовательские уведомления о доступности серверов: все active-пользователи
  с привязанным Telegram получают короткие сообщения о недоступности и
  восстановлении сервера (имя, флаг страны, безопасная формулировка возможной
  причины). Внутренние `block_type`, summary и детали проб не пересылаются.
  Пользователю показывается, затронуты ли его ключи (с учётом direct и
  cascade entry/активного Exit); inline-кнопки «Работает / Не работает» видны
  только затронутым и собирают агрегированную статистику, не меняя статус
  узла. Голоса учитываются один раз на событие/фазу и хранятся в
  `availability_feedback`. Агрегат за 30 дней показывается в сообщениях,
  восстановление — со статистикой прошедшего события. Настройка
  включается/отключается в Web ЛК («Профиль и безопасность») через
  `GET/PATCH /v1/me/availability-notifications`; отключённые пользователи
  пропускаются. Бот забирает очередь через
  `/v1/bot/availability/notifications/claim` с периодом
  `availability_poll_interval_seconds` (по умолчанию 5 с).
- На неизвестную команду или обычный текст отвечает подсказкой и кнопкой Mini App.
- Нативное состояние `typing` на время обработки.
- Фирменный беззвучный стикер-лоадер (`assets/avari-loader.webm`, 512×512, VP9 с
  alpha, 30 fps, 1.2 с, без звука), если ответ готовится дольше `loader_delay_ms`.
  После отправки ответа стикер удаляется; `file_id` кешируется в памяти процесса.
- При старте регистрирует команды и Menu Button (`web_app`). `setup-profile`
  дополнительно применяет имя, описания, аватар, privacy-настройки и команды.

MCP MVP в Control Plane реализован отдельным шлюзом `avari-server-gate-mcp`,
подтверждения сейчас выполняются в Web ЛК (`/app/agents`), см. [`MCP.md`](MCP.md).
Telegram-подтверждения и команда `/mcp` в боте пока не включены; план:
[`TELEGRAM_BOT_ROADMAP.md`](TELEGRAM_BOT_ROADMAP.md).

## Конфигурация

Пример: [`packaging/avari-bot.config.example.json`](../packaging/avari-bot.config.example.json).
Секреты в конфиге не хранятся: `token_file` указывает на отдельный файл `0600`
(обычный файл, не symlink). `profile` используется только командой
`setup-profile`.

Для админских команд задаются `control_plane_url` (например
`https://cp.avari.dev`) и `admin.allowed_user_ids` (сейчас `[132058094]`).
Бот вызывает `/v1/bot/admin/*` с ключом
`HMAC-SHA256(bot_token, "avari-control-plane:bot-api:v1")` и заголовком
`X-Telegram-User-Id`; CP проверяет `telegram_bot.allowed_user_ids` в
`/etc/avari-control-plane/config.yaml`.

Для доставки OTP нужен только `control_plane_url`: служебные запросы
`/v1/bot/recovery/*` подписываются тем же ключом без заголовка
`X-Telegram-User-Id`. Период опроса — `recovery_poll_interval_seconds`
(5–300, по умолчанию 30). На CP для этого задаётся
`telegram_bot.delivery: poll`; по умолчанию `direct` (CP отправляет OTP сам).
Пользовательские уведомления о доступности забираются из
`/v1/bot/availability/notifications/claim` с периодом
`availability_poll_interval_seconds` (1–60, по умолчанию 5 с); для них достаточно
`control_plane_url` и ключа бота.

## Сборка и тесты

```sh
go test -race ./internal/telegrambot ./cmd/avari-bot
go vet ./internal/telegrambot ./cmd/avari-bot
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o dist/avari-bot ./cmd/avari-bot
```

## Запуск и деплой

```sh
avari-bot setup-profile --config /etc/avari-bot/config.json --avatar /etc/avari-bot/avatar.jpg
avari-bot serve --config /etc/avari-bot/config.json
```

Systemd unit: [`packaging/avari-bot.service`](../packaging/avari-bot.service).
На узле создаются системный пользователь `avari-bot`, каталог `/etc/avari-bot`
с `config.json` (0640 `root:avari-bot`), `bot-token` (0600 `avari-bot:avari-bot`)
и `avatar.jpg`. Бинарь ставится в `/usr/local/bin/avari-bot` (0755 `root:root`).
Сервис не пишет на диск; `ProtectSystem=strict`, без capabilities.

Текущая площадка бота — **Dolguldur** (перенесён с Mithlond 2026-12-28):
он одновременно достаёт `api.telegram.org` и `cp.avari.dev`. С Mithlond
прямой маршрут к CP недоступен, а временный relay через Rivendell перестал
работать; на Moria нет доступа к Telegram API. Рядом с CP на Moria
задан `telegram_bot.allowed_user_ids: [132058094]`; без этого админские
маршруты `/v1/bot/admin/*` возвращают `403 BOT_ADMIN_FORBIDDEN`.

## BotFather-only

Через Bot API недоступны:

- картинка в блоке «Что умеет этот бот?» — загрузить `assets/bot/description.jpg`
  (640×360 JPEG) в `@BotFather` → `Edit Description Picture`;
- Main Mini App URL — проверить/выставить `https://cp.avari.dev/tma` в настройках
  Mini App у `@BotFather`.

Аватар (`assets/bot/avatar.jpg`) и описания применяются через `setup-profile`.
