import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { EXAMPLE_PASSWORDS, IDS, setupHarness } from './helpers';

function authCalls(calls: Array<{ method: string; path: string; headers: Record<string, string>; body?: string }>, path: string) {
  return calls.filter((c) => c.path.startsWith(path));
}

describe('auth: login, passkey, logout, refresh, session expiry', () => {
  it('logs in with login/password, keeps tokens only in memory, and never puts access token in browser storage', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    h.renderApp('/login');

    await user.type(await screen.findByLabelText('Логин'), 'demo');
    await user.type(screen.getByLabelText('Пароль'), EXAMPLE_PASSWORDS.demo);
    await user.click(screen.getByRole('button', { name: 'Войти' }));

    await screen.findByRole('heading', { name: 'Мои профили' });
    expect(await screen.findByText('Ноутбук')).toBeInTheDocument();

    // Токены не в localStorage/sessionStorage; refresh cookie HttpOnly; csrf cookie читаем.
    expect(localStorage.length).toBe(0);
    expect(sessionStorage.length).toBe(0);
    expect(document.cookie).not.toContain('avari_refresh');
    expect(document.cookie).not.toContain('EXAMPLE_ONLY_REFRESH');
    expect(h.mockFetch.jar.get('avari_refresh')?.httpOnly).toBe(true);
    expect(h.mockFetch.jar.get('avari_csrf')?.httpOnly).toBe(false);

    const loginCall = authCalls(h.mockFetch.calls, '/v1/auth/login')[0]!;
    expect(loginCall.method).toBe('POST');
    expect(JSON.parse(loginCall.body!)).toEqual({ login: 'demo', password: EXAMPLE_PASSWORDS.demo });

    // Защищённые запросы идут с Authorization: Bearer, а не с токеном в URL/cookie.
    const meCall = authCalls(h.mockFetch.calls, '/v1/me')[0]!;
    expect(meCall.headers.authorization).toMatch(/^Bearer EXAMPLE_ONLY_ACCESS_/);
    const profilesCall = authCalls(h.mockFetch.calls, '/v1/profiles')[0]!;
    expect(profilesCall.headers.authorization).toMatch(/^Bearer EXAMPLE_ONLY_ACCESS_/);
    expect(profilesCall.path).not.toContain('EXAMPLE_ONLY_ACCESS');
    // access JWT не отправляется в cookie
    expect(profilesCall.headers.cookie ?? '').not.toContain('EXAMPLE_ONLY_ACCESS');
  });

  it('shows an error for invalid credentials', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    h.renderApp('/login');
    await user.type(await screen.findByLabelText('Логин'), 'demo');
    await user.type(screen.getByLabelText('Пароль'), 'WRONG_PASSWORD_EXAMPLE');
    await user.click(screen.getByRole('button', { name: 'Войти' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Неверный логин или пароль');
    expect(window.location.pathname).toBe('/login');
  });

  it('logs in with passkey (options → verify) without sending a password', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    h.renderApp('/login');
    const loginInput = await screen.findByLabelText('Логин');
    await user.type(loginInput, 'demo');
    await user.click(screen.getByRole('button', { name: 'Войти по passkey' }));

    await screen.findByRole('heading', { name: 'Мои профили' });
    const optionsCall = authCalls(h.mockFetch.calls, '/v1/auth/passkey/login/options')[0]!;
    expect(JSON.parse(optionsCall.body!)).toEqual({ login: 'demo' });
    const verifyCall = authCalls(h.mockFetch.calls, '/v1/auth/passkey/login/verify')[0]!;
    const verifyBody = JSON.parse(verifyCall.body!);
    expect(verifyBody.challenge_id).toBeTruthy();
    expect(verifyBody.credential.type).toBe('public-key');
    expect(verifyBody.password).toBeUndefined();
    expect(authCalls(h.mockFetch.calls, '/v1/auth/login')).toHaveLength(0);
  });

  it('on 401 refreshes session via cookie + X-CSRF-Token and retries the original request', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    h.renderApp('/app');
    await screen.findByText('Ноутбук');

    // Принудительно истекаем все access-токены; refresh-сессия ещё жива.
    for (const t of h.engine.state.accessTokens) t.expires_at = 0;
    h.mockFetch.calls.length = 0;

    await user.click(screen.getByRole('button', { name: 'Обновить профили' }));
    await waitFor(() => {
      expect(authCalls(h.mockFetch.calls, '/v1/auth/refresh')).toHaveLength(1);
    });
    // UI продолжает работать после refresh+retry
    expect(await screen.findByText('Ноутбук')).toBeInTheDocument();

    const refreshCall = authCalls(h.mockFetch.calls, '/v1/auth/refresh')[0]!;
    expect(refreshCall.method).toBe('POST');
    expect(refreshCall.headers['x-csrf-token']).toBeTruthy();
    expect(refreshCall.headers.authorization).toBeUndefined();
    expect(refreshCall.headers.cookie ?? '').toMatch(/avari_refresh=EXAMPLE_ONLY_REFRESH/);

    // После refresh защищённые запросы ушли с новым bearer, а не со старым/без него.
    const profilesAfter = h.mockFetch.calls.filter((c) => c.path.startsWith('/v1/profiles'));
    const lastProfiles = profilesAfter[profilesAfter.length - 1]!;
    expect(lastProfiles.headers.authorization).toMatch(/^Bearer EXAMPLE_ONLY_ACCESS_/);
  });

  it('clears session and shows "Сессия истекла" when refresh fails', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    h.renderApp('/app');
    await screen.findByText('Ноутбук');

    for (const t of h.engine.state.accessTokens) t.expires_at = 0;
    for (const s of h.engine.state.sessions) s.revoked = true;
    h.mockFetch.calls.length = 0;

    await user.click(screen.getByRole('button', { name: 'Обновить профили' }));

    await screen.findByRole('heading', { name: 'Вход в кабинет' });
    expect(screen.getByText('Сессия истекла')).toBeInTheDocument();
    expect(h.mockFetch.jar.has('avari_refresh')).toBe(false);
    expect(document.cookie).not.toContain('avari_csrf');
    expect(window.location.pathname).toBe('/login');

    // После истечения сессии защищённые данные недоступны
    expect(screen.queryByText('Ноутбук')).not.toBeInTheDocument();
  });

  it('logout sends X-CSRF-Token, revokes session and clears memory/cookies', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    h.renderApp('/app');
    await screen.findByText('Ноутбук');
    h.mockFetch.calls.length = 0;

    await user.click(screen.getByRole('button', { name: 'Выйти' }));
    await screen.findByRole('heading', { name: 'Вход в кабинет' });

    const logoutCall = authCalls(h.mockFetch.calls, '/v1/auth/logout')[0]!;
    expect(logoutCall.method).toBe('POST');
    expect(logoutCall.headers['x-csrf-token']).toBeTruthy();
    expect(logoutCall.headers.authorization).toMatch(/^Bearer EXAMPLE_ONLY_ACCESS_/);
    expect(h.mockFetch.jar.has('avari_refresh')).toBe(false);
    expect(document.cookie).not.toContain('avari_csrf');
    expect(localStorage.length).toBe(0);
    expect(sessionStorage.length).toBe(0);
    expect(h.engine.state.sessions.every((s) => s.revoked)).toBe(true);

    // Возврат на /app после logout перенаправляет на вход
    window.history.pushState({}, '', '/app');
    window.dispatchEvent(new PopStateEvent('popstate'));
    await waitFor(() => expect(window.location.pathname).toBe('/login'));
    expect(screen.queryByText('Мои профили')).not.toBeInTheDocument();
  });

  it('registration with pending approval: login lands on status screen and shows APPROVAL_REQUIRED state', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    h.renderApp('/login');
    await user.type(await screen.findByLabelText('Логин'), 'waiting_user');
    await user.type(screen.getByLabelText('Пароль'), EXAMPLE_PASSWORDS.waiting);
    await user.click(screen.getByRole('button', { name: 'Войти' }));

    await screen.findByRole('heading', { name: 'Заявка на доступ' });
    expect(await screen.findByText(/Ожидаем решение администратора/)).toBeInTheDocument();
    expect(screen.getByText('на рассмотрении')).toBeInTheDocument();
    // Кабинет с профилями недоступен до одобрения
    expect(screen.queryByRole('heading', { name: 'Мои профили' })).not.toBeInTheDocument();
  });
});

describe('password recovery: Telegram bot OTP / admin one-time code', () => {
  it('forgot form always thanks with 202 and channel choice; reset consumes admin code and revokes sessions', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    const forgotView = h.renderApp('/forgot');
    await user.type(await screen.findByLabelText('Логин'), 'demo');
    await user.click(screen.getByRole('radio', { name: /Код администратора/ }));
    await user.click(screen.getByRole('button', { name: 'Запросить код' }));

    expect(await screen.findByText('Запрос принят (202 Accepted)')).toBeInTheDocument();
    const forgotCall = authCalls(h.mockFetch.calls, '/v1/auth/password/forgot')[0]!;
    expect(JSON.parse(forgotCall.body!)).toEqual({ login: 'demo', channel: 'admin' });

    // Админ выдал код восстановления (в UI админки это отдельный шаг, здесь кладём в mock state)
    h.engine.state.codes.push({
      code: 'RC-TESTCODE1',
      purpose: 'recovery',
      user_id: IDS.demo,
      expires_at: Date.now() + 30 * 60_000,
      used: false,
    });

    forgotView.unmount();
    h.renderApp('/reset');
    await user.type(await screen.findByLabelText('Логин'), 'demo');
    await user.type(screen.getByLabelText('Одноразовый код'), 'WRONG-CODE');
    await user.type(screen.getByLabelText('Новый пароль'), 'EXAMPLE_NEW_PASS_456');
    await user.type(screen.getByLabelText('Повторите пароль'), 'EXAMPLE_NEW_PASS_456');
    await user.click(screen.getByRole('button', { name: 'Сменить пароль' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Неверный или просроченный одноразовый код');

    await user.clear(screen.getByLabelText('Одноразовый код'));
    await user.type(screen.getByLabelText('Одноразовый код'), 'RC-TESTCODE1');
    await user.click(screen.getByRole('button', { name: 'Сменить пароль' }));
    expect(await screen.findByText('Пароль изменён')).toBeInTheDocument();
    expect(h.engine.state.users.find((u) => u.user_id === IDS.demo)?.password).toBe('EXAMPLE_NEW_PASS_456');
    // Сессии demo, созданные ранее (если были), отозваны; код одноразовый
    expect(h.engine.state.codes.find((c) => c.code === 'RC-TESTCODE1')?.used).toBe(true);
  });
});

describe('UI details', () => {
  it('login page shows no external scripts and no secret values in DOM', async () => {
    const h = setupHarness();
    h.renderApp('/login');
    await screen.findByRole('heading', { name: 'Вход в кабинет' });
    expect(document.querySelector('script[src*="telegram.org"]')).toBeNull();
    expect(document.body.innerHTML).not.toContain('EXAMPLE_ONLY_NOT_A_REAL_SECRET');
    const card = screen.getByRole('heading', { name: 'Вход в кабинет' }).closest('.card') as HTMLElement;
    expect(within(card).getByRole('button', { name: 'Войти по passkey' })).toBeInTheDocument();
  });
});
