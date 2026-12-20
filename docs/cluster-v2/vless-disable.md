# Отключение VLESS + REALITY на Play2Go

Дата: 2026-12-20. Область: узлы Play2Go из кластера — `bree` (31.76.11.189) и `narsil` (48.102.170.106); `moria` принадлежит planetahost и VLESS сохраняет. Пользователь подтвердил состав списка Play2Go: bree и narsil. Дополнительных узлов Play2Go в кластере нет.

## Проверка до отключения

- `bree`, действующий профиль `vless-direct-bree.uri`: успешное внешнее подключение, egress `31.76.11.189`. Повторный прогон показал нестабильность выхода через заимствованный SNI, поэтому решение об отключении не зависело от повторного результата.
- `narsil`, действующий профиль `vless-direct-narsil.uri`: PASS, egress `48.102.170.106`.
- До удаления TCP/443 на bree предъявлял сертификат `CN=github.com` (Sectigo), то есть маскировался под чужой домен. Это подтверждено `openssl s_client -servername www.github.com`.

Сырые записи: [bree-vless-before-disable.txt](evidence/bree-vless-before-disable.txt).

## Каталог Avari Keys

Через административный API `GET /api/v1/admin/nodes` на действующем Master получены 7 зарегистрированных узлов: adminvps.ru, ihor-hosting.ru, firstbyte.ru, freakhosting.com, vdsina.com, vdsina.ru. Узлов Play2Go среди зарегистрированных нет, в том числе bree и narsil. Поэтому операции `PUT /api/v1/admin/nodes/{id}` с `has_vless=false` не требовались; каталог уже не выдаёт VLESS для этих узлов, поскольку их в нём нет. Если Play2Go-узлы будут зарегистрированы позже, им должно выставляться `has_vless=false` через административный API.

## Изменения на серверах

На `bree` и `narsil`:

- остановлен и отключён `xray.service`;
- удалены `/etc/systemd/system/xray.service`, `/etc/xray`, бинарник `/usr/local/bin/xray`, каталог ресурсов `/usr/local/share/xray`, системный пользователь и группа `xray`;
- удалено правило UFW `443/tcp`; других слушателей Xray не было, поэтому удаление полное;
- остальные протоколы, NAT/forwarding, каскады и UFW-правила сначала не менялись.

Промежуточная проверка сразу после удаления: `ss -lntp` на обоих узлах не показывал слушателя TCP/443, TLS ClientHello с внешнего узла moria не получал сертификат (таймаут, без fallback на github.com); старые VLESS-профили bree и narsil завершались ошибкой/таймаутом. См. [old-vless-after-disable.txt](evidence/old-vless-after-disable.txt).

## Перепроверка хостинга и устранение отметки

Play2Go сообщил, что на TCP/443 обнаруживался TLS-сертификат стороннего домена (маскировка REALITY), а после удаления Xray порт `31.76.11.189:443` не отвечает. По правилам хостинга неработающий/закрытый порт не считается устранением: отметка сохраняется, пока сервер не предъявит легитимный TLS на своём домене.

На `bree` и `narsil` установлен `nginx 1.28.3` и включён HTTPS только на TCP/443 с уже имеющимися доверенными сертификатами узлов из `/etc/cv2/tls/<node>/`. Отдаётся статическая страница `200 OK` без доступа к служебным данным. Правило UFW `443/tcp` возвращено, стандартный сайт nginx отключён. Xray, его конфиг, бинарник, юнит и пользователь по-прежнему отсутствуют. Воспроизводимый шаг — `ops/cluster-v2/setup_https_status.sh <node> <domain>`.

Финальная проверка:

- `bree:443` с внешнего хоста предъявляет `CN=bree.avari.dev` (Let's Encrypt), в том числе при чужом SNI `github.com`; `narsil:443` — `CN=narsil.avari.dev` (ZeroSSL). Сертификата чужого домена нет.
- `https://bree.avari.dev/` и `https://narsil.avari.dev/` отвечают `200 OK` с проверкой цепочки.
- Старые VLESS-профили `bree` и `narsil` (прежние UUID/REALITY-ключ/SNI) не подключаются (rc=97).
- Mieru и Hysteria 2 (все прямые и каскадные профили), VLESS moria и AWG (прямой bree + каскад moria → bree) повторно прошли внешнюю проверку; `verify_catalog.py` — PASS.

Сырые обезличенные выводы: [play2go-https-443.txt](evidence/play2go-https-443.txt).

## Конфигурация развёртывания и профили

- `ops/cluster-v2/catalog.json`: `bree.has_vless=false`, `narsil.has_vless=false`, `moria.has_vless=true`.
- `render_configs.py` не создаёт Xray-конфиг и systemd-юнит для узлов с `has_vless=false`.
- `bootstrap_base.sh` и `setup_user_common.sh` не устанавливают Xray и не создают пользователя `xray` без `HAS_VLESS=1`.
- `generate_profiles.py` не создаёт VLESS-профиль и запись манифеста для Play2Go.
- После повторной генерации в `profiles/` остался только `vless-direct-moria.uri`; всего профилей 16.
- `verify_catalog.py`: PASS — каталог, render и профили согласованы; повторная генерация не возвращает VLESS для Play2Go.

## Приёмка после изменений

- VLESS на bree и narsil отсутствует, старые профили не работают; TCP/443 отвечает легитимным HTTPS с собственным доверенным сертификатом узла, сертификат чужого домена не предъявляется.
- VLESS moria продолжает работать и возвращает `62.173.150.20`.
- Mieru (прямые moria/bree/narsil и каскады через bree/narsil) — PASS, egress совпадает.
- Hysteria 2 (прямые и каскады через bree/narsil) — PASS; TLS проверяется клиентом без `insecure`, сертификаты на домены узлов: Let's Encrypt для bree, ZeroSSL для narsil. См. [hy2-cert-after-vless-disable.txt](evidence/hy2-cert-after-vless-disable.txt).
- AmneziaWG: прямой bree и каскад moria→bree — PASS, egress bree. См. [play2go-https-443.txt](evidence/play2go-https-443.txt) (повторный прогон после HTTPS-исправления) и [awg-after-vless-disable.txt](evidence/awg-after-vless-disable.txt).
- Mieru и AmneziaWG не используют TLS, поэтому предъявление TLS-сертификата для них не ожидается и не проверяется.
