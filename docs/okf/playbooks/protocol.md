---
type: "Playbook"
title: "Добавление протокола"
status: stable
generated: { by: "process:codex", at: "2026-12-29T13:40:00Z" }
verified: { by: "process:codex", at: "2026-12-29T14:21:02Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/docs/templates/protocol-checklist.md"
---
# Добавление протокола

Определи ID, маршруты, capability, форматы, probe-порт и квоту по умолчанию в `api/protocols.yaml`. Реализуй адаптер Gate и, если протокол входит в профильный контур, маршрутизацию CP; не дублируй наборы протоколов вручную. Выполни `make generate-contracts`: обновятся константы Gate/CP/MCP/Web, метаданные форматов (подписи, расширения, content-type, признак ссылки), `CASCADE_ROUTE` из списка routes каталога, все enum'ы OpenAPI (включая inline `Cascade.protocol`/`SecretResponse.format`; direct-only протокол не попадёт в cascade-enum'ы и не будет предлагать cascade в Web), MCP-манифесты v1/v2 без изменения legacy набора tools, `internal/gateclient`, `control-plane/internal/gate/generated` и web-типы. Добавь проверки повторного создания, ротации, отзыва, отказа при неподдерживаемом маршруте, direct-only availability в CP/MCP и согласованности наборов; `make check-generated` (drift-check + tagged synthetic `contracts_integration` e2e после `npm ci`) должен быть чистым, а чистый `go test ./scripts/contracts` — проходить без `web/node_modules`. Обнови матрицу протоколов и OpenAPI-описание.

См. [Границы OpenAPI](../architecture/api.md).
