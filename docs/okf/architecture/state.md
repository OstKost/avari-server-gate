---
type: "Invariant"
title: "Владение файлами Gate"
status: draft
generated: { by: "process:codex", at: "2026-12-28T20:20:11Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/docs/OPERATIONS.md"
---
# Владение файлами Gate

Состояние credentials и каскадов хранится раздельно в credentials.json и cascades.json. Каскадное состояние не должно содержать секретов. Для mita учитывай также server.conf.pb. Единая блокировка legacy и credential пока не подтверждена. Перед изменением проверь параллельную запись, права и восстановление после ошибки применения.

См. [Gate и TUI](../components/gate.md).
