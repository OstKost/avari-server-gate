# Каскады в standalone Gate: три Entry с пулом Exit

[Data Plane](../../../avari-cluster/_docs/v0.7/data-plane.md) · [OQ-12 и решения](../../../avari-cluster/_docs/v0.7/decisions.md) · [План продукта и E05](../../../avari-cluster/_docs/development/release/cascade-single-entry-plan.md) · [E05 и E04](../../../avari-cluster/_docs/development/release/connectivity.md)

Статус: план зафиксирован 20 декабря 2026. Применим только к
`avari-server-gate`; продуктовый `avari-runtime`, Node, Vault, кластерный
реестр Exit и POC-001/004/005 ведутся в `avari-cluster`.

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

- **OQ-12 остаётся открытым.** Вариант в реестре решений не утверждён:
  порядок провижининга и хранения служебных credentials Entry → Exit не
  выбран. Поэтому Gate не принимает, не хранит и не возвращает служебные
  credentials Exit; в модели есть только публичные идентификаторы, endpoint и
  состояние.
- **Data Plane ADR (E05-S01-T01) не принят.** В `connectivity.md` E05-S01
  требует принятого Data Plane ADR и согласованного OQ-12. Не зафиксированы:
  единица sticky-привязки, источник и пороги здоровья, cooldown, семантика
  ручного переключения, судьба установленных соединений и точный формат
  fail closed. Эти решения нельзя выбирать молчаливо.
- **ADR-029, OQ-10A/11B и managed mode** относятся к продуктовому
  `avari-runtime`. Standalone Gate не объявляет себя managed runtime и не
  претендует на приёмку POC-011.
- **POC-001/004/005** требуют реального Linux datapath и согласованной
  политики. До неё допустимы только независимые локальные части: модель,
  безопасное хранилище, fixtures и тесты.

## Этапы и задачи

| ID | Этап | Содержание и критерий | Состояние |
|---|---|---|---|
| GATE-CASCADE-01 | 0. Контракт и зависимости | Зафиксировать границы standalone Gate, план и конкретные блокеры OQ-12 / E05-S01-T01. Не выбирать datapath-архитектуру молча | Выполнено 20.12.2026 — этот документ |
| GATE-CASCADE-02 | 1. Модель и durable state | Локальная модель `mieru`/`hy2`/`awg`, строгая проверка Exit ID/endpoint/priority, фазы и health-поля без секретов, атомарный файл `0600` с checksum, `fsync`, one-writer lock, optimistic generation, идемпотентная запись определения, тесты рестарта/сбоев | Выполнено 20.12.2026 — `internal/service/cascade.go`, `cascade_test.go` |
| GATE-CASCADE-03 | 2. Контроллер намерения и восстановления | Durable intent до actuator, подтверждение только через observe, потеря ответа, частичный сбой, fail closed target, `Recover` после рестарта, operation lock; без выбора health-политики и без реального datapath | Выполнено 20.12.2026 — `internal/service/cascade_controller.go`, `cascade_controller_test.go`; actuator синтетический |
| GATE-CASCADE-04 | 3. Три Entry и реальный actuator | Один listener/peer на протокол, пул Exit, конкретный datapath-адаптер для Mieru/Hysteria 2/AmneziaWG, сохранение Direct-маршрутов, запрет второго писателя конфигураций | Заблокировано E05-S01-T01 и OQ-12 |
| GATE-CASCADE-05 | 4. Health/failover API | Локальный health-check, пороги, cooldown, sticky failover без failback, ручное переключение, `/v1/cascades*`, capability, OpenAPI и сгенерированный клиент | Заблокировано E05-S01-T01: не выбраны sticky unit, thresholds, cooldown, manual/failover семантика |
| GATE-CASCADE-06 | 5. Безопасность и изоляция | Границы служебных credentials, отсутствие секретов в API/логах/state, UFW/nftables, отсутствие WAN-утечки, `no-store` для экспорта | Независимая часть хранилища выполнена в GATE-CASCADE-02/03; datapath-часть заблокирована GATE-CASCADE-04/05 |
| GATE-CASCADE-07 | 6. Тесты | Синтетические проверки модели/сбоев/рестарта; затем failover, независимость протоколов, отказ всех Exit, ручной switch, Linux VM | Синтетические тесты GATE-CASCADE-02/03 выполнены; остальные заблокированы datapath-этапами |
| GATE-CASCADE-08 | 7. Миграция и документация | 3 каскадных профиля вместо 12, lab-режим отдельно, обновление `cluster-v2` каталога, схемы, профилей и матрицы | Заблокировано GATE-CASCADE-04/05 и Linux-приёмкой |

## GATE-CASCADE-02: что реализовано

Файл `internal/service/cascade.go` содержит независимую от datapath часть:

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

Файл `internal/service/cascade_controller.go` добавляет независимый от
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

### Чего ещё нет

- Нет конкретного системного `CascadeActuator` для Mieru/Hysteria 2/AWG и
  изменения их конфигураций/listener'ов: это GATE-CASCADE-04 после OQ-12 и
  Data Plane ADR.
- Нет health-check, выбора Exit, порогов/cooldown, failover и manual switch:
  контроллер только безопасно применяет переданную цель и восстанавливает
  состояние. Политика — GATE-CASCADE-05.
- Нет HTTP endpoints `/v1/cascades*`, изменений OpenAPI, сгенерированного
  клиента и capability: API появится вместе с подтверждаемым runtime-действием,
  чтобы не возвращать успех при неизвестном результате.
- `ManualExit`, `PendingExit`, `PendingBlocked` и health-поля — durable модель
  для будущего контроллера; семантика ручного выбора и автоматического
  failover не выбрана.
- `AdminService` пока не создаёт системный контроллер с actuator; используется
  только синтетический actuator в тестах.
- Скрипты `ops/cluster-v2`, 12 лабораторных профилей и топология пока не
  менялись.

