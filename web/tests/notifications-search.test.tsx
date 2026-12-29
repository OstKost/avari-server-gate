import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { EXAMPLE_PASSWORDS, setupHarness } from './helpers';

describe('admin notifications, counters and global search', () => {
  it('renders real counters, notification popover and grouped search results', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    await h.seedLogin('admin', EXAMPLE_PASSWORDS.admin);
    h.renderApp('/admin/monitoring');

    await screen.findByRole('heading', { name: 'Мониторинг кластера' });
    expect(screen.queryByText(/Avari Server Gate · стабильно/)).not.toBeInTheDocument();

    const nav = screen.getByRole('navigation', { name: 'Разделы админ-панели' });
    const regLink = within(nav).getByRole('link', { name: 'Заявки' });
    await waitFor(() => expect(regLink).toHaveTextContent('1'));

    const snow = screen.getByRole('button', { name: 'Снежинки' });
    expect(snow).toHaveAttribute('aria-pressed', 'true');
    expect(snow.nextElementSibling).toHaveClass('ad-notif');

    const bell = await screen.findByRole('button', { name: /Уведомления: \d+/ });
    expect(bell).not.toHaveTextContent('444');
    await user.click(bell);
    const notifDialog = await screen.findByRole('dialog', { name: 'Уведомления' });
    expect(notifDialog).toHaveTextContent('Заявки ждут решения');

    const search = screen.getByLabelText('Поиск по кластеру');
    await user.type(search, 'waiting');
    const searchPanel = await screen.findByRole('dialog', { name: 'Результаты поиска' });
    expect(await within(searchPanel).findByText('Пользователи')).toBeInTheDocument();
    expect(within(searchPanel).getByText('Заявки')).toBeInTheDocument();
    expect(await within(searchPanel).findAllByText('waiting_user')).toHaveLength(2);
    const results = within(searchPanel).getAllByRole('button', { name: /waiting_user/ });
    await user.click(results[1]!);

    await screen.findByRole('heading', { name: 'Очередь заявок' });
    expect(screen.getByLabelText('Поиск по заявкам')).toHaveValue('waiting_user');
  });

  it('filters admin list endpoints by q in mock CP', async () => {
    const h = setupHarness();
    await h.seedLogin('admin', EXAMPLE_PASSWORDS.admin);
    const users = await h.adminCall<{ items: Array<{ login: string }> }>('GET', '/v1/admin/users?q=demo');
    expect(users.status).toBe(200);
    expect(users.body.items.length).toBeGreaterThan(0);
    expect(users.body.items.every((u) => u.login.toLowerCase().includes('demo'))).toBe(true);

    const regs = await h.adminCall<{ items: Array<{ login: string }> }>('GET', '/v1/admin/registrations?q=waiting');
    expect(regs.status).toBe(200);
    expect(regs.body.items).toHaveLength(1);
    expect(regs.body.items[0]!.login).toBe('waiting_user');
  });
});

describe('cabinet notifications and API status', () => {
  it('shows notification popover and bell-sized refresh without hardcoded API status', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    h.renderApp('/app');

    await screen.findByRole('heading', { name: 'Мои профили' });
    expect(screen.queryByText('API · на связи')).not.toBeInTheDocument();

    const snow = screen.getByRole('button', { name: 'Снежинки' });
    expect(snow).toHaveAttribute('aria-pressed', 'true');
    expect(snow.nextElementSibling).toHaveClass('lk-notif');

    const bell = await screen.findByRole('button', { name: /Уведомления: \d+/ });
    await user.click(bell);
    const notifDialog = await screen.findByRole('dialog', { name: 'Уведомления' });
    expect(notifDialog).toHaveTextContent('Есть недоступные ключи');
    expect(notifDialog).not.toHaveTextContent('444444');

    const refresh = screen.getByRole('button', { name: 'Обновить профили' });
    expect(refresh).toHaveClass('lk-refresh');
  });

  it('shows API error indicator before refresh only when an API error exists', async () => {
    const h = setupHarness();
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    h.engine.failNext('availability', { status: 503, code: 'INTERNAL_ERROR', message: 'Service unavailable' });
    h.renderApp('/app');

    await screen.findByRole('heading', { name: 'Мои профили' });
    const chip = await screen.findByText('API недоступен');
    const refresh = screen.getByRole('button', { name: 'Обновить профили' });
    expect(chip.closest('.lk-api--error')).toBeInTheDocument();
    const chipNode = chip.closest('.lk-api--error')!;
    expect(chipNode.compareDocumentPosition(refresh) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });
});
