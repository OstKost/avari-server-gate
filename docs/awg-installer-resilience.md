# Установка AmneziaWG через Avari Server Gate: безопасность и возобновление

Документ описывает поведение `POST /v1/amneziawg/install` и порядок проверки на одноразовой VM.

## Что делает Gate

- Встраивает проверенный установщик `bivlked/amneziawg-installer` v6.8.0 (SHA-256 проверяется перед запуском). Upstream закреплён по `v6.8.0`: tag object `84b0746f583aa1379e40afb0138a91839dd89ca1`, peeled commit `d73d6a10bb64f46307493e1b7be45328822f8a3c`, SHA-256 upstream-файла `0f417938346894ac7fa586babc4afa2cc857af2c3a4f8d4cbcb9b74f80202972`, SHA-256 файла Avari `db7acdd514688bd3b3946d9e09d21a7e8d1e1c625e77e9405177799786e1e04c`.
- Запускает его с `--yes --no-tweaks --skip-system-upgrade --route-all` и переменными `AVARI_SKIP_SYSTEM_UPGRADE=1`, `AVARI_NO_AUTO_REBOOT=1`. В v6.8.0 есть собственный `--no-reboot`; Avari-обёртка по-прежнему поддерживает `--skip-system-upgrade` и `AVARI_NO_AUTO_REBOOT=1` для совместимости с Gate и ручными сценариями.
- В режиме `--skip-system-upgrade` установщик не выполняет `apt-get upgrade/full-upgrade`, не обновляет ядро и не устанавливает мета-пакеты `linux-headers-*`, тянущие новое ядро; ставятся только зависимости, заголовки текущего ядра и модуль AmneziaWG. Шаги 1–2 не требуют перезагрузки и выполняются подряд.
- Gate никогда не инициирует `reboot`. Если установщик всё же завершился с кодом `75` (требуется перезагрузка), Gate сохраняет фазу `paused_reboot_required` и возвращает HTTP `202` с `success: false`, `reboot_required: true`, `resume_available: true` и безопасным `next_action`.
- После завершения установки Gate проверяет фактическое состояние: `systemctl is-active awg-quick@awg0` = `active`, интерфейс `awg0` существует, `/v1/amneziawg/status` видит установку и активную службу, порт и протокол совпадают с запрошенными. Только после этого сохраняется `installed`. При любой ошибке или таймауте состояние остаётся `failed`, а ответ не выглядит успешным.
- Одновременно допустима только одна установка: используется in-process lock и межпроцессный `flock` рядом с файлом состояния. Параллельный вызов получает HTTP `409 AWG_INSTALL_IN_PROGRESS`.
- Таймаут по умолчанию — 30 минут; его можно переопределить переменной `AVARI_AWG_INSTALL_TIMEOUT` (например, `45m` или `2700s`) в окружении сервиса Gate. HTTP-клиент и TUI не обрывают ожидание по старому 300-секундному таймауту; при таймауте Gate сохраняет `failed` с причиной `timeout` и возвращает HTTP `504 AWG_INSTALL_TIMEOUT`.

## Сохраняемое состояние

Файл `/var/lib/avari-server-gate/awg-install-state.json` создаётся атомарно с правами `0600` (каталог `0700`), не содержит секретов и переживает перезапуск Gate. Рядом создаётся `/var/lib/avari-server-gate/awg-install-state.json.lock`.

Фазы (`install_phase`): `idle`, `installing`, `paused_reboot_required`, `verifying`, `installed`, `failed`.

Поля `GET /v1/amneziawg/status` и `POST /v1/amneziawg/install`:

- `phase` / `install_phase` — текущая фаза;
- `install_message` / `message` — безопасный текст для оператора;
- `reboot_required` — нужна ли перезагрузка перед повтором;
- `resume_available` — можно ли безопасно повторить вызов;
- `next_action` — следующее действие оператора.

Если Gate был перезапущен во время установки и блокировка уже не удерживается, сохранённая фаза `installing` при чтении статуса трактуется как `failed` с сообщением о прерывании и возможностью повтора.

## Действия оператора

1. Запустить установку через TUI (`7` → `3` или `9` → `i`) или API:

```bash
TOKEN="$(sudo cat /etc/avari-server-gate/token)"
curl -sS -X POST \
  -H "Authorization: Bearer ${TOKEN}" \
  -H 'Content-Type: application/json' \
  -d '{"port":51820,"protocol":"3.1"}' \
  http://127.0.0.1:9081/v1/amneziawg/install | jq .
```

2. Если ответ HTTP `202` и `phase: "paused_reboot_required"`:
   - НЕ считать установку завершённой;
   - перезагрузить сервер вручную (`sudo reboot`);
   - после загрузки повторить тот же `POST /v1/amneziawg/install` с теми же портом и протоколом. Gate и установщик продолжат с сохранённого шага upstream-скрипта;
   - проверить `GET /v1/amneziawg/status`: ожидаются `install_phase: "installed"`, `reboot_required: false`, `resume_available: false`.

3. При `failed` или HTTP `409/504/500` посмотреть `install_message` и журнал Gate (`sudo journalctl -u avari-server-gate -n 200 --no-pager`), устранить причину и безопасно повторить вызов. Повторный вызов при уже идущей установке запрещён (HTTP `409`).

Пример systemd override для увеличения таймаута:

```bash
sudo systemctl edit avari-server-gate
# [Service]
# Environment=AVARI_AWG_INSTALL_TIMEOUT=45m
sudo systemctl daemon-reload
sudo systemctl restart avari-server-gate
```

## Ручной standalone-скрипт

`packaging/scripts/install_amneziawg.sh` и встроенная копия `internal/protocol/awg/scripts/install_amneziawg.sh` побайтно идентичны. Без явных флагов поведение ручного запуска не меняется: `--yes` по-прежнему может обновить систему и автоматически перезагрузить сервер (в v6.8.0 также доступен upstream-флаг `--no-reboot`).

Явный режим без обновления ядра:

```bash
sudo bash packaging/scripts/install_amneziawg.sh --yes --no-tweaks --skip-system-upgrade --port=51820 --protocol=3.1 --route-all
# или:
sudo AVARI_SKIP_SYSTEM_UPGRADE=1 bash packaging/scripts/install_amneziawg.sh ...
```

`AVARI_NO_AUTO_REBOOT=1` (и upstream `--no-reboot`) запрещает автоматический `reboot` и завершает скрипт кодом `75`, если перезагрузка всё же требуется.

## Обновление вендоренного установщика

Патч Avari и воспроизводимая процедура обновления лежат в
[`scripts/awg-installer/`](../scripts/awg-installer/README.md):
`avari.patch`, `manifest.env` (SHA-256 upstream, патча и результата) и
`update.sh`. Проверка без сети и без запуска установщика:

```bash
bash scripts/awg-installer/update.sh --check
bash scripts/awg-installer/test_reproducible.sh
```

Обновление из закреплённого raw URL commit `d73d6a10bb64f46307493e1b7be45328822f8a3c`
(или из локального файла через `--upstream-file`) обновляет обе копии
установщика и константу `amneziaWGInstallerSHA256` в
`internal/protocol/awg/amneziawg.go`; сам установщик не выполняется. Патч сохраняет
`--skip-system-upgrade`, `AVARI_SKIP_SYSTEM_UPGRADE=1` и
`AVARI_NO_AUTO_REBOOT=1`; исходники upstream v6.8.0 содержат проверенный
`--no-reboot` и обновлённые SHA-256 вспомогательных скриптов.

## Проверка на одноразовой VM (Ubuntu 26.04)

Выполнять только на одноразовой VM, не на production. Предполагается, что Gate установлен и сервис `avari-server-gate` запущен с токеном `/etc/avari-server-gate/token`.

### 1. Чистая установка без обновления ядра и перезагрузки

```bash
uname -r | tee /tmp/awg-kernel-before
cat /proc/sys/kernel/random/boot_id | tee /tmp/awg-boot-before
uptime -s | tee /tmp/awg-uptime-before

TOKEN="$(sudo cat /etc/avari-server-gate/token)"
curl -sS -D /tmp/awg-install.headers -o /tmp/awg-install.json \
  -X POST -H "Authorization: Bearer ${TOKEN}" -H 'Content-Type: application/json' \
  -d '{"port":51820,"protocol":"3.1"}' \
  http://127.0.0.1:9081/v1/amneziawg/install
cat /tmp/awg-install.headers
jq . /tmp/awg-install.json

curl -sS -H "Authorization: Bearer ${TOKEN}" \
  http://127.0.0.1:9081/v1/amneziawg/status | jq .

sudo systemctl is-active awg-quick@awg0
ip link show dev awg0
uname -r | diff -u /tmp/awg-kernel-before -
cat /proc/sys/kernel/random/boot_id | diff -u /tmp/awg-boot-before -
stat -c '%a %n' /var/lib/avari-server-gate/awg-install-state.json
sudo jq . /var/lib/avari-server-gate/awg-install-state.json
```

Ожидается: HTTP `200`, `success: true`, `phase: "installed"`, `reboot_required: false`, `resume_available: false`; `uname -r` и `boot_id` не изменились, `systemctl is-active` выводит `active`, `ip link show` показывает `awg0`, режим файла состояния `600`, в статусе Gate `installed: true`, `systemd_active: true`, `port: 51820`, `protocol: "3.1"`, `install_phase: "installed"`.

### 2. Сервис переживает перезагрузку VM

```bash
sudo reboot
# после повторного входа на VM:
TOKEN="$(sudo cat /etc/avari-server-gate/token)"
systemctl is-active awg-quick@awg0
ip link show dev awg0
curl -sS -H "Authorization: Bearer ${TOKEN}" \
  http://127.0.0.1:9081/v1/amneziawg/status | jq '{installed: .installed, systemd_active: .systemd_active, install_phase: .install_phase, reboot_required: .reboot_required}'
```

Ожидается: `active`, интерфейс `awg0` присутствует, статус `installed: true`, `systemd_active: true`, `install_phase: "installed"`, `reboot_required: false`. (Если до перезагрузки установка была не завершена, ожидается `paused_reboot_required`/повтор установки.)

### 3. Сценарий паузы и возобновления после перезагрузки

Автотест `TestAWGInstallPauseResumeAndRestart` проверяет код возврата `75` → `paused_reboot_required` → повтор → `installed` без реальной системы. Для ручной проверки на одноразовой VM можно смоделировать сохранённую паузу (после контейнерной проверки состояния файла) и убедиться, что Gate читает её с диска и возобновляет установку:

```bash
sudo install -d -m 700 /var/lib/avari-server-gate
printf '%s\n' '{"phase":"paused_reboot_required","reason":"reboot_required","message":"AmneziaWG installation paused: server reboot is required.","port":51820,"protocol":"3.1","updated_at":"2026-12-20T00:00:00Z"}' \
  | sudo tee /var/lib/avari-server-gate/awg-install-state.json >/dev/null
sudo chmod 600 /var/lib/avari-server-gate/awg-install-state.json

TOKEN="$(sudo cat /etc/avari-server-gate/token)"
curl -sS -H "Authorization: Bearer ${TOKEN}" \
  http://127.0.0.1:9081/v1/amneziawg/status \
  | jq '{install_phase, reboot_required, resume_available, next_action}'
# Ожидается: paused_reboot_required, true, true, непустой next_action.

sudo reboot
# после повторного входа:
TOKEN="$(sudo cat /etc/avari-server-gate/token)"
curl -sS -X POST -H "Authorization: Bearer ${TOKEN}" -H 'Content-Type: application/json' \
  -d '{"port":51820,"protocol":"3.1"}' \
  http://127.0.0.1:9081/v1/amneziawg/install | jq .
curl -sS -H "Authorization: Bearer ${TOKEN}" \
  http://127.0.0.1:9081/v1/amneziawg/status | jq '{installed, systemd_active, install_phase, reboot_required, resume_available}'
```

Ожидается после повтора: HTTP `200`, `success: true`, `phase: "installed"`, затем статус `installed: true`, `systemd_active: true`, `install_phase: "installed"`, `reboot_required: false`, `resume_available: false`.

### 4. Ошибки, таймаут и отсутствие ложного `installed`

```bash
# Таймаут: временно уменьшить таймаут через override до 30s (см. выше), перезапустить Gate,
# запустить установку на VM без сети/с занятым dpkg-lock и проверить ответ/статус.
TOKEN="$(sudo cat /etc/avari-server-gate/token)"
curl -sS -w '\nHTTP %{http_code}\n' -X POST \
  -H "Authorization: Bearer ${TOKEN}" -H 'Content-Type: application/json' \
  -d '{"port":51820,"protocol":"3.1"}' \
  http://127.0.0.1:9081/v1/amneziawg/install
curl -sS -H "Authorization: Bearer ${TOKEN}" \
  http://127.0.0.1:9081/v1/amneziawg/status | jq '{installed, install_phase, resume_available, install_message, next_action}'
```

Ожидается при сбое/таймауте: HTTP `504 AWG_INSTALL_TIMEOUT` или `500` с безопасным кодом/сообщением, в статусе `install_phase: "failed"`, `resume_available: true`, `installed` не становится `true` без успешной проверки; файл состояния остаётся `0600` и не содержит ключей/секретов. После устранения причины повторный `POST` переводит установку в `installing` → `verifying` → `installed` (или `paused_reboot_required` при коде `75`).
