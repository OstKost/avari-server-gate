# Документация Avari Server Gate

Это навигационная точка входа. Если не уверен, актуален ли документ, сначала проверь его статус.

[Архитектурная база OKF](okf/index.md) — компоненты, границы ответственности и проверки изменений.

## Как читать документы

- **Актуально** — описывает текущее поведение или текущий контракт.
- **План** — описывает намерение; не является подтверждением реализации.
- **История** — решение, отчёт или evidence на конкретную дату. Не является текущей инструкцией.
- **Заменено** — документ сохранён для ссылок, но актуальную информацию нужно искать по указанной ссылке.

Источник истины для поведения — код и тесты; для HTTP-контрактов — OpenAPI-спецификации из [`API.md`](API.md). Документ не должен превращать план в обещание текущей возможности.

## Канонические источники

| Тема | Где смотреть |
|---|---|
| Состав репозитория и быстрый старт | [`README.md`](../README.md) |
| Карта кода, модулей и потоков | [`APP_MAP_SERVER.md`](APP_MAP_SERVER.md) |
| Поддержка протоколов, маршруты, форматы, capability-флаги | [`PROTOCOLS.md`](PROTOCOLS.md) |
| HTTP-контракты | [`API.md`](API.md) и файлы `api/*.openapi.yaml` |
| Эксплуатация, секреты, проверки, откат | [`OPERATIONS.md`](OPERATIONS.md) |
| Control Plane | [`control-plane/README.md`](../control-plane/README.md) |
| MCP-шлюз | [`MCP.md`](MCP.md) |
| Telegram-бот | [`TELEGRAM_BOT.md`](TELEGRAM_BOT.md), [`TELEGRAM_BOT_ROADMAP.md`](TELEGRAM_BOT_ROADMAP.md) |
| Решения и планы | [`adr/`](adr/), [`plans/`](plans/) |
| Чек-лист добавления протокола | [`templates/protocol-checklist.md`](templates/protocol-checklist.md) |

## Актуальная документация

| Документ | Назначение |
|---|---|
| [`README.md`](../README.md) | Обзор репозитория, компоненты, сборка, быстрый старт |
| [`APP_MAP_SERVER.md`](APP_MAP_SERVER.md) | Карта серверного кода и потоков |
| [`PROTOCOLS.md`](PROTOCOLS.md) | Единая матрица протоколов и правил изменения поддержки |
| [`API.md`](API.md) | Назначение и границы OpenAPI-спецификаций |
| [`OPERATIONS.md`](OPERATIONS.md) | Эксплуатационный минимум: порты, пути, секреты, проверки, откат |
| [`DIAGNOSTICS.md`](DIAGNOSTICS.md) | Диагностика недоступности серверов: DPI, ТСПУ, IP-блокировка, роли и API |
| [`HEALTH_MATRIX.md`](HEALTH_MATRIX.md) | Матрица показателей здоровья серверов: статусы, агрегация, протоколы, узлы, каскады, ёмкость, CP и инвентарь |
| [`awg-installer-resilience.md`](awg-installer-resilience.md) | Актуальное поведение установки AmneziaWG, фазы и ограничения |
| [`MCP.md`](MCP.md) | MCP-контур для AI-агентов |
| [`MCP_AGENT_PROMPT.md`](MCP_AGENT_PROMPT.md) | Промпт/инструкция для MCP-агента |
| [`TELEGRAM_BOT.md`](TELEGRAM_BOT.md) | Текущее поведение и настройка `avari-bot` |
| [`TELEGRAM_BOT_ROADMAP.md`](TELEGRAM_BOT_ROADMAP.md) | Текущее состояние и следующие этапы Telegram-бота |
| [`control-plane/README.md`](../control-plane/README.md) | Control Plane: структура, модель данных, развёртывание, ограничения |
| [`packaging/README.md`](../packaging/README.md) | Упаковка и системные unit-файлы |
| [`ops/cluster-v2/README.md`](../ops/cluster-v2/README.md) | Воспроизводимые скрипты лабораторного стенда; не production-runbook |
| [`web/README.md`](../web/README.md) | Web-кабинет и его проверки |
| [`design/README.md`](design/README.md) | Исторические прототипы дизайн-системы (рантайм-источник — `web/src/ds`) |

### API-спецификации

- [`api/openapi.yaml`](../api/openapi.yaml) — Gate management API.
- [`api/gate-credentials.openapi.yaml`](../api/gate-credentials.openapi.yaml) — контракт capabilities, credentials и operations.
- [`api/control-plane.openapi.yaml`](../api/control-plane.openapi.yaml) — Control Plane API, включая MCP и Bot API.

Подробности о границах и генерации клиентов — в [`API.md`](API.md).

## Решения и планы

- [`adr/`](adr/) — архитектурные решения. Статус указан в самом ADR.
- [`plans/billing.md`](plans/billing.md) — биллинг «Лимит» (Ł / LMT): дневные списания, настраиваемая формула/наценка/реквизиты, учёт трафика, API и UI.
- [`plans/qeli-trusttunnel.md`](plans/qeli-trusttunnel.md) — план добавления Qeli и TrustTunnel: только Direct; Cascade с фильтрацией не входит в первый этап.
- [`plans/awg-p1.md`](plans/awg-p1.md) — план четырёх параллельных задач по профилям AWG, сохранности peer, восстановлению маршрутов и мониторингу RU split.
- [`plans/awg-p2.md`](plans/awg-p2.md) — план модернизации AWG P2 (installer 6.8.0, MTU/MSS, режимы Cascade Split/Full); отчёт о выкатке — [`plans/awg-p2-report.md`](plans/awg-p2-report.md).
- [`plans/awg-installer-resilience.md`](plans/awg-installer-resilience.md) — исторический план; реализация описана в [`awg-installer-resilience.md`](awg-installer-resilience.md).

## История и доказательства

Эти документы полезны для контекста и ссылок, но не заменяют актуальные инструкции:

- [`cluster-release/`](cluster-release/) — backlog, планы и отчёты standalone Gate по AWG Direct и каскадам.
- [`cluster-v2/`](cluster-v2/) — лабораторный стенд, журнал, матрица и evidence; не production runbook.
- [`cp-wave1-decisions.md`](cp-wave1-decisions.md), [`cp-wave1-gate.md`](cp-wave1-gate.md), [`cp-wave2-gate.md`](cp-wave2-gate.md) — решения и отчёты волн CP.
- [`control-plane/docs/openapi-discrepancies.md`](../control-plane/docs/openapi-discrepancies.md) — исторические решения по OpenAPI.
- [`VPS_SETUP.md`](VPS_SETUP.md) — датированный отчёт по установке Mieru на тестовый VPS.
- [`SMOKE.md`](../SMOKE.md) — датированный smoke-отчёт по старой версии серверной части.
- [`SERVER_TUI_PLAN.md`](SERVER_TUI_PLAN.md) — исходный план TUI/API.
- [`ui-templates-shortlist.md`](ui-templates-shortlist.md) — исследование UI-шаблонов, не техническая спецификация сервера.

## Правила ведения документации

1. Один факт — один канонический источник. В остальных местах краткое резюме и ссылка.
2. Не дублировать полные списки HTTP-эндпоинтов в README и отчётах: актуальный контракт находится в OpenAPI.
3. Новую возможность сначала фиксировать как план, а после реализации переводить в актуальную документацию с датой и доказательством проверки.
4. Не публиковать реальные IP, токены, приватные ключи, пароли и локальные заметки вроде `.vps.md`.
5. Ссылки на соседний репозиторий `avari-cluster` считаются внешними: это отдельный источник истины.
6. При изменении протокола, capability, формата профиля или пути конфигурации пройти [`templates/protocol-checklist.md`](templates/protocol-checklist.md).

## Типовые задачи

- **Добавить новый протокол** → [`templates/protocol-checklist.md`](templates/protocol-checklist.md), затем обновить [`PROTOCOLS.md`](PROTOCOLS.md).
- **Изменить HTTP API** → обновить нужную спецификацию из [`API.md`](API.md), сгенерировать клиентов и проверить [`APP_MAP_SERVER.md`](APP_MAP_SERVER.md).
- **Изменить установку, порт или путь** → обновить [`OPERATIONS.md`](OPERATIONS.md) и профильный runbook.
- **Зафиксировать решение** → добавить ADR в [`adr/`](adr/).
- **Оформить будущую работу** → добавить документ в [`plans/`](plans/) со статусом «План».
