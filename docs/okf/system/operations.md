---
type: "Data Flow"
title: "Доставка операции"
status: draft
generated: { by: "process:codex", at: "2026-12-28T20:20:11Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/control-plane/internal/app/outbox.go"
---
# Доставка операции

ProcessOnce получает пачку операций с lease; расписание тиков задаёт `internal/background.OutboxLoop.Run(ctx)`. Ключ группировки берётся из credential, при его отсутствии используется профиль. Повтор в пачке возвращается в очередь. Потеря ответа после применения требует сверки по операции до повторной мутации. Проверь также сценарий перезапуска воркера.

См. [Control Plane](../components/control-plane.md).
