import { afterEach, describe, expect, it } from 'vitest';
import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { buildMockInitData } from '../src/lib/telegram';
import { EXAMPLE_PASSWORDS, IDS, setupHarness } from './helpers';

function stubTelegram(initData: string): void {
  window.Telegram = {
    WebApp: { initData, ready: () => {}, expand: () => {} } as unknown as NonNullable<typeof window.Telegram>['WebApp'],
  };
}

afterEach(() => {
  delete window.Telegram;
});

describe('cabinet keys and traffic', () => {
  it('uses /v1/me/usage for profile traffic, billing total, hero selection and details', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    const token = await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);

    const usageRes = await h.mockFetch.fetch('/v1/me/usage', {
      headers: { Authorization: `Bearer ${token}` },
    });
    expect(usageRes.status).toBe(200);
    expect(usageRes.headers.get('cache-control')).toBe('no-store');
    const usage = (await usageRes.json()) as {
      total_bytes: number;
      profiles: Array<{ profile_id: string; traffic_bytes: number }>;
    };
    expect(usage.total_bytes).toBe(1073741824);
    expect(usage.profiles.find((p) => p.profile_id === IDS.profileLaptop)?.traffic_bytes).toBe(268435456);

    h.renderApp('/app');
    await screen.findByRole('heading', { name: 'Мои профили' });
    await screen.findByText('Ноутбук');

    await waitFor(() => {
      expect(within(screen.getByTestId(`profile-${IDS.profileLaptop}`)).getByText('256 МиБ')).toBeInTheDocument();
    });
    expect(within(screen.getByTestId(`profile-${IDS.profilePhone}`)).getByText('512 МиБ')).toBeInTheDocument();
    expect(within(screen.getByTestId(`profile-${IDS.profileRouter}`)).getByText('256 МиБ')).toBeInTheDocument();

    const hero = document.querySelector('.lk-hero') as HTMLElement;
    expect(hero).toBeInTheDocument();
    expect(hero).toHaveTextContent('Ноутбук · AWG');
    expect(hero).toHaveTextContent('256 МиБ');
    expect(hero.textContent).not.toContain('444444');
    expect(hero.textContent).not.toMatch(/lorem/i);

    const summary = screen.getByText('Сводка').closest('section') as HTMLElement;
    expect(summary).toHaveTextContent('1.0 ГиБ');
    expect(summary).not.toHaveTextContent('444444');
    expect(within(summary).queryByRole('progressbar')).not.toBeInTheDocument();

    const securitySection = screen.getByText('Безопасность').closest('section') as HTMLElement;
    await waitFor(() => expect(securitySection).toHaveTextContent('Настроено: 1'));
    expect(securitySection).toHaveTextContent('Активных токенов: 0 · отозвано: 0');
    expect(securitySection.textContent).not.toContain('444444');
    expect(securitySection.textContent).not.toMatch(/lorem/i);

    await user.click(within(screen.getByTestId(`profile-${IDS.profileLaptop}`)).getByRole('button', { name: 'Подробнее' }));
    const dialog = await screen.findByRole('dialog', { name: /Ноутбук/ });
    const trafficMeta = within(dialog).getByText('Трафик за месяц').closest('.lk-meta-item') as HTMLElement;
    expect(trafficMeta).toHaveTextContent('256 МиБ');
  });

  it('does not duplicate /v1/me/billing and refreshes usage on focus', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    h.renderApp('/app');
    await screen.findByRole('heading', { name: 'Мои профили' });
    await waitFor(() =>
      expect(h.mockFetch.calls.filter((c) => c.path === '/v1/me/billing')).toHaveLength(1),
    );

    const laptopCard = () => screen.getByTestId(`profile-${IDS.profileLaptop}`);
    await waitFor(() => expect(within(laptopCard()).getByText('256 МиБ')).toBeInTheDocument());
    h.engine.state.usage![IDS.profileLaptop] = 536870912;
    fireEvent.focus(window);
    await waitFor(() => expect(within(laptopCard()).getByText('512 МиБ')).toBeInTheDocument());

    await user.click(screen.getAllByRole('button', { name: 'Оплата' })[0]!);
    await screen.findByRole('heading', { name: 'Баланс и оплата' });
    expect(h.mockFetch.calls.filter((c) => c.path === '/v1/me/billing')).toHaveLength(1);
  });

  it('shows a traffic error with retry when /v1/me/usage fails', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    h.engine.failNext('usage', { status: 503, code: 'INTERNAL_ERROR', message: 'usage down' });
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    h.renderApp('/app');
    await screen.findByRole('heading', { name: 'Мои профили' });
    expect(await screen.findByText('Не удалось загрузить трафик')).toBeInTheDocument();
    expect(within(screen.getByTestId(`profile-${IDS.profileLaptop}`)).getByText('—')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Повторить' }));
    await waitFor(() =>
      expect(within(screen.getByTestId(`profile-${IDS.profileLaptop}`)).getByText('256 МиБ')).toBeInTheDocument(),
    );
    expect(screen.queryByText('Не удалось загрузить трафик')).not.toBeInTheDocument();
  });

  it('opens the MCP section from the profile sheet using real counts', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    h.renderApp('/app');
    await screen.findByRole('heading', { name: 'Мои профили' });
    await user.click(screen.getAllByRole('button', { name: 'Профиль и безопасность' })[0]!);
    const dialog = await screen.findByRole('dialog', { name: 'Профиль и безопасность' });
    expect(within(dialog).queryByText('Отображаемое имя')).not.toBeInTheDocument();
    expect(dialog.textContent).not.toContain('444444');
    expect(dialog.textContent).not.toMatch(/lorem/i);
    await waitFor(() => expect(dialog).toHaveTextContent('Активных токенов: 0 · отозвано: 0'));
    await user.click(within(dialog).getByRole('button', { name: 'Открыть' }));
    await waitFor(() => expect(window.location.pathname).toBe('/app/agents'));
  });

  it('picks the hero by last_observed_at and shows a clean empty state when there are no active keys', async () => {
    const h = setupHarness();
    const phone = h.engine.state.profiles.find((p) => p.profile_id === IDS.profilePhone)!;
    phone.last_observed_at = new Date(Date.now() + 60_000).toISOString();
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    const first = h.renderApp('/app');
    await screen.findByRole('heading', { name: 'Мои профили' });
    await waitFor(() => {
      expect(document.querySelector('.lk-hero__title')).toHaveTextContent('Телефон · Mieru · Каскад');
    });
    first.unmount();

    const empty = setupHarness();
    await empty.seedLogin('demo2', EXAMPLE_PASSWORDS.demo2);
    empty.renderApp('/app');
    await screen.findByRole('heading', { name: 'Мои профили' });
    expect(await screen.findByText('Активных подключений пока нет')).toBeInTheDocument();
    const hero = document.querySelector('.lk-hero') as HTMLElement;
    expect(hero.textContent).not.toContain('444444');
    expect(hero.textContent).not.toMatch(/lorem/i);
  });
});

describe('Telegram Mini App keys and traffic', () => {
  it('shows real quota, server and traffic without placeholders', async () => {
    const h = setupHarness();
    stubTelegram(buildMockInitData('100000002', 'example_demo_tg'));
    h.renderApp('/tma');
    await screen.findByRole('heading', { name: 'Мои профили' });

    await waitFor(() => expect(document.querySelector('.tma-hero')).toHaveTextContent('256 МиБ'));
    const hero = document.querySelector('.tma-hero') as HTMLElement;
    expect(hero.textContent).not.toContain('444444');
    expect(hero.textContent).not.toMatch(/lorem/i);

    const server = document.querySelector('.tma-server') as HTMLElement;
    expect(server).toHaveTextContent('Bree');
    expect(server.querySelector('[data-country]')).toHaveAttribute('data-country', 'DE');
    expect(screen.getByText('4 / 99 ключей')).toBeInTheDocument();

    const view = document.querySelector('.tma-view') as HTMLElement;
    expect(view.textContent).not.toContain('444444');
    expect(view.textContent).not.toMatch(/lorem/i);
    expect(h.mockFetch.calls.filter((c) => c.path === '/v1/me/billing')).toHaveLength(0);

    await userEvent
      .setup()
      .click(within(screen.getByTestId(`profile-${IDS.profileLaptop}`)).getByRole('button', { name: 'QR и скачать' }));
    const sheet = await screen.findByRole('dialog', { name: /Ноутбук/ });
    const trafficMeta = within(sheet).getByText('Трафик за месяц').closest('.tma-meta-item') as HTMLElement;
    expect(trafficMeta).toHaveTextContent('256 МиБ');
  });

  it('shows a clean empty state without a fake server in the header', async () => {
    const h = setupHarness();
    const demo2 = h.engine.state.users.find((u) => u.user_id === IDS.demo2)!;
    demo2.telegram_user_id = '555000003';
    demo2.telegram_username = 'example_demo2_tg';
    stubTelegram(buildMockInitData('555000003', 'example_demo2_tg'));
    h.renderApp('/tma');
    await screen.findByRole('heading', { name: 'Мои профили' });

    expect(await screen.findByText('Активных ключей пока нет')).toBeInTheDocument();
    expect(document.querySelector('.tma-server')).toBeNull();
    const hero = document.querySelector('.tma-hero') as HTMLElement;
    expect(hero.textContent).not.toContain('444444');
    expect(hero.textContent).not.toMatch(/lorem/i);
    expect(screen.getByText('0 / 99 ключей')).toBeInTheDocument();

    const tabbar = screen.getByRole('navigation', { name: 'Основная навигация' });
    await userEvent.setup().click(within(tabbar).getByRole('button', { name: 'Профиль' }));
    const profileDialog = await screen.findByRole('dialog', { name: 'Профиль' });
    expect(profileDialog.textContent).not.toContain('444444');
    expect(profileDialog.textContent).not.toMatch(/lorem/i);
    expect(within(profileDialog).queryByText('Восстановить стартовый URL')).not.toBeInTheDocument();
    expect(within(profileDialog).getByRole('button', { name: /Telegram/ })).toBeInTheDocument();
  });

  it('sorts the TMA hero by last_observed_at and hides an ambiguous cascade server', async () => {
    const h = setupHarness();
    const phone = h.engine.state.profiles.find((p) => p.profile_id === IDS.profilePhone)!;
    phone.last_observed_at = new Date(Date.now() + 60_000).toISOString();
    stubTelegram(buildMockInitData('100000002', 'example_demo_tg'));
    const view = h.renderApp('/tma');
    await screen.findByRole('heading', { name: 'Мои профили' });
    await waitFor(() => {
      expect(document.querySelector('.tma-hero__title')).toHaveTextContent('Телефон · Mieru');
    });
    const server = document.querySelector('.tma-server') as HTMLElement;
    expect(server).toHaveAttribute('title', expect.stringContaining('Mirkwood → Bree'));
    view.unmount();

    const h2 = setupHarness();
    const phone2 = h2.engine.state.profiles.find((p) => p.profile_id === IDS.profilePhone)!;
    phone2.last_observed_at = new Date(Date.now() + 60_000).toISOString();
    h2.engine.failNext('availability', { status: 503, code: 'NODE_UNAVAILABLE', message: 'availability down' });
    stubTelegram(buildMockInitData('100000002', 'example_demo_tg'));
    h2.renderApp('/tma');
    await screen.findByRole('heading', { name: 'Мои профили' });
    await screen.findByText(/Не удалось загрузить доступность/);
    expect(document.querySelector('.tma-server')).toBeNull();
  });
});
