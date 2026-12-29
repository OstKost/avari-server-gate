import type { SecretResponse } from '../api/types';
import { FORMAT_EXTENSIONS } from '../generated/protocols';

export function formatDateTime(iso: string | null | undefined, fallback = '—'): string {
  if (!iso) return fallback;
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return fallback;
  try {
    return new Intl.DateTimeFormat('ru-RU', { dateStyle: 'short', timeStyle: 'medium' }).format(date);
  } catch {
    return iso;
  }
}

export function shortId(value: string | null | undefined, visible = 8): string {
  if (!value) return '—';
  return value.length <= visible ? value : `${value.slice(0, visible)}…`;
}

export function sanitizeFilenamePart(value: string): string {
  const cleaned = value
    .toLowerCase()
    .replace(/[^a-z0-9._-]+/g, '-')
    .replace(/^-+|-+$/g, '');
  return cleaned.slice(0, 40) || 'profile';
}

export function secretDownloadExtension(format: SecretResponse['format']): string {
  return FORMAT_EXTENSIONS[format] ?? 'txt';
}

export function quotaLabel(quotas: { active_profiles: number; max_active_profiles: number; max_per_protocol: number }): string {
  return `${quotas.active_profiles} из ${quotas.max_active_profiles} активных · до ${quotas.max_per_protocol} на протокол`;
}
