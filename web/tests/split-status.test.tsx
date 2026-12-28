import { describe, expect, it } from 'vitest';
import userEvent from '@testing-library/user-event';
import { screen, within } from '@testing-library/react';
import { EXAMPLE_PASSWORDS, IDS, setupHarness } from './helpers';

const HOUR = 60 * 60 * 1000;

const CASES = [
  {
    state: 'ok',
    sets: 'ok',
    route: 'ok',
    source: 'ipdeny',
    loaded: 1234,
    dataHoursAgo: 3,
    error: '',
  },
  {
    state: 'missing',
    sets: 'missing',
    route: 'unknown',
    source: 'ipdeny',
    loaded: 0,
    dataHoursAgo: 10,
    error: '',
  },
  {
    state: 'stale',
    sets: 'ok',
    route: 'ok',
    source: 'ipdeny',
    loaded: 900,
    dataHoursAgo: 72,
    error: '',
  },
  {
    state: 'degraded',
    sets: 'ok',
    route: 'drift',
    source: 'bundled',
    loaded: 1200,
    dataHoursAgo: -1,
    error: 'nft_apply_failed',
  },
  {
    state: 'unknown',
    sets: 'unknown',
    route: 'unknown',
    source: '',
    loaded: 0,
    dataHoursAgo: -1,
    error: '',
  },
] as const;

describe('admin cascade RU split status', () => {
  for (const item of CASES) {
    it(`renders ${item.state} with separate split setting, sets, source age, prefixes, error and route`, async () => {
      const h = setupHarness();
      const now = Date.now();
      const iso = new Date(now - HOUR).toISOString();
      h.engine.state.split_statuses = {
        [IDS.mirkwood]: {
          state: item.state,
          sets_state: item.sets,
          checked_at: iso,
          last_attempt_at: iso,
          last_applied_at: iso,
          ...(item.dataHoursAgo >= 0 ? { data_at: new Date(now - item.dataHoursAgo * HOUR).toISOString() } : {}),
          ...(item.source ? { source: item.source as 'ipdeny' | 'bundled' } : {}),
          ...(item.loaded ? { loaded_prefixes: item.loaded } : {}),
          ...(item.error ? { last_error: item.error as 'nft_apply_failed' } : {}),
          route_state: item.route,
          ...(item.route !== 'unknown' ? { route_checked_at: iso } : {}),
        },
      };
      await h.seedLogin('admin', EXAMPLE_PASSWORDS.admin);
      h.renderApp('/admin/cascades');

      await userEvent.setup().click(await screen.findByTestId('cascade-awg'));
      const entry = await screen.findByTestId(`awg-split-entry-${IDS.mirkwood}`);
      expect(entry.querySelector('.badge')).toHaveTextContent(item.state);
      expect(entry).toHaveTextContent('настройка split: включён');
      expect(entry).toHaveTextContent(`наборы: ${item.sets}`);
      expect(entry).toHaveTextContent(`маршрут: ${item.route}`);
      if (item.source) expect(entry).toHaveTextContent(`источник: ${item.source}`);
      expect(entry).toHaveTextContent(`префиксов: ${item.loaded}`);
      if (item.error) expect(entry).toHaveTextContent(`последняя ошибка: ${item.error}`);
      if (item.state === 'ok') expect(entry).toHaveTextContent(/возраст списка: 3 ч/);
      if (item.state === 'stale') expect(entry).toHaveTextContent(/возраст списка: 3 дн/);
      if (item.source === 'bundled') expect(entry).toHaveTextContent('возраст списка: неизвестен');

      expect(within(await screen.findByRole('dialog')).getByTestId('awg-split-status')).toBeInTheDocument();
    });
  }

  it('shows unknown split status when Gate is unreachable even if stale status exists', async () => {
    const h = setupHarness();
    h.engine.state.split_statuses = {
      [IDS.mirkwood]: {
        state: 'ok',
        sets_state: 'ok',
        checked_at: new Date().toISOString(),
        source: 'ipdeny',
        loaded_prefixes: 1234,
        route_state: 'ok',
      },
    };
    h.engine.setGateUnreachable(true);
    await h.seedLogin('admin', EXAMPLE_PASSWORDS.admin);
    h.renderApp('/admin/cascades');

    await userEvent.setup().click(await screen.findByTestId('cascade-awg'));
    const entry = await screen.findByTestId(`awg-split-entry-${IDS.mirkwood}`);
    expect(entry).toHaveTextContent('unknown');
    expect(entry).toHaveTextContent('настройка split: включён');
    expect(entry).not.toHaveTextContent('1234');
  });
});
