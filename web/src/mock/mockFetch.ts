import type { MockControlPlane, MockRequest, MockResponse } from './engine';

export interface CookieEntry {
  value: string;
  httpOnly: boolean;
  path: string;
}

export interface MockFetchHandle {
  fetch: typeof fetch;
  calls: Array<{ method: string; path: string; headers: Record<string, string>; body?: string }>;
  jar: Map<string, CookieEntry>;
  clearCookies: () => void;
}

function parseSetCookie(header: string): { name: string; entry: CookieEntry; expired: boolean } | null {
  const parts = header.split(';').map((p) => p.trim());
  const [nameValue, ...attrs] = parts;
  if (!nameValue) return null;
  const eq = nameValue.indexOf('=');
  if (eq < 0) return null;
  const name = nameValue.slice(0, eq).trim();
  const value = nameValue.slice(eq + 1).trim();
  let httpOnly = false;
  let path = '/';
  let expired = value === '';
  for (const attr of attrs) {
    const lower = attr.toLowerCase();
    if (lower === 'httponly') httpOnly = true;
    if (lower.startsWith('path=')) path = attr.slice(5).trim();
    if (lower === 'max-age=0') expired = true;
  }
  return { name, entry: { value, httpOnly, path }, expired };
}

function headersToRecord(headers: HeadersInit | undefined): Record<string, string> {
  const out: Record<string, string> = {};
  if (!headers) return out;
  if (typeof Headers !== 'undefined' && headers instanceof Headers) {
    headers.forEach((value, key) => {
      out[key.toLowerCase()] = value;
    });
  } else if (Array.isArray(headers)) {
    for (const [key, value] of headers) out[key.toLowerCase()] = value;
  } else {
    for (const [key, value] of Object.entries(headers)) out[key.toLowerCase()] = String(value);
  }
  return out;
}

function toResponse(res: MockResponse): Response {
  const headers = new Headers();
  for (const [key, value] of Object.entries(res.headers)) {
    if (Array.isArray(value)) {
      for (const v of value) headers.append(key, v);
    } else {
      headers.set(key, value);
    }
  }
  if (res.status === 204 || res.body === undefined) {
    return new Response(null, { status: res.status, headers });
  }
  return new Response(JSON.stringify(res.body), { status: res.status, headers });
}

/**
 * fetch-совместимая оболочка над MockControlPlane с собственным cookie jar.
 * Нужна для Vitest/RTL: HttpOnly refresh cookie хранится только в jar и не попадает
 * в document.cookie; не-HttpOnly avari_csrf дублируется в document.cookie, как в браузере.
 * В dev/preview тот же engine обслуживается Vite-плагином как настоящий HTTP mock-сервер.
 */
export function createMockFetch(
  engine: MockControlPlane,
  options: { origin?: string; exposeDocumentCookies?: boolean } = {},
): MockFetchHandle {
  const origin = options.origin ?? 'http://localhost:5173';
  const jar = new Map<string, CookieEntry>();
  const calls: MockFetchHandle['calls'] = [];

  const syncDocumentCookies = () => {
    if (!options.exposeDocumentCookies || typeof document === 'undefined') return;
    const csrf = jar.get('avari_csrf');
    // В jsdom document.cookie доступен на текущем origin (http://localhost:3000).
    document.cookie = csrf
      ? `avari_csrf=${csrf.value}; Path=/`
      : 'avari_csrf=; Path=/; Max-Age=0';
  };

  const fetchImpl = async (input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
    const rawUrl = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
    const url = new URL(rawUrl, origin);
    const method = (init?.method ?? (typeof input === 'object' && 'method' in input ? input.method : 'GET')).toUpperCase();
    const headers = headersToRecord(init?.headers);

    // Браузер автоматически отправляет Origin на небезопасные методы.
    if (!headers.origin && method !== 'GET' && method !== 'HEAD') {
      headers.origin = origin;
    }
    const cookiePairs: string[] = [];
    for (const [name, entry] of jar.entries()) {
      if (entry.httpOnly) {
        // HttpOnly refresh cookie уходит только на Path=/v1/auth.
        if (url.pathname.startsWith(entry.path)) cookiePairs.push(`${name}=${entry.value}`);
      } else {
        cookiePairs.push(`${name}=${entry.value}`);
      }
    }
    if (cookiePairs.length > 0) headers.cookie = cookiePairs.join('; ');

    let body: unknown = init?.body ?? undefined;
    if (typeof body === 'string') {
      try {
        body = JSON.parse(body) as unknown;
      } catch {
        // оставляем строку
      }
    }
    const mockRequest: MockRequest = {
      method,
      path: `${url.pathname}${url.search}`,
      headers,
      body,
    };
    calls.push({
      method,
      path: `${url.pathname}${url.search}`,
      headers: { ...headers },
      ...(typeof init?.body === 'string' ? { body: init.body } : {}),
    });
    const res = engine.handle(mockRequest);
    const setCookies = res.headers['Set-Cookie'];
    if (setCookies) {
      const list = Array.isArray(setCookies) ? setCookies : [setCookies];
      for (const header of list) {
        const parsed = parseSetCookie(header);
        if (!parsed) continue;
        if (parsed.expired) jar.delete(parsed.name);
        else jar.set(parsed.name, parsed.entry);
      }
      syncDocumentCookies();
    }
    return toResponse(res);
  };

  return {
    fetch: fetchImpl as typeof fetch,
    calls,
    jar,
    clearCookies: () => {
      jar.clear();
      syncDocumentCookies();
    },
  };
}
