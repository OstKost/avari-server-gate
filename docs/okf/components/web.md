---
type: "Component"
title: "Web и TMA"
status: draft
generated: { by: "process:codex", at: "2026-12-28T20:20:11Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/web/README.md"
---
# Web и TMA

React-приложение вызывает CP через src/api. Сессия живёт в памяти, обновления координирует HTTP-клиент. TMA передаёт сырой initData. Для локальных сценариев mock/vitePlugin.ts подключает src/mock, тесты используют mockFetch. Проверяй отдельно production-сборку.

См. [Дизайн-система](../components/design.md).
