# Avari Server Gate

Gate управляет сервисами на узле. Control Plane (CP) хранит пользовательское состояние и доставляет операции. Web, Telegram и MCP обращаются к CP.

Перед изменением архитектуры прочитай [индекс OKF](docs/okf/index.md) и связанные концепты. Проверь выводы по коду, тестам и OpenAPI. После изменения обнови затронутые концепты и [журнал знаний](docs/okf/log.md).

## Проверки

Из корня запускай `make check`. Для диагностики используй отдельные команды.

- В корне, `control-plane/` и `mcp/` по отдельности выполни `go test -race -count=1 ./...` и `go vet ./...`. Корневой Go-модуль не охватывает вложенные.
- Форматирование всех Go-модулей проверяй через `make fmt-check` (ошибка запуска gofmt или ненулевой код тоже должны ронять проверку; исправляй `make fmt`).
- В `web/` выполни `npm ci && npm run typecheck && npm test && npm run build`.
- В корне выполни `python3 scripts/check_docs.py`, `python3 scripts/check_no_secrets.py`, `make check-okf`, `make check-repo`. `make sync-version` детерминированно обновляет сгенерированные `internal/buildinfo/version.go` в каждом Go-модуле и версии `web/package.json`/lock из `VERSION`; `check-repo` запускает `scripts/sync_version.py --check`, проверяет инициализацию версий из `buildinfo.Default`, `-ldflags` Makefile и канонический упорядоченный список миграций в `control-plane/README.md` (missing/extra/duplicates/order) плюс последнюю миграцию в `docs/APP_MAP_SERVER.md`.
- Проверь установщик через `bash -n packaging/scripts/install_amneziawg.sh && scripts/awg-installer/test_reproducible.sh`.
- Сверяй матрицу CI `.github/workflows/ci.yml`: отдельные jobs Gate, CP, MCP, Web, Docs/Secrets с кешами Go/npm и нужными версиями инструментов; не ослабляй проверки.
- Проверь `git diff --check`, состав изменений и [регрессионную базу](docs/plans/3.6.0-test-baseline.md). Для дефекта сначала воспроизведи падение теста. Новые проверки сопровождай негативными сценариями (red→green), без skip. Проверки с root, VM или реальными узлами требуют отдельного согласования.

## Инварианты

- Gate слушает loopback. CP проверяет ключ хоста SSH. Не открывай внутренний agent API наружу. Разделяй bearer Gate, сессию пользователя, токен MCP и HMAC бота.
- Секреты выдавай отдельной операцией с `Cache-Control: no-store`. Исключи их из списков, журналов, аудита, аргументов команд и фикстур. Не читай локальные заметки с реквизитами.
- Gate владеет конфигами узла. Сохраняй права, резервную копию и возможность восстановления. Учитывай совместный доступ legacy и credential.
- Не меняй применённые миграции. Сохраняй идемпотентность, lease и обработку потерянного ответа. Не редактируй сгенерированные клиенты вручную.
- Единая версия проекта хранится в `VERSION`. `make sync-version` обновляет из неё сгенерированные файлы `internal/buildinfo/version.go` в каждом Go-модуле и `web/package.json`/lock; Makefile передаёт версию через `-X` во все Go-команды Gate, CP, MCP (включая внутренние `serverVersion` и `clientVersion`), bot и probe. Значения по умолчанию для прямого `go run` берутся из сгенерированного `buildinfo.Default` и проверяются `make check-repo`.
- Не публикуй артефакты и не меняй реальные узлы без явного разрешения.

## Канонические документы

[Карта модулей](docs/APP_MAP_SERVER.md) · [Протоколы](docs/PROTOCOLS.md) · [Контракты](docs/API.md) · [Эксплуатация](docs/OPERATIONS.md) · [CP](control-plane/README.md) · [Web](web/README.md) · [Навигация](docs/README.md)
