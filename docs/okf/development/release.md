---
type: "Playbook"
title: "Подготовка выпуска"
status: draft
generated: { by: "process:codex", at: "2026-12-28T20:20:11Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/docs/OPERATIONS.md"
---
# Подготовка выпуска

Перед обновлением сохрани бинарник, unit и конфиги вне управляемого каталога. Проверь миграции на копии базы. После обновления проверь readiness CP и фактическую готовность протоколов Gate. Публикация и работа с реальным узлом требуют отдельного решения.

См. [Изменение SQLite](../playbooks/migration.md).
