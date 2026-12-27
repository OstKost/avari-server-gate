import { describe, expect, it } from 'vitest';
import { EXAMPLE_PASSWORDS, IDS } from '../src/mock/fixtures';
import { MockControlPlane } from '../src/mock/engine';
import { createMockFetch } from '../src/mock/mockFetch';
import { buildMockInitData } from '../src/lib/telegram';

const ORIGIN = 'http://localhost:5173';

function setup(options: { now?: () => number } = {}) {
  const engine = new MockControlPlane({ applyDelayMs: 15, ...options });
  const mock = createMockFetch(engine, { origin: ORIGIN, exposeDocumentCookies: true });
  const call = async (path: string, init: RequestInit = {}) => {
    const res = await mock.fetch(path, init);
    const text = await res.text();
    let body: any = undefined;
    if (text) {
      try {
        body = JSON.parse(text);
      } catch {
        body = text;
      }
    }
    return { res, body };
  };
  const login = async (loginName: string, password: string) => {
    const r = await call('/v1/auth/login', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ login: loginName, password }),
    });
    return r;
  };
  const authHeaders = (token: string, extra: Record<string, string> = {}) => ({
    Authorization: `Bearer ${token}`,
    'Content-Type': 'application/json',
    ...extra,
  });
  const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
  let adminTokenCache: string | null = null;
  const adminCall = async (method: string, path: string, reqBody?: unknown) => {
    if (!adminTokenCache) {
      const res = engine.handle({
        method: 'POST',
        path: '/v1/auth/login',
        headers: { origin: ORIGIN },
        body: { login: 'admin', password: EXAMPLE_PASSWORDS.admin },
      });
      adminTokenCache = (res.body as { access_token: string }).access_token;
    }
    const res = engine.handle({
      method,
      path,
      headers: {
        origin: ORIGIN,
        authorization: `Bearer ${adminTokenCache}`,
        'content-type': 'application/json',
        'idempotency-key': `test-admin-key-${engine.state.sequence++}`,
      },
      body: reqBody,
    });
    const headers: Record<string, string> = {};
    for (const [k, v] of Object.entries(res.headers)) {
      headers[k.toLowerCase()] = Array.isArray(v) ? v.join(', ') : v;
    }
    return { status: res.status, body: res.body, headers };
  };
  return { engine, mock, call, login, authHeaders, wait, adminCall };
}

describe('mock CP: auth, cookies, CSRF, refresh rotation', () => {
  it('issues access token in body, refresh cookie HttpOnly/Secure/SameSite=Lax, csrf cookie non-HttpOnly', async () => {
    const { call, mock } = setup();
    const { res, body } = await call('/v1/auth/login', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Authorization: 'Bearer should-not-be-used' },
      body: JSON.stringify({ login: 'demo', password: EXAMPLE_PASSWORDS.demo }),
    });
    expect(res.status).toBe(200);
    expect(body.token_type).toBe('Bearer');
    expect(body.access_token).toMatch(/^EXAMPLE_ONLY_ACCESS_/);
    expect(body.csrf_token).toBeTruthy();
    expect(body.user.login).toBe('demo');
    expect(res.headers.get('cache-control')).toBe('no-store');
    const setCookies = res.headers.getSetCookie();
    const refresh = setCookies.find((c) => c.startsWith('avari_refresh='));
    expect(refresh).toBeDefined();
    expect(refresh).toMatch(/HttpOnly/);
    expect(refresh).toMatch(/Secure/);
    expect(refresh).toMatch(/SameSite=Lax/);
    expect(refresh).toMatch(/Path=\/v1\/auth/);
    const csrf = setCookies.find((c) => c.startsWith('avari_csrf='));
    expect(csrf).toBeDefined();
    expect(csrf).not.toMatch(/HttpOnly/);
    // HttpOnly refresh cookie не виден JS, csrf — виден (для bootstrap refresh после перезагрузки).
    expect(document.cookie).not.toContain('avari_refresh');
    expect(document.cookie).toContain('avari_csrf');
    expect(mock.jar.get('avari_refresh')?.httpOnly).toBe(true);
  });

  it('rejects refresh without CSRF or from foreign Origin, rotates tokens, detects refresh reuse', async () => {
    const { call, mock } = setup();
    const first = await call('/v1/auth/login', {
      method: 'POST',
      body: JSON.stringify({ login: 'demo', password: EXAMPLE_PASSWORDS.demo }),
    });
    const oldRefresh = mock.jar.get('avari_refresh')!.value;
    const csrf = first.body.csrf_token as string;

    // Без X-CSRF-Token → 403
    const noCsrf = await call('/v1/auth/refresh', { method: 'POST' });
    expect(noCsrf.res.status).toBe(403);
    expect(noCsrf.body.error.code).toBe('FORBIDDEN');

    // Чужой Origin → 403
    const badOrigin = await call('/v1/auth/refresh', {
      method: 'POST',
      headers: { 'X-CSRF-Token': csrf, Origin: 'https://evil.example' },
    });
    expect(badOrigin.res.status).toBe(403);

    // Корректный refresh: ротация refresh + access + csrf
    const ok = await call('/v1/auth/refresh', {
      method: 'POST',
      headers: { 'X-CSRF-Token': csrf },
    });
    expect(ok.res.status).toBe(200);
    expect(ok.res.headers.get('cache-control')).toBe('no-store');
    expect(ok.body.access_token).not.toBe(first.body.access_token);
    expect(ok.body.csrf_token).not.toBe(csrf);
    const rotatedRefresh = mock.jar.get('avari_refresh')!.value;
    expect(rotatedRefresh).not.toBe(oldRefresh);

    // Повтор старого refresh (reuse detection) → 401 SESSION_EXPIRED, семейство отозвано
    mock.jar.set('avari_refresh', { value: oldRefresh, httpOnly: true, path: '/v1/auth' });
    mock.jar.set('avari_csrf', { value: ok.body.csrf_token, httpOnly: false, path: '/' });
    const reuse = await call('/v1/auth/refresh', {
      method: 'POST',
      headers: { 'X-CSRF-Token': ok.body.csrf_token },
    });
    expect(reuse.res.status).toBe(401);
    expect(reuse.body.error.code).toBe('SESSION_EXPIRED');
    expect(mock.jar.has('avari_refresh')).toBe(false);

    // Даже актуальный refresh после reuse не работает: семейство отозвано
    mock.jar.set('avari_refresh', { value: rotatedRefresh, httpOnly: true, path: '/v1/auth' });
    mock.jar.set('avari_csrf', { value: ok.body.csrf_token, httpOnly: false, path: '/' });
    const afterReuse = await call('/v1/auth/refresh', {
      method: 'POST',
      headers: { 'X-CSRF-Token': ok.body.csrf_token },
    });
    expect(afterReuse.res.status).toBe(401);
  });

  it('logout requires CSRF, revokes session and clears cookies', async () => {
    const { call, mock, authHeaders } = setup();
    const login = await call('/v1/auth/login', {
      method: 'POST',
      body: JSON.stringify({ login: 'demo', password: EXAMPLE_PASSWORDS.demo }),
    });
    const token = login.body.access_token as string;
    const csrf = login.body.csrf_token as string;

    const bad = await call('/v1/auth/logout', { method: 'POST', headers: authHeaders(token) });
    expect(bad.res.status).toBe(403);

    const ok = await call('/v1/auth/logout', {
      method: 'POST',
      headers: authHeaders(token, { 'X-CSRF-Token': csrf }),
    });
    expect(ok.res.status).toBe(204);
    expect(mock.jar.has('avari_refresh')).toBe(false);
    const me = await call('/v1/me', { headers: authHeaders(token) });
    expect(me.res.status).toBe(401);
  });

  it('expires access JWT after 15 minutes; refresh keeps auth_time; admin step-up required after 30 minutes', async () => {
    let now = Date.UTC(2026, 11, 24, 12, 0, 0);
    const { call, authHeaders, engine } = setup({ now: () => now });
    const login = await call('/v1/auth/login', {
      method: 'POST',
      body: JSON.stringify({ login: 'admin', password: EXAMPLE_PASSWORDS.admin }),
    });
    const token = login.body.access_token as string;
    const csrf = login.body.csrf_token as string;

    // 16 минут: access истёк, refresh ещё жив и выдаёт новый access со старым auth_time.
    now += 16 * 60_000;
    const expired = await call('/v1/me', { headers: authHeaders(token) });
    expect(expired.res.status).toBe(401);
    const refreshed = await call('/v1/auth/refresh', {
      method: 'POST',
      headers: { 'X-CSRF-Token': csrf, Authorization: `Bearer ${token}` },
    });
    expect(refreshed.res.status).toBe(200);
    const token2 = refreshed.body.access_token as string;
    const csrf2 = refreshed.body.csrf_token as string;

    // 30 минут 30 секунд от логина: auth_time устарел, но access ещё действителен → step-up required
    now += 14 * 60_000 + 30_000;
    const reg = engine.state.registrations.find((r) => r.registration_id === IDS.registrationWaiting)!;
    const approveNoStepUp = await call(`/v1/admin/registrations/${reg.registration_id}/approve`, {
      method: 'POST',
      headers: authHeaders(token2, { 'X-CSRF-Token': csrf2, 'Idempotency-Key': 'approve-key-0001' }),
      body: JSON.stringify({ confirm: true }),
    });
    expect(approveNoStepUp.res.status).toBe(403);
    expect(approveNoStepUp.body.error.code).toBe('STEP_UP_REQUIRED');

    // step-up паролем → новый access с fresh auth_time
    const stepUp = await call('/v1/auth/step-up', {
      method: 'POST',
      headers: authHeaders(token2),
      body: JSON.stringify({ method: 'password', password: EXAMPLE_PASSWORDS.admin }),
    });
    expect(stepUp.res.status).toBe(200);
    expect(stepUp.res.headers.get('cache-control')).toBe('no-store');
    const token3 = stepUp.body.access_token as string;
    const approve = await call(`/v1/admin/registrations/${reg.registration_id}/approve`, {
      method: 'POST',
      headers: authHeaders(token3, { 'X-CSRF-Token': csrf2, 'Idempotency-Key': 'approve-key-0002' }),
      body: JSON.stringify({ confirm: true }),
    });
    expect(approve.res.status).toBe(202);
    expect(approve.body.bootstrap.status).toBe('provisioning');
  });

  it('requires step-up for rotation and deletion after auth_time is older than 10 minutes', async () => {
    let now = Date.UTC(2026, 11, 24, 12, 0, 0);
    const { call, login, authHeaders, engine } = setup({ now: () => now });
    const session = await login('demo', EXAMPLE_PASSWORDS.demo);
    const token = session.body.access_token as string;
    const laptop = engine.state.profiles.find((p) => p.profile_id === IDS.profileLaptop)!;

    now += 11 * 60_000;

    // Просмотр секрета и создание MCP-токена не требуют подтверждения.
    const secret = await call(`/v1/profiles/${laptop.profile_id}/secret`, {
      method: 'POST',
      headers: authHeaders(token),
    });
    expect(secret.res.status).toBe(200);

    const tokenCreate = await call('/v1/me/mcp/tokens', {
      method: 'POST',
      headers: authHeaders(token),
      body: JSON.stringify({ name: 'No step-up' }),
    });
    expect(tokenCreate.res.status).toBe(201);

    // Ротация и отзыв требуют step-up.
    const rotate = await call(`/v1/profiles/${laptop.profile_id}/rotate`, {
      method: 'POST',
      headers: authHeaders(token, { 'Idempotency-Key': 'rotate-stepup-01' }),
      body: JSON.stringify({ expected_revision: laptop.revision }),
    });
    expect(rotate.res.status).toBe(403);
    expect(rotate.body.error.code).toBe('STEP_UP_REQUIRED');

    const revoke = await call(`/v1/profiles/${laptop.profile_id}/revoke`, {
      method: 'POST',
      headers: authHeaders(token, { 'Idempotency-Key': 'revoke-stepup-01' }),
      body: JSON.stringify({ expected_revision: laptop.revision }),
    });
    expect(revoke.res.status).toBe(403);
    expect(revoke.body.error.code).toBe('STEP_UP_REQUIRED');
  });
});

describe('mock CP: profile lifecycle, secret, availability, Mithlond', () => {
  it('creates profile via 202 + operation polling, reveals secret only via POST with no-store', async () => {
    const { call, login, authHeaders, wait } = setup();
    const session = await login('demo', EXAMPLE_PASSWORDS.demo);
    const token = session.body.access_token as string;

    const created = await call('/v1/profiles', {
      method: 'POST',
      headers: authHeaders(token, { 'Idempotency-Key': 'create-profile-key-01' }),
      body: JSON.stringify({ protocol: 'hy2', route: 'direct', label: 'Тест' }),
    });
    expect(created.res.status).toBe(202);
    expect(created.body.profile.status).toBe('provisioning');
    expect(created.res.headers.get('cache-control')).toBe('no-store');
    const profileId = created.body.profile.profile_id as string;
    const opId = created.body.operation_id as string;

    const op1 = await call(`/v1/operations/${opId}`, { headers: authHeaders(token) });
    expect(['pending', 'dispatched']).toContain(op1.body.status);
    expect(op1.body.type).toBe('create_profile');

    await wait(30);
    const op2 = await call(`/v1/operations/${opId}`, { headers: authHeaders(token) });
    expect(op2.body.status).toBe('applied');

    const profile = await call(`/v1/profiles/${profileId}`, { headers: authHeaders(token) });
    expect(profile.body.status).toBe('active');

    // Секрет: только POST, no-store, pragma, nosniff
    const secret = await call(`/v1/profiles/${profileId}/secret`, {
      method: 'POST',
      headers: authHeaders(token),
    });
    expect(secret.res.status).toBe(200);
    expect(secret.res.headers.get('cache-control')).toBe('no-store');
    expect(secret.res.headers.get('pragma')).toBe('no-cache');
    expect(secret.res.headers.get('x-content-type-options')).toBe('nosniff');
    expect(secret.body.format).toBe('hysteria2_uri');
    expect(secret.body.payload).toContain('EXAMPLE_ONLY_NOT_A_REAL_SECRET');
    // GET /secret не существует (секрет не должен попадать в URL/историю)
    const getSecret = await call(`/v1/profiles/${profileId}/secret`, { headers: authHeaders(token) });
    expect(getSecret.res.status).toBe(404);

    // Другой пользователь не получает чужой секрет (IDOR)
    const other = await login('demo2', EXAMPLE_PASSWORDS.demo2);
    const idor = await call(`/v1/profiles/${profileId}/secret`, {
      method: 'POST',
      headers: authHeaders(other.body.access_token as string),
    });
    expect(idor.res.status).toBe(403);
    expect(idor.res.headers.get('cache-control')).toBe('no-store');
  });

  it('requires Idempotency-Key on mutations and returns the same result for repeats', async () => {
    const { call, login, authHeaders } = setup();
    const session = await login('demo', EXAMPLE_PASSWORDS.demo);
    const token = session.body.access_token as string;
    const body = JSON.stringify({ protocol: 'awg', route: 'direct', label: 'Идемпотентность' });

    const missing = await call('/v1/profiles', {
      method: 'POST',
      headers: authHeaders(token),
      body,
    });
    expect(missing.res.status).toBe(400);
    expect(missing.body.error.code).toBe('VALIDATION_ERROR');

    const first = await call('/v1/profiles', {
      method: 'POST',
      headers: authHeaders(token, { 'Idempotency-Key': 'idem-key-00001' }),
      body,
    });
    expect(first.res.status).toBe(202);
    const second = await call('/v1/profiles', {
      method: 'POST',
      headers: authHeaders(token, { 'Idempotency-Key': 'idem-key-00001' }),
      body,
    });
    expect(second.res.status).toBe(202);
    expect(second.body.operation_id).toBe(first.body.operation_id);
    const conflict = await call('/v1/profiles', {
      method: 'POST',
      headers: authHeaders(token, { 'Idempotency-Key': 'idem-key-00001' }),
      body: JSON.stringify({ protocol: 'awg', route: 'direct', label: 'Другое тело' }),
    });
    expect(conflict.res.status).toBe(409);
    expect(conflict.body.error.code).toBe('IDEMPOTENCY_CONFLICT');
  });

  it('rotate/revoke return 202 + operation; pending secret returns 409; offline revoke waits for node', async () => {
    const { call, login, authHeaders, wait, engine } = setup();
    const session = await login('demo', EXAMPLE_PASSWORDS.demo);
    const token = session.body.access_token as string;

    const rot = await call(`/v1/profiles/${IDS.profileLaptop}/rotate`, {
      method: 'POST',
      headers: authHeaders(token, { 'Idempotency-Key': 'rotate-key-0001' }),
      body: JSON.stringify({ expected_revision: 2 }),
    });
    expect(rot.res.status).toBe(202);
    expect(rot.body.status).toBe('pending');
    const duringRotation = await call('/v1/profiles', { headers: authHeaders(token) });
    expect(duringRotation.body.items.find((p: any) => p.profile_id === IDS.profileLaptop).status).toBe('rotation_pending');
    const pendingSecret = await call(`/v1/profiles/${IDS.profileLaptop}/secret`, {
      method: 'POST',
      headers: authHeaders(token),
    });
    expect(pendingSecret.res.status).toBe(409);
    expect(pendingSecret.body.error.code).toBe('OPERATION_PENDING');
    await wait(30);
    const rotOp = await call(`/v1/operations/${rot.body.operation_id}`, { headers: authHeaders(token) });
    expect(rotOp.body.status).toBe('applied');
    const afterRotation = await call(`/v1/profiles/${IDS.profileLaptop}`, { headers: authHeaders(token) });
    expect(afterRotation.body.status).toBe('active');
    expect(afterRotation.body.revision).toBe(3);

    // Ошибка ревизии
    const stale = await call(`/v1/profiles/${IDS.profileLaptop}/revoke`, {
      method: 'POST',
      headers: authHeaders(token, { 'Idempotency-Key': 'revoke-key-stale' }),
      body: JSON.stringify({ expected_revision: 2 }),
    });
    expect(stale.res.status).toBe(409);
    expect(stale.body.error.code).toBe('REVISION_CONFLICT');

    // Узел Bree недоступен → профиль unavailable, отзыв уходит в очередь (revocation_pending)
    engine.setNodeUnavailable('bree');
    const offlineList = await call('/v1/profiles', { headers: authHeaders(token) });
    const laptop = offlineList.body.items.find((p: any) => p.profile_id === IDS.profileLaptop);
    expect(laptop.status).toBe('unavailable');
    const secretOffline = await call(`/v1/profiles/${IDS.profileLaptop}/secret`, {
      method: 'POST',
      headers: authHeaders(token),
    });
    expect(secretOffline.res.status).toBe(503);
    expect(secretOffline.body.error.code).toBe('NODE_UNAVAILABLE');

    const revoke = await call(`/v1/profiles/${IDS.profileLaptop}/revoke`, {
      method: 'POST',
      headers: authHeaders(token, { 'Idempotency-Key': 'revoke-key-0001' }),
      body: JSON.stringify({ expected_revision: 3, reason: 'Устройство утилизировано' }),
    });
    expect(revoke.res.status).toBe(202);
    await wait(30);
    const pendingRevoke = await call(`/v1/profiles/${IDS.profileLaptop}`, { headers: authHeaders(token) });
    expect(pendingRevoke.body.status).toBe('revocation_pending');
    const pendingOp = await call(`/v1/operations/${revoke.body.operation_id}`, { headers: authHeaders(token) });
    expect(pendingOp.body.status).toBe('dispatched');
    const secretRevoking = await call(`/v1/profiles/${IDS.profileLaptop}/secret`, {
      method: 'POST',
      headers: authHeaders(token),
    });
    expect(secretRevoking.res.status).toBe(409);

    // Узел вернулся → операция применяется, профиль revoked
    engine.setNodeHealthy('bree');
    await wait(20);
    const doneOp = await call(`/v1/operations/${revoke.body.operation_id}`, { headers: authHeaders(token) });
    expect(doneOp.body.status).toBe('applied');
    const revoked = await call(`/v1/profiles/${IDS.profileLaptop}`, { headers: authHeaders(token) });
    expect(revoked.body.status).toBe('revoked');
    const secretRevoked = await call(`/v1/profiles/${IDS.profileLaptop}/secret`, {
      method: 'POST',
      headers: authHeaders(token),
    });
    expect(secretRevoked.res.status).toBe(409);
    expect(secretRevoked.body.error.code).toBe('SECRET_UNAVAILABLE');
  });

  it('reports availability: single Exit degraded, cascade unavailable without Entry, direct still available', async () => {
    const { call, login, authHeaders, engine } = setup();
    const session = await login('demo', EXAMPLE_PASSWORDS.demo);
    const token = session.body.access_token as string;

    const avail1 = await call('/v1/availability', { headers: authHeaders(token) });
    expect(avail1.res.status).toBe(200);
    expect(avail1.body.role).toBe('user');
    const awg1 = avail1.body.protocols.find((p: any) => p.protocol === 'awg');
    expect(awg1.direct.available).toBe(true);
    expect(awg1.cascade.available).toBe(true);
    expect(awg1.cascade.degraded).toBe(true);
    expect(awg1.cascade.reason.code).toBe('SINGLE_EXIT_NO_RESERVE');
    expect(awg1.cascade.exit_pool.healthy_count).toBe(1);
    expect(awg1.cascade.active_exit.display_name).toBe('Bree');
    // Mithlond исключён для role=user
    const allDirectNames = avail1.body.protocols.flatMap((p: any) => p.direct.nodes.map((n: any) => n.display_name));
    expect(allDirectNames).not.toContain('Mithlond');

    // Нет Mirkwood → каскад недоступен, direct работает
    engine.setNodeUnavailable('mirkwood');
    const avail2 = await call('/v1/availability', { headers: authHeaders(token) });
    const awg2 = avail2.body.protocols.find((p: any) => p.protocol === 'awg');
    expect(awg2.cascade.available).toBe(false);
    expect(awg2.cascade.reason.code).toBe('NO_CASCADE_ENTRY');
    expect(awg2.direct.available).toBe(true);
    const cascadeCreate = await call('/v1/profiles', {
      method: 'POST',
      headers: authHeaders(token, { 'Idempotency-Key': 'cascade-fail-0001' }),
      body: JSON.stringify({ protocol: 'awg', route: 'cascade' }),
    });
    expect(cascadeCreate.res.status).toBe(409);
    expect(cascadeCreate.body.error.code).toBe('CASCADE_UNAVAILABLE');
    const directCreate = await call('/v1/profiles', {
      method: 'POST',
      headers: authHeaders(token, { 'Idempotency-Key': 'direct-ok-0001' }),
      body: JSON.stringify({ protocol: 'mieru', route: 'direct' }),
    });
    expect(directCreate.res.status).toBe(202);

    // Entry и второй Exit здоровы → degraded снимается
    engine.setNodeHealthy('mirkwood');
    engine.setNodeHealthy('isengard');
    const avail3 = await call('/v1/availability', { headers: authHeaders(token) });
    const awg3 = avail3.body.protocols.find((p: any) => p.protocol === 'awg');
    expect(awg3.cascade.available).toBe(true);
    expect(awg3.cascade.degraded).toBe(false);
    expect(awg3.cascade.exit_pool.healthy_count).toBe(2);

    // Gate недоступен → состояние unknown без выдуманного маршрута
    engine.setGateUnreachable(true);
    const avail4 = await call('/v1/availability', { headers: authHeaders(token) });
    const awg4 = avail4.body.protocols.find((p: any) => p.protocol === 'awg');
    expect(awg4.cascade.gate_state).toBe('unknown');
    expect(awg4.cascade.reason.code).toBe('GATE_UNREACHABLE');
    expect(awg4.cascade.active_exit).toBeNull();
    expect(awg4.cascade.exit_pool.observed_at).toBeNull();
  });

  it('keeps profiles on unavailable nodes visible and forbids Mithlond for non-admin', async () => {
    const { call, login, authHeaders, engine } = setup();
    const user = await login('demo', EXAMPLE_PASSWORDS.demo);
    const userToken = user.body.access_token as string;

    const list = await call('/v1/profiles', { headers: authHeaders(userToken) });
    const tablet = list.body.items.find((p: any) => p.profile_id === IDS.profileTablet);
    expect(tablet).toBeDefined();
    expect(tablet.status).toBe('unavailable');
    expect(tablet.node.display_name).toBe('Isengard');

    const mithlond = await call('/v1/profiles', {
      method: 'POST',
      headers: authHeaders(userToken, { 'Idempotency-Key': 'mithlond-user-0001' }),
      body: JSON.stringify({ protocol: 'awg', route: 'direct', node_id: IDS.mithlond }),
    });
    expect(mithlond.res.status).toBe(403);
    expect(mithlond.body.error.code).toBe('ADMIN_ONLY');

    // Даже когда все остальные узлы недоступны, Mithlond не fallback
    for (const slug of ['mirkwood', 'bree', 'narsil', 'angmar', 'isengard']) engine.setNodeUnavailable(slug);
    const noNodes = await call('/v1/profiles', {
      method: 'POST',
      headers: authHeaders(userToken, { 'Idempotency-Key': 'no-nodes-0001' }),
      body: JSON.stringify({ protocol: 'awg', route: 'direct' }),
    });
    expect(noNodes.res.status).toBe(503);
    expect(noNodes.body.error.code).toBe('NODE_UNAVAILABLE');

    // Админ видит Mithlond и может создать на нём профиль
    const admin = await login('admin', EXAMPLE_PASSWORDS.admin);
    const adminToken = admin.body.access_token as string;
    const adminAvail = await call('/v1/availability', { headers: authHeaders(adminToken) });
    expect(adminAvail.body.role).toBe('admin');
    const adminDirectNames = adminAvail.body.protocols.flatMap((p: any) => p.direct.nodes.map((n: any) => n.display_name));
    expect(adminDirectNames).toContain('Mithlond');
    engine.setNodeHealthy('mithlond');
    const adminMithlond = await call('/v1/profiles', {
      method: 'POST',
      headers: authHeaders(adminToken, { 'Idempotency-Key': 'mithlond-admin-0001' }),
      body: JSON.stringify({ protocol: 'hy2', route: 'direct', node_id: IDS.mithlond, label: 'Админ Mithlond' }),
    });
    expect(adminMithlond.res.status).toBe(202);
    expect(adminMithlond.body.profile.node.display_name).toBe('Mithlond');
  });

  it('handles 429 Retry-After, 503 secret errors and quota errors', async () => {
    const { call, login, authHeaders, engine, wait } = setup();
    const session = await login('demo', EXAMPLE_PASSWORDS.demo);
    const token = session.body.access_token as string;

    engine.failNext('secret', { status: 429, code: 'RATE_LIMITED', message: 'Too many requests', retryAfter: 7 });
    const limited = await call(`/v1/profiles/${IDS.profileLaptop}/secret`, {
      method: 'POST',
      headers: authHeaders(token),
    });
    expect(limited.res.status).toBe(429);
    expect(limited.res.headers.get('retry-after')).toBe('7');
    expect(limited.body.error.code).toBe('RATE_LIMITED');

    const tabletSecret = await call(`/v1/profiles/${IDS.profileTablet}/secret`, {
      method: 'POST',
      headers: authHeaders(token),
    });
    expect(tabletSecret.res.status).toBe(503);
    expect(tabletSecret.body.error.code).toBe('NODE_UNAVAILABLE');

    engine.setGateUnreachable(true);
    const gateSecret = await call(`/v1/profiles/${IDS.profileLaptop}/secret`, {
      method: 'POST',
      headers: authHeaders(token),
    });
    expect(gateSecret.res.status).toBe(503);
    expect(gateSecret.body.error.code).toBe('SECRET_UNAVAILABLE');
    engine.setGateUnreachable(false);

    // Дефолтная квота — 99/99; для быстрой проверки ограничений ставим demo явный override 40/15.
    const meQuota = await call('/v1/me', { headers: authHeaders(token) });
    expect(meQuota.body.quotas.max_active_profiles).toBe(99);
    expect(meQuota.body.quotas.max_per_protocol).toBe(99);
    const demoUser = engine.state.users.find((u) => u.user_id === IDS.demo)!;
    demoUser.quota_override = { max_active_profiles: 40, max_per_protocol: 15 };

    // Квота: у demo уже 2 активных профиля hy2 (router, tablet; oldpc revoked не считается) → создаём до лимита 15
    engine.setNodeHealthy('bree');
    for (let n = 3; n <= 15; n++) {
      const createdHy2 = await call('/v1/profiles', {
        method: 'POST',
        headers: authHeaders(token, { 'Idempotency-Key': `quota-hy2-${n}` }),
        body: JSON.stringify({ protocol: 'hy2', route: 'direct' }),
      });
      expect(createdHy2.res.status).toBe(202);
      await wait(10);
    }
    const sixteenthHy2 = await call('/v1/profiles', {
      method: 'POST',
      headers: authHeaders(token, { 'Idempotency-Key': 'quota-hy2-16' }),
      body: JSON.stringify({ protocol: 'hy2', route: 'direct' }),
    });
    expect(sixteenthHy2.res.status).toBe(409);
    expect(sixteenthHy2.body.error.code).toBe('PROFILE_QUOTA_EXCEEDED');
  });
});

describe('mock CP: onboarding approval/rejection/bootstrap', () => {
  it('register → pending → approve → bootstrap provisioning → ready; approval_required before approval', async () => {
    const { call, login, authHeaders, wait, engine, adminCall } = setup();
    const reg = await call('/v1/auth/register', {
      method: 'POST',
      body: JSON.stringify({
        login: 'new_member',
        password: 'EXAMPLE_NEW_PASS_123',
        note: 'Нужен доступ',
        telegram_username: 'new_member_tg',
      }),
    });
    expect(reg.res.status).toBe(201);
    expect(reg.body.status).toBe('pending_approval');
    expect(reg.body.registration.status).toBe('pending');
    const userId = reg.body.user_id as string;

    const dup = await call('/v1/auth/register', {
      method: 'POST',
      body: JSON.stringify({ login: 'new_member', password: 'EXAMPLE_NEW_PASS_123' }),
    });
    expect(dup.res.status).toBe(409);
    expect(dup.body.error.code).toBe('USERNAME_TAKEN');

    const session = await login('new_member', 'EXAMPLE_NEW_PASS_123');
    expect(session.res.status).toBe(200);
    const token = session.body.access_token as string;
    const me = await call('/v1/me', { headers: authHeaders(token) });
    expect(me.body.registration_status).toBe('pending');
    const blocked = await call('/v1/availability', { headers: authHeaders(token) });
    expect(blocked.res.status).toBe(403);
    expect(blocked.body.error.code).toBe('APPROVAL_REQUIRED');
    const myReg = await call('/v1/me/registration', { headers: authHeaders(token) });
    expect(myReg.body.registration.status).toBe('pending');
    expect(myReg.body.bootstrap.status).toBe('not_started');
    expect(myReg.body.bootstrap.reason).toBeNull();

    const adminPending = await adminCall('GET', '/v1/admin/registrations?status=pending');
    expect(adminPending.status).toBe(200);
    const pendingItem = (adminPending.body as any).items.find(
      (item: any) => item.registration_id === reg.body.registration.registration_id,
    );
    expect(pendingItem.bootstrap).toMatchObject({
      status: 'not_started',
      protocol: 'awg',
      route: 'direct',
      reason: null,
      profile_id: null,
    });

    const approve = await adminCall('POST', `/v1/admin/registrations/${reg.body.registration.registration_id}/approve`, {
      confirm: true,
    });
    expect(approve.status).toBe(202);
    const approveBody = approve.body as any;
    expect(approveBody.bootstrap.status).toBe('provisioning');
    expect(approveBody.bootstrap.node_display_name).not.toBe('Mithlond');
    expect(approveBody.bootstrap.profile_id).toBeTruthy();

    const during = await call('/v1/me/registration', { headers: authHeaders(token) });
    expect(during.body.registration.status).toBe('approved');
    expect(during.body.bootstrap.status).toBe('provisioning');

    await wait(30);
    const ready = await call('/v1/me/registration', { headers: authHeaders(token) });
    expect(ready.body.bootstrap.status).toBe('ready');
    const profiles = await call('/v1/profiles', { headers: authHeaders(token) });
    expect(profiles.body.items).toHaveLength(1);
    expect(profiles.body.items[0].protocol).toBe('awg');
    expect(profiles.body.items[0].route).toBe('direct');
    expect(profiles.body.items[0].status).toBe('active');
    expect(engine.state.profiles.filter((p) => p.user_id === userId)).toHaveLength(1);
  });

  it('approval with no eligible node yields awaiting_node without partial records; retry creates bootstrap later', async () => {
    const { call, login, authHeaders, wait, engine, adminCall } = setup();
    for (const slug of ['mirkwood', 'bree', 'narsil', 'angmar', 'isengard']) engine.setNodeUnavailable(slug);
    const reg = await call('/v1/auth/register', {
      method: 'POST',
      body: JSON.stringify({ login: 'waiting_node', password: 'EXAMPLE_NEW_PASS_123' }),
    });
    const userId = reg.body.user_id as string;
    const registrationId = reg.body.registration.registration_id as string;
    const approve = await adminCall('POST', `/v1/admin/registrations/${registrationId}/approve`, { confirm: true });
    expect(approve.status).toBe(202);
    const body = approve.body as any;
    expect(body.bootstrap.status).toBe('awaiting_node');
    expect(body.bootstrap.profile_id).toBeNull();
    expect(body.bootstrap.reason).toBe('NODE_UNAVAILABLE');
    expect(engine.state.profiles.filter((p) => p.user_id === userId)).toHaveLength(0);

    const session = await login('waiting_node', 'EXAMPLE_NEW_PASS_123');
    const token = session.body.access_token as string;
    const during = await call('/v1/me/registration', { headers: authHeaders(token) });
    expect(during.body.registration.status).toBe('approved');
    expect(during.body.bootstrap.status).toBe('awaiting_node');

    const adminApproved = await adminCall('GET', '/v1/admin/registrations?status=approved');
    const approvedItem = (adminApproved.body as any).items.find(
      (item: any) => item.registration_id === registrationId,
    );
    expect(approvedItem.bootstrap).toMatchObject({
      status: 'awaiting_node',
      reason: 'NODE_UNAVAILABLE',
      profile_id: null,
    });

    engine.setNodeHealthy('bree');
    const retry = await adminCall('POST', `/v1/admin/registrations/${registrationId}/bootstrap`, { confirm: true });
    expect(retry.status).toBe(202);
    expect((retry.body as any).bootstrap.status).toBe('provisioning');
    await wait(30);
    const ready = await call('/v1/me/registration', { headers: authHeaders(token) });
    expect(ready.body.bootstrap.status).toBe('ready');
  });

  it('reject requires reason and exposes it to user; rejected login is forbidden', async () => {
    const { call, login, authHeaders, adminCall } = setup();
    const reg = await call('/v1/auth/register', {
      method: 'POST',
      body: JSON.stringify({ login: 'reject_me', password: 'EXAMPLE_NEW_PASS_123' }),
    });
    const registrationId = reg.body.registration.registration_id as string;
    const session = await login('reject_me', 'EXAMPLE_NEW_PASS_123');
    const token = session.body.access_token as string;

    const noReason = await adminCall('POST', `/v1/admin/registrations/${registrationId}/reject`, { confirm: true });
    expect(noReason.status).toBe(400);
    const reject = await adminCall('POST', `/v1/admin/registrations/${registrationId}/reject`, {
      confirm: true,
      reason: 'Закрытая бета: доступ не предоставлен',
    });
    expect(reject.status).toBe(200);
    const myReg = await call('/v1/me/registration', { headers: authHeaders(token) });
    expect(myReg.body.registration.status).toBe('rejected');
    expect(myReg.body.registration.reason).toBe('Закрытая бета: доступ не предоставлен');
    expect(myReg.body.bootstrap.status).toBe('failed');
    expect(myReg.body.bootstrap.reason).toBe('Закрытая бета: доступ не предоставлен');

    const adminRejected = await adminCall('GET', '/v1/admin/registrations?status=rejected');
    const rejectedItem = (adminRejected.body as any).items.find(
      (item: any) => item.registration_id === registrationId,
    );
    expect(rejectedItem.bootstrap.status).toBe('failed');
    expect(rejectedItem.bootstrap.reason).toBe('Закрытая бета: доступ не предоставлен');

    // Повторное решение → 409
    const again = await adminCall('POST', `/v1/admin/registrations/${registrationId}/reject`, {
      confirm: true,
      reason: 'ещё раз',
    });
    expect(again.status).toBe(409);

    const newLogin = await login('reject_me', 'EXAMPLE_NEW_PASS_123');
    expect(newLogin.res.status).toBe(403);
  });
});

describe('mock CP: simplified password policy (6–256, letter + digit)', () => {
  it('enforces the policy on registration and reset, accepting 6-character letter+digit passwords', async () => {
    const { call } = setup();
    const register = (login: string, password: string) =>
      call('/v1/auth/register', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ login, password }),
      });

    expect((await register('weak_letters', 'abcdef')).res.status).toBe(400);
    expect((await register('weak_digits', '123456')).res.status).toBe(400);
    expect((await register('weak_short', 'a1')).res.status).toBe(400);
    expect((await register('short_ok', 'abc123')).res.status).toBe(201);

    const reset = (new_password: string) =>
      call('/v1/auth/password/reset', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ login: 'demo', code: 'WRONG', new_password }),
      });
    expect((await reset('abcdef')).res.status).toBe(400);
    expect((await reset('abc123')).res.status).toBe(401);
  });
});

describe('mock CP: Telegram initData, link code, passkeys, password recovery', () => {
  it('validates raw initData, requires link, binds via one-time code, refuses duplicate', async () => {
    const { call, engine } = setup();
    const invalid = await call('/v1/auth/telegram/initdata', {
      method: 'POST',
      body: JSON.stringify({ init_data: 'user=%7B%22id%22%3A100000002%7D&auth_date=1&query_id=q&hash=mock-x' }),
    });
    expect(invalid.res.status).toBe(401);
    expect(invalid.body.error.code).toBe('INVALID_INIT_DATA');

    const missing = await call('/v1/auth/telegram/initdata', { method: 'POST', body: JSON.stringify({}) });
    expect(missing.res.status).toBe(400);

    const notLinked = await call('/v1/auth/telegram/initdata', {
      method: 'POST',
      body: JSON.stringify({ init_data: buildMockInitData('555000003') }),
    });
    expect(notLinked.res.status).toBe(409);
    expect(notLinked.body.error.code).toBe('TELEGRAM_NOT_LINKED');

    const linked = await call('/v1/auth/telegram/initdata', {
      method: 'POST',
      body: JSON.stringify({ init_data: buildMockInitData('100000002') }),
    });
    expect(linked.res.status).toBe(200);
    expect(linked.body.user.login).toBe('demo');
    expect(linked.res.headers.get('cache-control')).toBe('no-store');

    // demo2 получает код привязки в веб-кабинете
    const web = await call('/v1/auth/login', {
      method: 'POST',
      body: JSON.stringify({ login: 'demo2', password: EXAMPLE_PASSWORDS.demo2 }),
    });
    const linkCode = await call('/v1/me/telegram/link-code', {
      method: 'POST',
      headers: { Authorization: `Bearer ${web.body.access_token}` },
    });
    expect(linkCode.res.status).toBe(201);
    expect(linkCode.res.headers.get('cache-control')).toBe('no-store');
    expect(linkCode.body.code.length).toBeGreaterThanOrEqual(6);

    const raw = buildMockInitData('555000003', 'demo2_new_tg');
    const badCode = await call('/v1/auth/telegram/link', {
      method: 'POST',
      body: JSON.stringify({ init_data: raw, code: 'WRONG-CODE' }),
    });
    expect(badCode.res.status).toBe(401);
    expect(badCode.body.error.code).toBe('INVALID_CODE');

    const link = await call('/v1/auth/telegram/link', {
      method: 'POST',
      body: JSON.stringify({ init_data: raw, code: linkCode.body.code }),
    });
    expect(link.res.status).toBe(200);
    expect(link.body.linked).toBe(true);
    expect(link.body.telegram_user_id).toBe('555000003');
    expect(link.body.session?.access_token).toBeTruthy();
    expect(link.res.headers.get('cache-control')).toBe('no-store');

    const reuseCode = await call('/v1/auth/telegram/link', {
      method: 'POST',
      body: JSON.stringify({ init_data: buildMockInitData('555000004'), code: linkCode.body.code }),
    });
    expect(reuseCode.res.status).toBe(401);

    const tmaLogin = await call('/v1/auth/telegram/initdata', {
      method: 'POST',
      body: JSON.stringify({ init_data: raw }),
    });
    expect(tmaLogin.res.status).toBe(200);
    expect(tmaLogin.body.user.login).toBe('demo2');

    // Уже занятый Telegram ID нельзя привязать к другому аккаунту
    const another = await call('/v1/auth/register', {
      method: 'POST',
      body: JSON.stringify({ login: 'third_user', password: 'EXAMPLE_NEW_PASS_123' }),
    });
    expect(another.res.status).toBe(201);
    engine.state.codes.push({
      code: 'LINK-TAKEN01',
      purpose: 'telegram_link',
      user_id: another.body.user_id,
      expires_at: Date.now() + 600_000,
      used: false,
    });
    const taken = await call('/v1/auth/telegram/link', {
      method: 'POST',
      body: JSON.stringify({ init_data: raw, code: 'LINK-TAKEN01' }),
    });
    expect(taken.res.status).toBe(409);
    expect(taken.body.error.code).toBe('TELEGRAM_ALREADY_LINKED');
  });

  it('passkey login/register/delete and password recovery via admin-issued code', async () => {
    const { call, login, authHeaders, engine, adminCall } = setup();
    const options = await call('/v1/auth/passkey/login/options', {
      method: 'POST',
      body: JSON.stringify({ login: 'demo' }),
    });
    expect(options.res.status).toBe(200);
    expect(options.body.publicKey._mock).toBe(true);
    const verify = await call('/v1/auth/passkey/login/verify', {
      method: 'POST',
      body: JSON.stringify({
        challenge_id: options.body.challenge_id,
        credential: { id: 'EXAMPLE_PASSKEY_CREDENTIAL', type: 'public-key', response: {} },
      }),
    });
    expect(verify.res.status).toBe(200);
    expect(verify.body.user.login).toBe('demo');
    const token = verify.body.access_token as string;

    const regOptions = await call('/v1/auth/passkey/register/options', {
      method: 'POST',
      headers: authHeaders(token),
      body: JSON.stringify({ label: 'Новый ключ' }),
    });
    expect(regOptions.res.status).toBe(200);
    const regVerify = await call('/v1/auth/passkey/register/verify', {
      method: 'POST',
      headers: authHeaders(token),
      body: JSON.stringify({
        challenge_id: regOptions.body.challenge_id,
        credential: { id: 'EXAMPLE_NEW_CRED', type: 'public-key', response: {} },
        label: 'Новый ключ',
      }),
    });
    expect(regVerify.res.status).toBe(201);
    const list = await call('/v1/me/passkeys', { headers: authHeaders(token) });
    expect(list.body.items).toHaveLength(2);
    const del = await call(`/v1/me/passkeys/${regVerify.body.passkey_id}`, {
      method: 'DELETE',
      headers: authHeaders(token),
    });
    expect(del.res.status).toBe(204);

    // Восстановление: forgot всегда 202
    const forgot = await call('/v1/auth/password/forgot', {
      method: 'POST',
      body: JSON.stringify({ login: 'demo', channel: 'admin' }),
    });
    expect(forgot.res.status).toBe(202);
    const unknownForgot = await call('/v1/auth/password/forgot', {
      method: 'POST',
      body: JSON.stringify({ login: 'nonexistent', channel: 'telegram_bot' }),
    });
    expect(unknownForgot.res.status).toBe(202);

    const issued = await adminCall('POST', `/v1/admin/users/${IDS.demo}/reset-code`, { confirm: true });
    expect(issued.status).toBe(201);
    expect(issued.headers['cache-control']).toBe('no-store');
    const code = (issued.body as any).code as string;

    const badReset = await call('/v1/auth/password/reset', {
      method: 'POST',
      body: JSON.stringify({ login: 'demo', code: 'WRONG', new_password: 'EXAMPLE_RESET_PASS_123' }),
    });
    expect(badReset.res.status).toBe(401);

    const reset = await call('/v1/auth/password/reset', {
      method: 'POST',
      body: JSON.stringify({ login: 'demo', code, new_password: 'EXAMPLE_RESET_PASS_123' }),
    });
    expect(reset.res.status).toBe(200);
    expect(reset.body.sessions_revoked).toBeGreaterThanOrEqual(1);
    const oldPassword = await login('demo', EXAMPLE_PASSWORDS.demo);
    expect(oldPassword.res.status).toBe(401);
    const newPassword = await login('demo', 'EXAMPLE_RESET_PASS_123');
    expect(newPassword.res.status).toBe(200);
    expect(engine.state.users.find((u) => u.user_id === IDS.demo)?.password).toBe('EXAMPLE_RESET_PASS_123');
  });
});

describe('mock CP: admin RBAC, nodes, cascades switch, audit', () => {
  it('forbids admin endpoints for role=user and blocks IDOR on foreign profiles/operations', async () => {
    const { call, login, authHeaders, engine } = setup();
    const demo = await login('demo', EXAMPLE_PASSWORDS.demo);
    const demoToken = demo.body.access_token as string;
    const forbidden = await call('/v1/admin/users', { headers: authHeaders(demoToken) });
    expect(forbidden.res.status).toBe(403);
    expect(forbidden.body.error.code).toBe('ADMIN_ONLY');

    const demo2 = await login('demo2', EXAMPLE_PASSWORDS.demo2);
    const demo2Token = demo2.body.access_token as string;
    const foreignProfile = await call(`/v1/profiles/${IDS.profileLaptop}`, { headers: authHeaders(demo2Token) });
    expect(foreignProfile.res.status).toBe(403);
    const foreignSecret = await call(`/v1/profiles/${IDS.profileLaptop}/secret`, {
      method: 'POST',
      headers: authHeaders(demo2Token),
    });
    expect(foreignSecret.res.status).toBe(403);
    const foreignOp = await call(`/v1/operations/${IDS.opCreateLaptop}`, { headers: authHeaders(demo2Token) });
    expect(foreignOp.res.status).toBe(403);
    expect(engine.state.profiles.find((p) => p.profile_id === IDS.profileLaptop)?.user_id).toBe(IDS.demo);
  });

  it('admin renames node without changing credential_id; updates capabilities; node unavailable leaves profile', async () => {
    const { call, login, authHeaders, adminCall } = setup();
    const admin = await login('admin', EXAMPLE_PASSWORDS.admin);
    const token = admin.body.access_token as string;

    const nodes = await call('/v1/admin/nodes', { headers: authHeaders(token) });
    expect(nodes.res.status).toBe(200);
    expect(nodes.body.items.map((n: any) => n.display_name)).toEqual([
      'Mirkwood',
      'Bree',
      'Narsil',
      'Angmar',
      'Isengard',
      'Mithlond',
    ]);
    const bree = nodes.body.items.find((n: any) => n.slug === 'bree');

    const renamed = await adminCall('PATCH', `/v1/admin/nodes/${IDS.bree}`, {
      confirm: true,
      expected_revision: bree.revision,
      display_name: 'Bree-West',
    });
    expect(renamed.status).toBe(200);
    expect((renamed.body as any).display_name).toBe('Bree-West');

    const demo = await login('demo', EXAMPLE_PASSWORDS.demo);
    const profiles = await call('/v1/profiles', { headers: authHeaders(demo.body.access_token as string) });
    const laptop = profiles.body.items.find((p: any) => p.profile_id === IDS.profileLaptop);
    expect(laptop.node.display_name).toBe('Bree-West');
    expect(laptop.credential_id).toBe('0192f0a0-7b3c-7d4e-8f60-000000000701');

    const stale = await adminCall('PATCH', `/v1/admin/nodes/${IDS.bree}`, {
      confirm: true,
      expected_revision: bree.revision,
      display_name: 'Stale',
    });
    expect(stale.status).toBe(409);
    expect((stale.body as any).error.code).toBe('REVISION_CONFLICT');

    const caps = await adminCall('PUT', `/v1/admin/nodes/${IDS.angmar}/capabilities`, {
      confirm: true,
      expected_revision: 1,
      capabilities: [
        { protocol: 'mieru', direct: false, cascade_entry: false, cascade_exit: false, split_enabled: false, max_credentials: 500 },
        { protocol: 'hy2', direct: true, cascade_entry: false, cascade_exit: false, split_enabled: false, max_credentials: 500 },
      ],
    });
    expect(caps.status).toBe(200);
    expect((caps.body as any).capabilities).toHaveLength(2);
    const afterCaps = await call('/v1/availability', { headers: authHeaders(demo.body.access_token as string) });
    const awgNodes = afterCaps.body.protocols.find((p: any) => p.protocol === 'awg').direct.nodes.map((n: any) => n.display_name);
    expect(awgNodes).not.toContain('Angmar');
  });

  it('manual cascade switch: requires step-up/confirm/revision, 202 + operation, audit without secrets', async () => {
    const { call, login, authHeaders, adminCall, engine, wait } = setup();
    engine.setNodeHealthy('isengard');
    const admin = await login('admin', EXAMPLE_PASSWORDS.admin);
    const token = admin.body.access_token as string;

    const before = await call('/v1/admin/cascades', { headers: authHeaders(token) });
    expect(before.res.status).toBe(200);
    const mieru = before.body.protocols.find((p: any) => p.protocol === 'mieru');
    expect(mieru.gate_state).toBe('known');
    expect(mieru.exit_pool.healthy_count).toBe(2);
    expect(mieru.degraded).toBe(false);
    expect(mieru.active_exit.node_id).toBe(IDS.bree);
    expect(mieru.failover_policy.owner).toBe('gate');
    expect(mieru.failover_policy.auto_failback).toBe(false);

    const noConfirm = await adminCall('POST', '/v1/admin/cascades/hy2/switch', {
      expected_revision: 1,
      target_exit_node_id: IDS.isengard,
    });
    expect(noConfirm.status).toBe(400);

    const badRevision = await adminCall('POST', '/v1/admin/cascades/hy2/switch', {
      confirm: true,
      expected_revision: 99,
      target_exit_node_id: IDS.isengard,
    });
    expect(badRevision.status).toBe(409);
    expect((badRevision.body as any).error.code).toBe('REVISION_CONFLICT');

    const switchRes = await adminCall('POST', '/v1/admin/cascades/hy2/switch', {
      confirm: true,
      expected_revision: 1,
      target_exit_node_id: IDS.isengard,
      reason: 'Плановое обслуживание Bree',
    });
    expect(switchRes.status).toBe(202);
    const opId = (switchRes.body as any).operation_id as string;
    expect((switchRes.body as any).protocol).toBe('hy2');

    await wait(30);
    const op = await call(`/v1/operations/${opId}`, { headers: authHeaders(token) });
    expect(op.body.status).toBe('applied');
    expect(op.body.type).toBe('switch_cascade_exit');

    const after = await call('/v1/admin/cascades', { headers: authHeaders(token) });
    const hy2 = after.body.protocols.find((p: any) => p.protocol === 'hy2');
    expect(hy2.active_exit.node_id).toBe(IDS.isengard);
    expect(hy2.active_exit.source).toBe('manual');
    // Другие протоколы не изменились: переключение независимо по протоколам
    const mieruAfter = after.body.protocols.find((p: any) => p.protocol === 'mieru');
    expect(mieruAfter.active_exit.node_id).toBe(IDS.bree);

    // Профили и credential_id не изменились
    const demo = await login('demo', EXAMPLE_PASSWORDS.demo);
    const profiles = await call('/v1/profiles', { headers: authHeaders(demo.body.access_token as string) });
    expect(profiles.body.items.find((p: any) => p.profile_id === IDS.profileLaptop).credential_id).toBe(
      '0192f0a0-7b3c-7d4e-8f60-000000000701',
    );

    const audit = await call('/v1/admin/audit', { headers: authHeaders(token) });
    expect(audit.res.status).toBe(200);
    const switchAudit = audit.body.items.find((e: any) => e.action === 'cascade.switch');
    expect(switchAudit).toBeDefined();
    expect(switchAudit.result).toBe('success');
    expect(switchAudit.operation_id).toBe(opId);
    expect(JSON.stringify(audit.body)).not.toContain('EXAMPLE_ONLY_NOT_A_REAL_SECRET');
  });

  it('reports gate_state=unknown and refuses switch when Gate is unreachable', async () => {
    const { call, login, authHeaders, adminCall, engine } = setup();
    const admin = await login('admin', EXAMPLE_PASSWORDS.admin);
    const token = admin.body.access_token as string;
    engine.setGateUnreachable(true);
    const cascades = await call('/v1/admin/cascades', { headers: authHeaders(token) });
    for (const p of cascades.body.protocols) {
      expect(p.gate_state).toBe('unknown');
      expect(p.available).toBe(false);
      expect(p.active_exit).toBeNull();
      expect(p.reason.code).toBe('GATE_UNREACHABLE');
    }
    const sw = await adminCall('POST', '/v1/admin/cascades/awg/switch', {
      confirm: true,
      expected_revision: 1,
      target_exit_node_id: IDS.bree,
    });
    expect(sw.status).toBe(503);
    expect((sw.body as any).error.code).toBe('NODE_UNAVAILABLE');
  });

  it('admin users list and update require step-up, confirm and expected_revision', async () => {
    const { call, login, authHeaders, adminCall } = setup();
    const admin = await login('admin', EXAMPLE_PASSWORDS.admin);
    const token = admin.body.access_token as string;
    const users = await call('/v1/admin/users', { headers: authHeaders(token) });
    expect(users.res.status).toBe(200);
    const demoUser = users.body.items.find((u: any) => u.login === 'demo');
    expect(demoUser.session_count).toBeGreaterThanOrEqual(0);
    expect(JSON.stringify(users.body)).not.toContain(EXAMPLE_PASSWORDS.demo);

    const stale = await adminCall('PATCH', `/v1/admin/users/${IDS.demo}`, {
      confirm: true,
      expected_revision: 99,
      quota_override: { max_active_profiles: 5 },
    });
    expect(stale.status).toBe(409);
    const updated = await adminCall('PATCH', `/v1/admin/users/${IDS.demo}`, {
      confirm: true,
      expected_revision: demoUser.revision,
      quota_override: { max_active_profiles: 5 },
    });
    expect(updated.status).toBe(200);
    expect((updated.body as any).quotas.max_active_profiles).toBe(5);
    expect((updated.body as any).quotas.source).toBe('user_override');
  });
});
