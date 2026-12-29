---
type: "Architecture Overview"
title: "Границы системы"
status: draft
generated: { by: "process:codex", at: "2026-12-28T20:20:11Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/docs/APP_MAP_SERVER.md"
---
# Границы системы

Web и TMA обращаются к CP. Бот и MCP используют отдельные схемы доступа к тому же CP. Только CP хранит намерения пользователей в SQLite. Gate на каждом узле управляет локальными сервисами. При сбое канала управления проверяй доступность сервиса отдельно от доступности SSH.

Внутри Gate внешние точки входа (CLI, HTTP, TUI) сходятся в composition root `cmd/avari-server-gate`, который передаёт явные зависимости в тонкий `internal/service`. Реализации вынесены в `internal/credential`, `internal/cascade` и `internal/protocol/{mieru,hysteria,awg,vless}`; протокольные пакеты независимы друг от друга и от HTTP-транспорта, а wiring системных контроллеров остаётся только в `cmd` (проверяется `internal/architecture`). Запись управляемых файлов и состояние credentials/каскадов идут через `internal/platform/sys` и `internal/platform/lock`, поэтому legacy- и credential-потоки не обходят общую сериализацию и восстановление.

См. [Доставка операции](../system/operations.md).
