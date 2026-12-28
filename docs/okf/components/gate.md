---
type: "Component"
title: "Gate и TUI"
status: draft
generated: { by: "process:codex", at: "2026-12-28T20:20:11Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/docs/APP_MAP_SERVER.md"
---
# Gate и TUI

Команда cmd/avari-server-gate запускает CLI или демон. TUI работает через HTTP. Обработчики internal/transport/http обращаются к internal/service, где пока сосуществуют системные контроллеры, адаптеры credentials и управление каскадами. При смене пути файла проверь оба способа записи.

Версия Gate берётся из `VERSION` при сборке Makefile через `-X main.Version`. Значение по умолчанию для прямого `go run` инициализируется из сгенерированного `internal/buildinfo/version.go` (`buildinfo.Default`), который обновляет `make sync-version` и проверяет `make check-repo`.

См. [Владение файлами Gate](../architecture/state.md).
