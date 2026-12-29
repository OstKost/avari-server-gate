# Допущения и расхождения по OpenAPI (CP-1/CP-3)

> **Статус: исторические решения волн 1/2.** Документ объясняет принятые тогда решения, но не заменяет актуальные спецификации. Текущие контракты — [`api/openapi.yaml`](../../api/openapi.yaml), [`api/gate-credentials.openapi.yaml`](../../api/gate-credentials.openapi.yaml), [`api/control-plane.openapi.yaml`](../../api/control-plane.openapi.yaml); их границы — [`docs/API.md`](../../docs/API.md), навигация — [`docs/README.md`](../../docs/README.md).

Контракт `api/control-plane.openapi.yaml` обновлён в волне 2 по решениям
`docs/cp-wave1-decisions.md` (пункты 6, 9–12): `gate_exit_id`, cookie `avari_csrf`,
явный перечень `Idempotency-Key`, `bootstrap` в админ-списке и `not_started`,
`TELEGRAM_NOT_LINKED`, `422 NODE_CAPACITY_EXCEEDED` при bootstrap, IP за nginx,
`user_id` = `actor_id`, IDOR 403/404, `CascadeSwitchResponse` без `status`,
`capacity_warning_percent` как порог и `details` как свободный JSON/null.
`api/gate-credentials.openapi.yaml` не изменялся; Gate cascade API остаётся в
`api/openapi.yaml` и не дублируется в `gate-credentials`.

## Gate API: каскады (switch/status)

- `api/gate-credentials.openapi.yaml` описывает только `capabilities`, `credentials*`,
  `operations`. Ручной switch Exit и наблюдение активного Exit идут через существующие
  пути Gate из `api/openapi.yaml`:
  - `GET /v1/cascades` → `{generation, cascades: [Cascade]}`;
  - `POST /v1/cascades/{protocol}/switch` с телом
    `{operation_id, version, target_exit, force}` → `Cascade`.
- **Решено:** в CP admin-моделях `Node` и `NodeUpdateRequest` есть необязательное
  `gate_exit_id` — mapping CP node → Gate `exit_id`. Значение по умолчанию берётся из
  `nodes.yaml`/seed, fallback — `slug` узла. PATCH меняет mapping с
  `expected_revision`/`confirm`/step-up и пишет аудит; пустая строка сбрасывает явный
  mapping (снова действует fallback `slug`). Внутреннее поле store использовалось и
  раньше, теперь сериализуется в API.
- `revision` в `CascadeProtocolView` CP = `version` каскада Gate. При ручном switch Gate
  увеличивает `version`; CP синхронизирует снимок и пишет аудит `cascade.switched`.
  Автономный failover Gate (`active_exit` меняется без CP) обнаруживается health-poll'ом
  и фиксируется аудитом `cascade.failover_observed`.
- `CascadeSwitchResponse` — `{operation_id, protocol, accepted_at}` без `status`;
  подтверждение клиент опрашивает через `GET /v1/operations/{operation_id}`.

## Статусы узла vs профиля

- В контракте CP `NodeHealth.state` и `NodeDisplay.health` имеют enum
  `healthy|unhealthy|unknown`; отдельного `unavailable` нет. CP хранит узел как
  `unhealthy` + `last_error_class` (например `host_key_mismatch`, `timeout`), а профиль
  на недоступном/неизвестном узле отображается как `unavailable` (причина —
  `last_error_class`). Это зафиксировано в описаниях схем.
- `GET /v1/availability` учитывает `admin_only` (Mithlond) для `role=user`; для
  `role=admin` Mithlond включается в direct/exit списки. Автоматический fallback на
  Mithlond для обычного пользователя исключён; явный `node_id` Mithlond для
  `role=user` → `403 ADMIN_ONLY`.

## Step-up passkey

- **Решено:** отдельный step-up options endpoint не добавляется. `POST /v1/auth/step-up`
  с `method=passkey` использует challenge из `POST /v1/auth/passkey/login/options`
  (kind `login`/`stepup`); CP проверяет, что passkey принадлежит текущему пользователю.
  Описание контракта обновлено.

## Онбординг, bootstrap и rejected-пользователь

- `BootstrapProvisioning.status`: `not_started | awaiting_node | provisioning | ready | failed`.
  - `not_started` — pending-заявка / bootstrap ещё не запускался (включая
    `GET /v1/me/registration`);
  - `awaiting_node` — заявка approved, но подходящего узла/профиля ещё нет (в т.ч.
    причина `NO_ELIGIBLE_NODE`/`NODE_CAPACITY_EXCEEDED`);
  - `failed` также отображается для rejected-заявки (отображение решения).
- `RegistrationRequest` (админ-список заявок) содержит опциональное `bootstrap`; CP
  возвращает его для каждой заявки админ-списка.
- Сохранено принятое в волне 1 поведение сессий: `POST /v1/auth/login` для
  `rejected`/`suspended` возвращает `403`; уже выданная до reject ограниченная сессия
  работает только для `/v1/me` и `/v1/me/registration`, остальные защищённые
  endpoints → `403 APPROVAL_REQUIRED`; suspended/смена пароля/админский revoke
  отзывают сессии.

## Telegram, ошибки и reset-code

- `DELETE /v1/me/telegram` при отсутствии привязки возвращает
  `409 TELEGRAM_NOT_LINKED`; код есть в enum `ErrorCode`. `Idempotency-Key` для этого
  endpoint опционален (описание параметра в контракте обновлено).
- `telegram_user_id` при регистрации — неподтверждённый контакт в заявке: не пишется в
  `users.telegram_user_id`, не даёт TMA-входа/автопривязки до link-code;
  `409 TELEGRAM_ALREADY_LINKED` — только при конфликте с уже привязанным аккаунтом
  (два pending-контакта с одинаковым ID допустимы).
- Лимит pending-заявок возвращает `429 RATE_LIMITED` с `Retry-After`; отдельный код не
  вводится.
- `POST /v1/admin/registrations/{id}/bootstrap` при переполнении ёмкости возвращает
  единый `422 NODE_CAPACITY_EXCEEDED` (как `POST /v1/profiles`); в контракт добавлен
  ответ `422`, в CP исправлен статус. Остальные 409/503 описаны в контракте.
- `POST /v1/admin/users/{id}/reset-code` требует и валидирует `Idempotency-Key`, но
  исключён из replay-кэша `idempotency_keys`: тело с plaintext-кодом не сохраняется и не
  реплеится; каждый вызов генерирует новый код и инвалидирует предыдущие
  неиспользованные reset-коды пользователя. В `one_time_codes` хранится только SHA-256
  хэш кода (с доменным разделителем и user_id), в БД/аудите/логах plaintext-кода нет.

## Лимиты ёмкости узла (80% warning)

- **Решено:** `capacity_warning_percent` остаётся порогом (обычно 80), отдельное поле
  `capacity_warning` не возвращается. CP отдаёт `current_credentials`,
  `max_credentials` и `capacity_warning_percent`; клиент вычисляет warning по
  `current_credentials`/`max_credentials`. CP блокирует выдачу при
  `current >= max_credentials` → `422 NODE_CAPACITY_EXCEEDED`;
  `max_credentials=0` → дефолт AWG 100 / Mieru/Hy2 500.

## Секреты и кэширование

- `POST /v1/profiles/{id}/secret` возвращает JSON `SecretResponse` (`format`,
  `content_type`, `payload`) и заголовки `Cache-Control: no-store`, `Pragma: no-cache`,
  `X-Content-Type-Options: nosniff`; payload не логируется, не пишется в БД/аудит/
  идемпотентность.
- Секрет не отдаётся для `provisioning`/`rotation_pending`/`revocation_pending`
  (`409 OPERATION_PENDING`), `revoked`/`failed` (`409 SECRET_UNAVAILABLE`),
  `unavailable`/недоступный узел (`503 NODE_UNAVAILABLE`).
- `POST /v1/admin/users/{id}/reset-code` отвечает с `Cache-Control: no-store`; его ответ
  не кэшируется в `idempotency_keys` (см. выше).

## Rate limit и IP

- **Решено:** IP клиента за nginx — `X-Forwarded-For` (первый адрес) и `X-Real-IP`
  доверяются только при loopback peer; для не-loopback источников используется
  `RemoteAddr`. IP применяется для rate limit и session IP; политика зафиксирована в
  info и имеет тесты.

## Admin operations filter `user_id`

- **Решено:** в `GET /v1/admin/operations` фильтр `user_id` применяется к `actor_id`
  (инициатору операции). Отдельный фильтр владельца профиля в v1 не добавляется;
  семантика зафиксирована в описании параметра и endpoint.

## IDOR и формат ошибок

- **Решено:** `404 PROFILE_NOT_FOUND` (и аналогичные `*_NOT_FOUND`) для несуществующего
  ресурса, `403 FORBIDDEN` для существующего чужого; frontend обрабатывает оба.
- `ErrorResponse.error.details` — свободный JSON-объект или `null` (без секретов);
  конкретные коды 409/503 уточняются в описаниях endpoints.

## Reconcile

- Orphan (`kind=managed` на Gate без записи CP) фиксируется с `orphan_since` и отзывается
  после grace (по умолчанию 24ч, настраивается `settings.orphan_grace_hours`).
  `kind=breakglass` игнорируется полностью (не orphan, не квота). Профиль CP без
  credential на Gate помечается `unavailable`/`failed`, секрет не пересоздаётся;
  повторный reconcile не дублирует аудит.
- При потере ответа на revoke orphan на Gate CP при следующем reconcile видит
  `state=revoked` (или отсутствие credential) и завершает синхронизацию без дублей
  отзыва.

## Оставшиеся допущения реализации

- Таймауты Gate: connect 3с, запрос 10с, секрет/создание 15с. CP использует 10с для GET
  (`capabilities`, `status`, `credentials`, `operations`, `cascades`), 15с для
  create/rotate/revoke/secret/switch (мутации идемпотентны по `operation_id`).
- В production включён `SSHTransport` (если у узла `gate_url` пуст). Для dev/тестов при
  заданном `gate_url` используется `HTTPTransport` (fake Gate). В `nodes.example.yaml`
  `gate_url` пуст.
- PostgreSQL: слой репозитория абстрагирован интерфейсом `store.Store`; реализация пока
  SQLite WAL.
- WebAuthn: проверяются challenge/origin/type, CBOR attestationObject, COSE-ключ и
  подписи assertion (ES256/EdDSA); attestation statement (кроме `none`) не валидируется.
- Telegram-бот для OTP: при отсутствии bot token работает админ-выдача кода
  (`POST /v1/admin/users/{id}/reset-code`); сетевые вызовы в тестах не выполняются.
