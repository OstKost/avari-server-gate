import { render } from '@testing-library/react';
import type { ReactElement } from 'react';
import { App } from '../src/App';
import { AuthProvider } from '../src/auth/AuthContext';
import { RouterProvider } from '../src/lib/router';
import { MockControlPlane, type MockEngineOptions, type MockRequest, type MockResponse } from '../src/mock/engine';
import { createMockFetch, type MockFetchHandle } from '../src/mock/mockFetch';
import { EXAMPLE_PASSWORDS, IDS } from '../src/mock/fixtures';

export const ORIGIN = 'http://localhost:5173';

export interface Harness {
  engine: MockControlPlane;
  mockFetch: MockFetchHandle;
  renderApp: (path?: string) => ReturnType<typeof render>;
  seedLogin: (login: string, password: string) => Promise<string>;
  adminCall: <T = unknown>(method: string, path: string, body?: unknown) => Promise<{ status: number; body: T; headers: Record<string, string> }>;
  adminToken: () => Promise<string>;
}

/** Создаёт mock CP + fetch-адаптер с cookie jar и рендерит приложение. */
export function setupHarness(options: MockEngineOptions = {}): Harness {
  const engine = new MockControlPlane({ applyDelayMs: 50, ...options });
  const mockFetch = createMockFetch(engine, { origin: ORIGIN, exposeDocumentCookies: true });

  const renderApp = (path = '/start') => {
    window.history.pushState({}, '', path);
    return render(
      <RouterProvider>
        <AuthProvider fetchImpl={mockFetch.fetch}>
          <App />
        </AuthProvider>
      </RouterProvider>,
    );
  };

  const seedLogin = async (login: string, password: string): Promise<string> => {
    const res = await mockFetch.fetch('/v1/auth/login', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ login, password }),
    });
    if (!res.ok) throw new Error(`seedLogin failed: ${res.status}`);
    const data = (await res.json()) as { access_token: string };
    return data.access_token;
  };

  /** Прямой вызов mock CP в обход cookie jar текущего пользователя (для действий админа в тестах). */
  const directCall = (method: string, path: string, headers: Record<string, string>, body?: unknown): MockResponse =>
    engine.handle({
      method,
      path,
      headers: { origin: ORIGIN, ...headers },
      body,
    } satisfies MockRequest);

  let cachedAdminToken: string | null = null;
  const adminToken = async (): Promise<string> => {
    if (cachedAdminToken) return cachedAdminToken;
    const res = directCall('POST', '/v1/auth/login', {}, { login: 'admin', password: EXAMPLE_PASSWORDS.admin });
    const data = res.body as { access_token: string };
    cachedAdminToken = data.access_token;
    return cachedAdminToken;
  };

  const adminCall = async <T = unknown>(method: string, path: string, body?: unknown) => {
    const token = await adminToken();
    const res = directCall(
      method,
      path,
      {
        authorization: `Bearer ${token}`,
        'idempotency-key': `test-${engine.state.sequence++}-admin-key`,
        'content-type': 'application/json',
      },
      body,
    );
    const headers: Record<string, string> = {};
    for (const [k, v] of Object.entries(res.headers)) {
      headers[k.toLowerCase()] = Array.isArray(v) ? v.join(', ') : v;
    }
    return { status: res.status, body: res.body as T, headers };
  };

  return { engine, mockFetch, renderApp, seedLogin, adminCall, adminToken };
}

export function renderWithProviders(ui: ReactElement, mockFetch: typeof fetch) {
  return render(
    <RouterProvider>
      <AuthProvider fetchImpl={mockFetch}>
        {ui}
      </AuthProvider>
    </RouterProvider>,
  );
}

export { IDS, EXAMPLE_PASSWORDS };
