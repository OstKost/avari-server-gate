---
type: "Playbook"
title: "Подготовка выпуска"
status: stable
generated: { by: "process:codex", at: "2026-12-28T20:20:11Z" }
verified: { by: "process:codex", at: "2026-12-29T16:44:00Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/docs/OPERATIONS.md"
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/.cursor/skills/release/SKILL.md"
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/.github/workflows/release.yml"
---
# Подготовка выпуска

Единый источник версии — файл `VERSION` в корне (**3.6.1**). `make sync-version` детерминированно обновляет сгенерированные файлы `internal/buildinfo/version.go` в каждом Go-модуле и версии `web/package.json`/`package-lock.json` без переформатирования. Makefile читает `VERSION` и передаёт его через `-ldflags -X` в Gate, CP, MCP (включая внутренние `serverVersion` и `clientVersion`), bot и probe; значения по умолчанию для прямого `go run` берутся из `buildinfo.Default`. `make check-repo` запускает `scripts/sync_version.py --check`, проверяет инициализацию, `-ldflags`, миграции и release-контракт; дрейф недопустим.

Локальная релизная сборка всех шести компонентов и version-манифеста выполняется локально, без GitHub API и без публикации: `make release-build TAG=v3.6.1 REPO=<owner>/<repo>`. Версия берётся из корневого `VERSION`; `scripts/release.py` в обоих режимах (`build` и `--manifest-only`) до любой записи проверяет, что переданные `--version`/`VERSION` совпадают с корневым `VERSION`, а `--tag`/`TAG` строго равен `vX.Y.Z`. Скрипт собирает `linux/amd64` бинарники Gate, CP, MCP, bot, probe-sensor и web, пишет детерминированные архивы `dist/avari-server-gate-linux-amd64.tar.gz`, `dist/avari-control-plane-linux-amd64.tar.gz`, `dist/avari-server-gate-mcp-linux-amd64.tar.gz`, `dist/avari-bot-linux-amd64.tar.gz`, `dist/avari-probe-sensor-linux-amd64.tar.gz`, `dist/avari-web-linux-amd64.tar.gz` и `dist/latest-avari-server-gate.json`. Манифест сохраняет поля self-update Gate (`version`, `url`, `sha256`, `notes`) и содержит `artifacts` с SHA-256 и URL всех шести архивов. `make check-release` запускает позитивные и негативные проверки release-скрипта; `scripts/check_repo` проверяет tag-gate, точную проверку `GITHUB_REF_NAME == v$(cat VERSION)` до `make check`/`make release-build`, запрет подмены `VERSION` из тега, порядок `make check` → `make release-build`, наличие всех ассетов и инструкций в `.cursor/skills/release/SKILL.md`.

`.github/workflows/release.yml` запускается только push тега `v*`, до любых `make` проверяет точное равенство `GITHUB_REF_NAME == v$(cat VERSION)`, не переопределяет `VERSION` из тега, затем выполняет полный `make check`, `make release-build` и публикует все шесть архивов и `latest-avari-server-gate.json` через `softprops/action-gh-release@v2`. Публикация, теги и push требуют явного разрешения пользователя.

При пустом кеше сборке нужен сетевой доступ для загрузки зависимостей Go и npm.

Перед обновлением сохрани бинарник, unit и конфиги вне управляемого каталога. Миграции `0015_availability.sql`, `0016_user_availability_notifications.sql`, `0017_availability_history_index.sql` и `0017_node_probe_tcp_ports.sql` аддитивные; проверь их на копии базы и точное упорядоченное соответствие канонического списка в `control-plane/README.md` (маркеры `migrations:start/end`) каталогу `control-plane/migrations`, а также последнюю миграцию в `docs/APP_MAP_SERVER.md`. Порядок выката — сначала CP, затем Gate; откат каждого компонента без ручного изменения применённых миграций описан в `docs/OPERATIONS.md` (раздел «Совместимость обновления 3.6.1: CP→Gate и откат»). После обновления проверь readiness CP и фактическую готовность протоколов Gate.

См. [Изменение SQLite](../playbooks/migration.md), [Матрица изменений](checks.md).
