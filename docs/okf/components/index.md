# Компоненты и точки входа

- [Gate и TUI](gate.md) — Команда cmd/avari-server-gate запускает CLI или демон, composition root протоколов, cascade и credentials.
- [Control Plane](control-plane.md) — Отдельный Go-модуль: internal/httpapi, bounded contexts internal/domain/*, ролевые store-интерфейсы, SQLite WAL и фоновые циклы internal/background.
- [Шлюз MCP](mcp.md) — POST /mcp принимает JSON-RPC, enum'ы и манифесты синхронизированы с каталогом протоколов.
- [Telegram-бот](bot.md) — Точка входа cmd/avari-bot, обработка обновлений в internal/telegrambot.
- [Внешний сенсор](probe.md) — Команда cmd/avari-probe-sensor обслуживает диагностические запросы.
- [Web и TMA](web.md) — React-приложение работает через src/api, mock изолирован в web/mock, дизайн-система в web/src/ds.
- [Дизайн-система](design.md) — В приложении используются токены, шрифты и компоненты web/src/ds; docs/design — исторический архив.
