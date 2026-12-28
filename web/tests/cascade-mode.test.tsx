import { describe, expect, it, onTestFinished, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { EXAMPLE_PASSWORDS, ORIGIN, setupHarness } from './helpers';
import { buildMockInitData } from '../src/lib/telegram';

function directCall(
  h: ReturnType<typeof setupHarness>,
  method: string,
  path: string,
  token: string,
  body?: unknown,
  idempotencyKey?: string,
) {
  return h.engine.handle({
    method,
    path,
    headers: {
      origin: ORIGIN,
      authorization: `Bearer ${token}`,
      'content-type': 'application/json',
      ...(idempotencyKey ? { 'idempotency-key': idempotencyKey } : {}),
    },
    body,
  });
}

async function createAwgCascade(
  h: ReturnType<typeof setupHarness>,
  token: string,
  opts: { label: string; cascade_mode?: 'split' | 'full'; key: string },
) {
  const res = directCall(
    h,
    'POST',
    '/v1/profiles',
    token,
    {
      protocol: 'awg',
      route: 'cascade',
      label: opts.label,
      ...(opts.cascade_mode ? { cascade_mode: opts.cascade_mode } : {}),
    },
    opts.key,
  );
  expect(res.status).toBe(202);
  return res;
}

describe('mock CP: AWG cascade mode contract', () => {
  it('advertises awg_cascade_modes on AWG availability only, and false when Gate is unreachable', async () => {
    const h = setupHarness();
    const token = await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    const avail = directCall(h, 'GET', '/v1/availability', token);
    expect(avail.status).toBe(200);
    const protocols = (avail.body as { protocols: Array<{ protocol: string; cascade: Record<string, unknown> }> }).protocols;
    const awg = protocols.find((p) => p.protocol === 'awg')!;
    const mieru = protocols.find((p) => p.protocol === 'mieru')!;
    expect(awg.cascade.awg_cascade_modes).toBe(true);
    expect(mieru.cascade.awg_cascade_modes).toBeUndefined();

    h.engine.setGateUnreachable(true);
    const offline = directCall(h, 'GET', '/v1/availability', token);
    const offlineAwg = (offline.body as { protocols: Array<{ protocol: string; cascade: Record<string, unknown> }> }).protocols.find(
      (p) => p.protocol === 'awg',
    )!;
    expect(offlineAwg.cascade.awg_cascade_modes).toBe(false);
  });

  it('defaults missing create mode to split, accepts full, rejects mode for other protocols/direct', async () => {
    const h = setupHarness();
    const token = await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);

    const defaultCreate = await createAwgCascade(h, token, { label: 'AWG default', key: 'cm-default-1' });
    expect((defaultCreate.body as { profile: { cascade_mode?: string } }).profile.cascade_mode).toBe('split');

    const fullCreate = await createAwgCascade(h, token, {
      label: 'AWG full',
      cascade_mode: 'full',
      key: 'cm-full-1',
    });
    expect((fullCreate.body as { profile: { cascade_mode?: string } }).profile.cascade_mode).toBe('full');

    const hy2Cascade = directCall(
      h,
      'POST',
      '/v1/profiles',
      token,
      { protocol: 'hy2', route: 'cascade', cascade_mode: 'full' },
      'cm-hy2-1',
    );
    expect(hy2Cascade.status).toBe(400);
    expect((hy2Cascade.body as { error: { code: string } }).error.code).toBe('VALIDATION_ERROR');

    const awgDirect = directCall(
      h,
      'POST',
      '/v1/profiles',
      token,
      { protocol: 'awg', route: 'direct', cascade_mode: 'split' },
      'cm-direct-1',
    );
    expect(awgDirect.status).toBe(400);
    expect((awgDirect.body as { error: { code: string } }).error.code).toBe('VALIDATION_ERROR');
  });

  it('rotate preserves current mode when omitted and applies mode change when provided', async () => {
    const h = setupHarness({ applyDelayMs: 0 });
    const token = await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    const created = await createAwgCascade(h, token, {
      label: 'Rotate target',
      cascade_mode: 'full',
      key: 'cm-rot-create',
    });
    const profile = (created.body as { profile: { profile_id: string; revision: number; cascade_mode?: string } }).profile;
    expect(profile.cascade_mode).toBe('full');

    await waitFor(() => {
      const p = directCall(h, 'GET', `/v1/profiles/${profile.profile_id}`, token).body as { status: string; revision: number };
      expect(p.status).toBe('active');
    });
    const afterCreate = directCall(h, 'GET', `/v1/profiles/${profile.profile_id}`, token).body as { revision: number };

    const preserve = directCall(
      h,
      'POST',
      `/v1/profiles/${profile.profile_id}/rotate`,
      token,
      { expected_revision: afterCreate.revision },
      'cm-rot-preserve',
    );
    expect(preserve.status).toBe(202);
    await waitFor(() => {
      const p = directCall(h, 'GET', `/v1/profiles/${profile.profile_id}`, token).body as {
        status: string;
        cascade_mode?: string;
      };
      expect(p.status).toBe('active');
      expect(p.cascade_mode).toBe('full');
    });

    const afterPreserve = directCall(h, 'GET', `/v1/profiles/${profile.profile_id}`, token);
    const revision2 = (afterPreserve.body as { revision: number }).revision;
    const change = directCall(
      h,
      'POST',
      `/v1/profiles/${profile.profile_id}/rotate`,
      token,
      { expected_revision: revision2, cascade_mode: 'split' },
      'cm-rot-change',
    );
    expect(change.status).toBe(202);
    await waitFor(() => {
      const p = directCall(h, 'GET', `/v1/profiles/${profile.profile_id}`, token).body as {
        status: string;
        cascade_mode?: string;
      };
      expect(p.status).toBe('active');
      expect(p.cascade_mode).toBe('split');
    });
  });
});

describe('AWG cascade mode UI in cabinet and TMA', () => {
  it('defaults create to split, sends chosen full, displays mode, and rotates with current mode by default', async () => {
    vi.useFakeTimers();
    vi.stubGlobal('jest', { advanceTimersByTime: (ms: number) => vi.advanceTimersByTime(ms) });
    onTestFinished(() => {
      vi.unstubAllGlobals();
      vi.useRealTimers();
    });
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    const h = setupHarness({ now: () => Date.now(), applyDelayMs: 50 });
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    h.renderApp('/app');
    await screen.findByText('Ноутбук');

    await user.click(screen.getAllByRole('button', { name: 'Создать ключ' })[0]!);
    const sheet = await screen.findByRole('dialog', { name: 'Создать ключ' });
    await user.click(within(sheet).getByRole('button', { name: 'Каскад' }));
    const modeGroup = within(sheet).getByRole('group', { name: 'Режим каскада' });
    expect(within(modeGroup).getByRole('button', { name: 'Раздельный' })).toHaveAttribute('aria-pressed', 'true');
    await user.click(within(modeGroup).getByRole('button', { name: 'Полный' }));
    expect(within(modeGroup).getByRole('button', { name: 'Полный' })).toHaveAttribute('aria-pressed', 'true');
    await user.type(within(sheet).getByLabelText(/Название ключа/), 'AWG Полный');

    h.mockFetch.calls.length = 0;
    await user.click(within(sheet).getByRole('button', { name: 'Создать ключ' }));
    const createCall = await waitFor(() => {
      const found = h.mockFetch.calls.find((c) => c.path === '/v1/profiles' && c.method === 'POST');
      expect(found).toBeTruthy();
      return found!;
    });
    expect(JSON.parse(createCall.body!)).toMatchObject({
      protocol: 'awg',
      route: 'cascade',
      cascade_mode: 'full',
      label: 'AWG Полный',
    });

    const card = (await screen.findByText('AWG Полный', {}, { timeout: 3000 })).closest('article') as HTMLElement;
    expect(card).toHaveAttribute('data-cascade-mode', 'full');
    expect(card).toHaveTextContent('Полный');

    await user.click(within(card).getByRole('button', { name: 'Подробнее' }));
    const details = await screen.findByRole('dialog', { name: /AWG Полный/ });
    expect(details).toHaveTextContent(/Режим каскада/);
    expect(details).toHaveTextContent('Полный');
    const rotateBtn = within(details).getByRole('button', { name: 'Ротация' });
    await waitFor(() => expect(rotateBtn).toBeEnabled(), { timeout: 4000 });
    await user.click(rotateBtn);
    const rotateDialog = await screen.findByRole('dialog', { name: 'Ротировать ключ?' });
    const rotateModes = within(rotateDialog).getByRole('group', { name: 'Режим каскада' });
    expect(within(rotateModes).getByRole('button', { name: 'Полный' })).toHaveAttribute('aria-pressed', 'true');
    await user.click(within(rotateModes).getByRole('button', { name: 'Раздельный' }));

    h.mockFetch.calls.length = 0;
    await user.click(within(rotateDialog).getByRole('button', { name: 'Ротировать' }));
    const rotateCall = await waitFor(() => {
      const found = h.mockFetch.calls.find((c) => c.method === 'POST' && c.path.endsWith('/rotate'));
      expect(found).toBeTruthy();
      return found!;
    });
    expect(JSON.parse(rotateCall.body!)).toMatchObject({ cascade_mode: 'split' });
    await waitFor(
      () => {
        const created = h.engine.state.profiles.find((p) => p.label === 'AWG Полный')!;
        expect(created.base_status).toBe('active');
        expect(created.cascade_mode).toBe('split');
      },
      { timeout: 4000 },
    );
  });

  it('hides mode choice when Gate support is unavailable and omits cascade_mode from create', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    h.engine.setAwgCascadeModes(false);
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    h.renderApp('/app');
    await screen.findByText('Ноутбук');

    await user.click(screen.getAllByRole('button', { name: 'Создать ключ' })[0]!);
    const sheet = await screen.findByRole('dialog', { name: 'Создать ключ' });
    await user.click(within(sheet).getByRole('button', { name: 'Каскад' }));
    expect(within(sheet).queryByTestId('cascade-mode-field')).not.toBeInTheDocument();
    expect(within(sheet).queryByRole('group', { name: 'Режим каскада' })).not.toBeInTheDocument();
    await user.type(within(sheet).getByLabelText(/Название ключа/), 'Legacy split');

    h.mockFetch.calls.length = 0;
    await user.click(within(sheet).getByRole('button', { name: 'Создать ключ' }));
    const createCall = await waitFor(() => {
      const found = h.mockFetch.calls.find((c) => c.path === '/v1/profiles' && c.method === 'POST');
      expect(found).toBeTruthy();
      return found!;
    });
    const body = JSON.parse(createCall.body!) as Record<string, unknown>;
    expect(body).not.toHaveProperty('cascade_mode');
    await waitFor(() => {
      const p = h.engine.state.profiles.find((x) => x.label === 'Legacy split');
      expect(p?.cascade_mode).toBe('split');
    });
  });

  it('hides mode choice for non-AWG protocols and direct route', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    h.renderApp('/app');
    await screen.findByText('Ноутбук');
    await user.click(screen.getAllByRole('button', { name: 'Создать ключ' })[0]!);
    const sheet = await screen.findByRole('dialog', { name: 'Создать ключ' });
    expect(within(sheet).queryByTestId('cascade-mode-field')).not.toBeInTheDocument();
    await user.click(within(sheet).getByRole('button', { name: 'Каскад' }));
    expect(within(sheet).getByTestId('cascade-mode-field')).toBeInTheDocument();
    await user.click(within(sheet).getByLabelText('Протокол'));
    await user.click(screen.getByRole('option', { name: /Hysteria 2/i }));
    expect(within(sheet).queryByTestId('cascade-mode-field')).not.toBeInTheDocument();
    await user.click(within(sheet).getByLabelText('Протокол'));
    await user.click(screen.getByRole('option', { name: /AmneziaWG/i }));
    await user.click(within(sheet).getByRole('button', { name: 'Прямой' }));
    expect(within(sheet).queryByTestId('cascade-mode-field')).not.toBeInTheDocument();
  });

  it('renders legacy profiles without cascade_mode as split in list/details and admin counts', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    const token = await h.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    await createAwgCascade(h, token, { label: 'Legacy missing mode', key: 'cm-legacy-ui' });
    const legacy = h.engine.state.profiles.find((p) => p.label === 'Legacy missing mode')!;
    delete legacy.cascade_mode;
    await createAwgCascade(h, token, { label: 'Full mode', cascade_mode: 'full', key: 'cm-full-ui' });

    h.renderApp('/app');
    const card = (await screen.findByText('Legacy missing mode')).closest('article') as HTMLElement;
    expect(card).toHaveAttribute('data-cascade-mode', 'split');
    expect(card).toHaveTextContent('Раздельный');
    await user.click(within(card).getByRole('button', { name: 'Подробнее' }));
    const details = await screen.findByRole('dialog', { name: /Legacy missing mode/ });
    expect(details).toHaveTextContent('Режим каскада');
    expect(details).toHaveTextContent('Раздельный');

    const hAdmin = setupHarness();
    const adminDemoToken = await hAdmin.seedLogin('demo', EXAMPLE_PASSWORDS.demo);
    await createAwgCascade(hAdmin, adminDemoToken, { label: 'Split admin', key: 'cm-admin-split' });
    await createAwgCascade(hAdmin, adminDemoToken, {
      label: 'Full admin',
      cascade_mode: 'full',
      key: 'cm-admin-full',
    });
    await hAdmin.seedLogin('admin', EXAMPLE_PASSWORDS.admin);
    hAdmin.renderApp('/admin/cascades');
    await user.click(await screen.findByTestId('cascade-awg'));
    const modes = await screen.findByTestId('awg-cascade-modes');
    expect(modes).toHaveTextContent('Раздельный: 1');
    expect(modes).toHaveTextContent('Полный: 1');
  });

  it('TMA create shows mode choice and sends cascade_mode', async () => {
    const user = userEvent.setup();
    const h = setupHarness();
    const raw = buildMockInitData('100000002', 'example_demo_tg');
    window.Telegram = {
      WebApp: { initData: raw, ready: () => {}, expand: () => {} } as unknown as NonNullable<typeof window.Telegram>['WebApp'],
    };
    try {
      h.renderApp('/tma');
      await screen.findByRole('heading', { name: 'Мои профили' });
      await screen.findByText('Ноутбук');
      await user.click(screen.getByRole('button', { name: 'Создать ключ' }));
      const sheet = await screen.findByRole('dialog', { name: 'Создать ключ' });
      await user.click(within(sheet).getByRole('button', { name: 'Каскад' }));
      const modes = within(sheet).getByRole('group', { name: 'Режим каскада' });
      await user.click(within(modes).getByRole('button', { name: 'Полный' }));
      await user.type(within(sheet).getByLabelText(/Название ключа/), 'TMA Full');
      h.mockFetch.calls.length = 0;
      await user.click(within(sheet).getByRole('button', { name: 'Создать ключ' }));
      const createCall = await waitFor(() => {
        const found = h.mockFetch.calls.find((c) => c.path === '/v1/profiles' && c.method === 'POST');
        expect(found).toBeTruthy();
        return found!;
      });
      expect(JSON.parse(createCall.body!)).toMatchObject({
        protocol: 'awg',
        route: 'cascade',
        cascade_mode: 'full',
      });
      const row = (await screen.findByText('TMA Full', {}, { timeout: 3000 })).closest('[data-testid^="profile-"]') as HTMLElement;
      expect(row).toHaveAttribute('data-cascade-mode', 'full');
      expect(row).toHaveTextContent('Режим: Полный');
    } finally {
      delete window.Telegram;
    }
  });
});
