import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
import { MCP_AGENT_PROMPT } from '../src/lib/mcpAgentPrompt';
import { setupHarness } from './helpers';

describe('online MCP guide', () => {
  it('serves the agent prompt as a public text file and keeps it in sync', () => {
    const raw = readFileSync(resolve(process.cwd(), 'public/mcp-agent-prompt.txt'), 'utf8');
    expect(raw.trim()).toBe(MCP_AGENT_PROMPT.trim());
    expect(raw).toContain('https://keys.avari.dev/mcp');
    expect(raw).toContain('https://keys.avari.dev/app/agents');
    expect(raw).toContain('prepare_create_profile');
    expect(raw).not.toMatch(/avm_[A-Za-z0-9_-]{20,}/);
  });

  it('renders the public guide page without login', async () => {
    const h = setupHarness();
    h.renderApp('/mcp-guide');
    await screen.findByRole('heading', { name: 'Подключение AI-агента к Avari' });
    const mcpUrl = `${window.location.origin}/mcp`;
    expect(screen.getByText(mcpUrl)).toBeInTheDocument();
    expect(screen.getByText(/URL сервера:/).closest('p')).toHaveTextContent(mcpUrl);
    const prompt = screen.getByTestId('mcp-agent-prompt-text');
    expect(prompt.textContent).toContain('prepare_create_profile');
    expect(prompt.textContent).toContain('/app/agents');
    expect(prompt.textContent).toContain(mcpUrl);
    expect(screen.getByRole('link', { name: 'Открыть текст промпта' })).toHaveAttribute('href', '/mcp-agent-prompt.txt');
    expect(screen.getAllByRole('button', { name: 'Скопировать промпт для агента' }).length).toBeGreaterThan(0);
    // В блоке инструментов перечислены все MCP-инструменты.
    const tools = screen.getByRole('heading', { name: '4. Что доступно агенту' }).closest('section') as HTMLElement;
    for (const name of ['get_me', 'list_profiles', 'get_availability', 'get_operation', 'prepare_create_profile', 'get_action']) {
      expect(within(tools).getAllByText(new RegExp(name)).length).toBeGreaterThan(0);
    }
  });
});
