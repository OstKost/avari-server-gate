# Карта: сервер (`avari-server-gate`)

[Документация](../README.md)

Снимок: **2026-12-20**. Перед изменением серверного кода прочитайте эту карту. После задачи обновите CLI/API, модули, TUI, команды и статус.

## Область

Go-модуль в корне репозитория: управляющий демон и TUI для `mita` 3.38.0, Hysteria 2, AmneziaWG и VLESS + Reality. Развивается в отдельном репозитории. API слушает только loopback; TUI ходит в API с Bearer-токеном.

## CLI

| Команда | Назначение |
|---|---|
| `asg` | Короткая команда для запуска TUI и подкоманд после установки |
| `avari-server-gate setup [--no-tui] [--token-file …] [--config-file …]` | Установка бинарника, токена, systemd, запуск TUI |
| `avari-server-gate serve --listen 127.0.0.1:9081 --token-file …` | HTTP API-демон |
| `avari-server-gate tui` | Bubble Tea TUI |
| `avari-server-gate user add|export|list` | Пользователи, экспорт профиля с QR и сводный мультипротокольный бандл (`--bundle`) |
| `avari-server-gate add-user <name>` | Быстрое создание пользователя |
| `avari-server-gate update …` | Самообновление (`internal/service/selfupdate.go`) |
| `avari-server-gate version` | Версия, commit, время, архитектура |

## Модули

| Путь | Ответственность |
|---|---|
| `cmd/avari-server-gate/main.go` | CLI, `setup`, `serve`, `tui`, `update`, systemd unit |
| `cmd/avari-server-gate/user_cmd.go` | `user`/`add-user`, экспорт, QR, список |
| `internal/domain/config.go` | Авторитетный конфиг `mita`, backup/rollback, ревизия SHA256, хеши паролей |
| `internal/domain/user.go` | Пользователи, TCP-порт, `ClientProfile` |
| `internal/service/admin.go` | Статус, конфиг, пользователи, сервис, экспорт |
| `internal/service/mita.go` | `mita replace config`, старт/стоп/рестарт, systemd |
| `internal/service/installer.go` | Установка официального deb 3.38.0, SHA256 |
| `internal/service/hysteria.go` | Hysteria 2: установка, конфиг, TLS, сервис, экспорт |
| `internal/service/amneziawg.go` | AmneziaWG: установка, статус, клиенты, сервис |
| `internal/service/vless.go` | VLESS + Reality: контроллер, генерация ключей Curve25519 через `crypto/ecdh`, экспорт `vless://`, закреплённая установка Xray `v26.11.9` и проверка версии по матрице (`v26.11.9`, legacy `v25.10.15` для non-PQ целей) |
| `internal/service/logs.go` | `journalctl` с редакцией секретов |
| `internal/service/selfupdate.go` | Проверка, скачивание, проверка hash, backup, restart/rollback |
| `internal/transport/http/server.go` | Маршруты, Bearer-auth, loopback |
| `internal/transport/http/handlers.go`, `client.go` | Handlers и клиент TUI |
| `internal/tui/app.go` | Bubble Tea model, экраны, сообщения |
| `internal/tui/views.go`, `wizard.go`, `users_view.go`, `protocol_views.go`, `styles.go` | Dashboard, мастер, пользователи, протоколы |
| `api/openapi.yaml` | Типизированная OpenAPI 3.0-спецификация |
| `packaging/avari-server-gate.service` | systemd unit |
| `test/` | PTY/live-проверки TUI |

## HTTP API (`127.0.0.1:9081/v1`)

Базовые: `GET /status`, `POST /installation`, `GET|PUT /config`, `POST /config/preview`, `GET|POST /users`, `PATCH|DELETE /users/{name}`, `POST /service`, `GET /logs`, `POST /profiles/export`, `POST /profiles/export-bundle`.

Hysteria 2: `POST /hysteria/install`, `GET|PUT /hysteria/config`, `POST /hysteria/service`, `GET /hysteria/export`.

AmneziaWG: `POST /amneziawg/install`, `GET /amneziawg/status`, `GET|POST /amneziawg/clients`, `GET /amneziawg/clients/{name}`, `POST /amneziawg/service`.

VLESS + Reality: `POST /vless/install`, `GET /vless/status`, `GET|PUT /vless/config`, `POST /vless/service`, `GET /vless/export`.

## Поток

TUI/CLI → HTTP-клиент `127.0.0.1:9081` с `Authorization: Bearer <token>` → handlers → service/domain → backup → `mita replace config` → при ошибке атомарный rollback конфигов и состояния службы. Параллельные правки отклоняются `409 Conflict` по ревизии SHA256.

## Безопасность и пути

| Что | Путь/правило |
|---|---|
| Токен | `/etc/avari-server-gate/token`, `0600`, root, symlink запрещён |
| Токен в argv/логах | запрещён; только HTTP-header |
| Конфиг `mita` | `/etc/mita/server.conf.pb` — авторитетен |
| JSON-представление | `/etc/mita/server_config.json` |
| Systemd | `avari-server-gate.service`, не конкурирует с `mita.service` |
| API | только loopback, CORS/публичный bind отключены |

Пароли не хранятся в открытом виде; хеш — `sha256(password + 0x00 + username)`. Логи и ответы редактируют секреты.

## Сборка и проверки

```bash
make build          # нативный бинарник
make package    # linux/amd64 + tar.gz
make test           # go test ./...
python3 test/live_pty_test.py   # PTY 80x24
```

Релизная сборка: `CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -buildid=" -o dist/avari-server-gate ./cmd/avari-server-gate`.

## Статус

- Принят под systemd на Ubuntu 24.04 x86_64; Debian 13 проверен в контейнере. Приёмка: [`server/SMOKE.md`](../SMOKE.md), план TUI — [`docs/SERVER_TUI_PLAN.md`](SERVER_TUI_PLAN.md).
- Нативного systemd-прогона на Debian нет; публичного API нет (loopback + SSH-туннель).
- Самообновление покрыто unit-тестами; живая приёмка зависит от источника артефактов.
- **2026-12-20:** установка VLESS закреплена на Xray `v26.11.9` (не `latest`), версия существующего Xray проверяется по матрице с понятной ошибкой. `TestVlessRealityAvariGateCoreCompatibility` (opt-in: `TEST_REAL_XRAY`, `TEST_AVARIGATE_CORE_BIN`, `TEST_REAL_XRAY_DEST`) подтвердил Gate-конфиг с AvariGate mbox 1.14.9: Xray 26.11.9 + `www.microsoft.com` (PQ), Xray 26.11.9 + `www.github.com`, Xray 25.10.15 + `www.github.com`/`dl.google.com`. Xray 25.10.15 с PQ-целью `www.microsoft.com` несовместим с новым клиентом; матрица — `avari-gate-core/docs/REALITY_COMPAT.md`.

## Что обновить после задачи

CLI-команды, таблицу API, модули и TUI-экраны, поток применения/rollback, пути/секреты, команды и статус. При изменении формата профиля — [`APP_MAP_CORE.md`](APP_MAP_CORE.md) и `configs/profile.schema.json`.

Переход с прежней службы описан в `server/README.md`. Установка, запуск API, переход с сохранением токена и остановка службы проверены в Ubuntu с systemd в ARM64-контейнере с временной сборкой для ARM64. Штатный AMD64-бинарник установлен под systemd в Ubuntu 24.04 x86_64 на QEMU; setup, статус службы и asg version прошли. Переход с бинарника прежней версии, сохранение токена и возврат старой службы проверены в Ubuntu 24.04 x86_64 на QEMU. PTY 80×24 проверен на macOS.
