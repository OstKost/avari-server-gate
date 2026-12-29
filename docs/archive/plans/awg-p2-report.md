# Выкатка AWG P2 · 27 декабря 2026

Выкатка выполнена из коммита `56fae32` (`Server CI` run `52162923983` — успешно). Резервные копии на всех узлах сохранены в `/root/awg-p2-20261227/previous` (`0700`). Предыдущая статика ЛК/TMA на Moria сохранена в `/var/www/avari-cp-web.prev-p2-20261227`.

## Артефакты (`linux/amd64`)

- `avari-server-gate` (`-X main.Version=p2-56fae32`): `eb05fe41cc6b85f20f5dffec7cd06e55a8ba3b80f11ef08523e1c25ada8176f3`
- `avari-control-plane`: `2f4793dc579e2291462b8622655916baf98467d4e7e5861a92555a69f36f6c33`
- Web / ЛК / TMA: `index-C5qS8_SX.js` (`VITE_AWG_IPV6_ROLLOUT_AT=2026-12-27T18:34:44Z`)

## Обновлённые узлы

| Узел | Роль | Хэш Gate | Peers | `awg_cascade_modes` |
| --- | --- | --- | ---: | --- |
| `mithlond` | Direct (канарейка) | `eb05fe41cc6b` | 3 (без изм.) | — |
| `narsil` | Direct | `eb05fe41cc6b` | 4 (без изм.) | — |
| `angmar` | Direct | `eb05fe41cc6b` | 5 (без изм.) | — |
| `entmoot` | Direct | `eb05fe41cc6b` | 5 (без изм.) | — |
| `rivendell` | Direct | `eb05fe41cc6b` | 2 (без изм.) | — |
| `bree` | Exit (резерв) | `eb05fe41cc6b` | 1 (без изм.) | — |
| `dolguldur` | Exit (резерв) | `eb05fe41cc6b` | 3 (без изм.) | — |
| `isengard` | Exit (резерв) | `eb05fe41cc6b` | 7 (без изм.) | — |
| `fangorn` | Exit (активный) | `eb05fe41cc6b` | 4 (без изм.) | — |
| `mirkwood` | Entry | `eb05fe41cc6b` | 14 → 15 | `1` |

На `mirkwood` в ходе проверки был создан реальный профиль `PC Cascade` с явным `cascade_mode=split` через связку Web → Control Plane → Gate (счётчики выросли с 14/8 до 15/9).

### Изменения на Entry (`mirkwood`)

- В `/etc/avari-cascade/cascade-nftables.conf` добавлен `set awg_split_clients { type ipv4_addr; }` и условие `ip saddr @awg_split_clients` на обоих правилах `meta mark set 0x51`.
- Живая таблица `inet avari_cascade` обновлена атомарно без сброса наборов и карт: сохранены `ru_nets` (`7437` авто-слитых интервалов), `cascade_marks_mieru` (`0x000008a6`), `cascade_marks_hy2` (`0x000008ae`), таблица `2199` (`awg-fangorn` и `unreachable default metric 1000`), `avari_awg_guard` и `avari-ru-list.timer`.
- Создан маркер `/etc/avari-server-gate/awg-modes.enabled` (`0600`).
- `/v1/capabilities` подтверждает `awg_cascade_modes: 1`.

### Control Plane и Web на `moria`

- Создана консистентная резервная копия SQLite через `sqlite3.Connection.backup()`, сохранён предыдущий бинарник и конфиг.
- `avari-control-plane` обновлён до `2f4793dc579e`, `/healthz` возвращает `{"status":"ok"}`.
- `https://keys.avari.dev/` и `https://cp.avari.dev/` отдают HTTP 200 с бандлом `index-C5qS8_SX.js` и порогом `2026-12-27T18:34:44Z`.
- `avari-server-gate` на `moria` не обновлялся (не входит в 10 AWG-узлов).

## Проверка трафиком (изолированный netns на `moria`)

- `mithlond` Direct (до и после обновления) — `OK mithlond direct via mithlond, peer revoked`.
- `mirkwood` Cascade (до и после обновления) — `OK mirkwood cascade via fangorn, peer revoked`.
- `split`: `in_set=True`, `api.ipify.org` → `fangorn` (`exit_pkts=+16`), `ya.ru` → `HTTP 302` через WAN `mirkwood` (`ru_wan_pkts=+20`).
- `full` (`DNS = 1.1.1.1`): `in_set=False`, `api.ipify.org` (по DNS и `--resolve`) → `fangorn`, `ya.ru` резолвится и идёт через `fangorn` (не через RU WAN `mirkwood`, таймаут со стороны RU-хоста).
- Ротации `split → full`, `full → split` и ротация без `cascade_mode` (сохранение режима) проверены; временные тестовые ключи отозваны. Итоговое состояние `mirkwood`: `split_clients=9`, `peers=15`.

## Известные несвязанные замечания

- В `moria` Control Plane до перезапуска уже наблюдались таймауты/`circuit_open` к части EU Gate (`Angmar`, `Bree`, `Dolguldur`, `Fangorn`, `Isengard`, `Mithlond`, `Narsil`), при этом напрямую по SSH и в AWG-туннелях все 10 узлов доступны.
- На `moria` в `systemctl --failed` числится `avari-backup.service` (до выкатки P2).
- Неблокирующие последующие проверки: чистая установка installer 6.8.0 на одноразовых Debian 13 / Ubuntu 24.04 VM и полные 30-секундные замеры MTU/MSS на реальных VPS, relay, Wi-Fi и мобильных сетях (дефолты `1280/1400/1100` сохранены).
