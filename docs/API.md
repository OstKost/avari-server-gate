# HTTP API: спецификации и границы

Дата снимка: **2026-12-26**.

HTTP-контракты описаны в OpenAPI-файлах в каталоге [`api/`](../api/). Этот документ объясняет, какой файл за что отвечает; полные списки полей и кодов ошибок нужно смотреть в самих спецификациях.

## Спецификации

| Файл | Область | Потребители |
|---|---|---|
| [`api/openapi.yaml`](../api/openapi.yaml) | Gate management API: статус, конфиг `mita`, пользователи, сервисы, Hysteria 2, AmneziaWG, VLESS + REALITY, credentials, operations, cascade | TUI, Control Plane, интеграции Gate |
| [`api/gate-credentials.openapi.yaml`](../api/gate-credentials.openapi.yaml) | Выделенный контракт общего per-user Credential API: `capabilities`, `credentials*`, `operations` | Control Plane, интеграции credentials |
| [`api/control-plane.openapi.yaml`](../api/control-plane.openapi.yaml) | Control Plane API: auth, профили, доступность, MCP, административный контур, Bot API | Web ЛК, TMA, бот, MCP-шлюз, админские интеграции |

`api/gate-credentials.openapi.yaml` не дублирует cascade state/switch: ручной switch и наблюдение cascade идут через `api/openapi.yaml`. Исторические решения о разделении спецификаций — в [`control-plane/docs/openapi-discrepancies.md`](../control-plane/docs/openapi-discrepancies.md).

## Правила изменения контракта

1. Меняешь HTTP-поведение — сначала меняется соответствующая OpenAPI-спецификация и тесты контракта, затем реализация и клиенты.
2. Сгенерированные клиенты и типы не редактируются вручную. Генератор Gate-клиента — `internal/gateclient/generate.go`; web-типы — `web/src/generated/`.
3. Legacy-эндпоинты Gate и общий Credential API имеют разные форматы ошибок; не унифицируй их попутно без отдельного решения.
4. Секреты выдаются только отдельными операциями с `Cache-Control: no-store`; не добавляй секреты в списки, метаданные, логи или аудит.
5. После изменения capability или формата профиля обнови [`PROTOCOLS.md`](PROTOCOLS.md), [`APP_MAP_SERVER.md`](APP_MAP_SERVER.md) и [`OPERATIONS.md`](OPERATIONS.md).
6. Если меняется схема БД Control Plane, добавь новую миграцию в `control-plane/migrations/`; не редактируй уже применённую миграцию.

## Аутентификация и границы

- Gate API слушает только loopback (`127.0.0.1:9081`) и требует Bearer-токен из `/etc/avari-server-gate/token`; наружу публикуется только через SSH-туннель/Control Plane.
- Control Plane слушает loopback (`127.0.0.1:8099`) за nginx TLS; публичные cookie-эндпоинты требуют CSRF/Origin-проверки, access JWT передаётся в `Authorization`.
- MCP-шлюз (`POST /mcp`) использует отдельный bearer-токен `avm_…` и не принимает его на обычных `/v1/*` эндпоинтах.
- Bot API использует отдельную HMAC-схему; подробности — в [`TELEGRAM_BOT.md`](TELEGRAM_BOT.md).
