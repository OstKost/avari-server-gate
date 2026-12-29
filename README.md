# Avari Server Gate

Серверная часть Avari Keys: управляющий демон Gate для VPN-протоколов на узлах, Control Plane, Telegram-бот, MCP-шлюз и web-кабинет. Проект рассчитан на Ubuntu 24.04 и Debian 13 x86_64 с systemd; Gate API слушает только loopback, а Control Plane публикуется через nginx с TLS.

> **Навигация по документации:** [`docs/README.md`](docs/README.md).
>
> **Поддержка протоколов:** [`docs/PROTOCOLS.md`](docs/PROTOCOLS.md).
>
> **Эксплуатация и секреты:** [`docs/OPERATIONS.md`](docs/OPERATIONS.md).
>
> **HTTP-контракты:** [`docs/API.md`](docs/API.md).

## Компоненты

| Компонент | Путь | Назначение |
|---|---|---|
| `avari-server-gate` | `cmd/avari-server-gate`, `internal/` | Управление протоколами на узле, общий Credential API, cascade-контур, TUI |
| `avari-control-plane` | `control-plane/` | Пользователи, профили, доступность узлов, квоты, outbox, админка, Bot API, MCP API |
| `avari-server-gate-mcp` | `mcp/` | Опциональный MCP-шлюз для AI-агентов; включается флагом CP |
| `avari-bot` | `cmd/avari-bot`, `internal/telegrambot/` | Telegram-бот Avari Keys |
| `avari-probe-sensor` | `cmd/avari-probe-sensor`, `internal/probesensor/` | Внешний probe-сенсор диагностики CP (`POST /probe`) |
| Web-кабинет | `web/` | ЛК, TMA и админский интерфейс |
| Воспроизводимые стенды | `ops/cluster-v2/`, `ops/launch/` | Лабораторное развёртывание и проверки; не production-runbook |

## Поддерживаемые протоколы

| Протокол | Direct | Cascade | Примечание |
|---|---:|---:|---|
| Mieru | да | да | Общий Credential API, `mieru_json` |
| Hysteria 2 | да | да | Общий Credential API, URI/YAML, loopback HTTP auth |
| AmneziaWG | да | да | Общий Credential API, `awg_conf`, пулы адресов |
| Qeli | да | нет | Общий Credential API, `qeli_uri`, управление через Qeli integration API |
| TrustTunnel | да | нет | Общий Credential API, `trusttunnel_uri`/`trusttunnel_toml`, Gate-owned credentials + рестарт endpoint |
| VLESS + REALITY | да | нет | Отдельный API `/v1/vless/*`; пока не в профильном контуре Control Plane |

Qeli и TrustTunnel подключены только как Direct-протоколы: Cascade и серверная split-фильтрация для них не реализованы и не рекламируются. Подробности, prerequisites и ограничения — в [`docs/PROTOCOLS.md`](docs/PROTOCOLS.md) и [`docs/OPERATIONS.md`](docs/OPERATIONS.md); история решения — в [`docs/archive/plans/qeli-trusttunnel.md`](docs/archive/plans/qeli-trusttunnel.md).

## Сборка и проверки

```bash
# Gate
make build            # нативный бинарник dist/avari-server-gate
make package          # linux/amd64 tar.gz + systemd unit
make test             # go test -race -count=1 ./...
make vet

# Все Go-команды с версией из VERSION
make sync-version     # обновить сгенерированные версии и web package/lock из VERSION
make build-all        # Gate, CP, MCP, bot, probe
make release-build    # все шесть linux/amd64 артефактов + version-манифест, локально без публикации
make fmt-check        # проверка форматирования всех модулей (ошибка gofmt роняет проверку)

# Control Plane
make cp-build
cd control-plane && go test -race -count=1 ./... && go vet ./...

# MCP-шлюз (опционально)
make mcp-build
make mcp-test
make mcp-vet

# Документация и согласованность репозитория
python3 scripts/check_docs.py
make check-repo
```

Версия проекта (**3.7.0**) хранится в `VERSION`. `make sync-version` детерминированно обновляет сгенерированные файлы `internal/buildinfo/version.go` в каждом Go-модуле и версии в `web/package.json`/`package-lock.json`; Makefile передаёт её в Go-команды через `-X`, а `make check-repo` проверяет дрейф и значения по умолчанию для `go run`. Совместимый ассет Gate собирается через `make package`; полная локальная сборка всех шести компонентов (Gate, CP, MCP, bot, probe-sensor, web) и version-манифеста `latest-avari-server-gate.json` без публикации и без обращения к GitHub — `make release-build TAG=v3.7.0 REPO=<owner>/<repo>` (версия берётся из `VERSION`; переданные `VERSION`/`TAG` обязаны точно совпадать с корневым `VERSION` и `vX.Y.Z`). CI-релиз `.github/workflows/release.yml` запускается только тегом `v*`, до `make` проверяет точное равенство тега `v$(cat VERSION)`, не переопределяет `VERSION` из тега, затем выполняет полный `make check`, `make release-build` и публикует все шесть архивов и манифест. Обновление CP→Gate и откат описаны в [`docs/OPERATIONS.md`](docs/OPERATIONS.md).

## Быстрый старт Gate

Установка под root создаёт `/usr/local/bin/avari-server-gate`, токен `/etc/avari-server-gate/token` (`0600`), systemd-юнит и запускает TUI:

```bash
sudo ./avari-server-gate setup
sudo ./avari-server-gate setup --no-tui   # без интерактивного TUI
sudo asg                               # открыть TUI после установки
```

Флаги `setup`: `--no-tui`, `--token-file <path>`, `--config-file <path>`.

Демон API:

```bash
avari-server-gate serve --listen 127.0.0.1:9081 \
  --token-file /etc/avari-server-gate/token
```

Пользователи и экспорт через CLI:

```bash
sudo avari-server-gate add-user ivan
sudo avari-server-gate user add maria -p 'MySecretPass2026!' -o ./maria.json
sudo avari-server-gate user export ivan -p 'password'
sudo avari-server-gate user list
avari-server-gate version
```

## Безопасность и API

- Gate API: только `127.0.0.1:9081`, авторизация `Authorization: Bearer <token>`. Токен не передаётся через argv, query string или логи.
- Control Plane: только `127.0.0.1:8099` за nginx TLS; публичные cookie-эндпоинты требуют CSRF/Origin-проверки. Доступ к Gate-узлам идёт по SSH с pin host key.
- Секреты профилей не хранятся в Control Plane и не возвращаются в списках. Экспорт секрета — отдельное действие с `Cache-Control: no-store`.
- Серверные конфиги и состояния имеют одного писателя; изменения применяются с backup/rollback.

HTTP-контракты:

- Gate management API — [`api/openapi.yaml`](api/openapi.yaml)
- Общий Credential API — [`api/gate-credentials.openapi.yaml`](api/gate-credentials.openapi.yaml)
- Control Plane API — [`api/control-plane.openapi.yaml`](api/control-plane.openapi.yaml)

Границы спецификаций и правила изменения — в [`docs/API.md`](docs/API.md).

## Структура репозитория

```text
cmd/                       CLI Gate и Telegram-бота
internal/                  domain/service/transport/TUI Gate и бот
control-plane/             отдельный Go-модуль Control Plane и миграции
mcp/                       отдельный Go-модуль MCP-шлюза
api/                       OpenAPI-спецификации
docs/                      актуальная документация, OKF, ADR, планы и архив исторических отчётов/evidence
ops/                       воспроизводимые стенды и эксплуатационные материалы
packaging/                 systemd-юниты и примеры конфигов
web/                       web-кабинет, TMA и админка
```

## С чего начать

- Понять текущую поддержку протоколов и ограничения — [`docs/PROTOCOLS.md`](docs/PROTOCOLS.md).
- Разобраться в коде и потоках — [`docs/APP_MAP_SERVER.md`](docs/APP_MAP_SERVER.md).
- Развернуть или проверить сервер — [`docs/OPERATIONS.md`](docs/OPERATIONS.md) и [`control-plane/README.md`](control-plane/README.md).
- Добавить протокол — [`docs/templates/protocol-checklist.md`](docs/templates/protocol-checklist.md).
- Посмотреть исторические отчёты и стенды — [`docs/archive/`](docs/archive/README.md) (включая [`archive/cluster-release/`](docs/archive/cluster-release/) и [`archive/cluster-v2/`](docs/archive/cluster-v2/)).
- Архитектурная база и журнал изменений — [`docs/okf/index.md`](docs/okf/index.md) и [`docs/okf/log.md`](docs/okf/log.md).
