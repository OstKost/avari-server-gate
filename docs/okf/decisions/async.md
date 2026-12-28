---
type: "ADR"
title: "Предложение ADR-0001"
status: draft
generated: { by: "process:codex", at: "2026-12-28T20:20:11Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/docs/adr/0001-async-node-commands.md"
---
# Предложение ADR-0001

ADR имеет статус Proposed. В нём рассматривается доставка при частичной недоступности узлов. Пересылка команд через другие узлы остаётся предложением. Для разбора текущих повторов смотри обработку outbox в CP.

См. [Доставка операции](../system/operations.md).
