import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';
import { render } from '@testing-library/react';
import { Sheet } from '../src/ds/ui';

describe('Sheet background lock', () => {
  it('locks page scroll while open and restores it on close', () => {
    const { rerender } = render(
      <Sheet open onClose={() => undefined} title="Проверка">
        <p>Содержимое</p>
      </Sheet>,
    );
    expect(document.documentElement.classList.contains('av-sheet-open')).toBe(true);
    expect(document.documentElement.style.overflow).toBe('hidden');
    expect(document.body.style.overflow).toBe('hidden');

    rerender(
      <Sheet open={false} onClose={() => undefined} title="Проверка">
        <p>Содержимое</p>
      </Sheet>,
    );
    expect(document.documentElement.classList.contains('av-sheet-open')).toBe(false);
    expect(document.documentElement.style.overflow).toBe('');
    expect(document.body.style.overflow).toBe('');
  });

  it('keeps the sheet body scrollable and drops full-screen scrim blur', () => {
    const css = readFileSync(resolve(process.cwd(), 'src/ds/css/components.css'), 'utf8');
    expect(css).toMatch(/\.sheet__body\s*\{[^}]*grid-auto-rows:\s*max-content/);
    expect(css).not.toMatch(/\.sheet-scrim\s*\{[^}]*backdrop-filter/);
  });
});
