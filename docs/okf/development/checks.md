---
type: "Test Strategy"
title: "Матрица изменений"
status: draft
generated: { by: "process:codex", at: "2026-12-28T20:20:11Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/docs/OPERATIONS.md"
---
# Матрица изменений

Для Gate проверь HTTP и CLI, файлы и откат. Для CP проверь миграции, транзакции и повторную доставку. Для MCP проверь авторизацию и форму JSON-RPC. Для Web проверь типы, Vitest и сборку. При изменении API проверь обе стороны и генерацию. Полный запуск из корня через make check.

См. [Перенос границы модуля](../playbooks/refactor.md).

В сценарии AWG создания и ротации в web/tests/cascade-mode.test.tsx одни виртуальные часы управляют mock CP, пользовательскими действиями и ожиданиями Testing Library. При изменении опроса операций проверь переход к active и очистку таймеров после теста.
