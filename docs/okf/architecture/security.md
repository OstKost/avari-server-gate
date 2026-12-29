---
type: "Invariant"
title: "Доступ и выдача секретов"
status: stable
generated: { by: "process:codex", at: "2026-12-29T00:00:00Z" }
verified: { by: "process:codex", at: "2026-12-29T14:21:02Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/docs/OPERATIONS.md"
---
# Доступ и выдача секретов

Доступ к Gate ограничен loopback и токеном из файла с режимом 0600. Публичные cookie-запросы CP требуют проверок Origin и CSRF; `internal/httpapi` владеет `OriginPolicy`/`Router`, проверкой cookie Origin/Referer, CSRF cookie `avari_csrf`, заголовком `X-CSRF-Token` и сравнением хэша токена. Домен `internal/domain/auth` проверяет access JWT/сессии/роли/step-up и хранит CSRF-хэш сессии, вызывая транспортные helper для cookie/заголовка/сравнения. Нельзя использовать токен MCP как сессию Web: MCP bearer `avm_` проверяется в `internal/domain/mcp`, сессия Web — `shared.AuthGuard` (`internal/domain/auth`), Bot API HMAC и allowlist — `internal/domain/bot`. Выдача секрета отделена от метаданных и требует Cache-Control no-store. Проверь ошибки, аудит и отсутствие секрета в списках.

Доступ обычного пользователя к серверам определяется объединением его групп доступа; отсутствие групп запрещает новые выдачи, но не отзывает существующие профили. Группа не является административной ролью и не открывает `admin_only`-серверы; системная роль `admin` видит все серверы. `billing_exclusive` и `billing_role=exclusive` не участвуют в проверке доступа. Правило применяется на сервере для выбора сервера, ротации, каскада (вход и выход), доступности, MCP и уведомлений; публичная топология не раскрывает список узлов.

Настроенный `Node.ip` отдаётся только административному API CP (`/v1/admin/nodes*`). Внутренний MCP agent API `/agent/v1/admin/nodes` и инструмент `admin_list_nodes` не содержат ключ `ip`; публичные маршруты для IP не добавляются.

Проверка WebAuthn assertion в CP: ES256 проверяет ASN.1 подпись по SHA-256 digest от `authData || SHA-256(clientDataJSON)`, EdDSA проверяет Ed25519 по исходному сообщению. Независимый фиксированный known-answer тест (`internal/auth/webauthn_kat_test.go` и `testdata/webauthn_kat`) воспроизводится через Python `webauthn` 3.1.0 отдельно от `internal/testutil` и покрывает оба алгоритма.

См. [Границы OpenAPI](../architecture/api.md).
