# CP Wave 2 — Gate: service Hysteria 2 токены и bootstrap-файлы

> **Статус: исторический отчёт волны 2 (2026-12-24).** Актуальные контракты — [`api/openapi.yaml`](../../api/openapi.yaml) и [`api/gate-credentials.openapi.yaml`](../../api/gate-credentials.openapi.yaml); текущие ограничения — [`PROTOCOLS.md`](../PROTOCOLS.md); навигация — [`README.md`](../README.md).

Дата: 2026-12-24. Реализация Gate-части решений волны 1
(`docs/cp-wave1-decisions.md`, пункты 1–5). Контракты `api/*.yaml` не менялись;
split ошибок и числовой набор `GET /v1/capabilities` сохранены.

## Bootstrap service-hy2.json

- Файл `/etc/avari-server-gate/service-hy2.json` (`0600`) читается при старте
  `serve` (флаг `--service-hy2-file`); отсутствующий или пустой файл не является
  ошибкой старта. Symlink и права шире `0600` отклоняются.
- Формат — массив сервисных записей:

  ```json
  [{"name": "hy2-service-bree", "token": "<service-token>", "username": "hy2-service-bree"}]
  ```

- Токены загружаются в память `CredentialService` и используются только
  loopback Hysteria 2 HTTP auth verifier. Они не попадают в
  `/v1/credentials*`, observe, secret, operations, `credentials.json` и логи,
  не считаются `managed`/orphan/breakglass, не имеют `credential_id` и не
  влияют на квоты/пулы. Managed active Hysteria-credential проверяются как
  раньше; rotate/revoke managed credential не затрагивает service-токен.

## Канонический Hysteria 2 HTTP auth endpoint

`POST 127.0.0.1:8081/api/v1/hysteria/auth` с JSON `{"addr": "...", "auth": "..."}`:

- `200 {"id": "<credential_id>"}` — active managed Hysteria 2 credential;
- `200 {"id": "<service-name>"}` — service-токен из `service-hy2.json`;
- `401 {"error":"unauthorized"}` — иначе.

Проверка constant-time, значение токена не логируется, `Cache-Control: no-store`.

## render_configs.py

- В режиме `managed` дополнительно к `breakglass.json` пишется
  `/etc/avari-server-gate/service-hy2.json` (`0600`) рядом с ним; на cascade
  Exit токен `hy2-service-<exit>` совпадает с `service.hy2_password`,
  используемым Entry-egress в `egress_config`, а `service.yaml` использует
  `auth_type: http` с URL Gate auth endpoint.
- Пользовательские статические direct/cascade credentials в managed-режиме не
  создаются; один reserved AWG direct breakglass остаётся на узел.
- Режим `legacy` / `--legacy-static-direct` сохраняет прежний рендер
  (password-auth Hysteria, статические пользователи, отсутствие bootstrap-файлов
  `breakglass.json`/`service-hy2.json`).
- Static AWG cascade split (`10.66.66.128/25`, `ip rule ... lookup 2199`,
  `fwmark 0x51 lookup main`) и split/маршруты не менялись.

## Проверки

- `go test ./...`
- `go build ./cmd/avari-server-gate`
- `python3 ops/launch/test_render_configs.py`
