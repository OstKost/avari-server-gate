import type { Node, Operation } from '../../../api/types';
import { shortId } from '../../../lib/format';

export const OP_STATUS_TONE: Record<string, 'success' | 'warning' | 'danger' | 'info' | 'neutral'> = {
  applied: 'success',
  pending: 'warning',
  dispatched: 'info',
  failed: 'danger',
  unknown: 'neutral',
};

export function opTarget(op: Operation): string {
  if (op.profile_id) return shortId(op.profile_id, 12);
  if (op.node_id) return shortId(op.node_id, 12);
  if (op.user_id) return shortId(op.user_id, 12);
  return '—';
}

export function nodeMaxCapacityPercent(node: Node): number | null {
  let maxPercent: number | null = null;
  for (const cap of node.capabilities) {
    if (!cap.max_credentials || cap.max_credentials <= 0) continue;
    const percent = Math.round(((cap.current_credentials ?? 0) / cap.max_credentials) * 100);
    maxPercent = maxPercent === null ? percent : Math.max(maxPercent, percent);
  }
  return maxPercent;
}

export interface NodeIssue {
  node: Node;
  affectedProfiles: number;
}

export interface CapacityIssue {
  node: Node;
  protocol: string;
  current: number;
  max: number;
  percent: number;
}
