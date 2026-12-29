---
type: "Component"
title: "Web и TMA"
status: stable
generated: { by: "process:codex", at: "2026-12-28T20:20:11Z" }
verified: { by: "process:codex", at: "2026-12-29T14:21:02Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/web/README.md"
---
# Web и TMA

React-приложение вызывает CP через src/api. Сессия живёт в памяти, обновления координирует HTTP-клиент. TMA передаёт сырой initData. Mock-движок, фикстуры и fetch-адаптер живут вне рантайма в `web/mock` (`engine.ts`, `fixtures.ts`, `mockFetch.ts`), тесты импортируют их оттуда; `mock/vitePlugin.ts` подключается Vite-конфигом только для dev/preview, поэтому production build не загружает mock и не содержит его в графе зависимостей (негативный тест `tests/mock-boundary.test.ts`, отсутствие `src/mock`). Mock использует `supportsRoute` для отбора cascade/direct-only маршрутов и берёт формат/content-type секрета из сгенерированного каталога (`PROTOCOL_FORMATS`, `FORMAT_CONTENT_TYPES`, `FORMAT_EXTENSIONS`, `FORMAT_LINK_SUPPORTED`), сохраняя совместимость фикстур и payload. Крупные страницы админки (`AdminInfraPage`, `AdminMonitoringPage`) разделены на секции и модели `src/components/admin/infra/*` и `src/components/admin/monitoring/*` без изменения UI/поведения. Наборы протоколов, маршрутов, меток, кодов, форматов, их человекочитаемых подписей/расширений/content-type/признака ссылки и `CASCADE_ROUTE` приходят из сгенерированного `src/generated/protocols.ts`; `PultRoutes`, `TmaSheets`, `SecretSheet`, `SecretModal` и `lib/format.ts` используют эти метаданные (без hardcoded карт форматов и без fallback на Mieru/Hysteria), а справка TMA строится из каталога. `CreateKeySheet` и `ProfileWorkspace` предлагают только маршруты из `PROTOCOL_ROUTES` протокола и не показывают cascade UI для direct-only протоколов; отсутствующий `cascade` в availability обрабатывается как недоступный. Mock-фикстуры строят `cascades` из `PROTOCOLS`. `src/generated/control-plane.d.ts` и `protocols.ts` проверяются на дрейф `make check-generated`; synthetic-тест временной копии с `testproto`/`testproto_uri` (build tag `contracts_integration`, запускается через `make check-generated` после `npm ci`) прогоняет генерацию и `npm run typecheck` без ручных правок Web; обычный `go test ./scripts/contracts` не требует `web/node_modules`.

Декоративные анимации не должны крутиться в фоне: SignalField и AuroraRoutes запускают rAF только для видимой секции в активной вкладке (IntersectionObserver + page activity), снегопад снимается при скрытой/неактивной вкладке и ручном отключении, а его переключатель «Снежинки» есть в header (состояние хранится в localStorage `avari-snowfall-enabled`). Опрос операции завершается в том числе на статусе `unknown`. Версия пакета синхронизируется с `VERSION` (3.6.0), а `make release-build` упаковывает `web/dist` в `avari-web-linux-amd64.tar.gz` и добавляет SHA-256 в version-манифест без публикации.

См. [Дизайн-система](../components/design.md), [Матрица изменений](../development/checks.md).
