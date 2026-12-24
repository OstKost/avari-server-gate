import { ApiError, parseErrorResponse, parseRetryAfter } from './errors';
import type { ErrorCode, ErrorResponse, SessionResponse } from './types';

export interface RequestOptions {
  method?: 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE';
  body?: unknown;
  query?: Record<string, string | number | undefined | null>;
  /** Добавлять Authorization: Bearer <access>. По умолчанию true. */
  auth?: boolean;
  /** Добавлять X-CSRF-Token (cookie-эндпоинты refresh/logout). */
  csrf?: boolean;
  /** Добавлять Idempotency-Key (генерируется один раз на логический запрос). */
  idempotency?: boolean;
  headers?: Record<string, string>;
  signal?: AbortSignal;
}

export interface HttpResponse<T> {
  status: number;
  data: T;
  headers: Headers;
  cacheControl: string | null;
}

export interface HttpClientOptions {
  baseUrl?: string;
  fetchImpl?: typeof fetch;
  getAccessToken: () => string | null;
  getCsrfToken: () => string | null;
  onRefresh: (session: SessionResponse) => void;
  onSessionExpired?: () => void;
  generateIdempotencyKey?: () => string;
}

const NO_REFRESH_PATHS = [
  '/v1/auth/login',
  '/v1/auth/register',
  '/v1/auth/refresh',
  '/v1/auth/logout',
  '/v1/auth/telegram/initdata',
  '/v1/auth/telegram/link',
  '/v1/auth/passkey/login/',
  '/v1/auth/passkey/register/',
  '/v1/auth/password/',
];

function defaultIdempotencyKey(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID();
  }
  return `idem-${Date.now()}-${Math.random().toString(16).slice(2)}`;
}

function buildUrl(baseUrl: string, path: string, query?: RequestOptions['query']): string {
  const base = baseUrl.replace(/\/$/, '');
  const url = `${base}${path}`;
  if (!query) return url;
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(query)) {
    if (value === undefined || value === null || value === '') continue;
    params.set(key, String(value));
  }
  const qs = params.toString();
  return qs ? `${url}?${qs}` : url;
}

async function readBody(res: Response): Promise<unknown> {
  if (res.status === 204) return undefined;
  const text = await res.text();
  if (!text) return undefined;
  const contentType = res.headers.get('content-type') ?? '';
  if (contentType.includes('json')) {
    try {
      return JSON.parse(text) as unknown;
    } catch {
      return text;
    }
  }
  return text;
}

/**
 * Тонкая обёртка над fetch для Control Plane API.
 *
 * - access JWT передаётся только в `Authorization: Bearer` и живёт в памяти вызывающего кода;
 * - refresh идёт через HttpOnly cookie (`credentials: include`) + `X-CSRF-Token`;
 * - при 401 выполняется один single-flight refresh и повтор исходного запроса;
 * - мутации получают `Idempotency-Key`;
 * - 429 несёт `Retry-After`, ошибки парсятся в единый `ErrorResponse`.
 * Секреты и токены не логируются.
 */
export class HttpClient {
  private readonly baseUrl: string;
  private readonly fetchImpl: typeof fetch;
  private readonly getAccessToken: () => string | null;
  private readonly getCsrfToken: () => string | null;
  private readonly onRefresh: (session: SessionResponse) => void;
  private readonly onSessionExpired?: () => void;
  private readonly generateIdempotencyKey: () => string;
  private refreshPromise: Promise<SessionResponse> | null = null;

  constructor(options: HttpClientOptions) {
    this.baseUrl = options.baseUrl ?? '';
    this.fetchImpl = options.fetchImpl ?? ((input, init) => globalThis.fetch(input, init));
    this.getAccessToken = options.getAccessToken;
    this.getCsrfToken = options.getCsrfToken;
    this.onRefresh = options.onRefresh;
    this.onSessionExpired = options.onSessionExpired;
    this.generateIdempotencyKey = options.generateIdempotencyKey ?? defaultIdempotencyKey;
  }

  /** Публичный single-flight refresh (используется при восстановлении сессии после перезагрузки). */
  refreshSession(): Promise<SessionResponse> {
    if (!this.refreshPromise) {
      this.refreshPromise = this.performRefresh().finally(() => {
        this.refreshPromise = null;
      });
    }
    return this.refreshPromise;
  }

  private async performRefresh(): Promise<SessionResponse> {
    const headers: Record<string, string> = { Accept: 'application/json' };
    const csrf = this.getCsrfToken();
    if (csrf) headers['X-CSRF-Token'] = csrf;
    let res: Response;
    try {
      res = await this.fetchImpl(buildUrl(this.baseUrl, '/v1/auth/refresh'), {
        method: 'POST',
        headers,
        credentials: 'include',
      });
    } catch {
      throw new ApiError({
        status: 0,
        code: 'NETWORK_ERROR',
        message: 'Network error during session refresh',
      });
    }
    if (!res.ok) throw await this.toApiError(res);
    const session = (await readBody(res)) as SessionResponse;
    this.onRefresh(session);
    return session;
  }

  private async toApiError(res: Response): Promise<ApiError> {
    let body: unknown;
    try {
      body = await readBody(res);
    } catch {
      body = undefined;
    }
    const parsed: ErrorResponse['error'] | null = parseErrorResponse(body);
    const retryAfter = parseRetryAfter(res.headers.get('retry-after'));
    if (parsed) {
      return new ApiError({
        status: res.status,
        code: parsed.code,
        message: parsed.message,
        requestId: parsed.request_id || res.headers.get('x-request-id') || undefined,
        details: parsed.details,
        retryAfter,
      });
    }
    const code: ErrorCode | 'UNKNOWN' =
      res.status === 429 ? 'RATE_LIMITED' : res.status === 401 ? 'UNAUTHENTICATED' : 'UNKNOWN';
    return new ApiError({
      status: res.status,
      code,
      message: `HTTP ${res.status}`,
      requestId: res.headers.get('x-request-id') ?? undefined,
      retryAfter,
    });
  }

  async request<T>(path: string, options: RequestOptions = {}): Promise<HttpResponse<T>> {
    const method = options.method ?? 'GET';
    const auth = options.auth ?? true;
    const url = buildUrl(this.baseUrl, path, options.query);
    const idempotencyKey = options.idempotency ? this.generateIdempotencyKey() : null;
    let refreshed = false;

    for (;;) {
      const headers: Record<string, string> = {
        Accept: 'application/json',
        ...options.headers,
      };
      if (options.body !== undefined) headers['Content-Type'] = 'application/json';
      if (auth) {
        const token = this.getAccessToken();
        if (token) headers.Authorization = `Bearer ${token}`;
      }
      if (options.csrf) {
        const csrf = this.getCsrfToken();
        if (csrf) headers['X-CSRF-Token'] = csrf;
      }
      if (idempotencyKey) headers['Idempotency-Key'] = idempotencyKey;

      const init: RequestInit = {
        method,
        headers,
        credentials: 'include',
        signal: options.signal,
      };
      if (options.body !== undefined) init.body = JSON.stringify(options.body);

      let res: Response;
      try {
        res = await this.fetchImpl(url, init);
      } catch {
        throw new ApiError({
          status: 0,
          code: 'NETWORK_ERROR',
          message: 'Network request failed',
        });
      }

      if (res.status === 401 && auth && !refreshed && !NO_REFRESH_PATHS.some((p) => path.startsWith(p))) {
        // 401 из-за неверного пароля/кода в step-up или другом защищённом действии не лечится refresh.
        const peek = await this.toApiError(res.clone());
        if (peek.code === 'INVALID_CREDENTIALS' || peek.code === 'INVALID_INIT_DATA' || peek.code === 'INVALID_CODE') {
          throw peek;
        }
        refreshed = true;
        try {
          await this.refreshSession();
          continue;
        } catch (refreshError) {
          if (refreshError instanceof ApiError && (refreshError.status === 401 || refreshError.status === 403)) {
            this.onSessionExpired?.();
            throw new ApiError({
              status: 401,
              code: 'SESSION_EXPIRED',
              message: 'Session expired',
            });
          }
          if (refreshError instanceof ApiError && refreshError.status === 429) {
            // Сессию не сбрасываем: сервер просит подождать.
            throw refreshError;
          }
          throw refreshError;
        }
      }

      if (!res.ok) throw await this.toApiError(res);

      const data = (await readBody(res)) as T;
      return {
        status: res.status,
        data,
        headers: res.headers,
        cacheControl: res.headers.get('cache-control'),
      };
    }
  }
}
