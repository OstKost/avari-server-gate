# Avari Control Plane — Web + Telegram Mini App (wave 1 frontend)

Фронтенд Control Plane Avari Server Gate: веб-онбординг `https://cp.avari.dev/start`, веб-кабинет с профилями/QR/секретами, Telegram Mini App и админ-панель. Работает на мок-версии Control Plane (фикстуры, без реального CP) и готов к подключению к реальному API по контракту `api/control-plane.openapi.yaml`.

> Все значения в фикстурах, тестах и примерах — фиктивные (`EXAMPLE_ONLY_...`). Реальных секретов, токенов, ключей и адресов узлов в репозитории нет. Секреты профилей в браузере не сохраняются: только память вкладки и очистка при закрытии карточки.

## Стек и структура

- **TypeScript + React 19 + Vite** (без UI-фреймворков, внешних CDN, шрифтов, аналитики).
- **Сгенерированный типизированный клиент**: `openapi-typescript` из `../api/control-plane.openapi.yaml` → `src/generated/control-plane.d.ts` (не редактируется вручную; обновляется `npm run generate:api`). Тонкая обёртка `fetch` — `src/api/http.ts`, типизированные вызовы — `src/api/endpoints.ts`.
- **QR**: self-hosted библиотека `qrcode` (SVG в `data:` URL, без внешних QR-сервисов и без canvas).
- **Mock CP**: собственный stateful-движок по OpenAPI (`src/mock/engine.ts`, фикстуры `src/mock/fixtures.ts`). В `vite` (dev) и `vite preview` поднимается middleware-плагином на том же origin (`mock/vitePlugin.ts`), поэтому реальные браузерные `HttpOnly; Secure; SameSite=Lax` cookies работают без CORS. Для тестов — fetch-адаптер с cookie jar (`src/mock/mockFetch.ts`). Дополнительно есть standalone Node-сервер `npm run mock` (`mock/node-server.ts`, `127.0.0.1:8787`).
- **Тесты**: Vitest + React Testing Library + jsdom (`tests/`).
- **Telegram**: официальный `https://telegram.org/js/telegram-web-app.js` подключается динамически **только** в TMA-режиме (`/tma`), если `window.Telegram.WebApp` ещё нет. В обычном вебе скрипт не грузится. Читается только сырой `Telegram.WebApp.initData`; `initDataUnsafe` не используется (проверяется тестом с getter, который бросает исключение). Вызываются `ready()`/`expand()`.

```
web/
  index.html                 # без внешних скриптов/шрифтов; CSP-мета инжектится при сборке
  public/_headers            # статические security-заголовки (CSP, Referrer-Policy, ...)
  mock/                      # Vite-плагин middleware и standalone Node mock-сервер
  src/
    api/                     # HttpClient (Bearer, refresh single-flight, 401 retry, CSRF, Idempotency-Key, 429 Retry-After), Api, типы
    auth/AuthContext.tsx     # сессия в памяти: access JWT + csrf; refresh только через HttpOnly cookie
    generated/control-plane.d.ts  # сгенерировано openapi-typescript (не редактировать)
    lib/                     # router, QR, download, telegram SDK, WebAuthn, cookies, форматирование
    mock/                    # engine, fixtures, mockFetch (cookie jar для тестов)
    security/csp.ts          # CSP и security-заголовки (используются Vite-конфигом и тестами)
    components/              # UI, ProfileWorkspace, ProfileDetailPanel, SecretModal, OnboardingStatus, AppLayout, AdminLayout, StepUpDialog
    pages/                   # Start, Login, Forgot, Reset, Cabinet, Profile, Security, Tma, admin/*
    hooks/                   # useOperationPolling, useAdminAction
    styles.css               # собственная тема (light/dark), системные шрифты
  tests/                     # 9 файлов, 62 теста
```

## Запуск

Требуется Node.js 20.19+/22+ (проверено на Node 26) и npm.

```bash
cd web
npm install
npm run generate:api   # опционально: перегенерировать клиент из ../api/control-plane.openapi.yaml
npm run dev            # http://localhost:5173 — Vite + mock CP на том же origin
npm run mock           # опционально: standalone mock CP на http://127.0.0.1:8787
npm test               # Vitest + RTL (9 файлов, 62 теста)
npm run build          # tsc --noEmit + vite build → dist/
npm run preview        # http://localhost:4173 — статика dist/ + тот же mock CP middleware
```

- `typescript` закреплён на `5.9.x`: `openapi-typescript@7` использует TypeScript Compiler API 5.x.
- Прод-сборка (`npm run build`) не содержит mock-рантайма: `dist/` ожидает реальный CP на том же origin (`https://cp.avari.dev`). `vite preview` удобен для локальной демонстрации, т.к. плагин поднимает mock на том же origin.
- `VITE_API_BASE_URL` — опциональный базовый URL API (по умолчанию same-origin `''`). Для реального CP рекомендуется same-origin за reverse proxy, чтобы refresh cookie (`Path=/v1/auth`) работала без CORS.
- `VITE_MOCK=1` включает dev-подсказки mock-режима (например, кнопки имитации Telegram initData на `/tma`) в собранном бандле: `VITE_MOCK=1 npm run build`.

### Демо-аккаунты и данные mock CP (все значения фиктивные)

| Логин | Пароль | Роль / статус | Telegram ID |
|---|---|---|---|
| `admin` | `EXAMPLE_ADMIN_PASS_123` | admin, active | `100000001` |
| `demo` | `EXAMPLE_USER_PASS_123` | user, active (5 профилей, все статусы) | `100000002` |
| `demo2` | `EXAMPLE_USER2_PASS_123` | user, active, Telegram не привязан | — |
| `waiting_user` | `EXAMPLE_WAITING_PASS_123` | user, pending_approval (заявка в админке) | — |
| `rejected_user` | `EXAMPLE_REJECTED_PASS_123` | user, rejected (причина в заявке) | — |

Узлы: `Rivendell` (RU, direct + cascade entry/split), `Bree` (NL, direct + exit), `Narsil` (US, direct), `Angmar` (SG, direct; mieru 410/500 = 82% ёмкости), `Isengard` (FI, direct + exit, по умолчанию **unhealthy** → каскад degraded «1 Exit»), `Mithlond` (JP, `admin_only`, только админ; не fallback).

Статусы профилей demo: `active` (Bree/AWG/Direct, Rivendell/Mieru/Cascade, Narsil/Hy2/Direct), `unavailable` (Isengard/Hy2 — узел недоступен), `revoked`. `provisioning`/`rotation_pending`/`revocation_pending` появляются при создании/ротации/отзыве (в т.ч. отзыв на offline-узле остаётся `revocation_pending` до возврата узла). Отозванные/недоступные профили остаются в списке.

### Сценарии mock CP

В dev/preview доступен управляющий endpoint (не часть OpenAPI, только mock) и объект `window.__AVARI_MOCK_CP__`:

```bash
curl -s -X POST http://localhost:5173/__mock__/scenario \
  -H 'Content-Type: application/json' \
  -d '{"action":"node_unavailable","node":"rivendell"}'
# другие действия:
# {"action":"node_healthy","node":"rivendell"}
# {"action":"node_enabled","node":"bree","enabled":false}
# {"action":"gate_unreachable","unreachable":true}
# {"action":"egress_health","node":"bree","state":"unhealthy"}
# {"action":"node_capacity","node":"angmar","protocol":"awg","current":100,"max":100}
# {"action":"fail_next","target":"secret","status":429,"code":"RATE_LIMITED","retryAfter":5}
# GET /__mock__/scenario — текущее состояние узлов/каскадов
```

Так можно вручную увидеть: недоступный каскад → предложение создать Direct; degraded «1 Exit» и общий маршрут; gate_state=unknown; 429 + Retry-After; 503; ротацию/отзыв; переключение активного Exit в админке.

Mock проверяет `initData` структурно (наличие `user`/`auth_date`/`query_id`/`hash`, свежесть ≤ 15 минут, `hash` начинается с `mock-`), а не по HMAC Telegram-бота — реальный CP проверяет HMAC-SHA256. Mock не отправляет реальный OTP через Telegram-бота: для восстановления пароля используйте «Код восстановления» в админке (`/admin/users`) либо канал `admin`; `POST /v1/auth/password/forgot` всегда возвращает `202`.

## Экраны и маршруты

Публичные:
- `/start` — регистрация без Telegram (логин/пароль ≥ 12 символов, note, telegram-контакт) → авто-вход → экран статуса заявки с polling `GET /v1/me/registration` (500 мс): `pending` (ожидание) → `approved` + bootstrap AWG Direct (`awaiting_node` / `provisioning` / `ready` / `failed`, «Ожидает доступный узел») → кнопка «Открыть кабинет»; либо `rejected` с причиной (polling останавливается). Ошибки 401/refresh/429/сети обрабатываются.
- `/login` — вход логин/пароль, вход по passkey (WebAuthn options → verify; в mock — фиктивный credential), баннер «Сессия истекла» после неудачного refresh, ссылки на регистрацию/восстановление/TMA.
- `/forgot` — запрос восстановления: канал `telegram_bot` (OTP) или `admin` (одноразовый код администратора), всегда 202 без раскрытия аккаунта.
- `/reset` — сброс пароля по одноразовому коду; предупреждение об отзыве сессий.

Кабинет (после входа и одобрения):
- `/app` — список профилей (узел, страна, протокол, маршрут, статус, credential_id, дата), статусы `active/provisioning/unavailable/revoked/rotation_pending/revocation_pending/failed`, для недоступного узла — «не работает / сервер недоступен» (ключ не отзывается автоматически); сводка общего каскада (общий маршрут `Rivendell → Bree` или per-protocol при расхождении; предупреждение degraded «1 Exit — резервный Exit недоступен»; `gate_state=unknown` → «состояние неизвестно»); создание профиля по `GET /v1/availability` (протокол, маршрут Direct/Cascade, узел из доступных или автоматически, метка); при недоступном каскаде — предложение «Создать Direct»; Mithlond скрыт для `role=user` (и запрещён на API); ротация/отзыв через подтверждение → `202` + polling `GET /v1/operations/{id}`; 409 `REVISION_CONFLICT`, 429 `Retry-After`, 503/`NODE_UNAVAILABLE`/`CASCADE_UNAVAILABLE`/`NO_ELIGIBLE_NODE`/`APPROVAL_REQUIRED` показываются понятными баннерами.
- `/app/profiles/:id` — защищённая страница профиля (без секрета в URL): метаданные, статус, активный Exit каскада; кнопка «Показать QR и скачать» → `POST /v1/profiles/{id}/secret` (без тела/query, только владелец) → модалка с self-hosted QR, payload, копированием, скачиванием `.conf`/`.json`/`.uri`/`.yaml` и QR SVG; badge `no-store`; при закрытии (кнопка/Escape/крестик) секрет и QR очищаются из DOM/памяти, повторное открытие снова делает POST.
- `/app/security` — passkey (список, добавление через WebAuthn options/verify, удаление), привязка Telegram (привязанный ID, отвязка `DELETE /v1/me/telegram` с `Idempotency-Key`), одноразовый код привязки `POST /v1/me/telegram/link-code` (показывается один раз, `no-store`, скрывается/очищается), памятка о хранении секретов.

TMA:
- `/tma` — загружает официальный Telegram SDK (если `window.Telegram.WebApp` отсутствует), вызывает `ready()/expand()`, берёт сырой `initData` → `POST /v1/auth/telegram/initdata`. `409 TELEGRAM_NOT_LINKED` → форма привязки по одноразовому коду из веб-кабинета → `POST /v1/auth/telegram/link` (initData + код) → повторный вход. Далее — тот же `ProfileWorkspace` (список/QR/статусы/Direct при недоступном каскаде). Для `role=admin` показывается ссылка на админ-панель; для `role=user` админ-функции скрыты и `/admin/*` закрыт. В mock/dev при отсутствии Telegram доступны кнопки имитации сырого `initData` (demo/admin/demo2).

Админ-панель (только `role=admin`; для `user` — экран 403, навигация скрыта, запросы к `/v1/admin/*` не отправляются):
- `/admin/registrations` — очередь заявок: одобрить (confirm, опциональный комментарий) / отклонить (обязательная причина) / повторить bootstrap; при `403 STEP_UP_REQUIRED` открывается диалог подтверждения паролем и действие повторяется.
- `/admin/users` — список, роли/статусы/квоты (PATCH с `confirm` + `expected_revision`), выдача одноразового кода восстановления (показ один раз, `no-store`, очистка при закрытии), отзыв сессий.
- `/admin/nodes` — узлы, health/gate, capabilities по протоколам, ёмкость с предупреждением ≥ 80%, переименование (не меняет `credential_id`), PATCH узла, PUT capabilities.
- `/admin/cascades` — состояние по протоколам, пул Exit, активный Exit, read-only политика failover Gate, ручной switch (confirm + step-up + `expected_revision` → `202` + polling операции); при `gate_state=unknown` — предупреждение «состояние неизвестно» и switch недоступен.
- `/admin/operations`, `/admin/audit` — операции outbox и журнал аудита без секретов.

## Скриншоты основных экранов

Сняты Playwright (системный Chrome, headless) против `npm run dev` с mock CP; файлы в `docs/screenshots/`:

| Файл | Экран |
|---|---|
| `docs/screenshots/01-start.png` | `/start` — регистрация без Telegram (логин/пароль, note, telegram-контакт) |
| `docs/screenshots/02-cabinet-profiles.png` | `/app` — кабинет: сводка каскада (degraded «1 Exit», общий маршрут `Rivendell → Bree`), создание профиля по availability, 5 профилей demo со статусами `active`/`unavailable`/`revoked` |
| `docs/screenshots/03-profile-page.png` | `/app/profiles/{id}` — защищённая страница профиля (без секрета в URL) |
| `docs/screenshots/04-secret-modal-qr.png` | Модалка секрета: self-hosted QR, payload только в памяти, badge `no-store`, `POST /v1/profiles/{id}/secret`, скачивание `.conf`/QR SVG, «Скрыть секрет» |
| `docs/screenshots/05-security-telegram-link.png` | `/app/security` — passkey, привязка Telegram, одноразовый код привязки (no-store) |
| `docs/screenshots/06-admin-registrations.png` | `/admin/registrations` — очередь заявок (pending `waiting_user`, approve/reject, bootstrap) |
| `docs/screenshots/07-admin-nodes.png` | `/admin/nodes` — узлы, health/gate, capabilities, ёмкость (82% ≥ 80%), Mithlond `admin_only` |
| `docs/screenshots/08-admin-cascades.png` | `/admin/cascades` — активный Exit по протоколам, пул Exit, ручной switch, read-only политика Gate |
| `docs/screenshots/09-tma-entry.png` | `/tma` — entry в mock/dev без Telegram (кнопки имитации сырого initData; скрипт telegram.org в тестовом браузере заблокирован) |
| `docs/screenshots/10-tma-cabinet.png` | `/tma` (desktop) — тот же список/статусы/каскад после mock-входа по сырому initData |
| `docs/screenshots/11-tma-mobile.png` | `/tma` (390×844) — мобильный вид Mini App |

## Безопасность и заголовки

- **Access JWT** — только в памяти React (ref), передаётся `Authorization: Bearer`, не в `localStorage`/`sessionStorage`/cookie/URL. **Refresh** — только `HttpOnly; Secure; SameSite=Lax` cookie `avari_refresh` (`Path=/v1/auth`), `credentials: include`. `POST /v1/auth/refresh` и `/logout` отправляют `X-CSRF-Token`; при 401 выполняется один single-flight refresh и повтор исходного запроса; при неудачном refresh сессия очищается и показывается «Сессия истекла».
- **CSRF**: клиент берёт токен из памяти (из `SessionResponse.csrf_token`) или из не-HttpOnly cookie `avari_csrf` (если CP её выставляет) — см. вопрос по OpenAPI ниже. Mock выставляет обе cookie и проверяет `X-CSRF-Token` + разрешённый `Origin` (`https://cp.avari.dev`, localhost для dev).
- **Idempotency-Key** генерируется один раз на логическую мутацию (`crypto.randomUUID()`) и переиспользуется при повторе после refresh. Секрет запрашивается только `POST /v1/profiles/{id}/secret` без тела — не попадает в URL/логи/историю.
- **CSP** (`src/security/csp.ts`, прод): `default-src 'self'; script-src 'self' https://telegram.org; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'self'`. Единственный сторонний origin — официальный Telegram SDK; QR-библиотека и шрифты локальные. В прод-сборке CSP и `Referrer-Policy: no-referrer` инжектятся в `dist/index.html` как `<meta>`; Vite preview отдаёт их HTTP-заголовками; `public/_headers` содержит статические заголовки; dev-режим Vite добавляет `'unsafe-inline'`/`ws:` только для React Refresh/HMR (внешние источники те же).
- `Referrer-Policy: no-referrer`, `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Permissions-Policy` — в `SECURITY_HEADERS` и `_headers`.
- Рекомендуемый nginx-сниппет для `https://cp.avari.dev` (vhost CP уже терминирует TLS):

```nginx
add_header Content-Security-Policy "default-src 'self'; script-src 'self' https://telegram.org; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'self'" always;
add_header Referrer-Policy "no-referrer" always;
add_header X-Content-Type-Options "nosniff" always;
add_header X-Frame-Options "DENY" always;
add_header Permissions-Policy "camera=(), microphone=(), geolocation=(), payment=(), usb=()" always;
# SPA fallback: try_files $uri $uri/ /index.html;  (статика web/dist)
# /v1/ проксируется на CP backend 127.0.0.1:8099; ответы secret/login/refresh — Cache-Control: no-store от CP
```

## Вопросы и расхождения по OpenAPI (контракт не редактировался)

1. **CSRF-токен после перезагрузки страницы.** `refreshSession` требует `X-CSRF-Token`, а `SessionResponse.csrf_token` живёт только в памяти; отдельного endpoint выдачи CSRF нет. В `CsrfTokenHeader` указано «не HttpOnly cookie или значение из session response», но cookie для CSRF не описана. Клиент читает не-HttpOnly cookie `avari_csrf` (если CP её выставляет) либо токен из памяти; mock выставляет `avari_csrf`. *Предлагаемая правка:* зафиксировать в контракте не-HttpOnly `avari_csrf` cookie (double-submit) или добавить `GET /v1/auth/csrf`.
2. **Idempotency-Key для `POST /v1/me/telegram/link-code`, `POST /v1/auth/step-up`, `POST /v1/auth/passkey/register/*`.** Общее правило требует `Idempotency-Key` для всех POST/PATCH/PUT кроме публичных auth и `POST .../secret`, но эти эндпоинты не объявляют параметр (и часть из них не публичная). Клиент не шлёт ключ для них. *Предлагаемая правка:* явно перечислить исключения или добавить параметр.
3. **Passkey step-up.** `StepUpRequest` поддерживает `method=passkey` с `challenge_id` + `credential`, но отдельного options-эндпоинта для step-up нет; неясно, можно ли использовать публичный `/v1/auth/passkey/login/options` (и как сервер связывает assertion с действием). В UI реализован парольный step-up; mock принимает login-challenge для passkey step-up. *Предлагаемая правка:* описать переиспользование login options либо добавить `/v1/auth/step-up/passkey/options`.
4. **`CascadeSwitchResponse` без `status`.** В отличие от `OperationAcceptedResponse`, ответ switch не содержит поля `status`; клиент просто опрашивает `operation_id`. *Предлагаемая правка:* унифицировать схему или задокументировать.
5. **Bootstrap для `pending`-заявки.** `BootstrapProvisioning.status` имеет значения `awaiting_node|provisioning|ready|failed`, но `GET /v1/me/registration` обязателен и для `pending`-пользователя; не определено, что возвращать. Mock отдаёт `awaiting_node` с `null`-полями и `reason=null`; UI для `pending` bootstrap не показывает. *Предлагаемая правка:* добавить `pending` в enum или явно описать `awaiting_node` до одобрения.
6. **Админ-список заявок без bootstrap.** `GET /v1/admin/registrations` возвращает `RegistrationRequest` без `bootstrap`, поэтому в очереди нельзя отличить `awaiting_node` от `provisioning/ready` и понять, какой заявке нужен ручной retry bootstrap. UI показывает кнопку «Повторить bootstrap» для всех одобренных (сервер идемпотентно вернёт 200, если профиль уже есть). *Предлагаемая правка:* добавить `bootstrap` в элемент списка или фильтр `bootstrap_status=awaiting_node`.
7. **Терминология статусов.** В раннем тексте roadmap встречаются `rotated`/`unknown`, а OpenAPI/дизайн CP-1 фиксируют `failed` и `unavailable`; фронтенд следует OpenAPI. Также в задаче bootstrap описан как «provisioning → active», а в контракте bootstrap-статус `provisioning → ready` (статус самого профиля — `active`); UI показывает `ready` («AWG Direct профиль готов») и статус профиля `активен`.
8. **`POST /v1/auth/register` и `telegram_user_id` как контакт.** OpenAPI возвращает 409 при «Telegram ID уже привязан», хотя при регистрации это неподтверждённый контакт; mock конфликтует только с уже подтверждённой привязкой. *Предлагаемая правка:* уточнить, что дубли контакта допустимы.
9. **`GET /v1/profiles/{id}` / secret: 403 vs 404 при IDOR.** Для чужого существующего профиля OpenAPI допускает и 403, и 404; mock возвращает 403 `FORBIDDEN` (и не раскрывает существование для несуществующего — 404). UI обрабатывает оба кода.
10. **`ErrorResponse.error.details` без схемы** (`additionalProperties: true`) и коды `429/503` без перечисления возможных `ErrorCode` — mock использует `RATE_LIMITED`, `NODE_UNAVAILABLE`, `SECRET_UNAVAILABLE`, `GATE_UNREACHABLE` только в `AvailabilityReason.code` (не в enum). *Предлагаемая правка:* задокументировать коды 409/503 в описаниях (частично уже есть).

## Подключение к реальному CP

Что нужно сделать при интеграции (код менять почти не требуется):
1. Собрать `npm run build` и раздать `web/dist` на `https://cp.avari.dev` (nginx: SPA fallback, security-заголовки выше).
2. Проксировать `/v1/` (и `/healthz`, `/readyz`) на CP backend `127.0.0.1:8099` на том же origin; `VITE_API_BASE_URL` оставить пустым (same-origin).
3. Убедиться, что CP выставляет refresh cookie `avari_refresh` (`HttpOnly; Secure; SameSite=Lax; Path=/v1/auth`), CSRF cookie `avari_csrf` (не HttpOnly) или согласовать выдачу CSRF после reload (см. вопрос 1), разрешает Origin `https://cp.avari.dev` и возвращает `Cache-Control: no-store` на `/v1/auth/login|refresh|step-up`, `/v1/profiles/{id}/secret`, `/v1/admin/users/{id}/reset-code`, `/v1/me/telegram/link-code`.
4. Зарегистрировать Telegram Mini App (BotFather) на URL `https://cp.avari.dev/tma` (или подключить TMA-режим на том же пути через menu button); CSP уже разрешает `https://telegram.org`. Серверная проверка `initData` — HMAC-SHA256, свежесть ≤ 15 минут, `user.id`, `query_id`.
5. Отключить mock: в прод-сборке middleware не используется; не задавать `VITE_MOCK`.
6. Проверить CORS/Origin: same-origin предпочтителен; access JWT не в cookie.

## Тесты и сборка

`npm test` — 9 файлов, 62 теста (Vitest + RTL):
- `mock-server.test.ts` — cookie/CSRF/refresh rotation/reuse detection, 429 Retry-After, идемпотентность, `202` + polling операций, секрет только POST + `no-store` и 409/503, IDOR, RBAC, Mithlond, availability (degraded 1 Exit / нет Entry / gate unknown), onboarding approve/reject/bootstrap awaiting_node, Telegram initData/привязка, passkey, восстановление пароля, админ-узлы/каскады/аудит.
- `auth.test.tsx` — формы входа, ошибка неверных данных, passkey, 401 → refresh → retry, истёкшая сессия, logout, pending→APPROVAL_REQUIRED, forgot/reset.
- `onboarding.test.tsx` — валидация регистрации, polling `pending → approved/rejected` (причина), bootstrap `provisioning → ready`, «Ожидает доступный узел» без частичных записей, остановка polling после отказа.
- `secret-modal.test.tsx` — POST секрета, `no-store`, QR, payload, скачивание `.conf`/QR SVG, копирование, очистка при закрытии/Escape, повторный POST, 429 Retry-After, offline/503.
- `profiles.test.tsx` — список/статусы/имена узлов, degraded «1 Exit», недоступный каскад → Direct, создание с явным узлом/меткой, Idempotency-Key, Mithlond скрыт/доступен админу, ротация/отзыв, `revocation_pending` на offline-узле, 503 availability и 429 create.
- `rbac-admin.test.tsx` — скрытие админки для user, 403-экран без admin-запросов, очередь заявок (approve/reject с причиной), 401→refresh→403 step-up→диалог→retry, пользователи (код восстановления no-store/очистка, квоты, отзыв сессий), узлы (переименование без смены credential_id, capabilities), каскады (gate unknown, ручной switch 202+polling, независимость протоколов), операции/аудит.
- `tma.test.tsx` — `ready()/expand()`, сырой `initData` в login/link, отсутствие обращения к `initDataUnsafe`, отсутствие SDK в вебе, привязка по коду, скрытие админ-функций от user, админ-ссылка для admin, direct-предложение, код привязки в вебе.
- `security.test.tsx` — passkey add/delete, отвязка Telegram.
- `csp-security.test.ts` — CSP/Referrer-Policy/заголовки, только `https://telegram.org` как внешний источник, сгенерированный клиент не редактировался, фикстуры/секреты только `EXAMPLE_*`, в состоянии mock нет секретов.

Результаты прогонов (зафиксированы в отчёте воркера): `npm test` — 9 файлов / 62 теста passed; `npm run build` — успешно (`tsc --noEmit` + `vite build`), в `dist/index.html` присутствуют CSP и Referrer-Policy мета.

### Ограничения / что не входит

- Mock не проверяет реальную HMAC-подпись Telegram `initData`, не отправляет Telegram-сообщения/OTP и не выполняет реальный WebAuthn-обмен (возвращает фиктивный credential при `publicKey._mock=true`); реальные браузерные WebAuthn-вызовы реализованы в `src/lib/webauthn.ts`, но проверены только на уровне mock.
- E2E Playwright в репозиторий не добавлялся (в окружении нет установленного браузера Playwright); UI-сценарии покрыты компонентными интеграционными тестами с реальным mock-движком и cookie jar.
- В `web/` не редактируются Go-код Gate/CP, `api/*.yaml`, `ops/*` и корневые файлы; копии OpenAPI в `api/` — только reference.
