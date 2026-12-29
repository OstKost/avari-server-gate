# Avari Server Gate — backlog самостоятельного runtime

> **Статус: backlog и отчёты standalone Gate по конкретным задачам, не текущая спецификация.** Даты, версии и состояния относятся к указанным задачам; актуальная поддержка протоколов и ограничения — [`../PROTOCOLS.md`](../../PROTOCOLS.md), эксплуатация — [`../OPERATIONS.md`](../../OPERATIONS.md), навигация — [`../README.md`](../../README.md).

[План Avari Cluster](../../../../avari-cluster/_docs/development/implementation-plan.md) · [Backlog Avari Cluster](../../../../avari-cluster/_docs/development/release/README.md) · [OQ-10A и OQ-11B](../../../../avari-cluster/_docs/development/runtime-options.md)

Здесь находятся задачи с изменениями или проверками в `avari-server-gate`. `avari-node`, продуктовый `avari-runtime`, его Unix-сокет, Vault, managed mode и сквозной POC-011 ведутся в `avari-cluster`. Результаты проверок standalone Gate могут служить входом при выборе и переиспользовании протокольных адаптеров.

## AWG Direct

| ID | Задача и критерий приёмки | Владелец · состояние |
|---|---|---|
| GATE-AWG-01 | Довести уже подготовленные изменения AWG Direct в контроллере и `/v1`: единая проверка ID, сверка профиля, наблюдение активных peers, подтверждённый отзыв и совместимость клиента с OpenAPI. Изолированные тесты покрывают повтор создания и частичный сбой отзыва | Gate · [синтетические проверки и ограничения](awg-direct.md), проверено ревью 20 декабря 2026 |
| GATE-AWG-02 | Проверить standalone Gate на Linux VM с двумя синтетическими клиентами. Зафиксировать версию Gate и AWG. Проверить выдачу и подключение, отзыв одного профиля, трафик второго, отсутствие отозванного peer после рестарта и повтор после потери ответа | Gate + QA · [пройдено на трёх VM](gate-awg-02.md) |
| GATE-AWG-03 | Зафиксировать совместимость и известные ограничения standalone AWG, включая старые профили и ошибку наблюдения. Сопоставить результаты с требованиями E04-S02/T01 и E04-S03/T01, указать что переносимо в `avari-runtime`, приложить минимальные fixtures без секретов | Gate + Integration · [совместимость, сопоставление и fixtures](gate-awg-03.md), проверено ревью 20 декабря 2026 |

Критерии продукта и ссылки на связанные результаты ведутся в [E04 Avari Cluster](../../../../avari-cluster/_docs/development/release/implementation-tasks.md#e04--direct-runtime--b0b2). Проверки standalone Gate относятся к его сборке. При выборе частей для переиспользования продуктовый runtime проходит собственный POC-011.

Задачи по Hy2, Mieru, VLESS+REALITY или другим адаптерам добавляются сюда, когда требуется конкретное изменение standalone Gate. Реализация этих протоколов в `avari-runtime` и все три каскада уже учтены в E04–E05 в `avari-cluster`.

## Каскады: три Entry с пулом Exit

| ID | Задача и критерий приёмки | Владелец · состояние |
|---|---|---|
| GATE-CASCADE-01 | Зафиксировать план standalone Gate и конкретные зависимости от OQ-12 и Data Plane ADR, не выбирая datapath-архитектуру молчаливо | Gate · [план и зависимости](cascade.md), выполнено 20 декабря 2026 |
| GATE-CASCADE-02 | Локальная модель трёх протоколов и durable state без секретов: строгая валидация, атомарный `0600`-файл с checksum, one-writer lock, optimistic generation, идемпотентная запись и тесты рестарта/частичных сбоев | Gate · `internal/cascade/cascade.go`, [план и ограничения](cascade.md#gate-cascade-02-что-реализовано), выполнено 20 декабря 2026 |
| GATE-CASCADE-03 | Контроллер намерения, подтверждения и восстановления: durable intent до actuator, успех только после observe, потеря ответа, частичный сбой, fail closed, `Recover` после рестарта и operation lock | Gate · `internal/cascade/cascade_controller.go`, [план и ограничения](cascade.md#gate-cascade-03-что-реализовано), выполнено 20 декабря 2026 на синтетическом actuator |
| GATE-CASCADE-04 | Один Entry endpoint на протокол, отдельные пользовательские профили, пул Exit, реальный datapath-адаптер и сохранение Direct-маршрутов | Gate + Integration · [системный Linux actuator и provisioning `cluster-v2`](cascade.md#gate-cascade-04-системный-actuator) выполнены 21 декабря 2026; синтетические тесты пройдены, VM-проверка — GATE-CASCADE-07 |
| GATE-CASCADE-05 | Health-политика, пороги, cooldown, sticky failover без failback, ручной switch и break-glass, split-rules, версионируемые `ApplyCascade`/switch/block/refresh с operation log, реальный Linux egress-probe и health-loop, `/v1/cascades*` с OpenAPI-клиентом и capability `cascade: 1` | Gate · [реализовано и покрыто тестами](cascade.md#gate-cascade-05-что-реализовано), 21 декабря 2026; реальная VM-проверка — GATE-CASCADE-07, per-adapter split datapath остаётся ограничением |
| GATE-CASCADE-06 | Границы служебных credentials, отсутствие секретов в API/логах/state, UFW/nftables и fail closed | Gate + Integration · [security-проверки и UFW/nftables-изоляция](cascade.md#gate-cascade-06-что-реализовано-и-проверено) выполнены 21.12.2026 |
| GATE-CASCADE-07 | Синтетические проверки сбоев, рестарта, failover и Linux VM | Gate + QA · [синтетика и изолированная Debian 13 arm64 VM](cascade.md#gate-cascade-07-тесты-и-linux-vm) пройдены 21.12.2026; полный продуктовый POC-001/004/005 — в `avari-cluster` |
| GATE-CASCADE-08 | Перевести `cluster-v2` на 3 целевых каскада, сохранив 12 lab-путей отдельно; обновить схему, профили, матрицу и журнал | Gate · [миграция/документация](cascade.md#gate-cascade-08-миграция-и-документация) завершены в репозитории 21.12.2026; rollout на боевые VPS не выполнялся |

## Состояние бэклога

Задачи AWG Direct закрыты. По каскадам зафиксирован план и выполнены
независимые этапы локальной модели/хранилища и контроллера намерения и
восстановления (GATE-CASCADE-01/02/03), проверенные на синтетическом actuator.
Data Plane ADR-036 и OQ-12 (A1) утверждены 20.12.2026. Реализованы и закрыты
GATE-CASCADE-04/05 на уровне standalone Gate: системный actuator и provisioning
Entry-listener'ов, политика/failover, версионируемые операции, API/OpenAPI,
реальный Linux egress-probe через `SO_MARK` и периодический health-loop.
GATE-CASCADE-06/07/08 завершены в репозитории: security/isolation и UFW-скрипты,
изолированная Linux VM проверка, миграция профилей/топологии/журнала. Открыты
только эксплуатационный rollout на VPS, продуктовый POC-001/004/005 в
`avari-cluster` и per-adapter split datapath как ограничение standalone-среза. Открытые продуктовые зависимости относятся к
`avari-runtime` и релизной приёмке в `avari-cluster`: полный POC-011, managed
mode, Vault, каскады E05, клиенты E06, наблюдаемость E07 и выпуск E08.
