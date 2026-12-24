/**
 * Политики безопасности для статики Control Plane Web (`https://cp.avari.dev`).
 * Единственный разрешённый сторонний источник — официальный Telegram WebApp SDK
 * (https://telegram.org), и он загружается только в TMA-режиме (`/tma`).
 * Никаких CDN, внешних шрифтов, аналитики и QR-сервисов.
 */
export const CONTENT_SECURITY_POLICY = [
  "default-src 'self'",
  "script-src 'self' https://telegram.org",
  "style-src 'self' 'unsafe-inline'",
  "img-src 'self' data: blob:",
  "font-src 'self'",
  "connect-src 'self'",
  "object-src 'none'",
  "base-uri 'self'",
  "form-action 'self'",
  "frame-ancestors 'self'",
].join('; ');

/**
 * Dev-режим Vite: React Refresh вставляет inline-preamble и HMR использует WebSocket.
 * Внешние источники всё те же (только telegram.org для SDK); в прод-сборке эта политика не используется.
 */
export const DEV_CONTENT_SECURITY_POLICY = [
  "default-src 'self'",
  "script-src 'self' 'unsafe-inline' https://telegram.org",
  "style-src 'self' 'unsafe-inline'",
  "img-src 'self' data: blob:",
  "font-src 'self'",
  "connect-src 'self' ws: wss:",
  "object-src 'none'",
  "base-uri 'self'",
  "form-action 'self'",
  "frame-ancestors 'self'",
].join('; ');

export const REFERRER_POLICY = 'no-referrer';

export const SECURITY_HEADERS: Record<string, string> = {
  'Content-Security-Policy': CONTENT_SECURITY_POLICY,
  'Referrer-Policy': REFERRER_POLICY,
  'X-Content-Type-Options': 'nosniff',
  'X-Frame-Options': 'DENY',
  'Permissions-Policy': 'camera=(), microphone=(), geolocation=(), payment=(), usb=()',
};
