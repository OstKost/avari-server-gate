---
type: "Playbook"
title: "Изменение SQLite"
status: stable
generated: { by: "process:codex", at: "2026-12-28T20:20:11Z" }
verified: { by: "process:codex", at: "2026-12-29T16:44:00Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/control-plane/README.md"
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/docs/OPERATIONS.md"
---
# Изменение SQLite

Добавь следующий SQL-файл в `control-plane/migrations` и не меняй применённые файлы. Миграции должны быть аддитивными: `0015_availability.sql` создаёт `availability_history`, `0016_user_availability_notifications.sql` добавляет таблицы событий/уведомлений/отзывов/настроек, `0017_availability_history_index.sql` добавляет индекс `(audience, slot)`, `0017_node_probe_tcp_ports.sql` добавляет `nodes.probe_tcp_ports_json` (NULL — глобальный fallback, `[]` — TCP-пробы отключены), `0018_access_groups.sql` создаёт таблицы групп доступа и заполняет «Базовый доступ»/«Эксклюзивный доступ» из существующих пользователей и серверов. Идемпотентность повторного `Migrate` обеспечивает фреймворк через `schema_migrations`, который пропускает применённые версии; сами SQL-файлы не обязаны быть повторно исполняемыми (в `0015_availability.sql` обычный `CREATE TABLE` без `IF NOT EXISTS`). Проверь создание пустой БД, обновление предыдущей версии с данными и повторный запуск. Перед откатом убедись, что старый бинарник работает с новой схемой; порядок обновления CP→Gate и откат описаны в `docs/OPERATIONS.md`. Не редактируй применённые миграции и не откатывай их вручную.

Канонический упорядоченный список миграций в `control-plane/README.md` находится между маркерами `<!-- migrations:start -->` и `<!-- migrations:end -->` и должен точно совпадать с `control-plane/migrations` по составу и порядку (сейчас по 0018 включительно); missing, extra, duplicates и перестановка ловятся даже при упоминании имени в тексте. `docs/APP_MAP_SERVER.md` должен содержать актуальную последнюю миграцию. Соответствие проверяет `make check-repo` (`scripts/sync_version.py --check`, `scripts/check_repo`).

См. [Control Plane](../components/control-plane.md), [Матрица изменений](../development/checks.md).
