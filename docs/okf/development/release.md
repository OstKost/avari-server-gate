---
type: "Playbook"
title: "Подготовка выпуска"
status: draft
generated: { by: "process:codex", at: "2026-12-28T20:20:11Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/docs/OPERATIONS.md"
---
# Подготовка выпуска

Единый источник версии — файл `VERSION` в корне (для ветки 3.6.0 пока сохраняется `3.5.0`). `make sync-version` детерминированно обновляет сгенерированные файлы `internal/buildinfo/version.go` в каждом Go-модуле и версии `web/package.json`/`package-lock.json` без переформатирования. Makefile читает `VERSION` и передаёт его через `-ldflags -X` в Gate, CP, MCP (включая внутренние `serverVersion` и `clientVersion`), bot и probe; значения по умолчанию для прямого `go run` берутся из `buildinfo.Default`. `make check-repo` запускает `scripts/sync_version.py --check` и проверяет инициализацию и `-ldflags`; дрейф недопустим.

Перед обновлением сохрани бинарник, unit и конфиги вне управляемого каталога. Проверь миграции на копии базы и точное упорядоченное соответствие канонического списка в `control-plane/README.md` (маркеры `migrations:start/end`) каталогу `control-plane/migrations`, а также последнюю миграцию в `docs/APP_MAP_SERVER.md`. После обновления проверь readiness CP и фактическую готовность протоколов Gate. Публикация и работа с реальным узлом требуют отдельного решения.

См. [Изменение SQLite](../playbooks/migration.md).
