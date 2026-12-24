import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { buildMockInitData } from '../src/lib/telegram';
import { EXAMPLE_PASSWORDS, IDS, setupHarness } from './helpers';

interface StubWebApp {
  initData: string;
  ready: ReturnType<typeof vi.fn>;
  expand: ReturnType<typeof vi.fn>;
  initDataUnsafe?: never;
}

function stubTelegram(initData: string): StubWebApp {
  const webApp: StubWebApp = { initData, ready: vi.fn(), expand: vi.fn() };
  // Если код попытается прочитать initDataUnsafe, тест упадёт.
  Object.defineProperty(webApp, 'initDataUnsafe', {
    get() {
      throw new Error('initDataUnsafe must not be used');
    },
  });
  window.Telegram = { WebApp: webApp as unknown as NonNullable<typeof window.Telegram>['WebApp'] };
  return webApp;
}

afterEach(() => {
  delete window.Telegram;
  document.querySelectorAll('script[data-telegram-sdk]').forEach((el) => el.remove());
});

describe('Telegram Mini App (/tma)', () => {
  it('loads Telegram WebApp SDK only in TMA, calls ready/expand, sends raw initData (never initDataUnsafe), shows profiles/QR', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    const raw = buildMockInitData('100000002', 'example_demo_tg');
    const wa = stubTelegram(raw);
    h.renderApp('/tma');

    await screen.findByRole('heading', { name: 'Мои профили' });
    expect(wa.ready).toHaveBeenCalledTimes(1);
    expect(wa.expand).toHaveBeenCalledTimes(1);

    const initCall = h.mockFetch.calls.find((c) => c.path === '/v1/auth/telegram/initdata')!;
    expect(initCall.method).toBe('POST');
    expect(JSON.parse(initCall.body!)).toEqual({ init_data: raw });
    expect(initCall.body).not.toContain('initDataUnsafe');
    // SDK не подключается скриптом, если Telegram.WebApp уже доступен
    expect(document.querySelector('script[src*="telegram.org"]')).toBeNull();

    // Тот же список профилей и статусы, что и в вебе
    expect(await screen.findByText('Ноутбук')).toBeInTheDocument();
    expect(screen.getByText('не работает / сервер недоступен')).toBeInTheDocument();
    expect(screen.getByText(/1 Exit — резервный Exit недоступен/)).toBeInTheDocument();

    // Для роли user админ-функции скрыты
    expect(screen.queryByText(/административные функции/i)).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Открыть админ-панель' })).not.toBeInTheDocument();

    // Локальная карточка профиля с QR/секретом (тот же POST + no-store + очистка)
    await user.click(within(screen.getByTestId(`profile-${IDS.profileLaptop}`)).getByRole('button', { name: 'QR и скачать' }));
    await screen.findByRole('heading', { name: 'Ноутбук' });
    await user.click(screen.getByRole('button', { name: 'Показать QR и скачать' }));
    expect(await screen.findByTestId('secret-payload')).toHaveTextContent('EXAMPLE_ONLY_NOT_A_REAL_SECRET');
    expect(await screen.findByAltText('QR-код профиля')).toBeInTheDocument();
    const secretCall = h.mockFetch.calls.find((c) => c.path.includes('/secret'))!;
    expect(secretCall.method).toBe('POST');
    expect(secretCall.path).toBe(`/v1/profiles/${IDS.profileLaptop}/secret`);
    await user.click(screen.getByRole('button', { name: 'Скрыть секрет' }));
    await waitFor(() => expect(screen.queryByTestId('secret-payload')).not.toBeInTheDocument());
  });

  it('does not load Telegram SDK or any external scripts in web mode', async () => {
    const h = setupHarness();
    h.renderApp('/start');
    await screen.findByRole('heading', { name: 'Avari VPN — доступ по заявке' });
    expect(document.querySelector('script[src*="telegram.org"]')).toBeNull();
    const externalScripts = Array.from(document.querySelectorAll('script[src]')).filter((s) => {
      const src = s.getAttribute('src') ?? '';
      return /^https?:\/\//.test(src);
    });
    expect(externalScripts).toHaveLength(0);
  });

  it('binds Telegram ID via one-time code and then logs in with raw initData', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    // demo2 не привязан к Telegram; имитируем код, выданный в веб-кабинете
    h.engine.state.codes.push({
      code: 'LINK-TEST01',
      purpose: 'telegram_link',
      user_id: IDS.demo2,
      expires_at: Date.now() + 10 * 60_000,
      used: false,
    });
    const raw = buildMockInitData('555000003', 'demo2_new_tg');
    stubTelegram(raw);
    h.renderApp('/tma');

    expect(await screen.findByRole('heading', { name: 'Привязка Telegram' })).toBeInTheDocument();
    expect(screen.getByText('Telegram ID не привязан')).toBeInTheDocument();
    await user.type(screen.getByLabelText('Одноразовый код привязки'), 'LINK-TEST01');
    await user.click(screen.getByRole('button', { name: 'Привязать Telegram' }));

    await screen.findByRole('heading', { name: 'Мои профили' });
    const linkCall = h.mockFetch.calls.find((c) => c.path === '/v1/auth/telegram/link')!;
    expect(JSON.parse(linkCall.body!)).toEqual({ init_data: raw, code: 'LINK-TEST01' });
    expect(h.engine.state.users.find((u) => u.user_id === IDS.demo2)!.telegram_user_id).toBe('555000003');
    // После привязки автоматически выполнен повторный вход по тому же сырому initData
    expect(h.mockFetch.calls.filter((c) => c.path === '/v1/auth/telegram/initdata')).toHaveLength(2);
    expect(screen.getByText('demo2')).toBeInTheDocument();
    expect(screen.getByText(/Профилей пока нет/)).toBeInTheDocument();
  });

  it('shows invalid initData error without retry loop, and admin link only for role=admin', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    const bad = 'user=%7B%22id%22%3A100000002%7D&auth_date=1&query_id=EXAMPLE&hash=mock-bad';
    const wa = stubTelegram(bad);
    const view = h.renderApp('/tma');
    expect(await screen.findByText('Данные Telegram недействительны')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Повторить вход' })).toBeInTheDocument();
    expect(wa.ready).toHaveBeenCalled();
    await new Promise((resolve) => setTimeout(resolve, 350));
    expect(h.mockFetch.calls.filter((c) => c.path === '/v1/auth/telegram/initdata')).toHaveLength(1);
    view.unmount();

    // Админ: видит админ-функции и может открыть админ-панель
    const h2 = setupHarness();
    const rawAdmin = buildMockInitData('100000001', 'example_admin_tg');
    stubTelegram(rawAdmin);
    h2.renderApp('/tma');
    await screen.findByRole('heading', { name: 'Мои профили' });
    expect(screen.getByText(/Доступны административные функции/)).toBeInTheDocument();
    const adminLink = screen.getByRole('link', { name: 'Открыть админ-панель' });
    await user.click(adminLink);
    await screen.findByRole('heading', { name: 'Очередь заявок' });
    expect(screen.getByText('waiting_user')).toBeInTheDocument();
  });

  it('offers Direct when cascade is unavailable in TMA', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    h.engine.setNodeUnavailable('rivendell');
    const raw = buildMockInitData('100000002', 'example_demo_tg');
    stubTelegram(raw);
    h.renderApp('/tma');
    await screen.findByRole('heading', { name: 'Мои профили' });
    await screen.findByText('Ноутбук');
    await user.click(screen.getByRole('radio', { name: /Cascade/ }));
    expect(await screen.findByText('Каскад недоступен')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Создать Direct' }));
    expect(screen.getByRole('radio', { name: /^Direct/ })).toBeChecked();
  });

  it('web Security page issues one-time Telegram link code (no-store, cleared on hide)', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    h.engine.state.users.find((u) => u.user_id === IDS.demo)!.telegram_user_id = null;
    h.engine.state.users.find((u) => u.user_id === IDS.demo)!.telegram_username = null;
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    h.renderApp('/app/security');
    await screen.findByRole('heading', { name: 'Безопасность аккаунта' });
    h.mockFetch.calls.length = 0;
    await user.click(screen.getByRole('button', { name: 'Получить код привязки' }));
    const codeEl = await screen.findByTestId('telegram-link-code');
    const code = codeEl.textContent!.trim();
    expect(code).toMatch(/^LINK-/);
    expect(screen.getByText('no-store')).toBeInTheDocument();
    const call = h.mockFetch.calls.find((c) => c.path === '/v1/me/telegram/link-code')!;
    expect(call.method).toBe('POST');
    expect(call.headers.authorization).toMatch(/^Bearer /);
    const generated = h.engine.state.codes.find((c) => c.code === code);
    expect(generated?.purpose).toBe('telegram_link');
    expect(h.engine.state.codes.length).toBeGreaterThan(0);

    await user.click(screen.getByRole('button', { name: 'Скрыть код' }));
    await waitFor(() => expect(screen.queryByTestId('telegram-link-code')).not.toBeInTheDocument());
    expect(document.body.innerHTML).not.toContain(code);
    expect(window.location.href).not.toContain(code);
    expect(localStorage.length).toBe(0);
    expect(sessionStorage.length).toBe(0);
  });
});
