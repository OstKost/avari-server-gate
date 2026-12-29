# CP Wave 1 — зафиксированные решения по открытым вопросам

> **Статус: историческая запись волны 1 (2026-12-24).** Это журнал решений, а не текущая спецификация. Актуальные контракты — [`api/control-plane.openapi.yaml`](../../api/control-plane.openapi.yaml), [`api/gate-credentials.openapi.yaml`](../../api/gate-credentials.openapi.yaml) и [`api/openapi.yaml`](../../api/openapi.yaml); навигация — [`README.md`](../README.md).

Дата: 2026-12-24. Основано на результатах волны 1 (`feature/cp-wave1`) и обсуждении с владельцем проекта. Контракты `api/control-plane.openapi.yaml` и `api/gate-credentials.openapi.yaml` во время волны 1 не менялись; перечисленные ниже правки контрактов/кода выполняются отдельным согласованным шагом перед волной 2.

## Решения

1. **Формат ошибок Gate — сохранить split.**
   - Legacy-эндпоинты Gate возвращают плоский `{code, message, details}`.
   - `/v1/credentials*` и `/v1/operations/*` возвращают вложенный `{"error": {"code","message","request_id","details"}}`.
   - В `api/openapi.yaml` новые схемы называются `CredentialErrorResponse` / `CredentialErrorCode`, чтобы не ломать legacy-схему `ErrorResponse`.
   - Формат legacy-ошибок не унифицируем в v1.

2. **Break-glass и сервисные Hysteria-токены — bootstrap-файлы, Gate только читает.**
   - `render_configs.py`/оператор пишет `/etc/avari-server-gate/breakglass.json` (`0600`) — один reserved AWG direct break-glass на узел; Gate загружает его как `kind=breakglass` через `SeedBreakglass()`.
   - Отдельный `/etc/avari-server-gate/service-hy2.json` (`0600`) с сервисными Hysteria-токенами загружается Gate напрямую в loopback HTTP auth verifier; через credential API/CP эти токены не отдаются, не считаются `managed`/orphan и не влияют на квоты.
   - Контракт Gate не расширяем новым `kind=service`; сервисные токены остаются вне API.

3. **`GET /v1/capabilities` — только числовые версии.**
   - Необязательные `gate_version` и `supported_formats` не добавляем.
   - CP проверяет обязательные числовые поля (`credential_api`, `hysteria_http_auth`, `mieru_cascade`, `awg_pools`, `cascade`, `awg_direct_clients`, `vless_clients`, `vless_empty_clients`).

4. **Hysteria 2 HTTP auth endpoint — канонический формат.**
   - `POST 127.0.0.1:8081/api/v1/hysteria/auth` с JSON `{"addr": "...", "auth": "<token>"}`.
   - Ответ: `200 {"id": "<credential_id>"}` для active managed или service-токена, иначе `401`.
   - Проверка constant-time, без логирования секрета; формат фиксируется в `docs/cp-wave1-gate.md` и тестах, OpenAPI не меняется.

5. **AWG cascade split/routing — статические правила узла.**
   - `render_configs.py`/актуатор применяет split/nft/ip rule на весь cascade-пул `10.66.66.128/25`, включая `ip rule from 10.66.66.128/25 lookup 2199` и `fwmark 0x51 lookup main`, один раз при деплое.
   - Gate-адаптер при create/rotate/revoke управляет только peer в `awg0.conf` и `awg set`.
   - Legacy `/32` сохраняется до плановой миграции managed-рендером; перед волной 2 проверяются `ip rule`/`nft` после `apply_node`.

6. **Сопоставление CP node → Gate `exit_id`.**
   - В `control-plane.openapi.yaml` в admin-модели `Node`/`NodeUpdateRequest` добавляется необязательное `gate_exit_id` (GET/PATCH).
   - Значение по умолчанию берётся из `nodes.yaml`, fallback — `slug`.
   - Gate cascade API продолжает использоваться из существующего `api/openapi.yaml` (`GET /v1/cascades`, `POST /v1/cascades/{protocol}/switch`), в `gate-credentials.openapi.yaml` не дублируется.

7. **Статусы узла и профиля.**
   - `NodeHealth.state`/`NodeDisplay.health`: `healthy | unhealthy | unknown` (без нового `unavailable`).
   - Профиль на недоступном/неизвестном узле: `unavailable`; причина — `last_error_class`.
   - Mapping документируется в контракте/README.

8. **Passkey step-up.**
   - Отдельный `step-up options` endpoint не добавляем.
   - Step-up по passkey использует challenge из `POST /v1/auth/passkey/login/options` (kind `login`/`stepup`); CP проверяет, что passkey принадлежит текущему пользователю.
   - Frontend может использовать парольный step-up; API-возможность passkey сохраняется.

9. **CSRF cookie `avari_csrf` фиксируется в контракте.**
   - Non-HttpOnly cookie `avari_csrf` (`Secure; SameSite=Lax; Path=/`, double-submit) со значением CSRF-токена.
   - Устанавливается на login/passkey login verify/telegram initdata/refresh; очищается на logout/reuse-detection/invalid refresh; значение не логируется.
   - В `control-plane.openapi.yaml` добавляется описание cookie/её жизненного цикла; код CP уже реализует поведение, frontend менять не нужно.

10. **`Idempotency-Key` — явный перечень обязательных мутаций.**
    - Обязателен для: создания/ротации/отзыва профилей, админских мутаций (approve/reject/bootstrap/reset-code/revoke-sessions/update user/node/capabilities/switch), где это явно указано в контракте.
    - Явно исключаются/необязательны: публичные auth-эндпоинты, `POST /v1/auth/step-up`, passkey register options/verify, `POST /v1/me/telegram/link-code`, `POST /v1/profiles/{id}/secret`; `DELETE /v1/me/telegram` принимает ключ опционально.
    - В контракте перечисляем обязательные endpoints вместо общего правила «для всех POST/PATCH/PUT».

11. **Bootstrap в админ-списке заявок и статус `pending`.**
    - В `RegistrationRequest` админ-списка добавляется опциональное `bootstrap: BootstrapProvisioning`.
    - В enum `BootstrapProvisioning.status` добавляется `not_started` для pending/ещё не запускавшегося bootstrap.
    - CP отдаёт поле/статус; frontend показывает retry bootstrap только для одобренных заявок, где он нужен.

12. **Пакет мелких контрактных уточнений (принят целиком).**
    1. `DELETE /v1/me/telegram` без привязки → `409 TELEGRAM_NOT_LINKED`; код добавляется в enum `ErrorCode`.
    2. Лимит pending-заявок → `429 RATE_LIMITED` + `Retry-After`; отдельный код не вводится.
    3. Переполнение ёмкости при bootstrap → единый `422 NODE_CAPACITY_EXCEEDED` (как у `POST /v1/profiles`); поправить контракт и CP.
    4. `POST /v1/admin/users/{id}/reset-code`: не кэшировать тело ответа с одноразовым кодом в `idempotency_keys`; каждый вызов выдаёт новый код и инвалидирует предыдущие неиспользованные reset-коды; endpoint исключается из replay-кэша idempotency.
    5. IP за nginx: `X-Forwarded-For`/`X-Real-IP` доверяются только от loopback; для не-loopback источников используется `RemoteAddr`.
    6. `GET /v1/admin/operations?user_id=`: фильтр применяется к `actor_id` (инициатору операции); отдельный фильтр владельца профиля в v1 не добавляется.
    7. `telegram_user_id` при регистрации — неподтверждённый контакт в заявке; не привязывается к аккаунту и не даёт входа через TMA до link-code; `409 TELEGRAM_ALREADY_LINKED` только при конфликте с уже привязанным аккаунтом (два pending-контакта допустимы).
    8. IDOR: `404 PROFILE_NOT_FOUND` для несуществующего профиля, `403 FORBIDDEN` для чужого существующего; frontend обрабатывает оба.
    9. `CascadeSwitchResponse` остаётся `{operation_id, protocol, accepted_at}` без `status`; клиент опрашивает `GET /v1/operations/{id}`.
    10. Ёмкость узла: `capacity_warning_percent` остаётся порогом, отдельное `capacity_warning` не добавляем; warning вычисляется по `current_credentials`/`max_credentials`.
    11. `ErrorResponse.error.details` — свободный JSON-объект или `null`; конкретные коды 409/503 уточняются в описаниях endpoints.
    12. Gate cascade API остаётся в `api/openapi.yaml`; в `gate-credentials.openapi.yaml` не дублируется, в документации CP/Gate — перекрёстная ссылка.

## Следствия для реализации перед волной 2

- **Gate:** добавить загрузку `service-hy2.json` в Hysteria auth verifier; покрыть тестами; зафиксировать канонический формат auth endpoint в `docs/cp-wave1-gate.md`; убедиться, что `render_configs.py` пишет `service-hy2.json` в managed-режиме и не ломает legacy-режим.
- **CP:** выставить/обновить `gate_exit_id` в admin API; обновить статус bootstrap (`not_started`) и поле `bootstrap` в админ-списке; `422 NODE_CAPACITY_EXCEEDED` при bootstrap; убрать кэширование тела `reset-code` и инвалидировать старые reset-коды; обновить тесты и документацию.
- **Контракты:** согласованно обновить `api/control-plane.openapi.yaml` (пункты 6, 9–12) и перегенерировать frontend-клиент; `api/gate-credentials.openapi.yaml` не меняется; `api/openapi.yaml` — только если понадобится уточнить описание (схемы и пути уже слиты).
- **Frontend:** использовать `bootstrap` в админ-списке заявок (после обновления контракта/клиента); остальное уже соответствует решениям.
- **Проверки:** обновить/добавить тесты, повторить `go test ./...` Gate/CP, `npm test`/`npm run build`, проверку OpenAPI-совместимости.
