---
type: "Playbook"
title: "Перенос границы модуля"
status: stable
generated: { by: "process:codex", at: "2026-12-29T00:00:00Z" }
verified: { by: "process:codex", at: "2026-12-29T14:21:02Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/docs/APP_MAP_SERVER.md"
---
# Перенос границы модуля

Зафиксируй внешнее поведение тестом на текущем коде. Перенеси одну ответственность, сохранив вызовы потребителей. Общие блокировки, атомарную запись, backup/restore, exec и systemd не дублируй в контроллерах: используй `internal/platform/lock` и `internal/platform/sys`, а системные зависимости собирай в composition root `cmd/avari-server-gate`. Протокольные пакеты `internal/protocol/*` не должны импортировать друг друга, HTTP-транспорт или service; wiring проверяй архитектурным тестом `internal/architecture`. Внешние импорты `internal/service` при переносе сохраняй через type-alias/обёртки.

В CP транспорт живёт в `internal/httpapi` (маршрутизация, middleware, request ID, error envelope, CORS/Origin, cookie-origin, CSRF cookie/header и сравнение хэша, rate limit), домены — в `internal/domain/*` (auth, profiles, billing, diagnostics, cascade, admin, mcp, bot) с общим kernel `internal/domain/shared`, а `internal/app` остаётся только композиционным слоем и совместимым surface для `cmd`/существующих тестов. Домены не импортируют `internal/app`; транспорт не импортирует домены; cross-domain зависимости передаются явными интерфейсами или composition root, без конкретных сервисов других контекстов в полях домена. Новые доменные проверки пиши изолированно через `internal/testutil/domaintest` без полного `App`, сохраняй существующие ожидания и негативные сценарии, включая точные audit actions/фильтры и CSRF guard. Не дублируй логику в compatibility-обёртках. Сравни строковые литералы с pre-move, тесты, покрытие и пропуски; обнови карту, концепты CP и журнал OKF. Перед приёмкой проведи отдельное ревью.

См. [Матрица изменений](../development/checks.md).
