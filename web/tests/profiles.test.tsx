import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { EXAMPLE_PASSWORDS, IDS, setupHarness } from './helpers';
import { buildMockInitData } from '../src/lib/telegram';

function profileCard(profileId: string): HTMLElement {
  return screen.getByTestId(`profile-${profileId}`);
}

describe('cabinet profiles: list, statuses, degraded warning, availability', () => {
  it('renders node names, country, protocol, route and all statuses including unavailable/revoked; warns about 1 Exit', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    h.renderApp('/app');
    await screen.findByRole('heading', { name: 'Мои профили' });
    await screen.findByText('Ноутбук');

    const laptop = profileCard(IDS.profileLaptop);
    expect(laptop).toHaveTextContent('Bree');
    expect(laptop).toHaveTextContent('DE');
    expect(laptop).toHaveTextContent('AmneziaWG');
    expect(laptop).toHaveTextContent('Direct');
    expect(within(laptop).getByText('активен')).toBeInTheDocument();

    const phone = profileCard(IDS.profilePhone);
    expect(phone).toHaveTextContent('Mirkwood');
    expect(phone).toHaveTextContent('Mieru');
    expect(phone).toHaveTextContent('Cascade');
    expect(within(phone).getByText(/Mirkwood → Bree/)).toBeInTheDocument();

    // Профиль на недоступном узле остаётся в списке и показывает «не работает / сервер недоступен»
    const tablet = profileCard(IDS.profileTablet);
    expect(tablet).toHaveTextContent('Isengard');
    expect(tablet).toHaveTextContent('DE');
    expect(within(tablet).getByText('не работает / сервер недоступен')).toBeInTheDocument();
    expect(within(tablet).getByText(/ключ не отзывается автоматически/)).toBeInTheDocument();

    const oldPc = profileCard(IDS.profileOldPc);
    expect(within(oldPc).getByText('отозван')).toBeInTheDocument();
    expect(within(oldPc).queryByRole('button', { name: 'Ротация' })).not.toBeInTheDocument();
    expect(within(oldPc).queryByRole('button', { name: 'Отозвать' })).not.toBeInTheDocument();

    // degraded: Isengard (второй Exit) недоступен → 1 Exit warning и общий маршрут Mirkwood → Bree
    const cascadeRegion = screen.getByRole('region', { name: 'Состояние каскада' });
    expect(within(cascadeRegion).getByText(/1 Exit — резервный Exit недоступен/)).toBeInTheDocument();
    expect(within(cascadeRegion).getByText('Mirkwood → Bree')).toBeInTheDocument();

    // Mithlond запрещён/скрыт для role=user (в списке узлов и профилях его нет)
    expect(Array.from(screen.getAllByTestId(/profile-/)).map((el) => el.textContent).join(' ')).not.toMatch(/Mithlond/);
    await user.click(screen.getAllByRole('button', { name: 'Создать ключ' })[0]!);
    const nodeSelect = (await screen.findByLabelText('Сервер')) as HTMLSelectElement;
    const optionTexts = Array.from(nodeSelect.options).map((o) => o.textContent ?? '');
    expect(optionTexts.join(' ')).not.toMatch(/Mithlond/);
  });

  it('marks an active cascade key as not working when its Exit pool has no healthy servers', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    // Bree недоступен, Isengard уже unhealthy → здоровых Exit нет, но Entry Mirkwood жив.
    h.engine.setNodeUnavailable('bree');
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    h.renderApp('/app');
    await screen.findByText('Телефон');

    const phone = profileCard(IDS.profilePhone);
    expect(phone).toHaveAttribute('data-status', 'unavailable');
    expect(phone).toHaveAttribute('data-key-server-issue', 'CASCADE_NO_EXIT');
    expect(within(phone).getByText('Не работает')).toBeInTheDocument();
    expect(phone).toHaveTextContent(/Ключ сейчас не работает: нет здорового Exit-сервера/);
    expect(within(phone).queryByRole('button', { name: 'Подключиться' })).not.toBeInTheDocument();

    // Прямой ключ на живом Narsil продолжает работать.
    const router = profileCard(IDS.profileRouter);
    expect(router).toHaveAttribute('data-status', 'active');
    expect(within(router).getByText('Работает')).toBeInTheDocument();

    // В карточке ключа секрет тоже недоступен, пока сервер не вернётся.
    await user.click(within(phone).getByRole('button', { name: 'Подробнее' }));
    const dialog = await screen.findByRole('dialog', { name: /Телефон/ });
    expect(within(dialog).getByRole('button', { name: 'Показать QR и скачать' })).toBeDisabled();
    expect(dialog).toHaveTextContent(/Ключ сейчас не работает: нет здорового Exit-сервера/);
  });

  it('marks the cascade key as not working and disables its actions in TMA too', async () => {
    const h = setupHarness();
    h.engine.setNodeUnavailable('bree');
    const raw = buildMockInitData('100000002', 'example_demo_tg');
    window.Telegram = {
      WebApp: { initData: raw, ready: () => {}, expand: () => {} } as unknown as NonNullable<typeof window.Telegram>['WebApp'],
    };
    try {
      h.renderApp('/tma');
      await screen.findByText('Телефон');
      const phone = screen.getByTestId(`profile-${IDS.profilePhone}`);
      expect(phone).toHaveAttribute('data-status', 'unavailable');
      expect(within(phone).getByText('Не работает')).toBeInTheDocument();
      expect(phone).toHaveTextContent(/нет здорового Exit-сервера/);
    } finally {
      delete window.Telegram;
    }
  });

  it('offers to create a Direct profile when Cascade is unavailable, then polls 202 operation', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    h.engine.setNodeUnavailable('mirkwood');
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    h.renderApp('/app');
    await screen.findByRole('heading', { name: 'Мои профили' });
    await screen.findByText('Ноутбук');

    await user.click(screen.getAllByRole('button', { name: 'Создать ключ' })[0]!);
    const dialog = await screen.findByRole('dialog', { name: 'Создать ключ' });
    await user.click(within(dialog).getByRole('button', { name: 'Каскад' }));
    expect((await within(dialog).findAllByText('Каскад недоступен')).length).toBeGreaterThan(0);
    const directOffer = within(dialog).getByRole('button', { name: 'Создать Direct' });
    await user.click(directOffer);
    expect(within(dialog).getByRole('button', { name: 'Прямой' })).toHaveAttribute('aria-pressed', 'true');
    await user.type(within(dialog).getByLabelText(/Название ключа/), 'Тест');

    const beforeCount = h.engine.state.profiles.length;
    h.mockFetch.calls.length = 0;
    await user.click(within(dialog).getByRole('button', { name: 'Создать ключ' }));

    const createCall = (await waitFor(() => {
      const found = h.mockFetch.calls.find((c) => c.path === '/v1/profiles' && c.method === 'POST');
      expect(found).toBeTruthy();
      return found!;
    })) as { headers: Record<string, string>; body?: string };
    expect(JSON.parse(createCall.body!)).toEqual({ protocol: 'awg', route: 'direct', label: 'Тест' });
    expect(createCall.headers['idempotency-key']).toMatch(/.{8,}/);

    // 202 + operation polling → профиль становится active
    const opCall = await waitFor(() => {
      const found = h.mockFetch.calls.find((c) => c.path.startsWith('/v1/operations/'));
      expect(found).toBeTruthy();
      return found!;
    });
    expect(opCall.method).toBe('GET');
    await waitFor(
      () => {
        const created = h.engine.state.profiles.slice(beforeCount);
        expect(created).toHaveLength(1);
        expect(created[0]!.route).toBe('direct');
        expect(created[0]!.base_status).toBe('active');
      },
      { timeout: 3000 },
    );
    expect(h.engine.state.profiles.slice(beforeCount).some((p) => p.route === 'cascade')).toBe(false);
  });

  it('creates a Direct profile with explicit protocol/node/label; admin sees Mithlond', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    const firstView = h.renderApp('/app');
    await screen.findByRole('heading', { name: 'Мои профили' });
    await screen.findByText('Ноутбук');

    await user.click(screen.getAllByRole('button', { name: 'Создать ключ' })[0]!);
    await user.click(await screen.findByLabelText('Протокол'));
    await user.click(screen.getByRole('option', { name: /Hysteria 2/i }));
    const nodeSelect = screen.getByLabelText('Сервер') as HTMLSelectElement;
    expect(Array.from(nodeSelect.options).map((o) => o.textContent).join(' ')).toContain('Bree · Германия');
    await user.selectOptions(nodeSelect, IDS.bree);
    await user.type(screen.getByLabelText(/Название ключа/), 'Тест');
    h.mockFetch.calls.length = 0;
    await user.click(screen.getByRole('button', { name: 'Создать ключ' }));

    const createCall = (await waitFor(() => h.mockFetch.calls.find((c) => c.path === '/v1/profiles' && c.method === 'POST')!, { timeout: 3000 })) as {
      body?: string;
      headers: Record<string, string>;
    };
    expect(JSON.parse(createCall.body!)).toEqual({ protocol: 'hy2', route: 'direct', node_id: IDS.bree, label: 'Тест' });
    expect(createCall.headers['idempotency-key']).toBeTruthy();

    const label = (await screen.findByText('Тест', {}, { timeout: 3000 })).closest('article') as HTMLElement;
    expect(label).toHaveTextContent('Bree');
    expect(label).toHaveTextContent('Hysteria 2');
    await waitFor(() => expect(within(label).getByText('активен')).toBeInTheDocument(), { timeout: 3000 });
    firstView.unmount();

    // Админ видит Mithlond в выборе узла и может создать на нём профиль
    const h2 = setupHarness();
    await h2.seedLogin('admin', EXAMPLE_PASSWORDS.admin);
    h2.renderApp('/app');
    await screen.findByRole('heading', { name: 'Мои профили' });
    await screen.findByText('Админ-ключ Mithlond');
    await user.click(screen.getAllByRole('button', { name: 'Создать ключ' })[0]!);
    const adminSelect = (await screen.findByLabelText('Сервер')) as HTMLSelectElement;
    expect(Array.from(adminSelect.options).map((o) => o.textContent).join(' ')).toContain('Mithlond');
    await user.selectOptions(adminSelect, IDS.mithlond);
    await user.type(screen.getByLabelText(/Название ключа/), 'Админ-ключ 2');
    h2.mockFetch.calls.length = 0;
    await user.click(screen.getByRole('button', { name: 'Создать ключ' }));
    await waitFor(() => {
      const created = h2.engine.state.profiles.find((p) => p.label === 'Админ-ключ 2');
      expect(created?.node_id).toBe(IDS.mithlond);
    });
  });
});

describe('cabinet profile actions: rotate, revoke, 202 polling, offline queue', () => {
  it('rotates and revokes with confirm dialogs, expected_revision and operation polling', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    h.renderApp('/app');
    await screen.findByText('Ноутбук');

    const laptop = profileCard(IDS.profileLaptop);
    h.mockFetch.calls.length = 0;
    await user.click(within(laptop).getByRole('button', { name: 'Ротация' }));
    const rotDialog = await screen.findByRole('dialog', { name: 'Ротировать ключ?' });
    expect(rotDialog).toHaveTextContent('старый ключ будет инвалидирован');
    await user.click(within(rotDialog).getByRole('button', { name: 'Ротировать' }));

    const rotCall = (await waitFor(() => h.mockFetch.calls.find((c) => c.path === `/v1/profiles/${IDS.profileLaptop}/rotate`)!, { timeout: 3000 })) as {
      method: string;
      body?: string;
      headers: Record<string, string>;
    };
    expect(rotCall.method).toBe('POST');
    expect(JSON.parse(rotCall.body!)).toEqual({ expected_revision: 2 });
    expect(rotCall.headers['idempotency-key']).toBeTruthy();
    const rotOpCall = await waitFor(() => h.mockFetch.calls.find((c) => c.path.startsWith('/v1/operations/'))!);
    expect(rotOpCall.method).toBe('GET');
    await waitFor(() => {
      const p = h.engine.state.profiles.find((x) => x.profile_id === IDS.profileLaptop)!;
      expect(p.base_status).toBe('active');
      expect(p.revision).toBe(3);
    }, { timeout: 3000 });

    // Revoke
    const router = profileCard(IDS.profileRouter);
    h.mockFetch.calls.length = 0;
    await user.click(within(router).getByRole('button', { name: 'Отозвать' }));
    const revDialog = await screen.findByRole('dialog', { name: 'Отозвать профиль?' });
    await user.type(within(revDialog).getByLabelText('Причина отзыва (необязательно)'), 'Устройство утилизировано');
    await user.click(within(revDialog).getByRole('button', { name: 'Отозвать' }));

    const revCall = (await waitFor(() => h.mockFetch.calls.find((c) => c.path === `/v1/profiles/${IDS.profileRouter}/revoke`)!, { timeout: 3000 })) as {
      body?: string;
    };
    expect(JSON.parse(revCall.body!)).toEqual({ expected_revision: 3, reason: 'Устройство утилизировано' });
    await waitFor(
      () => {
        expect(within(profileCard(IDS.profileRouter)).getByText('отозван')).toBeInTheDocument();
      },
      { timeout: 3000 },
    );
    expect(h.engine.state.profiles.find((x) => x.profile_id === IDS.profileRouter)!.base_status).toBe('revoked');
  });

  it('offline node: revoke returns 202 and profile stays revocation_pending until node returns', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    h.engine.setNodeUnavailable('bree');
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    h.renderApp('/app');
    await screen.findByText('Ноутбук');
    const laptop = profileCard(IDS.profileLaptop);
    expect(within(laptop).getByText('не работает / сервер недоступен')).toBeInTheDocument();

    await user.click(within(laptop).getByRole('button', { name: 'Отозвать' }));
    const dialog = await screen.findByRole('dialog', { name: 'Отозвать профиль?' });
    await user.click(within(dialog).getByRole('button', { name: 'Отозвать' }));

    await waitFor(
      () => {
        expect(within(profileCard(IDS.profileLaptop)).getByText('отзыв выполняется')).toBeInTheDocument();
      },
      { timeout: 3000 },
    );
    await waitFor(
      () => expect(screen.getByText(/Узел недоступен — операция остаётся в очереди/)).toBeInTheDocument(),
      { timeout: 3000 },
    );
    expect(h.engine.state.profiles.find((p) => p.profile_id === IDS.profileLaptop)!.base_status).toBe('revocation_pending');

    // Узел вернулся → polling операции применяет отзыв
    h.engine.setNodeHealthy('bree');
    await waitFor(
      () => {
        expect(within(profileCard(IDS.profileLaptop)).getByText('отозван')).toBeInTheDocument();
      },
      { timeout: 4000 },
    );
    expect(h.engine.state.profiles.find((p) => p.profile_id === IDS.profileLaptop)!.base_status).toBe('revoked');
  });
});

describe('cabinet errors: 503 availability, 429 create Retry-After', () => {
  it('keeps profiles visible when availability fails; create 429 shows Retry-After and does not reserve quota', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    h.engine.failNext('availability', {
      status: 503,
      code: 'NODE_UNAVAILABLE',
      message: 'CP dependency unavailable',
    });
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    h.renderApp('/app');

    await screen.findByRole('heading', { name: 'Мои профили' });
    // Список профилей продолжает отображаться, несмотря на ошибку availability
    expect(await screen.findByText('Ноутбук')).toBeInTheDocument();
    const banner = await screen.findByText(/Не удалось загрузить доступность/);
    expect(banner.closest('[role="alert"]')).toHaveTextContent('Сервер недоступен');
    expect(screen.getByText(/CP dependency unavailable/)).toBeInTheDocument();

    // Повторная загрузка: доступность восстановилась
    await user.click(screen.getByRole('button', { name: 'Обновить профили' }));
    await screen.findByText('Общий каскад');

    // 429 на создание + Retry-After
    await user.click(screen.getAllByRole('button', { name: 'Создать ключ' })[0]!);
    await user.type(await screen.findByLabelText(/Название ключа/), 'Новый ключ');
    const before = h.engine.state.profiles.length;
    h.engine.failNext('create_profile', { status: 429, code: 'RATE_LIMITED', message: 'Too many requests', retryAfter: 3 });
    await user.click(screen.getByRole('button', { name: 'Создать ключ' }));
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('Слишком много запросов');
    expect(alert).toHaveTextContent('3 с');
    expect(alert).toHaveAttribute('data-error-code', 'RATE_LIMITED');
    expect(h.engine.state.profiles.length).toBe(before);

    // Повтор после 429 проходит (слот не зарезервирован ошибкой)
    await user.click(screen.getByRole('button', { name: 'Создать ключ' }));
    await waitFor(() => expect(h.engine.state.profiles.length).toBe(before + 1), { timeout: 3000 });
  });
});
