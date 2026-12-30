---
type: "Component"
title: "Gate и TUI"
status: stable
generated: { by: "process:codex", at: "2026-12-28T20:20:11Z" }
verified: { by: "process:codex", at: "2026-12-30T00:30:00Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/internal/hosthealth/collector.go"
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/internal/hosthealth/collector_test.go"
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/docs/APP_MAP_SERVER.md"
---
# Gate и TUI

`GET /v1/status` может дополнительно вернуть `host_health`. Gate читает ресурсы и состояния служб раз в минуту в отдельном сборщике. Пропущенные метрики опускаются, а CPU и RAM получают пятиминутные минимумы только после серии наблюдений без разрыва. В отчёте AWG присутствуют имена активных интерфейсов и порты без данных пиров.

Команда cmd/avari-server-gate запускает CLI или демона и служит composition root. `main.go` явно создаёт `ConfigManager`, системные контроллеры протоколов, cascade store/actuator/probe, единый `CredentialService`, `UsageCollector` и `AdminService` через `AdminDependencies`; wiring системных контроллеров выполняется только в `cmd`. Сервисные конструкторы не создают системные контроллеры и хранилища по умолчанию; `CredentialService` не подменяется сеттером, а `CheckVlessStartupRecovery` вызывает необязательный интерфейс контроллера без type assertion к `*SystemVlessController`. TUI работает через HTTP.

Пакеты Gate разделены по ответственности:
- `internal/protocolcatalog` — сгенерированные из `api/protocols.yaml` константы протоколов/маршрутов/capabilities/форматов/квот; их используют `internal/credential`, `internal/cascade` и `internal/probesensor`.
- `internal/credential` — модель, durable-хранилище, сервис, адаптеры протоколов, идемпотентные операции, AWG cascade modes и `UsageCollector`. Direct-адаптеры Qeli (`credential_qeli.go`: loopback Qeli integration API, создание/ротация/удаление пользователя через ревизии, выпуск `qeli://` через `/api/v1/share`) и TrustTunnel (`credential_trusttunnel.go`: атомарное ведение `credentials.toml` с блокировкой/бэкапом, `systemctl restart avari-trusttunnel` с откатом при ошибке, экспорт `tt://`/TOML через `trusttunnel_endpoint`) регистрируются только для маршрута direct; cascade-адаптеров для них нет. Capabilities `qeli_direct`/`trusttunnel_direct` выдаются только при наличии adapter в `CredentialService`; без него — отсутствуют.
- `internal/cascade` — durable-состояние, контроллер, политика/health, failover, Linux actuator/probe, split-статус и API-операции.
- `internal/protocol/{mieru,hysteria,awg,vless}` — реализации соответствующих протоколов; протокольные пакеты не зависят друг от друга, от `internal/service` и от `internal/transport/http`.
- `internal/service` — тонкий admin/orchestration-фасад; `facade_*.go` содержит type-alias и обёртки для сохранения внешних импортов, `vless_admin.go` — фасадные операции VLESS. Реализации протоколов в нём не размещаются.
- `internal/architecture` — архитектурный тест границ с негативными red→green сценариями: извлекает пути импортов независимо от алиасов и проверяет изоляцию протокольных пакетов; для wiring разбирает вызовы конструкторов с учётом алиасов импорта, разрешает forwarding-обёртки `internal/service` и делегирование внутри пакета-реализации, но требует, чтобы фактическая сборка зависимостей и системных путей выполнялась только в `cmd`.

TUI и HTTP обращаются к `internal/service`; внешние контракты и импорты сохранены.

Границы платформенных пакетов:
- `internal/platform/lock` — единая блокировка по каноническому пути файла: in-process семафор + flock для CLI/демона, разрешение symlink/относительных алиасов, безопасное создание родительских каталогов, lock-файлы `0600`. Её используют все писатели `server_config.json`, `awg0.conf`, credential/cascade state, а также operation/install/migration lock. Установка AmneziaWG удерживает canonical lock на весь installer mutation, включая свежий каталог конфига.
- `internal/platform/sys` — атомарная запись с сохранением прав/владельца (включая mode `0000`), snapshot и durable backup/restore, общий exec runner и systemd-операции. Через него работают backup/restore `ConfigManager`, legacy-контроллеры (в `internal/protocol/*`) и credential-адаптеры (`internal/credential`); обходных временных rename и собственного chown в контроллерах быть не должно. Установка Hysteria/VLESS обновляет существующие systemd-юниты и VLESS drop-in с сохранением mode и uid/gid, новые файлы создаёт с `0644`, а state-файлы остаются `0600`; `FileOps` инъектируется для проверок без root.

HTTP-слой `internal/transport/http` получает зависимости через `ServerConfig` (`CredentialSvc`, `UsageCtl`, `SplitObserver`, `TokenValue`, `TokenPath`) и `AdminService`; он не создаёт credential/usage-сервисы, split-наблюдатель или системные пути самостоятельно. `AWGSplitObserver` создаётся в `cmd/avari-server-gate` и передаётся в `ServerConfig`; при отсутствии зависимости split-статус не строится внутри транспорта. При отсутствии внедрённой зависимости обработчики отвечают fail-closed (`401` без токена/доступа, `500` без credential service, `503` без usage collector или при ошибке снимка). При смене пути файла проверь оба способа записи, канонический lock, backup/restore и отсутствие секретов в ответах.

Версия Gate берётся из `VERSION` (3.6.2) при сборке Makefile через `-X main.Version`. Значение по умолчанию для прямого `go run` инициализируется из сгенерированного `internal/buildinfo/version.go` (`buildinfo.Default`), который обновляет `make sync-version` и проверяет `make check-repo`. Релизная сборка `make release-build` включает Gate в `avari-server-gate-linux-amd64.tar.gz` (бинарник, systemd unit, README) и version-манифест; `make package` сохраняет совместимый ассет Gate.

См. [Владение файлами Gate](../architecture/state.md).
