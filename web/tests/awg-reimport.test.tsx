import { render, screen } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { AwgReimportNotice } from '../src/components/portal/AwgReimportNotice';

const cutoff = '2026-12-27T18:00:00Z';
const old = { protocol: 'awg', status: 'active', created_at: '2026-12-27T20:59:59+03:00' } as const;

afterEach(() => vi.unstubAllEnvs());

it('shows one IPv6 reimport instruction for earlier active AWG profiles', () => {
  vi.stubEnv('VITE_AWG_IPV6_ROLLOUT_AT', cutoff);
  render(<AwgReimportNotice profiles={[old, old]} />);
  expect(screen.getByText(/защиты от утечек IPv6/)).toBeInTheDocument();
});

it('ignores revoked, non-AWG and new profiles', () => {
  vi.stubEnv('VITE_AWG_IPV6_ROLLOUT_AT', cutoff);
  const { container } = render(<AwgReimportNotice profiles={[
    { ...old, status: 'revoked' },
    { ...old, protocol: 'hy2' },
    { ...old, created_at: cutoff },
  ]} />);
  expect(container).toBeEmptyDOMElement();
});

it('hides the notice before the rollout', () => {
  vi.stubEnv('VITE_AWG_IPV6_ROLLOUT_AT', '');
  expect(render(<AwgReimportNotice profiles={[old]} />).container).toBeEmptyDOMElement();
});
