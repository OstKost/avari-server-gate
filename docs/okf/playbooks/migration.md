---
type: "Playbook"
title: "Изменение SQLite"
status: draft
generated: { by: "process:codex", at: "2026-12-28T20:20:11Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/control-plane/README.md"
---
# Изменение SQLite

Добавь следующий SQL-файл в control-plane/migrations. Проверь создание пустой БД, обновление предыдущей версии с данными и повторный запуск. Перед откатом убедись, что старый бинарник работает с новой схемой. Уточни список миграций по каталогу.

См. [Control Plane](../components/control-plane.md).
