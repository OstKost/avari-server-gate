import type { IncomingMessage, ServerResponse } from 'node:http';
import type { Plugin } from 'vite';
import { MockControlPlane, type MockRequest, type MockResponse } from '../src/mock/engine';

function normalizeHeaders(headers: IncomingMessage['headers']): Record<string, string | string[] | undefined> {
  const out: Record<string, string | string[] | undefined> = {};
  for (const [key, value] of Object.entries(headers)) out[key.toLowerCase()] = value;
  return out;
}

async function readBody(req: IncomingMessage): Promise<unknown> {
  const method = (req.method ?? 'GET').toUpperCase();
  if (method === 'GET' || method === 'HEAD') return undefined;
  const chunks: Buffer[] = [];
  for await (const chunk of req) chunks.push(typeof chunk === 'string' ? Buffer.from(chunk) : (chunk as Buffer));
  if (chunks.length === 0) return undefined;
  const text = Buffer.concat(chunks).toString('utf8');
  if (!text.trim()) return undefined;
  const contentType = String(req.headers['content-type'] ?? '');
  if (contentType.includes('json') || text.trim().startsWith('{') || text.trim().startsWith('[')) {
    try {
      return JSON.parse(text) as unknown;
    } catch {
      return undefined;
    }
  }
  return text;
}

function writeMockResponse(res: ServerResponse, response: MockResponse): void {
  res.statusCode = response.status;
  for (const [key, value] of Object.entries(response.headers)) {
    res.setHeader(key, value);
  }
  if (response.status === 204 || response.body === undefined) {
    res.end();
    return;
  }
  res.setHeader('Content-Type', response.headers['Content-Type'] ?? 'application/json; charset=utf-8');
  res.end(JSON.stringify(response.body));
}

export function handleScenario(engine: MockControlPlane, method: string, body: unknown): { status: number; body: unknown } {
  if (method === 'GET') return { status: 200, body: engine.describe() };
  if (method !== 'POST' || typeof body !== 'object' || body === null) {
    return { status: 400, body: { error: 'POST JSON {action, ...} expected' } };
  }
  const b = body as Record<string, unknown>;
  try {
    switch (b.action) {
      case 'node_unavailable':
        engine.setNodeUnavailable(String(b.node));
        break;
      case 'node_healthy':
        engine.setNodeHealthy(String(b.node));
        break;
      case 'node_enabled':
        engine.setNodeEnabled(String(b.node), Boolean(b.enabled));
        break;
      case 'gate_unreachable':
        engine.setGateUnreachable(Boolean(b.unreachable ?? true));
        break;
      case 'egress_health':
        engine.setEgressHealth(String(b.node), b.state as 'healthy' | 'unhealthy' | 'unknown');
        break;
      case 'node_capacity':
        engine.setNodeCapacity(String(b.node), b.protocol as 'mieru' | 'hy2' | 'awg', Number(b.current), b.max === undefined ? undefined : Number(b.max));
        break;
      case 'fail_next':
        engine.failNext(
          b.target as 'secret' | 'login' | 'refresh' | 'create_profile' | 'availability' | 'telegram',
          {
            status: Number(b.status ?? 429),
            code: (b.code as 'RATE_LIMITED') ?? 'RATE_LIMITED',
            message: typeof b.message === 'string' ? b.message : undefined,
            retryAfter: b.retryAfter === undefined ? undefined : Number(b.retryAfter),
          },
        );
        break;
      default:
        return { status: 400, body: { error: `Unknown action: ${String(b.action)}` } };
    }
  } catch (err) {
    return { status: 400, body: { error: err instanceof Error ? err.message : 'scenario failed' } };
  }
  return { status: 200, body: engine.describe() };
}

function isMockPath(pathname: string): boolean {
  return (
    pathname === '/healthz' ||
    pathname === '/readyz' ||
    pathname.startsWith('/v1/') ||
    pathname.startsWith('/__mock__/')
  );
}

export function createMockMiddleware(engine: MockControlPlane) {
  return async (req: IncomingMessage, res: ServerResponse, next: () => void): Promise<void> => {
    const rawUrl = req.url ?? '/';
    const url = new URL(rawUrl, 'http://mock.local');
    if (!isMockPath(url.pathname)) {
      next();
      return;
    }
    const method = (req.method ?? 'GET').toUpperCase();
    const body = await readBody(req);
    if (url.pathname.startsWith('/__mock__/scenario')) {
      const result = handleScenario(engine, method, body);
      res.statusCode = result.status;
      res.setHeader('Content-Type', 'application/json; charset=utf-8');
      res.setHeader('Cache-Control', 'no-store');
      res.end(JSON.stringify(result.body));
      return;
    }
    const mockReq: MockRequest = {
      method,
      path: rawUrl,
      headers: normalizeHeaders(req.headers),
      body,
    };
    writeMockResponse(res, engine.handle(mockReq));
  };
}

/**
 * Vite-плагин: поднимает mock Control Plane на том же origin в `vite` (dev) и `vite preview`.
 * Прод-сборка этот плагин не обслуживает: статика ожидает реальный CP на https://cp.avari.dev.
 */
export function mockControlPlanePlugin(options: { engine?: MockControlPlane } = {}): Plugin {
  const engine = options.engine ?? new MockControlPlane();
  const middleware = createMockMiddleware(engine);
  (globalThis as Record<string, unknown>).__AVARI_MOCK_CP__ = engine;
  return {
    name: 'avari-mock-control-plane',
    configureServer(server) {
      server.middlewares.use((req, res, next) => {
        void middleware(req, res, next);
      });
    },
    configurePreviewServer(server) {
      server.middlewares.use((req, res, next) => {
        void middleware(req, res, next);
      });
    },
  };
}
