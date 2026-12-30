---
type: "Component"
title: "Внешний сенсор"
status: stable
generated: { by: "process:codex", at: "2026-12-28T20:20:11Z" }
verified: { by: "process:codex", at: "2026-12-29T19:35:00Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/internal/probesensor/protocol.go"
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/internal/probesensor/probesensor.go"
---
# Внешний сенсор

Сенсор поддерживает прежний TCP-запрос и контракт v2 с транспортными целями. В v2 адрес, SNI, протокол, транспорт и порт сверяются с локальным файлом допуска перед любым подключением. Ответ содержит только наблюдаемые исходы и задержки.

Команда cmd/avari-probe-sensor обслуживает диагностические запросы. CP использует отдельный токен сенсора. Публикация ограничена маршрутом /probe. При диагностике отличай недоступность самого сенсора от результата проверки цели. Версия сенсора (3.6.2) передаётся из `VERSION` через `-X main.version`; значение по умолчанию для `go run` берётся из сгенерированного `internal/buildinfo/version.go` и проверяется `make check-repo` (`make sync-version`). `make release-build` включает сенсор в `avari-probe-sensor-linux-amd64.tar.gz` (бинарник, unit, env и nginx пример) и version-манифест.

См. [Доступ и выдача секретов](../architecture/security.md).
