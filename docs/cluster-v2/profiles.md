# Профили для реальных устройств

Секретный комплект создан вне репозитория: `~/.config/avari/cluster-v2/profiles/` (каталог и файлы с правами только для владельца). В репозитории хранится только этот перечень без секретов.

## Состав: 16 профилей

Прямые, по три узла для каждого протокола:

- Mieru JSON: `mieru-direct-moria.json`, `mieru-direct-narsil.json`, `mieru-direct-bree.json`.
- Hysteria 2 URI (и дублирующий YAML): `hy2-direct-{moria,narsil,bree}.uri`.
- AmneziaWG `.conf`: `awg-direct-{moria,narsil,bree}.conf`.
- VLESS + REALITY URI: только `vless-direct-moria.uri`. На Play2Go `narsil` и `bree` VLESS отключён, профили удалены.

Каскадные, только через `moria`:

- Mieru JSON: `mieru-cascade-moria-narsil.json`, `mieru-cascade-moria-bree.json`.
- Hysteria 2 URI: `hy2-cascade-moria-{narsil,bree}.uri`.
- AmneziaWG `.conf`: `awg-cascade-moria-{narsil,bree}.conf`.

Имена файлов и ожидаемый exit перечислены также в `~/.config/avari/cluster-v2/profiles-manifest.json` вместе с SHA-256 файлов. Манифест не содержит паролей, ключей или UUID.

## Как импортировать

- **AvariGate macOS:** «Профили» → импорт файла или вставка URI/JSON; AWG импортируется как `.conf`.
- **Avari Android:** импорт из файла/буфера; для URI и `.conf` используется системный выбор файла.
- **Mieru JSON** содержит `server`, `server_port`, `transport`, `username`, `password`.
- **Hysteria 2 URI** имеет вид `hy2://…` с `sni` и доверенным сертификатом Let's Encrypt; `insecure` не используется.
- **VLESS URI** содержит UUID, Reality public key, shortId, SNI `www.github.com`, flow `xtls-rprx-vision`, fingerprint `chrome`.
- **AWG** — полноценный конфиг AmneziaWG 3.1 с обфускацией; один профиль рассчитан на одно активное подключение (peer привязан к endpoint).

Каскадные профили не раскрывают exit: для устройства это обычный профиль `moria` на отдельном порту. Прямые и каскадные профили можно держать на устройстве одновременно и переключать вручную.
