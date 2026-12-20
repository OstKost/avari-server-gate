# Cluster v2 — воспроизводимая конфигурация

Скрипты не содержат секретов. Рабочие данные хранятся вне репозитория в `~/.config/avari/cluster-v2/`:

- `secrets.json` (0600) — сгенерированные учётные данные и ключи;
- `render/<node>/rootfs/` — отрисованные конфиги и systemd-юниты для узла;
- `profiles/` (0600) — импортируемые профили для устройств;
- `profiles-manifest.json` — перечень профилей без секретов.

Каталог поддерживает произвольный список узлов с ролями `entry`/`exit`, флагами `has_vless`, сетевым интерфейсом `wan` и необязательным `relay_via` (служебный трафик к узлу идёт через туннель другого exit). `render_configs.py` и `generate_profiles.py` читают список exit из `catalog.json`; `setup_user_common.sh` создаёт отдельных пользователей для четырёх exit. Для `fangorn` используется `relay_via: bree`, службы `fangorn` разрешены в UFW с адресов `moria` и `bree`, а служебные туннели Entry → Exit используют MTU 1400. Секретный `secrets.json` расширен вне репозитория без изменения существующих credentials.

## Каталог развёртывания

`catalog.json` — источник истины по узлам кластера и доступности VLESS + REALITY. Узлы Play2Go (`narsil`, `bree`) имеют `"has_vless": false`. Это исключает для них:

- генерацию `/etc/xray/config.json`;
- генерацию `xray.service`;
- установку Xray (нужно явно указать `HAS_VLESS=1` при базовой установке);
- системного пользователя `xray`;
- клиентский профиль `vless-direct-<node>.uri`;
- запись в `profiles-manifest.json`.

`moria` (planetahost) сохраняет VLESS + REALITY.

## Целевые каскады и lab-пути

Для перехода к трём Entry-точкам скрипты дополнительно рендерят на `moria`:

- один Mieru listener `cv2-mieru-cascade` (UID 9100, порт 28500) с nftables-map `cascade_marks_mieru`;
- один Hysteria 2 listener `cv2-hysteria-cascade` (UID 9200, порт 8450) с map `cascade_marks_hy2`;
- один AWG peer `cascade-target` на `awg0` (10.66.66.200) с отдельной policy table 2199;
- базовую nftables-таблицу `inet avari_cascade` с catch-all drop для неизвестного `mark`;
- `/etc/avari-server-gate/cascade-actuator.json` без секретов для системного actuator Gate.

Скрипт `generate_profiles.py` создаёт три целевых профиля (`mode: target`):
`mieru-cascade-moria.json`, `hy2-cascade-moria.uri`, `awg-cascade-moria.conf`.
Прежние 12 per-exit профилей сохраняются с `mode: lab` для POC-001/004/005.
Параметры целевых credentials и AWG-ключа детерминированно выводятся из
локального `secrets.json`; при наличии секции `nodes.moria.target_cascade`
используются явные значения. Секреты по-прежнему не попадают в репозиторий.

## Порядок применения

1. `python3 ops/cluster-v2/generate_secrets.py` — только один раз, отказывается перезаписывать существующий файл.
2. На узле с VLESS: `HAS_VLESS=1 bash bootstrap_base.sh`; без VLESS: `bash bootstrap_base.sh`.
3. `bash setup_user_common.sh <entry|exit> <node> <domain>` (для VLESS-узла `HAS_VLESS=1`). Для узлов Play2Go с `has_vless=false` дополнительно `bash setup_https_status.sh <node> <domain>` — HTTPS на TCP/443 с собственным сертификатом узла вместо закрытого порта.
4. `python3 render_configs.py` — пересоздаёт `render/` из `secrets.json` и `catalog.json`.
5. `python3 generate_profiles.py` — пересоздаёт `profiles/` и манифест. После `has_vless=false` старые VLESS-профили узла удаляются.
6. `python3 verify_catalog.py` — проверяет, что каталог, render и профили согласованы.
7. `python3 verify_security.py` — проверяет границы секретов, отсутствие Exit в target-профилях, `0600` actuator-конфига, fail-closed nftables/routing и source-restricted UFW для service-портов Exit.
8. `python3 test_local_singbox.py` — внешние проверки доступных профилей Mieru/Hysteria 2/VLESS. Отсутствующие профили (например, VLESS Play2Go) пропускаются.
9. На узле применить `/etc/cv2/ufw-cascade-setup.sh` (после проверки существующих правил SSH) и `systemctl enable --now cv2-cascade-nftables.service cv2-routing.service cv2-mieru-cascade.service cv2-hysteria-cascade.service`; для целевого AWG добавить peer уже в `awg0.conf`, перезапустить `awg-quick@awg0`.

AWG-тесты в предыдущем журнале выполнялись реальным клиентом AmneziaWG в одноразовом network namespace; тестовая сеть удалена и в постоянную конфигурацию не входит.
