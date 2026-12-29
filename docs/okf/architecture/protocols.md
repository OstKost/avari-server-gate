---
type: "Contract"
title: "Поддержка маршрутов"
status: stable
generated: { by: "process:codex", at: "2026-12-29T13:40:00Z" }
verified: { by: "process:codex", at: "2026-12-30T00:30:00Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/docs/PROTOCOLS.md"
---
# Поддержка маршрутов

Канонический набор протоколов, маршрутов, capabilities, форматов и квот — `api/protocols.yaml`. Обязательный `credential_api`-протокол объявляет хотя бы один формат; malformed trailing YAML отклоняется. Сгенерированные наборы Gate, CP, MCP, Web, OpenAPI enum'ы (включая inline `Cascade.protocol`/`SecretResponse.format` и cascade-подмножество для direct-only протоколов), MCP-манифесты v1/v2 и метаданные сверяются тестом согласованности и drift-check. Все `probe_ports` протокола рендерятся в каталог, алиасы проверяются на коллизии со всеми ID протоколов (включая объявленные позже). Сгенерированные наборы выдаются копиями/getter'ами, поэтому вызывающий код не может изменить общее состояние каталога. CP/MCP валидируют `protocol` и `route` совместно через `SupportsRoute`, cascade-эндпоинты и представления, `fakegate` и `ListCascadeStates` используют `CascadeProtocolIDs`; `CascadeRouteID`/`CASCADE_ROUTE` разрешаются из списка routes каталога, а не из литерала. `/v1/availability` и `/v1/public/topology` перебирают все credential-протоколы: direct-блок сохраняется всегда, cascade-блок добавляется только для протоколов с маршрутом cascade; agent availability в MCP устроен так же и не содержит неподдерживаемый cascade. Web строит маршруты из `PROTOCOL_ROUTES` (не предлагает cascade для direct-only), а метки/расширения/типы контента/поддержку ссылок форматов и справку TMA берёт из сгенерированных метаданных; filename/extension экспорта CP также использует `FormatExtension`. Добавление реального протокола требует записи в каталог, адаптера и `make generate-contracts`, а не правки ручных списков и манифестов.

Общий Credential API поддерживает mieru, hy2 и awg для direct и cascade с квотами по умолчанию 500/500/100; capability AWG включает `awg_cascade_modes` для режимов Split/Full. Qeli и TrustTunnel добавлены в каталог как direct-only: квоты по умолчанию 500/500, форматы `qeli_uri`, `trusttunnel_uri`, `trusttunnel_toml`, capabilities `qeli_direct`/`trusttunnel_direct`; они не входят в cascade-enum'ы и cascade-состояния, а CP отклоняет `route=cascade`. Gate регистрирует адаптеры `QeliCredentialAdapter` (Qeli integration API, `users` и `share`) и `TrustTunnelCredentialAdapter` (Gate-owned `credentials.toml`, рестарт unit, экспорт через `trusttunnel_endpoint`) только для direct; capability-флаги выдаются при наличии зарегистрированного адаптера. VLESS с REALITY остаётся в каталоге как отдельный direct API вне `credential_api` и профильного контура CP. При выборе маршрута сверяй capability узла и формат экспорта. Cascade/split для Qeli и TrustTunnel не реализованы и не рекламируются; Cascade-PoC не выполнялся.

См. [Добавление протокола](../playbooks/protocol.md).
