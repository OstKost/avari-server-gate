# Каскады в standalone Gate: три Entry с пулом Exit

> **Статус: план и отчёт по каскадам standalone Gate (декабрь 2026).** Актуальная сводка поддержки и ограничений — [`../PROTOCOLS.md`](../../PROTOCOLS.md), текущее состояние задач — [`README.md`](README.md), эксплуатация — [`../OPERATIONS.md`](../../OPERATIONS.md). Исторические ссылки на соседний `avari-cluster` — внешние.

[Data Plane](../../../../avari-cluster/_docs/v0.7/data-plane.md) · [OQ-12 и решения](../../../../avari-cluster/_docs/v0.7/decisions.md) · [План продукта и E05](../../../../avari-cluster/_docs/development/release/cascade-single-entry-plan.md) · [E05 и E04](../../../../avari-cluster/_docs/development/release/connectivity.md)

Статус: план зафиксирован 20 декабря 2026. OQ-12 (A1) и Data Plane ADR-036
утверждены 20 декабря 2026 в
[`data-plane-adr.md`](../../../../avari-cluster/_docs/development/data-plane-adr.md);
этапы GATE-CASCADE-04/05 разблокированы для реализации, POC-001/004/005 и
продуктовый runtime остаются отдельными проверками. Применим только к
`avari-server-gate`; продуктовый `avari-runtime`, Node, Vault и кластерный
реестр Exit ведутся в `avari-cluster`.

## Цель

Привести standalone Gate от лабораторной матрицы `3 протокола × 4 Exit = 12
каскадных профилей` к локальной модели трёх каскадов:

| Каскад | Протокол | Пользовательская точка входа | Выходы |
|---|---|---|---|
| Cascade Mieru | Mieru | один Entry endpoint на Entry | скрытый пул Exit |
| Cascade Hysteria 2 | Hysteria 2 | один Entry endpoint на Entry | скрытый пул Exit |
| Cascade AmneziaWG | AmneziaWG | один Entry peer/профиль на Entry | скрытый пул Exit |

Клиентский профиль не содержит Exit и служебных credentials. Выбранный Exit
меняется на Entry; при отказе активного Exit профиль не меняется. Возврат
прежнего Exit не должен вызывать автоматический failback, а отказ всего пула
должен давать fail closed без выхода каскадного трафика через WAN Entry.
Прямые профили и их маршруты при этом не затрагиваются.

## Проверенные зависимости

На 20 декабря 2026:

- **OQ-12 закрыт вариантом A1** и зафиксирован в [ADR-036](../../../../avari-cluster/_docs/development/data-plane-adr.md):
  явный admin provisioning на пару Entry→Exit, секреты локально на сторонах
  (Vault runtime / защищённые файлы Gate), Node хранит только метаданные.
  Gate по-прежнему не возвращает секреты через API и не хранит их в state.
- **Data Plane ADR-036 принят** (E05-S01-T01): D1 — три Entry endpoint и
  отдельные пользовательские профили; C1 — Node задаёт политику, runtime/Gate
  локально выполняет failover; H1 — активный egress-probe с настраиваемыми
  порогами; M1 — ручное переключение на здоровый Exit с отдельным break-glass;
  F1 — fail closed только для Cascade-класса; S1 — упорядоченные split-правила
  с default Cascade; G1 — версионируемые `ApplyCascade`/`ObserveCascade`.
- **ADR-029, OQ-10A/11B и managed mode** относятся к продуктовому
  `avari-runtime`. Standalone Gate не объявляет себя managed runtime и не
  претендует на приёмку POC-011.
- **POC-001/004/005** требуют реального Linux datapath и остаются отдельными
  проверками; ADR-036 фиксирует правила, но не подтверждает datapath.

## Этапы и задачи

| ID | Этап | Содержание и критерий | Состояние |
|---|---|---|---|
| GATE-CASCADE-01 | 0. Контракт и зависимости | Зафиксировать границы standalone Gate, план и конкретные блокеры OQ-12 / E05-S01-T01. Не выбирать datapath-архитектуру молча | Выполнено 20.12.2026 — этот документ |
| GATE-CASCADE-02 | 1. Модель и durable state | Локальная модель `mieru`/`hy2`/`awg`, строгая проверка Exit ID/endpoint/priority, фазы и health-поля без секретов, атомарный файл `0600` с checksum, `fsync`, one-writer lock, optimistic generation, идемпотентная запись определения, тесты рестарта/сбоев | Выполнено 20.12.2026 — `internal/cascade/cascade.go`, `cascade_test.go` |
| GATE-CASCADE-03 | 2. Контроллер намерения и восстановления | Durable intent до actuator, подтверждение только через observe, потеря ответа, частичный сбой, fail closed target, `Recover` после рестарта, operation lock; без выбора health-политики и без реального datapath | Выполнено 20.12.2026 — `internal/cascade/cascade_controller.go`, `cascade_controller_test.go`; actuator синтетический |
| GATE-CASCADE-04 | 3. Три Entry и реальный actuator | Один Entry endpoint на протокол, пользовательские профили отдельно, пул Exit, конкретный datapath-адаптер для Mieru/Hysteria 2/AmneziaWG, сохранение Direct-маршрутов, запрет второго писателя конфигураций | Выполнено 21.12.2026 — системный Linux actuator, provisioning/generation целевых Entry-listener'ов, nftables-map, actuator-конфига и 3 target-профилей; синтетические тесты пройдены. Реальная VM-проверка относится к GATE-CASCADE-07 |
| GATE-CASCADE-05 | 4. Политика, health/failover и API | Health-политика и split-rules, `RecordHealth` с гистерезисом/cooldown, sticky `Failover` без failback, `ManualSwitch` с break-glass, `ProbeAndFailover` и периодический health-loop, версионируемые `ApplyCascade`/`switch`/`block`/`refresh` с operation log, `/v1/cascades*`, capability `cascade`, OpenAPI и сгенерированный клиент | Выполнено 21.12.2026 — добавлен реальный Linux egress-probe через `SO_MARK`, периодический монитор и синтетические тесты; split-rules валидируются/вычисляются. Реальная per-adapter split-mаршрутизация на datapath остаётся ограничением |
| GATE-CASCADE-06 | 5. Безопасность и изоляция | Границы служебных credentials, отсутствие секретов в API/логах/state, UFW/nftables, отсутствие WAN-утечки, `no-store` для экспорта | Выполнено 21.12.2026 — проверки секретов/API/no-store, `verify_security.py`, генерация изолирующего UFW-скрипта, fail-closed nftables/routing и синтетические тесты |
| GATE-CASCADE-07 | 6. Тесты | Синтетические проверки модели/сбоев/рестарта; failover, независимость протоколов, отказ всех Exit, ручной switch, Linux VM | Выполнено 21.12.2026 для standalone Gate — синтетические наборы и изолированная Debian 13 arm64 VM: real `nft`/`ip`, `SO_MARK`, actuator/probe/fail-closed; полный продуктовый POC-001/004/005 остаётся в `avari-cluster` |
| GATE-CASCADE-08 | 7. Миграция и документация | 3 каскадных профиля вместо 12, lab-режим отдельно, обновление `cluster-v2` каталога, схемы, профилей и матрицы | Выполнено в репозитории 21.12.2026: 3 target + 12 lab профилей, target-конфиги, `topology.html`, matrix, setup-log, evidence; rollout на боевые VPS не выполнялся |

## GATE-CASCADE-02: что реализовано

Файл `internal/cascade/cascade.go` содержит независимую от datapath часть:

- протоколы только `mieru`, `hy2`, `awg`;
- Exit: строгий lowercase ID, `host:port` без userinfo/URI/zone, уникальные
  endpoint и priority, явный `enabled`;
- `CascadeDefinition` и `CascadeState` с generation, фазами `configured`,
  `applying`, `active`, `unavailable`, `unknown`, полями активного/целевого/
  ручного Exit и health-наблюдениями;
- `CascadeState.Configure` идемпотентно сохраняет одинаковый пул и очищает
  устаревшее runtime-состояние при смене пула; при незавершённом `applying`
  требует reconciliation;
- строгий JSON без неизвестных полей — попытка записать `password`,
  `credentials` или иной секрет отклоняется;
- состояние хранится в `cascades.json` (`DefaultCascadeStatePath =
  /var/lib/avari-server-gate/cascades.json`) с режимом `0600`, проверкой
  владельца при root, запретом symlink/нерегулярных файлов, checksum SHA-256,
  лимитом размера, атомарной записью через temp + `fsync` + rename + `fsync`
  каталога;
- optimistic concurrency по `generation` и эксклюзивный `flock` на
  `cascades.json.lock` (плюс mutex процесса) — второй писатель получает
  `ErrCascadeStateBusy`;
- при ошибке до записи старый файл остаётся нетронутым; при потере ответа
  после записи рестарт видит новую generation, а повтор с той же конфигурацией
  не создаёт дубликат;
- тесты инжектируют сбои до/после записи, проверяют symlink, права, checksum,
  повреждённый JSON, неизвестные секретные поля, размер, конкурентные
  обновления и рестарт.

## GATE-CASCADE-03: что реализовано

Файл `internal/cascade/cascade_controller.go` добавляет независимый от
конкретного datapath контроллер:

- `CascadeActuator` — узкая граница `ApplyCascadeRoute(protocol, target)` и
  `ObserveCascadeRoute(protocol)`; пустой target означает fail closed только
  для каскадного трафика, Direct-маршруты и другие протоколы не затрагиваются;
- `SetPool` сохраняет/заменяет пул без вызова actuator; `List`/`Status`
  возвращают копии состояния только для чтения;
- `SwitchExit` и `Block` сначала фиксируют durable intent (`applying` с
  `pending_exit` или `pending_blocked`), затем вызывают actuator и только после
  успешного наблюдения записывают `active` или `unavailable`;
- успех подтверждается только наблюдением: потерянный ответ actuator
  принимается как успех только если observe вернул целевой Exit; ошибка apply
  с прежним наблюдаемым Exit восстанавливает предыдущее подтверждённое
  состояние и возвращает ошибку; ошибка наблюдения или неожиданный Exit
  переводят протокол в `unknown` и не выдают успех;
- `Recover` после рестарта сверяет `applying`/`unknown`/`active`/`unavailable`
  с observe: подтверждает целевой Exit, восстанавливает прежний либо оставляет
  `unknown` с ошибкой; при отсутствии actuator активные состояния не
  изменяются, а возвращается `ErrCascadeActuationUnavailable`;
- multi-step операции сериализуются mutex и отдельным `flock`-файлом
  `cascades.json.operation.lock`; ошибки actuator/observe не содержат его
  сырой текст в API-ошибках;
- тесты покрывают lost reply, частичный сбой apply, неизвестное наблюдение,
  crash-состояния до/после применения, fail closed и восстановление, изоляцию
  протоколов, повторные операции, operation lock и symlink на lock-файле.

## GATE-CASCADE-04: системный actuator

Добавлен `SystemCascadeActuator` (`internal/cascade/cascade_system.go`), который
применяет выбранный Exit через Linux nftables и policy routing и проверяет
результат наблюдением:

- конфигурация `/etc/avari-server-gate/cascade-actuator.json` (`0600`, без
  секретов) содержит только публичные ID Exit и локальные UID/table/interface
  mappings;
- Mieru/Hysteria 2: `nft` map `skuid : mark` с catch-all drop при отсутствии
  mark-0; активный Exit задаёт mark таблицы, `block` очищает map и оставляет
  трафик listener'а в fail closed; разные протоколы используют разные map,
  чтобы переключение одного не затрагивало другой;
- AmneziaWG: отдельная policy table и правило `from <peer>/32 lookup <table>`;
  перед сменой маршрута устанавливается `unreachable default` (fail closed),
  затем удаляются старые default-маршруты Exit и добавляется маршрут только
  активного интерфейса; `block` оставляет только unreachable;
- `ObserveCascadeRoute` читает фактическую map/rule/route и возвращает Exit
  только при однозначном подтверждении; отсутствие или неоднозначность
  маршрута даёт ошибку, а не угаданный успех;
- строгая загрузка конфигурации отклоняет symlink, небезопасные права и
  неизвестные/секретные поля; команды выполняются без shell;
- тесты с fake command runner проверяют apply/observe/block, изоляцию
  протоколов, fail closed, ошибки команд и интеграцию с контроллером; реальные
  `nft`/`ip` команды на VPS не запускались.

Для работы на Entry должны быть провижинены базовые nftables table/map с
catch-all drop, egress-туннели и один listener на протокол; provisioning
listener'ов и перевод `ops/cluster-v2` на три целевых канала остаются отдельным
срезом.

Дополнительно в `ops/cluster-v2` реализован provisioning-слой:

- `render_configs.py` создаёт на Entry единые listener'ы Mieru (`cv2-mieru-cascade`,
  UID 9100, порт 28500) и Hysteria 2 (`cv2-hysteria-cascade`, UID 9200, порт
  8450), AWG peer `cascade-target` на `awg0`, policy table 2199, nftables
  таблицу `inet avari_cascade` с map и catch-all drop, а также
  `/etc/avari-server-gate/cascade-actuator.json` без секретов;
- `generate_profiles.py` создаёт 3 целевых профиля (`mode: target`) и сохраняет
  12 per-exit профилей с `mode: lab`;
- `setup_user_common.sh` создаёт UID для единых listener'ов;
- `target_cascade.py` детерминированно выводит целевые credentials/ключи из
  локального secrets.json или секции `target_cascade`; секреты не попадают в
  репозиторий;
- `test_target_cascade.py` проверяет рендер, профили, actuator-конфиг и
  сохранение lab-путей на синтетических данных; `verify_catalog.py` дополнен
  проверками целевых файлов.

## GATE-CASCADE-05: что реализовано

Добавлена независимая от конкретного datapath политика и публичный контракт:

- `internal/cascade/cascade_policy.go` — версионируемая health-политика с
  параметрами ADR-036 по умолчанию (5 с / 2 с / 3 ошибки / 2 успеха / 30 с),
  упорядоченные split-правила `domain-suffix`/`CIDR`/`port`/`transport` с
  действием `direct`/`cascade`, обязательный default `cascade` и
  `EvaluateCascadeSplit`, отклоняющий невалидную политику (fail closed);
- `internal/cascade/cascade_failover.go` — `RecordHealth` с гистерезисом,
  cooldown и отказом от устаревших наблюдений; `Failover` сохраняет здоровый
  активный Exit (sticky, без автоматического failback), выбирает следующий по
  приоритету здоровый Exit вне cooldown и блокирует каскад при отсутствии
  кандидатов; `ManualSwitch` разрешает только здоровый enabled Exit и отдельный
  `force` break-glass; `ProbeAndFailover` обновляет здоровье и применяет
  решение; операции изолированы по протоколам;
- `Cascade` хранит `version`, `health_policy`, `split_policy`,
  `last_switch` (публичная причина/время/ручной или forced признак);
- `internal/cascade/cascade_operations.go` — `ApplyCascade(operation_id,
  version, ...)`: одинаковый OperationID с тем же содержимым идемпотентен,
  другое содержимое даёт конфликт, устаревшая или конфликтующая версия
  отклоняется, журнал операций ограничен 64 записями и сохраняется атомарно;
  `ObserveCascade` возвращает публичное состояние без секретов;
- `/v1/cascades`, `/v1/cascades/{protocol}`, `PUT /v1/cascades/{protocol}`,
  `POST /v1/cascades/{protocol}/switch`, `/block`, `/refresh`; capability
  `cascade: 1`; строгий JSON-декодер отклоняет неизвестные и секретные поля;
  ответы имеют `Cache-Control: no-store`; `api/openapi.yaml` и
  `internal/gateclient/client.gen.go` синхронизированы;
- синтетические тесты покрывают валидацию политик, split-evaluation,
  гистерезис/cooldown, sticky без failback, fail closed, ручной switch и
  force, probe/failover, изоляцию протоколов, version/operation conflicts,
  bounded operation log, HTTP lifecycle, no-store, capability и отклонение
  секретных полей.

## GATE-CASCADE-06: что реализовано и проверено

- State/API: строгий JSON отклоняет неизвестные/секретные поля, `Cache-Control:
  no-store` на всех `/v1/cascades*`, ошибки actuator/probe не содержат сырой
  текст команд; отдельный HTTP-тест проверяет отсутствие секрета в ответе,
  `no-store` и state.
- Actuator config: `/etc/avari-server-gate/cascade-actuator.json` только с
  публичными ID/mapping, режим `0600`, запрет symlink и неизвестных полей.
- `ops/cluster-v2/verify_security.py`: проверяет target-профили (только Entry,
  отсутствие endpoint/credentials Exit), actuator-конфиг, nftables fail-closed
  drop и map isolation, `unreachable default`/probe fwmark в routing,
  source-restricted UFW-правила для служебных портов Exit.
- `render_configs.py` дополнительно рендерит `/etc/cv2/ufw-cascade-setup.sh`:
  Entry открывает только публичные Entry/direct-порты и route allow для AWG;
  Exit открывает public direct/443, а service-порты — только с IP Entry и
  разрешённого relay (`bree` для `fangorn`).
- `test_target_cascade.py` проверяет verify_security на синтетике и ловит
  подмену target-профиля/прав actuator-конфига.
- `go test -race ./...`, `go vet ./...` и Python security checks успешно.

## GATE-CASCADE-07: тесты и Linux VM

- Все синтетические Go/Python наборы проходят на хосте и в изолированной
  Debian 13 arm64 VM (QEMU + cloud-init, отдельный overlay, без production
  credentials): real `nft` 1.1.3 принимает `inet avari_cascade` map/drop,
  системный actuator применяет/наблюдает/блокирует Mieru/Hy2/AWG, AWG policy
  routing проверяется на реальных veth/`ip rule`/`ip route`, `SO_MARK`
  выставляется на реальном сокете, probe проходит к локальному TCP listener и
  возвращает ошибку при закрытой цели.
- Лог VM-прогона: [cascade-linux-vm.txt](../cluster-v2/evidence/cascade-linux-vm.txt).
- Синтетические проверки безопасности: [cascade-security.txt](../cluster-v2/evidence/cascade-security.txt).
- Ограничение: это standalone Gate control-plane/datapath-тест с синтетическими
  интерфейсами и локальным listener, а не полный продуктовый POC-001/004/005 с
  двумя реальными AWG-клиентами и боевыми Exit; продуктовая приёмка остаётся в
  `avari-cluster` (E05).

## GATE-CASCADE-08: миграция и документация

- `ops/cluster-v2` генерирует 3 целевых каскадных профиля (`mode: target`) и
  сохраняет 12 lab-профилей (`mode: lab`), а также target Entry listener'ы,
  nftables-map, AWG peer/table, actuator-конфиг и UFW-скрипт.
- Обновлены `docs/cluster-v2/profiles.md`, `README.md`, `topology.html`,
  `matrix.md`, `setup-log.md` и `ops/cluster-v2/README.md`.
- Боевые VPS не изменялись: rollout целевых конфигураций/профилей и полный
  продуктовый POC остаются эксплуатационным шагом после локальной приёмки.

### Что остаётся за рамками GATE-CASCADE-04/05

- Применение конфигурации на боевые VPS и полный продуктовый POC-001/004/005
  с реальными клиентами/Exit остаются вне репозитория; локальная Linux VM
  проверка выполнена в GATE-CASCADE-07.
- Split-правила валидируются и вычисляются (`EvaluateCascadeSplit`); отдельный
  per-adapter компилятор правил в nftables/proxy datapath (domain-suffix на L3
  без DNS-aware слоя, применение Direct/Cascade к конкретным соединениям)
  остаётся ограничением standalone-среза. До его появления политика не должна
  считаться применённой к реальному трафику.
- UFW/nftables-проверки изоляции на боевых узлах и секреты service credentials
  в Vault/runtime продукта остаются эксплуатационной/продуктовой проверкой.
- Managed runtime `avari-runtime`, Node policy/audit и продуктовые POC —
  задачи `avari-cluster` (E05-S02..S07).
