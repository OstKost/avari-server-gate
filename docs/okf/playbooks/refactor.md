---
type: "Playbook"
title: "Перенос границы модуля"
status: draft
generated: { by: "process:codex", at: "2026-12-28T20:20:11Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/docs/APP_MAP_SERVER.md"
---
# Перенос границы модуля

Зафиксируй внешнее поведение тестом на текущем коде. Перенеси одну ответственность, сохранив вызовы потребителей. Общие блокировки, атомарную запись, backup/restore, exec и systemd не дублируй в контроллерах: используй `internal/platform/lock` и `internal/platform/sys`, а системные зависимости собирай в composition root `cmd/avari-server-gate`. Протокольные пакеты `internal/protocol/*` не должны импортировать друг друга, HTTP-транспорт или service; wiring проверяй архитектурным тестом `internal/architecture`. Внешние импорты `internal/service` при переносе сохраняй через type-alias/обёртки. Сравни тесты, покрытие и пропуски. Обнови карту, концепты и журнал OKF. Перед приёмкой проведи отдельное ревью.

См. [Матрица изменений](../development/checks.md).
