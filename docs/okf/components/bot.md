---
type: "Component"
title: "Telegram-бот"
status: stable
generated: { by: "process:codex", at: "2026-12-28T20:20:11Z" }
verified: { by: "process:codex", at: "2026-12-29T14:21:02Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/docs/TELEGRAM_BOT.md"
---
# Telegram-бот

Административная команда `/status` поддерживает необязательный счётчик частично доступных узлов. CP переключает источник статуса и событий рассылки централизованно, используя прежние Bot API и очередь.

Точка входа cmd/avari-bot, обработка обновлений в internal/telegrambot. Бот обращается к Bot API CP с HMAC. При изменении доставки проверяй повторы обновлений и подтверждения, а также отсутствие чувствительных полей в ошибках. Версия бота передаётся из `VERSION` через `-X main.version`; значение по умолчанию для `go run` берётся из сгенерированного `internal/buildinfo/version.go` и проверяется `make check-repo` (`make sync-version`).

Начиная с миграции 0016 CP хранит события доступности, очередь персональных уведомлений и отзывы; миграция 0016 аддитивная. Бот получает задания с ограниченным сроком аренды и передаёт ответ пользователя в CP. Учитывай отключение уведомлений в настройках Web и защиту от повторного голосования. `make release-build` включает бота в `avari-bot-linux-amd64.tar.gz` (бинарник, unit и пример конфига) и version-манифест.

См. [Доступ и выдача секретов](../architecture/security.md).
