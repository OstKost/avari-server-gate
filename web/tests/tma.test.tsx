import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { buildMockInitData } from '../src/lib/telegram';
import { EXAMPLE_PASSWORDS, IDS, setupHarness } from './helpers';

interface StubWebApp {
  initData: string;
  ready: ReturnType<typeof vi.fn>;
  expand: ReturnType<typeof vi.fn>;
  openLink: ReturnType<typeof vi.fn>;
  initDataUnsafe?: never;
}

function stubTelegram(initData: string): StubWebApp {
  const webApp: StubWebApp = { initData, ready: vi.fn(), expand: vi.fn(), openLink: vi.fn() };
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
  it('renders the authenticated CP coarse availability without administrative diagnostics', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    h.engine.setNodeDiagnostics('bree', {
      verdict: 'degraded', block_type: 'tspu', summary: 'ADMIN_ONLY_SAMPLE',
      confidence: 'high', checked_at: new Date().toISOString(), stale: false,
      effective_health: 'degraded', checks: [],
    });
    stubTelegram(buildMockInitData('100000002', 'example_demo_tg'));
    h.renderApp('/tma');
    await screen.findByRole('heading', { name: 'Мои профили' });
    await user.click(screen.getByRole('button', { name: 'Мониторинг' }));
    const row = await screen.findByRole('button', { name: /Bree.*Частично доступен/i });
    expect(row).toBeVisible();
    expect(h.mockFetch.calls.some((call) => call.path === '/v1/availability')).toBe(true);
    expect(screen.queryByText(/ADMIN_ONLY_SAMPLE|Mithlond/)).not.toBeInTheDocument();
  });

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
    await waitFor(() =>
      expect(
        h.mockFetch.calls.some(
          (c) => c.path === '/v1/me/visits' && c.method === 'POST' && JSON.parse(c.body ?? '{}').surface === 'tma',
        ),
      ).toBe(true),
    );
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

  it('shows real billing balance and sends a payment notice in the pay tab', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    stubTelegram(buildMockInitData('100000002', 'example_demo_tg'));
    h.renderApp('/tma');
    await screen.findByRole('heading', { name: 'Мои профили' });

    const tabbar = screen.getByRole('navigation', { name: 'Основная навигация' });
    await user.click(within(tabbar).getByRole('button', { name: 'Оплата' }));

    await screen.findByRole('heading', { name: 'Оплата' });
    expect(await screen.findByTestId('tma-billing-balance')).toHaveTextContent('320');
    expect(screen.getByTestId('tma-billing-requisites')).toHaveTextContent('СБП по номеру');
    expect(document.body.textContent).not.toMatch(/444444\s*₮/);

    await user.type(screen.getByLabelText(/Сумма пополнения/), '250');
    await user.click(screen.getByRole('button', { name: 'Я пополнил' }));
    expect(await screen.findByText(/Сообщение о пополнении отправлено/)).toBeInTheDocument();
    await waitFor(() => expect(h.engine.state.billing?.notices).toHaveLength(1));
    expect(h.engine.state.billing?.notices[0]?.amount_lmt).toBe(250);
    expect(h.engine.state.billing?.notices[0]?.user_id).toBe(IDS.demo);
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
    // Привязка сразу выдаёт сессию: повторный вход по тому же initData не нужен.
    expect(h.mockFetch.calls.filter((c) => c.path === '/v1/auth/telegram/initdata')).toHaveLength(1);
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
    h.engine.setNodeUnavailable('mirkwood');
    const raw = buildMockInitData('100000002', 'example_demo_tg');
    stubTelegram(raw);
    h.renderApp('/tma');
    await screen.findByRole('heading', { name: 'Мои профили' });
    await screen.findByText('Ноутбук');
    await user.click(screen.getByRole('button', { name: 'Создать ключ' }));
    const dialog = await screen.findByRole('dialog', { name: 'Создать ключ' });
    await user.click(within(dialog).getByRole('button', { name: 'Каскад' }));
    expect((await within(dialog).findAllByText('Каскад недоступен')).length).toBeGreaterThan(0);
    await user.click(within(dialog).getByRole('button', { name: 'Создать Direct' }));
    expect(within(dialog).getByRole('button', { name: 'Прямой' })).toHaveAttribute('aria-pressed', 'true');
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

  it('updates the read-only profile name preview from title and parameters', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    stubTelegram(buildMockInitData('100000002', 'example_demo_tg'));
    h.renderApp('/tma');
    await screen.findByRole('heading', { name: 'Мои профили' });
    await user.click(screen.getByRole('button', { name: 'Создать ключ' }));
    const dialog = await screen.findByRole('dialog', { name: 'Создать ключ' });
    const preview = within(dialog).getByTestId('create-key-profile-name');
    expect(preview.textContent).toMatch(/^[a-z0-9]{2}-awg-d-pc\d{2}$/);
    expect(preview.textContent!.length).toBeLessThanOrEqual(15);

    const titleInput = within(dialog).getByLabelText(/Название ключа/);
    await user.type(titleInput, 'Телефон');
    expect(preview.textContent).toMatch(/-d-ph\d{2}$/);

    await user.click(within(dialog).getByLabelText('Протокол'));
    await user.click(screen.getByRole('option', { name: /Hysteria 2/i }));
    expect(preview.textContent).toContain('-hy2-d-');
    expect(preview.textContent).toMatch(/-d-ph\d{2}$/);

    await user.click(within(dialog).getByRole('button', { name: 'Каскад' }));
    expect(preview.textContent).toContain('-hy2-c-');

    await user.clear(titleInput);
    await user.type(titleInput, 'Ноутбук');
    expect(preview.textContent).toMatch(/-hy2-c-lt\d{2}$/);
  });

  it('downloads .conf directly from the TMA key sheet (and offers random title examples)', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    stubTelegram(buildMockInitData('100000002', 'example_demo_tg'));
    const blobs: Array<{ blob: Blob; name: string }> = [];
    const origCreate = URL.createObjectURL;
    const origRevoke = URL.revokeObjectURL;
    URL.createObjectURL = vi.fn((blob: Blob) => {
      blobs.push({ blob, name: '' });
      return `blob:mock-${blobs.length}`;
    }) as typeof URL.createObjectURL;
    URL.revokeObjectURL = vi.fn() as typeof URL.revokeObjectURL;
    const clickSpy = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
      const last = blobs[blobs.length - 1];
      if (last) last.name = this.download;
    });
    try {
      h.renderApp('/tma');
      await screen.findByRole('heading', { name: 'Мои профили' });

      await user.click(screen.getByRole('button', { name: 'Создать ключ' }));
      const dialog = await screen.findByRole('dialog', { name: 'Создать ключ' });
      const titleInput = within(dialog).getByLabelText(/Название ключа/) as HTMLInputElement;
      expect(titleInput.placeholder).toMatch(/^Например, /);
      expect(within(dialog).getByText('Варианты')).toBeInTheDocument();
      await user.click(within(dialog).getByRole('button', { name: 'Отмена' }));

      await user.click(within(screen.getByTestId(`profile-${IDS.profileLaptop}`)).getByRole('button', { name: 'QR и скачать' }));
      await screen.findByRole('heading', { name: 'Ноутбук' });
      await user.click(screen.getByRole('button', { name: 'Скачать .conf' }));
      await waitFor(() => expect(blobs).toHaveLength(1));
      expect(blobs[0]!.name).toMatch(/^br-awg-d-lt01\.conf$/);
      expect(await blobs[0]!.blob.text()).toContain('EXAMPLE_ONLY_NOT_A_REAL_SECRET');
      expect(screen.queryByTestId('secret-payload')).not.toBeInTheDocument();
    } finally {
      clickSpy.mockRestore();
      URL.createObjectURL = origCreate;
      URL.revokeObjectURL = origRevoke;
    }
  });
});

describe('Telegram Mini App MCP entry without extra bottom tabs', () => {
  it('opens MCP actions from the existing Profile sheet and keeps four bottom tabs', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    const actionId = h.engine.seedMcpAction('demo', { protocol: 'awg', route: 'direct', label: 'Ключ из TMA' });
    const before = h.engine.state.profiles.length;
    stubTelegram(buildMockInitData('100000002', 'example_demo_tg'));
    h.renderApp('/tma');
    await screen.findByRole('heading', { name: 'Мои профили' });

    const tabbar = screen.getByRole('navigation', { name: 'Основная навигация' });
    expect(within(tabbar).getAllByRole('button')).toHaveLength(4);
    await user.click(within(tabbar).getByRole('button', { name: 'Профиль' }));
    const mcpRow = await screen.findByTestId('tma-profile-mcp');
    expect(mcpRow).toHaveTextContent('AI-агенты (MCP)');
    await user.click(mcpRow);

    await screen.findByTestId('tma-mcp-sheet');
    const actionEl = await screen.findByTestId(`tma-mcp-action-${actionId}`);
    expect(actionEl).toHaveTextContent(/Ключ из TMA/);
    expect(screen.getByRole('button', { name: 'Скопировать промпт' })).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Открыть инструкцию' })).toHaveAttribute('href', '/mcp-guide');

    await user.type(screen.getByLabelText('Название токена'), 'TMA Agent');
    await user.click(screen.getByRole('button', { name: 'Создать токен' }));
    const createdToken = await screen.findByTestId('tma-mcp-token-created');
    expect(createdToken.textContent).toMatch(/^avm_mock_/);
    expect(screen.getByText('TMA Agent')).toBeInTheDocument();

    await user.click(within(actionEl).getByRole('button', { name: 'Подтвердить' }));
    await waitFor(() => {
      expect(h.engine.state.profiles.slice(before).some((p) => p.label === 'Ключ из TMA')).toBe(true);
    });
    await waitFor(() => expect(screen.queryByTestId(`tma-mcp-action-${actionId}`)).not.toBeInTheDocument());
    // Нижнее меню не изменилось: по-прежнему 4 вкладки.
    expect(document.querySelectorAll('.tma-tabbar__item')).toHaveLength(4);
  });

  it('opens web security for Telegram and Passkey and shows real passkey state without placeholders', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    const wa = stubTelegram(buildMockInitData('100000002', 'example_demo_tg'));
    h.renderApp('/tma');
    await screen.findByRole('heading', { name: 'Мои профили' });

    const tabbar = screen.getByRole('navigation', { name: 'Основная навигация' });
    await user.click(within(tabbar).getByRole('button', { name: 'Профиль' }));
    const dialog = await screen.findByRole('dialog', { name: 'Профиль' });
    await waitFor(() => expect(dialog).toHaveTextContent('Настроено: 1'));
    expect(dialog).toHaveTextContent('@example_demo_tg · управление в веб-кабинете');
    expect(dialog.textContent).not.toContain('444444');
    expect(dialog.textContent).not.toMatch(/lorem/i);
    expect(within(dialog).queryByText('Восстановить стартовый URL')).not.toBeInTheDocument();

    await user.click(within(dialog).getByRole('button', { name: /Telegram/ }));
    expect(wa.openLink).toHaveBeenLastCalledWith('https://cp.avari.dev/app/security');
    await user.click(within(dialog).getByRole('button', { name: /Passkey/ }));
    expect(wa.openLink).toHaveBeenLastCalledWith('https://cp.avari.dev/app/security');
  });
});
