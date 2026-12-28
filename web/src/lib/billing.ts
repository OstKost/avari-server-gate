import type { BillingTransaction, MyUsageResponse } from '../api/types';

export const BILLING_ROLE_LABELS: Record<string, string> = {
  standard: 'Стандарт',
  premium: 'Премиум',
  exclusive: 'Эксклюзив',
};

export function billingRoleLabel(role: string | null | undefined): string {
  return BILLING_ROLE_LABELS[role ?? 'standard'] ?? role ?? 'Стандарт';
}

export function formatTrafficBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 Б';
  const units = ['Б', 'КиБ', 'МиБ', 'ГиБ', 'ТиБ'];
  let value = bytes;
  let i = 0;
  while (value >= 1024 && i < units.length - 1) {
    value /= 1024;
    i++;
  }
  return `${value >= 100 ? Math.round(value) : value.toFixed(1)} ${units[i]}`;
}

/** Трафик профиля из /v1/me/usage; null — данные ещё не загружены или недоступны. */
export function profileTrafficBytes(usage: MyUsageResponse | null, profileId: string): number | null {
  if (!usage) return null;
  return usage.profiles.find((item) => item.profile_id === profileId)?.traffic_bytes ?? 0;
}

/** Безопасный вывод трафика: вместо 0 Б до загрузки показываем «—». */
export function formatTrafficValue(bytes: number | null): string {
  return bytes === null ? '—' : formatTrafficBytes(bytes);
}

export function billingTransactionTitle(tx: BillingTransaction): string {
  if (tx.kind === 'topup') return 'Пополнение баланса';
  if (tx.kind === 'adjustment') return 'Корректировка баланса';
  return `Списание${tx.charge_date ? ` · ${tx.charge_date}` : ''}`;
}
