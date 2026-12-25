import type { Protocol, Route } from '../../api/types';

export const SERVER_COUNTRY: Record<string, string> = {
  Rivendell: 'RU',
  Bree: 'NL',
  Narsil: 'US',
  Angmar: 'NL',
  Isengard: 'FI',
  Mithlond: 'JP',
};

export const PROTO_SHORT: Record<Protocol, string> = {
  awg: 'AWG',
  hy2: 'Hy2',
  mieru: 'Mieru',
};

export const PROTO_LABEL: Record<Protocol, string> = {
  awg: 'AmneziaWG',
  hy2: 'Hysteria 2',
  mieru: 'Mieru',
};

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

export function buildProfileName(parts: {
  serverName: string;
  country: string;
  protocol: Protocol;
  route: Route;
  device: DeviceId;
}): string {
  const server = parts.serverName || 'Auto';
  const cc = (parts.country || SERVER_COUNTRY[parts.serverName] || 'XX').toUpperCase();
  const proto = PROTO_SHORT[parts.protocol] ?? parts.protocol;
  const route = parts.route === 'cascade' ? 'Cascade' : 'Direct';
  const device = DEVICES.find((d) => d.id === parts.device)?.name ?? 'Phone';
  return [server, cc, proto, route, device].join('-');
}

export function suggestProfileNames(
  parts: { serverName: string; country: string; protocol: Protocol; route: Route; device: DeviceId },
  existingNames: string[],
  currentName: string,
): string[] {
  const existing = new Set(existingNames.map((n) => n.trim().toLowerCase()).filter(Boolean));
  const base = buildProfileName(parts);
  const out: string[] = [];
  const seen = new Set<string>([currentName.trim().toLowerCase()]);
  const push = (name: string) => {
    const key = name.trim().toLowerCase();
    if (!key || seen.has(key)) return;
    seen.add(key);
    out.push(name);
  };
  if (currentName && currentName.trim().toLowerCase() !== base.toLowerCase()) push(base);
  for (let n = 2; n <= 9; n++) {
    const candidate = `${base}-${n}`;
    if (!existing.has(candidate.toLowerCase())) {
      push(candidate);
      break;
    }
  }
  for (const d of DEVICES) {
    if (d.id !== parts.device) push(buildProfileName({ ...parts, device: d.id }));
    if (out.length >= 4) break;
  }
  for (const proto of ['awg', 'hy2', 'mieru'] as Protocol[]) {
    if (proto !== parts.protocol) push(buildProfileName({ ...parts, protocol: proto }));
  }
  push(buildProfileName({ ...parts, route: parts.route === 'cascade' ? 'direct' : 'cascade' }));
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
