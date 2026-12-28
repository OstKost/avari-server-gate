---
type: "Component"
title: "Внешний сенсор"
status: draft
generated: { by: "process:codex", at: "2026-12-28T20:20:11Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/internal/probesensor/probesensor.go"
---
# Внешний сенсор

Команда cmd/avari-probe-sensor обслуживает диагностические запросы. CP использует отдельный токен сенсора. Публикация ограничена маршрутом /probe. При диагностике отличай недоступность самого сенсора от результата проверки цели. Версия сенсора передаётся из `VERSION` через `-X main.version`; значение по умолчанию для `go run` берётся из сгенерированного `internal/buildinfo/version.go` и проверяется `make check-repo` (`make sync-version`).

См. [Доступ и выдача секретов](../architecture/security.md).
