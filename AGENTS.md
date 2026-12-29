# Avari Server Gate

Gate управляет сервисами на узле. Control Plane (CP) хранит пользовательское состояние и доставляет операции. Web, Telegram и MCP обращаются к CP.

Перед изменением архитектуры прочитай [индекс OKF](docs/okf/index.md), связанные концепты и [журнал знаний](docs/okf/log.md). Проверь выводы по коду, тестам и OpenAPI. После изменения обнови затронутые концепты, их `sources`, статус актуальности и журнал; для `stable`-концептов убедись, что код, тесты, документация и пути источников совпадают. Завершённые планы и исторические отчёты переноси в [`docs/archive/`](docs/archive/README.md), сохраняя ссылки; активная навигация — [`docs/README.md`](docs/README.md).

## Структура

- Gate: `cmd/avari-server-gate`, `internal/domain`, `internal/service` (тонкий фасад и `facade_*.go`), `internal/credential`, `internal/cascade`, `internal/protocol/{mieru,hysteria,awg,vless}`, `internal/platform/{lock,sys}`, `internal/protocolcatalog`, `internal/contractsgen`, `internal/gateclient`, `internal/transport/http`, `internal/tui`. Composition root и wiring системных зависимостей — только в `cmd`; границы проверяет `internal/architecture`.
- Control Plane: отдельный Go-модуль `control-plane/` с `internal/httpapi` (транспорт, middleware, CSRF/Origin, rate limit), bounded contexts `internal/domain/{auth,profiles,billing,diagnostics,cascade,admin,mcp,bot}`, общим `internal/domain/shared`, ролевыми интерфейсами `internal/store` и SQLite WAL, фоновыми циклами `internal/background`, composition-слоем `internal/app` и smoke/интеграционными тестами.
- MCP: отдельный Go-модуль `mcp/` с `internal/protocolcatalog`, JSON-RPC, инструментами и манифестами `mcp/api/tools-v1.json`/`tools-v2.json`.
- Bot и внешний сенсор: `cmd/avari-bot`, `internal/telegrambot`, `cmd/avari-probe-sensor`, `internal/probesensor`.
- Web: `web/src` (React/TypeScript), `web/mock` (mock-движок, фикстуры, fetch и Vite-плагин только dev/preview; в production-граф не входит), `web/src/ds` — единственный рантайм-источник дизайн-системы, `docs/design` — исторический архив прототипов.
- Контракты и генерация: `api/protocols.yaml` — канонический каталог протоколов/маршрутов/capabilities/форматов/квот/probe-портов; `scripts/contracts` (`internal/contractsgen`) детерминированно обновляет сгенерированные константы Gate/CP/MCP/Web, enum'ы OpenAPI, MCP-манифесты, `internal/gateclient`, `control-plane/internal/gate/generated` и `web/src/generated/control-plane.d.ts`. Сгенерированные файлы не редактируй вручную.

## Проверки

Из корня запускай `make check`; он включает OKF, проверку репозитория и release-контракта, `check-release`, `fmt-check`, race/vet всех трёх Go-модулей, `check-generated`, Web, документацию, секреты и установщик. Для диагностики используй отдельные команды.

- В корне, `control-plane/` и `mcp/` по отдельности выполни `go test -race -count=1 ./...` и `go vet ./...`. Корневой Go-модуль не охватывает вложенные.
- Форматирование всех Go-модулей проверяй через `make fmt-check` (ошибка запуска gofmt или ненулевой код тоже должны ронять проверку; исправляй `make fmt`).
- В `web/` выполни `npm ci && npm run typecheck && npm test && npm run build`.
- В корне выполни `make check-docs` (`python3 scripts/check_docs.py` + негативные тесты malformed-ссылок), `python3 scripts/check_no_secrets.py`, `make check-okf`, `make check-repo`, `make check-release`, `make check-generated` (после `npm ci`; drift-check и synthetic `contracts_integration` e2e). `make sync-version` детерминированно обновляет сгенерированные `internal/buildinfo/version.go` в каждом Go-модуле и версии `web/package.json`/lock из `VERSION`; `check-repo` запускает `scripts/sync_version.py --check`, проверяет инициализацию версий из `buildinfo.Default`, `-ldflags` Makefile, канонический упорядоченный список миграций в `control-plane/README.md` (missing/extra/duplicates/order) плюс последнюю миграцию в `docs/APP_MAP_SERVER.md`, а также tag-gate, точную проверку `v$(cat VERSION)` до `make check`/`make release-build`, запрет подмены `VERSION` из тега, порядок `make check` → `make release-build` и полный набор ассетов/манифеста в release-контракте.
- Локальная релизная сборка без публикации и без обращения к GitHub: `make release-build TAG=vX.Y.Z REPO=<owner>/<repo>` (версия берётся из `VERSION`; `VERSION=X.Y.Z` допустим только при точном совпадении с корневым `VERSION`, `TAG` — строго `vX.Y.Z`) собирает `linux/amd64` артефакты Gate, CP, MCP, bot, probe-sensor, web и version-манифест `latest-avari-server-gate.json` в `dist/` (учитывай существующие поля self-update и все шесть SHA-256). `scripts/release.py` в обоих режимах (`build` и `--manifest-only`) проверяет `--version`/`VERSION` и `--tag` до любой записи. `.github/workflows/release.yml` запускается только тегом `v*`, до любых `make` проверяет точное равенство `GITHUB_REF_NAME == v$(cat VERSION)`, не переопределяет `VERSION` из тега, затем выполняет полный `make check`, `make release-build` и публикует ассеты. Не публикуй артефакты, не пушь и не создавай теги/релизы без явного разрешения.
- Проверь установщик через `bash -n packaging/scripts/install_amneziawg.sh && scripts/awg-installer/test_reproducible.sh`.
- Сверяй матрицу CI `.github/workflows/ci.yml`: отдельные jobs Gate, CP, MCP, Web, Docs/Secrets с кешами Go/npm и нужными версиями инструментов; не ослабляй проверки. Release workflow не должен терять tag-gate, существующие ассеты `avari-server-gate-linux-amd64.tar.gz`/`latest-avari-server-gate.json` и порядок проверок.
- Проверь `git diff --check`, состав изменений и [регрессионную базу](docs/plans/3.6.0-test-baseline.md). Для дефекта сначала воспроизведи падение теста. Новые проверки сопровождай негативными сценариями (red→green), без skip. Проверки с root, VM или реальными узлами требуют отдельного согласования.

## Инварианты

- Gate слушает loopback. CP проверяет ключ хоста SSH. Не открывай внутренний agent API наружу. Разделяй bearer Gate, сессию пользователя, токен MCP и HMAC бота.
- Секреты выдавай отдельной операцией с `Cache-Control: no-store`. Исключи их из списков, журналов, аудита, аргументов команд и фикстур. Не читай локальные заметки с реквизитами.
- Gate владеет конфигами узла. Сохраняй права, резервную копию и возможность восстановления. Учитывай совместный доступ legacy и credential; писатели идут через `internal/platform/lock` и `internal/platform/sys`.
- Не меняй применённые миграции. Миграции `0015_availability.sql`, `0016_user_availability_notifications.sql`, `0017_availability_history_index.sql` и `0017_node_probe_tcp_ports.sql` аддитивные; сохраняй идемпотентность, lease и обработку потерянного ответа. Порядок выката CP→Gate и откат описаны в [`docs/OPERATIONS.md`](docs/OPERATIONS.md). Не редактируй сгенерированные клиенты вручную.
- Единая версия проекта хранится в `VERSION` (3.6.1). `make sync-version` обновляет из неё сгенерированные файлы `internal/buildinfo/version.go` в каждом Go-модуле и `web/package.json`/lock; Makefile передаёт версию через `-X` во все Go-команды Gate, CP, MCP (включая внутренние `serverVersion` и `clientVersion`), bot и probe. Значения по умолчанию для прямого `go run` берутся из сгенерированного `buildinfo.Default` и проверяются `make check-repo`.
- Активная документация — в `docs/`; завершённые планы и исторические отчёты — только в `docs/archive/`. OKF-бандл `docs/okf/` поддерживай валидным и актуальным: все концепты `stable`, ссылки и `sources` проверены, журнал пополняется после изменений. `docs/README.md` ссылается на `docs/okf/index.md`.

## Канонические документы

[Карта модулей](docs/APP_MAP_SERVER.md) · [Протоколы](docs/PROTOCOLS.md) · [Контракты](docs/API.md) · [Эксплуатация](docs/OPERATIONS.md) · [CP](control-plane/README.md) · [Web](web/README.md) · [Навигация](docs/README.md) · [OKF](docs/okf/index.md) · [Архив](docs/archive/README.md) · [Release skill](.cursor/skills/release/SKILL.md)
