# Контракт Health Matrix для server-monitor

Каноническая схема находится в [OpenAPI Control Plane](../api/control-plane.openapi.yaml). Все запросы ниже выполняются через CP с административной сессией в заголовке `Authorization: Bearer …`. Ответы содержат `Cache-Control: no-store`. Gate и внешние сенсоры остаются за своим контуром авторизации.

| Метод и путь | Результат |
|---|---|
| `GET /v1/admin/health` | `200` со сводками `nodes`, `cascades`, `sensors`, `control_plane` и временем `generated_at` |
| `GET /v1/admin/nodes/{node_id}/health?days=1` | `200` с деталями, результатами проверок, службами, egress, часовой историей, инцидентами и последним заданием. Допустимые значения `days` — `1`, `7`, `30` |
| `POST /v1/admin/nodes/{node_id}/health/recheck` | `202` с заданием `id`, `node_id`, `status`, `requested_at`. Повтор в состояниях `queued` и `running` возвращает тот же ID |
| `GET /v1/admin/health/shadow-report` | `200` с расхождениями автоматических оценок за последние 72 часа |

У всех методов `401` означает отсутствующую или истёкшую сессию, `403` — недостаточную роль, `404` на маршруте узла — неизвестный ID. Перепроверка выключенного узла возвращает `409 NODE_DISABLED`, а при заполненной очереди CP возвращает `429` с `Retry-After`. После `202` опрашивайте детали до `succeeded` или `failed`. Задания живут в процессе CP, результат проверки сохраняется в SQLite. При перезапуске CP исчезнувшее задание можно поставить заново.

## Пример интеграции

```bash
curl --fail-with-body --silent --show-error \
  -H "Authorization: Bearer ${CP_ADMIN_ACCESS_TOKEN}" \
  https://cp.example.com/v1/admin/health

curl --fail-with-body --silent --show-error -X POST \
  -H "Authorization: Bearer ${CP_ADMIN_ACCESS_TOKEN}" \
  https://cp.example.com/v1/admin/nodes/0192f0a0-7b3c-7d4e-8f60-000000000001/health/recheck
```

Фрагмент сводки одного узла

```json
{
  "node_id": "0192f0a0-7b3c-7d4e-8f60-000000000001",
  "display_name": "Example Entry",
  "admin_only": false,
  "enabled": true,
  "roles": ["entry"],
  "gate_version": "3.7.0",
  "health": {
    "status": "attention",
    "reason": "SENSOR_DATA_INCOMPLETE",
    "warnings": ["SENSOR_DATA_INCOMPLETE"],
    "confidence": "low",
    "checked_at": "2026-12-30T12:00:00Z",
    "freshness": "fresh"
  },
  "protocols": [],
  "legacy_health": "healthy",
  "availability_24h": {"percent": 100, "samples": 450, "unknown": 2}
}
```

В деталях поле `vantage` идентифицирует источник, `vantage_kind` содержит `control`, `ru` или `global`, `path` различает `direct`, `ssh_direct`, `ssh_jump`, `external_sensor` и `unknown`. Транспорт `http|tcp|udp|unknown`, прикладной слой и порт читаются отдельно. Время в UTC в формате RFC 3339, задержка в миллисекундах, метрики ресурсов в процентах. `freshness=missing|stale` и `confidence=low` сигнализируют о качестве данных. Незнакомые коды причин и предупреждений следует показывать как полученные значения.

`availability_24h` учитывает автоматические выборки за последние 24 часа. `healthy`, `attention` и `degraded` считаются доступными, `unhealthy` входит только в знаменатель, `unknown` учитывается отдельно. При отсутствии оценённых выборок `percent=null`.

## Запуск сверки и откат

1. В согласованном контуре сделайте резервную копию БД. Обновите CP и дайте ему применить аддитивную миграцию 0020. Обновите Gate для получения ресурсов. Старые версии Gate сохраняют совместимость.
2. При необходимости обновите сенсоры, подготовьте для них список допущенных узлов и включите версию 2 отдельно на каждом сенсоре. Примеры запроса и файла допуска находятся в документации диагностики. [Контракт сенсора v2](DIAGNOSTICS.md#health-matrix-и-контракт-сенсора-v2)
3. Включите `diagnostics.health_matrix_shadow: true` в конфигурации CP и перезапустите CP штатным способом. Для дополнительных резолверов, нестандартных портов и независимой сверки укажите `health_dns_resolvers`, `health_probe_overrides` и `health_inventory`. Действующая маршрутизация, автоподбор, failover и уведомления продолжают работать по прежним источникам.
4. Наблюдайте полный 72-часовой интервал. В `shadow-report` сверяйте покрытие каждого включённого узла, `first_sample_at`, `last_sample_at`, `nodes_without_samples` и `insufficient_samples`. Разберите отдельно `outage_changed_samples` и случаи расхождений в `groups`. Проверьте согласованные сценарии частичной доступности, сбоя, восстановления, старых Gate и сенсоров. Само значение `window_hours: 72` обозначает размер выборки запроса.
5. После согласования перенесите отображение Web, TMA и публичной топологии на coarse-проекцию CP, а затем переходы уведомлений. Для обычного пользователя оставьте действующие фильтры групп и `admin_only`, для публичного клиента — агрегированную доступность. `attention` отображается публично как `healthy`, `degraded` сохраняет доступность, `unknown` означает отсутствие оценки и не создаёт уведомление о сбое или восстановлении. Сначала сравните `outage_disagrees` с текущими уведомлениями и проверьте отсутствие повторной доставки.
6. Для отката теневого сбора установите `health_matrix_shadow: false` и перезапустите CP. История сохраняется и очищается по срокам хранения. Возврат старого бинарника выполняется в порядке из инструкции эксплуатации. [Обновление и откат](OPERATIONS.md#совместимость-обновления-362-cpgate-и-откат)
