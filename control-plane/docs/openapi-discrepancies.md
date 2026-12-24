# Допущения и расхождения по OpenAPI (CP-1/CP-3)

Контракт `api/control-plane.openapi.yaml` и `api/gate-credentials.openapi.yaml` **не редактировались**.
Ниже — что реализовано по контракту, какие приняты допущения и какие правки контракта предлагаются.

## Gate API: каскады (switch/status)

- `api/gate-credentials.openapi.yaml` описывает только `capabilities`, `credentials*`, `operations`.
  Ручной switch Exit и наблюдение активного Exit по контракту CP должны идти через Gate API.
- Реализация использует существующие пути Gate из `api/openapi.yaml`:
  - `GET /v1/cascades` → `{generation, cascades: [Cascade]}`;
  - `POST /v1/cascades/{protocol}/switch` с телом `{operation_id, version, target_exit, force}` → `Cascade`.
- CP сопоставляет `target_exit_node_id` (UUID узла CP) с `exit_id` на Gate через внутреннее поле
  узла `gate_exit_id` (или `slug`/`node_id` как fallback). В контракте CP Node такого поля нет
  (оно намеренно не отдаётся в API). **Предложение:** добавить в CP admin-контракт узла
  необязательное `gate_exit_id`/`exit_id` или отдельный mapping endpoint, а в Gate OpenAPI —
  явную секцию cascades (state/switch) со ссылкой на единый формат ошибок.
- `revision` в `CascadeProtocolView` CP = `version` каскада Gate. При ручном switch Gate
  увеличивает `version`; CP синхронизирует снимок и пишет аудит `cascade.switched`.
  Автономный failover Gate (`active_exit` меняется без CP) обнаруживается health-poll'ом
  и фиксируется аудитом `cascade.failover_observed`.

## Статусы узла vs профиля

- В контракте CP `NodeHealth.state` и `NodeDisplay.health` имеют enum `healthy|unhealthy|unknown`,
  а в тексте задачи/roadmap для недоступного узла используется слово `unavailable`.
  CP хранит узел как `unhealthy` + `last_error_class` (например `host_key_mismatch`, `timeout`),
  а профиль на таком узле отображается как `unavailable` (или остаётся `active` до reconcile/секрета).
- `GET /v1/availability` учитывает `admin_only` (Mithlond) для `role=user`; для `role=admin`
  Mithlond включается в direct/exit списки. Автоматический fallback на Mithlond для обычного
  пользователя исключён; явный `node_id` Mithlond для `role=user` → `403 ADMIN_ONLY`.

## Step-up passkey

- `POST /v1/auth/step-up` принимает `method=passkey` с `challenge_id` и `credential`, но в контракте
  нет endpoint'а выдачи WebAuthn options для step-up. Реализация принимает `challenge_id`,
  выданный `POST /v1/auth/passkey/login/options` (kind=`login`), либо challenge kind=`stepup`;
  проверяется владение passkey текущего пользователя. **Предложение:** добавить
  `POST /v1/auth/passkey/step-up/options` (или разрешить login options с Bearer) в контракт.

## Онбординг и rejected-пользователь

- По контракту `POST /v1/auth/login` для `rejected`/`suspended` возвращает `403`. Чтобы страница
  заявки могла показать причину отклонения, CP **не отзывает** сессию при reject: уже выданная
  до решения ограниченная сессия продолжает работать только для `/v1/me` и `/v1/me/registration`
  (остальные защищённые endpoints → `403 APPROVAL_REQUIRED`). Новый вход rejected-пользователя
  по-прежнему `403`. Suspended/смена пароля/админский revoke отзывают все сессии.
- `bootstrap.status=failed` для отклонённой заявки — отображение состояния; для pending/approved
  без профиля используется `awaiting_node`. В схеме `BootstrapProvisioning.status` нет `not_started`,
  поэтому pending-заявка показывает `awaiting_node` с `reason=null`.

## Удаление Telegram и коды ошибок

- `DELETE /v1/me/telegram` при отсутствии привязки возвращает `409 TELEGRAM_NOT_LINKED`
  (в enum `ErrorCode` нет отдельного `CONFLICT`; для дубля passkey используется `CREDENTIAL_CONFLICT`).
- Лимит pending-заявок (/rate limit) возвращает `429 RATE_LIMITED` с `Retry-After`; отдельного
  кода в `ErrorCode` нет. **Предложение:** добавить код `QUOTA_EXCEEDED`/`PENDING_LIMIT`.
- `POST /v1/admin/registrations/{id}/bootstrap` при переполнении ёмкости возвращает
  `409 NODE_CAPACITY_EXCEEDED` (в контракте для этого endpoint перечислены только 409/503,
  а `422 NODE_CAPACITY_EXCEEDED` указан для create profile). **Предложение:** добавить 422 в список
  ответов bootstrap.

## Лимиты ёмкости узла (80% warning)

- `NodeCapability` содержит `current_credentials` и `capacity_warning_percent` (80), но не имеет
  явного булева поля «предупреждение». CP отдаёт оба числа и не блокирует выдачу до 100%
  (при `current >= max_credentials` → `422 NODE_CAPACITY_EXCEEDED`; `max_credentials=0` → дефолт
  AWG 100 / Mieru/Hy2 500). **Предложение:** добавить `capacity_warning: bool` или `usage_percent`.

## Секреты и кэширование

- `POST /v1/profiles/{id}/secret` возвращает JSON `SecretResponse` (`format`, `content_type`, `payload`)
  и заголовки `Cache-Control: no-store`, `Pragma: no-cache`, `X-Content-Type-Options: nosniff`;
  payload не логируется, не пишется в БД/аудит/идемпотентность.
- Секрет не отдаётся для `provisioning`/`rotation_pending`/`revocation_pending` (`409 OPERATION_PENDING`),
  `revoked`/`failed` (`409 SECRET_UNAVAILABLE`), `unavailable`/недоступный узел (`503 NODE_UNAVAILABLE`).
- Ответ `POST /v1/admin/users/{id}/reset-code` кэшируется в `idempotency_keys` для replay semantics;
  в `one_time_codes` хранится только SHA-256-хэш кода (с доменным разделителем и user_id).
  При необходимости усилить: не сохранять тело ответа reset-code в `idempotency_keys`.

## Rate limit и IP

- За прокси nginx (loopback) IP берётся из `X-Forwarded-For`/`X-Real-IP`; для не-loopback
  источников — только `RemoteAddr`. **Предложение:** закрепить в контракте доверенный proxy
  и политику заголовков.

## Admin operations filter `user_id`

- В `GET /v1/admin/operations` фильтр `user_id` применяется к `actor_id` операции. Для операций,
  инициированных администратором (approve/switch), владелец профиля может отличаться от актора.
  **Предложение:** уточнить семантику фильтра или добавить фильтр `profile_owner_id`.

## Reconcile

- Orphan (`kind=managed` на Gate без записи CP) фиксируется с `orphan_since` и отзывается после
  grace (по умолчанию 24ч, настраивается `settings.orphan_grace_hours`). `kind=breakglass`
  игнорируется полностью (не orphan, не квота). Профиль CP без credential на Gate помечается
  `unavailable`/`failed`, секрет не пересоздаётся; повторный reconcile не дублирует аудит.
- При потере ответа на revoke orphan на Gate CP при следующем reconcile видит `state=revoked`
  (или отсутствие credential) и завершает синхронизацию без дублей отзыва.

## Таймауты Gate

- По заданию: connect 3с, запрос 10с, секрет/создание 15с. CP использует 10с для GET
  (`capabilities`, `status`, `credentials`, `operations`, `cascades`), 15с для create/rotate/revoke/
  secret/switch (мутации идемпотентны по `operation_id`, повтор безопасен).

## Тестовый транспорт

- В production включён `SSHTransport` (если у узла `gate_url` пуст). Для dev/тестов при заданном
  `gate_url` используется `HTTPTransport` (fake Gate). В `nodes.example.yaml` `gate_url` пуст.
