import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';

import { SecretSheet } from '../src/components/portal/SecretSheet';
import type { Profile, SecretResponse } from '../src/api/types';

const baseProfile = {
  profile_id: 'p-qeli',
  user_id: 'u1',
  label: 'Qeli на Dale',
  protocol: 'qeli',
  route: 'direct',
  status: 'active',
  node: {
    node_id: 'n-dale',
    display_name: 'Dale',
    country: 'NL',
    health: 'healthy',
    last_checked: null,
  },
  country: 'NL',
  technical_name: 'dale-qeli-d-ph01',
  created_at: '2026-12-30T00:00:00Z',
  updated_at: '2026-12-30T00:00:00Z',
} as unknown as Profile;

function renderSecret(profile: Profile, secret: SecretResponse) {
  return render(
    <SecretSheet
      profile={profile}
      secret={secret}
      cacheControl="no-store"
      availability={null}
      onClose={() => undefined}
    />,
  );
}

describe('direct protocol secret sheet', () => {
  it('enables copying qeli:// and tt:// links for URI formats', () => {
    const { rerender } = renderSecret(baseProfile, {
      format: 'qeli_uri',
      content_type: 'text/plain; charset=utf-8',
      payload: 'qeli://alice:secret@dale.avari.dev:4553?proto=tcp#Dale',
    });
    expect(screen.getByRole('button', { name: 'Копировать ссылку' })).toBeEnabled();
    expect(screen.queryByText('Ссылка не предусмотрена')).toBeNull();
    expect(screen.getByRole('button', { name: 'Скачать .uri' })).toBeInTheDocument();

    const trustTunnelProfile = { ...baseProfile, profile_id: 'p-tt', protocol: 'trusttunnel', label: 'TrustTunnel на Rivendell' } as Profile;
    rerender(
      <SecretSheet
        profile={trustTunnelProfile}
        secret={{
          format: 'trusttunnel_uri',
          content_type: 'text/plain; charset=utf-8',
          payload: 'tt://?token=example',
        }}
        cacheControl="no-store"
        availability={null}
        onClose={() => undefined}
      />,
    );
    expect(screen.getByRole('button', { name: 'Копировать ссылку' })).toBeEnabled();
    expect(screen.getByRole('button', { name: 'Скачать .uri' })).toBeInTheDocument();
  });

  it('shows a downloadable TOML file for trusttunnel_toml without a link action', () => {
    renderSecret(
      { ...baseProfile, profile_id: 'p-tt', protocol: 'trusttunnel', label: 'TrustTunnel TOML' } as Profile,
      {
        format: 'trusttunnel_toml',
        content_type: 'text/plain; charset=utf-8',
        payload: 'hostname = "rivendell.avari.dev"\nusername = "alice"\n',
      },
    );
    expect(screen.getByRole('button', { name: 'Скачать .toml' })).toBeInTheDocument();
    expect(screen.getByText('Ссылка не предусмотрена')).toBeInTheDocument();
  });
});
