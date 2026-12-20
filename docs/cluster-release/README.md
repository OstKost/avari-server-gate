# Avari Server Gate — backlog самостоятельного runtime

[План Avari Cluster](../../../avari-cluster/_docs/development/implementation-plan.md) · [Backlog Avari Cluster](../../../avari-cluster/_docs/development/release/README.md) · [OQ-10A и OQ-11B](../../../avari-cluster/_docs/development/runtime-options.md)

Здесь находятся задачи с изменениями или проверками в `avari-server-gate`. `avari-node`, продуктовый `avari-runtime`, его Unix-сокет, Vault, managed mode и сквозной POC-011 ведутся в `avari-cluster`. Результаты проверок standalone Gate могут служить входом при выборе и переиспользовании протокольных адаптеров.

## AWG Direct

| ID | Задача и критерий приёмки | Владелец · состояние |
|---|---|---|
| GATE-AWG-01 | Довести уже подготовленные изменения AWG Direct в контроллере и `/v1`: единая проверка ID, сверка профиля, наблюдение активных peers, подтверждённый отзыв и совместимость клиента с OpenAPI. Изолированные тесты покрывают повтор создания и частичный сбой отзыва | Gate · [синтетические проверки и ограничения](awg-direct.md), требуется ревью |
| GATE-AWG-02 | Проверить standalone Gate на Linux VM с двумя синтетическими клиентами. Зафиксировать версию Gate и AWG. Проверить выдачу и подключение, отзыв одного профиля, трафик второго, отсутствие отозванного peer после рестарта и повтор после потери ответа | Gate + QA · [пройдено на трёх VM](gate-awg-02.md) |
| GATE-AWG-03 | Зафиксировать совместимость и известные ограничения standalone AWG, включая старые профили и ошибку наблюдения. Сопоставить результаты с требованиями E04-S02/T01 и E04-S03/T01, указать что переносимо в `avari-runtime`, приложить минимальные fixtures без секретов | Gate + Integration · [совместимость, сопоставление и fixtures](gate-awg-03.md), требуется ревью Integration |

Критерии продукта и ссылки на связанные результаты ведутся в [E04 Avari Cluster](../../../avari-cluster/_docs/development/release/implementation-tasks.md#e04--direct-runtime--b0b2). Проверки standalone Gate относятся к его сборке. При выборе частей для переиспользования продуктовый runtime проходит собственный POC-011.

Задачи по Hy2, Mieru, VLESS+REALITY или другим адаптерам добавляются сюда, когда требуется конкретное изменение standalone Gate. Реализация этих протоколов в `avari-runtime` и все три каскада уже учтены в E04–E05 в `avari-cluster`.
