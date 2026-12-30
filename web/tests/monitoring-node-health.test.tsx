import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import type { NodeHealthSummary } from '../src/api/types';
import { MonitoringNodeHealth } from '../src/components/admin/monitoring/MonitoringNodeHealth';

const summary: NodeHealthSummary = {
  node_id: 'node-dale',
  display_name: 'Dale',
  enabled: true,
  admin_only: false,
  gate_version: '3.7.0',
  legacy_health: 'healthy',
  roles: ['direct'],
  health: {
    status: 'attention', reason: 'SENSOR_DATA_INCOMPLETE', warnings: ['SENSOR_DATA_INCOMPLETE'],
    freshness: 'fresh', checked_at: '2026-12-30T12:00:00Z', confidence: 'low',
  },
  protocols: [{ protocol: 'mieru', modes: ['direct'], health: { status: 'healthy', reason: 'CHECKS_PASSED', warnings: [], confidence: 'high', freshness: 'fresh', checked_at: null }, latency_ms: 41 }],
};

it('loads detail lazily, reports warnings accessibly, and keeps disclosure open during updates', async () => {
  const api = {
    adminGetNodeHealth: vi.fn().mockResolvedValue({
      node: summary,
      recheck: null,
      checks: [{
        checked_at: summary.health.checked_at, vantage: 'm1nas', vantage_kind: 'ru', protocol: 'mieru',
        layer: 'tcp', transport: 'tcp', path: 'ssh_jump', port: 28443, outcome: 'ok', target: '192.0.2.1:28443',
        latency_ms: 41,
      }],
    }),
    adminRecheckNodeHealth: vi.fn(),
  };
  const refresh = vi.fn();
  const { rerender } = render(<MonitoringNodeHealth api={api} summary={summary} refresh={refresh} />);
  expect(api.adminGetNodeHealth).not.toHaveBeenCalled();
  expect(screen.getByText('MIERU · 41 мс')).toBeVisible();
  expect(screen.getByRole('img', { name: 'Часть сенсоров не ответила' })).toBeVisible();
  const disclosure = screen.getByText('Матрица проверок').closest('details')!;
  disclosure.open = true;
  fireEvent(disclosure, new Event('toggle'));
  expect(await screen.findByText('m1nas · SSH jump')).toBeVisible();
  expect(api.adminGetNodeHealth).toHaveBeenCalledWith(summary.node_id, 1);
  rerender(<MonitoringNodeHealth api={api} summary={{
    ...summary, health: { ...summary.health, checked_at: '2026-12-30T12:00:30Z' },
  }} refresh={refresh} />);
  expect(disclosure.open).toBe(true);
  await waitFor(() => expect(api.adminGetNodeHealth).toHaveBeenCalledTimes(2));
});

it('disables recheck for a disabled node and follows job status for an enabled node', async () => {
  const job = { id: 'check-1', node_id: summary.node_id, requested_at: summary.health.checked_at, status: 'succeeded' };
  const api = {
    adminGetNodeHealth: vi.fn().mockResolvedValue({ node: summary, recheck: job, checks: [] }),
    adminRecheckNodeHealth: vi.fn().mockResolvedValue({ ...job, status: 'queued' }),
  };
  const refresh = vi.fn();
  const { rerender } = render(<MonitoringNodeHealth api={api} summary={{ ...summary, enabled: false }} refresh={refresh} />);
  const button = screen.getByRole('button', { name: 'Проверить' });
  expect(button).toBeDisabled();
  rerender(<MonitoringNodeHealth api={api} summary={summary} refresh={refresh} />);
  fireEvent.click(button);
  await waitFor(() => expect(refresh).toHaveBeenCalledTimes(1));
  expect(api.adminRecheckNodeHealth).toHaveBeenCalledWith(summary.node_id);
});
