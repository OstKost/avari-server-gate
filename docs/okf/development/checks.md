---
type: "Test Strategy"
title: "Матрица изменений"
status: draft
generated: { by: "process:codex", at: "2026-12-28T20:20:11Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/docs/OPERATIONS.md"
---
# Матрица изменений

Для Gate проверь HTTP и CLI, файлы и откат. Для CP проверь миграции, транзакции и повторную доставку. Для MCP проверь авторизацию и форму JSON-RPC. Для Web проверь типы, Vitest и сборку. При изменении API проверь обе стороны и генерацию. Полный запуск из корня через `make check`.

| Область | Обязательные проверки | Что проверить дополнительно |
|---|---|---|
| Версия и сборка | `make sync-version`, `make check-repo`, `make fmt-check`, `make build-all`, `make package` | Единый `VERSION`; `sync-version` детерминированно обновляет сгенерированные `internal/buildinfo/version.go` в каждом Go-модуле и `web/package.json`/lock; `-X` задаёт версии Gate, CP, MCP (включая `serverVersion` и `clientVersion`), bot и probe; значения по умолчанию для `go run` — `buildinfo.Default`, дрейф ловится `check-repo`; `fmt-check` падает при ошибке gofmt |
| Gate | `go test -race -count=1 ./...`, `go vet ./...` | HTTP/CLI, файлы, права, backup и откат; `internal/platform/lock` (канонические алиасы, межпроцессное исключение, ошибки/освобождение), `internal/platform/sys` (атомарная запись, владелец, backup/restore, runner/systemd), одновременные legacy- и credential-мутации одного конфига (`server_config.json`/`awg0.conf`) сохраняют обе записи под race; `internal/architecture` проверяет границы пакетов с негативными red→green сценариями, включая алиасы импортов: протокольные пакеты не зависят друг от друга/от HTTP-транспорта/от service, реальный wiring конструкторов и системных путей только в `cmd` (forwarding-обёртки фасада и делегирование внутри пакета-реализации не считаются ложными срабатываниями); новые пакеты `internal/credential`, `internal/cascade`, `internal/protocol/*` покрыты собственными тестами |
| Control Plane | `cd control-plane && go test -race -count=1 ./... && go vet ./...` | Миграции, транзакции, lease и повторная доставка; ролевые интерфейсы `store` покрывают композитный `Store` без пропусков и дублей, `WithTx` сохраняет контракт; фоновые воркеры `internal/background` тестируются с узкими fake-зависимостями на запуск/ошибки/отмену/disabled; lifecycle-helper `cmd` проверяет parent cancellation и ошибку HTTP serve с завершением воркеров до close и сохранением ошибки; транспорт `internal/httpapi` и bounded contexts `internal/domain/{auth,profiles,billing,diagnostics,cascade,admin,mcp,bot}` имеют изолированные тесты без полного `App` (через `internal/testutil/domaintest`), включая негативные сценарии auth/CSRF/Origin/rate limit/квот, отказы Gate, точные audit actions billing/admin, фильтры операций `approve_registration`/`gate_bootstrap`, CSRF cookie/header guard и проверку неизменности строковых литералов относительно pre-move; `internal/app` остаётся композиционным слоем, существующие интеграционные ожидания сохранены; GET `/v1/me/notifications` и `/v1/me/mcp/actions` не пишут в БД, фоновый cleanup идёт под context, fake clock и read-only проверки; независимый WebAuthn KAT ES256/EdDSA отдельно от `testutil`; `/agent/v1/admin/nodes` не отдаёт `ip`, а `/v1/admin/nodes*` сохраняет настроенный IP; канонический упорядоченный список в `control-plane/README.md` между маркерами `migrations:start/end` точно совпадает с `control-plane/migrations` через 0017 по составу и порядку (missing/extra/duplicates), последняя миграция указана в `docs/APP_MAP_SERVER.md` |
| MCP | `cd mcp && go test -race -count=1 ./... && go vet ./...` | Авторизация, JSON-RPC, версия в `serverInfo` и User-Agent из общего `VERSION`/`buildinfo.Default` |
| Web | `cd web && npm ci && npm run typecheck && npm test && npm run build` | Совпадение версии `package.json` и lock; не ослаблять ожидания |
| Документация, секреты, установщик, OKF | `python3 scripts/check_docs.py`, `python3 scripts/check_no_secrets.py`, `bash -n packaging/scripts/install_amneziawg.sh && scripts/awg-installer/test_reproducible.sh`, `make check-okf`, `make check-repo` | Новые проверки сопровождай негативными сценариями (red→green), без skip |
| CI | Jobs Gate, CP, MCP, Web, Docs/Secrets в `.github/workflows/ci.yml` | Кеши Go/npm, правильные `go.mod`/lock и версии инструментов; проверки не слабее локального `make check` |

См. [Перенос границы модуля](../playbooks/refactor.md).

В сценарии AWG создания и ротации в web/tests/cascade-mode.test.tsx одни виртуальные часы управляют mock CP, пользовательскими действиями и ожиданиями Testing Library. При изменении опроса операций проверь переход к active и очистку таймеров после теста.
