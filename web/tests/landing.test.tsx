import { describe, expect, it } from 'vitest';
import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { EXAMPLE_PASSWORDS, setupHarness } from './helpers';

describe('landing page (/)', () => {
  it('renders the Avari Keys landing with login form immediately and switches to registration', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    h.renderApp('/');

    expect(await screen.findByRole('heading', { name: /Свободный интернет/ })).toBeInTheDocument();
    expect(document.title).toBe('Avari Keys — личный кабинет и ключи доступа');
    expect(screen.getByRole('heading', { name: 'Вход в кабинет' })).toBeInTheDocument();
    expect(document.getElementById('auth')).not.toBeNull();

    // Навигация по разделам лендинга
    const header = document.querySelector('.landing-header') as HTMLElement;
    expect(within(header).getByRole('link', { name: 'Возможности' })).toHaveAttribute('href', '#features');
    expect(within(header).getByRole('link', { name: 'Архитектура' })).toHaveAttribute('href', '#architecture');
    expect(within(header).getByRole('button', { name: 'Снежинки' })).toHaveAttribute('aria-pressed', 'true');

    await user.click(screen.getByRole('button', { name: 'Регистрация' }));
    expect(screen.getByRole('heading', { name: 'Заявка на доступ' })).toBeInTheDocument();
    expect(screen.getByLabelText('Повторите пароль')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Отправить заявку' })).toBeInTheDocument();

    // FAQ раскрывается
    const faqQuestion = screen.getByRole('button', { name: /Чем Avari Keys отличается от Avari Gate/ });
    expect(faqQuestion).toHaveAttribute('aria-expanded', 'true');
    await user.click(screen.getByRole('button', { name: /Где хранятся пароли и секреты/ }));
    expect(screen.getAllByText(/POST \/v1\/profiles\/\{id\}\/secret/).length).toBeGreaterThan(0);
  });

  it('logs in from the landing hero form and opens the cabinet', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    h.renderApp('/');

    const auth = document.getElementById('auth')!;
    await user.type(within(auth).getByLabelText('Логин'), 'demo');
    await user.type(within(auth).getByLabelText('Пароль'), EXAMPLE_PASSWORDS.demo);
    await user.click(within(auth).getByRole('button', { name: 'Войти' }));

    await screen.findByRole('heading', { name: 'Мои профили' });
    expect(await screen.findByText('Ноутбук')).toBeInTheDocument();
    expect(window.location.pathname).toBe('/app');
    expect(localStorage.length).toBe(0);
    expect(sessionStorage.length).toBe(0);
    expect(document.cookie).not.toContain(EXAMPLE_PASSWORDS.demo);
  });

  it('shows an error for invalid credentials without leaving the landing', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    h.renderApp('/');

    const auth = document.getElementById('auth')!;
    await user.type(within(auth).getByLabelText('Логин'), 'demo');
    await user.type(within(auth).getByLabelText('Пароль'), 'WRONG_PASSWORD_EXAMPLE');
    await user.click(within(auth).getByRole('button', { name: 'Войти' }));

    expect(await within(auth).findByRole('alert')).toHaveTextContent('Неверный логин или пароль');
    expect(window.location.pathname).toBe('/');
  });

  it('registers a new user from the landing and redirects to onboarding', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    h.renderApp('/');

    await user.click(screen.getByRole('button', { name: 'Регистрация' }));
    const auth = document.getElementById('auth')!;
    await user.type(within(auth).getByLabelText('Логин'), 'landing_user');
    await user.type(within(auth).getByLabelText('Пароль'), 'EXAMPLE_NEW_PASS_123');
    await user.type(within(auth).getByLabelText('Повторите пароль'), 'EXAMPLE_NEW_PASS_123');
    await user.type(within(auth).getByLabelText('Комментарий для администратора'), 'Доступ для ноутбука');
    await user.click(within(auth).getByRole('button', { name: 'Отправить заявку' }));

    expect(await screen.findByRole('heading', { name: 'Заявка на доступ' })).toBeInTheDocument();
    expect(await screen.findByText(/Ожидаем решение администратора/)).toBeInTheDocument();
    await waitFor(() => expect(window.location.pathname).toBe('/start'));

    const registerCall = h.mockFetch.calls.find((c) => c.path === '/v1/auth/register')!;
    expect(JSON.parse(registerCall.body!)).toEqual({
      login: 'landing_user',
      password: 'EXAMPLE_NEW_PASS_123',
      note: 'Доступ для ноутбука',
    });
    expect(h.mockFetch.calls.filter((c) => c.path === '/v1/auth/login')).toHaveLength(1);
  });

  it('renders interactive architecture and comparison blocks', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    h.renderApp('/');

    expect(await screen.findByRole('heading', { name: /Каскад, где каждый шаг/ })).toBeInTheDocument();
    const arch = document.getElementById('architecture')!;
    // Aurora получает публичную топологию и показывает маршруты без переключателя протоколов
    expect((await within(arch).findAllByText('Mirkwood')).length).toBeGreaterThan(0);
    expect(within(arch).getAllByText('Bree').length).toBeGreaterThan(0);
    expect(within(arch).getAllByText('РуНет').length).toBeGreaterThan(0);
    expect(within(arch).queryByRole('button', { name: 'Mieru' })).toBeNull();
    expect(h.mockFetch.calls.some((c) => c.path === '/v1/public/topology')).toBe(true);

    // Наведение на Телефон подсвечивает каскадный маршрут и показывает тултипы этапов
    fireEvent.mouseEnter(within(arch).getByRole('button', { name: 'Телефон — каскадный маршрут' }));
    const phoneNode = within(arch)
      .getByRole('button', { name: 'Телефон — каскадный маршрут' })
      .closest('[data-ak-node]') as HTMLElement;
    expect(phoneNode).toHaveClass('is-route');
    expect(within(arch).getAllByText(/Каскадный сервер принимает трафик/).length).toBeGreaterThan(0);
    expect(within(arch).getAllByText(/РуНет: российские сайты/).length).toBeGreaterThan(0);

    // Наведение на Компьютер выбирает произвольный здоровый прямой узел
    fireEvent.mouseEnter(within(arch).getByRole('button', { name: 'Компьютер — прямой маршрут' }));
    expect(within(arch).getAllByText(/прямой маршрут/).length).toBeGreaterThan(0);
    fireEvent.mouseLeave(within(arch).getByRole('button', { name: 'Компьютер — прямой маршрут' }));

    // Слайдер сравнения работает как range
    const range = screen.getByRole('slider', { name: 'Сравнить обычный VPN и каскад Avari Keys' });
    expect(range).toHaveValue('50');
    fireEvent.change(range, { target: { value: '70' } });
    expect(range).toHaveValue('70');
    await user.click(screen.getByRole('button', { name: /Где хранятся пароли/ }));
  });
});
