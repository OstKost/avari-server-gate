import { describe, expect, it } from 'vitest';
import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { IDS, setupHarness } from './helpers';

async function fillRegistrationForm(
  user: ReturnType<typeof userEvent.setup>,
  values: { login: string; password?: string; note?: string; tgUsername?: string; tgId?: string },
) {
  await user.type(await screen.findByLabelText('Логин'), values.login);
  await user.type(screen.getByLabelText('Пароль'), values.password ?? 'EXAMPLE_NEW_PASS_123');
  await user.type(screen.getByLabelText('Повторите пароль'), values.password ?? 'EXAMPLE_NEW_PASS_123');
  if (values.note) await user.type(screen.getByLabelText('Комментарий для администратора'), values.note);
  if (values.tgUsername) await user.type(screen.getByLabelText('Telegram username (необязательно)'), values.tgUsername);
  if (values.tgId) await user.type(screen.getByLabelText('Telegram ID (необязательно)'), values.tgId);
}

describe('web onboarding without Telegram (/start)', () => {
  it('validates the registration form client-side', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    h.renderApp('/start');
    await user.click(await screen.findByRole('button', { name: 'Зарегистрироваться' }));
    expect(await screen.findByText(/Логин: 3–64 символа/)).toBeInTheDocument();
    expect(screen.getByText('Пароль должен быть не короче 12 символов.')).toBeInTheDocument();
    expect(h.mockFetch.calls.filter((c) => c.path === '/v1/auth/register')).toHaveLength(0);

    await fillRegistrationForm(user, { login: 'new_user', password: 'short', tgId: 'not-digits' });
    await user.click(screen.getByRole('button', { name: 'Зарегистрироваться' }));
    expect(screen.getByText('Пароль должен быть не короче 12 символов.')).toBeInTheDocument();
    expect(screen.getByText('Telegram ID должен состоять только из цифр.')).toBeInTheDocument();
    expect(h.mockFetch.calls.filter((c) => c.path === '/v1/auth/register')).toHaveLength(0);
  });

  it('registers, polls pending → approved, tracks bootstrap provisioning → ready, then opens cabinet', async () => {
    const user = userEvent.setup();
    // Большая задержка применения операции, чтобы polling успел показать provisioning до ready.
    const h = setupHarness({ applyDelayMs: 700 });
    h.renderApp('/start');

    await fillRegistrationForm(user, {
      login: 'new_member',
      note: 'Доступ для личного ноутбука',
      tgUsername: '@example_new_tg',
      tgId: '100000099',
    });
    await user.click(screen.getByRole('button', { name: 'Зарегистрироваться' }));

    // Автоматический вход после регистрации: ограниченная сессия только для статуса заявки.
    await screen.findByRole('heading', { name: 'Заявка на доступ' });
    expect(await screen.findByText(/Ожидаем решение администратора/)).toBeInTheDocument();
    expect(screen.getByText('на рассмотрении')).toBeInTheDocument();

    const registerCall = h.mockFetch.calls.find((c) => c.path === '/v1/auth/register')!;
    const registerBody = JSON.parse(registerCall.body!);
    expect(registerBody).toEqual({
      login: 'new_member',
      password: 'EXAMPLE_NEW_PASS_123',
      note: 'Доступ для личного ноутбука',
      telegram_username: 'example_new_tg',
      telegram_user_id: '100000099',
    });
    expect(h.mockFetch.jar.get('avari_refresh')?.httpOnly).toBe(true);
    expect(localStorage.length).toBe(0);
    expect(sessionStorage.length).toBe(0);
    expect(document.cookie).not.toContain('EXAMPLE_NEW_PASS_123');

    const reg = h.engine.state.registrations.find((r) => r.login === 'new_member')!;
    expect(reg.status).toBe('pending');

    // Администратор одобряет заявку (через API, отдельная админ-сессия).
    const approve = await h.adminCall('POST', `/v1/admin/registrations/${reg.registration_id}/approve`, { confirm: true });
    expect(approve.status).toBe(202);

    // Polling сам обновляет статус: approved + bootstrap provisioning → ready.
    await screen.findByText('Заявка одобрена', {}, { timeout: 4000 });
    await screen.findByText('Создаём AWG Direct профиль…', {}, { timeout: 4000 });
    await screen.findByText('AWG Direct профиль готов', {}, { timeout: 4000 });
    expect(screen.getByText(/Narsil/)).toBeInTheDocument();
    // Mithlond не выбран для обычного пользователя
    expect(screen.queryByText(/Mithlond/)).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Открыть кабинет' }));
    await screen.findByRole('heading', { name: 'Мои профили' });
    const card = (await screen.findByTestId(new RegExp('profile-'))).closest('article') as HTMLElement;
    expect(card).toHaveTextContent('Bootstrap AWG Direct');
    expect(card).toHaveTextContent('Narsil');
    await waitFor(() => expect(card).toHaveTextContent('активен'));
  });

  it('shows rejection reason and stops polling after rejection', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    h.renderApp('/start');
    await fillRegistrationForm(user, { login: 'reject_me' });
    await user.click(screen.getByRole('button', { name: 'Зарегистрироваться' }));
    await screen.findByRole('heading', { name: 'Заявка на доступ' });
    await screen.findByText(/Ожидаем решение администратора/);

    const reg = h.engine.state.registrations.find((r) => r.login === 'reject_me')!;
    const reject = await h.adminCall('POST', `/v1/admin/registrations/${reg.registration_id}/reject`, {
      confirm: true,
      reason: 'Закрытая бета: лимит участников исчерпан',
    });
    expect(reject.status).toBe(200);

    await screen.findByText('Заявка отклонена', {}, { timeout: 4000 });
    expect(screen.getByTestId('rejection-reason')).toHaveTextContent('Закрытая бета: лимит участников исчерпан');
    expect(screen.getByRole('heading', { name: 'Заявка на доступ' })).toBeInTheDocument();

    const countAfterReject = h.mockFetch.calls.filter((c) => c.path === '/v1/me/registration').length;
    await new Promise((resolve) => setTimeout(resolve, 800));
    const countLater = h.mockFetch.calls.filter((c) => c.path === '/v1/me/registration').length;
    expect(countLater).toBe(countAfterReject);
  });

  it('shows "Ожидает доступный узел" without partial records when no AWG direct node is available; retry bootstrap later', async () => {
    const user = userEvent.setup();
    const h = setupHarness({ applyDelayMs: 100 });
    for (const slug of ['rivendell', 'bree', 'narsil', 'angmar', 'isengard']) h.engine.setNodeUnavailable(slug);
    h.renderApp('/start');
    await fillRegistrationForm(user, { login: 'node_waiter' });
    await user.click(screen.getByRole('button', { name: 'Зарегистрироваться' }));
    await screen.findByRole('heading', { name: 'Заявка на доступ' });
    await screen.findByText(/Ожидаем решение администратора/);

    const reg = h.engine.state.registrations.find((r) => r.login === 'node_waiter')!;
    const approve = await h.adminCall('POST', `/v1/admin/registrations/${reg.registration_id}/approve`, { confirm: true });
    expect(approve.status).toBe(202);
    expect((approve.body as any).bootstrap.status).toBe('awaiting_node');

    await screen.findByText('Заявка одобрена', {}, { timeout: 4000 });
    await screen.findByText('Ожидает доступный узел', {}, { timeout: 4000 });
    expect(screen.getByText(/нет подходящего здорового direct-узла с AWG/)).toBeInTheDocument();
    // Частичных профилей нет
    const userRecord = h.engine.state.users.find((u) => u.login === 'node_waiter')!;
    expect(h.engine.state.profiles.filter((p) => p.user_id === userRecord.user_id)).toHaveLength(0);

    // Узел Bree вернулся, админ повторяет bootstrap вручную.
    h.engine.setNodeHealthy('bree');
    const retry = await h.adminCall('POST', `/v1/admin/registrations/${reg.registration_id}/bootstrap`, { confirm: true });
    expect(retry.status).toBe(202);
    expect((retry.body as any).bootstrap.node_display_name).toBe('Bree');

    await screen.findByText('AWG Direct профиль готов', {}, { timeout: 4000 });
    expect(h.engine.state.profiles.filter((p) => p.user_id === userRecord.user_id)).toHaveLength(1);
    // На Mithlond ничего не создано
    expect(h.engine.state.profiles.some((p) => p.node_id === IDS.mithlond && p.user_id === userRecord.user_id)).toBe(false);
  });
});
