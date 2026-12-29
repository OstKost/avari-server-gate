import type { Profile, Protocol, Route } from '../../api/types';
import {
  PROTOCOL_CODES,
  PROTOCOL_LABELS,
  PROTOCOL_SHORT_LABELS,
  PROTOCOLS,
} from '../../generated/protocols';

export const SERVER_COUNTRY: Record<string, string> = {
  Mirkwood: 'RU',
  Rivendell: 'RO',
  Bree: 'DE',
  Fangorn: 'CZ',
  Angmar: 'FI',
  Isengard: 'DE',
  Dolguldur: 'US',
  Narsil: 'NL',
  Mithlond: 'NL',
  Entmoot: 'NL',
};

export const PROTO_SHORT: Record<Protocol, string> = PROTOCOL_SHORT_LABELS;
export const PROTO_LABEL: Record<Protocol, string> = PROTOCOL_LABELS;

export type DeviceId = 'phone' | 'laptop' | 'pc' | 'tablet' | 'router' | 'tv';

export const DEVICES: Array<{ id: DeviceId; name: string; label: string }> = [
  { id: 'phone', name: 'Phone', label: 'Phone — телефон' },
  { id: 'laptop', name: 'Laptop', label: 'Laptop — ноутбук' },
  { id: 'pc', name: 'PC', label: 'PC — компьютер' },
  { id: 'tablet', name: 'Tablet', label: 'Tablet — планшет' },
  { id: 'router', name: 'Router', label: 'Router — роутер' },
  { id: 'tv', name: 'TV', label: 'TV — телевизор' },
];

export const DEVICE_ICONS: Record<DeviceId, string> = {
  phone: 'phone',
  laptop: 'laptop',
  pc: 'hard-drive',
  tablet: 'tablet',
  router: 'router',
  tv: 'tv',
};

export function guessDevice(label: string | null | undefined): DeviceId {
  const l = (label ?? '').toLowerCase();
  if (/ноут|laptop|macbook|макбук/.test(l)) return 'laptop';
  if (/телефон|phone|android|iphone|айфон/.test(l)) return 'phone';
  if (/планшет|tablet|ipad|айпад/.test(l)) return 'tablet';
  if (/роутер|router|wi-?fi/.test(l)) return 'router';
  if (/телевизор|\btv\b|приставк/.test(l)) return 'tv';
  if (/пк|pc|компьютер|desktop|windows|linux|mac/.test(l)) return 'pc';
  return 'pc';
}

export function deviceIcon(label: string | null | undefined): string {
  return DEVICE_ICONS[guessDevice(label)];
}

export function deviceIconLabel(device: DeviceId): string {
  const map: Record<DeviceId, string> = {
    phone: 'Телефон',
    laptop: 'Ноутбук',
    pc: 'Компьютер',
    tablet: 'Планшет',
    router: 'Роутер',
    tv: 'Телевизор',
  };
  return map[device];
}

export const NODE_CODES: Record<string, string> = {
  mirkwood: 'mw',
  rivendell: 'rv',
  bree: 'br',
  narsil: 'ns',
  angmar: 'ag',
  isengard: 'is',
  mithlond: 'mt',
};

export const PROTO_CODES: Record<Protocol, string> = PROTOCOL_CODES;

export const DEVICE_CODES: Record<DeviceId, string> = {
  phone: 'ph',
  laptop: 'lt',
  pc: 'pc',
  tablet: 'tb',
  router: 'rt',
  tv: 'tv',
};

export interface ProfileNameParts {
  serverName: string;
  country?: string;
  protocol: Protocol;
  route: Route;
  device: DeviceId;
}

/** 2-буквенный код узла: фиксированная таблица или первые 2 ASCII-символа имени. */
export function profileNodeCode(serverName: string): string {
  const key = (serverName || '').trim().toLowerCase();
  const known = NODE_CODES[key];
  if (known) return known;
  const compact = key.replace(/[^a-z0-9]/g, '').slice(0, 2);
  if (compact.length === 0) return 'nd';
  if (compact.length === 1) return `${compact}x`;
  return compact;
}

/**
 * База технического имени без порядкового номера: {node}-{proto}-{route}-{dev}.
 * Итоговое имя: {base}{nn}, например `rv-awg-d-ph01` (≤15 ASCII-символов).
 */
export function profileNameBase(parts: ProfileNameParts): string {
  const node = profileNodeCode(parts.serverName || 'Auto');
  const proto = PROTO_CODES[parts.protocol] ?? 'xx';
  const route = parts.route === 'cascade' ? 'c' : 'd';
  const dev = DEVICE_CODES[parts.device] ?? 'pc';
  return `${node}-${proto}-${route}-${dev}`;
}

export function buildProfileName(parts: ProfileNameParts, sequence = 1): string {
  const seq = sequence < 1 ? 1 : sequence;
  const suffix = seq <= 99 ? String(seq).padStart(2, '0') : String(seq);
  return `${profileNameBase(parts)}${suffix}`;
}

/** Следующее техническое имя для профиля с учётом уже занятых имён. */
export function nextProfileName(parts: ProfileNameParts, existingNames: Array<string | null | undefined>): string {
  const base = profileNameBase(parts);
  let max = 0;
  for (const raw of existingNames) {
    const name = (raw ?? '').trim();
    if (!name.startsWith(base)) continue;
    const suffix = name.slice(base.length);
    if (!/^\d+$/.test(suffix)) continue;
    const n = Number(suffix);
    if (n > max) max = n;
  }
  return buildProfileName(parts, max + 1);
}

/** Каноническое техническое имя профиля из API или локальный fallback. */
export function profileTechnicalName(profile: Profile): string {
  if (profile.technical_name) return profile.technical_name;
  return buildProfileName({
    serverName: profile.node.display_name || 'Node',
    country: profile.country,
    protocol: profile.protocol,
    route: profile.route,
    device: guessDevice(profile.label),
  });
}

/**
 * Безопасная база имени файла для импорта в AmneziaWG/WireGuard:
 * до расширения `.conf` допустимы 1–15 ASCII-символов `A-Za-z0-9_=+.-`.
 * Браузер может добавить к повторной загрузке ` (1)` — это уже за пределами
 * имени, поэтому в UI показываем ожидаемое имя файла и правило переименования.
 */
export const AWG_CLIENT_NAME_MAX = 15;

export function sanitizeAwgImportBaseName(raw: string): string {
  const safe = raw
    .trim()
    .replace(/[^A-Za-z0-9_=+.-]+/g, '-')
    .replace(/^[-.]+|[-.]+$/g, '')
    .slice(0, AWG_CLIENT_NAME_MAX)
    .replace(/[-.]+$/g, '');
  return safe || 'avari-awg';
}

export function profileDownloadBaseName(profile: Profile): string {
  const base = profileTechnicalName(profile);
  return profile.protocol === 'awg' ? sanitizeAwgImportBaseName(base) : base;
}

export function suggestProfileNames(
  parts: ProfileNameParts,
  existingNames: string[],
  currentName: string,
): string[] {
  const out: string[] = [];
  const seen = new Set<string>([currentName.trim().toLowerCase()]);
  const add = (nextParts: ProfileNameParts) => {
    const candidate = nextProfileName(nextParts, [...existingNames, ...out]);
    const key = candidate.toLowerCase();
    if (!key || seen.has(key)) return;
    seen.add(key);
    out.push(candidate);
  };
  add(parts);
  for (const d of DEVICES) {
    if (d.id !== parts.device) add({ ...parts, device: d.id });
    if (out.length >= 4) break;
  }
  for (const proto of [...PROTOCOLS].reverse()) {
    if (proto !== parts.protocol) add({ ...parts, protocol: proto });
  }
  add({ ...parts, route: parts.route === 'cascade' ? 'direct' : 'cascade' });
  return out.slice(0, 7);
}

/** Примеры названий новых ключей: подсказки подставляются случайно. */
export const KEY_TITLE_EXAMPLES = [
  'Роутер',
  'Телефон',
  'ПК',
  'Жена',
  'Мама',
  'Дед Мороз',
  'Снегурочка',
  'Папа',
  'Ноутбук',
  'Планшет',
] as const;

export function randomKeyTitleExample(exclude?: string): string {
  const pool = exclude ? KEY_TITLE_EXAMPLES.filter((n) => n !== exclude) : [...KEY_TITLE_EXAMPLES];
  const list = pool.length ? pool : [...KEY_TITLE_EXAMPLES];
  return list[Math.floor(Math.random() * list.length)] ?? 'Мама';
}

export function randomKeyTitleSuggestions(count = 4, exclude?: string): string[] {
  const pool = [...KEY_TITLE_EXAMPLES].filter((n) => n !== exclude);
  for (let i = pool.length - 1; i > 0; i--) {
    const j = Math.floor(Math.random() * (i + 1));
    [pool[i], pool[j]] = [pool[j]!, pool[i]!];
  }
  return pool.slice(0, Math.min(count, pool.length));
}
