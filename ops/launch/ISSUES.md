# Журнал проблем развёртывания

## #1. Rivendell недоступен по SSH; Isengard подключён

- **Дата:** 2026-12-24
- **Статус:** частично исправлено. Isengard (203.0.113.17) доступен по SSH и развёрнут 2026-12-24: preflight пройден (Debian 13, `x86_64`, интерфейс `eth0`, IPv6 не настроен, UFW неактивен), выполнен `deploy.sh` (`base` → `awg` → `render` → `finalize`). Все сервисы (`avari-server-gate`, `mita`, `avari-hysteria-direct`, `avari-hysteria-service`, `awg-quick@awg0`, `awg-quick@awg1`, `avari-nftables`, `nginx`) активны и переживают перезагрузку; порты `443/tcp`, `51820/udp`, `51821/udp`, `28443/tcp`, `28621/tcp`, `8443/udp`, `8461/udp` слушаются; `https://isengard.avari.dev/` отвечает `200` с валидным сертификатом Let's Encrypt. Rivendell (203.0.113.16) по-прежнему недоступен по SSH (`Connection timed out during banner exchange`), поэтому каскад/split с entry Rivendell ещё не проверены.
- **Симптом:** `ssh -o BatchMode=yes root@203.0.113.16` и `root@203.0.113.17` завершались ошибкой подключения; ключей в `known_hosts` нет, `ssh-keyscan` ответа не получает.
- **Причина:** по сообщению владельца, оба сервера были ещё в процессе установки. На Isengard установка завершена; Rivendell всё ещё недоступен.
- **План исправления:** после готовности Rivendell добавить SSH-ключ в `known_hosts`, провести preflight, выполнить `deploy.sh` для entry Rivendell и приёмочные тесты каскада/split. Для Isengard осталось проверить каскад после подъёма Rivendell; заодно в `catalog.json` исправлен `wan` Isengard с `ens3` на фактический `eth0`.
- **Влияние:** Isengard настроен как exit (direct + cascade-сервисы). Блокирована только настройка Rivendell и сквозные тесты каскада/split; остальные узлы (Bree, Narsil, Angmar, Mithlond) не затронуты.
- **Проверка 2026-12-25 16:45 MSK:** Rivendell всё ещё недоступен. ICMP с `moria` (203.0.113.10) — 100% потерь; TCP 22/80/443 с `moria`, `bree`, `isengard`, `narsil`, `angmar`, `mithlond` — timeout. Остальные 7 узлов запуска живы: SSH, сервисы, слушатели и HTTPS 200 отвечают штатно (на `angmar`/`dolguldur` остаётся прежний failed `exim4.service`, к запуску не относится). Развёртывание Direct + Cascade Entry на Rivendell не выполнялось.

## #2. awg-quick@awg0 не стартует после установки AmneziaWG (нет iptables)

- **Дата:** 2026-12-24
- **Узел:** Narsil (проверено первым; ожидается на остальных узлах при той же установке)
- **Симптом:** установщик v6.3.3 с `--no-tweaks` устанавливает модуль и инструменты, но шаг 7 падает: `awg-quick: line 295: iptables: command not found`, сервис `awg-quick@awg0.service` в состоянии failed.
- **Причина:** при `--no-tweaks` установщик не ставит пакет `iptables`, а сгенерированный им `awg0.conf` содержит PostUp/PostDown с вызовами `iptables`; в базовой установке bootstrap был только `nftables`.
- **План исправления:** добавить `iptables` в `bootstrap_base.sh`; на уже подготовленных узлах установить пакет `iptables`, перезапустить/возобновить установщик для завершения шага 7, затем заменить `awg0.conf` на отрендеренный конфиг без iptables-хуков и перезапустить `awg-quick@awg0`. Отдельно проверить отсутствие включённого UFW (UFW не настраиваем).
- **Статус:** исправлено. `iptables` добавлен в `bootstrap_base.sh` и установлен на Bree/Narsil/Angmar/Mithlond; установщик AWG завершён на всех 4 узлах, `awg-quick@awg0` активен, AWG direct проверен через отдельный netns.

## #3. Hysteria 2 не может прочитать конфиг: permission denied

- **Дата:** 2026-12-24
- **Узел:** Narsil (проявилось при первом применении рендера)
- **Симптом:** `avari-hysteria-direct.service` в цикле падает: `failed to read server config {"error": "open /etc/avari-cascade/hysteria/direct.yaml: permission denied"}`; порт `8443/udp` не слушается.
- **Причина:** в `apply_node.sh` родительский каталог `/etc/avari-cascade` был выставлен `0750 root:root`, поэтому сервисные пользователи (`hysteria`, `avari-hsvc`, `avari-hc`, `avari-egress`) не могли пройти к своим файлам, хотя сами файлы имели группу `avari-cert`.
- **План исправления:** сделать `/etc/avari-cascade` `0755 root:root`; подкаталоги с ключами/конфигами (`tls`, `hysteria`) — `0750 root:avari-cert`, `egress` — владелец `avari-egress`, `mieru-cascade` — владелец `avari-mc`; повторить применение на Narsil и проверить слушатели `8443/udp`.
- **Статус:** исправлено. В `apply_node.sh` добавлены явные `chmod 0755` для родительских каталогов; после повторного применения Hysteria слушает `8443/udp`, переживает перезагрузку Narsil.

## #4. Установка acme.sh на Bree прервалась ошибкой TLS

- **Дата:** 2026-12-24
- **Узел:** Bree
- **Симптом:** `setup_https_stub.sh` при первом получении сертификата: `curl: (35) ... Download error`, затем `/root/.acme.sh/acme.sh: No such file or directory`. Сертификат и nginx не настроены; остальные сервисы применены.
- **Причина:** установщик `get.acme.sh` скачивает архив с GitHub и оборвался на TLS-соединении (вероятно, кратковременный сбой/ограничение сети Play2Go); `curl ... | sh` без `pipefail` не прервал скрипт.
- **План исправления:** сделать установку acme.sh устойчивой (повторы загрузки, проверка наличия файла); повторить `setup_https_stub.sh` на Bree и убедиться, что `443/tcp` отвечает валидным сертификатом.
- **Статус:** исправлено. Установка acme.sh переведена на загрузку с повторами; сертификат Bree выпущен, nginx отвечает `200` на `https://bree.avari.dev/`, переживает перезагрузку.

## #5. Gate `/v1/status` не видит кастомные Hysteria 2 сервисы

- **Дата:** 2026-12-24
- **Узлы:** Narsil и остальные (архитектурное замечание, не блокирует трафик)
- **Симптом:** `GET /v1/status` сообщает `hysteria.systemd_active: false`, `has_cert: false`, `configured: false`, хотя `avari-hysteria-direct.service` и `avari-hysteria-service.service` активны и Hysteria 2 реально проксирует трафик.
- **Причина:** Gate ищет стандартные пути `/etc/hysteria/config.yaml` и unit `hysteria-server.service`, а launch-схема использует `/etc/avari-cascade/hysteria/*.yaml` и отдельные unit `avari-hysteria-*`, чтобы не смешивать direct и cascade service.
- **План исправления:** на этапе Control Plane либо перевести Hysteria на стандартные пути/unit с per-user HTTP auth, либо расширить Gate поддержкой нескольких Hysteria-профилей/путей. До этого фактическая проверка Hysteria выполняется через systemd и реальным подключением.
- **Влияние:** статус Hysteria в TUI/API Gate неточен; трафик и профили не затронуты.

## #6. Mirkwood добавлен как Entry Node; исправлены дефекты managed Mieru/Hysteria

- **Дата:** 2026-12-26
- **Узел:** Mirkwood (`203.0.113.15`, `mirkwood.avari.dev`, Debian 13, planethost)
- **Статус:** выполнено.
- **Развёртывание:** `deploy.sh base` → `deploy.sh awg` (установщик AmneziaWG с `--no-tweaks` перезагрузил узел трижды, затем завершился) → `render` → `finalize`. Настроены Direct и Cascade Entry для AWG, Hysteria 2 и Mieru; получен Let's Encrypt сертификат, `avari-server-gate`, `mita`, `avari-hysteria-*`, `avari-mieru-cascade`, `awg-quick@awg0`, `awg-quick@awg-bree`, `awg-quick@awg-isengard`, egress-сервисы, nftables/routing/ru-list и nginx включены и пережили перезагрузку. Узел добавлен в `ops/launch/catalog.json` и `~/.config/avari/launch/secrets.json` как primary Entry.
- **Cascade:** на Gate Mirkwood настроены пулы Exit `bree` (priority 1) и `isengard` (priority 2) с health/split policy по умолчанию. Пробы Gate: `bree` unhealthy (недоступен по сети с Mirkwood), `isengard` healthy; активный Exit для всех трёх протоколов — `isengard`. Реальными клиентами с Moria проверено: Mieru (JSON) → `api.ipify.org` = `203.0.113.17`, Hysteria 2 (YAML/URI) → `203.0.113.17`, AmneziaWG (изолированный netns, handshake + HTTPS) → `203.0.113.17`. Временные тестовые credentials отозваны.
- **Исправление №1 (`ops/launch/render_configs.py`):** `avari-ru-list-load` падал на `tempfile.mkstemp(..., mode=0o600)` (неподдерживаемый аргумент); исправлено, `avari-ru-list.service` загружает RU-список, после перезагрузки сервисы стартуют.
- **Исправление №2 (`internal/service/credential_adapters.go`):** managed Mieru-инстанс с пустым конфигом после `mita replace config` оставался в статусе `STOPPED`; адаптер теперь вызывает идемпотентный `mita start` с откатом. Проверено: первое создание direct/cascade Mieru credential поднимает слушатели `28443/tcp` и `28500/tcp`.
- **Исправление №3 (`internal/transport/http/hysteria_auth.go`):** loopback auth для Hysteria 2 возвращал `{"id": ...}` без обязательного `{"ok": true}`, из-за чего Hysteria 2.14.1 отвечал `404 authentication failed`; исправлено, cascade Hysteria 2 проверен реальным клиентом.
- **Control Plane / приложение:** в CP добавлены и засижены узлы `mirkwood` (RU, Entry + Direct, capacities/split) и `isengard` (DE, Direct + Cascade Exit); SSH-ключи, host-key pins и токены Gate разложены. CP health: оба healthy; `cascade_states` active на Isengard для всех протоколов. Публичная топология показывает Entry `Mirkwood`, активный Exit `Isengard`, degraded `SINGLE_EXIT_NO_RESERVE` (Bree недоступен). В web/mock, лендинге, design-system и server-art добавлен Mirkwood.
- **Ограничение:** существующие cascade Exit (Bree/Isengard) были настроены под сервисные credentials и туннельные ключи Rivendell (`svc-rivendell`, `awg_upstream` Rivendell). Mirkwood временно использует ту же service-tunnel identity, поскольку Rivendell не развёрнут и недоступен; при вводе Rivendell как secondary нужно выделить ему отдельные service credentials и AWG peers/интерфейсы на Exit. Bree (Play2Go) недоступен по SSH из Moria и по служебным портам (`28621/tcp`, `8461/udp`, `51821/udp`) с Mirkwood — поэтому здоровый Exit только Isengard. Rivendell по-прежнему недоступен (SSH/все порты timeout).
