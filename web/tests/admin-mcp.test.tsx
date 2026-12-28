import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { EXAMPLE_PASSWORDS, setupHarness } from './helpers';

describe('admin MCP page: keys control and usage statistics', () => {
  it('shows all user MCP tokens with stats, filters them and revokes a token with confirmation', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    const tokenId = h.engine.seedMcpToken('demo', 'Claude Code', 7);
    const actionId = h.engine.seedMcpAction('demo', { protocol: 'awg', route: 'direct', label: 'Ключ от агента' });
    await h.seedLogin('admin', EXAMPLE_PASSWORDS.admin);
    h.renderApp('/admin/mcp');

    await screen.findByRole('heading', { name: 'MCP-агенты' });
    const metrics = await screen.findByTestId('admin-mcp-metrics');
    expect(metrics).toHaveTextContent('Активных токенов · всего 1');
    expect(metrics).toHaveTextContent('Запросов агентов · за 24ч 7');
    expect(metrics).toHaveTextContent('Ждут подтверждения · ошибок 0');

    const row = await screen.findByTestId(`admin-mcp-token-${tokenId}`);
    expect(row).toHaveTextContent('Claude Code');
    expect(row).toHaveTextContent('demo');
    expect(row).toHaveTextContent('активен');
    expect(row).toHaveTextContent('7');

    // Фильтр по статусу скрывает отозванные (пока все активные).
    await user.click(screen.getByRole('combobox', { name: 'Фильтр по статусу токена' }));
    await user.click(screen.getByRole('option', { name: 'отозванные' }));
    expect(screen.queryByTestId(`admin-mcp-token-${tokenId}`)).not.toBeInTheDocument();
    expect(screen.getByText('По фильтру токенов нет.')).toBeInTheDocument();
    await user.click(screen.getByRole('combobox', { name: 'Фильтр по статусу токена' }));
    await user.click(screen.getByRole('option', { name: 'Все' }));

    // Поиск по логину.
    await user.type(screen.getByLabelText('Поиск по MCP-токенам'), 'demo');
    expect(await screen.findByTestId(`admin-mcp-token-${tokenId}`)).toBeInTheDocument();
    await user.clear(screen.getByLabelText('Поиск по MCP-токенам'));

    h.mockFetch.calls.length = 0;
    const activeRow = screen.getByTestId(`admin-mcp-token-${tokenId}`);
    await user.click(within(activeRow).getByRole('button', { name: 'Отозвать' }));
    const dialog = await screen.findByRole('dialog', { name: /Отозвать MCP-токен «Claude Code»/ });
    await user.type(within(dialog).getByLabelText('Причина отзыва (необязательно)'), 'утечка токена');
    await user.click(within(dialog).getByRole('button', { name: 'Отозвать токен' }));

    const call = (await waitFor(() => {
      const found = h.mockFetch.calls.find(
        (c) => c.path === `/v1/admin/mcp/tokens/${tokenId}/revoke` && c.method === 'POST',
      );
      expect(found).toBeTruthy();
      return found!;
    })) as { headers: Record<string, string>; body?: string };
    expect(JSON.parse(call.body!)).toEqual({ confirm: true, reason: 'утечка токена' });
    expect(call.headers['idempotency-key']).toBeTruthy();

    await waitFor(() => {
      const r = screen.getByTestId(`admin-mcp-token-${tokenId}`);
      expect(within(r).getByText('отозван')).toBeInTheDocument();
    });
    expect(screen.getByTestId('admin-mcp-metrics')).toHaveTextContent('Активных токенов · всего 1');
    expect(await screen.findByText(/MCP-токен «Claude Code» пользователя demo отозван/)).toBeInTheDocument();
    // Pending-заявка токена истекла.
    const actions = (h.engine as unknown as { mcpActions: Map<string, { status: string }> }).mcpActions;
    expect(actions.get(actionId)?.status).toBe('expired');
    // Пункт меню админки активен.
    expect(screen.getAllByRole('link', { name: 'MCP-агенты' }).some((el) => el.getAttribute('aria-current') === 'page')).toBe(true);
  });
});
