# Avari Keys — шортлист готовых шаблонов и дизайнов

Дата проверки: 25.12.2026. Цены, звёзды GitHub и состав шаблонов проверены по сайтам/репозиториям на момент подготовки.

## Что учитывалось

- **Стек:** React 19 + Vite + TypeScript; сейчас собственный CSS без UI-библиотеки. Строгий CSP: только self-hosted, из внешнего разрешён лишь `telegram.org`. Нужны light/dark.
- **Продукт:** Avari Keys / Control Plane — VPN-профили (AmneziaWG, Mieru, Hysteria 2, VLESS+Reality), QR/секреты, маршруты Direct/Cascade, заявки, узлы, каскады, операции, аудит, Telegram Mini App.
- **Текущие экраны:** лендинг/онбординг `/start`, вход/восстановление, кабинет `/app` (профили, создание, статусы), страница профиля, модалка секрета с QR, безопасность (passkey, Telegram), админка (`registrations`, `users`, `nodes`, `cascades`, `operations`, `audit`), TMA `/tma`.
- **Бренд:** тёмно-синий + cyan + оранжевый акцент (аватар/обложка Avari.Keys).
- **Критерии:** совместимость со стеком, качество вёрстки/UX и доступность, релевантность VPN/security, цена и лицензия, трудозатраты на адаптацию.

## Быстрый выбор

| Категория | Бесплатная база | Премиум | VPN/бренд-референс |
|---|---|---|---|
| Лендинг | Launch UI + Tailark | Cruip Open PRO ($49) | ShieldOS ($59), PrivoraVPN ($79) |
| Личный кабинет | shadcn/ui Blocks + Untitled UI React | Mosaic Pro ($69) / Tailwind Plus | — |
| Админка | Shadcn Admin + Tremor (+ Refine) | Ant Design Pro (free) / Materio Pro | — |
| TMA | React-шаблон + TelegramUI + Figma UI Kit | — (всё бесплатно) | Wing — VPN App UI Kit (Figma) |

---

## 1. Главная страница сайта (лендинг)

### 1.1. Launch UI — 9.4/10

- **Тип:** код (React 19, Next.js 16, Tailwind v4, shadcn/ui, TypeScript). MIT, ★~885.
- **Цена:** бесплатно; Pro-версия с доп. секциями (Bento, Feature, Carousel, Testimonials) — платно.
- **Ссылки:** [сайт](https://www.launchuicomponents.com/) · [GitHub](https://github.com/launch-ui/launch-ui) · [превью](https://launchuicomponents.com/preview)
- **Почему подходит:** лучший баланс «бесплатно + наш стек + тёмная тема». Готовые Navbar (static/floating), Hero с glow/beam и мокапами, Items/Pricing, Logos, Stats, FAQ-аккордеон, CTA; dark/light с системной темой, WCAG, адаптив. Компоненты shadcn копируются в Vite-проект, React 19 и Tailwind 4 уже поддержаны.
- **Что взять:** Hero с мокапом TMA/телефона и QR, Features/Bento (протоколы, Direct/Cascade, безопасность), Stats, Pricing/доступ, FAQ, CTA в Telegram-бот и `/start`; палитру перекрасить в navy/cyan/orange.
- **Нюансы:** Next.js → перенос компонентов в Vite (официально поддерживается shadcn); часть секций только в Pro; стиль нейтральный — фирменный характер придётся добавить иллюстрациями/типографикой.

### 1.2. Cruip — Open PRO — 8.9/10

- **Тип:** код/дизайн (HTML, Next.js/React, Vue, Figma). **$49**.
- **Ссылки:** [страница](https://cruip.com/open-pro/) · [демо](https://cruip.com/demos/open-pro/)
- **Почему подходит:** самый «премиальный» готовый тёмный SaaS-лендинг из подборки: выразительный hero, продуманные секции, аккуратные анимации, конверсионная структура. Хорошо ложится на тёмный бренд Avari, есть версии под разные стеки и Figma-файл для дизайнера.
- **Что взять:** hero, фиче-блоки, social proof, pricing, FAQ, CTA; структуру и ритм секций. Иллюстрации заменить на TMA/QR/протоколы.
- **Нюансы:** VPN-специфики мало — блоки про протоколы, узлы и приложения придётся добавить; платный; React/Next → перенос в Vite.

### 1.3. Tailark — 8.7/10

- **Тип:** реестр shadcn-блоков и страниц (Next.js, shadcn, Tailwind, Radix UI / Base UI).
- **Цена:** Free $0; Essentials $124 (рег. $249); Complete $149 (рег. $299); Team $249 (рег. $499) — разовая оплата.
- **Ссылки:** [сайт](https://tailark.com/) · [цены](https://tailark.com/pricing)
- **Почему подходит:** не монолитный шаблон, а конструктор: hero, features, pricing, customers, blog, legal, about, иллюстрации. Можно собрать кастомный VPN-лендинг из готовых блоков и не тащить лишнее; компоненты shadcn переносятся в Vite.
- **Что взять:** header/footer, hero, features grid, pricing, FAQ, CTA, шаблоны blog/legal для документации и статей.
- **Нюансы:** нет готового «сайта целиком» — нужен свой копирайт и дизайн-ассеты; ориентирован на Next.js; бесплатная часть ограничена.

### 1.4. ShieldOS (Webflow) — 8.2/10

- **Тип:** дизайн/Webflow-сайт. **$59**.
- **Ссылки:** [Webflow](https://webflow.com/templates/html/shieldos-website-template) · [превью](https://shieldos.webflow.io/)
- **Почему подходит:** визуально ближе всего к бренду Avari.Keys: тёмный enterprise-security, cyan/teal-свечения, строгая типографика, в hero — мокап дашборда (легко заменить на реальный кабинет/TMA с профилями). Подходит для технической/B2B аудитории.
- **Что взять:** композицию hero с продуктом, тёмную палитру и свечения, карточки фич, метрики, сетки, CTA.
- **Нюансы:** это не VPN-шаблон — протоколы/ключи/Telegram придётся дописать; Webflow не наш стек: либо хостить лендинг на Webflow, либо переверстать в React (лицензия Webflow — на один сайт, код не «экспортируется» как React-проект).

### 1.5. PrivoraVPN (Webflow) — 8.0/10

- **Тип:** дизайн/Webflow-сайт. **$79**.
- **Ссылки:** [Webflow](https://webflow.com/templates/html/privoravpn-website-template) · [превью](https://privoravpn.webflow.io/)
- **Почему подходит:** готовая VPN-специфичная структура: Home, Features, Pricing, Blog (CMS), Contact, About, FAQ, 404, Password, Style Guide, Licenses, Changelog. Удобно использовать как чек-лист секций для лендинга Avari Keys.
- **Что взять:** структуру страниц и блоков, pricing-таблицу, FAQ, blog-шаблон, footer.
- **Нюансы:** кислотный лаймовый акцент не подходит — перекрашивать; Webflow → переверстка под self-hosted/CSP.

**Запасные по лендингу:** ShieldifyVPN ($79, emerald/black, `shieldifyvpn.webflow.io`), Securor ($24, тёмный VPN-app с телефоном, `securor.webflow.io`), LaslesVPN (бесплатный Bootstrap-лендинг, `github.com/technext/LaslesVPN`), Once UI (open-source ядро + Pro-шаблоны, `once-ui.com`).

---

## 2. Личный кабинет пользователя

### 2.1. shadcn/ui Blocks — 9.2/10

- **Тип:** код (React + Tailwind, shadcn/ui). MIT, бесплатно.
- **Ссылки:** [блоки](https://ui.shadcn.com/blocks) · [установка в Vite](https://ui.shadcn.com/docs/installation/vite)
- **Почему подходит:** точное попадание в стек (React + Vite + Tailwind) и максимальная гибкость: `npx shadcn add dashboard-01`, `sidebar-07`, `login-03/04` и любые компоненты (Card, Badge, Dialog/Sheet, Tabs, Form, Table, Sonner) собираются в кастомный кабинет Avari. Доступность из коробки (Radix), light/dark, без lock-in.
- **Что взять:** каркас `AppLayout`, карточки профилей и статусов, страницу профиля, модалку секрета/QR (Dialog с focus trap, кнопками копирования/скачивания), формы безопасности (passkey/Telegram), онбординг-статусы, пустые/ошибочные состояния.
- **Нюансы:** это конструктор, а не готовый кабинет; нужно добавить Tailwind v4 + инициализацию shadcn в `web/`; готовый dashboard-блок с графиками придётся заменить на профильную выдачу.

### 2.2. Untitled UI React — 9.0/10

- **Тип:** код (React + Tailwind + React Aria + TypeScript). MIT, ★~2.1k. Figma-кит — отдельно, платно.
- **Ссылки:** [сайт](https://www.untitledui.com/react) · [GitHub](https://github.com/untitleduico/react)
- **Почему подходит:** крупная open-source библиотека компонентов и готовых примеров (60 dashboard-, 40 landing-, 20 pricing-примеров) с сильным UX/a11y. Можно быстро собрать единый визуальный язык кабинета и будущей админки: формы настроек, таблицы, модалки, пустые состояния, бейджи, переключатели.
- **Что взять:** формы настроек/безопасности, карточки и layout профиля, модалки, таблицы/алерты, empty states; при необходимости — платный Figma-кит (420+ страниц, 10k+ компонентов).
- **Нюансы:** не готовый VPN-кабинет; компоненты копируются/адаптируются, как shadcn; Figma-кит платный; смешивать shadcn и Untitled UI лучше не в одном проекте — выбрать одну систему.

### 2.3. Cruip — Mosaic / Mosaic Lite — 8.7/10

- **Тип:** код (Vite + React + Tailwind v4 + Chart.js) + Figma. Lite — бесплатно, **GPL-3.0**, ★~2.9k; Pro — **$69**, коммерческая лицензия.
- **Ссылки:** [Mosaic Pro](https://cruip.com/mosaic/) · [демо Lite](https://mosaic.cruip.com/) · [GitHub Lite](https://github.com/cruip/tailwind-dashboard-template)
- **Почему подходит:** самый близкий к нашему стек каркас (именно Vite + React + Tailwind): sidebar/header, dashboard, таблицы (Customers/Orders/Invoices), Settings, Team, страницы входа; есть Figma-файл. Легко упростить: убрать графики/заказы, оставить layout, настройки и карточки под VPN-профили.
- **Что взять:** AppShell (sidebar/header), Settings/Team-формы, auth-экраны, паттерны карточек/бейджей/модалок, Figma-дизайн.
- **Нюансы:** Lite под GPL-3.0 — для коммерческого продукта безопаснее Pro ($69) или использовать только как референс; шаблон «админский», навигацию и контент нужно переписать под Avari; Chart.js, скорее всего, не нужен.

### 2.4. Next.js SaaS Starter — 8.3/10

- **Тип:** код (Next.js + Postgres + Drizzle + Stripe + shadcn/ui). MIT, ★~16.3k.
- **Ссылки:** [GitHub](https://github.com/nextjs/saas-starter) · [демо](https://next-saas-start.vercel.app/)
- **Почему подходит:** лучший бесплатный референс полного пользовательского пути «регистрация → оплата → кабинет → настройки → команда/роли → журнал активности». Готовая IA кабинета, settings/account-формы, RBAC (Owner/Member), activity log, auth на JWT-cookies — хороший UX-донор для нашего Vite-фронта.
- **Что взять:** структуру разделов кабинета и настроек, формы аккаунта, отображение ролей и активности, паттерны онбординга/защиты маршрутов.
- **Нюансы:** Next.js/Stripe/Postgres избыточны — берём только UI/UX-паттерны, не backend; интеграция компонентов shadcn в наш Vite-проект.

### 2.5. Tailwind Plus — Application UI — 8.2/10

- **Тип:** код/дизайн-паттерны (React + Tailwind, от создателей Tailwind CSS). Платно.
- **Ссылки:** [сайт](https://tailwindcss.com/plus)
- **Почему подходит:** эталонный банк UX-паттернов для кабинета: Settings/Profile, формы, модалки подтверждения, уведомления, onboarding, пустые состояния, таблицы, тёмная тема, доступность. Можно брать точечно под конкретные экраны Avari, не внедряя целый шаблон.
- **Что взять:** модалки подтверждения и секрета, формы безопасности (passkey, Telegram), настройки профиля, пустые/ошибочные состояния, паттерны уведомлений.
- **Нюансы:** платно (актуальную цену и условия смотреть на сайте); нет готового «кабинета одним куском» — это набор экранов и компонентов; перенос в Vite.

**Запасные по ЛК:** Once UI (Core MIT + Pro $128/год, Stack с dashboard/landing/auth, Next.js), shadcnstore Dashboard+Landing template (MIT, Next.js), SaaS-Boilerplate (ixartz, MIT, Next.js, i18n).

---

## 3. Админка

### 3.1. Shadcn Admin (satnaing) — 9.3/10

- **Тип:** код (Vite + React + TypeScript + Tailwind + shadcn/ui). MIT, ★~17.4k.
- **Ссылки:** [GitHub](https://github.com/satnaing/shadcn-admin) · [демо](https://shadcn-admin.netlify.app/)
- **Почему подходит:** точное совпадение со стеком (Vite, не Next.js), бесплатно, современно и доступно: sidebar, глобальный поиск/command palette (⌘K), 10+ страниц (users, tasks, settings, auth, ошибки), light/dark, RTL, адаптив. Быстрый каркас для админки Avari; таблицы/диалоги/формы легко переиспользовать.
- **Что взять:** AppShell/Sidebar, command menu, data tables, confirm-диалоги, формы, auth/403-экраны; «задачи/пользователи» → заявки/пользователи/узлы, поверх — графики Tremor.
- **Нюансы:** только UI без бизнес-логики и RBAC; лишние демо-разделы (чаты, канбан) удалить; step-up и опасные действия (switch/revoke) проектируем сами.

### 3.2. Refine — 9.0/10

- **Тип:** React-фреймворк для админок/внутренних инструментов (Vite, Next.js, Remix). MIT, ★~36k.
- **Ссылки:** [сайт](https://refine.dev/) · [шаблоны](https://refine.dev/templates/) · [GitHub](https://github.com/refinedev/refine)
- **Почему подходит:** в админке много CRUD и stateful-сценариев (одобрение/отклонение заявок, PATCH пользователей/узлов, capacity, ручной switch каскада + polling операций, аудит). Refine даёт data-провайдеры, формы/таблицы, auth/access control/audit log/i18n-провайдеры и готовые шаблоны (`template-antd`, `template-mui`, `template-mantine`, `template-headless`, `app-crm`).
- **Что взять:** `template-headless` + свои компоненты shadcn/Tremor либо `template-antd`/`template-mui` для быстрого CRUD; accessControlProvider для `role=admin`, auditLogProvider для журнала, обработку 429/step-up через notification-провайдер.
- **Нюансы:** добавляет слой абстракции; готовые шаблоны тяжёлые (AntD/MUI), нужно подключать наш типизированный OpenAPI-клиент и операции `202 + polling`.

### 3.3. Tremor — 8.8/10

- **Тип:** код-блоки (React + Tailwind + Radix UI). Apache-2.0, ★~3.8k; 35+ компонентов. Есть платные блоки на сайте.
- **Ссылки:** [сайт](https://tremor.so/) · [блоки](https://tremor.so/blocks) · [GitHub](https://github.com/tremorlabs/tremor)
- **Почему подходит:** идеален для операционного контура Avari: здоровье узлов, ёмкость ≥80%, gate_state, degraded-каскад «1 Exit», очередь операций. AreaChart/BarChart/Donut, KPI-карточки, Progress, Badge, таблицы — аккуратный дашбордный стиль, совместимый с Tailwind/shadcn.
- **Что взять:** KPI-карточки, графики по протоколам, прогресс ёмкости, бейджи gate/degraded, блоки для обзора узлов и каскадов в админке.
- **Нюансы:** это не админ-шаблон, а компоненты/графики; нужен каркас (Shadcn Admin/Refine) и формы; проверять лицензии платных блоков.

### 3.4. Ant Design Pro — 8.2/10

- **Тип:** код (React + Ant Design + Umi/ProComponents). MIT, ★~39k, активно обновляется.
- **Ссылки:** [сайт](https://pro.ant.design/) · [GitHub](https://github.com/ant-design/ant-design-pro)
- **Почему подходит:** «enterprise из коробки»: ProTable/ProForm, фильтры, доступность, i18n (включая `ru_RU`), access control, мок-данные, готовые layout/страницы. Хорошо подходит для плотных таблиц заявок/пользователей/узлов/аудита и сложных форм.
- **Что взять:** ProTable/ProForm-паттерны, layout, страницы входа/ошибок, i18n-подход; можно использовать как референс или отдельную админку.
- **Нюансы:** Umi/webpack вместо Vite, тяжёлый и «мультяшный» AntD-стиль, много лишнего; визуально дальше от бренда Avari, чем shadcn.

### 3.5. Tabler — 8.0/10

- **Тип:** HTML/Bootstrap admin UI kit (не React). MIT, ★~42k: 100+ страниц, 7000+ иконок, dark mode, RTL.
- **Ссылки:** [шаблон](https://tabler.io/admin-template) · [GitHub](https://github.com/tabler/tabler)
- **Почему подходит:** огромная бесплатная библиотека референсов для плотного операционного UI: журнал аудита, таблицы/фильтры, логи, настройки, пустые/ошибочные состояния, иконки `@tabler/icons`. Полезен как UX-референс и для быстрых HTML-прототипов.
- **Что взять:** паттерны таблиц/логов/настроек, навигацию, набор иконок, тёмную тему.
- **Нюансы:** Bootstrap/HTML, не React/Vite — напрямую в наш фронтенд не встроить (конфликт с Tailwind/shadcn); `tabler-react` старый, лучше не как зависимость.

**Запасные по админке:** Materio MUI Next.js (бесплатная MIT-версия + платный Pro, MUI/Next.js), Metronic (платно, максимальный набор), Kiranism/next-shadcn-dashboard-starter (MIT, ★7.4k, Next.js 16 + shadcn).

---

## 4. TMA (Telegram Mini App)

### 4.1. Telegram Mini Apps React Template — 9.4/10

- **Тип:** код (React 18.3, TypeScript, Vite 6, `@tma.js/sdk-react`, TelegramUI, TON Connect). MIT, ★~431.
- **Ссылки:** [GitHub](https://github.com/Telegram-Mini-Apps/reactjs-template)
- **Почему подходит:** почти наш стек (React + Vite + TS), официальная экосистема Telegram Mini Apps: инициализация SDK, роутинг, тема, `dev:https` через mkcert, сборка/деплой. Быстрый старт отдельного TMA-приложения с переиспользованием нашего API/auth (`initData` → `/v1/auth/telegram/initdata`).
- **Что взять:** структуру проекта, инициализацию SDK/темы, TelegramUI, HTTPS-dev; TON Connect и демо-контент удалить; заменить на мобильный ProfileWorkspace (профили, QR, безопасность).
- **Нюансы:** в шаблоне React 18.3 и TelegramUI 2.1.x (peer React ^18.2) — либо держим TMA на React 18, либо обновляемся на `@tma.js/sdk-react` v4 + React 19 и другие компоненты; базовый путь `/reactjs-template` из GitHub Pages нужно поправить под `/tma`; TON Connect не нужен.

### 4.2. TelegramUI (`@telegram-apps/telegram-ui`) — 9.2/10

- **Тип:** код, React-библиотека компонентов. MIT, ★~882, версия 2.1.13.
- **Ссылки:** [GitHub](https://github.com/telegram-mini-apps-dev/TelegramUI) · [демо](https://tgui.xelene.me/)
- **Почему подходит:** нативный Telegram-вид и UX: `AppRoot`, `Page`, `Section`, `Cell`, `List`, `Card`, `Modal`, `Tabbar`, `Button`, `Input`, `Spinner`, `Placeholder`; поддержка цветовых схем Telegram (авто light/dark), iOS HIG / Android Material.
- **Что взять:** `Section/Cell/List` для профилей и безопасности, `Modal`/sheet для QR-секрета, `Tabbar` (Профили/Создать/Безопасность), `Placeholder` для пустых/недоступных состояний, тему из Telegram.
- **Нюансы:** peer-зависимость React `^18.2.0` (для React 19 — `--legacy-peer-deps` или React 18 в TMA); выглядит очень «по-телеграмному» — фирменный стиль Avari придётся добавлять через токены; последний коммит в main — 2025-10 (проверять актуальность).

### 4.3. Telegram Mini Apps · UI Kit (Figma, Xelene & Alex) — 9.0/10

- **Тип:** дизайн-кит Figma (бесплатно). 25+ компонентов, 250+ стилей; 784 лайка, 20.7k пользователей.
- **Ссылки:** [Figma](https://www.figma.com/community/file/1348989725141777736/telegram-mini-apps-ui-kit)
- **Почему подходит:** точная дизайн-пара к TelegramUI (веб-библиотека на GitHub): можно проектировать экраны Avari TMA в родном стиле Telegram и передавать в код без расхождений. Есть обновления (биометрия/PinInput, иконки), тёмная/светлая темы, компоненты списков, секций, модалок, таббара, полей.
- **Что взять:** библиотеку компонентов под экраны «Мои профили», QR-шит, «Безопасность» (passkey/Telegram), онбординг/пустые состояния; перекрасить через токены Avari.
- **Нюансы:** это только дизайн-кит (не готовые бизнес-экраны); стиль нативный Telegram, не кастомный VPN-бренд; условия Figma Community проверить перед коммерческим использованием.

### 4.4. Wing — VPN App UI Kit (Figma, Encode Design) — 8.5/10

- **Тип:** дизайн-кит Figma (бесплатно). 20+ экранов light/dark, Auto Layout 5.0, смарт-варианты, WCAG; 47 лайков, 3.6k пользователей.
- **Ссылки:** [Figma](https://www.figma.com/community/file/1337986130135817304/wing-vpn-app-ui-kit)
- **Почему подходит:** доменный мобильный VPN-UX: онбординг, главный экран/статус, выбор сервера/локации, настройки, безопасность. Помогает спроектировать TMA так, чтобы он ощущался как полноценное VPN-приложение, а не только список в Telegram.
- **Что взять:** онбординг, визуальный язык статусов профиля, селектор узла/протокола, экран ключа/QR, настройки/безопасность, light/dark, доступность.
- **Нюансы:** только Figma, не код; VPN generic (нет QR/мультипротоколов/Telegram-специфики); часть экранов (оплата/подписки) не нужна; переносить на компоненты TelegramUI/Konsta.

### 4.5. Konsta UI — 8.3/10

- **Тип:** код, мобильные компоненты на Tailwind CSS для React/Vue/Svelte (iOS + Material). MIT, ★~4.3k, v5.6.0.
- **Ссылки:** [сайт](https://konstaui.com/) · [GitHub](https://github.com/konstaui/konsta)
- **Почему подходит:** если TMA должен выглядеть как самостоятельное приложение Avari, а не копия Telegram: Navbar, Tabbar, List, Card, Popup/Sheet, Toggle, Segmented, Dialog; легко перекрасить под navy/cyan и Tailwind; нет проблем с peer-зависимостями React.
- **Что взять:** мобильный shell (Navbar/Tabbar), карточки/списки профилей, Sheet/Popup для QR, Segmented/Toggle для создания профиля (протокол/маршрут), Dialog для подтверждения ротации/отзыва.
- **Нюансы:** не TMA-шаблон: нет Telegram SDK/auth/темы (`tma.js`/наш `telegram.ts` подключаем сами); mobile-only; стили iOS/Material — выбрать один.

**Запасные по TMA:** Telegram Mini Apps 2.0 (Figma, RU-описание, 118 лайков/4.7k пользователей), Telegram iOS/Android UI Kit от The Open Platform (366 лайков/15.2k), `telegram-mini-apps-dev/awesome-telegram-mini-apps`.

---

## Рекомендуемая связка

### Вариант «бесплатно и на нашем стеке»

- **Лендинг:** Launch UI (hero/features/pricing/FAQ/CTA) + бесплатные блоки Tailark.
- **ЛК:** shadcn/ui Blocks (dashboard/sidebar/login) + Untitled UI React для расширения; Mosaic/Next.js SaaS Starter — как референс IA.
- **Админка:** Shadcn Admin (shell, таблицы, формы) + Tremor (графики узлов/каскадов); Refine — если логика CRUD/аудита разрастётся.
- **TMA:** reactjs-template + TelegramUI + Wing VPN UI Kit как дизайн-референс (Figma TMA UI Kit — для нативных экранов).
- **Бюджет:** $0. **Лицензии:** MIT/Apache-2.0 (кроме Mosaic Lite — GPL, его не берём в код).

### Вариант «быстро и премиально» (~$120–200)

- **Лендинг:** Cruip Open PRO **$49** (или PrivoraVPN **$79** как VPN-референс/Webflow-вариант).
- **ЛК:** Mosaic Pro **$69** (Vite+React+Tailwind, коммерческая лицензия) или Tailwind Plus.
- **Админка:** Ant Design Pro (бесплатно, MIT) или Materio Pro.
- **TMA:** всё бесплатно (reactjs-template, TelegramUI, Figma-киты).
- **Пример бюджета:** Open PRO $49 + Mosaic Pro $69 = **$118**; + PrivoraVPN $79 = **$197**.

## Подводные камни

1. **Next.js vs Vite.** Launch UI, Tailark, Next.js SaaS Starter, Ant Design Pro (Umi) — не Vite. Компоненты shadcn/Tailwind переносятся в Vite штатно; роутинг/серверные части не тащим.
2. **React 19 и TelegramUI.** `@telegram-apps/telegram-ui@2.1.13` заявляет peer React `^18.2.0`; в reactjs-template React 18.3. Либо TMA остаётся на React 18, либо React 19 + `@tma.js/sdk-react@4` и Konsta/кастомные компоненты.
3. **CSP и self-hosted.** В шаблонах часто внешние шрифты/иконки/CDN — заменить на локальные (Manrope/Inter, Lucide/Tabler), иначе CSP `default-src 'self'` не пропустит.
4. **Лицензии.** MIT/Apache-2.0 безопасны; Mosaic Lite — GPL-3.0; Webflow-шаблоны — лицензия на один сайт; Figma Community-файлы — проверять условия (CC BY 4.0 / community license); платные шаблоны — коммерческая лицензия на проект.
5. **Webflow-шаблоны** (ShieldOS, PrivoraVPN) — это дизайн/готовая Webflow-площадка, а не React-код: либо отдельный лендинг на Webflow, либо переверстка в нашем стеке.
6. **Бренд.** У всех шаблонов своя палитра; закладываем токены Avari (navy/cyan/orange), проверяем контраст в light/dark, заменяем логотип (сейчас в `assets/bot/avatar.jpg` и `description.jpg`), проверяем русские строки (они длиннее).
7. **Секреты и QR.** Готовых шаблонов под «секрет только в памяти + no-store + QR + скачивание» нет — модалку и состояния собираем на Dialog/Sheet из выбранной библиотеки, сохраняя текущую безопасную логику.
