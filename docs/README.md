# Документация Avari Server Gate

Это навигационная точка входа. Если не уверен, актуален ли документ, сначала проверь его статус.

[Архитектурная база OKF](okf/index.md) — компоненты, границы ответственности, инварианты и проверки изменений; [журнал знаний](okf/log.md) фиксирует изменения базы. Все концепты OKF проверены и имеют статус `stable`.

## Как читать документы

- **Актуально** — описывает текущее поведение или текущий контракт.
- **План** — описывает намерение; не является подтверждением реализации.
- **История** — решение, отчёт или evidence на конкретную дату. Не является текущей инструкцией; такие документы перенесены в [`archive/`](archive/README.md).
- **Заменено** — документ сохранён для ссылок, но актуальную информацию нужно искать по указанной ссылке.

Источник истины для поведения — код и тесты; для HTTP-контрактов — OpenAPI-спецификации из [`API.md`](API.md). Документ не должен превращать план в обещание текущей возможности.

## Канонические источники

| Тема | Где смотреть |
|---|---|
| Архитектурная база знаний OKF | [`okf/index.md`](okf/index.md), [`okf/log.md`](okf/log.md) |
| Состав репозитория и быстрый старт | [`README.md`](../README.md) |
| Карта кода, модулей и потоков | [`APP_MAP_SERVER.md`](APP_MAP_SERVER.md) |
| Поддержка протоколов, маршруты, форматы, capability-флаги | [`PROTOCOLS.md`](PROTOCOLS.md) |
| HTTP-контракты | [`API.md`](API.md) и файлы `api/*.yaml` |
| Эксплуатация, секреты, проверки, обновление и откат | [`OPERATIONS.md`](OPERATIONS.md) |
| Control Plane | [`control-plane/README.md`](../control-plane/README.md) |
| MCP-шлюз | [`MCP.md`](MCP.md) |
| Telegram-бот | [`TELEGRAM_BOT.md`](TELEGRAM_BOT.md), [`TELEGRAM_BOT_ROADMAP.md`](TELEGRAM_BOT_ROADMAP.md) |
| Решения и активные планы | [`adr/`](adr/), [`plans/`](plans/) |
| Чек-лист добавления протокола | [`templates/protocol-checklist.md`](templates/protocol-checklist.md) |
| Релизный процесс | [`.cursor/skills/release/SKILL.md`](../.cursor/skills/release/SKILL.md), [`.github/workflows/release.yml`](../.github/workflows/release.yml) |
| История и архив | [`archive/`](archive/README.md) |

## Актуальная документация

| Документ | Назначение |
|---|---|
| [`README.md`](../README.md) | Обзор репозитория, компоненты, сборка, быстрый старт |
| [`APP_MAP_SERVER.md`](APP_MAP_SERVER.md) | Карта серверного кода и потоков |
| [`PROTOCOLS.md`](PROTOCOLS.md) | Единая матрица протоколов и правил изменения поддержки |
| [`API.md`](API.md) | Назначение и границы OpenAPI-спецификаций |
| [`OPERATIONS.md`](OPERATIONS.md) | Эксплуатационный минимум: порты, пути, секреты, проверки, обновление CP→Gate и откат |
| [`DIAGNOSTICS.md`](DIAGNOSTICS.md) | Диагностика недоступности серверов: DPI, ТСПУ, IP-блокировка, роли и API |
| [`SERVER_MONITOR_HEALTH.md`](SERVER_MONITOR_HEALTH.md) | Контракт Health Matrix, 72-часовая сверка и откат |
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
- [`api/protocols.yaml`](../api/protocols.yaml) — канонический каталог протоколов, маршрутов, capabilities, форматов, квот и probe-портов.

Подробности о границах и генерации клиентов — в [`API.md`](API.md). Локальная сборка всех релизных артефактов и version-манифеста без публикации — `make release-build`.

## Решения и планы

- [`adr/`](adr/) — архитектурные решения. Статус указан в самом ADR.
- [`plans/3.6.0-execution-log.md`](plans/3.6.0-execution-log.md) и [`plans/3.6.0-test-baseline.md`](plans/3.6.0-test-baseline.md) — журнал и регрессионная база ветки 3.6.0.
- План Qeli/TrustTunnel Direct выполнен и перенесён в [`archive/plans/qeli-trusttunnel.md`](archive/plans/qeli-trusttunnel.md); Cascade-PoC для них остаётся отдельной невыполненной задачей.

## История и архив

Завершённые планы и исторические отчёты перенесены в [`archive/`](archive/README.md); ссылки обновлены и проверяются `make check-docs`. Архив полезен для контекста и ссылок, но не заменяет актуальные инструкции:

- [`archive/plans/`](archive/plans/) — реализованные планы (billing, AWG P0/P1/P2, installer resilience, UI audit, Qeli/TrustTunnel Direct).
- [`archive/cluster-release/`](archive/cluster-release/) и [`archive/cluster-v2/`](archive/cluster-v2/) — backlog, отчёты standalone Gate, лабораторный стенд и evidence.
- [`archive/cp-wave1-decisions.md`](archive/cp-wave1-decisions.md), [`archive/cp-wave1-gate.md`](archive/cp-wave1-gate.md), [`archive/cp-wave2-gate.md`](archive/cp-wave2-gate.md), [`archive/openapi-discrepancies.md`](archive/openapi-discrepancies.md) — исторические решения волн CP и OpenAPI.
- [`archive/VPS_SETUP.md`](archive/VPS_SETUP.md), [`archive/SMOKE.md`](archive/SMOKE.md), [`archive/SERVER_TUI_PLAN.md`](archive/SERVER_TUI_PLAN.md), [`archive/ui-templates-shortlist.md`](archive/ui-templates-shortlist.md) — датированные отчёты, планы и исследования.
- [`archive/operations/awg-p2-rollout.md`](archive/operations/awg-p2-rollout.md), [`archive/testing/awg-p2.md`](archive/testing/awg-p2.md) — выпуск и приёмка AWG P2.

## Правила ведения документации

1. Один факт — один канонический источник. В остальных местах краткое резюме и ссылка.
2. Не дублировать полные списки HTTP-эндпоинтов в README и отчётах: актуальный контракт находится в OpenAPI.
3. Новую возможность сначала фиксировать как план, а после реализации переводить в актуальную документацию с датой и доказательством проверки; завершённый план переносить в [`archive/`](archive/README.md) с обновлением ссылок.
4. Не публиковать реальные IP, токены, приватные ключи, пароли и локальные заметки вроде `.vps.md`.
5. Ссылки на соседний репозиторий `avari-cluster` считаются внешними: это отдельный источник истины.
6. При изменении протокола, capability, формата профиля или пути конфигурации пройти [`templates/protocol-checklist.md`](templates/protocol-checklist.md).
7. После изменения архитектуры обновить OKF-концепты, их `sources` и [`okf/log.md`](okf/log.md); `make check-okf` должен оставаться зелёным.

## Типовые задачи

- **Добавить новый протокол** → [`templates/protocol-checklist.md`](templates/protocol-checklist.md), затем обновить [`PROTOCOLS.md`](PROTOCOLS.md) и выполнить `make generate-contracts`.
- **Изменить HTTP API** → обновить нужную спецификацию из [`API.md`](API.md), сгенерировать клиентов и проверить [`APP_MAP_SERVER.md`](APP_MAP_SERVER.md).
- **Изменить установку, порт или путь** → обновить [`OPERATIONS.md`](OPERATIONS.md) и профильный runbook.
- **Зафиксировать решение** → добавить ADR в [`adr/`](adr/).
- **Оформить будущую работу** → добавить документ в [`plans/`](plans/) со статусом «План».
- **Подготовить релиз** → [`.cursor/skills/release/SKILL.md`](../.cursor/skills/release/SKILL.md) и [`OPERATIONS.md`](OPERATIONS.md).
