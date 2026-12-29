import { describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

vi.mock('../src/generated/protocols', async (importOriginal) => {
  const actual = (await importOriginal()) as Record<string, unknown>;
  const protocols = [...(actual.PROTOCOLS as string[]), 'testproto'];
  return {
    ...actual,
    PROTOCOLS: protocols,
    PROTOCOL_LABELS: { ...(actual.PROTOCOL_LABELS as Record<string, string>), testproto: 'Test Protocol' },
    PROTOCOL_SHORT_LABELS: { ...(actual.PROTOCOL_SHORT_LABELS as Record<string, string>), testproto: 'Test' },
    PROTOCOL_CODES: { ...(actual.PROTOCOL_CODES as Record<string, string>), testproto: 'tp' },
    PROTOCOL_DEFAULT_MAX_CREDENTIALS: {
      ...(actual.PROTOCOL_DEFAULT_MAX_CREDENTIALS as Record<string, number>),
      testproto: 25,
    },
    PROTOCOL_ROUTES: { ...(actual.PROTOCOL_ROUTES as Record<string, string[]>), testproto: ['direct'] },
    PROTOCOL_CAPABILITIES: { ...(actual.PROTOCOL_CAPABILITIES as Record<string, string[]>), testproto: ['credential_api'] },
    PROTOCOL_FORMATS: { ...(actual.PROTOCOL_FORMATS as Record<string, string[]>), testproto: ['testproto_uri'] },
    FORMAT_LABELS: { ...(actual.FORMAT_LABELS as Record<string, string>), testproto_uri: 'Test Protocol URI' },
    FORMAT_SHORT_LABELS: { ...(actual.FORMAT_SHORT_LABELS as Record<string, string>), testproto_uri: 'Test .uri' },
    FORMAT_EXTENSIONS: { ...(actual.FORMAT_EXTENSIONS as Record<string, string>), testproto_uri: 'uri' },
    FORMAT_CONTENT_TYPES: {
      ...(actual.FORMAT_CONTENT_TYPES as Record<string, string>),
      testproto_uri: 'text/plain; charset=utf-8',
    },
    FORMAT_LINK_SUPPORTED: { ...(actual.FORMAT_LINK_SUPPORTED as Record<string, boolean>), testproto_uri: true },
    isProtocol: (value: string) => protocols.includes(value),
  };
});

import { CreateKeySheet } from '../src/components/portal/CreateKeySheet';
import { ProfileWorkspace } from '../src/components/ProfileWorkspace';
import { formatForProfile } from '../src/components/tma/TmaSheets';
import type { Api } from '../src/api/endpoints';
import type { AvailabilityResponse, MeResponse, Protocol } from '../src/api/types';

const directAvailability = {
  available: true,
  degraded: false,
  reason: null,
  nodes: [
    {
      node_id: 'n-test',
      display_name: 'Test Node',
      country: 'NL',
      health: 'healthy' as const,
      last_checked: null,
    },
  ],
};

const availability = {
  generated_at: '2026-12-29T00:00:00Z',
  role: 'user',
  protocols: [
    { protocol: 'testproto', direct: directAvailability },
    {
      protocol: 'awg',
      direct: directAvailability,
      cascade: {
        available: true,
        degraded: false,
        reason: null,
        gate_state: 'known',
        entry_nodes: [],
        exit_pool: { healthy_count: 0, degraded: false, warning: null, exits: [] },
        active_exit: null,
        split_enabled: true,
      },
    },
  ],
} as unknown as AvailabilityResponse;

describe('direct-only catalog protocol', () => {
  it('formats synthetic testproto_uri via generated metadata', () => {
    expect(formatForProfile({ protocol: 'testproto' as Protocol, route: 'direct' })).toEqual({
      format: 'testproto_uri',
      ext: 'uri',
      label: 'Test Protocol URI',
      link: true,
    });
  });

  it('does not offer the cascade choice in CreateKeySheet', async () => {
    render(
      <CreateKeySheet
        open
        onClose={() => undefined}
        availability={availability}
        profiles={[]}
        onCreate={vi.fn()}
        busy={false}
        error={null}
      />,
    );
    const dialog = await screen.findByRole('dialog', { name: 'Создать ключ' });
    expect(within(dialog).getByRole('button', { name: 'Прямой' })).toBeInTheDocument();
    expect(within(dialog).queryByRole('button', { name: 'Каскад' })).toBeNull();
  });

  it('does not offer the cascade route or cascade summary in ProfileWorkspace', async () => {
    const user = userEvent.setup();
    const api = {
      listProfiles: vi.fn().mockResolvedValue({ items: [] }),
      getAvailability: vi.fn().mockResolvedValue(availability),
      createProfile: vi.fn(),
      rotateProfile: vi.fn(),
      revokeProfile: vi.fn(),
    } as unknown as Api;
    const userMe = {
      role: 'user',
      quotas: { active_profiles: 0, max_active_profiles: 5, max_per_protocol: 5 },
    } as unknown as MeResponse;
    render(<ProfileWorkspace api={api} user={userMe} mode="web" />);
    await screen.findByRole('heading', { name: 'Мои профили' });
    await user.click(await screen.findByRole('radio', { name: /Test Protocol/ }));
    await waitFor(() => expect(screen.queryByRole('radio', { name: /Cascade/ })).toBeNull());
    expect(screen.getByRole('radio', { name: /Direct/ })).toBeInTheDocument();
    expect(screen.queryByText('Cascade')).toBeNull();
  });
});
