---
type: "Invariant"
title: "Доступ и выдача секретов"
status: draft
generated: { by: "process:codex", at: "2026-12-28T20:20:11Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/docs/OPERATIONS.md"
---
# Доступ и выдача секретов

Доступ к Gate ограничен loopback и токеном из файла с режимом 0600. Публичные cookie-запросы CP требуют проверок Origin и CSRF. Нельзя использовать токен MCP как сессию Web. Выдача секрета отделена от метаданных и требует Cache-Control no-store. Проверь ошибки, аудит и отсутствие секрета в списках.

См. [Границы OpenAPI](../architecture/api.md).
