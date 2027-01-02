const BASE_GROUP_ID = '0192f0a0-7b3c-7d4e-8f60-000000000401';
const pickBaseGroup = async (user: ReturnType<typeof userEvent.setup>, dialog: HTMLElement) => {
  await user.click(within(dialog).getByRole('checkbox', { name: /Базовый доступ/ }));
};

import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { EXAMPLE_PASSWORDS, IDS, ORIGIN, setupHarness } from './helpers';

describe('RBAC: role=user cannot see or access admin screens', () => {
  it('hides admin nav for user, blocks /admin route with 403 screen and makes no admin API calls', async () => {
    const h = setupHarness();
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    const view = h.renderApp('/app');
    await screen.findByRole('heading', { name: 'Мои профили' });
    expect(screen.queryByRole('navigation', { name: 'Кабинет и администрирование' })).not.toBeInTheDocument();
    view.unmount();

    h.mockFetch.calls.length = 0;
    h.renderApp('/admin/users');
    expect(await screen.findByRole('heading', { name: '403 · Доступ запрещён' })).toBeInTheDocument();
    expect(screen.getByText(/Административные разделы доступны только/)).toBeInTheDocument();
    expect(screen.getByText('admin')).toBeInTheDocument();
    expect(screen.getByText('403 ADMIN_ONLY')).toBeInTheDocument();
    expect(h.mockFetch.calls.filter((c) => c.path.startsWith('/v1/admin/'))).toHaveLength(0);
    expect(screen.queryByRole('heading', { name: 'Пользователи и роли' })).not.toBeInTheDocument();
  });
});

it('lets an admin switch between the cabinet and monitoring from either sidebar', async () => {
  const user = userEvent.setup();
  const h = setupHarness();
  await h.seedLogin('admin', EXAMPLE_PASSWORDS.admin);
  h.renderApp('/app');

  const areaNav = () => within(screen.getByRole('navigation', { name: 'Кабинет и администрирование' }));
  await screen.findByRole('heading', { name: 'Мои профили' });
  expect(areaNav().getByRole('link', { name: 'Кабинет' })).toHaveAttribute('aria-current', 'true');
  await user.click(areaNav().getByRole('link', { name: 'Админка' }));
  await screen.findByRole('heading', { name: 'Мониторинг кластера' });
  expect(areaNav().getByRole('link', { name: 'Админка' })).toHaveAttribute('aria-current', 'true');
  await user.click(areaNav().getByRole('link', { name: 'Кабинет' }));
  await screen.findByRole('heading', { name: 'Мои профили' });
});

describe('admin registrations: approve/reject with reason, step-up, confirm, idempotency', () => {
  it('approves pending request (bootstrap AWG Direct) and rejects another with mandatory reason', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    // Вторая pending-заявка для отклонения
    h.engine.handle({
      method: 'POST',
      path: '/v1/auth/register',
      headers: { origin: ORIGIN },
      body: { login: 'to_reject', password: 'EXAMPLE_NEW_PASS_123', note: 'На проверке' },
    });
    await h.seedLogin('admin', EXAMPLE_PASSWORDS.admin);
    h.renderApp('/admin/registrations');
    await screen.findByRole('heading', { name: 'Очередь заявок' });
    expect(await screen.findByTestId(`registration-${IDS.registrationWaiting}`)).toHaveTextContent('waiting_user');

    h.mockFetch.calls.length = 0;
    const waitingCard = screen.getByTestId(`registration-${IDS.registrationWaiting}`);
    await user.click(within(waitingCard).getByRole('button', { name: 'Одобрить' }));
    const approveDialog = await screen.findByRole('dialog', { name: /Одобрить заявку waiting_user/ });
    expect(approveDialog).toHaveTextContent('Группы доступа');
    await pickBaseGroup(user, approveDialog);
    await user.type(within(approveDialog).getByLabelText('Комментарий администратора (необязательно)'), 'Добро пожаловать');
    await user.click(within(approveDialog).getByRole('button', { name: 'Одобрить' }));

    const approveCall = (await waitFor(() => h.mockFetch.calls.find((c) => c.path.endsWith('/approve'))!, { timeout: 3000 })) as {
      method: string;
      body?: string;
      headers: Record<string, string>;
    };
    expect(approveCall.method).toBe('POST');
    expect(JSON.parse(approveCall.body!)).toEqual({ confirm: true, note: 'Добро пожаловать', group_ids: [BASE_GROUP_ID] });
    expect(approveCall.headers['idempotency-key']).toBeTruthy();
    expect(await screen.findByText(/Первый ключ AmneziaWG создаётся на сервере/)).toBeInTheDocument();
    expect(h.engine.state.users.find((u) => u.login === 'waiting_user')!.status).toBe('active');
    const bootProfile = h.engine.state.profiles.find((p) => p.user_id === IDS.waiting)!;
    expect(bootProfile.protocol).toBe('awg');
    expect(bootProfile.route).toBe('direct');

    // Отклонение: причина обязательна
    const rejectCard = (await screen.findByText('to_reject')).closest('article') as HTMLElement;
    await user.click(within(rejectCard).getByRole('button', { name: 'Отклонить' }));
    const rejectDialog = await screen.findByRole('dialog', { name: /Отклонить заявку to_reject/ });
    const confirmBtn = within(rejectDialog).getByRole('button', { name: 'Отклонить' });
    expect(confirmBtn).toBeDisabled();
    await user.type(within(rejectDialog).getByLabelText('Причина отклонения'), 'Закрытая бета: мест нет');
    expect(confirmBtn).toBeEnabled();
    await user.click(confirmBtn);

    const rejectCall = (await waitFor(() => h.mockFetch.calls.find((c) => c.path.endsWith('/reject'))!, { timeout: 3000 })) as {
      body?: string;
    };
    expect(JSON.parse(rejectCall.body!)).toEqual({ confirm: true, reason: 'Закрытая бета: мест нет' });
    await screen.findByText(/Заявка to_reject отклонена/);
    const rejReg = h.engine.state.registrations.find((r) => r.login === 'to_reject')!;
    expect(rejReg.status).toBe('rejected');
    expect(rejReg.reason).toBe('Закрытая бета: мест нет');
    expect(h.engine.state.users.find((u) => u.login === 'to_reject')!.status).toBe('rejected');
  });

  it('handles 401 refresh and 403 STEP_UP_REQUIRED: подтверждает кодом из Telegram и повторяет действие', async () => {
    const user = userEvent.setup();
    let now = Date.UTC(2026, 11, 24, 12, 0, 0);
    const h = setupHarness({ now: () => now, applyDelayMs: 20 });
    await h.seedLogin('admin', EXAMPLE_PASSWORDS.admin);
    h.renderApp('/admin/registrations');
    await screen.findByTestId(`registration-${IDS.registrationWaiting}`);

    // Уходим на 31 минуту: access истёк (15 мин), auth_time устарел (10 мин).
    now += 31 * 60_000;
    h.mockFetch.calls.length = 0;
    const card = screen.getByTestId(`registration-${IDS.registrationWaiting}`);
    await user.click(within(card).getByRole('button', { name: 'Одобрить' }));
    const dialog1 = await screen.findByRole('dialog', { name: /Одобрить заявку waiting_user/ });
    await pickBaseGroup(user, dialog1);
    await user.click(within(dialog1).getByRole('button', { name: 'Одобрить' }));

    const stepUpDialog = await screen.findByRole('dialog', { name: 'Подтверждение действия' }, { timeout: 3000 });
    // 401 → refresh, затем 403 STEP_UP_REQUIRED
    expect(h.mockFetch.calls.filter((c) => c.path === '/v1/auth/refresh')).toHaveLength(1);
    await waitFor(() => expect(h.mockFetch.calls.filter((c) => c.path === '/v1/auth/step-up/otp')).toHaveLength(1));

    const codeInput = await within(stepUpDialog).findByLabelText('Код из Telegram');
    await user.type(codeInput, '000000');
    await user.click(within(stepUpDialog).getByRole('button', { name: 'Подтвердить' }));
    expect(await within(stepUpDialog).findByRole('alert')).toHaveTextContent('Неверный или просроченный одноразовый код');
    expect(screen.getByRole('dialog', { name: 'Подтверждение действия' })).toBeInTheDocument();

    await user.clear(codeInput);
    await user.type(codeInput, '123456');
    await user.click(within(stepUpDialog).getByRole('button', { name: 'Подтвердить' }));

    expect(await screen.findByText(/Первый ключ AmneziaWG создаётся на сервере/)).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Подтверждение действия' })).not.toBeInTheDocument());
    expect(h.mockFetch.calls.filter((c) => c.path === '/v1/auth/step-up')).toHaveLength(2);
    // approve: 401 (expired access) → refresh → 403 STEP_UP_REQUIRED → step-up → повтор → 202
    expect(h.mockFetch.calls.filter((c) => c.path.endsWith('/approve'))).toHaveLength(3);
    expect(h.engine.state.users.find((u) => u.login === 'waiting_user')!.status).toBe('active');
  });

  it('подтверждение кнопкой в боте автоматически завершает step-up по polling', async () => {
    const user = userEvent.setup();
    let now = Date.UTC(2026, 11, 24, 12, 0, 0);
    const h = setupHarness({ now: () => now, applyDelayMs: 20 });
    await h.seedLogin('admin', EXAMPLE_PASSWORDS.admin);
    h.renderApp('/admin/registrations');
    await screen.findByTestId(`registration-${IDS.registrationWaiting}`);

    now += 31 * 60_000;
    const card = screen.getByTestId(`registration-${IDS.registrationWaiting}`);
    await user.click(within(card).getByRole('button', { name: 'Одобрить' }));
    const dialog1 = await screen.findByRole('dialog', { name: /Одобрить заявку waiting_user/ });
    await pickBaseGroup(user, dialog1);
    await user.click(within(dialog1).getByRole('button', { name: 'Одобрить' }));
    await screen.findByRole('dialog', { name: 'Подтверждение действия' }, { timeout: 3000 });
    await waitFor(() => expect(h.engine.latestStepUpChallenge()).toBeTruthy());
    const challenge = h.engine.latestStepUpChallenge()!;
    expect(h.engine.confirmStepUpChallenge(challenge.challengeId)).toBe(true);

    expect(await screen.findByText(/Первый ключ AmneziaWG создаётся на сервере/, {}, { timeout: 5000 })).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Подтверждение действия' })).not.toBeInTheDocument());
    expect(
      h.mockFetch.calls.some(
        (c) =>
          c.path === '/v1/auth/step-up' &&
          typeof c.body === 'string' &&
          c.body.includes('"method":"telegram_confirm"'),
      ),
    ).toBe(true);
  });

  it('step-up dialog переключается на пароль как запасной вариант', async () => {
    const user = userEvent.setup();
    let now = Date.UTC(2026, 11, 24, 12, 0, 0);
    const h = setupHarness({ now: () => now, applyDelayMs: 20 });
    await h.seedLogin('admin', EXAMPLE_PASSWORDS.admin);
    h.renderApp('/admin/registrations');
    await screen.findByTestId(`registration-${IDS.registrationWaiting}`);

    now += 31 * 60_000;
    const card = screen.getByTestId(`registration-${IDS.registrationWaiting}`);
    await user.click(within(card).getByRole('button', { name: 'Одобрить' }));
    const dialog1 = await screen.findByRole('dialog', { name: /Одобрить заявку waiting_user/ });
    await pickBaseGroup(user, dialog1);
    await user.click(within(dialog1).getByRole('button', { name: 'Одобрить' }));
    const stepUpDialog = await screen.findByRole('dialog', { name: 'Подтверждение действия' }, { timeout: 3000 });
    await within(stepUpDialog).findByLabelText('Код из Telegram');
    await user.click(within(stepUpDialog).getByRole('button', { name: 'Подтвердить паролем или passkey' }));

    const passwordInput = await within(stepUpDialog).findByLabelText('Пароль');
    await user.type(passwordInput, EXAMPLE_PASSWORDS.admin);
    await user.click(within(stepUpDialog).getByRole('button', { name: 'Подтвердить' }));
    expect(await screen.findByText(/Первый ключ AmneziaWG создаётся на сервере/)).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Подтверждение действия' })).not.toBeInTheDocument());
    expect(h.mockFetch.calls.some((c) => c.path === '/v1/auth/step-up' && typeof c.body === 'string' && c.body.includes('"method":"password"'))).toBe(true);
  });

  it('shows bootstrap status in admin list and retry only for approved awaiting_node/failed', async () => {
    const user = userEvent.setup();
    const h = setupHarness({ applyDelayMs: 40 });
    for (const slug of ['mirkwood', 'bree', 'narsil', 'angmar', 'isengard']) h.engine.setNodeUnavailable(slug);
    await h.seedLogin('admin', EXAMPLE_PASSWORDS.admin);
    h.renderApp('/admin/registrations');

    // pending → not_started, retry недоступен
    const waitingCard = await screen.findByTestId(`registration-${IDS.registrationWaiting}`);
    expect(within(waitingCard).getByTestId(`bootstrap-${IDS.registrationWaiting}`)).toHaveAttribute(
      'data-bootstrap-status',
      'not_started',
    );
    expect(waitingCard).toHaveTextContent('Первый ключ: не запускался');
    expect(within(waitingCard).queryByRole('button', { name: 'Повторить создание ключа' })).not.toBeInTheDocument();

    // rejected → failed, retry недоступен
    await user.click(screen.getByRole('tab', { name: 'Отклонённые' }));
    const rejectedCard = await screen.findByTestId(`registration-${IDS.registrationRejected}`);
    expect(within(rejectedCard).getByTestId(`bootstrap-${IDS.registrationRejected}`)).toHaveAttribute(
      'data-bootstrap-status',
      'failed',
    );
    expect(rejectedCard).toHaveTextContent('Первый ключ: ошибка');
    expect(within(rejectedCard).queryByRole('button', { name: 'Повторить создание ключа' })).not.toBeInTheDocument();

    // approve без узла → awaiting_node + кнопка retry
    await user.click(screen.getByRole('tab', { name: 'Ожидают' }));
    const pendingCard = await screen.findByTestId(`registration-${IDS.registrationWaiting}`);
    await user.click(within(pendingCard).getByRole('button', { name: 'Одобрить' }));
    const approveDialog = await screen.findByRole('dialog', { name: /Одобрить заявку waiting_user/ });
    await pickBaseGroup(user, approveDialog);
    await user.click(within(approveDialog).getByRole('button', { name: 'Одобрить' }));
    expect(await screen.findByText(/Первый ключ будет создан, когда появится доступный сервер/)).toBeInTheDocument();

    await user.click(screen.getByRole('tab', { name: 'Одобренные' }));
    const approvedCard = await screen.findByTestId(`registration-${IDS.registrationWaiting}`, {}, { timeout: 3000 });
    expect(within(approvedCard).getByTestId(`bootstrap-${IDS.registrationWaiting}`)).toHaveAttribute(
      'data-bootstrap-status',
      'awaiting_node',
    );
    expect(approvedCard).toHaveTextContent('Первый ключ: ожидает узел');
    const retryBtn = within(approvedCard).getByRole('button', { name: 'Повторить создание ключа' });

    // Узел вернулся: retry запускает provisioning, после чего кнопка retry скрыта
    h.engine.setNodeHealthy('bree');
    await user.click(retryBtn);
    const retryDialog = await screen.findByRole('dialog', { name: /Повторить создание ключа для waiting_user/ });
    await user.click(within(retryDialog).getByRole('button', { name: 'Повторить создание ключа' }));
    expect(await screen.findByText(/Первый ключ для waiting_user создаётся на сервере Bree/)).toBeInTheDocument();
    await waitFor(() => {
      const card = screen.getByTestId(`registration-${IDS.registrationWaiting}`);
      expect(within(card).queryByRole('button', { name: 'Повторить создание ключа' })).not.toBeInTheDocument();
    });
  });

  it('falls back to previous behavior when admin list has no bootstrap field (old CP)', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    for (const slug of ['mirkwood', 'bree', 'narsil', 'angmar', 'isengard']) h.engine.setNodeUnavailable(slug);
    await h.adminCall('POST', `/v1/admin/registrations/${IDS.registrationWaiting}/approve`, { confirm: true });

    // Имитируем старый CP: список заявок без поля bootstrap.
    const engine = h.engine as unknown as {
      handleAdminListRegistrations: (...args: unknown[]) => { body?: { items?: Record<string, unknown>[] } };
    };
    const original = engine.handleAdminListRegistrations.bind(engine);
    engine.handleAdminListRegistrations = (...args: unknown[]) => {
      const res = original(...args);
      if (res?.body?.items) {
        res.body.items = res.body.items.map((item) => {
          const { bootstrap: _bootstrap, ...rest } = item;
          return rest;
        });
      }
      return res;
    };

    await h.seedLogin('admin', EXAMPLE_PASSWORDS.admin);
    h.renderApp('/admin/registrations');
    await screen.findByRole('heading', { name: 'Очередь заявок' });
    await user.click(screen.getByRole('tab', { name: 'Одобренные' }));
    const approvedCard = await screen.findByTestId(`registration-${IDS.registrationWaiting}`);
    expect(within(approvedCard).queryByTestId(`bootstrap-${IDS.registrationWaiting}`)).not.toBeInTheDocument();
    expect(within(approvedCard).getByRole('button', { name: 'Повторить создание ключа' })).toBeInTheDocument();
  });
});

describe('admin users: reset code one-time display, session revoke, role/quota edit', () => {
  it('issues recovery code with no-store, clears it on close, resets password; edits quota; revokes sessions', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    await h.seedLogin('admin', EXAMPLE_PASSWORDS.admin);
    h.renderApp('/admin/users');
    await screen.findByRole('heading', { name: 'Пользователи и роли' });
    const demoCard = await screen.findByTestId('user-demo');

    demoCard.focus();
    await user.keyboard('{Enter}');
    const demoDetails = await screen.findByRole('dialog', { name: 'demo' });
    expect(within(demoDetails).getByText(/example_demo_tg/)).toBeInTheDocument();
    await user.keyboard('{Escape}');
    expect(demoCard).toHaveFocus();
    await user.click(demoCard);
    await user.click(within(await screen.findByRole('dialog', { name: 'demo' })).getByRole('button', { name: 'Код восстановления' }));
    const confirmDialog = await screen.findByRole('dialog', { name: /Выдать код восстановления demo/ });
    await user.click(within(confirmDialog).getByRole('button', { name: 'Выдать код' }));
    const codeDialog = await screen.findByRole('dialog', { name: 'Одноразовый код восстановления' });
    expect(codeDialog).toHaveTextContent('no-store');
    const code = within(codeDialog).getByTestId('recovery-code').textContent!.trim();
    expect(code).toMatch(/^RC-/);
    await user.click(within(codeDialog).getByRole('button', { name: 'Закрыть и очистить' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Одноразовый код восстановления' })).not.toBeInTheDocument());
    expect(document.body.innerHTML).not.toContain(code);

    // Изменение квоты (до сброса пароля, который увеличивает revision пользователя)
    h.mockFetch.calls.length = 0;
    await user.click(demoCard);
    await user.click(within(await screen.findByRole('dialog', { name: 'demo' })).getByRole('button', { name: 'Изменить' }));
    const editDialog = await screen.findByRole('dialog', { name: 'Изменить пользователя demo' });
    const maxActive = within(editDialog).getByLabelText('Лимит активных профилей (override)');
    await user.clear(maxActive);
    await user.type(maxActive, '7');
    await user.click(within(editDialog).getByRole('button', { name: 'Сохранить' }));
    const patchCall = (await waitFor(() => h.mockFetch.calls.find((c) => c.method === 'PATCH' && c.path === `/v1/admin/users/${IDS.demo}`)!, { timeout: 3000 })) as {
      body?: string;
      headers: Record<string, string>;
    };
    const patchBody = JSON.parse(patchCall.body!);
    expect(patchBody.confirm).toBe(true);
    expect(patchBody.expected_revision).toBe(4);
    expect(patchBody.quota_override.max_active_profiles).toBe(7);
    expect(patchCall.headers['idempotency-key']).toBeTruthy();
    expect(h.engine.state.users.find((u) => u.user_id === IDS.demo)!.quota_override?.max_active_profiles).toBe(7);
    await waitFor(() => expect(within(screen.getByTestId('user-demo')).getByText(/\/7/)).toBeInTheDocument());

    // Код работает для сброса пароля (одноразовый)
    const reset = h.engine.handle({
      method: 'POST',
      path: '/v1/auth/password/reset',
      headers: { origin: ORIGIN },
      body: { login: 'demo', code, new_password: 'EXAMPLE_RESET_PASS_123' },
    });
    expect(reset.status).toBe(200);
    expect(h.engine.state.users.find((u) => u.user_id === IDS.demo)!.password).toBe('EXAMPLE_RESET_PASS_123');

    // Отзыв сессий demo (создаём сессию demo отдельным логином)
    h.engine.handle({
      method: 'POST',
      path: '/v1/auth/login',
      headers: { origin: ORIGIN },
      body: { login: 'demo', password: 'EXAMPLE_RESET_PASS_123' },
    });
    await user.click(screen.getByTestId('user-demo'));
    await user.click(within(await screen.findByRole('dialog', { name: 'demo' })).getByRole('button', { name: 'Отозвать сессии' }));
    const revokeDialog = await screen.findByRole('dialog', { name: /Отозвать все сессии demo/ });
    await user.click(within(revokeDialog).getByRole('button', { name: 'Отозвать сессии' }));
    await screen.findByText(/Сессии demo отозваны: 1/);
    expect(h.engine.state.sessions.filter((s) => s.user_id === IDS.demo).every((s) => s.revoked)).toBe(true);
  });
});

describe('admin nodes: rename without changing credential_id, capabilities PUT', () => {
  it('renames Bree, updates capabilities and reflects new name in user profile card', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    await h.seedLogin('admin', EXAMPLE_PASSWORDS.admin);
    const view = h.renderApp('/admin/nodes');
    await screen.findByRole('heading', { name: 'Узлы и capabilities' });
    const breeCard = await screen.findByTestId('node-bree');
    const angmarCard = screen.getByTestId('node-angmar');
    // 410/500 = 82% → предупреждение о ёмкости
    expect(within(angmarCard).getByText(/82% ≥ 80%/)).toBeInTheDocument();
    expect(breeCard).toHaveTextContent('192.0.2.10');
    expect(angmarCard).toHaveTextContent('IP не задан');

    const nodesSection = breeCard.closest('details')!;
    const summary = nodesSection.querySelector('summary')!;
    await user.click(summary);
    expect(nodesSection).not.toHaveAttribute('open');
    await user.click(summary);
    expect(nodesSection).toHaveAttribute('open');

    breeCard.focus();
    await user.keyboard('{Enter}');
    const breeDetails = await screen.findByRole('dialog', { name: 'Bree' });
    expect(within(breeDetails).getByText('192.0.2.10')).toBeInTheDocument();
    await user.click(within(breeDetails).getByRole('button', { name: 'Копировать' }));
    expect(await navigator.clipboard.readText()).toBe('192.0.2.10');
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog', { name: 'Bree' })).not.toBeInTheDocument();
    expect(breeCard).toHaveFocus();

    h.mockFetch.calls.length = 0;
    await user.click(breeCard);
    await user.click(within(await screen.findByRole('dialog', { name: 'Bree' })).getByRole('button', { name: 'Изменить' }));
    const editDialog = await screen.findByRole('dialog', { name: 'Изменить узел Bree' });
    const nameInput = within(editDialog).getByLabelText('Отображаемое имя');
    await user.clear(nameInput);
    await user.type(nameInput, 'Bree-West');
    await user.click(within(editDialog).getByRole('button', { name: 'Сохранить' }));
    const patchCall = (await waitFor(() => h.mockFetch.calls.find((c) => c.method === 'PATCH' && c.path === `/v1/admin/nodes/${IDS.bree}`)!, { timeout: 3000 })) as {
      body?: string;
      headers: Record<string, string>;
    };
    expect(JSON.parse(patchCall.body!)).toEqual({
      confirm: true,
      expected_revision: 1,
      display_name: 'Bree-West',
      country: 'DE',
      enabled: true,
      admin_only: false,
    });
    expect(patchCall.headers['idempotency-key']).toBeTruthy();
    expect(await screen.findByTestId('node-bree')).toHaveTextContent('Bree-West');

    // Capabilities: отключаем awg у Angmar
    await user.click(screen.getByTestId('node-angmar'));
    await user.click(within(await screen.findByRole('dialog', { name: 'Angmar' })).getByRole('button', { name: 'Capabilities' }));
    const capDialog = await screen.findByRole('dialog', { name: 'Capabilities: Angmar' });
    const awgEnabled = within(capDialog).getByLabelText('awg включён');
    expect(awgEnabled).toBeChecked();
    await user.click(awgEnabled);
    await user.clear(within(capDialog).getByLabelText('hy2 max_credentials'));
    await user.click(within(capDialog).getByRole('button', { name: 'Сохранить capabilities' }));
    const putCall = (await waitFor(() => h.mockFetch.calls.find((c) => c.method === 'PUT' && c.path === `/v1/admin/nodes/${IDS.angmar}/capabilities`)!, { timeout: 3000 })) as {
      body?: string;
    };
    const putBody = JSON.parse(putCall.body!);
    expect(putBody.confirm).toBe(true);
    expect(putBody.expected_revision).toBe(1);
    expect(putBody.capabilities.map((c: { protocol: string }) => c.protocol)).toEqual(['mieru', 'hy2']);
    expect(putBody.capabilities.find((c: { protocol: string }) => c.protocol === 'hy2').max_credentials).toBe(0);
    expect(h.engine.state.nodes.find((n) => n.slug === 'angmar')!.capabilities.map((c) => c.protocol)).toEqual(['mieru', 'hy2']);
    view.unmount();

    // Профиль demo на Bree показывает новое имя, credential_id не изменился
    expect(h.engine.state.profiles.find((p) => p.profile_id === IDS.profileLaptop)!.credential_id).toBe(
      '0192f0a0-7b3c-7d4e-8f60-000000000701',
    );
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    h.renderApp('/app');
    await screen.findByText('Ноутбук');
    expect(screen.getByTestId(`profile-${IDS.profileLaptop}`)).toHaveTextContent('Bree-West');
  });
});

describe('admin cascades: gate unknown, manual switch with confirm, operations & audit', () => {
  it('shows unknown cascade state when Gate is unreachable and disables switch', async () => {
    const h = setupHarness();
    h.engine.setGateUnreachable(true);
    await h.seedLogin('admin', EXAMPLE_PASSWORDS.admin);
    h.renderApp('/admin/cascades');
    await screen.findByRole('heading', { name: 'Каскады и активный Exit' });
    expect(await screen.findAllByText('Состояние неизвестно')).toHaveLength(3);
    expect(screen.queryByText(/Активный Exit:/)).not.toBeInTheDocument();
    await userEvent.setup().click(screen.getByTestId('cascade-awg'));
    const details = await screen.findByRole('dialog');
    expect(details).toHaveTextContent('Каскад: состояние неизвестно');
    expect(within(details).queryByRole('button', { name: 'Переключить Exit' })).not.toBeInTheDocument();
  });

  it('switches active Exit for one protocol (202 + polling), keeps other protocols/profiles intact, logs audit', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    h.engine.setNodeHealthy('isengard');
    await h.seedLogin('admin', EXAMPLE_PASSWORDS.admin);
    h.renderApp('/admin/cascades');
    await screen.findByRole('heading', { name: 'Каскады и активный Exit' });
    const mieruCard = await screen.findByTestId('cascade-mieru');
    expect(mieruCard).toHaveTextContent('Доступно Exit: 2 из 2');
    expect(mieruCard).toHaveTextContent('Активный Exit: Bree (DE)');
    expect(screen.queryByLabelText('Целевой Exit')).not.toBeInTheDocument();
    await user.click(mieruCard);
    const details = await screen.findByRole('dialog', { name: 'Mieru' });
    expect(details).toHaveTextContent('owner: gate');
    expect(details).toHaveTextContent('auto_failback: false');
    expect(details).not.toHaveTextContent('1 Exit — резервный Exit недоступен');

    const exitDropdown = within(details).getByRole('combobox', { name: 'Целевой Exit' });
    exitDropdown.focus();
    await user.keyboard('{ArrowDown}');
    expect(within(details).getByRole('option', { name: /Isengard/ })).toHaveAttribute('aria-selected', 'true');
    await user.keyboard('{Escape}');
    expect(exitDropdown).toHaveAttribute('aria-expanded', 'false');
    expect(details).toBeInTheDocument();
    await user.keyboard('{ArrowDown}{Enter}');
    expect(exitDropdown).toHaveTextContent('Isengard');
    await user.type(within(details).getByLabelText('Причина (необязательно)'), 'Плановое обслуживание');
    h.mockFetch.calls.length = 0;
    await user.click(within(details).getByRole('button', { name: 'Переключить Exit' }));
    await user.keyboard('{Escape}');
    const resumed = await screen.findByRole('dialog', { name: 'Mieru' });
    expect(within(resumed).getByLabelText('Причина (необязательно)')).toHaveValue('Плановое обслуживание');
    await user.click(within(resumed).getByRole('button', { name: 'Переключить Exit' }));

    const confirm = await screen.findByRole('dialog', { name: 'Переключить Exit для Mieru?' });
    expect(confirm).toHaveTextContent('Маршрут изменится для всех пользователей протокола');
    await user.click(within(confirm).getByRole('button', { name: 'Переключить' }));

    const switchCall = (await waitFor(() => h.mockFetch.calls.find((c) => c.path === '/v1/admin/cascades/mieru/switch')!, { timeout: 3000 })) as {
      method: string;
      body?: string;
      headers: Record<string, string>;
    };
    expect(switchCall.method).toBe('POST');
    expect(JSON.parse(switchCall.body!)).toEqual({
      confirm: true,
      expected_revision: 1,
      target_exit_node_id: IDS.isengard,
      reason: 'Плановое обслуживание',
    });
    expect(switchCall.headers['idempotency-key']).toBeTruthy();
    expect(await screen.findByText(/Switch Mieru → Isengard принят \(202\)/)).toBeInTheDocument();

    await waitFor(
      () => {
        expect(h.engine.state.cascades.mieru.active_node_id).toBe(IDS.isengard);
        expect(h.engine.state.cascades.mieru.source).toBe('manual');
      },
      { timeout: 3000 },
    );
    await waitFor(
      () => {
        const activeLine = screen.getByTestId('cascade-mieru').querySelector('.cascade-active-line');
        expect(activeLine?.textContent).toContain('Isengard (DE)');
      },
      { timeout: 4000 },
    );
    await user.click(screen.getByTestId('cascade-mieru'));
    expect(within(await screen.findByRole('dialog', { name: 'Mieru' })).getByText('manual')).toBeInTheDocument();
    await user.keyboard('{Escape}');
    // Другие протоколы не изменились
    expect(h.engine.state.cascades.hy2.active_node_id).toBe(IDS.bree);
    expect(h.engine.state.cascades.awg.active_node_id).toBe(IDS.bree);
    // credential_id профилей не изменился
    expect(h.engine.state.profiles.find((p) => p.profile_id === IDS.profilePhone)!.credential_id).toBe(
      '0192f0a0-7b3c-7d4e-8f60-000000000702',
    );

    // Операции
    await user.click(screen.getByRole('link', { name: 'Операции' }));
    await screen.findByRole('heading', { name: 'Операции' });
    expect(await screen.findByText('switch_cascade_exit')).toBeInTheDocument();
    // Аудит
    await user.click(screen.getByRole('link', { name: 'Аудит' }));
    await screen.findByRole('heading', { name: 'Журнал аудита' });
    expect((await screen.findAllByText('cascade.switch')).length).toBeGreaterThanOrEqual(1);
    expect(document.body.innerHTML).not.toContain('EXAMPLE_ONLY_NOT_A_REAL_SECRET');
  });
});
