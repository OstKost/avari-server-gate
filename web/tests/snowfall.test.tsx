import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';
import { act, fireEvent, render, screen } from '@testing-library/react';
import {
  SNOWFALL_STORAGE_KEY,
  Snowfall,
  SnowfallToggle,
  isSnowfallActive,
} from '../src/components/Snowfall';

const SEASON_DATE = new Date(2026, 11, 26, 12, 0);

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
    const { container } = render(<Snowfall now={SEASON_DATE} />);
    const layer = container.querySelector('[data-snowfall]');
    expect(layer).not.toBeNull();
    expect(layer).toHaveAttribute('aria-hidden', 'true');
    expect(container.querySelectorAll('.snowfall__flake').length).toBeGreaterThan(0);
  });

  it('renders nothing after January 30', () => {
    const { container } = render(<Snowfall now={new Date(2027, 0, 31, 0, 0)} />);
    expect(container.querySelector('[data-snowfall]')).toBeNull();
  });

  it('disables and re-enables snow with the header toggle and remembers the choice', () => {
    const { container } = render(
      <>
        <SnowfallToggle />
        <Snowfall now={SEASON_DATE} />
      </>,
    );
    const toggle = screen.getByRole('button', { name: 'Снежинки' });
    expect(toggle).toHaveAttribute('aria-pressed', 'true');
    expect(container.querySelector('[data-snowfall]')).not.toBeNull();

    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute('aria-pressed', 'false');
    expect(container.querySelector('[data-snowfall]')).toBeNull();
    expect(localStorage.getItem(SNOWFALL_STORAGE_KEY)).toBe('0');

    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute('aria-pressed', 'true');
    expect(container.querySelector('[data-snowfall]')).not.toBeNull();
    expect(localStorage.getItem(SNOWFALL_STORAGE_KEY)).toBeNull();
  });

  it('removes the animated layer when the tab becomes hidden and restores it on return', () => {
    const hadOwn = Object.prototype.hasOwnProperty.call(document, 'visibilityState');
    const original = Object.getOwnPropertyDescriptor(document, 'visibilityState');
    let state: DocumentVisibilityState = 'hidden';
    Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => state });
    try {
      const { container } = render(<Snowfall now={SEASON_DATE} />);
      expect(container.querySelector('[data-snowfall]')).toBeNull();

      state = 'visible';
      act(() => {
        document.dispatchEvent(new Event('visibilitychange'));
      });
      expect(container.querySelector('[data-snowfall]')).not.toBeNull();

      state = 'hidden';
      act(() => {
        document.dispatchEvent(new Event('visibilitychange'));
      });
      expect(container.querySelector('[data-snowfall]')).toBeNull();
    } finally {
      if (hadOwn && original) Object.defineProperty(document, 'visibilityState', original);
      else Reflect.deleteProperty(document, 'visibilityState');
    }
  });

  it('removes the animated layer when the window loses focus', () => {
    const { container } = render(<Snowfall now={SEASON_DATE} />);
    expect(container.querySelector('[data-snowfall]')).not.toBeNull();

    act(() => {
      window.dispatchEvent(new Event('blur'));
    });
    expect(container.querySelector('[data-snowfall]')).toBeNull();

    act(() => {
      window.dispatchEvent(new Event('focus'));
    });
    expect(container.querySelector('[data-snowfall]')).not.toBeNull();
  });

  it('keeps the animated snow layer free of per-frame SVG filters', () => {
    const css = readFileSync(resolve(process.cwd(), 'src/components/Snowfall.css'), 'utf8');
    expect(css).not.toMatch(/^\s*filter\s*:/m);
  });
});
