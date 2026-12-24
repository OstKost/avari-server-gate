# Бэкапы и восстановление Control Plane

## Что входит в бэкап
- `cp.db` (консистентная копия через `sqlite3 .backup`, проверка `PRAGMA integrity_check`);
- несекретный `config.yaml` (если есть).

## Что НЕ входит в бэкап
- `master.key` (мастер-ключ шифрования токенов Gate) — хранится отдельно от архива;
- `jwt.key`, SSH-ключи `/etc/avari-control-plane/ssh/*`, токены Gate, Telegram bot token;
- клиентские секреты профилей: CP их не хранит (только на Gate узлов).

## Первичная настройка (на Moria, вне репозитория)
1. Сгенерировать ключ `age` НЕ на Moria или хранить приватный ключ отдельно от архива:
   `age-keygen -o avari-cp-backup.key` (0600). Публичный ключ (`age1...`) положить
   на Moria в `/etc/avari-control-plane/backup.age.pub` (0644).
2. Приватный ключ хранить офлайн/в защищённом месте; в репозиторий и на Moria рядом с архивами не класть.
3. Установить скрипты (`ops/backup/backup.sh`, `restore.sh`) в `/usr/local/lib/avari-control-plane/backup/` (0750),
   cron/systemd timer от пользователя `avari-control-plane` (ежедневно), лог без секретов.
4. Мастер-ключ `master.key` забэкапить отдельной процедурой в другом защищённом хранилище.

## Восстановление
1. Скопировать архив `avari-cp-*.tar.gz.age` и `.sha256` в `/var/lib/avari-control-plane/backups/`.
2. Проверка без применения:
   `AVARI_CP_AGE_IDENTITY_FILE=/path/to/avari-cp-backup.key restore.sh <archive>`
3. Применение (остановит сервис, сохранит текущую БД как `.pre-restore.<stamp>`, запустит сервис;
   миграции встроены в бинарь и применяются при старте):
   `AVARI_CP_AGE_IDENTITY_FILE=/path/to/avari-cp-backup.key restore.sh <archive> --apply`
4. Убедиться, что `master.key` на месте (восстанавливается отдельно); без него CP не расшифрует токены Gate.
5. Проверить `https://cp.avari.dev/healthz` и `/readyz`.

Примеры не содержат реальных ключей/путей к ним; все значения — заполнители.
