# Архив документации

> **Статус: история.** Документы в этом каталоге сохранены для контекста, датированных доказательств и старых ссылок. Они не являются текущей инструкцией и не описывают полную поддержку протоколов или актуальный контракт.

Актуальная навигация — [`../README.md`](../README.md), архитектурная база — [`../okf/index.md`](../okf/index.md), протоколы — [`../PROTOCOLS.md`](../PROTOCOLS.md), эксплуатация — [`../OPERATIONS.md`](../OPERATIONS.md), HTTP-контракты — [`../API.md`](../API.md).

## Завершённые планы и отчёты

| Документ | Что это | Актуальная замена |
|---|---|---|
| [`plans/billing.md`](plans/billing.md) | Реализованный план биллинга «Лимит» | [`../README.md`](../README.md), [`../../control-plane/README.md`](../../control-plane/README.md) |
| [`plans/awg-installer-resilience.md`](plans/awg-installer-resilience.md) | Исторический план устойчивой установки AmneziaWG | [`../awg-installer-resilience.md`](../awg-installer-resilience.md) |
| [`plans/qeli-trusttunnel.md`](plans/qeli-trusttunnel.md) | План Direct-интеграции Qeli и TrustTunnel; Cascade-PoC не входил и не выполнялся | [`../PROTOCOLS.md`](../PROTOCOLS.md), [`../OPERATIONS.md`](../OPERATIONS.md) |
| [`plans/awg-p1.md`](plans/awg-p1.md), [`plans/awg-p0-rollout.md`](plans/awg-p0-rollout.md), [`plans/awg-p0-report.md`](plans/awg-p0-report.md), [`plans/awg-p2.md`](plans/awg-p2.md), [`plans/awg-p2-report.md`](plans/awg-p2-report.md) | Планы и отчёты этапов AWG P0/P1/P2 | [`../PROTOCOLS.md`](../PROTOCOLS.md), [`../OPERATIONS.md`](../OPERATIONS.md) |
| [`plans/ui-placeholders-audit.md`](plans/ui-placeholders-audit.md) | Аудит UI-заглушек | [`../../web/README.md`](../../web/README.md) |
| [`operations/awg-p2-rollout.md`](operations/awg-p2-rollout.md), [`testing/awg-p2.md`](testing/awg-p2.md) | Порядок выпуска и приёмки AWG P2 | [`../OPERATIONS.md`](../OPERATIONS.md) |
| [`SERVER_TUI_PLAN.md`](SERVER_TUI_PLAN.md) | Исходный план API и TUI | [`../APP_MAP_SERVER.md`](../APP_MAP_SERVER.md) |
| [`ui-templates-shortlist.md`](ui-templates-shortlist.md) | Исследование UI-шаблонов | [`../../web/README.md`](../../web/README.md) |

## Исторические отчёты и доказательства

| Документ | Что это |
|---|---|
| [`VPS_SETUP.md`](VPS_SETUP.md) | Датированная установка Mieru на тестовый VPS |
| [`SMOKE.md`](SMOKE.md) | Датированный smoke-отчёт по старому срезу |
| [`cluster-release/`](cluster-release/README.md) | Backlog, планы и отчёты standalone Gate по AWG Direct и каскадам |
| [`cluster-v2/`](cluster-v2/README.md) | Лабораторный стенд, журнал, матрица и evidence |
| [`cp-wave1-decisions.md`](cp-wave1-decisions.md), [`cp-wave1-gate.md`](cp-wave1-gate.md), [`cp-wave2-gate.md`](cp-wave2-gate.md) | Решения и отчёты волн CP |
| [`openapi-discrepancies.md`](openapi-discrepancies.md) | Исторические решения по разделению OpenAPI |

Планы, которые ещё не реализованы, остаются в [`../plans/`](../plans/). Регрессионная база и журнал 3.6.0 намеренно сохранены в [`../plans/3.6.0-test-baseline.md`](../plans/3.6.0-test-baseline.md) и [`../plans/3.6.0-execution-log.md`](../plans/3.6.0-execution-log.md).
