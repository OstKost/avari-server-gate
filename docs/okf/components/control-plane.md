---
type: "Component"
title: "Control Plane"
status: draft
generated: { by: "process:codex", at: "2026-12-28T20:20:11Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/control-plane/README.md"
---
# Control Plane

В отдельном Go-модуле internal/app объединяет HTTP, операции профилей и фоновые циклы. Контракт internal/store реализован в internal/store/sqlite. Клиент internal/gate использует SSH с закреплённым ключом хоста. Для тестов доступен internal/fakegate. Истечение MCP-заявок вынесено из GET в `RunMCPActionsLoop`/`ExpireMCPActionsOnce` под context завершения; `GET /v1/me/notifications` и `GET /v1/me/mcp/actions` read-only, а просроченные pending проецируются как `expired` с сохранением фильтров, пагинации и `CountPendingMCPActions`.

Встроенные миграции `control-plane/migrations` идут по 0017 включительно. Миграция 0017 добавляет индекс `(audience, slot)` для чтения `availability_history` без изменения порядка столбцов и миграции 0016. Канонический упорядоченный список в `control-plane/README.md` между маркерами `migrations:start/end` сверяется с диском (состав, порядок, дубликаты), последняя миграция проверяется в `docs/APP_MAP_SERVER.md`. Версия CP передаётся из `VERSION` через `-X main.version`, а значение по умолчанию берётся из сгенерированного `internal/buildinfo/version.go`; дрейф проверяет `make check-repo` (`make sync-version`).

См. [Доставка операции](../system/operations.md).
