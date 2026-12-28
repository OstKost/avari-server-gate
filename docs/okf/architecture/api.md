---
type: "Contract"
title: "Границы OpenAPI"
status: draft
generated: { by: "process:codex", at: "2026-12-28T20:20:11Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/docs/API.md"
---
# Границы OpenAPI

api/openapi.yaml описывает управление Gate и каскадами. api/gate-credentials.openapi.yaml выделяет общий контракт credentials и операций. api/control-plane.openapi.yaml задаёт поверхность CP. Сохраняй разные форматы ошибок legacy и credentials. Генераторы находятся в internal/gateclient и скриптах web/package.json.

См. [Поддержка маршрутов](../architecture/protocols.md).
