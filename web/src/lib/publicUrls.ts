/**
 * Публичные адреса Avari Keys.
 *
 * keys.avari.dev — основной пользовательский адрес и адрес для ссылок/превью.
 * cp.avari.dev   — второй адрес того же приложения и origin для passkey (WebAuthn).
 *
 * В браузере ссылки на MCP и подписи хоста строятся от текущего origin,
 * чтобы оставаться корректными на обоих адресах.
 */
export const PUBLIC_ORIGIN = 'https://keys.avari.dev';
export const PASSKEY_ORIGIN = 'https://cp.avari.dev';

function currentLocation(): Location | null {
  if (typeof window === 'undefined') return null;
  const loc = window.location;
  if (!loc || (loc.protocol !== 'https:' && loc.protocol !== 'http:')) return null;
  return loc;
}

export function siteOrigin(): string {
  return currentLocation()?.origin ?? PUBLIC_ORIGIN;
}

export function siteHost(): string {
  const loc = currentLocation();
  if (loc?.host) return loc.host;
  return new URL(PUBLIC_ORIGIN).host;
}

export function mcpUrl(): string {
  return `${siteOrigin()}/mcp`;
}

export function mcpGuideUrl(): string {
  return `${siteOrigin()}/mcp-guide`;
}

export function mcpPromptUrl(): string {
  return `${siteOrigin()}/mcp-agent-prompt.txt`;
}

/**
 * Passkey привязаны к домену cp.avari.dev (RP ID). На keys.avari.dev их
 * создание и вход недоступны; локальный dev и тесты считаем совместимыми.
 */
export function passkeysAvailableOnHost(hostname?: string): boolean {
  const host = hostname ?? currentLocation()?.hostname ?? '';
  return host === 'cp.avari.dev' || host === 'localhost' || host === '127.0.0.1' || host === '::1';
}
