import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { EXAMPLE_PASSWORDS, setupHarness } from './helpers';

describe('web AI agents (MCP) page', () => {
  it('creates and revokes an MCP token, showing it only once', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    h.renderApp('/app/agents');
    await screen.findByRole('heading', { name: 'Подключение AI-агентов' });
    await screen.findByText('Мои токены');
    const activeNav = screen.getAllByRole('button', { name: 'AI-агенты' }).filter((el) => el.getAttribute('aria-current') === 'page');
    expect(activeNav.length).toBeGreaterThan(0);
    const guideBlock = screen.getByTestId('mcp-setup-guide');
    expect(within(guideBlock).getByRole('button', { name: 'Скопировать промпт для агента' })).toBeInTheDocument();
    expect(within(guideBlock).getByRole('link', { name: 'Открыть инструкцию' })).toHaveAttribute('href', '/mcp-guide');
    expect(within(guideBlock).getByTestId('mcp-agent-prompt-preview').textContent).toContain('prepare_create_profile');

    await user.type(screen.getByLabelText('Название токена'), 'Claude Code');
    await user.click(screen.getByRole('button', { name: 'Создать токен' }));

    const created = await screen.findByTestId('mcp-token-created');
    const token = created.textContent!.trim();
    expect(token).toMatch(/^avm_mock_/);
    expect(await screen.findByText('Claude Code', { selector: 'strong' })).toBeInTheDocument();
    expect(screen.getByText(/URL сервера:/)).toHaveTextContent(`${window.location.origin}/mcp`);

    const createCall = h.mockFetch.calls.find((c) => c.path === '/v1/me/mcp/tokens' && c.method === 'POST')!;
    expect(JSON.parse(createCall.body!)).toEqual({ name: 'Claude Code' });

    h.mockFetch.calls.length = 0;
    const tokenRow = screen.getByText('Claude Code', { selector: 'strong' }).closest('li') as HTMLElement;
    await user.click(within(tokenRow).getByRole('button', { name: 'Отозвать' }));
    const revokeDialog = await screen.findByRole('dialog', { name: 'Отозвать MCP-токен «Claude Code»?' });
    await user.click(within(revokeDialog).getByRole('button', { name: 'Отозвать токен' }));
    await waitFor(() => expect(screen.queryByTestId('mcp-token-created')).not.toBeInTheDocument());
    await waitFor(() =>
      expect(within(screen.getByText('Claude Code', { selector: 'strong' }).closest('li') as HTMLElement).getByText('отозван')).toBeInTheDocument(),
    );
    expect(screen.queryByText(token)).not.toBeInTheDocument();
    const revokeCall = h.mockFetch.calls.find((c) => c.path.startsWith('/v1/me/mcp/tokens/'));
    expect(revokeCall?.method).toBe('DELETE');
  });

  it('lists pending agent actions and approves or rejects them', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    const approveId = h.engine.seedMcpAction('demo', { protocol: 'awg', route: 'direct', label: 'Ключ от агента' });
    const rejectId = h.engine.seedMcpAction('demo', { protocol: 'hy2', route: 'direct', label: 'Лишний ключ' });
    const before = h.engine.state.profiles.length;

    h.renderApp('/app/agents');
    await screen.findByRole('heading', { name: 'Подключение AI-агентов' });
    const approveRow = await screen.findByTestId(`mcp-action-${approveId}`);
    const rejectRow = await screen.findByTestId(`mcp-action-${rejectId}`);
    expect(within(approveRow).getByText(/Создать профиль «Ключ от агента»/)).toBeInTheDocument();
    expect(screen.getAllByText('2 ждут решения').length).toBeGreaterThan(0);

    await user.click(within(approveRow).getByRole('button', { name: 'Подтвердить' }));
    await waitFor(() => {
      const actionEl = screen.getByTestId(`mcp-action-${approveId}`);
      expect(within(actionEl).getByText('Подтверждена — профиль создаётся')).toBeInTheDocument();
    });
    const approveCall = h.mockFetch.calls.find(
      (c) => c.path === `/v1/me/mcp/actions/${approveId}/approve` && c.method === 'POST',
    );
    expect(approveCall).toBeTruthy();
    await waitFor(() => {
      const created = h.engine.state.profiles.slice(before);
      expect(created.some((p) => p.label === 'Ключ от агента' && p.protocol === 'awg')).toBe(true);
    });

    await user.click(within(rejectRow).getByRole('button', { name: 'Отклонить' }));
    await waitFor(() => {
      const actionEl = screen.getByTestId(`mcp-action-${rejectId}`);
      expect(within(actionEl).getByText('Отклонена')).toBeInTheDocument();
    });
    expect(h.engine.state.profiles.slice(before).some((p) => p.label === 'Лишний ключ')).toBe(false);
    expect(screen.getAllByText('0 ждут решения').length).toBeGreaterThan(0);
  });
});

describe('AI agents navigation from the main cabinet', () => {
  it('opens the separate /app/agents page instead of rendering billing', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    h.renderApp('/app');
    await screen.findByRole('heading', { name: 'Привет, demo' });
    await screen.findByText('Ноутбук');

    const navButtons = screen.getAllByRole('button', { name: 'AI-агенты' });
    await user.click(navButtons[0]!);

    await screen.findByRole('heading', { name: 'Подключение AI-агентов' });
    expect(window.location.pathname).toBe('/app/agents');
    expect(screen.queryByRole('heading', { name: /Оплата/ })).not.toBeInTheDocument();
    const active = screen.getAllByRole('button', { name: 'AI-агенты' }).filter((el) => el.getAttribute('aria-current') === 'page');
    expect(active.length).toBeGreaterThan(0);

    // Возврат в «Мои ключи» из меню снова открывает кабинет ключей.
    await user.click(screen.getAllByRole('button', { name: /Мои ключи/ })[0]!);
    await screen.findByRole('heading', { name: 'Привет, demo' });
    expect(window.location.pathname).toBe('/app');
  });
});
