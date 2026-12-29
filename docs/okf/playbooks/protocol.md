---
type: "Playbook"
title: "Добавление протокола"
status: stable
generated: { by: "process:codex", at: "2026-12-29T13:40:00Z" }
verified: { by: "process:codex", at: "2026-12-30T00:30:00Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/docs/templates/protocol-checklist.md"
---
# Добавление протокола

Определи ID, маршруты, capability, форматы, probe-порт и квоту по умолчанию в `api/protocols.yaml`. Реализуй адаптер Gate и, если протокол входит в профильный контур, маршрутизацию CP; не дублируй наборы протоколов вручную. Выполни `make generate-contracts`: обновятся константы Gate/CP/MCP/Web, метаданные форматов (подписи, расширения, content-type, признак ссылки), `CASCADE_ROUTE` из списка routes каталога, все enum'ы OpenAPI (включая inline `Cascade.protocol`/`SecretResponse.format`; direct-only протокол не попадёт в cascade-enum'ы и не будет предлагать cascade в Web), MCP-манифесты v1/v2 без изменения legacy набора tools, `internal/gateclient`, `control-plane/internal/gate/generated` и web-типы. Добавь проверки повторного создания, ротации, отзыва, отказа при неподдерживаемом маршруте, direct-only availability в CP/MCP и согласованности наборов; `make check-generated` (drift-check + tagged synthetic `contracts_integration` e2e после `npm ci`) должен быть чистым, а чистый `go test ./scripts/contracts` — проходить без `web/node_modules`. Обнови матрицу протоколов и OpenAPI-описание. Для direct-only протокола не добавляй каскадные capability/маршруты и явно проверь отказ `route=cascade` в CP; если протоколу нужна отдельная capability (например `qeli_direct`/`trusttunnel_direct`), добавь её в Gate handler, схемы capability OpenAPI и CP-структуру, а также проверь отсутствие флага без зарегистрированного адаптера. При изменении таблиц с фиксированным CHECK протокола в SQLite добавь новую миграцию с сохранением строк/индексов (см. `0019_direct_protocols.sql`) и обнови канонический список миграций в `control-plane/README.md` и последнюю миграцию в `docs/APP_MAP_SERVER.md`.

См. [Границы OpenAPI](../architecture/api.md).
