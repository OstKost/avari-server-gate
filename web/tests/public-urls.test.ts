import { describe, expect, it } from 'vitest';
import { pageTitleFor } from '../src/lib/pageTitle';
import { PASSKEY_ORIGIN, PUBLIC_ORIGIN, passkeysAvailableOnHost } from '../src/lib/publicUrls';

describe('public hosts and titles', () => {
  it('keeps keys.avari.dev as the public origin and cp.avari.dev as the passkey host', () => {
    expect(PUBLIC_ORIGIN).toBe('https://keys.avari.dev');
    expect(PASSKEY_ORIGIN).toBe('https://cp.avari.dev');
  });

  it('allows passkeys on cp and local dev, but not on keys.avari.dev', () => {
    expect(passkeysAvailableOnHost('cp.avari.dev')).toBe(true);
    expect(passkeysAvailableOnHost('localhost')).toBe(true);
    expect(passkeysAvailableOnHost('keys.avari.dev')).toBe(false);
    expect(passkeysAvailableOnHost('evil.example')).toBe(false);
  });

  it('returns distinct, user-facing titles for app and admin routes', () => {
    expect(pageTitleFor('/')).toBe('Avari Keys — личный кабинет и ключи доступа');
    expect(pageTitleFor('/app')).toBe('Мои ключи — Avari Keys');
    expect(pageTitleFor('/mcp-guide')).toBe('MCP для AI-агентов — Avari Keys');
    expect(pageTitleFor('/admin/users')).toBe('Пользователи — Avari Server Gate');
    expect(pageTitleFor('/app/profiles/abc')).toBe('Профиль — Avari Keys');
    expect(pageTitleFor('/unknown')).toBe('Страница не найдена — Avari Keys');
  });
});
