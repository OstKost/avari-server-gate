# Telegram-бот Avari Keys (`avari-bot`)

Самостоятельный Go-бот в репозитории `avari-server-gate`. Работает только через
исходящий HTTPS к Telegram Bot API и не требует `avari-cluster` или доступа к
локальному API узлов. Бот ведёт пользователя в Control Plane:
`https://cp.avari.dev/tma` (Mini App) и `https://cp.avari.dev/app` (Web ЛК).

## Что умеет

- Команды `/start`, `/help`, `/url`; `/app` — скрытый алиас `/start`.
- На неизвестную команду или обычный текст отвечает подсказкой и кнопкой Mini App.
- Нативное состояние `typing` на время обработки.
- Фирменный беззвучный стикер-лоадер (`assets/avari-loader.webm`, 512×512, VP9 с
  alpha, 30 fps, 1.2 с, без звука), если ответ готовится дольше `loader_delay_ms`.
  После отправки ответа стикер удаляется; `file_id` кешируется в памяти процесса.
- При старте регистрирует команды и Menu Button (`web_app`). `setup-profile`
  дополнительно применяет имя, описания, аватар, privacy-настройки и команды.

Сценарии из `avari-cluster`, для которых в текущем Control Plane нет API
(deep-link привязка/вход через бота, MCP-подтверждения, админские команды),
намеренно не включены.

## Конфигурация

Пример: [`packaging/avari-bot.config.example.json`](../packaging/avari-bot.config.example.json).
Секреты в конфиге не хранятся: `token_file` указывает на отдельный файл `0600`
(обычный файл, не symlink). `profile` используется только командой
`setup-profile`.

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

## BotFather-only

Через Bot API недоступны:

- картинка в блоке «Что умеет этот бот?» — загрузить `assets/bot/description.jpg`
  (640×360 JPEG) в `@BotFather` → `Edit Description Picture`;
- Main Mini App URL — проверить/выставить `https://cp.avari.dev/tma` в настройках
  Mini App у `@BotFather`.

Аватар (`assets/bot/avatar.jpg`) и описания применяются через `setup-profile`.
