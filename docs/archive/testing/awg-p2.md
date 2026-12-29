# Приёмка AWG P2

Результаты стенда отделять от наблюдений на реальных узлах. Сохранять commit, версию ОС, режим, маршрут, MTU/MSS и обезличенные метрики.

## Локальные команды

Из корня worktree с установленными зависимостями веб-приложения выполнить

```sh
go test -race ./...
(cd control-plane && go test -race ./...)
python3 -B -m unittest discover -s ops/launch
(cd web && npm run generate:api && npm run typecheck && npm test)
python3 scripts/check_docs.py
python3 scripts/check_no_secrets.py
```

На одноразовой Linux VM с nft, iproute2 и ping выполнить от root
`python3 ops/launch/check_awg_guard_linux.py`. Тест работает в отдельных сетевых пространствах имён. Проверить выход на WAN только у Direct и разрешённых RU-назначений Split, приоритет foreign, изоляцию и отказ после потери таблицы и правила.

## Приёмка на стенде

1. На чистых Debian 13 и Ubuntu 24.04 отдельно пройти установку через API и launch, проверить 3.1 и 2.0, resume, повторный запуск и сохранение действующих peer. Проверить отсутствие автоматической перезагрузки Gate.
2. Создать Direct, Split и Full. Сверить IP на RU и foreign, DNS, IPv6, HTTPS, UDP и QUIC через импорт .conf, QR и vpn://. Повторить с ранее выданным профилем без поля режима.
3. Для каждой пары split→split, split→full, full→split, full→full сохранить адрес и идентификаторы, сверить увеличение ревизии один раз, отказ старого ключа и маршруты нового. Повторить запрос после потери ответа. Внести ошибки nft и записи состояния. Убедиться в откате или блокировке.
4. Отозвать Split, выдать Full с тем же IP. Перезапустить Gate, перезагрузить Entry, пересоздать таблицу nft, прервать обновление RU, отключить активный и затем все Exit. Повторить managed deploy. Full не должен попасть на WAN Entry даже временно. При отсутствии Exit разрешённые RU-ресурсы Split и Direct должны сохраниться.

## Измерения

| Серия | Клиент | Upstream | MSS |
|---|---:|---:|---|
| A | 1280 | 1400 | 1100 |
| B | 1280 | 1280 | pmtu |
| C | 1280 | 1360 | pmtu |
| D | 1280 | 1400 | pmtu |
| E | 1360 | 1400 | pmtu |

Для каждой серии минимум пять повторов на Direct, Split RU, Split foreign, Full и relay. Чередовать серии. На подконтрольном узле запустить iperf3, использовать 30 секунд в каждом направлении, UDP при одинаковой нагрузке, 100 ping, HTTPS и HTTP/3 с проверкой целостности файла. Сравнить медианы скорости, потери, retransmits и p95 RTT. Отдельно повторить через Wi-Fi и мобильный интернет. Исключить варианты с зависаниями, падением медианы скорости более 5% или ростом p95 более 10% хотя бы на одном пути. Сохранить A до подтверждения выигрыша.

## Результаты Этапа A (локально и Debian 13 VM)

Выполнено в изолированном worktree на ветке `OstKost/awg-p2-local` (без push и без изменений рабочих узлов):

- `go test -race ./... && go vet ./...` (Gate): пройдено.
- `(cd control-plane && go test -race ./... && go vet ./...)`: пройдено.
- `python3 -B -m unittest discover -s ops/launch`: 55 тестов пройдено.
- `(cd web && npm run generate:api && npm run typecheck && npm test)`: typecheck чист, 27 файлов / 142 теста пройдено (после исправления неиспользуемого импорта и ожидания готовности асинхронных операций в `web/tests/cascade-mode.test.tsx`).
- `scripts/awg-installer/test_reproducible.sh`: воспроизводимость патча Avari поверх upstream 6.8.0 подтверждена.
- `python3 scripts/check_docs.py` и `python3 scripts/check_no_secrets.py`: пройдено.
- Debian 13 arm64 QEMU VM (изолированная, `nft`/`iproute2`/`iperf3`):
  - `TestCascadeLinuxSocketMark`, `TestSystemCascadeActuatorRealLinuxCommands`, `TestAWGCascadeModes*`, `TestAWGCascadeModeFullRequiresMarkerAndSetFailsClosed`, `TestAWGMode*` — пройдено.
  - `python3 ops/launch/check_awg_guard_linux.py` — 17/17 проверок пройдено (Direct, Split RU/foreign, Full, изоляция клиентов, смена Full ↔ Split на одном IP, fail-closed при потере таблицы/правила).

### Синтетический замер MTU/MSS (Debian 13 VM, veth/netns)

5 раундов по 1 с `iperf3` TCP в памяти на виртуальных `veth` (без шифрования AWG, без реального WAN, без Wi-Fi/мобильных сетей и без relay).

| Серия | Клиент / Upstream / MSS | `.32` медиана (Mbps), retrans sum/max | `.128` медиана (Mbps), retrans sum/max |
|---|---|---:|---:|
| A | 1280 / 1400 / 1100 | 82 229 (905/843) | 82 721 (392/391) |
| B | 1280 / 1280 / pmtu | 95 313 (264/215) | 95 256 (84/53) |
| C | 1280 / 1360 / pmtu | 95 072 (165/165) | 94 564 (219/219) |
| D | 1280 / 1400 / pmtu | 95 321 (583/583) | 94 722 (2/1) |
| E | 1360 / 1400 / pmtu | 82 126 (808/808) | 82 123 (196/146) |

На синтетическом канале переход с фиксированного MSS 1100 (A) на `pmtu` (B/C/D) при клиентском MTU 1280 дал ~15% прирост пропускной способности; серия E (клиент 1360) опустилась до уровня A. **Значения по умолчанию остаются серией A (`1280 / 1400 / 1100`)** до полных 30-секундных измерений с шифрованием на реальных VPS, relay, Wi-Fi и мобильных сетях.

### Остаётся до промышленного выпуска

- Завершение и интеграция P0 и P1 (защита WAN/IPv6, изоляция, таймер RU, сохранность managed peer, восстановление маршрутов, диагностика split).
- Чистая установка installer 6.8.0 через API и `ops/launch` на одноразовых Debian 13 и Ubuntu 24.04 VM (включая AWG 3.1/2.0, resume и проверку отсутствия автоперезагрузки Gate).
- Полная матрица замеров MTU/MSS на реальных узлах и клиентских сетях.
