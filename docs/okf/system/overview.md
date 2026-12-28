---
type: "Architecture Overview"
title: "Границы системы"
status: draft
generated: { by: "process:codex", at: "2026-12-28T20:20:11Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/docs/APP_MAP_SERVER.md"
---
# Границы системы

Web и TMA обращаются к CP. Бот и MCP используют отдельные схемы доступа к тому же CP. Только CP хранит намерения пользователей в SQLite. Gate на каждом узле управляет локальными сервисами. При сбое канала управления проверяй доступность сервиса отдельно от доступности SSH.

См. [Доставка операции](../system/operations.md).
