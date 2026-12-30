import type { DiagnosticsExternalProbe, Node, NodeDiagnostic, ProbeCheck } from '../api/types';
import type { Tone } from '../ds/ui';

export type NodeHealthState = Node['health']['state'];
export type DiagnosticBlockType = NodeDiagnostic['block_type'];
export type ProbeOutcome = ProbeCheck['outcome'];
export type ProbeLayer = ProbeCheck['layer'];
export type VantageKind = ProbeCheck['vantage_kind'];
export type SensorStatus = DiagnosticsExternalProbe['status'];

/** Итоговый статус доступности для пользователя (без деталей блокировки). */
export function nodeEffectiveHealth(node: Pick<Node, 'health' | 'diagnostics' | 'presentation_health'>): NodeHealthState {
  return node.presentation_health ?? node.diagnostics?.effective_health ?? node.health.state;
}

/** Узел можно использовать: полностью здоров или частично доступен (жёлтый). */
export function isUsableHealth(health: NodeHealthState): boolean {
  return health === 'healthy' || health === 'degraded';
}

export function effectiveHealthTone(health: NodeHealthState): Tone {
  if (health === 'healthy') return 'success';
  if (health === 'degraded') return 'warning';
  if (health === 'unhealthy') return 'danger';
  return 'warning';
}

export function effectiveHealthLabel(health: NodeHealthState): string {
  if (health === 'healthy') return 'Доступен';
  if (health === 'degraded') return 'Частично доступен';
  if (health === 'unhealthy') return 'Недоступен';
  return 'Проверка';
}

export function blockTypeLabel(blockType: DiagnosticBlockType | undefined | null): string {
  switch (blockType) {
    case 'ip':
      return 'Блокировка по IP';
    case 'dpi':
      return 'DPI-блокировка';
    case 'tspu':
      return 'ТСПУ (РФ)';
    case 'service':
      return 'Сервис недоступен';
    case 'none':
      return 'Без блокировки';
    default:
      return 'Не классифицировано';
  }
}

export function blockTypeTone(
  blockType: DiagnosticBlockType | undefined | null,
  verdict?: NodeDiagnostic['verdict'] | null,
): Tone {
  if (verdict === 'degraded' && blockType && blockType !== 'none' && blockType !== 'unknown') {
    return 'warning';
  }
  switch (blockType) {
    case 'none':
      return 'success';
    case 'ip':
    case 'dpi':
    case 'tspu':
    case 'service':
      return 'danger';
    default:
      return 'warning';
  }
}

export function blockTypeDescription(blockType: DiagnosticBlockType | undefined | null): string {
  switch (blockType) {
    case 'ip':
      return 'IP или порт недоступен со всех точек проверки. Проверьте, жив ли сервер и слушает ли порт, либо замените IP.';
    case 'dpi':
      return 'TCP-соединение устанавливается, но TLS/протокол блокируется DPI. Помогает смена протокола, порта или обфускации.';
    case 'tspu':
      return 'Блокировка видна только из РФ (ТСПУ), с внешней точки узел доступен. Переключите Entry/Exit или используйте другой узел.';
    case 'service':
      return 'Сеть доступна, но Gate или сервис узла не отвечает. Проверьте systemd-юниты и Gate API на узле.';
    case 'none':
      return 'Узел доступен, блокирующих факторов не обнаружено.';
    default:
      return 'Недостаточно данных для классификации — повторите проверку или добавьте внешние точки наблюдения.';
  }
}

export function verdictLabel(verdict: NodeDiagnostic['verdict'] | undefined | null): string {
  switch (verdict) {
    case 'available':
      return 'Доступен';
    case 'blocked':
      return 'Недоступен';
    case 'degraded':
      return 'Частично доступен';
    default:
      return 'Нет данных';
  }
}

export function verdictTone(verdict: NodeDiagnostic['verdict'] | undefined | null): Tone {
  switch (verdict) {
    case 'available':
      return 'success';
    case 'blocked':
      return 'danger';
    case 'degraded':
      return 'warning';
    default:
      return 'neutral';
  }
}

export function confidenceLabel(confidence: NodeDiagnostic['confidence'] | undefined | null): string {
  switch (confidence) {
    case 'high':
      return 'высокая';
    case 'medium':
      return 'средняя';
    default:
      return 'низкая';
  }
}

export function probeLayerLabel(layer: ProbeLayer): string {
  switch (layer) {
    case 'gate':
      return 'Gate';
    case 'tcp':
      return 'TCP';
    case 'tls':
      return 'TLS';
    case 'protocol':
      return 'Протокол';
    default:
      return 'Сенсор';
  }
}

export function vantageKindLabel(kind: ProbeCheck['vantage_kind']): string {
  switch (kind) {
    case 'ru':
      return 'РФ';
    case 'global':
      return 'Внешняя';
    default:
      return 'Контроль';
  }
}

export function probeOutcomeLabel(outcome: ProbeOutcome): string {
  switch (outcome) {
    case 'ok':
      return 'OK';
    case 'timeout':
      return 'Таймаут';
    case 'reset':
      return 'Сброс';
    case 'refused':
      return 'Отказ';
    case 'blocked':
      return 'Блокировка';
    default:
      return 'Ошибка';
  }
}

export function probeOutcomeTone(outcome: ProbeOutcome): Tone {
  switch (outcome) {
    case 'ok':
      return 'success';
    case 'timeout':
    case 'reset':
    case 'blocked':
      return 'danger';
    case 'refused':
      return 'warning';
    default:
      return 'neutral';
  }
}

const OUTCOME_SEVERITY: Record<ProbeOutcome, number> = {
  ok: 0,
  refused: 1,
  reset: 2,
  timeout: 3,
  blocked: 4,
  error: 5,
};

export interface VantageSummary {
  kind: VantageKind;
  label: string;
  outcome: ProbeOutcome | null;
  count: number;
}

/** Агрегирует сырые checks по точкам наблюдения (control/ru/global). */
export function summarizeVantages(checks: ProbeCheck[] | undefined | null): VantageSummary[] {
  const list = checks ?? [];
  const kinds: VantageKind[] = ['control', 'ru', 'global'];
  return kinds.map((kind) => {
    const rows = list.filter((c) => c.vantage_kind === kind);
    let outcome: ProbeOutcome | null = null;
    for (const row of rows) {
      if (outcome === null || OUTCOME_SEVERITY[row.outcome] > OUTCOME_SEVERITY[outcome]) {
        outcome = row.outcome;
      }
    }
    return { kind, label: vantageKindLabel(kind), outcome, count: rows.length };
  });
}

/** Объясняет degraded/unknown-вердикт: чаще всего не хватает внешней точки. */
export function diagnosticDegradedExplanation(diagnostic: NodeDiagnostic | undefined | null): string | null {
  if (!diagnostic) return null;
  if (diagnostic.verdict === 'degraded' || diagnostic.block_type === 'unknown') {
    const present = summarizeVantages(diagnostic.checks).filter((v) => v.count > 0);
    if (present.length === 0) return 'Проверка ещё не запускалась — нет данных с точек наблюдения.';
    if (present.length < 2) {
      return 'Нужна внешняя точка: доступна только одна точка проверки, поэтому сбой нельзя классифицировать как ТСПУ или IP-блокировку.';
    }
    return diagnostic.summary || 'Частичные сбои: узел частично доступен — часть проверок/протоколов/точек не отвечает.';
  }
  return null;
}

export function sensorStatusLabel(status: SensorStatus | undefined | null): string {
  switch (status) {
    case 'ok':
      return 'работает';
    case 'error':
      return 'ошибка';
    default:
      return 'нет данных';
  }
}

export function sensorStatusTone(status: SensorStatus | undefined | null): Tone {
  switch (status) {
    case 'ok':
      return 'success';
    case 'error':
      return 'danger';
    default:
      return 'neutral';
  }
}

export function sensorBeaconClass(status: SensorStatus | undefined | null): string {
  switch (status) {
    case 'ok':
      return 'beacon beacon--green';
    case 'error':
      return 'beacon beacon--red';
    default:
      return 'beacon beacon--amber';
  }
}
