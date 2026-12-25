import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { IDS, setupHarness } from './helpers';

const originalCreateObjectURL = URL.createObjectURL;
const originalRevokeObjectURL = URL.revokeObjectURL;

afterEach(() => {
  URL.createObjectURL = originalCreateObjectURL;
  URL.revokeObjectURL = originalRevokeObjectURL;
});

function installDownloadCapture() {
  const blobs: Array<{ blob: Blob; name: string }> = [];
  URL.createObjectURL = vi.fn((blob: Blob) => {
    blobs.push({ blob, name: '' });
    return `blob:mock-${blobs.length}`;
  }) as typeof URL.createObjectURL;
  URL.revokeObjectURL = vi.fn() as typeof URL.revokeObjectURL;
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
    const last = blobs[blobs.length - 1];
    if (last) last.name = this.download;
  });
  return blobs;
}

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
    expect(screen.getByText('Пароль должен быть 6–256 символов.')).toBeInTheDocument();
    expect(h.mockFetch.calls.filter((c) => c.path === '/v1/auth/register')).toHaveLength(0);

    await fillRegistrationForm(user, { login: 'new_user', password: 'short', tgId: 'not-digits' });
    await user.click(screen.getByRole('button', { name: 'Зарегистрироваться' }));
    expect(screen.getByText('Пароль должен быть 6–256 символов.')).toBeInTheDocument();
    expect(screen.getByText('Telegram ID должен состоять только из цифр.')).toBeInTheDocument();
    expect(h.mockFetch.calls.filter((c) => c.path === '/v1/auth/register')).toHaveLength(0);

    await user.clear(screen.getByLabelText('Логин'));
    await user.clear(screen.getByLabelText('Пароль'));
    await user.clear(screen.getByLabelText('Повторите пароль'));
    await user.clear(screen.getByLabelText('Telegram ID (необязательно)'));
    await fillRegistrationForm(user, { login: 'new_user', password: 'abcdef', tgId: '123456' });
    await user.click(screen.getByRole('button', { name: 'Зарегистрироваться' }));
    expect(screen.getByText('Пароль должен содержать минимум одну букву и одну цифру.')).toBeInTheDocument();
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
    // Polling останавливается после ready, чтобы не долбить CP каждую секунду.
    const pollingAtReady = h.mockFetch.calls.filter((c) => c.path === '/v1/me/registration').length;
    await new Promise((resolve) => setTimeout(resolve, 350));
    expect(h.mockFetch.calls.filter((c) => c.path === '/v1/me/registration')).toHaveLength(pollingAtReady);
    // Mithlond не выбран для обычного пользователя
    expect(screen.queryByText(/Mithlond/)).not.toBeInTheDocument();

    // Сразу в статусе bootstrap: QR, .conf с иконкой файла и ссылка vpn://.
    const userRecord = h.engine.state.users.find((u) => u.login === 'new_member')!;
    const bootstrapProfile = h.engine.state.profiles.find((p) => p.user_id === userRecord.user_id)!;
    await waitFor(
      () =>
        expect(
          h.mockFetch.calls.filter(
            (c) => c.method === 'POST' && c.path === `/v1/profiles/${bootstrapProfile.profile_id}/secret`,
          ),
        ).toHaveLength(1),
      { timeout: 4000 },
    );
    expect(await screen.findByAltText('QR-код профиля', {}, { timeout: 4000 })).toBeInTheDocument();
    const downloadButton = await screen.findByRole('button', { name: 'Скачать .conf' });
    expect(downloadButton.querySelector('svg')).not.toBeNull();
    const vpnLink = await screen.findByTestId('vpn-uri-link', {}, { timeout: 4000 });
    expect(vpnLink).toHaveAttribute('href', expect.stringMatching(/^vpn:\/\//));
    expect(vpnLink.getAttribute('href')).not.toContain('EXAMPLE_ONLY_NOT_A_REAL_SECRET');

    // Секрет не попал в URL/storage/cookie.
    expect(window.location.href).not.toContain('EXAMPLE_ONLY');
    expect(localStorage.length).toBe(0);
    expect(sessionStorage.length).toBe(0);
    expect(document.cookie).not.toContain('EXAMPLE_ONLY');

    const clipboardWrite = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: clipboardWrite }, configurable: true });
    await user.click(screen.getByRole('button', { name: 'Копировать ссылку' }));
    expect(clipboardWrite).toHaveBeenCalledWith(expect.stringMatching(/^vpn:\/\//));

    const downloads = installDownloadCapture();
    await user.click(downloadButton);
    expect(downloads).toHaveLength(1);
    expect(downloads[0]!.name).toMatch(/^avari-awg-direct-new_member\.conf$/);
    expect(await downloads[0]!.blob.text()).toContain('EXAMPLE_ONLY_NOT_A_REAL_SECRET');

    await user.click(screen.getByRole('button', { name: 'Открыть кабинет' }));
    await screen.findByRole('heading', { name: 'Мои профили' });
    await waitFor(() =>
      expect(
        h.mockFetch.calls.some(
          (c) => c.path === '/v1/me/visits' && c.method === 'POST' && JSON.parse(c.body ?? '{}').surface === 'cabinet',
        ),
      ).toBe(true),
    );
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
    expect(screen.getByText(/узлы временно недоступны/)).toBeInTheDocument();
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
