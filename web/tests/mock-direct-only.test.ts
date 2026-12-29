import { describe, expect, it, vi } from 'vitest';

vi.mock('../src/generated/protocols', async (importOriginal) => {
  const actual = (await importOriginal()) as Record<string, unknown>;
  const protocols = [...(actual.PROTOCOLS as string[]), 'testproto'];
  const routes: Record<string, string[]> = {
    ...(actual.PROTOCOL_ROUTES as Record<string, string[]>),
    testproto: ['direct'],
  };
  return {
    ...actual,
    PROTOCOLS: protocols,
    ROUTES: actual.ROUTES,
    PROTOCOL_LABELS: { ...(actual.PROTOCOL_LABELS as Record<string, string>), testproto: 'Test Protocol' },
    PROTOCOL_SHORT_LABELS: { ...(actual.PROTOCOL_SHORT_LABELS as Record<string, string>), testproto: 'Test' },
    PROTOCOL_CODES: { ...(actual.PROTOCOL_CODES as Record<string, string>), testproto: 'tp' },
    PROTOCOL_DEFAULT_MAX_CREDENTIALS: {
      ...(actual.PROTOCOL_DEFAULT_MAX_CREDENTIALS as Record<string, number>),
      testproto: 25,
    },
    PROTOCOL_ROUTES: routes,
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
    supportsRoute: (protocol: string, route: string) => routes[protocol]?.includes(route) ?? false,
  };
});

import { MockControlPlane } from '../mock/engine';
import { createMockFetch } from '../mock/mockFetch';
import { EXAMPLE_PASSWORDS, IDS, type MockProfile } from '../mock/fixtures';
import type { SecretResponse } from '../src/api/types';

const ORIGIN = 'http://localhost:5173';

async function setup() {
  const engine = new MockControlPlane({ applyDelayMs: 0 });
  const mock = createMockFetch(engine, { origin: ORIGIN });
  const login = await mock.fetch('/v1/auth/login', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ login: 'demo', password: EXAMPLE_PASSWORDS.demo }),
  });
  const { access_token } = (await login.json()) as { access_token: string };
  const authHeaders = (extra: Record<string, string> = {}) => ({
    Authorization: `Bearer ${access_token}`,
    'Content-Type': 'application/json',
    ...extra,
  });
  return { engine, mock, authHeaders };
}

describe('mock CP direct-only catalog protocol', () => {
  it('omits cascade availability while keeping direct for a direct-only protocol', async () => {
    const { mock, authHeaders } = await setup();
    const res = await mock.fetch('/v1/availability', { headers: authHeaders() });
    expect(res.status).toBe(200);
    const body = (await res.json()) as { protocols: Array<{ protocol: string; direct?: unknown; cascade?: unknown }> };
    const proto = body.protocols.find((p) => p.protocol === 'testproto');
    expect(proto).toBeDefined();
    expect(proto?.direct).toBeDefined();
    expect(proto?.cascade).toBeUndefined();
  });

  it('rejects unsupported cascade route and keeps direct route validation separate', async () => {
    const { mock, authHeaders } = await setup();
    const cascade = await mock.fetch('/v1/profiles', {
      method: 'POST',
      headers: authHeaders({ 'Idempotency-Key': 'testproto-cascade-01' }),
      body: JSON.stringify({ protocol: 'testproto', route: 'cascade' }),
    });
    expect(cascade.status).toBe(400);
    expect(((await cascade.json()) as { error: { code: string } }).error.code).toBe('VALIDATION_ERROR');

    const direct = await mock.fetch('/v1/profiles', {
      method: 'POST',
      headers: authHeaders({ 'Idempotency-Key': 'testproto-direct-01' }),
      body: JSON.stringify({ protocol: 'testproto', route: 'direct' }),
    });
    expect(direct.status).toBe(409);
    expect(((await direct.json()) as { error: { code: string } }).error.code).toBe('NO_ELIGIBLE_NODE');
  });

  it('derives secret format and content type from catalog metadata for synthetic protocol', async () => {
    const { engine } = await setup();
    const profile: MockProfile = {
      profile_id: '0192f0a0-7b3c-7d4e-8f60-000000009001',
      credential_id: '0192f0a0-7b3c-7d4e-8f60-000000009002',
      user_id: IDS.demo,
      label: 'Test',
      technical_name: 'mw-tp-d-lt01',
      protocol: 'testproto' as MockProfile['protocol'],
      route: 'direct',
      node_id: IDS.mirkwood,
      admin_only: false,
      base_status: 'active',
      revision: 1,
      created_at: '2026-12-29T00:00:00Z',
      updated_at: '2026-12-29T00:00:00Z',
      last_observed_at: null,
    };
    const secret = (
      engine as unknown as { secretPayload(p: MockProfile): SecretResponse }
    ).secretPayload(profile);
    expect(String(secret.format)).toBe('testproto_uri');
    expect(secret.content_type).toBe('text/plain; charset=utf-8');
    expect(secret.payload).toContain('EXAMPLE_ONLY_NOT_A_REAL_SECRET');
    expect(secret.payload).toContain('testproto://');
  });
});
