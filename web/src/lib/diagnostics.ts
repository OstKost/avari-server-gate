import type { Node, NodeDiagnostic, ProbeCheck } from '../api/types';
import type { Tone } from '../ds/ui';

export type NodeHealthState = Node['health']['state'];
export type DiagnosticBlockType = NodeDiagnostic['block_type'];
export type ProbeOutcome = ProbeCheck['outcome'];
export type ProbeLayer = ProbeCheck['layer'];

/** Итоговый статус доступности для пользователя (без деталей блокировки). */
export function nodeEffectiveHealth(node: Pick<Node, 'health' | 'diagnostics'>): NodeHealthState {
  return node.diagnostics?.effective_health ?? node.health.state;
}

export function effectiveHealthTone(health: NodeHealthState): Tone {
  if (health === 'healthy') return 'success';
  if (health === 'unhealthy') return 'danger';
  return 'warning';
}

export function effectiveHealthLabel(health: NodeHealthState): string {
  if (health === 'healthy') return 'Доступен';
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

export function blockTypeTone(blockType: DiagnosticBlockType | undefined | null): Tone {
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
      return 'Заблокирован';
    case 'degraded':
      return 'Частично недоступен';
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
