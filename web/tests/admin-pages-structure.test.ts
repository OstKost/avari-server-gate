import { existsSync, readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { EXAMPLE_PASSWORDS, setupHarness } from './helpers';

const webRoot = process.cwd();

function lineCount(source: string): number {
  return source.split('\n').length;
}

function overBudget(source: string, limit: number): boolean {
  return lineCount(source) > limit;
}

describe('admin section decomposition', () => {
  it('keeps AdminInfraPage and AdminMonitoringPage as thin section compositions', () => {
    const infra = readFileSync(resolve(webRoot, 'src/pages/admin/AdminInfraPage.tsx'), 'utf8');
    const monitoring = readFileSync(resolve(webRoot, 'src/pages/admin/AdminMonitoringPage.tsx'), 'utf8');
    expect(lineCount(infra)).toBeLessThanOrEqual(450);
    expect(lineCount(monitoring)).toBeLessThanOrEqual(350);
    for (const section of [
      'src/components/admin/infra/NodeCards.tsx',
      'src/components/admin/infra/CascadeViews.tsx',
      'src/components/admin/infra/DiagnosticsSensorsCard.tsx',
      'src/components/admin/infra/NodeSheets.tsx',
      'src/components/admin/monitoring/MonitoringMetrics.tsx',
      'src/components/admin/monitoring/MonitoringZones.tsx',
      'src/components/admin/monitoring/MonitoringOperations.tsx',
      'src/components/admin/monitoring/MonitoringInspector.tsx',
      'src/components/admin/monitoring/MonitoringDiagnosticSheet.tsx',
    ]) {
      expect(existsSync(resolve(webRoot, section)), section).toBe(true);
    }
    expect(infra).toContain("components/admin/infra/NodeCards");
    expect(infra).toContain("components/admin/infra/NodeSheets");
    expect(monitoring).toContain("components/admin/monitoring/MonitoringZones");
    expect(monitoring).toContain("components/admin/monitoring/MonitoringDiagnosticSheet");
    expect(monitoring).not.toContain("components/ui");
    expect(monitoring).toMatch(/import\s*\{[^}]*ErrorBanner[^}]*\}\s*from\s*'\.\.\/\.\.\/ds\/ui'/);
  });

  it('renders monitoring load errors with the DS ErrorBanner markup', async () => {
    const h = setupHarness();
    await h.seedLogin('admin', EXAMPLE_PASSWORDS.admin);
    const originalFetch = h.mockFetch.fetch;
    h.mockFetch.fetch = ((input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes('/v1/admin/cascades')) {
        return Promise.resolve(
          new Response(JSON.stringify({ error: { code: 'INTERNAL_ERROR', message: 'boom' } }), {
            status: 500,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      return originalFetch(input, init);
    }) as typeof fetch;
    h.renderApp('/admin/monitoring');
    const title = await screen.findByText('Часть данных не загрузилась:');
    const banner = title.closest('[role="alert"]') as HTMLElement;
    expect(banner).not.toBeNull();
    expect(banner.querySelector('svg[data-anim-icon="alert"]')).not.toBeNull();
    expect(banner.querySelector('.ui-alert-mark')).toBeNull();
  });

  it('flags oversized pages in negative fixture', () => {
    expect(overBudget(Array.from({ length: 451 }, () => '').join('\n'), 450)).toBe(true);
    expect(overBudget('one\ntwo', 450)).toBe(false);
  });
});
