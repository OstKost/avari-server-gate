# Avari Keys — Web + Telegram Mini App

Пользовательский интерфейс Avari Server Gate: `https://keys.avari.dev` (основной публичный адрес) и `https://cp.avari.dev` (второй адрес того же приложения; на нём доступны passkey). Бренд для пользователей — **Avari Keys**; Avari Gate — отдельное приложение-клиент. Веб-онбординг, кабинет с ключами/QR/секретами, Telegram Mini App и админ-панель. Работает на мок-версии Control Plane (фикстуры, без реального CP) и готов к подключению к реальному API по контракту `api/control-plane.openapi.yaml`.

> Все значения в фикстурах, тестах и примерах — фиктивные (`EXAMPLE_ONLY_...`). Реальных секретов, токенов, ключей и адресов узлов в репозитории нет. Секреты профилей в браузере не сохраняются: только память вкладки и очистка при закрытии карточки.

## Стек и структура

- **TypeScript + React 19 + Vite** (без UI-фреймворков, внешних CDN, шрифтов, аналитики).
- **Сгенерированный типизированный клиент**: `openapi-typescript` из `../api/control-plane.openapi.yaml` → `src/generated/control-plane.d.ts` (не редактируется вручную; обновляется `npm run generate:api`). Клиент перегенерирован из контракта wave 2: `gate_exit_id` в `Node`/`NodeUpdateRequest`, опциональный `bootstrap` в `RegistrationRequest` (админ-список заявок), `not_started` в `BootstrapProvisioning.status`, `TELEGRAM_NOT_LINKED` в `ErrorCode`, cookie `avari_csrf` и уточнения CSRF/идемпотентности. Тонкая обёртка `fetch` — `src/api/http.ts`, типизированные вызовы — `src/api/endpoints.ts`.
- **QR**: self-hosted библиотека `qrcode` (SVG в `data:` URL, без внешних QR-сервисов и без canvas).
- **Mock CP**: собственный stateful-движок по OpenAPI (`mock/engine.ts`, фикстуры `mock/fixtures.ts`). В `vite` (dev) и `vite preview` поднимается middleware-плагином на том же origin (`mock/vitePlugin.ts`), поэтому реальные браузерные `HttpOnly; Secure; SameSite=Lax` cookies работают без CORS. Для тестов — fetch-адаптер с cookie jar (`mock/mockFetch.ts`). Дополнительно есть standalone Node-сервер `npm run mock` (`mock/node-server.ts`, `127.0.0.1:8787`). `src/` не содержит mock-модулей, а Vite-конфиг подключает плагин только вне production build; отсутствие mock в графе прод-сборки проверяется тестом.
- **Тесты**: Vitest + React Testing Library + jsdom (`tests/`).
- **Telegram**: официальный `https://telegram.org/js/telegram-web-app.js` подключается динамически **только** в TMA-режиме (`/tma`), если `window.Telegram.WebApp` ещё нет. В обычном вебе скрипт не грузится. Читается только сырой `Telegram.WebApp.initData`; `initDataUnsafe` не используется (проверяется тестом с getter, который бросает исключение). Вызываются `ready()`/`expand()`.

```
web/
  index.html                 # без внешних скриптов/шрифтов; CSP-мета инжектится при сборке
  public/_headers            # статические security-заголовки (CSP, Referrer-Policy, ...)
  mock/                      # engine, fixtures, mockFetch, Vite-плагин middleware и standalone Node mock-сервер (вне src/)
  src/
    api/                     # HttpClient (Bearer, refresh single-flight, 401 retry, CSRF, Idempotency-Key, 429 Retry-After), Api, типы
    auth/AuthContext.tsx     # сессия в памяти: access JWT + csrf; refresh только через HttpOnly cookie
    generated/control-plane.d.ts  # сгенерировано openapi-typescript (не редактировать)
    lib/                     # router, QR, download, telegram SDK, WebAuthn, cookies, форматирование
    security/csp.ts          # CSP и security-заголовки (используются Vite-конфигом и тестами)
    components/              # UI, ProfileWorkspace, ProfileDetailPanel, SecretModal, OnboardingStatus, AppLayout, AdminLayout, StepUpDialog
    pages/                   # Start, Login, Forgot, Reset, Cabinet, Profile, Security, Tma, admin/*
    hooks/                   # useOperationPolling, useAdminAction
  tests/                     # Vitest + RTL: mock-сервер, протоколы, UI, безопасность, границы mock и дизайн-системы
```

## Запуск

Требуется Node.js 20.19+/22+ (проверено на Node 26) и npm.

```bash
cd web
npm install
npm run generate:api   # опционально: перегенерировать клиент из ../api/control-plane.openapi.yaml
npm run dev            # http://localhost:5173 — Vite + mock CP на том же origin
npm run mock           # опционально: standalone mock CP на http://127.0.0.1:8787
npm test               # Vitest + RTL (полный набор тестов Web)
npm run build          # tsc --noEmit + vite build + статические index.html/mcp-guide.html → dist/
npm run preview        # http://localhost:4173 — статика dist/ + тот же mock CP middleware
```

- `typescript` закреплён на `5.9.x`: `openapi-typescript@7` использует TypeScript Compiler API 5.x.
- Прод-сборка (`npm run build`) не содержит mock-рантайма: `dist/` ожидает реальный CP на том же origin (`https://keys.avari.dev` или `https://cp.avari.dev`). `node scripts/generate-static-pages.mjs` после Vite собирает `dist/mcp-guide.html` с отдельными title/OG и проверяет наличие иконок, manifest и OG-картинок. `vite preview` удобен для локальной демонстрации, т.к. плагин поднимает mock на том же origin.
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

Узлы: `Mirkwood` (RU, direct + cascade entry/split), `Bree` (DE, direct + exit), `Narsil` (NL, direct), `Angmar` (FI, direct; mieru 410/500 = 82% ёмкости), `Isengard` (DE, direct + exit, по умолчанию **unhealthy** → каскад degraded «1 Exit»), `Mithlond` (NL, `admin_only`, только админ; не fallback).

Статусы профилей demo: `active` (Bree/AWG/Direct, Mirkwood/Mieru/Cascade, Narsil/Hy2/Direct), `unavailable` (Isengard/Hy2 — узел недоступен), `revoked`. `provisioning`/`rotation_pending`/`revocation_pending` появляются при создании/ротации/отзыве (в т.ч. отзыв на offline-узле остаётся `revocation_pending` до возврата узла). Отозванные/недоступные профили остаются в списке.

### Сценарии mock CP

В dev/preview доступен управляющий endpoint (не часть OpenAPI, только mock) и объект `window.__AVARI_MOCK_CP__`:

```bash
curl -s -X POST http://localhost:5173/__mock__/scenario \
  -H 'Content-Type: application/json' \
  -d '{"action":"node_unavailable","node":"mirkwood"}'
# другие действия:
# {"action":"node_healthy","node":"mirkwood"}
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
- `/` — главная-лендинг Avari.Gate: hero с формой входа/регистрации сразу в первом экране (логин/пароль, passkey, Telegram; вкладка регистрации по заявке), ниже — лендинг в стиле Avari (Keys / Light / Tide): интерактивное демо подключения по протоколам, возможности, схема каскада Entry → Exit, три поверхности (ЛК / TMA / админка), шаги, безопасность, слайдер сравнения с обычным VPN, FAQ и финальный CTA. Авторизованный пользователь с `/` автоматически попадает в `/app` (или `/start`, если заявка ещё не одобрена); `src/pages/LandingPage.tsx`, `src/components/landing/*`, `src/landing.css`.
- `/start` — регистрация без Telegram (логин/пароль 6–256 символов, минимум одна буква и одна цифра, note, telegram-контакт) → авто-вход → экран статуса заявки с polling `GET /v1/me/registration` (500 мс): `pending` (ожидание; `bootstrap.status=not_started`) → `approved` + bootstrap AWG Direct (`awaiting_node` / `provisioning` / `ready` / `failed`, «Ожидает доступный узел»). При `ready` сразу запрашивается секрет владельца `POST /v1/profiles/{id}/secret` (`Cache-Control: no-store`, только память) и прямо в статусе показываются QR, кнопка «Скачать .conf» с иконкой файла, ссылка `vpn://` для Amnezia с копированием; затем кнопка «Открыть кабинет». При `rejected` — причина и `bootstrap.status=failed` (polling останавливается). Ошибки 401/refresh/429/сети обрабатываются.
- `/login` — вход логин/пароль, вход по passkey (WebAuthn options → verify; в mock — фиктивный credential), баннер «Сессия истекла» после неудачного refresh, ссылки на регистрацию/восстановление/TMA.
- `/forgot` — запрос восстановления: канал `telegram_bot` (OTP) или `admin` (одноразовый код администратора), всегда 202 без раскрытия аккаунта.
- `/reset` — сброс пароля по одноразовому коду; предупреждение об отзыве сессий.

Кабинет (после входа и одобрения):
- `/app` — список профилей (узел, страна, протокол, маршрут, статус, credential_id, дата), статусы `active/provisioning/unavailable/revoked/rotation_pending/revocation_pending/failed`, для недоступного узла — «не работает / сервер недоступен» (ключ не отзывается автоматически); сводка общего каскада (общий маршрут `Mirkwood → Bree` или per-protocol при расхождении; предупреждение degraded «1 Exit — резервный Exit недоступен»; `gate_state=unknown` → «состояние неизвестно»); создание профиля по `GET /v1/availability` (протокол, маршрут Direct/Cascade, узел из доступных или автоматически, метка); при недоступном каскаде — предложение «Создать Direct»; Mithlond скрыт для `role=user` (и запрещён на API); ротация/отзыв через подтверждение → `202` + polling `GET /v1/operations/{id}`; 409 `REVISION_CONFLICT`, 429 `Retry-After`, 503/`NODE_UNAVAILABLE`/`CASCADE_UNAVAILABLE`/`NO_ELIGIBLE_NODE`/`APPROVAL_REQUIRED` показываются понятными баннерами.
- `/app/profiles/:id` — защищённая страница профиля (без секрета в URL): метаданные, статус, активный Exit каскада; кнопка «Показать QR и скачать» → `POST /v1/profiles/{id}/secret` (без тела/query, только владелец) → модалка с self-hosted QR, payload, копированием, скачиванием `.conf`/`.json`/`.uri`/`.yaml` и QR SVG; badge `no-store`; при закрытии (кнопка/Escape/крестик) секрет и QR очищаются из DOM/памяти, повторное открытие снова делает POST.
- `/app/security` — passkey (список, добавление через WebAuthn options/verify, удаление), привязка Telegram (привязанный ID, отвязка `DELETE /v1/me/telegram` с `Idempotency-Key`), одноразовый код привязки `POST /v1/me/telegram/link-code` (показывается один раз, `no-store`, скрывается/очищается), памятка о хранении секретов.

TMA:
- `/tma` — загружает официальный Telegram SDK (если `window.Telegram.WebApp` отсутствует), вызывает `ready()/expand()`, берёт сырой `initData` → `POST /v1/auth/telegram/initdata`. `409 TELEGRAM_NOT_LINKED` → форма привязки по одноразовому коду из веб-кабинета → `POST /v1/auth/telegram/link` (initData + код; успех сразу возвращает сессию `session` и cookies, повторный вход тем же initData не выполняется). Далее — тот же `ProfileWorkspace` (список/QR/статусы/Direct при недоступном каскаде). Для `role=admin` показывается ссылка на админ-панель; для `role=user` админ-функции скрыты и `/admin/*` закрыт. В mock/dev при отсутствии Telegram доступны кнопки имитации сырого `initData` (demo/admin/demo2).

Админ-панель (только `role=admin`; для `user` — экран 403, навигация скрыта, запросы к `/v1/admin/*` не отправляются):
- `/admin/registrations` — очередь заявок: для каждой заявки показывается `bootstrap.status` (`not_started` — не запускался, `awaiting_node` — ожидает узел, `provisioning` — создаётся, `ready` — готов, `failed` — ошибка) с узлом/причиной/operation; одобрить (confirm, опциональный комментарий) / отклонить (обязательная причина). Кнопка «Повторить bootstrap» показывается только одобренной заявке с `awaiting_node`/`failed`; при отсутствии поля `bootstrap` (старый CP) сохраняется прежний fallback — кнопка для всех одобренных. При `403 STEP_UP_REQUIRED` открывается диалог подтверждения: кнопка/код в Telegram-боте, пароль или passkey; подтверждение действует 10 минут, после успеха действие повторяется автоматически.
- `/admin/users` — список, роли/статусы/квоты (PATCH с `confirm` + `expected_revision`), выдача одноразового кода восстановления (показ один раз, `no-store`, очистка при закрытии), отзыв сессий.
- `/admin/nodes` — узлы, health/gate, capabilities по протоколам, ёмкость с предупреждением ≥ 80%, переименование (не меняет `credential_id`), PATCH узла, PUT capabilities.
- `/admin/cascades` — состояние по протоколам, пул Exit, активный Exit, read-only политика failover Gate, ручной switch (confirm + step-up + `expected_revision` → `202` + polling операции); при `gate_state=unknown` — предупреждение «состояние неизвестно» и switch недоступен.
- `/admin/operations`, `/admin/audit` — операции outbox и журнал аудита без секретов.

## Скриншоты основных экранов

Сняты Playwright (системный Chrome, headless) против `npm run dev` с mock CP; файлы в `docs/screenshots/`:

| Файл | Экран |
|---|---|
| `docs/screenshots/01-start.png` | `/start` — регистрация без Telegram (логин/пароль, note, telegram-контакт) |
| `docs/screenshots/02-cabinet-profiles.png` | `/app` — кабинет: сводка каскада (degraded «1 Exit», общий маршрут `Mirkwood → Bree`), создание профиля по availability, 5 профилей demo со статусами `active`/`unavailable`/`revoked` |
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
- **CSRF**: клиент берёт токен из памяти (из `SessionResponse.csrf_token`) или из не-HttpOnly cookie `avari_csrf` (если CP её выставляет) — см. вопрос по OpenAPI ниже. Mock выставляет обе cookie и проверяет `X-CSRF-Token` + разрешённый `Origin` (`https://keys.avari.dev`, `https://cp.avari.dev`, localhost для dev). Cookie остаются host-only: сессии на keys и cp независимые.
- **Passkey**: WebAuthn RP ID привязан к `cp.avari.dev`; на `keys.avari.dev` кнопки входа/добавления passkey скрыты с подсказкой. Вход по паролю и через Telegram работает на обоих адресах. Ссылки MCP и подписи хоста строятся от текущего origin (`src/lib/publicUrls.ts`).
- **Idempotency-Key** генерируется один раз на логическую мутацию (`crypto.randomUUID()`) и переиспользуется при повторе после refresh. Секрет запрашивается только `POST /v1/profiles/{id}/secret` без тела — не попадает в URL/логи/историю.
- **CSP** (`src/security/csp.ts`, прод): `default-src 'self'; script-src 'self' https://telegram.org; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'self'`. Единственный сторонний origin — официальный Telegram SDK; QR-библиотека и шрифты локальные. В прод-сборке CSP и `Referrer-Policy: no-referrer` инжектятся в `dist/index.html` как `<meta>`; Vite preview отдаёт их HTTP-заголовками; `public/_headers` содержит статические заголовки; dev-режим Vite добавляет `'unsafe-inline'`/`ws:` только для React Refresh/HMR (внешние источники те же).
- `Referrer-Policy: no-referrer`, `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Permissions-Policy` — в `SECURITY_HEADERS` и `_headers`.
- Готовый шаблон vhost для `https://keys.avari.dev` (та же статика `/var/www/avari-cp-web`, API и MCP): `control-plane/ops/nginx/keys.avari.dev.conf`. Для превью `/mcp-guide` nginx должен отдавать `/mcp-guide.html` по точному location (см. шаблон); SPA fallback остаётся для остальных экранов.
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

## Вопросы и ограничения после обновления контракта (wave 2)

Контракт `api/control-plane.openapi.yaml` обновлён по решениям `docs/cp-wave1-decisions.md`; клиент перегенерирован `npm run generate:api`, сгенерированный файл вручную не правился. Закрыто в контракте/клиенте:

1. **CSRF cookie `avari_csrf`.** Контракт фиксирует non-HttpOnly cookie `avari_csrf` (`Secure; SameSite=Lax; Path=/`, double-submit), её установку на login/passkey login verify/telegram initdata/refresh и очистку на logout/reuse-detection/invalid refresh. Клиент по-прежнему читает токен из памяти или cookie; mock выставляет обе cookie.
2. **`Idempotency-Key`.** Контракт перечисляет обязательные мутации и исключения (`POST /v1/auth/step-up`, passkey options/verify, `POST /v1/me/telegram/link-code`, `POST /v1/profiles/{id}/secret`, опционально `DELETE /v1/me/telegram`); `POST /v1/admin/users/{id}/reset-code` валидирует ключ, но не кэширует/не реплеит тело с одноразовым кодом. Клиент шлёт ключ только туда, где он обязателен/осмыслен.
3. **Passkey step-up.** Отдельный endpoint не нужен: используется challenge из `POST /v1/auth/passkey/login/options`; UI step-up использует Telegram-кнопку/код, пароль и passkey (fallback), mock поддерживает все методы и `STEP_UP_REQUIRED` для ротации и отзыва пользовательских ключей.
4. **Bootstrap в админ-списке и статус `pending`.** `RegistrationRequest` содержит опциональный `bootstrap`; `BootstrapProvisioning.status` включает `not_started` для pending, `awaiting_node` для approved без узла/профиля, `failed` для rejected. Mock отдаёт поле в `/v1/admin/registrations` и зеркалит нормализацию CP; UI использует его для статуса и retry, с fallback на прежнее поведение без поля.
5. **`telegram_user_id` и `TELEGRAM_NOT_LINKED`.** Контакт из регистрации не подтверждает личность и не даёт TMA-входа до link-code; `DELETE /v1/me/telegram` без привязки → `409 TELEGRAM_NOT_LINKED` (код добавлен в `ErrorCode`).
6. **Прочие уточнения.** `CascadeSwitchResponse` остаётся `{operation_id, protocol, accepted_at}` без `status` (клиент опрашивает `GET /v1/operations/{id}`); `ErrorResponse.error.details` — JSON-объект или `null`; IDOR разделён на `403 FORBIDDEN` для чужого существующего и `404` для несуществующего; узел/профиль — `healthy|unhealthy|unknown` и `unavailable` соответственно; `gate_exit_id` добавлен в контракт и клиент.

Актуальные ограничения/замечания:

- **`gate_exit_id` в админке узлов.** Поле есть в сгенерированном клиенте и контракте (`GET/PATCH /v1/admin/nodes`), но текущая форма `/admin/nodes` его пока не редактирует (UI узлов в этой волне не расширялся).
- **Passkey/WebAuthn и Telegram initData в mock.** Проверка реальной HMAC-подписи и реальный WebAuthn-обмен не эмулируются; см. «Ограничения / что не входит».
- **`RateLimit` 429 и 503** обрабатываются UI по `ErrorCode`/`Retry-After`, но `ErrorResponse.error.details` остаётся свободным JSON без типизированной схемы.
- **Терминология статусов:** фронтенд следует OpenAPI (`failed`/`unavailable`; bootstrap `provisioning → ready`, статус профиля `active`).

## Подключение к реальному CP

Что нужно сделать при интеграции (код менять почти не требуется):
1. Собрать `npm run build` и раздать `web/dist` на `https://keys.avari.dev` и `https://cp.avari.dev` (nginx: SPA fallback, `/mcp-guide` → `/mcp-guide.html`, статические файлы без SPA-fallback, security-заголовки выше).
2. Проксировать `/v1/` (и `/healthz`, `/readyz`), `/mcp` на CP/MCP backend на обоих адресах; `VITE_API_BASE_URL` оставить пустым (same-origin).
3. Убедиться, что CP выставляет refresh cookie `avari_refresh` (`HttpOnly; Secure; SameSite=Lax; Path=/v1/auth`) и non-HttpOnly `avari_csrf` (`Secure; SameSite=Lax; Path=/`, double-submit), разрешает Origins `https://keys.avari.dev` и `https://cp.avari.dev` и возвращает `Cache-Control: no-store` на `/v1/auth/login|refresh|step-up`, `/v1/profiles/{id}/secret`, `/v1/admin/users/{id}/reset-code`, `/v1/me/telegram/link-code`. Cookie не ставятся с `Domain=.avari.dev`.
4. Зарегистрировать Telegram Mini App (BotFather) на URL выбранного хоста (например, `https://keys.avari.dev/tma`); CSP уже разрешает `https://telegram.org`. Серверная проверка `initData` — HMAC-SHA256, свежесть ≤ 15 минут, `user.id`, `query_id`.
5. Отключить mock: в прод-сборке middleware не используется; не задавать `VITE_MOCK`.
6. Проверить CORS/Origin: same-origin предпочтителен; access JWT не в cookie.

## Тесты и сборка

`npm test` — Vitest + RTL (включая `mock-boundary.test.ts`, `mock-direct-only.test.ts` и `design-system.test.ts`):
- `mock-server.test.ts` — cookie/CSRF/refresh rotation/reuse detection, 429 Retry-After, идемпотентность, `202` + polling операций, секрет только POST + `no-store` и 409/503, IDOR, RBAC, Mithlond, availability (degraded 1 Exit / нет Entry / gate unknown), onboarding approve/reject/bootstrap awaiting_node/not_started/failed, bootstrap в админ-списке, Telegram initData/привязка, passkey, восстановление пароля, админ-узлы/каскады/аудит.
- `auth.test.tsx` — формы входа, ошибка неверных данных, passkey, 401 → refresh → retry, истёкшая сессия, logout, pending→APPROVAL_REQUIRED, forgot/reset.
- `onboarding.test.tsx` — валидация регистрации, polling `pending → approved/rejected` (причина), bootstrap `provisioning → ready`, «Ожидает доступный узел» без частичных записей, остановка polling после отказа, inline QR/`.conf`/`vpn://` при готовности.
- `vpn-uri.test.ts` — сборка `vpn://` из AWG `.conf` (zlib + base64url, length prefix, поля last_config, IPv6-сток, обязательные параметры).
- `secret-modal.test.tsx` — POST секрета, `no-store`, QR, payload, скачивание `.conf`/QR SVG, копирование, очистка при закрытии/Escape, повторный POST, 429 Retry-After, offline/503.
- `profiles.test.tsx` — список/статусы/имена узлов, degraded «1 Exit», недоступный каскад → Direct, создание с явным узлом/меткой, Idempotency-Key, Mithlond скрыт/доступен админу, ротация/отзыв, `revocation_pending` на offline-узле, 503 availability и 429 create.
- `rbac-admin.test.tsx` — скрытие админки для user, 403-экран без admin-запросов, очередь заявок (approve/reject с причиной, статусы bootstrap not_started/failed/awaiting_node, retry только для awaiting_node/failed, fallback без поля bootstrap), 401→refresh→403 step-up→диалог→retry, пользователи (код восстановления no-store/очистка, квоты, отзыв сессий), узлы (переименование без смены credential_id, capabilities), каскады (gate unknown, ручной switch 202+polling, независимость протоколов), операции/аудит.
- `tma.test.tsx` — `ready()/expand()`, сырой `initData` в login/link, отсутствие обращения к `initDataUnsafe`, отсутствие SDK в вебе, привязка по коду, скрытие админ-функций от user, админ-ссылка для admin, direct-предложение, код привязки в вебе.
- `security.test.tsx` — passkey add/delete, отвязка Telegram.
- `csp-security.test.ts` — CSP/Referrer-Policy/заголовки, только `https://telegram.org` как внешний источник, сгенерированный клиент не редактировался, фикстуры/секреты только `EXAMPLE_*`, в состоянии mock нет секретов.

Результаты прогонов (зафиксированы в отчёте воркера): `npm test` — 20 файлов / 101 тест passed; `npm run build` — успешно (`tsc --noEmit` + `vite build` + `generate-static-pages`), в `dist/index.html` и `dist/mcp-guide.html` присутствуют CSP, title/description/OG и Referrer-Policy мета.

### Ограничения / что не входит

- Mock не проверяет реальную HMAC-подпись Telegram `initData`, не отправляет Telegram-сообщения/OTP и не выполняет реальный WebAuthn-обмен (возвращает фиктивный credential при `publicKey._mock=true`); реальные браузерные WebAuthn-вызовы реализованы в `src/lib/webauthn.ts`, но проверены только на уровне mock.
- E2E Playwright в репозиторий не добавлялся (в окружении нет установленного браузера Playwright); UI-сценарии покрыты компонентными интеграционными тестами с реальным mock-движком и cookie jar.
- В `web/` не редактируются Go-код Gate/CP, `api/*.yaml`, `ops/*` и корневые файлы; копии OpenAPI в `api/` — только reference.

## Редизайн под Avari Design System (Keys edition)

Главная страница `/` теперь лендинг: hero с живым canvas-полем сигнала и карточкой входа/регистрации сразу на первом экране, ниже — секции «Путь ключа» (демо-панель с переключением AmneziaWG / Hysteria2 / Mieru), возможности, интерактивная схема каскада Entry → Exit, три поверхности (ЛК / TMA / админ-панель), шаги получения доступа, безопасность, слайдер сравнения с обычным VPN, FAQ и CTA. Всё на токенах дизайн-системы, без внешних источников; логика входа/регистрации повторяет `/login` и `/start` (токены только в памяти, пароли не сохраняются).

Единственный рантайм-источник дизайн-системы — `web/src/ds` (CSS, токены, шрифты, ассеты, React-компоненты; self-hosted, без CDN — CSP не ослаблен). Исторические HTML-прототипы перенесены в [`../docs/design/`](../docs/design/README.md) и помечены как архив; общие CSS/токены, шрифты и ассеты там подключены ссылками на `web/src/ds`, а расхождения токенов ловит `tests/design-system.test.ts`. Иконки извлечены из `docs/design/js/ui.js` в React-спрайт `IconSprite`/`Icon`. Добавлены общие React-компоненты дизайн-системы: `Sheet` (шиты с фокус-трапом,
Escape, блокировкой фона), `Badge`, `Chip`, `Meter`, `NoticeBox`, `ThemeSwitch` (темы Keys / Light / Tide),
`showToast`, `CountryFlag`, а также обёртки в `src/components/ui.tsx` для совместимости со старыми экранами.

Новые экраны и маршруты:

- **Личный кабинет** `/app` (`src/pages/CabinetPage.tsx` + `src/components/lk/*`): вкладки «Ключи» (hero-слайдер
  активных подключений, фильтры, карточки ключей, сводка, безопасность, платёж), «Архитектура» (метрики, общий
  каскад, серверы, легенда), «Оплата»; шиты создания ключа (авто-имя профиля, подсказки, предупреждение о дубле),
  конфигурации (QR, payload, скачивание, копирование), деталей ключа (ротация/отзыв через подтверждение), профиля
  и безопасности, оплаты. `/app/profiles/:id` открывает шит деталей ключа, `/app/security` — страницу безопасности
  в новой вёрстке.
- **Админ-панель** `/admin/monitoring` (новый экран мониторинга), `/admin/registrations` (заявки), `/admin/users`,
  `/admin/cascades` и `/admin/nodes` (общий экран «Узлы и каскады»), `/admin/operations`, `/admin/audit` — в новом
  каркасе `AdminLayout` (сайдбар, топбар, шиты редактирования, step-up). Крупные страницы мониторинга и инфраструктуры
  разделены на секции `components/admin/monitoring/*` и `components/admin/infra/*` без изменения UI и поведения.
- **TMA** `/tma` (`src/pages/TmaPage.tsx` + `src/components/tma/*`): Telegram-вход через сырой `initData`,
  экраны «Ключи» / «Мониторинг» / «Оплата» / «Профиль», bottom sheets создания, ключа, сервера, оплаты, профиля.
- **Auth/onboarding** (`/start`, `/login`, `/forgot`, `/reset`, `/app/security`) переведены на токены и компоненты
  дизайн-системы; логика и тексты сохранены.

### Блоки-заглушки (lorem ipsum / 444444)

API Control Plane пока не покрывает следующие блоки — они свёрстаны по макету и заполнены заглушками
`Lorem ipsum` и `444444`, чтобы UI не выглядел пустым:

- биллинг/оплата в ЛК и TMA: сумма к оплате, разбиение взноса, история платежей, реквизиты, напоминания,
  лимиты трафика, отправка платежа (только toast «API оплаты не реализован»);
- трафик за месяц и статистика использования (в карточках/hero/сводке — `444444 ГБ`);
- детальные probe-проверки узлов и ручной recheck в админ-мониторинге (таблица проверок и трекер операций);
- глобальный поиск по кластеру, лента уведомлений, счётчики заявок/операций в сайдбаре админки;
- ёмкость узлов в пользовательской «Архитектуре» и TMA (в админке ёмкость реальная из `capabilities`);
- Passkey/MCP-счётчики в сводке ЛК и профиле TMA, MCP-раздел, «Отображаемое имя» (PATCH профиля),
  «Восстановить стартовый URL», сервер TMA в шапке (нет поля в API);
- телеметрия для выбора «самого быстрого» ключа в TMA (health/latency/speed) и резервные Exit в общем каскаде ЛК.

### Что нужно доработать в API/функционале

1. Биллинг: баланс, тариф, история платежей, реквизиты, создание платежа и напоминания.
2. Статистика трафика по профилям/пользователю и метрики телеметрии для активного подключения TMA.
3. Узлы: история probe-проверок, ручной recheck операцией, ёмкость в пользовательском `/v1/availability`.
4. Профиль: изменение отображаемого имени, MCP-токены, счётчики passkey в `/v1/me`.
5. Админка: глобальный поиск, лента уведомлений, серверные счётчики для бейджей сайдбара.
6. TMA: сервер/bootstrap-информация для шапки и восстановление стартового URL.
7. Разделение «названия ключа» и технического имени профиля реализовано: `label` — отображаемое имя (до 64
   символов), `technical_name` — короткое имя `{node}-{proto}-{route}-{dev}{nn}` (до 15 ASCII-символов),
   генерируется и хранится в CP, используется для имени файла и импорта в клиентах.
