---
type: "Component"
title: "Шлюз MCP"
status: stable
generated: { by: "process:codex", at: "2026-12-28T20:20:11Z" }
verified: { by: "process:codex", at: "2026-12-29T14:21:02Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/docs/MCP.md"
---
# Шлюз MCP

POST /mcp принимает JSON-RPC. Шлюз передаёт авторизацию во внутренний /agent/v1/ CP без собственной БД. CP проверяет токен при каждом запросе. Создание профиля через заявку требует подтверждения владельца в Web. Админский инструмент `admin_list_nodes` и `GET /agent/v1/admin/nodes` не отдают ключ `ip`; настроенный IP остаётся только в административном API CP `/v1/admin/nodes*`, новых публичных маршрутов нет.

Enum'ы протоколов и маршрутов инструментов, описание `prepare_create_profile` и валидация используют сгенерированный `mcp/internal/protocolcatalog` из `api/protocols.yaml`. `scripts/contracts` синхронизирует и drift-проверяет оба манифеста: `mcp/api/tools-v1.json` сохраняет legacy-семантику (6 прежних инструментов, без новых публичных tools) и получает только актуальные protocol/route enum и protocol description; `mcp/api/tools-v2.json` остаётся точным манифестом `tools.Definitions()`; ordered-JSON rewrite сохраняет неизвестные поля и их порядок. Agent availability CP (`/agent/v1/availability`) отдаёт direct-блок для каждого credential-протокола, но опускает cascade-блок для direct-only протоколов.

Версия MCP (3.6.0) задаётся из `VERSION` при сборке через `-X`: `main.version`, `avari-mcp/internal/server.serverVersion` для `serverInfo` и `avari-mcp/internal/cpclient.clientVersion` для User-Agent. Значения по умолчанию для `go run` инициализируются из сгенерированного `mcp/internal/buildinfo/version.go` (`buildinfo.Default`) и проверяются `make check-repo`; обновление — `make sync-version`. `make release-build` включает MCP в `avari-server-gate-mcp-linux-amd64.tar.gz` (бинарник, systemd unit, nginx conf, README) и version-манифест без публикации.

См. [Доступ и выдача секретов](../architecture/security.md).
