---
type: "Data Flow"
title: "Доставка операции"
status: stable
generated: { by: "process:codex", at: "2026-12-29T00:00:00Z" }
verified: { by: "process:codex", at: "2026-12-29T14:21:02Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/control-plane/internal/domain/profiles/outbox.go"
---
# Доставка операции

`ProcessOnce` в `internal/domain/profiles` получает пачку операций с lease; расписание тиков задаёт `internal/background.OutboxLoop.Run(ctx)`. Ключ группировки берётся из credential, при его отсутствии используется профиль. Повтор в пачке возвращается в очередь. Потеря ответа после применения требует сверки по операции до повторной мутации; подтверждение AWG-режима читает credential обратно. Операции `switch_cascade_exit` применяются тем же outbox и синхронизируют состояние каскада через `internal/domain/cascade`. Проверь также сценарий перезапуска воркера и reconcile в `internal/domain/profiles/reconcile.go`.

См. [Control Plane](../components/control-plane.md).
