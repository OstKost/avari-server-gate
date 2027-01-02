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
    await user.click(screen.getAllByRole('button', { name: 'Маршруты' })[0]!);
    await screen.findByRole('heading', { name: 'Маршруты' });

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

  it('shows diagnostics & sensor status and per-vantage contributions on the nodes page', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    const nowIso = new Date().toISOString();
    h.engine.setNodeDiagnostics('narsil', {
      verdict: 'degraded',
      block_type: 'unknown',
      summary: 'TCP-порт недоступен только с одной точки проверки; нужна внешняя точка для классификации',
      confidence: 'low',
      checked_at: nowIso,
      stale: false,
      effective_health: 'healthy',
      checks: [
        { vantage: 'control', vantage_kind: 'control', layer: 'tcp', target: 'narsil.example.invalid:28443', outcome: 'timeout', latency_ms: 1500, checked_at: nowIso },
        { vantage: 'control', vantage_kind: 'control', layer: 'gate', target: 'narsil.example.invalid', outcome: 'ok', latency_ms: 0, checked_at: nowIso },
      ],
    });
    await h.seedLogin('admin', EXAMPLE_PASSWORDS.admin);
    h.renderApp('/admin/nodes?section=diagnostics');

    const sensors = await screen.findByTestId('diagnostics-sensors');
    expect(within(sensors).getByText('Диагностика включена')).toBeInTheDocument();
    expect(within(sensors).getByText('config.yaml → diagnostics')).toBeInTheDocument();
    expect(within(sensors).getByText('интервал 120с')).toBeInTheDocument();
    expect(within(sensors).getByTestId('diagnostics-control-point')).toHaveTextContent('работает');
    const ru = within(sensors).getByTestId('diagnostics-probe-ru-mts');
    expect(ru).toHaveTextContent('ru-mts');
    expect(ru).toHaveTextContent('РФ');
    expect(ru).toHaveTextContent('работает');
    expect(ru).toHaveTextContent('последний ответ');
    const global = within(sensors).getByTestId('diagnostics-probe-global-fra');
    expect(global).toHaveTextContent('global-fra');
    expect(global).toHaveTextContent('работает');

    expect(screen.queryByTestId('node-narsil')).not.toBeInTheDocument();
    await user.click(screen.getByRole('link', { name: 'Узлы' }));
    expect(screen.queryByTestId('diagnostics-sensors')).not.toBeInTheDocument();
    await user.click(await screen.findByTestId('node-narsil'));
    const narsil = await screen.findByRole('dialog', { name: 'Narsil' });
    const vantage = within(narsil).getByTestId('node-vantage-narsil');
    expect(vantage).toHaveTextContent('Контроль: Таймаут');
    expect(vantage).toHaveTextContent('РФ: нет данных');
    expect(vantage).toHaveTextContent('Внешняя: нет данных');
    expect(vantage).toHaveTextContent('Нужна внешняя точка');

    await user.keyboard('{Escape}');
    await user.click(screen.getByTestId('node-isengard'));
    const isengard = await screen.findByRole('dialog', { name: 'Isengard' });
    expect(within(isengard).getByTestId('node-vantage-isengard')).toHaveTextContent('РФ: Таймаут');
    expect(within(isengard).getByTestId('node-vantage-isengard')).toHaveTextContent('Внешняя: Таймаут');
  });

  it('shows a sensor error state with error_class on the nodes page', async () => {
    const h = setupHarness();
    const later = new Date(Date.now() + 60_000).toISOString();
    h.engine.setNodeDiagnostics('mirkwood', {
      verdict: 'available',
      block_type: 'none',
      summary: 'Узел доступен с точек проверки, Gate отвечает',
      confidence: 'high',
      checked_at: later,
      stale: false,
      effective_health: 'healthy',
      checks: [
        { vantage: 'control', vantage_kind: 'control', layer: 'tcp', target: 'mirkwood.example.invalid:28443', outcome: 'ok', latency_ms: 20, checked_at: later },
        { vantage: 'ru-mts', vantage_kind: 'ru', layer: 'tcp', target: 'mirkwood.example.invalid:28443', outcome: 'ok', latency_ms: 25, checked_at: later },
        { vantage: 'global-fra', vantage_kind: 'global', layer: 'sensor', target: 'https://global-probe.example.invalid/probe', outcome: 'error', error_class: 'sensor_timeout', checked_at: later },
      ],
    });
    await h.seedLogin('admin', EXAMPLE_PASSWORDS.admin);
    h.renderApp('/admin/nodes?section=diagnostics');

    const sensors = await screen.findByTestId('diagnostics-sensors');
    const global = within(sensors).getByTestId('diagnostics-probe-global-fra');
    expect(global).toHaveTextContent('ошибка');
    expect(global).toHaveTextContent('sensor_timeout');
    expect(global.querySelector('.beacon--red')).not.toBeNull();
    const ru = within(sensors).getByTestId('diagnostics-probe-ru-mts');
    expect(ru.querySelector('.beacon--green')).not.toBeNull();
  });

  it('shows detailed admin diagnostics, probe table, history and supports manual recheck', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    await h.seedLogin('admin', EXAMPLE_PASSWORDS.admin);
    h.renderApp('/admin/monitoring');
    await screen.findByRole('heading', { name: 'Мониторинг кластера' });

    const issue = (await screen.findByText('Узел Isengard недоступен')).closest('article') as HTMLElement;
    expect(within(issue).getByText('Блокировка по IP')).toBeInTheDocument();

    await user.click(within(issue).getByRole('button', { name: 'Детальная проверка' }));
    const sheet = await screen.findByRole('dialog', { name: 'Isengard · детальная проверка' });
    expect(within(sheet).getAllByText('Блокировка по IP').length).toBeGreaterThan(0);
    expect(within(sheet).getAllByText(/IP\/порт недоступен/).length).toBeGreaterThan(0);
    const checks = within(sheet).getByTestId('diagnostic-checks');
    expect(within(checks).getByText('ru-mts')).toBeInTheDocument();
    expect(within(checks).getByText('global-fra')).toBeInTheDocument();
    expect(within(checks).getAllByText('Таймаут').length).toBeGreaterThan(0);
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

  it('shows partial (yellow) nodes on the Architecture scheme and server cards', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    const nowIso = new Date().toISOString();
    h.engine.setNodeDiagnostics('bree', {
      verdict: 'degraded',
      block_type: 'service',
      summary: 'Gate доступен, но клиентские TCP-порты не отвечают со всех точек — узел частично доступен',
      confidence: 'medium',
      checked_at: nowIso,
      stale: false,
      effective_health: 'degraded',
      checks: [
        { vantage: 'control', vantage_kind: 'control', layer: 'tcp', target: 'bree.example.invalid:28443', outcome: 'refused', error_class: 'connection_refused', latency_ms: 12, checked_at: nowIso },
        { vantage: 'global-fra', vantage_kind: 'global', layer: 'tcp', target: 'bree.example.invalid:28443', outcome: 'refused', latency_ms: 22, checked_at: nowIso },
        { vantage: 'ru-mts', vantage_kind: 'ru', layer: 'tcp', target: 'bree.example.invalid:28443', outcome: 'refused', latency_ms: 18, checked_at: nowIso },
        { vantage: 'control', vantage_kind: 'control', layer: 'gate', target: 'bree.example.invalid', outcome: 'ok', latency_ms: 0, checked_at: nowIso },
      ],
    });
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    h.renderApp('/app');
    await screen.findByRole('heading', { name: 'Мои профили' });
    await user.click(screen.getAllByRole('button', { name: 'Маршруты' })[0]!);
    await screen.findByRole('heading', { name: 'Маршруты' });

    const bree = document.querySelector(`[data-ak-node="direct-${IDS.bree}"]`) as HTMLElement;
    expect(bree).not.toBeNull();
    expect(bree.className).toContain('is-warn');
    fireEvent.mouseEnter(bree);
    const breeTip = await screen.findByTestId(`server-tip-direct-${IDS.bree}`);
    expect(breeTip).toHaveTextContent('Частично доступен');
    // Пользователь видит только итоговый статус, без причины/типа блокировки.
    expect(breeTip.textContent).not.toMatch(/сервис|порт|refused|service/i);

    const card = (await screen.findByRole('heading', { name: 'Bree' })).closest('article') as HTMLElement;
    expect(within(card).getByText('Частично доступен')).toBeInTheDocument();
    expect(card.className).toContain('lk-server--degraded');
    expect(within(card).getByText(/Узел доступен частично/)).toBeInTheDocument();
  });

  it('shows partial nodes as warning (not critical) on admin nodes and monitoring pages', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    const nowIso = new Date().toISOString();
    h.engine.setNodeDiagnostics('angmar', {
      verdict: 'degraded',
      block_type: 'service',
      summary: 'Gate доступен, но клиентские TCP-порты не отвечают со всех точек — узел частично доступен',
      confidence: 'medium',
      checked_at: nowIso,
      stale: false,
      effective_health: 'degraded',
      checks: [
        { vantage: 'control', vantage_kind: 'control', layer: 'tcp', target: 'angmar.example.invalid:28443', outcome: 'refused', error_class: 'connection_refused', latency_ms: 12, checked_at: nowIso },
        { vantage: 'global-fra', vantage_kind: 'global', layer: 'tcp', target: 'angmar.example.invalid:28443', outcome: 'refused', latency_ms: 22, checked_at: nowIso },
        { vantage: 'control', vantage_kind: 'control', layer: 'gate', target: 'angmar.example.invalid', outcome: 'ok', latency_ms: 0, checked_at: nowIso },
      ],
    });
    await h.seedLogin('admin', EXAMPLE_PASSWORDS.admin);
    h.renderApp('/admin/nodes');

    const angmar = await screen.findByTestId('node-angmar');
    expect(within(angmar).getByText('Частично доступен')).toBeInTheDocument();
    expect(angmar.className).toContain('ad-node--warning');
    expect(angmar.className).not.toContain('ad-node--danger');

    await user.click(screen.getByRole('link', { name: /Мониторинг/i }));
    await screen.findByRole('heading', { name: 'Мониторинг кластера' });
    const partialIssue = (await screen.findByText('Узел Angmar доступен частично')).closest('article') as HTMLElement;
    expect(partialIssue).toBeTruthy();
    expect(within(partialIssue).getByText('Частично доступен')).toBeInTheDocument();
    expect(screen.queryByText('Узел Angmar недоступен')).toBeNull();

    await user.click(within(partialIssue).getByRole('button', { name: 'Детальная проверка' }));
    const sheet = await screen.findByRole('dialog', { name: 'Angmar · детальная проверка' });
    expect(within(sheet).getAllByText('Частично доступен').length).toBeGreaterThan(0);
    expect(within(sheet).getAllByText(/Пользователи видят: Частично доступен/).length).toBeGreaterThan(0);
  });

  it('keeps red only for full outage where gate and all probes fail', async () => {
    const h = setupHarness();
    await h.seedLogin('admin', EXAMPLE_PASSWORDS.admin);
    h.renderApp('/admin/monitoring');
    await screen.findByRole('heading', { name: 'Мониторинг кластера' });
    const issue = (await screen.findByText('Узел Isengard недоступен')).closest('article') as HTMLElement;
    expect(within(issue).getByText('Недоступен')).toBeInTheDocument();
    expect(within(issue).getByText('Блокировка по IP')).toBeInTheDocument();
  });
});
