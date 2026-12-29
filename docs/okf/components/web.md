---
type: "Component"
title: "Web и TMA"
status: draft
generated: { by: "process:codex", at: "2026-12-28T20:20:11Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/web/README.md"
---
# Web и TMA

React-приложение вызывает CP через src/api. Сессия живёт в памяти, обновления координирует HTTP-клиент. TMA передаёт сырой initData. Для локальных сценариев mock/vitePlugin.ts подключает src/mock, тесты используют mockFetch. Проверяй отдельно production-сборку.

Декоративные анимации не должны крутиться в фоне: SignalField и AuroraRoutes запускают rAF только для видимой секции в активной вкладке (IntersectionObserver + page activity), снегопад снимается при скрытой/неактивной вкладке и ручном отключении, а его переключатель «Снежинки» есть в header (состояние хранится в localStorage `avari-snowfall-enabled`). Опрос операции завершается в том числе на статусе `unknown`.

См. [Дизайн-система](../components/design.md).
