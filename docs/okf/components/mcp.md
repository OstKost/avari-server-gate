---
type: "Component"
title: "Шлюз MCP"
status: draft
generated: { by: "process:codex", at: "2026-12-28T20:20:11Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/docs/MCP.md"
---
# Шлюз MCP

POST /mcp принимает JSON-RPC. Шлюз передаёт авторизацию во внутренний /agent/v1/ CP без собственной БД. CP проверяет токен при каждом запросе. Создание профиля через заявку требует подтверждения владельца в Web.

См. [Доступ и выдача секретов](../architecture/security.md).
