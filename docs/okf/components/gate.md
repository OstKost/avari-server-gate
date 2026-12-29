---
type: "Component"
title: "Gate и TUI"
status: draft
generated: { by: "process:codex", at: "2026-12-28T20:20:11Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/docs/APP_MAP_SERVER.md"
---
# Gate и TUI

Команда cmd/avari-server-gate запускает CLI или демона и служит composition root. `main.go` явно создаёт `ConfigManager`, системные контроллеры протоколов, cascade store/actuator/probe, единый `CredentialService`, `UsageCollector` и `AdminService` через `AdminDependencies`. Сервисные конструкторы не создают системные контроллеры и хранилища по умолчанию; `CredentialService` не подменяется сеттером, а `CheckVlessStartupRecovery` вызывает необязательный интерфейс контроллера без type assertion к `*SystemVlessController`. TUI работает через HTTP.

Границы платформенных пакетов:
- `internal/platform/lock` — единая блокировка по каноническому пути файла: in-process семафор + flock для CLI/демона, разрешение symlink/относительных алиасов, безопасное создание родительских каталогов, lock-файлы `0600`. Её используют все писатели `server_config.json`, `awg0.conf`, credential/cascade state, а также operation/install/migration lock. Установка AmneziaWG удерживает canonical lock на весь installer mutation, включая свежий каталог конфига.
- `internal/platform/sys` — атомарная запись с сохранением прав/владельца (включая mode `0000`), snapshot и durable backup/restore, общий exec runner и systemd-операции. Через него работают backup/restore `ConfigManager`, legacy-контроллеры и credential-адаптеры; обходных временных rename и собственного chown в контроллерах быть не должно. Установка Hysteria/VLESS обновляет существующие systemd-юниты и VLESS drop-in с сохранением mode и uid/gid, новые файлы создаёт с `0644`, а state-файлы остаются `0600`; `FileOps` инъектируется для проверок без root.

HTTP-слой `internal/transport/http` получает зависимости через `ServerConfig` (`CredentialSvc`, `UsageCtl`, `TokenValue`, `TokenPath`) и `AdminService`; он не создаёт credential/usage-сервисы и системные пути самостоятельно. При отсутствии внедрённой зависимости обработчики отвечают fail-closed (`401` без токена/доступа, `500` без credential service, `503` без usage collector или при ошибке снимка). При смене пути файла проверь оба способа записи, канонический lock, backup/restore и отсутствие секретов в ответах.

Версия Gate берётся из `VERSION` при сборке Makefile через `-X main.Version`. Значение по умолчанию для прямого `go run` инициализируется из сгенерированного `internal/buildinfo/version.go` (`buildinfo.Default`), который обновляет `make sync-version` и проверяет `make check-repo`.

См. [Владение файлами Gate](../architecture/state.md).
