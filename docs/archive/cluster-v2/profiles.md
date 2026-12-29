# Профили для реальных устройств

Секретный комплект создан вне репозитория: `~/.config/avari/cluster-v2/profiles/` (каталог и файлы с правами только для владельца). В репозитории хранится только этот перечень без секретов.

## Состав: 33 профиля (30 lab + 3 целевых)

### Целевые каскады (mode: target)

Три публичных профиля с единственной точкой входа `moria`; Exit скрыт в пуле и
выбирается на Entry:

- Mieru JSON: `mieru-cascade-moria.json` (порт 28500).
- Hysteria 2 URI/YAML: `hy2-cascade-moria.uri`, `hy2-cascade-moria.yaml` (порт 8450).
- AmneziaWG `.conf`: `awg-cascade-moria.conf` (peer `cascade-target` на `awg0`).

Для лабораторных проверок отказа конкретного Exit сохранены 12 профилей
`mode: lab` (`*-cascade-moria-<exit>`), они не являются целевой пользовательской
схемой.

### Лабораторные и прямые профили

Прямые, по пять узлов для Mieru, Hysteria 2 и AWG:

- Mieru JSON: `mieru-direct-{moria,narsil,bree,fangorn,angmar}.json`.
- Hysteria 2 URI (и дублирующий YAML): `hy2-direct-{moria,narsil,bree,fangorn,angmar}.uri`.
- AmneziaWG `.conf`: `awg-direct-{moria,narsil,bree,fangorn,angmar}.conf`.
- VLESS + REALITY URI: `vless-direct-moria.uri`, `vless-direct-fangorn.uri`, `vless-direct-angmar.uri`. На Play2Go `narsil` и `bree` VLESS отключён, профили отсутствуют.

Лабораторные каскадные (`mode: lab`), только через `moria`, для четырёх exit:

- Mieru JSON: `mieru-cascade-moria-{narsil,bree,fangorn,angmar}.json`.
- Hysteria 2 URI: `hy2-cascade-moria-{narsil,bree,fangorn,angmar}.uri`.
- AmneziaWG `.conf`: `awg-cascade-moria-{narsil,bree,fangorn,angmar}.conf`.

Имена файлов и ожидаемый exit перечислены также в `~/.config/avari/cluster-v2/profiles-manifest.json` вместе с SHA-256 файлов. Манифест не содержит паролей, ключей или UUID.

Проверка секретов и изоляции: `python3 ops/cluster-v2/verify_security.py` (после `render_configs.py` и `generate_profiles.py`). Целевые профили не должны содержать домены/IP Exit и служебные credentials; actuator-конфиг не содержит секретов и имеет режим `0600`; UFW-скрипт открывает service-порты Exit только с IP Entry и разрешённого relay.

## Как импортировать

- **AvariGate macOS:** «Профили» → импорт файла или вставка URI/JSON; AWG импортируется как `.conf`.
- **Avari Android:** импорт из файла/буфера; для URI и `.conf` используется системный выбор файла.
- **Mieru JSON** содержит `server`, `server_port`, `transport`, `username`, `password`.
- **Hysteria 2 URI** имеет вид `hy2://…` с `sni` и доверенным сертификатом Let's Encrypt; `insecure` не используется.
- **VLESS URI** содержит UUID, Reality public key, shortId, SNI `www.github.com`, flow `xtls-rprx-vision`, fingerprint `chrome`.
- **AWG** — полноценный конфиг AmneziaWG 3.1 с обфускацией; один профиль рассчитан на одно активное подключение (peer привязан к endpoint).

Целевые каскадные профили не раскрывают exit: для устройства это обычный профиль `moria`, а активный Exit меняется на Entry без изменения профиля. Лабораторные профили фиксируют Exit и остаются для POC-001/004/005. Прямые и каскадные профили можно держать на устройстве одновременно и переключать вручную. Для `fangorn` каскадный трафик `moria` идёт через служебный туннель до `bree` из-за сетевого ограничения маршрута `moria → fangorn`.
