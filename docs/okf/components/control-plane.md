---
type: "Component"
title: "Control Plane"
status: draft
generated: { by: "process:codex", at: "2026-12-28T20:20:11Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/control-plane/README.md"
---
# Control Plane

В отдельном Go-модуле internal/app объединяет HTTP, операции профилей и фоновые циклы. Контракт internal/store реализован в internal/store/sqlite. Клиент internal/gate использует SSH с закреплённым ключом хоста. Для тестов доступен internal/fakegate.

См. [Доставка операции](../system/operations.md).
