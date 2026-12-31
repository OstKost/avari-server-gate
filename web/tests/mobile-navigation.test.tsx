import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { EXAMPLE_PASSWORDS, setupHarness } from './helpers';

afterEach(() => vi.unstubAllGlobals());

describe('mobile navigation', () => {
  it('restores cabinet sections on back and forward without adding duplicate entries', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    h.renderApp('/app');
    const nav = await screen.findByRole('navigation', { name: 'Основная навигация' });

    await user.click(within(nav).getByRole('button', { name: 'Маршруты' }));
    await screen.findByRole('heading', { name: 'Маршруты' });
    await user.click(within(nav).getByRole('button', { name: 'Маршруты' }));
    await user.click(within(nav).getByRole('button', { name: 'Оплата' }));
    await screen.findByRole('heading', { name: 'Баланс и оплата' });

    window.history.back();
    await screen.findByRole('heading', { name: 'Маршруты' });
    expect(location.hash).toBe('#architecture');
    window.history.back();
    await screen.findByRole('heading', { name: 'Мои профили' });
    expect(location.hash).toBe('');
    window.history.forward();
    await screen.findByRole('heading', { name: 'Маршруты' });
  });

  it('opens the selected server in a panel and returns focus when it closes', async () => {
    vi.stubGlobal('matchMedia', (media: string) => ({
      media, matches: media.startsWith('(max-width:'), addEventListener() {}, removeEventListener() {},
    }));
    const user = userEvent.setup();
    const h = setupHarness();
    await h.seedLogin('admin', EXAMPLE_PASSWORDS.admin);
    h.renderApp('/admin/monitoring');
    const node = await screen.findByRole('button', { name: /^Bree/ });
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();

    await user.click(node);
    const inspector = await screen.findByRole('dialog', { name: 'Bree' });
    expect(within(inspector).getByRole('button', { name: 'Закрыть' })).toHaveFocus();
    expect(screen.queryByRole('button', { name: /^Bree/ })).not.toBeInTheDocument();
    await user.keyboard('{Escape}');
    await waitFor(() => expect(inspector).not.toBeInTheDocument());
    expect(node).toHaveFocus();
  });
});
