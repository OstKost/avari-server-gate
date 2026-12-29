---
type: "Invariant"
title: "Владение файлами Gate"
status: stable
generated: { by: "process:codex", at: "2026-12-28T20:20:11Z" }
verified: { by: "process:codex", at: "2026-12-30T00:30:00Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/docs/OPERATIONS.md"
---
# Владение файлами Gate

Состояние credentials и каскадов хранится раздельно в credentials.json и cascades.json. Каскадное состояние не должно содержать секретов. Для mita учитывай также server.conf.pb. Все in-process писатели `/etc/mita/server_config.json`, `/etc/amnezia/amneziawg/awg0.conf`, credential/cascade state (`internal/credential`, `internal/cascade`) и operation-lock проходят через `internal/platform/lock` по каноническому пути файла: in-process семафор плюс flock на `<canonical>.lock` (или явный lock-файл) с режимом 0600. Legacy- и credential-мутации одного конфига сериализуются, включая алиасы путей и отдельные процессы CLI/демона. Установка AmneziaWG безопасно создаёт/проверяет родительский каталог конфига и удерживает canonical lock на весь запуск installer и проверку, поэтому конкурентные legacy/credential писатели `awg0.conf` ждут завершения установки; отдельный install lock/state сериализует сами установки.

Атомарная запись с сохранением прав/владельца, backup/restore и общий exec/systemd вынесены в `internal/platform/sys`. Для существующего файла сохраняются mode (включая `0000`) и uid/gid; новые systemd-юниты Hysteria/VLESS и VLESS drop-in `90-avari.conf` получают `0644`, а state-файлы (credentials, cascades, usage, install/migration state) по-прежнему принудительно `0600`. Явно заданный forced mode без owner сохраняет существующего владельца; при ошибке chown/записи оригинал остаётся неизменным. `FileOps` можно внедрять для проверки owner без привилегий. Ошибка записи или применения восстанавливает прежние байты, права и владельца; lock освобождается при ошибке и отмене ожидания. Для direct-протоколов: Qeli остаётся владельцем `users.conf`, а Gate читает токен `/etc/avari-server-gate/qeli-api.token` и меняет пользователей только через Qeli integration API; TrustTunnel-адаптер единолично пишет `/etc/avari-trusttunnel/credentials.toml` (`0600`) через атомарную запись платформенного пакета, сохраняя чужих клиентов, и при ошибке рестарта восстанавливает прежний файл целиком. Новые писатели не должны добавлять собственные flock или временные rename в обход платформенных пакетов. Сохраняемое исключение — внутренний `writeMigrationBackup` в `internal/protocol/vless/vless_migration_journal.go`: ему нужна частичная запись и fault-injection между стадиями; он использует платформенные примитивы там, где это совместимо с проверкой сбоя.

Резервная копия Mieru создаётся с правами `0600` без перезаписи существующего файла. Исходный режим, включая `0000`, и признак известного владельца хранятся отдельно. При восстановлении `0:0` считается допустимым владельцем. Для чтения оригинала и копии проверяются тип файла и его идентичность после открытия без перехода по ссылке. Для создания копии процессу нужен доступ на чтение оригинала.

См. [Gate и TUI](../components/gate.md).
