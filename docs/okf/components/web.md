---
type: "Component"
title: "Web и TMA"
status: draft
generated: { by: "process:codex", at: "2026-12-28T20:20:11Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/web/README.md"
---
# Web и TMA

React-приложение вызывает CP через src/api. Сессия живёт в памяти, обновления координирует HTTP-клиент. TMA передаёт сырой initData. Для локальных сценариев mock/vitePlugin.ts подключает src/mock, тесты используют mockFetch. Проверяй отдельно production-сборку. Наборы протоколов, маршрутов, меток, кодов, форматов, их человекочитаемых подписей/расширений/content-type/признака ссылки и `CASCADE_ROUTE` приходят из сгенерированного `src/generated/protocols.ts`; `PultRoutes`, `TmaSheets`, `SecretSheet`, `SecretModal` и `lib/format.ts` используют эти метаданные (без hardcoded карт форматов и без fallback на Mieru/Hysteria), а справка TMA строится из каталога. `CreateKeySheet` и `ProfileWorkspace` предлагают только маршруты из `PROTOCOL_ROUTES` протокола и не показывают cascade UI для direct-only протоколов; отсутствующий `cascade` в availability обрабатывается как недоступный. Mock-фикстуры строят `cascades` из `PROTOCOLS`. `src/generated/control-plane.d.ts` и `protocols.ts` проверяются на дрейф `make check-generated`; synthetic-тест временной копии с `testproto`/`testproto_uri` (build tag `contracts_integration`, запускается через `make check-generated` после `npm ci`) прогоняет генерацию и `npm run typecheck` без ручных правок Web; обычный `go test ./scripts/contracts` не требует `web/node_modules`.

Декоративные анимации не должны крутиться в фоне: SignalField и AuroraRoutes запускают rAF только для видимой секции в активной вкладке (IntersectionObserver + page activity), снегопад снимается при скрытой/неактивной вкладке и ручном отключении, а его переключатель «Снежинки» есть в header (состояние хранится в localStorage `avari-snowfall-enabled`). Опрос операции завершается в том числе на статусе `unknown`.

См. [Дизайн-система](../components/design.md).
