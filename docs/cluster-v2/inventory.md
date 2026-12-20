# Инвентаризация

Дата работ: 2026-12-20. SSH-доступ под `root` по ключу.

| Узел | ОС | Ядро после установки AWG | RAM | Диск `/` | DNS A |
|---|---|---|---|---|---|
| moria | Ubuntu 26.04 LTS | 7.0.0-48-generic | 3.8 GiB | 40 GiB | 62.173.150.20 |
| narsil | Ubuntu 26.04.1 LTS | 7.0.0-48-generic | 1.9 GiB | 79 GiB | 48.102.170.106 |
| bree | Ubuntu 26.04 LTS | 7.0.0-48-generic | 3.8 GiB | 45 GiB | 31.76.11.189 |
| fangorn | Ubuntu 24.04.4 LTS | 6.8.0-100-generic | 3.8 GiB | 116 GiB | 13.143.234.80 |
| angmar | Ubuntu 24.04.4 LTS | 6.8.0-100-generic | 1.9 GiB | 96 GiB | 179.253.183.133 |

## Исходное состояние

- `moria` и `bree`: только SSH и базовые службы, протоколы не установлены.
- `narsil`: ранее уже были установлены Gate 1.1.5, Mieru 3.38.0, Hysteria 2.14.1, Xray 26.11.9 и AmneziaWG, работали UFW/Fail2Ban, существовали профили в `/root/avari-profiles`. По решению пользователя узел пересоздан начисто.
- `fangorn`: чистая Ubuntu 24.04, установлены Gate, Mieru, Hysteria 2, Xray, AmneziaWG и nginx не устанавливался (VLESS разрешён).
- `angmar`: Ubuntu 24.04 с ранее установленным AmneziaWG и тестовым Gate; конфигурация перезаписана под cluster-v2, старые файлы сохранены в `/root/angmar-before-cluster-*.tar.gz`.

Перед очисткой `narsil` снят архив конфигураций, ключей, профилей, UFW и systemd-юнитов в `~/.config/avari/cluster-v2/backups/` (права 0600). Архив проверен чтением и в рабочий стенд не возвращался.

## Закреплённые версии

| Компонент | Версия | Источник |
|---|---|---|
| Mieru (`mita`) | 3.38.0 | официальный deb, SHA-256 `5170555a...e59a` |
| Hysteria 2 | 2.14.1 | HyNetworks release `app/v2.14.1` |
| Xray-core | 25.10.15 | Xray release `v25.10.15` |
| mbox / sing-box | 1.14.3 | сборка проекта `core/dist/sing-box-x86_64-unknown-linux-gnu` |
| AmneziaWG | 3.1, инструменты 3.1.20260812 | `packaging/scripts/install_amneziawg.sh` v6.3.3 |
| Avari Server Gate | 1.1.5 (4f6b12f) | текущая сборка `main`; на новых узлах установлена через `setup --no-tui` |

## Порты

Публичные прямые: `443/tcp` (VLESS + REALITY на `moria`, `fangorn`, `angmar`; HTTPS с собственным сертификатом узла на `narsil` и `bree`), `28443/tcp` Mieru, `8443/udp` Hysteria 2, `51820/udp` AmneziaWG.

Публичные клиентские порты каскадов на `moria`: `28501`–`28504/tcp`, `8451`–`8454/udp`; AWG использует общий `51820/udp`. Служебные порты exit `28621/tcp`, `8461/udp`, `51821/udp` открыты только с `moria`; для `fangorn` дополнительно разрешён `bree` как relay для служебного трафика. Служебные туннели Entry → Exit имеют MTU 1400.

Служебные порты exit, доступные только с `62.173.150.20`: `28621/tcp`, `8461/udp`, `51821/udp`.

Gate слушает только `127.0.0.1:9081`; пароль/токен Gate хранится на узле в `/etc/avari-server-gate/token` с правами 0600.
