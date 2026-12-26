import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';
import { render } from '@testing-library/react';
import { Snowfall, isSnowfallActive } from '../src/components/Snowfall';

describe('Snowfall', () => {
  it('is active from December 1 through January 30 inclusive', () => {
    expect(isSnowfallActive(new Date(2026, 10, 30, 23, 59))).toBe(false);
    expect(isSnowfallActive(new Date(2026, 11, 1, 0, 0))).toBe(true);
    expect(isSnowfallActive(new Date(2026, 11, 26, 12, 0))).toBe(true);
    expect(isSnowfallActive(new Date(2027, 0, 30, 23, 59))).toBe(true);
    expect(isSnowfallActive(new Date(2027, 0, 31, 0, 0))).toBe(false);
    expect(isSnowfallActive(new Date(2027, 1, 1, 12, 0))).toBe(false);
  });

  it('renders a decorative non-interactive snow layer during the season', () => {
    const { container } = render(<Snowfall now={new Date(2026, 11, 26, 12, 0)} />);
    const layer = container.querySelector('[data-snowfall]');
    expect(layer).not.toBeNull();
    expect(layer).toHaveAttribute('aria-hidden', 'true');
    expect(container.querySelectorAll('.snowfall__flake').length).toBeGreaterThan(0);
  });

  it('renders nothing after January 30', () => {
    const { container } = render(<Snowfall now={new Date(2027, 0, 31, 0, 0)} />);
    expect(container.querySelector('[data-snowfall]')).toBeNull();
  });

  it('keeps the animated snow layer free of per-frame SVG filters', () => {
    const css = readFileSync(resolve(process.cwd(), 'src/components/Snowfall.css'), 'utf8');
    expect(css).not.toMatch(/^\s*filter\s*:/m);
  });
});
