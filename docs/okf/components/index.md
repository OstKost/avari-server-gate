# Компоненты и точки входа

- [Gate и TUI](gate.md) — Команда cmd/avari-server-gate запускает CLI или демон.
- [Control Plane](control-plane.md) — В отдельном Go-модуле internal/app объединяет HTTP и операции профилей, internal/background — фоновые циклы, internal/store — ролевые интерфейсы и SQLite.
- [Шлюз MCP](mcp.md) — POST /mcp принимает JSON-RPC.
- [Telegram-бот](bot.md) — Точка входа cmd/avari-bot, обработка обновлений в internal/telegrambot.
- [Внешний сенсор](probe.md) — Команда cmd/avari-probe-sensor обслуживает диагностические запросы.
- [Web и TMA](web.md) — React-приложение вызывает CP через src/api.
- [Дизайн-система](design.md) — В приложении используются токены, шрифты и компоненты web/src/ds.
