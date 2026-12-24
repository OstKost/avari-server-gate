# CP-2: Gate per-user credential API

Реализация волны 1 (Gate) по контракту `api/gate-credentials.openapi.yaml`.
Gate остаётся единственным писателем пользовательских credentials на узле;
Control Plane получает только метаданные и транзитом готовый профиль через
`POST /v1/credentials/{credential_id}/secret` с `Cache-Control: no-store`.

## Endpoints

- `POST /v1/credentials` — создание `kind=managed` (201), идемпотентный повтор
  `credential_id + operation_id` с тем же телом (200), конфликт параметров/ID —
  `409 CREDENTIAL_CONFLICT`, неподдерживаемый протокол/маршрут —
  `422 PROTOCOL_NOT_SUPPORTED`, переполнение пула — `422 CAPACITY_EXCEEDED`,
  ошибка применения адаптера с откатом — `503 APPLY_FAILED`.
- `GET /v1/credentials` — список метаданных без секретов, курсорная пагинация,
  фильтры `protocol`, `route`, `kind`, `state`.
- `GET /v1/credentials/{credential_id}` — наблюдение состояния без секрета.
- `POST /v1/credentials/{credential_id}/rotate` — `expected_revision`,
  `secret_version++`, старый секрет инвалидируется.
- `POST /v1/credentials/{credential_id}/revoke` — `expected_revision`,
  удаление из конфига/рантайма с подтверждением.
- `POST /v1/credentials/{credential_id}/secret` — готовый профиль
  `{format, content_type, payload}` только для active managed; заголовки
  `Cache-Control: no-store`, `Pragma: no-cache`, `X-Content-Type-Options: nosniff`.
- `GET /v1/operations/{operation_id}` — журнал операций для lost-reply.
- `GET /v1/capabilities` — расширен полями `credential_api`, `mieru_cascade`,
  `awg_pools`; существующие поля сохранены.

Новые эндпоинты возвращают ошибки в формате
`{"error":{"code","message","request_id","details"}}` и `WWW-Authenticate`
на 401. Legacy-эндпоинты сохраняют плоский `{code,message}`.

## Хранилище

`internal/service/credential_store.go` — `/var/lib/avari-server-gate/credentials.json`
(`0600`): атомарная запись temp+fsync+rename, SHA-256 checksum, flock
(`.lock`, `0600`), запрет symlink/небезопасных прав, optimistic generation.
Секреты хранятся только локально на узле и никогда не попадают в ответы
list/observe/operations/logs.

## Адаптеры и профили

- `internal/service/credential_adapters.go`:
  - Mieru direct (`/etc/mita/server_config.json`) и cascade
    (`/etc/avari-cascade/mieru-cascade/server_config.json`, UID 9100, listener
    28500), сохранение bootstrap/service-записей, `mita replace config` с
    откатом; удаление одного cascade-пользователя не затрагивает остальных.
  - Hysteria 2: Gate-owned loopback HTTP auth
    `127.0.0.1:8081/api/v1/hysteria/auth` (200/401), перевод
    `direct.yaml`/`cascade-target.yaml`/`service.yaml` на `auth_type: http`,
    совместимость с `SlaveHysteriaAuthURL`, мгновенная инвалидация токена.
  - AWG direct/cascade: пулы `10.66.66.32–127` и `10.66.66.128–239`
    (резерв `.1/.11/.21/.22/.200`), X25519+PSK генерирует Gate, peer в
    `awg0.conf` + `awg set` без секретов в argv, `.conf` профиль, откат при
    ошибке.
- `internal/transport/http/hysteria_auth.go` — loopback auth-сервер.
- `internal/service/cascade_system.go` — `peer_cidr` актуатора принимает
  cascade-подсеть `10.66.66.128/25` наряду с legacy `/32`; старые конфиги
  продолжают работать без миграции.
- `ops/launch/render_configs.py` — режим `managed` (по умолчанию) не создаёт
  пользовательские статические direct/cascade credentials, оставляет
  сервисные credentials/туннели/bootstrap-параметры, переводит Hysteria на
  HTTP auth и выпускает отдельный `breakglass.json` (один reserved AWG direct
  credential на узел). Режим `legacy` / `--legacy-static-direct` сохраняет
  прежний рендер на время первого деплоя. Для cascade AWG рендерятся split
  на весь пул `10.66.66.128/25`, правило `ip rule from 10.66.66.128/25 lookup
  2199` и `fwmark 0x51 lookup main`.

## Breakglass

`SeedBreakglass` / `/etc/avari-server-gate/breakglass.json` создаются вне API
(bootstrap/оператор). API всегда создаёт только `managed`; `rotate`/`revoke`
для `breakglass` дают `409 CREDENTIAL_CONFLICT`, `secret` —
`409 SECRET_UNAVAILABLE`. CP при reconcile фильтрует `kind=managed` (или
передаёт `kind=managed` в list).

## Проверки

- `go test ./...`
- `go build ./cmd/avari-server-gate` / `make build`
- `python3 ops/launch/test_render_configs.py`

## Замечания по контракту и интеграции CP↔Gate

1. В `api/openapi.yaml` уже существовала плоская схема `ErrorResponse`; чтобы
   не сломать legacy-контракт, новая вложенная схема ошибок влита как
   `CredentialErrorResponse` (и `CredentialErrorCode`, `CredentialBadRequest`,
   `CredentialUnauthorized`, `CredentialServerError`). Пути и модели
   credential-API соответствуют `api/gate-credentials.openapi.yaml`.
2. Формат ошибок старых путей оставлен плоским `{code,message,details}`;
   новый формат применяется к `/v1/credentials*` и `/v1/operations/*`.
3. `GET /v1/capabilities` не добавляет строковые `gate_version` и
   `supported_formats` (они необязательны в схеме), чтобы не ломать
   существующий контракт/тест `map[string]int`; при необходимости их можно
   добавить отдельным согласованным изменением.
4. Контракт не описывает bootstrap-источник breakglass и сервисных
   Hysteria-токенов; реализованы `breakglass.json` и `SeedBreakglass` вне API.
   Перед интеграцией нужно согласовать, кто и как наполняет этот файл на
   узлах (bootstrap/оператор) и считать ли сервисные hy2-токены reserved
   credential.
5. HTTP auth hook Hysteria 2 реализован как `POST` с JSON `{addr, auth}` →
   `200 {"id": ...}` / `401`; контракт фиксирует только URL и коды 200/401.
6. Для AWG cascade split-правила и policy routing обновляются рендером
   (`render_configs.py`) и принимаются актуатором (`peer_cidr` /25);
   Gate-адаптер добавляет peer в конфиг и `awg set`, но не переписывает
   nftables/ip rule при каждом создании credential.
