# Avari Keys — Web + Telegram Mini App

Пользовательский интерфейс Avari Server Gate: `https://keys.avari.dev` (основной публичный адрес) и `https://cp.avari.dev` (второй адрес того же приложения; на нём доступны passkey). Бренд для пользователей — **Avari Keys**; Avari Gate — отдельное приложение-клиент. Версия пакета синхронизируется с корневым `VERSION` (**3.6.1**) через `make sync-version`. Веб-онбординг, кабинет с ключами/QR/секретами, Telegram Mini App и админ-панель. Работает на мок-версии Control Plane (фикстуры, без реального CP) и готов к подключению к реальному API по контракту `api/control-plane.openapi.yaml`.

> Все значения в фикстурах, тестах и примерах — фиктивные (`EXAMPLE_ONLY_...`). Реальных секретов, токенов, ключей и адресов узлов в репозитории нет. Секреты профилей в браузере не сохраняются: только память вкладки и очистка при закрытии карточки.

## Стек и структура

- **TypeScript + React 19 + Vite** (без UI-фреймворков, внешних CDN, шрифтов, аналитики).
- **Сгенерированный типизированный клиент**: `openapi-typescript` из `../api/control-plane.openapi.yaml` → `src/generated/control-plane.d.ts` (не редактируется вручную; обновляется `npm run generate:api`). Клиент перегенерирован из контракта wave 2: `gate_exit_id` в `Node`/`NodeUpdateRequest`, опциональный `bootstrap` в `RegistrationRequest` (админ-список заявок), `not_started` в `BootstrapProvisioning.status`, `TELEGRAM_NOT_LINKED` в `ErrorCode`, cookie `avari_csrf` и уточнения CSRF/идемпотентности. Тонкая обёртка `fetch` — `src/api/http.ts`, типизированные вызовы — `src/api/endpoints.ts`.
- **QR**: self-hosted библиотека `qrcode` (SVG в `data:` URL, без внешних QR-сервисов и без canvas). Для плотного AmneziaWG `.conf` (~650–750 байт) используется уровень коррекции L, тихий отступ 4 модуля, SVG 1024×1024 и показ до 360 px — иначе QR версии 17+ на экране слишком мелкий для камеры. Имя файла AWG для импорта в Android/AmneziaWG нормализуется до `[A-Za-z0-9_=+.-]{1,15}` (техническое имя `mi-awg-c-pc02` не меняется); под кнопкой показывается ожидаемое имя и подсказка переименовать файл, если браузер добавил `(1)`.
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
    components/              # UI, ds/*, portal/*, lk/*, tma/*, landing/*, admin/infra/*, admin/monitoring/*
    pages/                   # Start, Login, Forgot, Reset, Cabinet, Profile, Security, Tma, Agents, admin/*
    hooks/                   # useOperationPolling, useAdminAction, usePageActive, ...
    ds/                      # единственный рантайм-источник дизайн-системы (токены, шрифты, иконки, компоненты)
  tests/                     # Vitest + RTL: mock-сервер, протоколы, UI, безопасность, границы mock, дизайн-система и структура админки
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
- Прод-сборка (`npm run build`) не содержит mock-рантайма: `dist/` ожидает реальный CP на том же origin (`https://keys.avari.dev` или `https://cp.avari.dev`). `node scripts/generate-static-pages.mjs` после Vite собирает `dist/mcp-guide.html` с отдельными title/OG и проверяет наличие иконок, manifest и OG-картинок. `vite preview` удобен для локальной демонстрации, т.к. плагин поднимает mock на том же origin. Релизная сборка `make release-build` (локально, без публикации) упаковывает `web/dist` в `dist/avari-web-linux-amd64.tar.gz` и добавляет SHA-256 в `latest-avari-server-gate.json`.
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

Исторические скриншоты не входят в отслеживаемый каталог `docs/`; актуальные экраны можно проверить локально через `npm run dev` с mock CP (`/start`, `/login`, `/app`, `/app/security`, `/admin/*`, `/tma`). UI-сценарии закреплены компонентными интеграционными тестами в `web/tests/`.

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

Контракт `api/control-plane.openapi.yaml` обновлён по решениям [`docs/archive/cp-wave1-decisions.md`](../docs/archive/cp-wave1-decisions.md); клиент перегенерирован через `make generate-contracts` (или `npm run generate:api`), сгенерированный файл вручную не правился. Закрыто в контракте/клиенте:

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

`npm ci && npm run typecheck && npm test && npm run build` — обязательная локальная проверка Web (входит в `make check` и CI). Набор Vitest + RTL покрывает:
- `mock-server.test.ts` — cookie/CSRF/refresh rotation/reuse detection, 429 Retry-After, идемпотентность, `202` + polling операций, секрет только POST + `no-store` и 409/503, IDOR, RBAC, Mithlond, availability (degraded 1 Exit / нет Entry / gate unknown), onboarding approve/reject/bootstrap awaiting_node/not_started/failed, bootstrap в админ-списке, Telegram initData/привязка, passkey, восстановление пароля, админ-узлы/каскады/аудит.
- `mock-boundary.test.ts`, `mock-direct-only.test.ts` — mock-модули только в `web/mock`, production-граф от `src/main.tsx` не достигает mock, Vite-плагин подключается только вне build; mock фильтрует direct-only через `supportsRoute` и берёт форматы из каталога.
- `design-system.test.ts`, `brand-assets.test.ts`, `public-urls.test.ts` — единственный рантайм-источник `web/src/ds`, ссылки архива `docs/design` на `web/src/ds`, отсутствие дублей шрифтов/токенов и корректность публичных URL.
- `protocols.test.ts`, `protocol-metadata.test.ts`, `direct-only.test.tsx`, `csp-security.test.ts` — инварианты сгенерированного `src/generated/protocols.ts`, метаданные форматов/маршрутов, отсутствие cascade для direct-only, CSP/заголовки, сгенерированный клиент и фикстуры только `EXAMPLE_*`.
- `auth.test.tsx`, `onboarding.test.tsx`, `vpn-uri.test.ts`, `secret-modal.test.tsx`, `profiles.test.tsx`, `rbac-admin.test.tsx`, `tma.test.tsx`, `security.test.tsx` — основные пользовательские и админские сценарии, включая `vpn://` из AWG `.conf`, no-store секреты, Direct при недоступном каскаде, step-up и Telegram initData.
- `admin-pages-structure.test.ts`, `admin-mcp.test.tsx`, `admin-pult.test.tsx`, `agents.test.tsx`, `billing.test.tsx`, `diagnostics.test.tsx`, `cascade-mode.test.tsx`, `split-status.test.tsx`, `notifications-search.test.tsx`, `usage-traffic.test.tsx`, `availability-chart.test.tsx`, `sheet-scroll.test.tsx`, `use-operation.test.tsx`, `snowfall.test.tsx`, `landing.test.tsx`, `server-art.test.tsx`, `flags.test.tsx`, `awg-reimport.test.tsx`, `mcp-guide.test.tsx`, `create-key.test.tsx` — секции крупных страниц, новые экраны, виртуальные часы AWG-сценария и регрессии поведения.

`npm run build` выполняет `tsc --noEmit`, `vite build` и `node scripts/generate-static-pages.mjs`; в `dist/index.html` и `dist/mcp-guide.html` присутствуют CSP, title/description/OG и Referrer-Policy мета. Актуальное число тестов печатает `npm test` и `make check`.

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

### Ограничения UI и история заглушек

Исторический аудит заглушек `444444`/`Lorem ipsum` сохранён в [`docs/archive/plans/ui-placeholders-audit.md`](../docs/archive/plans/ui-placeholders-audit.md). Биллинг, уведомления о доступности, диагностика, MCP-раздел и часть счётчиков уже подключены к API CP; если API не отдаёт поле, UI использует нейтральное состояние и не показывает выдуманные значения. Оставшиеся ограничения (глобальный поиск по кластеру, часть телеметрии TMA, серверные счётчики сайдбара, резервные Exit в пользовательском каскаде) не являются контрактом API и при добавлении полей должны опираться на `api/control-plane.openapi.yaml`.

Разделение «названия ключа» и технического имени профиля реализовано: `label` — отображаемое имя (до 64
символов), `technical_name` — короткое имя `{node}-{proto}-{route}-{dev}{nn}` (до 15 ASCII-символов),
генерируется и хранится в CP, используется для имени файла и импорта в клиентах.
