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

Встроенные миграции `control-plane/migrations` идут по 0016 включительно. Канонический упорядоченный список в `control-plane/README.md` между маркерами `migrations:start/end` сверяется с диском (состав, порядок, дубликаты), последняя миграция проверяется в `docs/APP_MAP_SERVER.md`. Версия CP передаётся из `VERSION` через `-X main.version`, а значение по умолчанию берётся из сгенерированного `internal/buildinfo/version.go`; дрейф проверяет `make check-repo` (`make sync-version`).

См. [Доставка операции](../system/operations.md).
