# Изменения базы знаний

## 2026-12-29

- Итерация 1: добавлен единый `VERSION` 3.5.0 и детерминированная команда `make sync-version` (`scripts/sync_version.py`), которая обновляет сгенерированные `internal/buildinfo/version.go` в каждом Go-модуле и `web/package.json`/lock. Go-переменные версий инициализируются из `buildinfo.Default`, а Makefile передаёт `VERSION` через `-X` для Gate, CP, MCP (включая `serverVersion` и `clientVersion`), bot и probe. `make check-repo` запускает `sync_version.py --check`, проверяет инициализацию, `-ldflags`, web-метаданные и сверяет канонический упорядоченный список миграций в `control-plane/README.md` с `control-plane/migrations` (missing/extra/duplicates/order) плюс последнюю миграцию в `docs/APP_MAP_SERVER.md`. `make fmt-check` падает при ошибке gofmt в каждом модуле; `make check` проверяет gofmt, race/vet всех модулей, Web, документацию, секреты, установщик и OKF. CI разделён на jobs Gate, CP, MCP, Web, Docs/Secrets с кешами и надёжной проверкой форматирования. Обновлены [матрица изменений](development/checks.md), [подготовка выпуска](development/release.md), [изменение SQLite](playbooks/migration.md) и компоненты Gate/CP/MCP/bot/probe.

## 2026-12-28

- Этап 0. Описаны исходные границы модулей, доставка операций, контракты и проверки. Концепты ожидают ревью.
- После обновления исходной базы учтена доставка уведомлений через [бота](components/bot.md) и миграция 0016.
- [Стратегия тестирования](development/checks.md) дополнена правилом для асинхронных сценариев Web.
