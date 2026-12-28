/**
 * Загрузка официального Telegram WebApp SDK.
 * Скрипт подключается ТОЛЬКО в TMA-режиме; в обычном вебе внешние источники не загружаются.
 * Используется только сырой `Telegram.WebApp.initData`; `initDataUnsafe` не читается.
 */
export const TELEGRAM_SDK_URL = 'https://telegram.org/js/telegram-web-app.js';

export interface TelegramWebAppLike {
  initData: string;
  ready: () => void;
  expand: () => void;
  openTelegramLink?: (url: string) => void;
  openLink?: (url: string) => void;
}

declare global {
  interface Window {
    Telegram?: {
      WebApp?: TelegramWebAppLike & Record<string, unknown>;
    };
  }
}

export function getTelegramWebApp(): TelegramWebAppLike | null {
  const wa = typeof window !== 'undefined' ? window.Telegram?.WebApp : undefined;
  if (!wa || typeof wa.initData !== 'string' || typeof wa.ready !== 'function' || typeof wa.expand !== 'function') {
    return null;
  }
  return wa;
}

function loadScript(src: string, doc: Document): Promise<void> {
  return new Promise((resolve, reject) => {
    const existing = doc.querySelector<HTMLScriptElement>(`script[data-telegram-sdk="1"]`);
    if (existing) {
      if (existing.dataset.loaded === '1') resolve();
      else {
        const timer = setTimeout(() => reject(new Error('Telegram SDK load timeout')), 8000);
        existing.addEventListener(
          'load',
          () => {
            clearTimeout(timer);
            resolve();
          },
          { once: true },
        );
        existing.addEventListener(
          'error',
          () => {
            clearTimeout(timer);
            reject(new Error('Telegram SDK load failed'));
          },
          { once: true },
        );
      }
      return;
    }
    const script = doc.createElement('script');
    script.src = src;
    script.async = true;
    script.dataset.telegramSdk = '1';
    const timer = setTimeout(() => reject(new Error('Telegram SDK load timeout')), 8000);
    script.addEventListener(
      'load',
      () => {
        clearTimeout(timer);
        script.dataset.loaded = '1';
        resolve();
      },
      { once: true },
    );
    script.addEventListener(
      'error',
      () => {
        clearTimeout(timer);
        reject(new Error('Telegram SDK load failed'));
      },
      { once: true },
    );
    doc.head.appendChild(script);
  });
}

export async function initTelegramWebApp(doc: Document = document): Promise<TelegramWebAppLike | null> {
  let wa = getTelegramWebApp();
  if (!wa) {
    try {
      await loadScript(TELEGRAM_SDK_URL, doc);
    } catch {
      return null;
    }
    wa = getTelegramWebApp();
  }
  if (!wa) return null;
  wa.ready();
  wa.expand();
  return wa;
}

/** Открывает чат с ботом внутри Telegram (если доступно) или в новой вкладке. */
export function openTelegramBotChat(botUsername: string): void {
  const username = botUsername.replace(/^@/, '').trim();
  if (!username) return;
  const url = `https://t.me/${encodeURIComponent(username)}`;
  const wa = getTelegramWebApp();
  try {
    if (wa?.openTelegramLink) {
      wa.openTelegramLink(url);
      return;
    }
  } catch {
    // fall through to window.open
  }
  window.open(url, '_blank', 'noopener,noreferrer');
}

/** Открывает внешний HTTPS-адрес внутри Telegram или в новой вкладке браузера. */
export function openExternalLink(url: string): void {
  const wa = getTelegramWebApp();
  try {
    if (wa?.openLink) {
      wa.openLink(url);
      return;
    }
  } catch {
    // fall through to window.open
  }
  window.open(url, '_blank', 'noopener,noreferrer');
}

/** Сырая строка initData (query-string) для серверной HMAC-проверки. */
export function readRawInitData(wa: TelegramWebAppLike | null): string {
  if (!wa) return '';
  return typeof wa.initData === 'string' ? wa.initData : '';
}

/**
 * Только для mock/dev-демонстрации TMA в обычном браузере: формирует фиктивный
 * сырой initData, который принимает mock CP (структурная проверка, без HMAC).
 * В прод-сборке кнопка недоступна, а реальный CP проверяет подпись бота.
 */
export function buildMockInitData(telegramUserId: string, username = 'example_tg', nowMs = Date.now()): string {
  const user = encodeURIComponent(JSON.stringify({ id: Number(telegramUserId), first_name: 'Example', username }));
  const authDate = Math.floor(nowMs / 1000);
  return `user=${user}&auth_date=${authDate}&query_id=EXAMPLE_QUERY&hash=mock-example-signature`;
}

export function isMockMode(): boolean {
  return Boolean(import.meta.env.DEV) || import.meta.env.VITE_MOCK === '1';
}
