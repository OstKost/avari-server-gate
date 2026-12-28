import { expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import { AvailabilityChart } from '../src/components/AvailabilityChart';

const api = {
  getAvailabilityHistory: vi.fn(async () => ({
    slot: 1800000000,
    items: [{ slot: 1800000000, healthy: 3, degraded: 1, unhealthy: 0, unknown: 0 }],
  })),
};
vi.mock('../src/auth/AuthContext', () => ({ useAuth: () => ({ api }) }));

it('switches periods, selects the latest sample and preserves gaps', async () => {
  render(<AvailabilityChart />);
  for (const [label, days] of [['24 часа', 1], ['7 дней', 7], ['30 дней', 30], ['24 часа', 1]] as const) {
    const button = screen.getByRole('button', { name: label });
    fireEvent.click(button);
    const slider = await screen.findByRole('slider');
    expect(button.getAttribute('aria-pressed')).toBe('true');
    expect(api.getAvailabilityHistory).toHaveBeenLastCalledWith(days, expect.anything());
    expect(slider.getAttribute('max')).toBe(String(days * 96 - 1));
    expect(slider.getAttribute('aria-valuetext')).toContain('Доступны 3');
    fireEvent.change(slider, { target: { value: '0' } });
    expect(screen.getByText('Нет замера')).toBeTruthy();
  }
});
