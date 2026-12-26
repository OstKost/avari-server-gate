# Fleet backup: все серверы → Bree

Полный шифрованный бэкап каждого сервера Avari (БД, профили/креды, конфиги сервисов,
TLS, systemd-юниты, web-статика). Восстановление — на другой сервер с теми же именами
и путями.

## Что бэкапится

- `/etc/avari-control-plane` (config, master.key, jwt.key, nodes.yaml, gate tokens, SSH, backup.age.pub)
- `/etc/avari-server-gate`, `/etc/avari-bot`, `/etc/avari-cascade`, `/etc/avari-vless`,
  `/etc/mita`, `/etc/amnezia`, `/etc/hysteria`, `/etc/nginx`, `/etc/letsencrypt`,
  `/etc/ssh`, `/root/.ssh`, `/etc/avari-backup`, `/etc/hostname`, `/etc/hosts`, `/etc/cron.d`
- systemd-юниты `avari-*`, `cv2-*`, `hysteria-*`, `mita*`, `amnezia*`, `xray*`
- `/var/lib/avari-server-gate` (credentials/профили), `/var/lib/avari-egress`,
  `/var/lib/avari-hsvc`, `/var/lib/mita`, `/var/lib/amnezia`
- `/var/lib/avari-control-plane/cp.db` — консистентная копия через `sqlite3 .backup`
  (старые `backups/` и WAL в архив не входят)
- `/var/www/avari-cp-web`, `/var/www/avari-node-site`

Всё шифруется `age` на публичный ключ из `/etc/avari-backup/age.pub` (тот же,
что `/etc/avari-control-plane/backup.age.pub` на Moria). Приватный identity в архив
**не входит** и на Bree не хранится.

## Архитектура

```
каждый сервер: systemd timer avari-backup.timer (03:30 UTC)
  → /usr/local/sbin/avari-backup.sh
  → /var/backups/avari-local/avari-<host>-<UTC>.tar.gz.age (+ .sha256), retention 7 дней

Bree: systemd timer avari-backup-collect.timer (04:15 UTC)
  → /usr/local/sbin/avari-backup-collect
  → ssh под ключом /etc/avari-backup/pull_ed25519 к Mithlond/Narsil/Angmar/Isengard/Entmoot/DolGuldur
    (authorized_keys с forced command avari-backup-read, только list/cat *.tar.gz.age, from=Bree IP)
  → /var/backups/avari/<host>/avari-<host>-<UTC>.tar.gz.age (+ .sha256), retention 30 дней
  → собственная копия bree берётся из /var/backups/avari-local

Moria (не имеет сетевого доступа к Bree):
  avari-backup.sh создаёт архив локально и пушит его по SSH на Mithlond
  (ключ /etc/avari-backup/relay_ed25519, forced command avari-backup-relay-store,
   authorzied_keys на Mithlond с from=Moria IP)
  → Mithlond кладёт avari-moria-*.tar.gz.age в /var/backups/avari-local
  → Bree забирает его оттуда тем же pull-механизмом
```

## Текущее состояние (2026-12-26)

- Настроены и работают таймеры: `moria`, `bree`, `mithlond`, `narsil`, `angmar`,
  `isengard`, `entmoot`, `dolguldur`. На Bree дополнительно `avari-backup-collect.timer`.
- Первый прогон выполнен; на Bree в `/var/backups/avari/<host>/` лежит по одному
  архиву для всех 8 хостов + `.sha256` (всего ~4.5 MB).
- `rivendell` (142.111.162.23) на момент настройки недоступен по SSH (network timeout),
  в список сбора не включён; при возврате доступности повторить установку на нём.
- Локальный offline-экземпляр age identity сохранён у владельца:
  `~/.config/avari-backup/age-identity` (0600). **Не копировать на Bree и в git.**

## Восстановление

```bash
# на целевом сервере (root), архив и .sha256 скопированы с Bree
install -m 0600 /path/to/age-identity /root/age-identity
/usr/local/sbin/avari-restore.sh avari-<host>-<UTC>.tar.gz.age \
  --identity /root/age-identity --check
/usr/local/sbin/avari-restore.sh avari-<host>-<UTC>.tar.gz.age \
  --identity /root/age-identity --apply
```

`--apply` останавливает известные сервисы, сохраняет старую `cp.db` как
`cp.db.pre-restore.<stamp>`, удаляет `cp.db-wal/shm`, распаковывает `rootfs/` в `/`
с сохранением владельцев/прав, делает `systemctl daemon-reload` и запускает
восстановленные основные юниты (`avari-control-plane`, `avari-server-gate-mcp`,
`avari-server-gate`, `avari-bot`, `nginx`, `mita`/hysteria при наличии unit-файлов).

## Проверка

- Публичный ключ: `/etc/avari-backup/age.pub` (на Moria также `/etc/avari-control-plane/backup.age.pub`).
- Ручной запуск: `systemctl start avari-backup.service` на сервере;
  `systemctl start avari-backup-collect.service` на Bree; результат —
  `systemctl show -p Result --value ...`, лог — `journalctl -u avari-backup`.
- Проверено: все 8 архивов на Bree имеют age-заголовок, совпадают с `.sha256`,
  расшифровываются offline-identity, `MANIFEST.json` валиден, у Moria
  `cp.db` проходит `PRAGMA integrity_check` (пользователи/профили на месте),
  `avari-restore.sh --check` проходит для moria/mithlond/bree.

## Ограничения

- Приватный age identity не в бэкапах; при его потере архивы не расшифровать.
- Bree хранит бэкапы всех серверов, включая зашифрованную копию себя; отдельной
  офлайн-копии на другом носителе пока нет (при желании можно периодически
  копировать `/var/backups/avari` на внешний носитель/второй сервер).
- Rivendell не бэкапится до восстановления SSH-доступа.
