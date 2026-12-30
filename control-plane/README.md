# Avari Control Plane

Отдельный Go-модуль Control Plane для Avari Server Gate. Размещается на Moria,
доступен как `https://cp.avari.dev`, слушает только `127.0.0.1:8099` (за nginx TLS 443).

> Навигация по документации — [`docs/README.md`](../docs/README.md). Актуальная матрица протоколов — [`docs/PROTOCOLS.md`](../docs/PROTOCOLS.md), API-границы — [`docs/API.md`](../docs/API.md), эксплуатация — [`docs/OPERATIONS.md`](../docs/OPERATIONS.md).
Не импортирует Go-пакеты Gate; общается с Gate узлов через SSH (`golang.org/x/crypto/ssh`,
`direct-tcpip` к `127.0.0.1:9081`, отдельный Ed25519-ключ на узел, pin host key).

> В этом репозитории только код, тесты, миграции и примеры конфигов/ops.
> Реальные VPS/Moria не изменяются; все identifiers/токены/ключи/адреса в коде и примерах — фиктивные.
> Версия проекта — 3.7.0 из корневого `VERSION` (`make sync-version`).

## Структура

```
control-plane/
  cmd/avari-control-plane/   CLI: serve, migrate, admin add, node seed/set-token, keys reencrypt, init
  migrations/                встроенные SQL-миграции (go:embed, применяются при старте и `migrate`;
                             канонический упорядоченный список ниже)
  internal/config/           YAML-конфиг + env overlays (без секретов в конфиге)
  internal/cpsec/            AES-256-GCM токенов Gate (key_id, AAD node_id+token_version), Argon2id, коды/хэши
  internal/auth/             JWT HS256, проверка Telegram initData HMAC-SHA256, WebAuthn verify (ES256/EdDSA)
  internal/gate/             Gate-клиент: обёртка с интерфейсом Transport, SSHTransport, HTTPTransport
                             (fake/dev), circuit breaker, таймаутами и лимитом конкурентности/ответа
  internal/gate/generated/   Сгенерированный из api/openapi.yaml CP→Gate клиент (oapi-codegen v2.5.1);
                             вручную не редактируется, проверяется make check-generated
  internal/protocolcatalog/  Сгенерированные константы протоколов/маршрутов из api/protocols.yaml
  internal/fakegate/         in-process fake Gate для тестов (httptest/fake SSH);
                             supported_formats/content-type берутся из protocolcatalog
  internal/store/            доменные типы и ролевые интерфейсы Store (User/Registration/Profile/Node/
                             Availability/Operation/Billing/Usage/Diagnostics/MCP/Audit/Session/StepUp и др.);
                             композитный Store и WithTx сохранены для совместимости
  internal/store/sqlite/     SQLite WAL-реализация репозитория, включая MCP-токены и заявки
  internal/background/       фоновые циклы Run(ctx) с узкими зависимостями: outbox, health, availability,
                             diagnostics, reconcile, step-up, MCP cleanup, usage, billing; запуск/join в cmd
  internal/httpapi/          HTTP-транспорт CP: Router/маршрутизация, middleware, request ID, error envelope,
                             CORS/Origin, проверка cookie Origin/Referer, CSRF cookie avari_csrf/заголовок
                             X-CSRF-Token и сравнение хэша, JSON-декодирование, rate limiter, healthz/readyz
  internal/domain/           bounded contexts CP: auth (сессии/passkey/step-up/Telegram/восстановление),
                             profiles (профили/квоты/outbox/reconcile), billing (Ł/LMT/usage), diagnostics
                             (TCP/TLS/внешние пробы, DPI/ТСПУ/IP, effective health), cascade (availability/
                             topology/каскады), admin (заявки/пользователи/узлы/аудит/уведомления), mcp
                             (токены/заявки/agent API/экспорт), bot (Bot API HMAC, доставка outbox);
                             общий kernel — internal/domain/shared
  internal/app/              композиционный слой и совместимый surface: New/Handler, регистрация маршрутов
                             доменов, адаптеры одноразовых операций/воркеров, harness существующих тестов
  internal/billing/          чистая формула «Лимит» (basis points, целые Ł, без float)
  internal/testutil/         тестовые векторы WebAuthn и domaintest (изолированная сборка доменов без App)
  ops/                       примеры: config.yaml, nodes.yaml, systemd, nginx, backup/restore age, ssh
```

Исторические решения волны 1/2 по OpenAPI перенесены в [`../docs/archive/openapi-discrepancies.md`](../docs/archive/openapi-discrepancies.md); актуальные контракты — `api/*.openapi.yaml`.

Канонический упорядоченный список встроенных SQL-миграций (сверяется с `migrations/` через `make check-repo`). Миграции `0015_availability.sql`, `0016_user_availability_notifications.sql`, `0017_availability_history_index.sql`, `0017_node_probe_tcp_ports.sql` и `0019_direct_protocols.sql` аддитивны по данным (0019 пересобирает `profiles` и `node_capabilities` без фиксированного CHECK протокола, сохраняя строки и индексы); не меняй применённые файлы. Порядок выката CP→Gate и откат описаны в [`docs/OPERATIONS.md`](../docs/OPERATIONS.md#совместимость-обновления-362-cpgate-и-откат):

<!-- migrations:start -->
0001_init.sql, 0002_telegram_bot_login.sql, 0003_telegram_recovery_outbox.sql,
0004_telegram_admin_notifications.sql, 0005_telegram_first_visit_notifications.sql,
0006_mcp_agent.sql, 0007_mcp_usage_stats.sql, 0008_mcp_notifications.sql,
0009_profile_technical_name.sql, 0010_step_up.sql, 0011_billing.sql,
0012_node_diagnostics.sql, 0013_node_diagnostic_notifications.sql,
0014_node_country_codes.sql, 0015_availability.sql,
0016_user_availability_notifications.sql, 0017_availability_history_index.sql,
0017_node_probe_tcp_ports.sql, 0018_access_groups.sql,
0019_direct_protocols.sql, 0020_health_matrix.sql, 0021_health_matrix_cutover.sql
<!-- migrations:end -->


Поток HTTP-запроса CP: `internal/httpapi.Router` → middleware/request ID/Origin/cookie-origin/CSRF → доменный обработчик (`internal/domain/*`, auth guard/rate limit) → `store`/`gate` → JSON envelope. `internal/httpapi` владеет CSRF cookie/заголовком и сравнением хэша, `internal/domain/auth` хранит сессию/хэш и вызывает его helper; домены не импортируют `internal/app` и зависят от cross-domain границ через явные интерфейсы; транспортные/auth-границы (сессия Web, bearer MCP `avm_`, HMAC Bot API) разделены, внешние маршруты/JSON не изменены. Доменные тесты собираются через `internal/testutil/domaintest` без полного `App`; существующие интеграционные тесты остаются в `internal/app`.

MCP-шлюз вынесен в отдельный модуль [`mcp/`](../mcp/) и описан в [`docs/MCP.md`](../docs/MCP.md); реализация в CP не хранит секреты MCP-токенов в открытом виде.

## Модель данных и статусы

SQLite WAL (`/var/lib/avari-control-plane/cp.db`), встроенные миграции `migrations/0001_init.sql` …
`0017_availability_history_index.sql`, `0017_node_probe_tcp_ports.sql`, `0018_access_groups.sql`,
`0019_direct_protocols.sql`, `0020_health_matrix.sql`, `0021_health_matrix_cutover.sql` (0021 сохраняет состояние передачи уведомлений, 0019 сохраняет данные и снимает фиксированный CHECK протокола; 0020 отдельно добавляет сырые наблюдения, часовые сводки и инциденты Health Matrix; порядок обновления CP→Gate и откат — в [`docs/OPERATIONS.md`](../docs/OPERATIONS.md#совместимость-обновления-362-cpgate-и-откат)): `users`, `registration_requests`, `passkeys`, `passkey_challenges`, `sessions`,
`refresh_tokens`, `one_time_codes`, `used_init_data`, `nodes`, `node_capabilities`, `profiles`,
`credentials`, `operations` (outbox), `audit_events`, `settings`, `cascade_states`,
`idempotency_keys`, `password_recovery_requests`, а также таблицы Telegram/MCP-контуров
(`telegram_bot_login_requests`, `telegram_recovery_outbox`, `telegram_admin_notifications`,
`mcp_tokens`, `mcp_actions`), биллинг/трафик (`billing_settings`, `billing_accounts`,
`billing_transactions`, `billing_plans`, `billing_estimates`, `billing_payment_notices`,
`usage_counter_state`, `usage_daily`, `usage_node_status`), диагностика узлов
(`node_diagnostics`, `node_diagnostic_runs`, `node_diagnostic_notify_state`), доступность и
уведомления (`availability_history`, `availability_events`, `telegram_user_notifications`,
`availability_feedback`, `user_notification_settings`), а также группы доступа к серверам
(`access_groups`, `access_group_nodes`, `access_group_members`). Группа не даёт прав
администратора; для обычного пользователя доступные серверы — объединение его групп, без групп
новые профили не создаются, а существующие сохраняются. `admin_only` всегда только для `admin`;
`billing_exclusive` и `billing_role=exclusive` больше не участвуют в проверке доступа и остаются
биллинговыми атрибутами. Миграция `0018` создаёт редактируемые группы «Базовый доступ» и
«Эксклюзивный доступ» и переносит в них существующих пользователей и серверы.

- Профиль: `provisioning → active|failed`; `active → unavailable|rotation_pending|revocation_pending`;
  `unavailable → active|rotation_pending|revocation_pending`; `rotation_pending → active|failed`;
  `revocation_pending → revoked`. Секреты профилей в CP не хранятся.
- Имена профиля: `label` — отображаемое имя (до 64 символов), `profiles.technical_name`
  (миграция `0009_profile_technical_name.sql`) — короткое техническое имя
  `{node}-{proto}-{route}-{dev}{nn}` (до 15 ASCII-символов) для файлов/импорта; для старых
  записей заполняется backfill'ом при `Migrate`.
- Операция: `pending|dispatched|applied|failed|unknown`, lease (`lease_owner`, `lease_until`),
  single-flight на credential, backoff+jitter (детерминированный), `Idempotency-Key`.
- Токены Gate: только шифротекст AES-256-GCM (`gate_token_ciphertext`), `key_id` в конверте,
  AAD `node_id:token_version`, nonce уникален.
- Заявка/bootstrap: `bootstrap.status` — `not_started` (pending/не запускался),
  `awaiting_node` (approved без узла/профиля), `provisioning|ready|failed` (по профилю;
  `failed` также отображается для rejected). Админ-список заявок отдаёт `bootstrap` для
  каждой заявки; `GET /v1/me/registration` для pending отдаёт `not_started`.
- Узел: `gate_exit_id` — mapping на `exit_id` Gate (берётся из `nodes.yaml`/seed, fallback
  `slug`), доступен в admin GET/PATCH (`expected_revision`/`confirm`/step-up, пустая
  строка сбрасывает явный mapping на fallback `slug`). `probe_tcp_ports` — per-node
  TCP-порты диагностики (seed/GET/PATCH): не задано (`null`) → глобальный
  `diagnostics.tcp_ports`; `[]` → TCP-пробы для узла не выполняются (Hy2-only);
  явный список → только эти порты. В admin PATCH `null` сбрасывает override.
- `POST /v1/admin/registrations/{id}/bootstrap` при переполнении ёмкости возвращает
  `422 NODE_CAPACITY_EXCEEDED` (как `POST /v1/profiles`). `capacity_warning_percent` —
  порог, warning клиент вычисляет по `current_credentials`/`max_credentials`.
- `POST /v1/admin/users/{id}/reset-code` требует/валидирует `Idempotency-Key`, но не
  кэширует и не реплеит ответ с plaintext-кодом в `idempotency_keys`: каждый вызов
  генерирует новый код и инвалидирует предыдущие неиспользованные reset-коды; в БД
  хранится только хэш кода.
- `telegram_user_id` из регистрации — неподтверждённый контакт заявки (не пишется в
  `users.telegram_user_id`, не даёт TMA-входа/автопривязки); два pending-контакта
  допустимы, `409 TELEGRAM_ALREADY_LINKED` — только с уже привязанным аккаунтом.
- IDOR: `404 PROFILE_NOT_FOUND` для несуществующего профиля, `403 FORBIDDEN` для
  чужого существующего. IP за nginx: `X-Forwarded-For`/`X-Real-IP` только от loopback,
  иначе `RemoteAddr`. `GET /v1/admin/operations?user_id=` фильтрует `actor_id`.
  `CascadeSwitchResponse` — `{operation_id, protocol, accepted_at}` без `status`.

## Сборка и тесты

```sh
cd control-plane
go build ./cmd/avari-control-plane
go test -race -count=1 ./...
go vet ./...
```

Из корня: `make cp-build` собирает бинарник CP; `make release-build TAG=v3.7.0` (версия строго из корневого `VERSION`) включает `avari-control-plane-linux-amd64.tar.gz` (бинарник, systemd unit, примеры конфигов, README) и version-манифест всех шести компонентов без публикации. `make generate-contracts` перегенерирует протокольные константы, CP→Gate клиент, Gate-клиент и web-типы; `make check-generated` (входит в `make check` и CI) падает при любом дрейфе. На свежем checkout сначала выполни `cd web && npm ci` — генератору нужен `web/node_modules/.bin/openapi-typescript`; `oapi-codegen v2.5.1` берётся через `go run` из Go module cache/прокси, а `make check` сам ставит web-зависимости до drift-check. Локальный helper-тест `internal/gate/generated` проверяет сгенерированный клиент против strict HTTP double без skip; сквозной контракт запускается из root `internal/transport/http`: реальный Gate HTTP handler в `httptest` loopback с временными файлами и fake-зависимостями и scoped `go test` CP-клиента в подпроцессе (`-tags gate_contract_integration`), URL и синтетический bearer передаются только через env. Обёртка `internal/gate` сохраняет SSH/HTTP-транспорт, breaker и таймауты.

Тесты (unit + httptest с fake Gate и fake SSH) покрывают матрицу roadmap: initData
(валидный/невалидный/просроченный/повтор/чужой user/подмена), JWT (expiry, ротация refresh,
reuse → отзыв семейства, logout, step-up 10 мин), CSRF/Origin/Referer, RBAC/IDOR, rate limit
(регистрация/вход/секрет), passkey register/login/delete, outbox (идемпотентность create/rotate/revoke,
lost reply, lease/single-flight, retry/backoff, offline `rotation_pending`/`revocation_pending`, рестарт),
reconcile (orphan → аудит + авто-отзыв после 24ч, breakglass игнорируется, профиль без credential
не пересоздаёт секрет), квоты 99/99 и pending-резервирование, лимиты узла 80%/100%, availability
(нет Entry/нет Exit/оба/1 Exit/0 Exit/Mithlond/Gate unknown), circuit breaker (3 ошибки → open 30с →
half-open → 2 успеха → healthy), host key pin/смена ключа, secret `Cache-Control: no-store` и
отсутствие секретов в логах/БД/аудите, bootstrap AWG Direct, ручной switch и автономный failover.

## Конфигурация и секреты

- `/etc/avari-control-plane/config.yaml` (`0600`) — пример: `ops/config.example.yaml`.
- `/etc/avari-control-plane/master.key` (`0600`, каталог `0700`) — 32 случайных байта;
  путь переопределяется `AVARI_CP_MASTER_KEY_FILE`. Для ротации ключей рядом можно положить
  `master.key.<old>` и выполнить `keys reencrypt`.
- `/etc/avari-control-plane/jwt.key` (`0600`) — ≥32 байт случайной строки (например hex).
- Telegram bot token: файл `0600` (`telegram_bot_token_file`) или env `AVARI_CP_TELEGRAM_BOT_TOKEN`.
- SSH-ключи узлов: `/etc/avari-control-plane/ssh/<slug>.key` (`0600`).
- Ключ SSH jump-хоста (M1nas): `/etc/avari-control-plane/ssh/jump.key` (`0600`,
  symlink/group/other запрещены) + `ssh_jump.host_key_pin`.
- Токены Gate: файл `0600`, импортируются `node set-token`/`node seed` и в БД попадают только зашифрованными.

Сгенерировать ключи (не перезаписывает существующие):

```sh
avari-control-plane init --config /etc/avari-control-plane/config.yaml
```

## Развёртывание CP-0 (пример; не применялось на Moria)

1. Создать системного пользователя `avari-control-plane`, каталоги:
   `/etc/avari-control-plane` (`0700`), `/etc/avari-control-plane/ssh` (`0700`),
   `/etc/avari-control-plane/gate-tokens` (`0700`), `/var/lib/avari-control-plane` (`0700`),
   `/var/lib/avari-control-plane/backups` (`0700`).
2. Установить бинарь `/usr/local/bin/avari-control-plane`, `ops/config.example.yaml` → `config.yaml` (`0600`).
3. `avari-control-plane init` (создаст `master.key`, `jwt.key`, `0600`).
4. На каждом узле добавить публичный SSH-ключ CP в `authorized_keys` с
   `restrict,port-forwarding,permitopen="127.0.0.1:9081",from="<MORIA_IP>"` (`ops/ssh/authorized_keys.example`),
   снять host key pin узла, положить токен Gate в файл `0600` на Moria. Для fallback
   через M1nas добавить вторую строку с тем же ключом CP и `from="<M1NAS_IP>"`, а на
   M1nas — ключ jump-хоста с `permitopen` на узлы; см. `docs/OPERATIONS.md`.
5. Заполнить `ops/nodes.example.yaml` реальными адресами/pin (вне репозитория) и выполнить:
   ```sh
   avari-control-plane node seed --config /etc/avari-control-plane/config.yaml --file /etc/avari-control-plane/nodes.yaml
   ```
6. Создать первого администратора (CLI, пароль не в argv):
   ```sh
   read -rs AVARI_CP_ADMIN_PASSWORD && export AVARI_CP_ADMIN_PASSWORD
   avari-control-plane admin add --config /etc/avari-control-plane/config.yaml \
     --login admin --role admin --telegram-id '<telegram_user_id>'
   unset AVARI_CP_ADMIN_PASSWORD
   ```
   Либо opt-in env при первом старте: `bootstrap_admin_telegram_id`, `bootstrap_admin_login`,
   `AVARI_CP_BOOTSTRAP_ADMIN_PASSWORD` (создаётся только при пустой БД).
7. Установить `ops/systemd/avari-control-plane.service`, `systemctl daemon-reload && systemctl enable --now avari-control-plane`.
8. Установить `ops/nginx/cp.avari.dev.conf` (443 → `127.0.0.1:8099`), проверить, что почтовые
   сервисы/порты Moria не затронуты, и что `https://cp.avari.dev/healthz` отвечает.
9. Настроить бэкапы `ops/backup/` (age-ключ отдельно от архива; `master.key` в бэкап не входит).

`/healthz` — liveness (200), `/readyz` — проверка БД (200/503). Секреты в логах не пишутся.

## Реализованные endpoints (по `api/control-plane.openapi.yaml`)

- Service: `GET /healthz`, `GET /readyz`.
- Auth: `POST /v1/auth/register|login|refresh|logout|step-up`, `POST/GET/DELETE /v1/auth/step-up/otp*`
  (подтверждение кнопкой/кодом в Telegram-боте), passkey login/register options+verify,
  `POST /v1/auth/telegram/initdata|link`, `POST /v1/auth/password/forgot|reset`.
- Account: `GET /v1/me`, `GET /v1/me/registration`, passkeys list/delete, telegram link-code/unlink.
- Availability: `GET /v1/availability` (direct/cascade по протоколам, пул Exit, активный Exit,
  degraded/причины, имена/страны, Mithlond исключён для `role=user`).
- Profiles: `GET/POST /v1/profiles`, `GET /v1/profiles/{id}`, `POST .../rotate|revoke|secret`,
  `GET /v1/operations/{id}`.
- Admin: registrations list/approve/reject/bootstrap; users list/get/patch/reset-code/revoke-sessions;
  profiles list; nodes list/get/patch/capabilities; nodes diagnostics `GET /v1/admin/nodes/{id}/diagnostics`,
  ручной recheck `POST /v1/admin/nodes/{id}/diagnostics/recheck` и состояние сенсоров
  `GET /v1/admin/diagnostics` (детально — `docs/DIAGNOSTICS.md`; внешний сенсор —
  `cmd/avari-probe-sensor`);
  cascades overview/switch; operations; audit.
- Диагностика недоступности: `verdict` (`available|blocked|degraded|unknown`), `block_type`
  (`ip|dpi|tspu|service|none|unknown`) и история проб только для админов; пользовательские
  `/v1/availability` и `/v1/public/topology` отдают только итоговый `health` без `block_type`
  и `checks`. Зелёный `healthy` — всё доступно, жёлтый `degraded` («частично доступен») —
  часть проверок/протоколов/точек работает, красный `unhealthy`/`blocked` — только когда Gate
  недоступен и все пробы неуспешны; частично доступный узел остаётся в маршрутизации.

Cookie-эндпоинты (`refresh`, `logout`) требуют `Origin`/`Referer` только из `allowed_origins`
(`https://keys.avari.dev` и `https://cp.avari.dev`) и `X-CSRF-Token` (double-submit с non-HttpOnly cookie `avari_csrf`); access JWT только
`Authorization: Bearer`. `avari_csrf` (`Secure; SameSite=Lax; Path=/`) устанавливается на
login/passkey login verify/telegram initdata/refresh и очищается на logout/reuse-detection
и невалидном refresh. CORS без wildcard.
`Idempotency-Key` обязателен для создания/ротации/отзыва профилей и админских
approve/reject/bootstrap/reset-code/revoke-sessions/update user/node/capabilities/switch;
публичные auth, step-up, passkey register options/verify, telegram link-code и профиль-secret
исключены, `DELETE /v1/me/telegram` принимает ключ опционально.

## Биллинг «Лимит» (Ł / LMT)

- Валюта: целые `Ł`, тикер API `LMT`, 1 Ł = 1 ₽. Баланс пользователя и история
  проводок (`topup`, `charge`, `adjustment`) в `cp.db`; фонд не ведётся,
  отрицательный баланс разрешён.
- 1-го числа формируется месячный план по трафику/профилям прошлого месяца и
  списывается равными целыми частями каждый день; 20-го сохраняется
  ориентировочная оценка; при остатке на ≤7 дней отправляется Telegram-напоминание.
- Формула настраивается админом: доли `profile_share_bps`/`server_share_bps`/
  `traffic_share_bps` (сумма 10000) и `markup_bps` на стоимость общих серверов;
  `nodes.billing_exclusive` — бесплатный эксклюзивный сервер (например Entmoot),
  `nodes.monthly_cost_lmt` — месячная стоимость. Роли: `users.billing_role`
  (`standard|premium|exclusive`).
- Реквизиты — одно текстовое поле `requisites_text`; пользователь отправляет
  сообщение «Я пополнил» одной суммой, админ подтверждает/отклоняет или
  пополняет вручную.
- Маршруты: `GET /v1/me/billing`, `GET /v1/me/billing/explanation`,
  `POST /v1/me/billing/payment-notices`; админ —
  `GET /v1/admin/billing/overview`, `GET /v1/admin/billing/users/{user_id}`,
  `PUT /v1/admin/billing/settings`,
  `POST /v1/admin/billing/users/{user_id}/topup|adjust`,
  `POST /v1/admin/billing/notices/{notice_id}/confirm|dismiss`.
- Трафик: Gate `GET /v1/usage` (capability `usage_counters`) с durable
  `usage.json`; CP опрашивает здоровые узлы, хранит посуточные дельты и
  статус опроса. Сейчас источник счётчиков — AmneziaWG; Hysteria 2/Mieru
  ожидают адаптеры и пока дают нулевые счётчики.
- Фоновые задачи включаются `billing.enabled: true` (по умолчанию `false`);
  интервалы — `usage_poll_interval_seconds`/`billing_poll_interval_seconds`.
- Все фоновые циклы живут в `internal/background` и получают узкие зависимости;
  `serve` отменяет общий контекст и дожидается их завершения (join) до закрытия БД и Gate.

## Gate-клиент и устойчивость

- SSH внутри процесса CP: отдельный ключ на узел, host key pin (пустой/несовпадающий pin → отказ,
  auto-accept запрещён; смена ключа → узел `unhealthy`/`unavailable` + аудит `node.host_key_changed`),
  `direct-tcpip` к `127.0.0.1:9081` без локальных портов. Опционально
  `ssh_jump` + `gate.use_jump_fallback: true`: при connect/timeout ошибке до отправки
  запроса тот же запрос идёт через jump-хост (например M1nas) с pin обоих SSH-хостов;
  после отправки запроса повторов/fallback нет (защита мутаций от дублей). Ключ
  jump-хоста — только файл `0600`; `HTTPTransport`/`gate_url` не меняется.
- Таймауты: connect 3с, запрос 10с, секрет/создание 15с; лимит ответа 1 MiB; конкурентность 10/узел;
  circuit breaker 3 ошибки → open 30с → half-open 1 проба → 2 успеха → healthy.
- Health-poll раз в 30с ±20% jitter: `capabilities`, `status`, для Entry — `cascades`; синхронизация
  активного Exit и аудит `cascade.failover_observed`.
- Диагностика: per-node `probe_tcp_ports` (tri-state, см. `nodes.yaml`), lazy-idle Mieru
  skip, опциональная fallback-проба через `ssh_jump` (`diagnostics.probe_fallback`,
  vantage `m1nas`/`ru`) при timeout/error/reset прямого TCP-probe; «Moria timeout +
  M1nas ok» — `degraded`, а не `blocked/ip`. Подробности — `docs/DIAGNOSTICS.md`.
- Outbox-воркер: lease 30с, single-flight по credential, retry с backoff+jitter; при потере ответа
  проверяет `GET /v1/operations/{operation_id}` и/или повторяет идемпотентный вызов с тем же `operation_id`;
  без открытой транзакции БД на время HTTP-вызовов.
- Reconcile: сверка `credential_id`/статусов/capabilities; orphan managed → аудит и авто-отзыв после
  grace 24ч (настраивается `settings`/`orphan_grace_hours`); `kind=breakglass` игнорируется;
  профиль CP без credential на Gate → `unavailable`/`failed` без пересоздания секрета.

## CLI

```sh
avari-control-plane serve --config /etc/avari-control-plane/config.yaml
avari-control-plane migrate --config ...
avari-control-plane admin add --login admin --telegram-id '...' [--password-file path]
avari-control-plane node seed --file nodes.yaml --config ...
avari-control-plane node set-token --slug bree --token-file /etc/avari-control-plane/gate-tokens/bree.token --config ...
avari-control-plane keys reencrypt --config ...   # перешифровка токенов новым master.key (старые master.key.* рядом)
avari-control-plane init --config ...             # генерация master.key и jwt.key (0600)
```

## Telegram-бот и Bot API

`avari-bot` (`avari-server-gate/cmd/avari-bot`) работает как отдельный клиент
Telegram Bot API и вызывает CP по HTTPS. Доступ к `/v1/bot/*` подтверждается
заголовком `X-Avari-Bot-Key` (HMAC-SHA256 от Bot Token) и
`X-Telegram-User-Id`; сам Bot Token в CP не передаётся. Для админских команд
Telegram ID дополнительно должен входить в `telegram_bot.allowed_user_ids`
(в production: `132058094`).

Реализованные маршруты:

- `GET /v1/bot/admin/status` — статус CP, число pending-заявок, health узлов;
- `GET /v1/bot/admin/registrations` — до 10 pending-заявок в безопасной проекции;
- `POST /v1/bot/admin/registrations/{registration_id}/approve` — одобрение
  (активация пользователя + bootstrap AWG Direct, как в веб-админке);
- `POST /v1/bot/admin/registrations/{registration_id}/reject` — отклонение с
  обязательной причиной.

Действия пишутся в аудит от имени `telegram:<id>`; веб-маршруты
`/v1/admin/*` и их step-up не изменены. Команды бота: `/status`, `/requests`,
`/approve <ID> [комментарий]`, `/reject <ID> <причина>`.

Deep-link привязка и вход через Telegram реализованы в CP и боте:
`POST /v1/me/telegram/link-token`, `/v1/auth/telegram/bot/*` и соответствующие
`/v1/bot/telegram/*` маршруты; актуальное поведение и команды описаны в
[`docs/TELEGRAM_BOT.md`](../docs/TELEGRAM_BOT.md), состояние и следующие этапы —
в [`docs/TELEGRAM_BOT_ROADMAP.md`](../docs/TELEGRAM_BOT_ROADMAP.md).

## MCP-контур

MCP MVP реализован отдельным шлюзом `avari-server-gate-mcp` (`mcp/`) и
включается флагом `mcp.enabled`. CP предоставляет пользовательские маршруты
`/v1/me/mcp/tokens*`, `/v1/me/mcp/actions*` и внутренний `/agent/v1/*`,
который не проксируется nginx наружу. Агент может читать свои данные и
подготовить заявку на создание профиля; подтверждение выполняет владелец в Web ЛК.
GET `/v1/me/notifications` и `/v1/me/mcp/actions` не пишут в БД: просроченные
pending-заявки проецируются как `expired` с сохранением фильтров и пагинации,
`CountPendingMCPActions` считает только неистёкшие. Внутренний agent endpoint
`/agent/v1/admin/nodes` не отдаёт ключ `ip`; административный API CP
`/v1/admin/nodes*` сохраняет настроенный IP. Истечение выполняет фоновый
воркер `internal/background` (`MCPActionsLoop`, один проход `ExpireMCPActionsOnce`) под context
завершения процесса; пути approve/reject/отзыв токена по-прежнему меняют статус.
Подробности, токены, инструменты и откат — в [`docs/MCP.md`](../docs/MCP.md).

## Известные ограничения

- Telegram-бот для OTP: есть интерфейс `Notifier` и HTTP-реализация `TelegramBotNotifier`
  (используется, если задан bot token); при отсутствии токена работает админ-выдача кода
  (`POST /v1/admin/users/{id}/reset-code`). Сетевые вызовы в тестах не выполняются.
- WebAuthn: реализована серверная проверка challenge/origin/type, CBOR attestationObject,
  COSE-ключ и подписи assert (ES256/EdDSA); attestation statement (кроме `none`) не валидируется
  (attestation `none`); challenge одноразовый, TTL 5 мин.
- PostgreSQL: слой репозитория абстрагирован ролевыми интерфейсами `store` и композитным `store.Store`; реализация пока SQLite WAL.
- Ручной switch Exit использует существующий Gate API каскадов (`api/openapi.yaml`), т.к.
  `api/gate-credentials.openapi.yaml` не описывает cascade state/switch — см. [`docs/archive/openapi-discrepancies.md`](../docs/archive/openapi-discrepancies.md).
