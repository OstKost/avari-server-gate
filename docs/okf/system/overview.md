---
type: "Architecture Overview"
title: "Границы системы"
status: stable
generated: { by: "process:codex", at: "2026-12-29T00:00:00Z" }
verified: { by: "process:codex", at: "2026-12-29T14:21:02Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/docs/APP_MAP_SERVER.md"
---
# Границы системы

Web и TMA обращаются к CP. Бот и MCP используют отдельные схемы доступа к тому же CP. Граница Web отделяет рантайм `web/src` от mock/dev-инструментов `web/mock`: production-граф импортов не достигает mock, а mock Vite-плагин подключается только вне build; дизайн-система имеет единственный рантайм-источник `web/src/ds`, тогда как `docs/design` остаётся историческим архивом прототипов. Только CP хранит намерения пользователей в SQLite. Gate на каждом узле управляет локальными сервисами. При сбое канала управления проверяй доступность сервиса отдельно от доступности SSH.

Внутри Gate внешние точки входа (CLI, HTTP, TUI) сходятся в composition root `cmd/avari-server-gate`, который передаёт явные зависимости в тонкий `internal/service`. Реализации вынесены в `internal/credential`, `internal/cascade` и `internal/protocol/{mieru,hysteria,awg,vless}`; протокольные пакеты независимы друг от друга и от HTTP-транспорта, а wiring системных контроллеров остаётся только в `cmd` (проверяется `internal/architecture`). Запись управляемых файлов и состояние credentials/каскадов идут через `internal/platform/sys` и `internal/platform/lock`, поэтому legacy- и credential-потоки не обходят общую сериализацию и восстановление.

В CP внешние HTTP-запросы приходят в `internal/httpapi.Router` (middleware, request ID, error envelope, CORS/Origin, cookie-origin, CSRF cookie/header и сравнение хэша, rate limit), затем попадают в доменный обработчик соответствующего bounded context (`internal/domain/auth|profiles|billing|diagnostics|cascade|admin|mcp|bot`). Cross-domain вызовы идут через явные интерфейсы, а динамические зависимости `App` (store/Argon2/экспорт MCP) передаются провайдерами из composition root. Домены используют общий kernel `internal/domain/shared` и ролевые интерфейсы `internal/store`, а `internal/app` только собирает зависимости, регистрирует маршруты и предоставляет совместимый surface для `cmd` и существующих тестов. `cmd/avari-control-plane` остаётся composition root фоновых циклов и HTTP-сервера. Внешние маршруты и форматы JSON CP не меняются при переносе границ.

Релизный контур собирает шесть компонентов (Gate, CP, MCP, bot, probe-sensor, web) и version-манифест локально через `make release-build` без публикации; tag-only workflow сначала выполняет полный `make check`. Активная документация находится в `docs/`, исторические планы и отчёты — в `docs/archive/`, архитектурная база — в `docs/okf/`.

См. [Доставка операции](../system/operations.md), [Control Plane](../components/control-plane.md), [Подготовка выпуска](../development/release.md).
