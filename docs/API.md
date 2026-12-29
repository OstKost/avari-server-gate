# HTTP API: спецификации и границы

Дата снимка: **2026-12-30**, версия **3.7.0**.

HTTP-контракты описаны в OpenAPI-файлах в каталоге [`api/`](../api/). Этот документ объясняет, какой файл за что отвечает; полные списки полей и кодов ошибок нужно смотреть в самих спецификациях.

## Спецификации

| Файл | Область | Потребители |
|---|---|---|
| [`api/openapi.yaml`](../api/openapi.yaml) | Gate management API: статус, конфиг `mita`, пользователи, сервисы, Hysteria 2, AmneziaWG, VLESS + REALITY, credentials, operations, cascade | TUI, Control Plane, интеграции Gate |
| [`api/gate-credentials.openapi.yaml`](../api/gate-credentials.openapi.yaml) | Выделенный контракт общего per-user Credential API: `capabilities`, `credentials*`, `operations` | Control Plane, интеграции credentials |
| [`api/control-plane.openapi.yaml`](../api/control-plane.openapi.yaml) | Control Plane API: auth, профили, доступность, MCP, административный контур, Bot API | Web ЛК, TMA, бот, MCP-шлюз, админские интеграции |
| [`api/protocols.yaml`](../api/protocols.yaml) | Канонический каталог протоколов: ID, маршруты, capabilities, форматы, квоты по умолчанию, probe-порты | Генератор констант и OpenAPI enum'ов, Gate, CP, MCP, Web |

`api/gate-credentials.openapi.yaml` не дублирует cascade state/switch: ручной switch и наблюдение cascade идут через `api/openapi.yaml`. Исторические решения о разделении спецификаций — в [`archive/openapi-discrepancies.md`](archive/openapi-discrepancies.md).

Каталог генерирует enum'ы протоколов, маршрутов и форматов; capability-поля `qeli_direct` и `trusttunnel_direct` описаны в схемах capability `api/openapi.yaml` и `api/gate-credentials.openapi.yaml` и возвращаются Gate только при зарегистрированном direct-адаптере. Они не входят в cascade-enum'ы и cascade-контракт.

## Правила изменения контракта

1. Меняешь HTTP-поведение — сначала меняется соответствующая OpenAPI-спецификация и тесты контракта, затем реализация и клиенты.
2. Сгенерированные клиенты, константы протоколов, метаданные форматов и типы не редактируются вручную. Канонический каталог — `api/protocols.yaml`; `make generate-contracts` детерминированно обновляет `internal/protocolcatalog/`, `control-plane/internal/protocolcatalog/`, `mcp/internal/protocolcatalog/`, `web/src/generated/protocols.ts` (включая `Format`, подписи/расширения/content-type/поддержку ссылки форматов и `CASCADE_ROUTE` из routes каталога), enum'ы в OpenAPI, Gate-клиент `internal/gateclient/client.gen.go`, CP→Gate клиент `control-plane/internal/gate/generated/client.gen.go` и web-типы `web/src/generated/control-plane.d.ts`. Генераторы закреплены на `oapi-codegen v2.5.1` и `openapi-typescript` из `web/package-lock.json`; `make check`/`make check-generated` падают при дрейфе перегенерации, включая inline-enum'ы `Cascade.protocol`/`SecretResponse.format`, cascade-подмножество для direct-only протоколов, обе половины `QuotaSummary.profiles_by_protocol` (`required` и `properties`, с проверкой содержимого) и оба MCP-манифеста (v1 сохраняет прежние 6 tools, новых публичных tools нет; неизвестные поля и порядок сохраняются). `ProtocolAvailability.cascade` необязателен: CP `/v1/availability`, `/v1/public/topology` и MCP agent availability отдают direct-блок для каждого credential-протокола и опускают cascade для direct-only. Synthetic-тест `scripts/contracts` во временной копии (явный allowlist без hidden/local/временных файлов) добавляет `testproto`/`testproto_uri`, генерирует контракты, проверяет direct-only availability в CP/MCP и прогоняет `npm run typecheck` без правок Web; он вынесен в `integration_test.go` под build tag `contracts_integration` и запускается явно с `-race -count=1` через `make check-generated` после `npm ci` (в `make check` и CI), поэтому чистый `go test ./scripts/contracts` работает без `web/node_modules`. Сквозной контракт CP→Gate запускается из `internal/transport/http`: реальный Gate HTTP handler в `httptest` loopback (temp-файлы и fake-зависимости) и scoped `go test` CP-клиента в подпроцессе, URL и синтетический bearer передаются только через env. Для локального запуска генерации на свежем checkout сначала выполни `cd web && npm ci` (нужен `openapi-typescript`); `make check` ставит зависимости сам, а `oapi-codegen v2.5.1` берётся через `go run` из Go module cache/прокси. Версия контрактов и артефактов фиксируется в `VERSION` (3.7.0); релизный манифест `latest-avari-server-gate.json` не является HTTP API, но содержит SHA-256 всех шести артефактов и поля self-update Gate.
3. Legacy-эндпоинты Gate и общий Credential API имеют разные форматы ошибок; не унифицируй их попутно без отдельного решения.
4. Секреты выдаются только отдельными операциями с `Cache-Control: no-store`; не добавляй секреты в списки, метаданные, логи или аудит.
5. После изменения capability, маршрута, формата или квоты протокола сначала обнови [`api/protocols.yaml`](../api/protocols.yaml), затем выполни `make generate-contracts`; обнови [`PROTOCOLS.md`](PROTOCOLS.md), [`APP_MAP_SERVER.md`](APP_MAP_SERVER.md) и [`OPERATIONS.md`](OPERATIONS.md).
6. Если меняется схема БД Control Plane, добавь новую миграцию в `control-plane/migrations/`; не редактируй уже применённую миграцию.

## Аутентификация и границы

- Gate API слушает только loopback (`127.0.0.1:9081`) и требует Bearer-токен из `/etc/avari-server-gate/token`; наружу публикуется только через SSH-туннель/Control Plane.
- Control Plane слушает loopback (`127.0.0.1:8099`) за nginx TLS; публичные cookie-эндпоинты требуют CSRF/Origin-проверки, access JWT передаётся в `Authorization`.
- MCP-шлюз (`POST /mcp`) использует отдельный bearer-токен `avm_…` и не принимает его на обычных `/v1/*` эндпоинтах.
- Bot API использует отдельную HMAC-схему; подробности — в [`TELEGRAM_BOT.md`](TELEGRAM_BOT.md).
