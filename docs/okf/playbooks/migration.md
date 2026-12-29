---
type: "Playbook"
title: "Изменение SQLite"
status: draft
generated: { by: "process:codex", at: "2026-12-28T20:20:11Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/control-plane/README.md"
---
# Изменение SQLite

Добавь следующий SQL-файл в `control-plane/migrations` и не меняй применённые файлы. Проверь создание пустой БД, обновление предыдущей версии с данными и повторный запуск. Перед откатом убедись, что старый бинарник работает с новой схемой.

Канонический упорядоченный список миграций в `control-plane/README.md` находится между маркерами `<!-- migrations:start -->` и `<!-- migrations:end -->` и должен точно совпадать с `control-plane/migrations` по составу и порядку (сейчас по 0017 включительно); missing, extra, duplicates и перестановка ловятся даже при упоминании имени в тексте. `docs/APP_MAP_SERVER.md` должен содержать актуальную последнюю миграцию. Соответствие проверяет `make check-repo` (`scripts/sync_version.py --check`, `scripts/check_repo`).

См. [Control Plane](../components/control-plane.md).
