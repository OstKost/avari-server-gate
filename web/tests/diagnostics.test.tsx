import { describe, expect, it } from 'vitest';
import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { EXAMPLE_PASSWORDS, IDS, setupHarness } from './helpers';

describe('server availability diagnostics', () => {
  it('shows only minimal final availability on server hover in the Architecture scheme', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    h.renderApp('/app');
    await screen.findByRole('heading', { name: 'Мои профили' });
    await user.click(screen.getAllByRole('button', { name: 'Архитектура' })[0]!);
    await screen.findByRole('heading', { name: 'Архитектура' });

    const bree = document.querySelector(`[data-ak-node="direct-${IDS.bree}"]`) as HTMLElement;
    expect(bree).not.toBeNull();
    fireEvent.mouseEnter(bree);
    const breeTip = await screen.findByTestId(`server-tip-direct-${IDS.bree}`);
    expect(breeTip).toHaveTextContent('Bree');
    expect(breeTip).toHaveTextContent('Доступен');
    expect(breeTip).toHaveTextContent('проверено');
    fireEvent.mouseLeave(bree);

    const isengard = document.querySelector(`[data-ak-node="exit-${IDS.isengard}"]`) as HTMLElement;
    expect(isengard).not.toBeNull();
    fireEvent.mouseEnter(isengard);
    const isengardTip = await screen.findByTestId(`server-tip-exit-${IDS.isengard}`);
    expect(isengardTip).toHaveTextContent('Isengard');
    expect(isengardTip).toHaveTextContent('Недоступен');
    // Пользователь видит только итог, без типа блокировки (ТСПУ/DPI/IP).
    expect(isengardTip.textContent).not.toMatch(/ТСПУ|DPI|блокировк|tspu/i);
  });

  it('shows detailed admin diagnostics, probe table, history and supports manual recheck', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    await h.seedLogin('admin', EXAMPLE_PASSWORDS.admin);
    h.renderApp('/admin/monitoring');
    await screen.findByRole('heading', { name: 'Мониторинг кластера' });

    const issue = (await screen.findByText('Узел Isengard недоступен')).closest('article') as HTMLElement;
    expect(within(issue).getByText('ТСПУ (РФ)')).toBeInTheDocument();

    await user.click(within(issue).getByRole('button', { name: 'Детальная проверка' }));
    const sheet = await screen.findByRole('dialog', { name: 'Isengard · детальная проверка' });
    expect(within(sheet).getAllByText('ТСПУ (РФ)').length).toBeGreaterThan(0);
    expect(within(sheet).getAllByText(/TCP недоступен из РФ/).length).toBeGreaterThan(0);
    const checks = within(sheet).getByTestId('diagnostic-checks');
    expect(within(checks).getByText('ru-mts')).toBeInTheDocument();
    expect(within(checks).getByText('global-fra')).toBeInTheDocument();
    expect(within(checks).getAllByText('Таймаут').length).toBeGreaterThan(0);
    expect(within(checks).getAllByText('OK').length).toBeGreaterThan(0);
    const history = within(sheet).getByTestId('diagnostic-history');
    expect(within(history).getAllByRole('row').length).toBeGreaterThan(1);

    await user.click(within(sheet).getByRole('button', { name: 'Повторить проверку' }));
    await waitFor(() => {
      expect(h.mockFetch.calls.some((c) => c.method === 'POST' && c.path === `/v1/admin/nodes/${IDS.isengard}/diagnostics/recheck`)).toBe(true);
    });
    await waitFor(() => {
      expect(within(sheet).getByTestId('diagnostic-history').querySelectorAll('tbody tr').length).toBeGreaterThanOrEqual(2);
    });
  });
});
