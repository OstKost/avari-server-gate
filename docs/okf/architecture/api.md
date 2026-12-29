---
type: "Contract"
title: "Границы OpenAPI"
status: draft
generated: { by: "process:codex", at: "2026-12-29T00:00:00Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/docs/API.md"
---
# Границы OpenAPI

api/openapi.yaml описывает управление Gate и каскадами. api/gate-credentials.openapi.yaml выделяет общий контракт credentials и операций. api/control-plane.openapi.yaml задаёт поверхность CP. Сохраняй разные форматы ошибок legacy и credentials. Генераторы находятся в internal/gateclient и скриптах web/package.json.

Поверхность CP в `api/control-plane.openapi.yaml` не меняется при разделении CP на `internal/httpapi` и bounded-context пакеты: каждый домен регистрирует свои существующие пути через `httpapi.Router`, сохраняя методы, JSON-поля, error envelope, auth-границы, `Idempotency-Key` и `Cache-Control: no-store`. Транспортные проверки (request ID, CORS/Origin, cookie-origin, CSRF cookie/header и сравнение хэша, rate limit) остаются общими в `internal/httpapi`, а не дублируются в доменах. Audit actions и фильтры операций (`create_profile`, `rotate_profile`, `revoke_profile`, `approve_registration`, `switch_cascade_exit`, `gate_bootstrap`) сохранены как в pre-move контракте.

См. [Поддержка маршрутов](../architecture/protocols.md).
