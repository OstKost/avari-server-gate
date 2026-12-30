import type {
  ActiveExit,
  AdminUser,
  AuditEvent,
  AvailabilityReason,
  AvailabilityResponse,
  AWGEntrySplitView,
  AWGSplitStatus,
  BootstrapProvisioning,
  CascadeAvailability,
  CascadeMode,
  CascadeProtocolView,
  DirectAvailability,
  ExitPoolState,
  ExitState,
  ErrorCode,
  DiagnosticsStatusResponse,
  HealthRecheck,
  NodeHealthSummary,
  NodeHealthResponse,
  Node,
  NodeCapability,
  NodeDiagnostic,
  NodeDisplay,
  ProbeCheck,
  Operation,
  Profile,
  ProfileStatus,
  Protocol,
  QuotaSummary,
  RegistrationRequest,
  SecretResponse,
  SessionResponse,
  User,
} from '../src/api/types';
import { PROTOCOLS, ROUTES } from '../src/api/types';
import {
  CASCADE_ROUTE,
  FORMAT_CONTENT_TYPES,
  FORMAT_EXTENSIONS,
  FORMAT_LINK_SUPPORTED,
  PROTOCOL_FORMATS,
  isProtocol,
  isRoute,
  supportsRoute,
  type Format,
} from '../src/generated/protocols';
import { validatePassword } from '../src/lib/passwordPolicy';
import { guessDevice, nextProfileName } from '../src/components/portal/names';
import {
  createInitialState,
  EXAMPLE_PASSWORDS,
  IDS,
  type MockAccessGroup,
  type MockAccessToken,
  type MockNode,
  type MockOperation,
  type MockProfile,
  type MockRegistration,
  type MockSession,
  type MockState,
  type MockUser,
} from './fixtures';

export interface MockRequest {
  method: string;
  path: string;
  headers: Record<string, string | string[] | undefined>;
  body?: unknown;
}

export interface MockResponse {
  status: number;
  headers: Record<string, string | string[]>;
  body?: unknown;
}

export interface MockFailure {
  status: number;
  code: ErrorCode;
  message?: string;
  retryAfter?: number;
  details?: unknown;
}

export interface MockEngineOptions {
  now?: () => number;
  applyDelayMs?: number;
  allowedOrigins?: string[];
  state?: MockState;
}

const ACCESS_TTL_MS = 15 * 60 * 1000;
const REFRESH_TTL_MS = 30 * 24 * 60 * 60 * 1000;
const STEP_UP_TTL_MS = 10 * 60 * 1000;
const STEP_UP_OTP_TTL_MS = 10 * 60 * 1000;
const MOCK_STEP_UP_CODE = '123456';
const INIT_DATA_TTL_SECONDS = 15 * 60;
type AuthOk = {
  ok: true;
  user: MockUser;
  token: MockAccessToken;
  session: MockSession;
};

const DEFAULT_ORIGINS = [
  'https://keys.avari.dev',
  'https://cp.avari.dev',
  'http://localhost:5173',
  'http://127.0.0.1:5173',
  'http://localhost:4173',
  'http://127.0.0.1:4173',
  'http://localhost:4174',
];

const CODE_MESSAGES: Partial<Record<ErrorCode, string>> = {
  VALIDATION_ERROR: 'Validation error',
  UNAUTHENTICATED: 'Authentication required',
  INVALID_CREDENTIALS: 'Invalid login or password',
  INVALID_INIT_DATA: 'Invalid or expired Telegram initData',
  INVALID_CODE: 'Invalid or expired code',
  SESSION_EXPIRED: 'Session expired',
  MCP_TOKEN_NOT_FOUND: 'MCP token not found',
  MCP_ACTION_NOT_FOUND: 'MCP action not found',
  MCP_ACTION_EXPIRED: 'MCP action expired',
  MCP_ACTION_CONFLICT: 'MCP action conflict',
  MCP_PENDING_LIMIT: 'Too many pending MCP actions',
  STEP_UP_REQUIRED: 'Fresh authentication required (step-up)',
  APPROVAL_REQUIRED: 'Account approval required',
  ADMIN_ONLY: 'Administrator role required',
  FORBIDDEN: 'Forbidden',
  TELEGRAM_NOT_LINKED: 'Telegram ID is not linked',
  TELEGRAM_ALREADY_LINKED: 'Telegram ID is already linked',
  TELEGRAM_DELIVERY_FAILED: 'Telegram delivery failed',
  USERNAME_TAKEN: 'Login is already taken',
  RATE_LIMITED: 'Too many requests',
  NOT_FOUND: 'Resource not found',
  REGISTRATION_NOT_FOUND: 'Registration not found',
  PROFILE_NOT_FOUND: 'Profile not found',
  OPERATION_NOT_FOUND: 'Operation not found',
  NODE_NOT_FOUND: 'Node not found',
  USER_NOT_FOUND: 'User not found',
  PASSKEY_NOT_FOUND: 'Passkey not found',
  PROFILE_QUOTA_EXCEEDED: 'Profile quota exceeded',
  NODE_CAPACITY_EXCEEDED: 'Node capacity exceeded',
  NO_ELIGIBLE_NODE: 'No eligible node',
  CASCADE_UNAVAILABLE: 'Cascade is unavailable',
  SECRET_UNAVAILABLE: 'Secret is unavailable',
  NODE_UNAVAILABLE: 'Node is unavailable',
  OPERATION_PENDING: 'Operation is still pending',
  CREDENTIAL_CONFLICT: 'Credential state conflict',
  REVISION_CONFLICT: 'Revision conflict',
  IDEMPOTENCY_CONFLICT: 'Idempotency conflict',
  REGISTRATION_ALREADY_DECIDED: 'Registration already decided',
  REGISTRATION_NOT_APPROVED: 'Registration is not approved',
  INTERNAL_ERROR: 'Internal error',
};

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function headerValue(headers: MockRequest['headers'], name: string): string | undefined {
  const target = name.toLowerCase();
  for (const [key, value] of Object.entries(headers)) {
    if (key.toLowerCase() !== target) continue;
    if (Array.isArray(value)) return value[0];
    return value;
  }
  return undefined;
}

function parseCookies(header: string | undefined): Record<string, string> {
  const out: Record<string, string> = {};
  if (!header) return out;
  for (const part of header.split(';')) {
    const idx = part.indexOf('=');
    if (idx < 0) continue;
    const key = part.slice(0, idx).trim();
    const value = part.slice(idx + 1).trim();
    if (key) out[key] = value;
  }
  return out;
}

function base64Url(value: string): string {
  if (typeof btoa === 'function') return btoa(value).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
  return Buffer.from(value, 'utf8').toString('base64url');
}

export class MockControlPlane {
  readonly state: MockState;
  private readonly now: () => number;
  private readonly applyDelayMs: number;
  private readonly allowedOrigins: string[];
  private readonly idempotency = new Map<string, { bodyHash: string; response: MockResponse }>();
  private readonly availabilityNotificationsDisabled = new Set<string>();
  private readonly failures = new Map<string, MockFailure>();
  private readonly diagnosticHistory = new Map<string, NodeDiagnostic[]>();
  private readonly mcpTokens = new Map<
    string,
    {
      id: string;
      user_id: string;
      name: string;
      token: string;
      created_at: string;
      expires_at: number;
      revoked_at: string | null;
      last_used_at: string | null;
      call_count: number;
    }
  >();
  private readonly mcpActions = new Map<
    string,
    {
      action_id: string;
      user_id: string;
      token_id: string;
      tool: string;
      request_id: string;
      protocol: Protocol;
      route: 'direct' | 'cascade';
      label: string;
      node_id: string;
      summary: string;
      status: 'pending' | 'accepted' | 'failed' | 'rejected' | 'expired';
      created_at: string;
      expires_at: number;
      decided_at: string | null;
      profile_id?: string;
      operation_id?: string;
      error?: { code: string; message: string };
    }
  >();
  private readonly stepUpChallenges = new Map<
    string,
    {
      challenge_id: string;
      user_id: string;
      session_id: string;
      summary: string;
      code: string;
      attempts: number;
      status: 'pending' | 'confirmed' | 'consumed' | 'failed' | 'expired' | 'cancelled';
      failure_reason: string;
      created_at: number;
      expires_at: number;
    }
  >();

  constructor(options: MockEngineOptions = {}) {
    this.now = options.now ?? Date.now;
    this.applyDelayMs = options.applyDelayMs ?? 150;
    this.allowedOrigins = options.allowedOrigins ?? DEFAULT_ORIGINS;
    this.state = options.state ?? createInitialState(new Date(this.now()).toISOString());
  }

  // ---------------------------------------------------------------------------
  // Test / demo scenario helpers (not part of the OpenAPI contract)
  // ---------------------------------------------------------------------------

  setNodeUnavailable(slugOrId: string): void {
    const node = this.findNode(slugOrId);
    if (!node) throw new Error(`Unknown node: ${slugOrId}`);
    node.health_state = 'unhealthy';
    node.gate_reachable = false;
    node.last_error_class = 'timeout';
    node.last_checked = this.iso();
    node.egress_health = 'unknown';
    node.diagnostics = undefined;
    this.diagnosticHistory.delete(node.node_id);
  }

  setNodeHealthy(slugOrId: string): void {
    const node = this.findNode(slugOrId);
    if (!node) throw new Error(`Unknown node: ${slugOrId}`);
    node.health_state = 'healthy';
    node.gate_reachable = true;
    node.last_error_class = null;
    node.last_checked = this.iso();
    node.egress_health = 'healthy';
    node.diagnostics = undefined;
    this.diagnosticHistory.delete(node.node_id);
  }

  setNodeDiagnostics(slugOrId: string, diagnostic: NodeDiagnostic): void {
    const node = this.findNode(slugOrId);
    if (!node) throw new Error(`Unknown node: ${slugOrId}`);
    node.diagnostics = diagnostic;
    this.diagnosticHistory.set(node.node_id, [diagnostic]);
  }

  setNodeEnabled(slugOrId: string, enabled: boolean): void {
    const node = this.findNode(slugOrId);
    if (!node) throw new Error(`Unknown node: ${slugOrId}`);
    node.enabled = enabled;
    node.updated_at = this.iso();
  }

  setEgressHealth(slugOrId: string, state: 'healthy' | 'unhealthy' | 'unknown'): void {
    const node = this.findNode(slugOrId);
    if (!node) throw new Error(`Unknown node: ${slugOrId}`);
    node.egress_health = state;
  }

  setGateUnreachable(unreachable: boolean): void {
    this.state.gate_reachable = !unreachable;
  }

  setAwgCascadeModes(enabled: boolean): void {
    this.state.awg_cascade_modes = enabled;
  }

  setNodeCapacity(slugOrId: string, protocol: Protocol, current: number, max?: number): void {
    const node = this.findNode(slugOrId);
    const cap = node ? this.nodeCap(node, protocol) : undefined;
    if (!cap) throw new Error(`Unknown node/protocol: ${slugOrId}/${protocol}`);
    cap.current_credentials = current;
    if (max !== undefined) cap.max_credentials = max;
  }

  failNext(
    action: 'secret' | 'login' | 'refresh' | 'create_profile' | 'availability' | 'telegram' | 'usage' | 'billing',
    failure: MockFailure,
  ): void {
    this.failures.set(action, failure);
  }

  /** Test helper: имитирует нажатие «Подтвердить» в Telegram-боте. */
  confirmStepUpChallenge(challengeId: string): boolean {
    const ch = this.stepUpChallenges.get(challengeId);
    if (!ch || ch.status !== 'pending' || ch.expires_at <= this.ms()) return false;
    ch.status = 'confirmed';
    return true;
  }

  /** Test helper: последняя созданная заявка подтверждения. */
  latestStepUpChallenge(): { challengeId: string; code: string; status: string } | undefined {
    const list = Array.from(this.stepUpChallenges.values()).sort((a, b) => b.created_at - a.created_at);
    const ch = list[0];
    return ch ? { challengeId: ch.challenge_id, code: ch.code, status: ch.status } : undefined;
  }

  findNode(slugOrId: string): MockNode | undefined {
    return this.state.nodes.find((n) => n.slug === slugOrId || n.node_id === slugOrId);
  }

  describe(): Record<string, unknown> {
    return {
      nodes: this.state.nodes.map((n) => ({
        slug: n.slug,
        health: n.health_state,
        enabled: n.enabled,
        egress: n.egress_health,
      })),
      gate_reachable: this.state.gate_reachable,
      cascades: this.state.cascades,
      profiles: this.state.profiles.length,
    };
  }

  // ---------------------------------------------------------------------------
  // Entry point
  // ---------------------------------------------------------------------------

  handle(req: MockRequest): MockResponse {
    this.reconcile();
    const method = req.method.toUpperCase();
    const url = new URL(req.path, 'http://mock.local');
    const path = url.pathname;
    const query = url.searchParams;
    let body = req.body;
    if (typeof body === 'string') {
      const text = body.trim();
      if (text) {
        try {
          body = JSON.parse(text) as unknown;
        } catch {
          body = undefined;
        }
      } else {
        body = undefined;
      }
    }
    const requestId = `req_mock_${this.state.sequence++}`;
    const ctx = { method, path, query, body, requestId };

    try {
      // Service
      if (method === 'GET' && path === '/healthz') return this.json(200, { status: 'ok', checked_at: this.iso() });
      if (method === 'GET' && path === '/readyz') return this.json(200, { status: 'ok', checked_at: this.iso() });

      // Auth
      if (method === 'POST' && path === '/v1/auth/register') return this.handleRegister(ctx);
      if (method === 'POST' && path === '/v1/auth/login') return this.handleLogin(ctx);
      if (method === 'POST' && path === '/v1/auth/refresh') return this.handleRefresh(req, ctx);
      if (method === 'POST' && path === '/v1/auth/logout') return this.handleLogout(req, ctx);
      if (method === 'POST' && path === '/v1/auth/step-up') return this.handleStepUp(req, ctx);
      if (method === 'POST' && path === '/v1/auth/step-up/otp') return this.handleStepUpOtpRequest(req, ctx);
      let su = path.match(/^\/v1\/auth\/step-up\/otp\/([^/]+)$/);
      if (su && method === 'GET') return this.handleStepUpOtpStatus(req, ctx, decodeURIComponent(su[1]!));
      if (su && method === 'DELETE') return this.handleStepUpOtpCancel(req, ctx, decodeURIComponent(su[1]!));
      if (method === 'POST' && path === '/v1/auth/passkey/login/options') return this.handlePasskeyLoginOptions(ctx);
      if (method === 'POST' && path === '/v1/auth/passkey/login/verify') return this.handlePasskeyLoginVerify(ctx);
      if (method === 'POST' && path === '/v1/auth/passkey/register/options') return this.handlePasskeyRegisterOptions(req, ctx);
      if (method === 'POST' && path === '/v1/auth/passkey/register/verify') return this.handlePasskeyRegisterVerify(req, ctx);
      if (method === 'POST' && path === '/v1/auth/telegram/initdata') return this.handleTelegramInitData(ctx);
      if (method === 'POST' && path === '/v1/auth/telegram/link') return this.handleTelegramLink(ctx);
      if (method === 'POST' && path === '/v1/auth/password/forgot') return this.handlePasswordForgot(ctx);
      if (method === 'POST' && path === '/v1/auth/password/reset') return this.handlePasswordReset(ctx);

      // Account
      if (method === 'GET' && path === '/v1/me') return this.handleGetMe(req, ctx);
      if (method === 'GET' && path === '/v1/me/notifications') return this.handleGetMyNotifications(req, ctx);
      if (method === 'GET' && path === '/v1/me/registration') return this.handleGetMyRegistration(req, ctx);
      if (method === 'POST' && path === '/v1/me/visits') return this.handleRecordVisit(req, ctx);
      if (method === 'GET' && path === '/v1/me/passkeys') return this.handleListPasskeys(req, ctx);
      if (method === 'DELETE' && /^\/v1\/me\/passkeys\/[^/]+$/.test(path)) {
        return this.handleDeletePasskey(req, ctx, decodeURIComponent(path.split('/')[4]!));
      }
      if (method === 'POST' && path === '/v1/me/telegram/link-code') return this.handleCreateTelegramLinkCode(req, ctx);
      if (method === 'DELETE' && path === '/v1/me/telegram') return this.handleUnlinkTelegram(req, ctx);
      if (method === 'GET' && path === '/v1/me/availability-notifications') return this.handleGetAvailabilityNotifications(req, ctx);
      if (method === 'PATCH' && path === '/v1/me/availability-notifications') return this.handleUpdateAvailabilityNotifications(req, ctx);
      if (method === 'GET' && path === '/v1/me/mcp/tokens') return this.handleListMcpTokens(req, ctx);
      if (method === 'POST' && path === '/v1/me/mcp/tokens') return this.handleCreateMcpToken(req, ctx);
      let mm = path.match(/^\/v1\/me\/mcp\/tokens\/([^/]+)$/);
      if (method === 'DELETE' && mm) return this.handleRevokeMcpToken(req, ctx, decodeURIComponent(mm[1]!));
      if (method === 'GET' && path === '/v1/me/usage') return this.handleGetMyUsage(req, ctx);
      if (method === 'GET' && path === '/v1/me/billing') return this.handleGetMyBilling(req, ctx);
      if (method === 'GET' && path === '/v1/me/billing/explanation') return this.handleGetMyBillingExplanation(req, ctx);
      if (method === 'POST' && path === '/v1/me/billing/payment-notices') return this.handleCreateMyBillingNotice(req, ctx);
      if (method === 'GET' && path === '/v1/me/mcp/actions') return this.handleListMcpActions(req, ctx);
      mm = path.match(/^\/v1\/me\/mcp\/actions\/([^/]+)\/approve$/);
      if (method === 'POST' && mm) return this.handleApproveMcpAction(req, ctx, decodeURIComponent(mm[1]!));
      mm = path.match(/^\/v1\/me\/mcp\/actions\/([^/]+)\/reject$/);
      if (method === 'POST' && mm) return this.handleRejectMcpAction(req, ctx, decodeURIComponent(mm[1]!));

      // Availability & profiles
      if (method === 'GET' && path === '/v1/public/topology') return this.json(200, this.availabilityFor('user'));
      if (method === 'GET' && path === '/v1/availability/history') {
        const auth = this.resolveAuth(req);
        if (!auth.ok) return auth.response;
        const denied = this.requireApproved(auth.user);
        if (denied) return denied;
        const slot = Math.floor(Date.now() / 900000) * 900;
        const total = this.state.nodes.filter(n => n.enabled && (auth.user.role === "admin" || !n.admin_only)).length;
        const days = Number(query.get('days') ?? 1);
        if (![1, 7, 30].includes(days)) return this.json(400, { error: 'Invalid period' });
        const length = days * 96;
        const items = Array.from({ length }, (_, index) => {
          const i = index % 96;
          const degraded = total && i >= 35 && i < 50 ? 1 : 0;
          const unhealthy = total && i >= 72 && i < 78 ? 1 : 0;
          return { slot: slot - (length - 1 - index) * 900, healthy: total - degraded - unhealthy, degraded, unhealthy, unknown: 0 };
        });
        return this.json(200, { slot, items });
      }
      if (method === 'GET' && path === '/v1/availability') return this.handleAvailability(req, ctx);
      if (method === 'GET' && path === '/v1/profiles') return this.handleListProfiles(req, ctx);
      if (method === 'POST' && path === '/v1/profiles') return this.handleCreateProfile(req, ctx);
      let m = path.match(/^\/v1\/profiles\/([^/]+)\/rotate$/);
      if (method === 'POST' && m) return this.handleRotateProfile(req, ctx, decodeURIComponent(m[1]!));
      m = path.match(/^\/v1\/profiles\/([^/]+)\/revoke$/);
      if (method === 'POST' && m) return this.handleRevokeProfile(req, ctx, decodeURIComponent(m[1]!));
      m = path.match(/^\/v1\/profiles\/([^/]+)\/secret$/);
      if (method === 'POST' && m) return this.handleGetProfileSecret(req, ctx, decodeURIComponent(m[1]!));
      m = path.match(/^\/v1\/profiles\/([^/]+)$/);
      if (method === 'GET' && m) return this.handleGetProfile(req, ctx, decodeURIComponent(m[1]!));
      m = path.match(/^\/v1\/operations\/([^/]+)$/);
      if (method === 'GET' && m) return this.handleGetOperation(req, ctx, decodeURIComponent(m[1]!));

      // Admin: registrations
      if (method === 'GET' && path === '/v1/admin/notifications') return this.handleAdminNotifications(req, ctx);
      if (method === 'GET' && path === '/v1/admin/registrations') return this.handleAdminListRegistrations(req, ctx);
      m = path.match(/^\/v1\/admin\/registrations\/([^/]+)\/approve$/);
      if (method === 'POST' && m) return this.handleAdminApproveRegistration(req, ctx, decodeURIComponent(m[1]!));
      m = path.match(/^\/v1\/admin\/registrations\/([^/]+)\/bootstrap$/);
      if (method === 'POST' && m) return this.handleAdminRetryBootstrap(req, ctx, decodeURIComponent(m[1]!));
      m = path.match(/^\/v1\/admin\/registrations\/([^/]+)\/reject$/);
      if (method === 'POST' && m) return this.handleAdminRejectRegistration(req, ctx, decodeURIComponent(m[1]!));

      // Admin: access groups
      if (method === 'GET' && path === '/v1/admin/groups') return this.handleAdminListGroups(req);
      if (method === 'POST' && path === '/v1/admin/groups') return this.handleAdminCreateGroup(req, ctx);
      m = path.match(/^\/v1\/admin\/groups\/([^/]+)$/);
      if (m && method === 'GET') return this.handleAdminGetGroup(req, decodeURIComponent(m[1]!));
      if (m && method === 'PATCH') return this.handleAdminUpdateGroup(req, ctx, decodeURIComponent(m[1]!));
      if (m && method === 'DELETE') return this.handleAdminDeleteGroup(req, ctx, decodeURIComponent(m[1]!));
      m = path.match(/^\/v1\/admin\/users\/([^/]+)\/groups$/);
      if (method === 'PUT' && m) return this.handleAdminSetUserGroups(req, ctx, decodeURIComponent(m[1]!));

      // Admin: users
      if (method === 'GET' && path === '/v1/admin/users') return this.handleAdminListUsers(req, ctx);
      m = path.match(/^\/v1\/admin\/users\/([^/]+)\/reset-code$/);
      if (method === 'POST' && m) return this.handleAdminIssueRecoveryCode(req, ctx, decodeURIComponent(m[1]!));
      m = path.match(/^\/v1\/admin\/users\/([^/]+)\/revoke-sessions$/);
      if (method === 'POST' && m) return this.handleAdminRevokeUserSessions(req, ctx, decodeURIComponent(m[1]!));
      m = path.match(/^\/v1\/admin\/users\/([^/]+)$/);
      if (method === 'GET' && m) return this.handleAdminGetUser(req, ctx, decodeURIComponent(m[1]!));
      if (method === 'PATCH' && m) return this.handleAdminUpdateUser(req, ctx, decodeURIComponent(m[1]!));

      // Admin: profiles / nodes / cascades / ops / audit
      if (method === 'GET' && path === '/v1/admin/profiles') return this.handleAdminListProfiles(req, ctx);
      if (method === 'GET' && path === '/v1/admin/nodes') return this.handleAdminListNodes(req, ctx);
      if (method === 'GET' && path === '/v1/admin/diagnostics') return this.handleAdminGetDiagnosticsStatus(req);
      if (method === 'GET' && path === '/v1/admin/health') {
        const guard = this.adminGuard(req);
        if (!guard.ok) return guard.response;
        return this.json(200, { generated_at: this.iso(), nodes: this.state.nodes.map((node) => this.healthMatrixNode(node)) });
      }
      m = path.match(/^\/v1\/admin\/nodes\/([^/]+)\/health(\/recheck)?$/);
      if (m && (method === 'GET' && !m[2] || method === 'POST' && m[2])) {
        return this.handleHealthMatrixNode(req, ctx, decodeURIComponent(m[1]!));
      }
      m = path.match(/^\/v1\/admin\/nodes\/([^/]+)\/diagnostics\/recheck$/);
      if (method === 'POST' && m) return this.handleAdminRecheckNodeDiagnostics(req, ctx, decodeURIComponent(m[1]!));
      m = path.match(/^\/v1\/admin\/nodes\/([^/]+)\/diagnostics$/);
      if (method === 'GET' && m) return this.handleAdminGetNodeDiagnostics(req, ctx, decodeURIComponent(m[1]!));
      m = path.match(/^\/v1\/admin\/nodes\/([^/]+)\/capabilities$/);
      if (method === 'PUT' && m) return this.handleAdminPutNodeCapabilities(req, ctx, decodeURIComponent(m[1]!));
      m = path.match(/^\/v1\/admin\/nodes\/([^/]+)$/);
      if (method === 'GET' && m) return this.handleAdminGetNode(req, ctx, decodeURIComponent(m[1]!));
      if (method === 'PATCH' && m) return this.handleAdminUpdateNode(req, ctx, decodeURIComponent(m[1]!));
      if (method === 'GET' && path === '/v1/admin/cascades') return this.handleAdminGetCascades(req);
      m = path.match(/^\/v1\/admin\/cascades\/([^/]+)\/switch$/);
      if (method === 'POST' && m) return this.handleAdminSwitchCascadeExit(req, ctx, decodeURIComponent(m[1]!));
      if (method === 'GET' && path === '/v1/admin/operations') return this.handleAdminListOperations(req, ctx);
      if (method === 'GET' && path === '/v1/admin/audit') return this.handleAdminListAudit(req, ctx);
      if (method === 'GET' && path === '/v1/admin/billing/overview') return this.handleAdminBillingOverview(req, ctx);
      m = path.match(/^\/v1\/admin\/billing\/users\/([^/]+)$/);
      if (method === 'GET' && m) return this.handleAdminBillingUser(req, ctx, decodeURIComponent(m[1]!));
      if (method === 'PUT' && path === '/v1/admin/billing/settings') return this.handleAdminBillingSettings(req, ctx);
      m = path.match(/^\/v1\/admin\/billing\/users\/([^/]+)\/topup$/);
      if (method === 'POST' && m) return this.handleAdminBillingTopup(req, ctx, decodeURIComponent(m[1]!));
      m = path.match(/^\/v1\/admin\/billing\/users\/([^/]+)\/adjust$/);
      if (method === 'POST' && m) return this.handleAdminBillingAdjust(req, ctx, decodeURIComponent(m[1]!));
      m = path.match(/^\/v1\/admin\/billing\/notices\/([^/]+)\/confirm$/);
      if (method === 'POST' && m) return this.handleAdminBillingNoticeConfirm(req, ctx, decodeURIComponent(m[1]!));
      m = path.match(/^\/v1\/admin\/billing\/notices\/([^/]+)\/dismiss$/);
      if (method === 'POST' && m) return this.handleAdminBillingNoticeDismiss(req, ctx, decodeURIComponent(m[1]!));
      if (method === 'GET' && path === '/v1/admin/mcp/overview') return this.handleAdminMcpOverview(req, ctx);
      let mc = path.match(/^\/v1\/admin\/mcp\/tokens\/([^/]+)\/revoke$/);
      if (method === 'POST' && mc) return this.handleAdminRevokeMcpToken(req, ctx, decodeURIComponent(mc[1]!));

      return this.error(404, 'NOT_FOUND', 'Route not found', { requestId });
    } catch {
      return this.error(500, 'INTERNAL_ERROR', 'Mock internal error', { requestId });
    }
  }

  // ---------------------------------------------------------------------------
  // Low-level helpers
  // ---------------------------------------------------------------------------

  private billingState() {
    if (!this.state.billing) {
      this.state.billing = {
        requisites_text: 'СБП по номеру: +7 (900) 000-00-00',
        profile_share_bps: 3750,
        server_share_bps: 3750,
        traffic_share_bps: 2500,
        markup_bps: 5000,
        balances: {},
        notices: [],
        transactions: {},
      };
    }
    return this.state.billing;
  }

  private billingNoticePublic(n: { id: string; user_id: string; amount_lmt: number; status: string; created_at: string; resolved_at: string | null; resolved_by: string; transaction_id: string }) {
    const user = this.userById(n.user_id);
    return { ...n, login: user?.login ?? '' };
  }

  private billingSettingsPublic() {
    const b = this.billingState();
    return {
      currency: 'LMT',
      symbol: 'Ł',
      requisites_text: b.requisites_text,
      profile_share_bps: b.profile_share_bps,
      server_share_bps: b.server_share_bps,
      traffic_share_bps: b.traffic_share_bps,
      markup_bps: b.markup_bps,
      markup_percent: b.markup_bps / 100,
      updated_at: this.iso(),
      updated_by: IDS.admin,
    };
  }

  private billingTransactionsFor(userId: string) {
    return (this.billingState().transactions[userId] ?? []).map((t) => ({ ...t, id: t.id }));
  }

  private usageForUser(userId: string) {
    const profiles = this.state.profiles
      .filter((p) => p.user_id === userId)
      .map((p) => ({ profile_id: p.profile_id, traffic_bytes: this.state.usage?.[p.profile_id] ?? 0 }))
      .sort((a, b) => a.profile_id.localeCompare(b.profile_id));
    const total = profiles.reduce((sum, p) => sum + p.traffic_bytes, 0);
    return {
      profiles,
      total_bytes: total,
      profiles_with_traffic: profiles.filter((p) => p.traffic_bytes > 0).length,
    };
  }

  private handleGetMyUsage(req: MockRequest, ctx: { requestId: string }): MockResponse {
    const auth = this.resolveAuth(req);
    if (!auth.ok) return auth.response;
    if (auth.user.status !== 'active') return this.error(403, 'APPROVAL_REQUIRED', 'Account approval is required', { requestId: ctx.requestId });
    const fail = this.failResponse('usage', ctx.requestId);
    if (fail) return fail;
    const info = this.usageForUser(auth.user.user_id);
    return this.json(
      200,
      {
        period: this.iso().slice(0, 7),
        generated_at: this.iso(),
        total_bytes: info.total_bytes,
        profiles: info.profiles,
      },
      { 'Cache-Control': 'no-store' },
    );
  }

  private handleGetMyBilling(req: MockRequest, ctx: { requestId: string }): MockResponse {
    const auth = this.resolveAuth(req);
    if (!auth.ok) return auth.response;
    if (auth.user.status !== 'active') return this.error(403, 'APPROVAL_REQUIRED', 'Account approval is required', { requestId: ctx.requestId });
    const fail = this.failResponse('billing', ctx.requestId);
    if (fail) return fail;
    const b = this.billingState();
    const balance = b.balances[auth.user.user_id] ?? 0;
    const role = auth.user.billing_role ?? 'standard';
    const notices = b.notices.filter((n) => n.user_id === auth.user.user_id).slice().reverse().map((n) => this.billingNoticePublic(n));
    const transactions = this.billingTransactionsFor(auth.user.user_id);
    const profiles = this.state.profiles.filter((p) => p.user_id === auth.user.user_id && p.base_status !== 'revoked' && p.base_status !== 'failed').length;
    const usage = this.usageForUser(auth.user.user_id);
    const activePlan = role === 'standard' || role === 'premium';
    const monthly = activePlan ? 300 : 0;
    const daily = activePlan ? 10 : 0;
    const estimate = activePlan ? { period: this.iso().slice(0, 7), estimated_monthly_lmt: 280, estimated_daily_lmt: 9, profiles_with_traffic: profiles, traffic_bytes: 2375000000, created_at: this.iso() } : null;
    return this.json(200, {
      currency: 'LMT',
      symbol: 'Ł',
      balance_lmt: balance,
      billing_role: role,
      requisites_text: b.requisites_text,
      current_period: this.iso().slice(0, 7),
      plan: activePlan ? { period: this.iso().slice(0, 7), monthly_amount_lmt: monthly, daily_amount_lmt: daily, profiles_with_traffic: profiles, traffic_bytes: 1073741824, created_at: this.iso() } : null,
      estimate,
      days_left: daily > 0 ? (balance <= 0 ? 0 : Math.floor(balance / daily)) : null,
      low_balance: activePlan && (balance <= 0 || (daily > 0 && Math.floor(balance / daily) <= 7)),
      explanation: {
        profiles_with_traffic: usage.profiles_with_traffic,
        traffic_bytes: usage.total_bytes,
        server_share_note: 'Стоимость общих серверов распределяется между пользователями',
        note: 'Точная сумма появится после закрытия периода; расчёт учитывает ваши профили, трафик и общую долю серверов',
      },
      transactions,
      notices,
    });
  }

  private handleGetMyBillingExplanation(req: MockRequest, _ctx: { requestId: string }): MockResponse {
    const resp = this.handleGetMyBilling(req, _ctx);
    if (resp.status !== 200 || !isRecord(resp.body)) return resp;
    return this.json(200, {
      currency: resp.body.currency,
      symbol: resp.body.symbol,
      current_period: resp.body.current_period,
      explanation: resp.body.explanation,
      estimate: resp.body.estimate,
    });
  }

  private handleCreateMyBillingNotice(req: MockRequest, ctx: { method: string; path: string; body: unknown; requestId: string }): MockResponse {
    const auth = this.resolveAuth(req);
    if (!auth.ok) return auth.response;
    if (auth.user.status !== 'active') return this.error(403, 'APPROVAL_REQUIRED', 'Account approval is required', { requestId: ctx.requestId });
    return this.withIdempotency(auth, { method: ctx.method, path: ctx.path, body: ctx.body, requestId: ctx.requestId }, req, () => {
      const body = ctx.body;
      const amount = isRecord(body) && typeof body.amount_lmt === 'number' ? body.amount_lmt : NaN;
      if (!Number.isInteger(amount) || amount < 1 || amount > 10000000) {
        return this.error(400, 'VALIDATION_ERROR', 'amount_lmt must be positive integer', { requestId: ctx.requestId });
      }
      const b = this.billingState();
      if (b.notices.some((n) => n.user_id === auth.user.user_id && n.status === 'new')) {
        return this.error(409, 'PAYMENT_NOTICE_PENDING', 'Уже есть отправленное сообщение о пополнении', { requestId: ctx.requestId });
      }
      const notice = {
        id: this.nextUuid(), user_id: auth.user.user_id, amount_lmt: amount, status: 'new' as const,
        created_at: this.iso(), resolved_at: null, resolved_by: '', transaction_id: '',
      };
      b.notices.push(notice);
      return this.json(201, { notice: this.billingNoticePublic(notice) });
    });
  }

  private handleAdminBillingOverview(req: MockRequest, _ctx: { requestId: string }): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const b = this.billingState();
    const users = this.state.users.filter((u) => u.role === 'user').map((u) => {
      const balance = b.balances[u.user_id] ?? 0;
      const role = u.billing_role ?? 'standard';
      const activePlan = role === 'standard' || role === 'premium';
      return {
        user_id: u.user_id, login: u.login, role: u.role, status: u.status, billing_role: role,
        balance_lmt: balance, monthly_amount_lmt: activePlan ? 300 : 0, plan_profiles: 2,
        plan_traffic_bytes: 1073741824, estimate_monthly_lmt: activePlan ? 280 : 0,
        estimate_profiles: 2, estimate_traffic_bytes: 2375000000,
      };
    });
    const nodes = this.state.nodes.map((n) => ({
      node_id: n.node_id, slug: n.slug, display_name: n.display_name, enabled: n.enabled,
      billing_exclusive: !!n.billing_exclusive, monthly_cost_lmt: n.monthly_cost_lmt ?? (n.admin_only ? 0 : 500),
    }));
    const cost = nodes.filter((n) => !n.billing_exclusive).reduce((sum, n) => sum + n.monthly_cost_lmt, 0);
    const total = users.reduce((sum, u) => sum + u.monthly_amount_lmt, 0);
    return this.json(200, {
      currency: 'LMT', symbol: 'Ł', period: this.iso().slice(0, 7), settings: this.billingSettingsPublic(),
      monthly_cost_lmt: cost, nodes, users,
      notices: b.notices.slice().reverse().map((n) => this.billingNoticePublic(n)),
      usage_nodes: [],
      preview: { total_lmt: total, charges: users.map((u) => ({ user_id: u.user_id, monthly_amount_lmt: u.monthly_amount_lmt, profiles_with_traffic: u.plan_profiles, traffic_bytes: u.plan_traffic_bytes })) },
    });
  }

  private handleAdminBillingUser(req: MockRequest, ctx: { requestId: string }, userId: string): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const user = this.userById(userId);
    if (!user) return this.error(404, 'USER_NOT_FOUND', 'User not found', { requestId: ctx.requestId });
    const b = this.billingState();
    return this.json(200, {
      user_id: user.user_id, login: user.login, role: user.role, status: user.status,
      billing_role: user.billing_role ?? 'standard', balance_lmt: b.balances[user.user_id] ?? 0,
      transactions: this.billingTransactionsFor(user.user_id),
      notices: b.notices.filter((n) => n.user_id === user.user_id).map((n) => this.billingNoticePublic(n)),
    });
  }

  private handleAdminBillingSettings(req: MockRequest, ctx: { method: string; path: string; body: unknown; requestId: string }): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const step = this.requireStepUp(guard.auth.token.auth_time);
    if (step) return step;
    const confirm = this.requireConfirm(ctx.body);
    if (confirm) return confirm;
    return this.withIdempotency(guard.auth, ctx, req, () => {
      const body = ctx.body;
      if (!isRecord(body)) return this.error(400, 'VALIDATION_ERROR', 'Invalid body', { requestId: ctx.requestId });
      const b = this.billingState();
      const p = typeof body.profile_share_bps === 'number' ? body.profile_share_bps : b.profile_share_bps;
      const s = typeof body.server_share_bps === 'number' ? body.server_share_bps : b.server_share_bps;
      const t = typeof body.traffic_share_bps === 'number' ? body.traffic_share_bps : b.traffic_share_bps;
      const m = typeof body.markup_bps === 'number' ? body.markup_bps : b.markup_bps;
      if (p < 0 || s < 0 || t < 0 || p + s + t !== 10000 || m < 0) {
        return this.error(400, 'INVALID_FORMULA', 'Некорректные доли или наценка', { requestId: ctx.requestId });
      }
      if (body.requisites_text !== undefined) {
        if (typeof body.requisites_text !== 'string' || body.requisites_text.length > 4000) {
          return this.error(400, 'VALIDATION_ERROR', 'requisites_text is too long', { requestId: ctx.requestId });
        }
        b.requisites_text = body.requisites_text;
      }
      b.profile_share_bps = p; b.server_share_bps = s; b.traffic_share_bps = t; b.markup_bps = m;
      return this.json(200, this.billingSettingsPublic());
    });
  }

  private handleAdminBillingTopup(req: MockRequest, ctx: { method: string; path: string; body: unknown; requestId: string }, userId: string): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const step = this.requireStepUp(guard.auth.token.auth_time);
    if (step) return step;
    const confirm = this.requireConfirm(ctx.body);
    if (confirm) return confirm;
    return this.withIdempotency(guard.auth, ctx, req, () => {
      const body = isRecord(ctx.body) ? ctx.body : {};
      const amount = typeof body.amount_lmt === 'number' ? body.amount_lmt : NaN;
      if (!Number.isInteger(amount) || amount < 1 || amount > 10000000) return this.error(400, 'VALIDATION_ERROR', 'Invalid amount', { requestId: ctx.requestId });
      const user = this.userById(userId);
      if (!user) return this.error(404, 'USER_NOT_FOUND', 'User not found', { requestId: ctx.requestId });
      const b = this.billingState();
      b.balances[userId] = (b.balances[userId] ?? 0) + amount;
      const tx = { id: this.nextUuid(), kind: 'topup' as const, amount_lmt: amount, period: '', charge_date: '', comment: typeof body.comment === 'string' ? body.comment : '', created_at: this.iso() };
      (b.transactions[userId] ??= []).unshift(tx);
      return this.json(200, { user_id: userId, login: user.login, balance_lmt: b.balances[userId], transaction: tx });
    });
  }

  private handleAdminBillingAdjust(req: MockRequest, ctx: { method: string; path: string; body: unknown; requestId: string }, userId: string): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const step = this.requireStepUp(guard.auth.token.auth_time);
    if (step) return step;
    const confirm = this.requireConfirm(ctx.body);
    if (confirm) return confirm;
    return this.withIdempotency(guard.auth, ctx, req, () => {
      const body = ctx.body;
      const amount = isRecord(body) && typeof body.amount_lmt === 'number' ? body.amount_lmt : NaN;
      const comment = isRecord(body) && typeof body.comment === 'string' ? body.comment.trim() : '';
      if (!Number.isInteger(amount) || amount === 0) return this.error(400, 'VALIDATION_ERROR', 'Invalid amount', { requestId: ctx.requestId });
      if (!comment) return this.error(400, 'VALIDATION_ERROR', 'comment is required', { requestId: ctx.requestId });
      const user = this.userById(userId);
      if (!user) return this.error(404, 'USER_NOT_FOUND', 'User not found', { requestId: ctx.requestId });
      const b = this.billingState();
      b.balances[userId] = (b.balances[userId] ?? 0) + amount;
      const tx = { id: this.nextUuid(), kind: 'adjustment' as const, amount_lmt: amount, period: '', charge_date: '', comment, created_at: this.iso() };
      (b.transactions[userId] ??= []).unshift(tx);
      return this.json(200, { user_id: userId, login: user.login, balance_lmt: b.balances[userId], transaction: tx });
    });
  }

  private handleAdminBillingNoticeConfirm(req: MockRequest, ctx: { method: string; path: string; body: unknown; requestId: string }, noticeId: string): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const step = this.requireStepUp(guard.auth.token.auth_time);
    if (step) return step;
    const confirm = this.requireConfirm(ctx.body);
    if (confirm) return confirm;
    return this.withIdempotency(guard.auth, ctx, req, () => {
      const b = this.billingState();
      const notice = b.notices.find((n) => n.id === noticeId);
      if (!notice) return this.error(404, 'NOTICE_NOT_FOUND', 'Notice not found', { requestId: ctx.requestId });
      if (notice.status !== 'new') return this.error(409, 'NOTICE_ALREADY_RESOLVED', 'Сообщение уже обработано', { requestId: ctx.requestId });
      b.balances[notice.user_id] = (b.balances[notice.user_id] ?? 0) + notice.amount_lmt;
      const tx = { id: this.nextUuid(), kind: 'topup' as const, amount_lmt: notice.amount_lmt, period: '', charge_date: '', comment: 'Пополнение по сообщению пользователя', created_at: this.iso() };
      (b.transactions[notice.user_id] ??= []).unshift(tx);
      notice.status = 'done'; notice.resolved_at = this.iso(); notice.resolved_by = guard.auth.user.user_id; notice.transaction_id = tx.id;
      return this.json(200, { notice: this.billingNoticePublic(notice), balance_lmt: b.balances[notice.user_id], transaction: tx });
    });
  }

  private handleAdminBillingNoticeDismiss(req: MockRequest, ctx: { method: string; path: string; body: unknown; requestId: string }, noticeId: string): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const step = this.requireStepUp(guard.auth.token.auth_time);
    if (step) return step;
    const confirm = this.requireConfirm(ctx.body);
    if (confirm) return confirm;
    return this.withIdempotency(guard.auth, ctx, req, () => {
      const b = this.billingState();
      const notice = b.notices.find((n) => n.id === noticeId);
      if (!notice) return this.error(404, 'NOTICE_NOT_FOUND', 'Notice not found', { requestId: ctx.requestId });
      if (notice.status !== 'new') return this.error(409, 'NOTICE_ALREADY_RESOLVED', 'Сообщение уже обработано', { requestId: ctx.requestId });
      notice.status = 'dismissed'; notice.resolved_at = this.iso(); notice.resolved_by = guard.auth.user.user_id;
      return this.json(200, { notice: this.billingNoticePublic(notice) });
    });
  }

  private ms(): number {
    return this.now();
  }

  private iso(at = this.now()): string {
    return new Date(at).toISOString();
  }

  private nextUuid(): string {
    const seq = (this.state.sequence++).toString(16).padStart(12, '0');
    return `0192f0a0-7b3c-7d4e-8f60-${seq.slice(-12)}`;
  }

  private json(status: number, body: unknown, headers: Record<string, string | string[]> = {}): MockResponse {
    return { status, headers: { 'Content-Type': 'application/json; charset=utf-8', ...headers }, body };
  }

  private error(
    status: number,
    code: ErrorCode,
    message?: string,
    opts: { requestId?: string; headers?: Record<string, string | string[]>; details?: unknown; retryAfter?: number } = {},
  ): MockResponse {
    const headers: Record<string, string | string[]> = { ...(opts.headers ?? {}) };
    if (opts.retryAfter !== undefined) headers['Retry-After'] = String(opts.retryAfter);
    if (status === 401 && !headers['WWW-Authenticate']) {
      headers['WWW-Authenticate'] = 'Bearer realm="avari-cp", error="invalid_token"';
    }
    return this.json(
      status,
      {
        error: {
          code,
          message: message ?? CODE_MESSAGES[code] ?? code,
          request_id: opts.requestId ?? `req_mock_${this.state.sequence++}`,
          details: opts.details ?? null,
        },
      },
      headers,
    );
  }

  private failResponse(action: Parameters<MockControlPlane['failNext']>[0], requestId: string): MockResponse | null {
    const failure = this.failures.get(action);
    if (!failure) return null;
    this.failures.delete(action);
    return this.error(failure.status, failure.code, failure.message, {
      requestId,
      retryAfter: failure.retryAfter,
      details: failure.details,
    });
  }

  private cookieHeaders(session: MockSession): string[] {
    return [
      `avari_refresh=${session.refresh_token}; HttpOnly; Secure; SameSite=Lax; Path=/v1/auth; Max-Age=${Math.floor(REFRESH_TTL_MS / 1000)}`,
      `avari_csrf=${session.csrf_token}; Secure; SameSite=Lax; Path=/; Max-Age=${Math.floor(REFRESH_TTL_MS / 1000)}`,
    ];
  }

  private clearCookieHeaders(): string[] {
    return [
      'avari_refresh=; HttpOnly; Secure; SameSite=Lax; Path=/v1/auth; Max-Age=0',
      'avari_csrf=; Secure; SameSite=Lax; Path=/; Max-Age=0',
    ];
  }

  private cloneResponse(res: MockResponse): MockResponse {
    const headers: Record<string, string | string[]> = {};
    for (const [k, v] of Object.entries(res.headers)) headers[k] = Array.isArray(v) ? [...v] : v;
    return {
      status: res.status,
      headers,
      body: res.body === undefined ? undefined : (JSON.parse(JSON.stringify(res.body)) as unknown),
    };
  }

  private userById(userId: string): MockUser | undefined {
    return this.state.users.find((u) => u.user_id === userId);
  }

  private profileById(profileId: string): MockProfile | undefined {
    return this.state.profiles.find((p) => p.profile_id === profileId);
  }

  private registrationById(registrationId: string): MockRegistration | undefined {
    return this.state.registrations.find((r) => r.registration_id === registrationId);
  }

  private registrationByUser(userId: string): MockRegistration | undefined {
    return this.state.registrations.find((r) => r.user_id === userId);
  }

  private nodeById(nodeId: string): MockNode | undefined {
    return this.state.nodes.find((n) => n.node_id === nodeId);
  }

  private nodeCap(node: MockNode, protocol: Protocol) {
    return node.capabilities.find((c) => c.protocol === protocol);
  }

  private nodeEffectiveHealth(node: MockNode): 'healthy' | 'degraded' | 'unhealthy' | 'unknown' {
    const d = node.diagnostics;
    if (d) {
      if (d.verdict === 'blocked') return 'unhealthy';
      if (d.verdict === 'degraded') return 'degraded';
      if (d.verdict === 'available' && (node.health_state === 'unknown' || node.health_state === 'degraded')) return 'healthy';
    }
    return node.health_state;
  }

  private nodeDiagnostic(node: MockNode): NodeDiagnostic {
    const effective = this.nodeEffectiveHealth(node);
    if (node.diagnostics) {
      return { ...node.diagnostics, effective_health: effective };
    }
    const checkedAt = node.last_checked ?? this.iso();
    if (effective === 'healthy') {
      return {
        verdict: 'available',
        block_type: 'none',
        summary: 'Узел доступен с точек проверки, Gate отвечает',
        confidence: 'high',
        checked_at: checkedAt,
        stale: false,
        effective_health: effective,
        checks: [
          { vantage: 'control', vantage_kind: 'control', layer: 'tcp', target: `${node.slug}.example.invalid:28443`, outcome: 'ok', latency_ms: 24, checked_at: checkedAt },
          { vantage: 'ru-mts', vantage_kind: 'ru', layer: 'tcp', target: `${node.slug}.example.invalid:28443`, outcome: 'ok', latency_ms: 31, checked_at: checkedAt },
          { vantage: 'global-fra', vantage_kind: 'global', layer: 'tcp', target: `${node.slug}.example.invalid:28443`, outcome: 'ok', latency_ms: 46, checked_at: checkedAt },
          { vantage: 'control', vantage_kind: 'control', layer: 'gate', target: `${node.slug}.example.invalid`, outcome: 'ok', latency_ms: 12, checked_at: checkedAt },
        ],
      };
    }
    if (effective === 'unhealthy') {
      return {
        verdict: 'blocked',
        block_type: 'ip',
        summary: 'IP/порт недоступен со всех точек проверки (timeout/refused/reset)',
        confidence: 'medium',
        checked_at: checkedAt,
        stale: false,
        effective_health: effective,
        checks: [
          { vantage: 'control', vantage_kind: 'control', layer: 'tcp', target: `${node.slug}.example.invalid:28443`, outcome: 'timeout', error_class: 'timeout', latency_ms: 1500, checked_at: checkedAt },
          { vantage: 'global-fra', vantage_kind: 'global', layer: 'tcp', target: `${node.slug}.example.invalid:28443`, outcome: 'timeout', error_class: 'timeout', latency_ms: 1500, checked_at: checkedAt },
          { vantage: 'control', vantage_kind: 'control', layer: 'gate', target: `${node.slug}.example.invalid`, outcome: 'error', error_class: node.last_error_class ?? 'timeout', latency_ms: 0, checked_at: checkedAt },
        ],
      };
    }
    return {
      verdict: 'unknown',
      block_type: 'unknown',
      summary: 'Проверка ещё не выполнялась',
      confidence: 'low',
      checked_at: null,
      stale: false,
      effective_health: effective,
      checks: [],
    };
  }

  private nodeDiagnosticHistory(node: MockNode): NodeDiagnostic[] {
    let list = this.diagnosticHistory.get(node.node_id);
    if (!list) {
      list = [this.nodeDiagnostic(node)];
      this.diagnosticHistory.set(node.node_id, list);
    }
    return list;
  }

  private nodeUsable(node: MockNode | undefined | null): boolean {
    if (!node || !node.enabled) return false;
    const effective = this.nodeEffectiveHealth(node);
    return effective === 'healthy' || effective === 'degraded';
  }

  private visibleTo(node: MockNode, role: 'user' | 'admin'): boolean {
    return !node.admin_only || role === 'admin';
  }

  private addAudit(
    actor: { user_id: string; login?: string; role?: 'user' | 'admin' } | null,
    action: string,
    target: { type: string; id: string },
    result: 'success' | 'failure' | 'denied',
    requestId: string,
    extra: { operationId?: string | null; metadata?: Record<string, unknown> } = {},
  ): void {
    const event: AuditEvent = {
      audit_id: this.nextUuid(),
      at: this.iso(),
      actor: {
        user_id: actor?.user_id ?? '00000000-0000-0000-0000-000000000000',
        ...(actor?.login ? { login: actor.login } : {}),
        ...(actor?.role ? { role: actor.role } : {}),
      },
      action,
      target,
      operation_id: extra.operationId ?? null,
      result,
      request_id: requestId,
      ...(extra.metadata ? { metadata: extra.metadata } : {}),
    };
    this.state.audit.unshift(event);
  }

  // ---------------------------------------------------------------------------
  // Auth primitives
  // ---------------------------------------------------------------------------

  private createSession(user: MockUser, authTime = this.ms()): { session: MockSession; accessToken: string } {
    const now = this.ms();
    const sessionId = this.nextUuid();
    const session: MockSession = {
      session_id: sessionId,
      family_id: sessionId,
      user_id: user.user_id,
      refresh_token: `EXAMPLE_ONLY_REFRESH_${sessionId}_${this.state.sequence++}`,
      csrf_token: `EXAMPLE_CSRF_${this.nextUuid()}`,
      auth_time: authTime,
      created_at: now,
      expires_at: now + REFRESH_TTL_MS,
      revoked: false,
      used_refresh_tokens: [],
    };
    this.state.sessions.push(session);
    const accessToken = this.issueAccessToken(user, session, authTime);
    return { session, accessToken };
  }

  private issueAccessToken(user: MockUser, session: MockSession, authTime: number): string {
    const token = `EXAMPLE_ONLY_ACCESS_${session.session_id}_${this.state.sequence++}`;
    this.state.accessTokens.push({
      token,
      user_id: user.user_id,
      session_id: session.session_id,
      auth_time: authTime,
      expires_at: this.ms() + ACCESS_TTL_MS,
    });
    return token;
  }

  private sessionResponse(user: MockUser, accessToken: string, session: MockSession): SessionResponse {
    return {
      access_token: accessToken,
      token_type: 'Bearer',
      expires_in: Math.floor(ACCESS_TTL_MS / 1000),
      csrf_token: session.csrf_token,
      user: this.publicUser(user),
    };
  }

  private resolveAuth(req: MockRequest): AuthOk | { ok: false; response: MockResponse } {
    const raw = headerValue(req.headers, 'authorization');
    const match = raw ? /^Bearer\s+(.+)$/i.exec(raw.trim()) : null;
    if (!match) return { ok: false, response: this.error(401, 'UNAUTHENTICATED', 'Authorization: Bearer token required') };
    const token = this.state.accessTokens.find((t) => t.token === match[1]);
    if (!token) return { ok: false, response: this.error(401, 'UNAUTHENTICATED', 'Unknown access token') };
    if (token.expires_at <= this.ms()) return { ok: false, response: this.error(401, 'SESSION_EXPIRED', 'Access token expired') };
    const session = this.state.sessions.find((s) => s.session_id === token.session_id);
    if (!session || session.revoked) return { ok: false, response: this.error(401, 'SESSION_EXPIRED', 'Session revoked') };
    const user = this.userById(token.user_id);
    if (!user) return { ok: false, response: this.error(401, 'UNAUTHENTICATED', 'User not found') };
    return { ok: true, user, token, session };
  }

  private requireApproved(user: MockUser): MockResponse | null {
    if (user.status === 'pending_approval') return this.error(403, 'APPROVAL_REQUIRED', 'Account is awaiting approval');
    if (user.status === 'rejected') return this.error(403, 'FORBIDDEN', 'Account registration was rejected');
    if (user.status === 'suspended') return this.error(403, 'FORBIDDEN', 'Account is suspended');
    return null;
  }

  private requireAdmin(user: MockUser): MockResponse | null {
    if (user.role !== 'admin') return this.error(403, 'ADMIN_ONLY', 'Administrator role required');
    return null;
  }

  private requireStepUp(authTime: number): MockResponse | null {
    if (this.ms() - authTime > STEP_UP_TTL_MS) {
      return this.error(403, 'STEP_UP_REQUIRED', 'Fresh authentication (step-up) is required');
    }
    return null;
  }

  private requireConfirm(body: unknown): MockResponse | null {
    if (!isRecord(body) || body.confirm !== true) {
      return this.error(400, 'VALIDATION_ERROR', 'confirm: true is required');
    }
    return null;
  }

  private withIdempotency(
    auth: { user: MockUser },
    ctx: { method: string; path: string; body: unknown; requestId: string },
    req: MockRequest,
    handler: () => MockResponse,
  ): MockResponse {
    const rawKey = headerValue(req.headers, 'idempotency-key');
    if (!rawKey || rawKey.length < 8) {
      return this.error(400, 'VALIDATION_ERROR', 'Idempotency-Key header is required (min 8 chars)', { requestId: ctx.requestId });
    }
    const key = `${auth.user.user_id}:${ctx.method}:${ctx.path}:${rawKey}`;
    const bodyHash = JSON.stringify(ctx.body ?? null);
    const existing = this.idempotency.get(key);
    if (existing) {
      if (existing.bodyHash !== bodyHash) {
        return this.error(409, 'IDEMPOTENCY_CONFLICT', 'Idempotency-Key was reused with a different body', {
          requestId: ctx.requestId,
        });
      }
      return this.cloneResponse(existing.response);
    }
    const response = handler();
    if (response.status >= 200 && response.status < 300) {
      this.idempotency.set(key, { bodyHash, response: this.cloneResponse(response) });
    }
    return response;
  }

  private assertOriginAndCsrf(req: MockRequest, session: MockSession | undefined, requestId: string): MockResponse | null {
    const origin = headerValue(req.headers, 'origin');
    const referer = headerValue(req.headers, 'referer');
    let candidate = origin;
    if (!candidate && referer) {
      try {
        candidate = new URL(referer).origin;
      } catch {
        candidate = undefined;
      }
    }
    if (candidate && !this.allowedOrigins.includes(candidate)) {
      return this.error(403, 'FORBIDDEN', 'Origin is not allowed', { requestId });
    }
    const csrf = headerValue(req.headers, 'x-csrf-token');
    if (!session || !csrf || csrf !== session.csrf_token) {
      return this.error(403, 'FORBIDDEN', 'CSRF token missing or invalid', { requestId });
    }
    return null;
  }

  // ---------------------------------------------------------------------------
  // Serializers
  // ---------------------------------------------------------------------------

  private quotaSummary(user: MockUser): QuotaSummary {
    const isAdmin = user.role === 'admin';
    const override = user.quota_override;
    const maxActive = override?.max_active_profiles ?? 99;
    const maxPer = override?.max_per_protocol ?? 99;
    const owned = this.state.profiles.filter(
      (p) => p.user_id === user.user_id && p.base_status !== 'revoked' && p.base_status !== 'failed',
    );
    const byProtocol = Object.fromEntries(PROTOCOLS.map((p) => [p, 0])) as Record<Protocol, number>;
    for (const p of owned) byProtocol[p.protocol] += 1;
    const source: QuotaSummary['source'] =
      override?.max_active_profiles != null || override?.max_per_protocol != null
        ? 'user_override'
        : isAdmin
          ? 'role_default'
          : 'default';
    return {
      max_active_profiles: maxActive,
      max_per_protocol: maxPer,
      active_profiles: owned.length,
      profiles_by_protocol: byProtocol,
      source,
    };
  }

  private publicUser(user: MockUser): User {
    return {
      user_id: user.user_id,
      login: user.login,
      role: user.role,
      billing_role: user.billing_role ?? 'standard',
      status: user.status,
      telegram: {
        linked: user.telegram_user_id !== null,
        telegram_user_id: user.telegram_user_id,
        telegram_username: user.telegram_username,
        linked_at: user.telegram_linked_at,
      },
      quotas: this.quotaSummary(user),
      revision: user.revision,
      created_at: user.created_at,
      updated_at: user.updated_at,
    };
  }

  private adminUser(user: MockUser): AdminUser {
    const activeProfiles = this.state.profiles.filter(
      (p) => p.user_id === user.user_id && p.base_status !== 'revoked' && p.base_status !== 'failed',
    ).length;
    const sessionCount = this.state.sessions.filter((s) => s.user_id === user.user_id && !s.revoked && s.expires_at > this.ms()).length;
    return {
      ...this.publicUser(user),
      group_ids: this.accessGroups().filter((g) => g.user_ids.includes(user.user_id)).map((g) => g.group_id),
      passkeys_count: user.passkeys.length,
      active_profiles: activeProfiles,
      session_count: sessionCount,
      last_login_at: user.last_login_at,
      balance_lmt: this.billingState().balances[user.user_id] ?? 0,
      ...(user.quota_override ? { quota_override: user.quota_override } : {}),
    };
  }

  private effectiveStatus(profile: MockProfile): ProfileStatus {
    if (profile.base_status === 'active') {
      const node = this.nodeById(profile.node_id);
      if (!node || !this.nodeUsable(node) || !this.state.gate_reachable) return 'unavailable';
      return 'active';
    }
    return profile.base_status;
  }

  private publicProfile(profile: MockProfile, opts: { admin?: boolean } = {}): Profile {
    const node = this.nodeById(profile.node_id);
    return {
      profile_id: profile.profile_id,
      credential_id: profile.credential_id,
      ...(opts.admin ? { user_id: profile.user_id } : {}),
      label: profile.label,
      technical_name: profile.technical_name,
      protocol: profile.protocol,
      route: profile.route,
      ...(profile.protocol === 'awg' && profile.route === 'cascade'
        ? { cascade_mode: profile.cascade_mode ?? 'split' }
        : {}),
      node: {
        node_id: profile.node_id,
        display_name: node?.display_name ?? 'unknown',
        slug: node?.slug,
      },
      country: node?.country ?? '',
      admin_only: profile.admin_only,
      status: this.effectiveStatus(profile),
      revision: profile.revision,
      created_at: profile.created_at,
      updated_at: profile.updated_at,
      last_observed_at: profile.last_observed_at,
    };
  }

  private publicOperation(op: MockOperation): Operation {
    return {
      operation_id: op.operation_id,
      type: op.type,
      status: op.status,
      ...(op.user_id ? { user_id: op.user_id } : {}),
      profile_id: op.profile_id,
      credential_id: op.credential_id,
      node_id: op.node_id,
      protocol: op.protocol,
      error: op.error,
      attempts: op.attempts,
      created_at: op.created_at,
      updated_at: op.updated_at,
    };
  }

  private publicRegistration(reg: MockRegistration): RegistrationRequest {
    return {
      registration_id: reg.registration_id,
      user_id: reg.user_id,
      login: reg.login,
      note: reg.note,
      telegram_username: reg.telegram_username,
      telegram_user_id: reg.telegram_user_id,
      status: reg.status,
      reason: reg.reason,
      decided_by: reg.decided_by,
      submitted_at: reg.submitted_at,
      decided_at: reg.decided_at,
    };
  }

  private publicBootstrap(reg: MockRegistration): BootstrapProvisioning {
    const boot: BootstrapProvisioning = { ...reg.bootstrap };
    const profile = boot.profile_id ? this.profileById(boot.profile_id) : undefined;
    if (profile) boot.technical_name = profile.technical_name;
    // Зеркалим контракт CP: pending → not_started, rejected → failed (решение по
    // заявке), approved без профиля → awaiting_node.
    if (reg.status === 'pending' && !boot.profile_id) {
      return { ...boot, status: 'not_started', reason: null };
    }
    if (reg.status === 'rejected' && !boot.profile_id) {
      return { ...boot, status: 'failed', reason: reg.reason ?? 'REGISTRATION_REJECTED' };
    }
    if (reg.status === 'approved' && !boot.profile_id && boot.status === 'not_started') {
      return { ...boot, status: 'awaiting_node' };
    }
    return boot;
  }

  private publicNode(node: MockNode): Node {
    const capabilities: NodeCapability[] = node.capabilities.map((c) => ({
      protocol: c.protocol,
      direct: c.direct,
      cascade_entry: c.cascade_entry,
      cascade_exit: c.cascade_exit,
      split_enabled: c.split_enabled,
      ...(c.max_credentials > 0 ? { max_credentials: c.max_credentials } : {}),
      current_credentials: c.current_credentials,
      capacity_warning_percent: 80,
    }));
    return {
      node_id: node.node_id,
      slug: node.slug,
      display_name: node.display_name,
      country: node.country,
      ip: node.ip ?? null,
      enabled: node.enabled,
      admin_only: node.admin_only,
      billing_exclusive: !!node.billing_exclusive,
      monthly_cost_lmt: node.monthly_cost_lmt ?? 0,
      health: {
        state: node.health_state,
        gate_reachable: node.gate_reachable,
        last_checked: node.last_checked,
        last_error_class: node.last_error_class,
      },
      diagnostics: this.nodeDiagnostic(node),
      capabilities,
      revision: node.revision,
      updated_at: node.updated_at,
    };
  }

  private nodeDisplay(node: MockNode): NodeDisplay {
    const diagnostic = this.nodeDiagnostic(node);
    return {
      node_id: node.node_id,
      display_name: node.display_name,
      country: node.country,
      health: this.nodeEffectiveHealth(node),
      last_checked: diagnostic.checked_at ?? node.last_checked,
    };
  }

  // ---------------------------------------------------------------------------
  // Reconciliation / operations / availability
  // ---------------------------------------------------------------------------

  private reconcile(): void {
    const now = this.ms();
    const iso = this.iso(now);
    for (const op of this.state.operations) {
      if (op.status !== 'pending' && op.status !== 'dispatched') continue;
      if (op._apply_at > now) continue;

      if (op._action === 'switch_cascade') {
        if (!this.state.gate_reachable) continue;
        const proto = op._target_protocol;
        const nodeId = op._target_node_id;
        const node = nodeId ? this.nodeById(nodeId) : undefined;
        if (!proto || !node || !this.nodeUsable(node) || !this.nodeCap(node, proto)?.cascade_exit) {
          op.status = 'failed';
          op.error = { code: 'NODE_UNAVAILABLE', message: 'Target Exit is unavailable' };
          op.attempts = Math.max(1, op.attempts + 1);
          op.updated_at = iso;
          continue;
        }
        const cascade = this.state.cascades[proto];
        cascade.active_node_id = nodeId!;
        cascade.source = 'manual';
        cascade.revision += 1;
        cascade.last_checked = iso;
        op.status = 'applied';
        op.error = null;
        op.attempts = Math.max(1, op.attempts);
        op.updated_at = iso;
        continue;
      }

      const node = op._target_node_id ? this.nodeById(op._target_node_id) : undefined;
      if (!node || !this.nodeUsable(node) || !this.state.gate_reachable) {
        // Узел/Gate недоступен: операция ждёт в очереди, частичных применений нет.
        if (op.status === 'pending') op.status = 'dispatched';
        op.attempts = Math.max(1, op.attempts);
        op.updated_at = iso;
        continue;
      }
      const profile = op._target_profile_id ? this.profileById(op._target_profile_id) : undefined;
      if (!profile) {
        op.status = 'failed';
        op.error = { code: 'PROFILE_NOT_FOUND', message: 'Profile missing' };
        op.updated_at = iso;
        continue;
      }
      if (op._action === 'create') {
        profile.base_status = 'active';
      } else if (op._action === 'rotate') {
        if (profile.base_status === 'revocation_pending' || profile.base_status === 'revoked') {
          op.status = 'failed';
          op.error = { code: 'CREDENTIAL_CONFLICT', message: 'Profile is being revoked' };
          op.updated_at = iso;
          continue;
        }
        if (profile.protocol === 'awg' && profile.route === 'cascade') {
          profile.cascade_mode = op._target_cascade_mode ?? profile.cascade_mode ?? 'split';
        }
        profile.base_status = 'active';
      } else if (op._action === 'revoke') {
        profile.base_status = 'revoked';
      }
      profile.updated_at = iso;
      profile.last_observed_at = iso;
      op.status = 'applied';
      op.error = null;
      op.attempts = Math.max(1, op.attempts);
      op.updated_at = iso;
    }

    for (const reg of this.state.registrations) {
      if (reg.status !== 'approved' || !reg.bootstrap.profile_id) continue;
      const profile = this.profileById(reg.bootstrap.profile_id);
      if (!profile) {
        reg.bootstrap.status = 'failed';
        reg.bootstrap.reason = 'PROFILE_NOT_FOUND';
        continue;
      }
      const status = this.effectiveStatus(profile);
      if (status === 'active') {
        reg.bootstrap.status = 'ready';
      } else if (status === 'revoked' || status === 'failed') {
        reg.bootstrap.status = 'failed';
        reg.bootstrap.reason = reg.bootstrap.reason ?? 'PROFILE_FAILED';
      } else if (status === 'provisioning' || status === 'rotation_pending' || status === 'revocation_pending' || status === 'unavailable') {
        reg.bootstrap.status = 'provisioning';
      }
    }
  }

  private reconcileCascades(role: 'user' | 'admin'): void {
    if (!this.state.gate_reachable) return;
    const nowIso = this.iso();
    for (const protocol of PROTOCOLS) {
      const exits = this.state.nodes.filter(
        (n) =>
          n.enabled &&
          this.visibleTo(n, role) &&
          this.nodeCap(n, protocol)?.cascade_exit === true &&
          this.nodeUsable(n) &&
          n.egress_health === 'healthy',
      );
      const cascade = this.state.cascades[protocol];
      const currentHealthy = cascade.active_node_id
        ? exits.some((n) => n.node_id === cascade.active_node_id)
        : false;
      if (exits.length === 0) {
        if (cascade.active_node_id !== null) {
          cascade.active_node_id = null;
          cascade.revision += 1;
          cascade.last_checked = nowIso;
        }
        continue;
      }
      if (!currentHealthy) {
        const next = exits[0]!;
        if (cascade.active_node_id !== next.node_id) {
          cascade.active_node_id = next.node_id;
          cascade.source = 'gate_failover';
          cascade.revision += 1;
          cascade.last_checked = nowIso;
        }
      }
    }
  }

  private cascadeAvailability(protocol: Protocol, role: 'user' | 'admin'): CascadeAvailability {
    const gateKnown = this.state.gate_reachable;
    const entries = this.state.nodes.filter(
      (n) => n.enabled && this.visibleTo(n, role) && this.nodeCap(n, protocol)?.cascade_entry === true && this.nodeUsable(n),
    );
    const split_enabled = entries.some((n) => this.nodeCap(n, protocol)?.split_enabled === true);
    const entryNodes = entries.map((n) => this.nodeDisplay(n));
    const exitCapable = this.state.nodes.filter(
      (n) => n.enabled && this.visibleTo(n, role) && this.nodeCap(n, protocol)?.cascade_exit === true,
    );
    const healthyExits = exitCapable.filter((n) => this.nodeUsable(n) && n.egress_health === 'healthy');
    const cascade = this.state.cascades[protocol];

    if (!gateKnown) {
      const reason: AvailabilityReason = {
        code: 'GATE_UNREACHABLE',
        message: 'Gate state is unknown',
        node_id: null,
      };
      const exitPool: ExitPoolState = {
        healthy_count: 0,
        degraded: true,
        warning: reason,
        exits: [],
        observed_at: null,
      };
      return {
        available: false,
        degraded: false,
        reason,
        gate_state: 'unknown',
        entry_nodes: entryNodes,
        exit_pool: exitPool,
        active_exit: null,
        split_enabled,
        ...(protocol === 'awg' ? { awg_cascade_modes: false } : {}),
      };
    }

    const exits: ExitState[] = exitCapable.map((n) => ({
      node_id: n.node_id,
      display_name: n.display_name,
      country: n.country,
      node_health: this.nodeEffectiveHealth(n),
      egress_health: n.egress_health,
      active: cascade.active_node_id === n.node_id,
      last_checked: n.last_checked,
    }));

    const healthyCount = healthyExits.length;
    let reason: AvailabilityReason | null = null;
    if (entries.length === 0) {
      reason = { code: 'NO_CASCADE_ENTRY', message: 'No healthy cascade entry node', node_id: null };
    } else if (healthyCount === 0) {
      reason = { code: 'NO_HEALTHY_EXIT', message: 'No healthy Exit in pool', node_id: null };
    } else if (healthyCount === 1) {
      reason = {
        code: 'SINGLE_EXIT_NO_RESERVE',
        message: 'Only one healthy Exit is available; reserve is absent',
        node_id: healthyExits[0]!.node_id,
      };
    }
    const available = entries.length > 0 && healthyCount > 0;
    const poolReason: AvailabilityReason | null =
      healthyCount === 0
        ? { code: 'NO_HEALTHY_EXIT', message: 'No healthy Exit in pool', node_id: null }
        : healthyCount === 1
          ? {
              code: 'SINGLE_EXIT_NO_RESERVE',
              message: 'Only one healthy Exit is available; reserve is absent',
              node_id: healthyExits[0]!.node_id,
            }
          : null;
    const exitPool: ExitPoolState = {
      healthy_count: healthyCount,
      degraded: healthyCount <= 1,
      warning: poolReason,
      exits,
      observed_at: this.iso(),
    };
    const activeNode = cascade.active_node_id ? this.nodeById(cascade.active_node_id) : undefined;
    const activeExit: ActiveExit | null =
      activeNode && healthyExits.some((n) => n.node_id === activeNode.node_id)
        ? {
            node_id: activeNode.node_id,
            display_name: activeNode.display_name,
            country: activeNode.country,
            source: cascade.source,
            egress_health: activeNode.egress_health,
            last_checked: activeNode.last_checked,
          }
        : null;
    return {
      available,
      degraded: healthyCount <= 1,
      reason,
      gate_state: 'known',
      entry_nodes: entryNodes,
      exit_pool: exitPool,
      active_exit: activeExit,
      split_enabled,
      ...(protocol === 'awg'
        ? { awg_cascade_modes: entries.length > 0 && this.state.awg_cascade_modes !== false }
        : {}),
    };
  }

  private directAvailability(protocol: Protocol, role: 'user' | 'admin'): DirectAvailability {
    const capable = this.state.nodes.filter(
      (n) => n.enabled && this.visibleTo(n, role) && this.nodeCap(n, protocol)?.direct === true,
    );
    const healthy = capable.filter((n) => this.nodeUsable(n));
    const available = healthy.length > 0;
    const reason: AvailabilityReason | null = available
      ? null
      : capable.length > 0
        ? { code: 'ALL_DIRECT_UNAVAILABLE', message: 'All direct nodes are unavailable', node_id: null }
        : { code: 'NO_HEALTHY_NODE', message: 'No eligible node for this protocol', node_id: null };
    return {
      available,
      degraded: healthy.some((n) => this.nodeEffectiveHealth(n) === 'degraded'),
      reason,
      nodes: healthy.map((n) => this.nodeDisplay(n)),
    };
  }

  private availabilityFor(role: 'user' | 'admin'): AvailabilityResponse {
    this.reconcileCascades(role);
    return {
      generated_at: this.iso(),
      role,
      protocols: PROTOCOLS.map((protocol) => {
        const entry: AvailabilityResponse['protocols'][number] = {
          protocol,
          direct: this.directAvailability(protocol, role),
        };
        if (supportsRoute(protocol, CASCADE_ROUTE)) {
          entry.cascade = this.cascadeAvailability(protocol, role);
        }
        return entry;
      }),
    };
  }

  // ---------------------------------------------------------------------------
  // Auth handlers
  // ---------------------------------------------------------------------------

  private handleRegister(ctx: { body: unknown; requestId: string }): MockResponse {
    if (!isRecord(ctx.body)) return this.error(400, 'VALIDATION_ERROR', 'Body must be an object', { requestId: ctx.requestId });
    const { login, password, note, telegram_username, telegram_user_id } = ctx.body;
    if (typeof login !== 'string' || !/^[a-zA-Z0-9._-]{3,64}$/.test(login)) {
      return this.error(400, 'VALIDATION_ERROR', 'login must match ^[a-zA-Z0-9._-]{3,64}$', { requestId: ctx.requestId });
    }
    if (typeof password !== 'string' || validatePassword(password)) {
      return this.error(400, 'VALIDATION_ERROR', 'password must be 6..256 characters with at least one letter and one digit', { requestId: ctx.requestId });
    }
    if (note !== undefined && (typeof note !== 'string' || note.length > 500)) {
      return this.error(400, 'VALIDATION_ERROR', 'note must be <= 500 chars', { requestId: ctx.requestId });
    }
    if (telegram_username !== undefined && (typeof telegram_username !== 'string' || telegram_username.length > 64)) {
      return this.error(400, 'VALIDATION_ERROR', 'telegram_username must be <= 64 chars', { requestId: ctx.requestId });
    }
    if (telegram_user_id !== undefined && (typeof telegram_user_id !== 'string' || !/^[0-9]{1,32}$/.test(telegram_user_id))) {
      return this.error(400, 'VALIDATION_ERROR', 'telegram_user_id must be digits', { requestId: ctx.requestId });
    }
    if (this.state.users.some((u) => u.login === login)) {
      return this.error(409, 'USERNAME_TAKEN', 'Login is already taken', { requestId: ctx.requestId });
    }
    if (
      telegram_user_id !== undefined &&
      this.state.users.some((u) => u.telegram_user_id === telegram_user_id && u.telegram_linked_at !== null)
    ) {
      return this.error(409, 'TELEGRAM_ALREADY_LINKED', 'Telegram ID is already linked', { requestId: ctx.requestId });
    }
    const nowIso = this.iso();
    const userId = this.nextUuid();
    const user: MockUser = {
      user_id: userId,
      login,
      password,
      role: 'user',
      status: 'pending_approval',
      telegram_user_id: null,
      telegram_username: typeof telegram_username === 'string' ? telegram_username : null,
      telegram_linked_at: null,
      passkeys: [],
      quota_override: null,
      revision: 1,
      created_at: nowIso,
      updated_at: nowIso,
      last_login_at: null,
    };
    this.state.users.push(user);
    const reg: MockRegistration = {
      registration_id: this.nextUuid(),
      user_id: userId,
      login,
      note: typeof note === 'string' ? note : null,
      telegram_username: typeof telegram_username === 'string' ? telegram_username : null,
      telegram_user_id: typeof telegram_user_id === 'string' ? telegram_user_id : null,
      status: 'pending',
      reason: null,
      decided_by: null,
      submitted_at: nowIso,
      decided_at: null,
      bootstrap: {
        status: 'not_started',
        protocol: 'awg',
        route: 'direct',
        profile_id: null,
        node_id: null,
        node_display_name: null,
        country: null,
        operation_id: null,
        reason: null,
      },
    };
    this.state.registrations.push(reg);
    this.addAudit(null, 'registration.submit', { type: 'registration', id: reg.registration_id }, 'success', ctx.requestId, {
      metadata: { login },
    });
    return this.json(201, {
      user_id: userId,
      login,
      status: 'pending_approval',
      registration: this.publicRegistration(reg),
    });
  }

  private handleLogin(ctx: { body: unknown; requestId: string }): MockResponse {
    const fail = this.failResponse('login', ctx.requestId);
    if (fail) return fail;
    if (!isRecord(ctx.body) || typeof ctx.body.login !== 'string' || typeof ctx.body.password !== 'string') {
      return this.error(400, 'VALIDATION_ERROR', 'login and password are required', { requestId: ctx.requestId });
    }
    const login = ctx.body.login;
    const password = ctx.body.password;
    const user = this.state.users.find((u) => u.login === login);
    if (!user || user.password !== password) {
      return this.error(401, 'INVALID_CREDENTIALS', 'Invalid login or password', { requestId: ctx.requestId });
    }
    if (user.status === 'suspended' || user.status === 'rejected') {
      return this.error(403, 'FORBIDDEN', 'Account is suspended or rejected', { requestId: ctx.requestId });
    }
    user.last_login_at = this.iso();
    const { session, accessToken } = this.createSession(user, this.ms());
    this.addAudit({ user_id: user.user_id, login: user.login, role: user.role }, 'auth.login', { type: 'session', id: session.session_id }, 'success', ctx.requestId);
    return this.json(200, this.sessionResponse(user, accessToken, session), {
      'Set-Cookie': this.cookieHeaders(session),
      'Cache-Control': 'no-store',
    });
  }

  private sessionFromRefreshCookie(req: MockRequest): { session?: MockSession; rawToken?: string } {
    const cookies = parseCookies(headerValue(req.headers, 'cookie'));
    const rawToken = cookies.avari_refresh;
    if (!rawToken) return {};
    const session = this.state.sessions.find(
      (s) => s.refresh_token === rawToken || s.used_refresh_tokens.includes(rawToken),
    );
    return { session, rawToken };
  }

  private revokeFamily(familyId: string): void {
    for (const s of this.state.sessions) {
      if (s.family_id === familyId) {
        s.revoked = true;
      }
    }
  }

  private handleRefresh(req: MockRequest, ctx: { requestId: string }): MockResponse {
    const fail = this.failResponse('refresh', ctx.requestId);
    if (fail) return fail;
    const { session, rawToken } = this.sessionFromRefreshCookie(req);
    if (!session || !rawToken) {
      return this.error(401, 'UNAUTHENTICATED', 'Refresh cookie is missing or unknown', { requestId: ctx.requestId });
    }
    const csrfError = this.assertOriginAndCsrf(req, session, ctx.requestId);
    if (csrfError) return csrfError;
    if (session.revoked || session.expires_at <= this.ms()) {
      return this.error(401, 'SESSION_EXPIRED', 'Session is revoked or expired', {
        requestId: ctx.requestId,
        headers: { 'Set-Cookie': this.clearCookieHeaders() },
      });
    }
    if (session.used_refresh_tokens.includes(rawToken)) {
      // Refresh reuse detection: отзываем всё семейство сессии.
      this.revokeFamily(session.family_id);
      return this.error(401, 'SESSION_EXPIRED', 'Refresh token reuse detected; session family revoked', {
        requestId: ctx.requestId,
        headers: { 'Set-Cookie': this.clearCookieHeaders() },
      });
    }
    if (session.refresh_token !== rawToken) {
      return this.error(401, 'UNAUTHENTICATED', 'Refresh token does not match session', { requestId: ctx.requestId });
    }
    const user = this.userById(session.user_id);
    if (!user) return this.error(401, 'SESSION_EXPIRED', 'User not found', { requestId: ctx.requestId });

    session.used_refresh_tokens.push(rawToken);
    session.refresh_token = `EXAMPLE_ONLY_REFRESH_${session.session_id}_${this.state.sequence++}`;
    session.csrf_token = `EXAMPLE_CSRF_${this.nextUuid()}`;
    const accessToken = this.issueAccessToken(user, session, session.auth_time);
    return this.json(200, this.sessionResponse(user, accessToken, session), {
      'Set-Cookie': this.cookieHeaders(session),
      'Cache-Control': 'no-store',
    });
  }

  private handleLogout(req: MockRequest, ctx: { requestId: string }): MockResponse {
    const { session, rawToken } = this.sessionFromRefreshCookie(req);
    if (!session || !rawToken) {
      return this.error(401, 'UNAUTHENTICATED', 'Refresh cookie is missing', { requestId: ctx.requestId });
    }
    const csrfError = this.assertOriginAndCsrf(req, session, ctx.requestId);
    if (csrfError) return csrfError;
    if (session.revoked) {
      return this.error(401, 'SESSION_EXPIRED', 'Session already revoked', { requestId: ctx.requestId });
    }
    session.revoked = true;
    this.revokeFamily(session.family_id);
    return {
      status: 204,
      headers: { 'Set-Cookie': this.clearCookieHeaders(), 'Cache-Control': 'no-store' },
    };
  }

  private handleStepUpOtpRequest(req: MockRequest, ctx: { body: unknown; requestId: string }): MockResponse {
    const auth = this.resolveAuth(req);
    if (!auth.ok) return auth.response;
    const denied = this.requireApproved(auth.user);
    if (denied) return denied;
    if (!auth.user.telegram_user_id) {
      return this.error(409, 'TELEGRAM_NOT_LINKED', 'Telegram account is not linked', { requestId: ctx.requestId });
    }
    const summary = isRecord(ctx.body) && typeof ctx.body.summary === 'string' ? ctx.body.summary.trim().slice(0, 200) : '';
    for (const ch of this.stepUpChallenges.values()) {
      if (ch.user_id === auth.user.user_id && ch.session_id === auth.session.session_id && ch.status === 'pending') {
        ch.status = 'cancelled';
      }
    }
    const id = this.nextUuid();
    const now = this.ms();
    const expiresAt = now + STEP_UP_OTP_TTL_MS;
    this.stepUpChallenges.set(id, {
      challenge_id: id,
      user_id: auth.user.user_id,
      session_id: auth.session.session_id,
      summary,
      code: MOCK_STEP_UP_CODE,
      attempts: 0,
      status: 'pending',
      failure_reason: '',
      created_at: now,
      expires_at: expiresAt,
    });
    return this.json(
      201,
      {
        challenge_id: id,
        expires_at: this.iso(expiresAt),
        resend_after_seconds: 30,
        bot_username: 'avari_test_bot',
        delivery: 'direct',
      },
      { 'Cache-Control': 'no-store' },
    );
  }

  private ownedStepUpChallenge(req: MockRequest, requestId: string, challengeId: string) {
    const auth = this.resolveAuth(req);
    if (!auth.ok) return { ok: false as const, response: auth.response };
    const denied = this.requireApproved(auth.user);
    if (denied) return { ok: false as const, response: denied };
    const challenge = this.stepUpChallenges.get(challengeId);
    if (!challenge || challenge.user_id !== auth.user.user_id || challenge.session_id !== auth.session.session_id) {
      return { ok: false as const, response: this.error(404, 'NOT_FOUND', 'Resource not found', { requestId }) };
    }
    if (challenge.status === 'pending' && challenge.expires_at <= this.ms()) {
      challenge.status = 'expired';
      challenge.failure_reason = 'expired';
    }
    return { ok: true as const, auth, challenge };
  }

  private handleStepUpOtpStatus(req: MockRequest, ctx: { requestId: string }, challengeId: string): MockResponse {
    const owned = this.ownedStepUpChallenge(req, ctx.requestId, challengeId);
    if (!owned.ok) return owned.response;
    const { challenge } = owned;
    return this.json(
      200,
      {
        challenge_id: challenge.challenge_id,
        status: challenge.status,
        expires_at: this.iso(challenge.expires_at),
        ...(challenge.failure_reason ? { failure_reason: challenge.failure_reason } : {}),
      },
      { 'Cache-Control': 'no-store' },
    );
  }

  private handleStepUpOtpCancel(req: MockRequest, ctx: { requestId: string }, challengeId: string): MockResponse {
    const owned = this.ownedStepUpChallenge(req, ctx.requestId, challengeId);
    if (!owned.ok) return owned.response;
    const { challenge } = owned;
    if (challenge.status === 'pending' || challenge.status === 'confirmed') {
      challenge.status = 'cancelled';
      challenge.failure_reason = 'cancelled';
    }
    return { status: 204, headers: { 'Cache-Control': 'no-store' } };
  }

  private handleStepUp(req: MockRequest, ctx: { body: unknown; requestId: string }): MockResponse {
    const auth = this.resolveAuth(req);
    if (!auth.ok) return auth.response;
    const denied = this.requireApproved(auth.user);
    if (denied) return denied;
    if (
      !isRecord(ctx.body) ||
      (ctx.body.method !== 'password' &&
        ctx.body.method !== 'passkey' &&
        ctx.body.method !== 'telegram_otp' &&
        ctx.body.method !== 'telegram_confirm')
    ) {
      return this.error(400, 'VALIDATION_ERROR', 'unsupported step-up method', { requestId: ctx.requestId });
    }
    if (ctx.body.method === 'password') {
      if (typeof ctx.body.password !== 'string' || ctx.body.password !== auth.user.password) {
        return this.error(401, 'INVALID_CREDENTIALS', 'Invalid password for step-up', { requestId: ctx.requestId });
      }
    } else if (ctx.body.method === 'passkey') {
      const challengeId = ctx.body.challenge_id;
      const credential = ctx.body.credential;
      const challenge =
        typeof challengeId === 'string'
          ? this.state.challenges.find(
              (c) =>
                c.challenge_id === challengeId &&
                c.purpose === 'login' &&
                c.user_id === auth.user.user_id &&
                !c.used &&
                c.expires_at > this.ms(),
            )
          : undefined;
      if (!challenge || !isRecord(credential) || typeof credential.id !== 'string' || auth.user.passkeys.length === 0) {
        return this.error(401, 'INVALID_CREDENTIALS', 'Passkey assertion for step-up is invalid or expired', {
          requestId: ctx.requestId,
        });
      }
      challenge.used = true;
    } else {
      const challengeId = typeof ctx.body.challenge_id === 'string' ? ctx.body.challenge_id : '';
      const challenge = this.stepUpChallenges.get(challengeId);
      if (!challenge || challenge.user_id !== auth.user.user_id || challenge.session_id !== auth.session.session_id) {
        return this.error(401, 'INVALID_CODE', 'Invalid or expired confirmation', { requestId: ctx.requestId });
      }
      if (challenge.status === 'pending' && challenge.expires_at <= this.ms()) {
        challenge.status = 'expired';
        challenge.failure_reason = 'expired';
      }
      if (ctx.body.method === 'telegram_otp') {
        if (challenge.status !== 'pending') {
          return this.error(401, 'INVALID_CODE', 'Invalid or expired code', { requestId: ctx.requestId });
        }
        if (typeof ctx.body.code !== 'string' || ctx.body.code.trim() !== challenge.code) {
          challenge.attempts += 1;
          if (challenge.attempts >= 5) {
            challenge.status = 'failed';
            challenge.failure_reason = 'too_many_attempts';
          }
          return this.error(401, 'INVALID_CODE', 'Invalid or expired code', { requestId: ctx.requestId });
        }
        challenge.status = 'consumed';
      } else {
        if (challenge.status !== 'confirmed' && challenge.status !== 'consumed') {
          return this.error(401, 'INVALID_CODE', 'Confirmation is not approved yet', { requestId: ctx.requestId });
        }
        challenge.status = 'consumed';
      }
    }
    const now = this.ms();
    auth.session.auth_time = now;
    const accessToken = this.issueAccessToken(auth.user, auth.session, now);
    this.addAudit(
      { user_id: auth.user.user_id, login: auth.user.login, role: auth.user.role },
      'auth.step_up',
      { type: 'user', id: auth.user.user_id },
      'success',
      ctx.requestId,
    );
    return this.json(
      200,
      { access_token: accessToken, token_type: 'Bearer', expires_in: Math.floor(ACCESS_TTL_MS / 1000), auth_time: this.iso(now) },
      { 'Cache-Control': 'no-store' },
    );
  }

  private handleGetMe(req: MockRequest, _ctx: { requestId: string }): MockResponse {
    const auth = this.resolveAuth(req);
    if (!auth.ok) return auth.response;
    const reg = this.registrationByUser(auth.user.user_id);
    const registrationStatus = reg
      ? reg.status === 'pending'
        ? 'pending'
        : reg.status === 'approved'
          ? 'approved'
          : 'rejected'
      : 'not_required';
    return this.json(200, {
      ...this.publicUser(auth.user),
      auth_time: this.iso(auth.token.auth_time),
      registration_status: registrationStatus,
    });
  }

  private handleGetMyRegistration(req: MockRequest, ctx: { requestId: string }): MockResponse {
    const auth = this.resolveAuth(req);
    if (!auth.ok) return auth.response;
    const reg = this.registrationByUser(auth.user.user_id);
    if (!reg) return this.error(404, 'REGISTRATION_NOT_FOUND', 'Registration not found', { requestId: ctx.requestId });
    return this.json(200, { registration: this.publicRegistration(reg), bootstrap: this.publicBootstrap(reg) });
  }

  private handleRecordVisit(req: MockRequest, ctx: { body: unknown; requestId: string }): MockResponse {
    const auth = this.resolveAuth(req);
    if (!auth.ok) return auth.response;
    if (auth.user.status !== 'active') {
      return this.error(403, 'APPROVAL_REQUIRED', 'Account approval is required', { requestId: ctx.requestId });
    }
    const surface = isRecord(ctx.body) && typeof ctx.body.surface === 'string' ? ctx.body.surface : '';
    if (surface !== 'cabinet' && surface !== 'tma') {
      return this.error(400, 'VALIDATION_ERROR', 'surface must be cabinet or tma', { requestId: ctx.requestId });
    }
    return this.json(200, { surface, first_visit: true });
  }

  // ---------------------------------------------------------------------------
  // Passkeys / Telegram / password recovery
  // ---------------------------------------------------------------------------

  private handlePasskeyLoginOptions(ctx: { body: unknown; requestId: string }): MockResponse {
    const login = isRecord(ctx.body) && typeof ctx.body.login === 'string' ? ctx.body.login : undefined;
    const user = login ? this.state.users.find((u) => u.login === login) : undefined;
    const challengeId = this.nextUuid();
    this.state.challenges.push({
      challenge_id: challengeId,
      user_id: user?.user_id ?? null,
      purpose: 'login',
      expires_at: this.ms() + 5 * 60_000,
      used: false,
    });
    return this.json(
      200,
      {
        challenge_id: challengeId,
        publicKey: {
          challenge: `EXAMPLE_CHALLENGE_${challengeId}`,
          rpId: 'cp.avari.dev',
          timeout: 60_000,
          userVerification: 'preferred',
          allowCredentials: user
            ? user.passkeys.map((p) => ({ type: 'public-key', id: base64Url(p.passkey_id) }))
            : [],
          _mock: true,
        },
        expires_at: this.iso(this.ms() + 5 * 60_000),
      },
      { 'Cache-Control': 'no-store' },
    );
  }

  private handlePasskeyLoginVerify(ctx: { body: unknown; requestId: string }): MockResponse {
    if (!isRecord(ctx.body) || typeof ctx.body.challenge_id !== 'string' || !isRecord(ctx.body.credential)) {
      return this.error(400, 'VALIDATION_ERROR', 'challenge_id and credential are required', { requestId: ctx.requestId });
    }
    const challengeId = ctx.body.challenge_id;
    const challenge = this.state.challenges.find((c) => c.challenge_id === challengeId && c.purpose === 'login');
    if (!challenge || challenge.used || challenge.expires_at <= this.ms() || !challenge.user_id) {
      return this.error(401, 'INVALID_CREDENTIALS', 'Passkey assertion is invalid or expired', { requestId: ctx.requestId });
    }
    const user = this.userById(challenge.user_id);
    if (!user || user.passkeys.length === 0) {
      return this.error(401, 'INVALID_CREDENTIALS', 'No passkey registered', { requestId: ctx.requestId });
    }
    if (user.status === 'suspended') return this.error(403, 'FORBIDDEN', 'Account is suspended', { requestId: ctx.requestId });
    challenge.used = true;
    user.passkeys[0]!.last_used_at = this.iso();
    user.last_login_at = this.iso();
    const { session, accessToken } = this.createSession(user, this.ms());
    return this.json(200, this.sessionResponse(user, accessToken, session), {
      'Set-Cookie': this.cookieHeaders(session),
      'Cache-Control': 'no-store',
    });
  }

  private handlePasskeyRegisterOptions(req: MockRequest, ctx: { body: unknown; requestId: string }): MockResponse {
    const auth = this.resolveAuth(req);
    if (!auth.ok) return auth.response;
    const denied = this.requireApproved(auth.user);
    if (denied) return denied;
    if (isRecord(ctx.body) && ctx.body.label !== undefined && (typeof ctx.body.label !== 'string' || ctx.body.label.length > 64)) {
      return this.error(400, 'VALIDATION_ERROR', 'label must be <= 64 chars', { requestId: ctx.requestId });
    }
    const challengeId = this.nextUuid();
    this.state.challenges.push({
      challenge_id: challengeId,
      user_id: auth.user.user_id,
      purpose: 'register',
      expires_at: this.ms() + 5 * 60_000,
      used: false,
    });
    return this.json(
      200,
      {
        challenge_id: challengeId,
        publicKey: {
          challenge: `EXAMPLE_CHALLENGE_${challengeId}`,
          rp: { name: 'Avari Keys', id: 'cp.avari.dev' },
          user: { id: base64Url(auth.user.user_id), name: auth.user.login, displayName: auth.user.login },
          pubKeyCredParams: [{ type: 'public-key', alg: -7 }],
          timeout: 60_000,
          attestation: 'none',
          authenticatorSelection: { residentKey: 'preferred', userVerification: 'preferred' },
          _mock: true,
        },
        expires_at: this.iso(this.ms() + 5 * 60_000),
      },
      { 'Cache-Control': 'no-store' },
    );
  }

  private handlePasskeyRegisterVerify(req: MockRequest, ctx: { body: unknown; requestId: string }): MockResponse {
    const auth = this.resolveAuth(req);
    if (!auth.ok) return auth.response;
    const denied = this.requireApproved(auth.user);
    if (denied) return denied;
    if (!isRecord(ctx.body) || typeof ctx.body.challenge_id !== 'string' || !isRecord(ctx.body.credential)) {
      return this.error(400, 'VALIDATION_ERROR', 'challenge_id and credential are required', { requestId: ctx.requestId });
    }
    const challengeId = ctx.body.challenge_id;
    const rawLabel = ctx.body.label;
    const challenge = this.state.challenges.find(
      (c) => c.challenge_id === challengeId && c.purpose === 'register' && c.user_id === auth.user.user_id,
    );
    if (!challenge || challenge.used || challenge.expires_at <= this.ms()) {
      return this.error(401, 'INVALID_CREDENTIALS', 'Passkey attestation is invalid or expired', { requestId: ctx.requestId });
    }
    const label = typeof rawLabel === 'string' && rawLabel.trim() ? rawLabel.trim() : 'Passkey';
    challenge.used = true;
    const passkey = {
      passkey_id: this.nextUuid(),
      label,
      created_at: this.iso(),
      last_used_at: null,
    };
    auth.user.passkeys.push(passkey);
    this.addAudit({ user_id: auth.user.user_id, login: auth.user.login, role: auth.user.role }, 'passkey.register', { type: 'passkey', id: passkey.passkey_id }, 'success', ctx.requestId);
    return this.json(201, passkey);
  }

  private handleListPasskeys(req: MockRequest, _ctx: { requestId: string }): MockResponse {
    const auth = this.resolveAuth(req);
    if (!auth.ok) return auth.response;
    const denied = this.requireApproved(auth.user);
    if (denied) return denied;
    return this.json(200, { items: auth.user.passkeys });
  }

  private handleDeletePasskey(req: MockRequest, ctx: { requestId: string; method: string }, passkeyId: string): MockResponse {
    const auth = this.resolveAuth(req);
    if (!auth.ok) return auth.response;
    const denied = this.requireApproved(auth.user);
    if (denied) return denied;
    const idx = auth.user.passkeys.findIndex((p) => p.passkey_id === passkeyId);
    if (idx < 0) return this.error(404, 'PASSKEY_NOT_FOUND', 'Passkey not found', { requestId: ctx.requestId });
    auth.user.passkeys.splice(idx, 1);
    this.addAudit({ user_id: auth.user.user_id, login: auth.user.login, role: auth.user.role }, 'passkey.delete', { type: 'passkey', id: passkeyId }, 'success', ctx.requestId);
    return { status: 204, headers: {} };
  }

  private validateInitData(initData: unknown): { ok: true; userId: string; username: string | null; authDate: number } | { ok: false } {
    if (typeof initData !== 'string' || !initData.trim()) return { ok: false };
    const params = new URLSearchParams(initData);
    const userRaw = params.get('user');
    const hash = params.get('hash');
    const queryId = params.get('query_id');
    const authDateRaw = params.get('auth_date');
    if (!userRaw || !hash || !queryId || !authDateRaw) return { ok: false };
    // Mock проверяет структуру и свежесть; реальный CP проверяет HMAC-SHA256(bot token).
    if (!hash.startsWith('mock-')) return { ok: false };
    const authDate = Number.parseInt(authDateRaw, 10);
    if (!Number.isFinite(authDate)) return { ok: false };
    const nowSec = Math.floor(this.ms() / 1000);
    if (nowSec - authDate > INIT_DATA_TTL_SECONDS || authDate - nowSec > 60) return { ok: false };
    let user: unknown;
    try {
      user = JSON.parse(userRaw);
    } catch {
      return { ok: false };
    }
    if (!isRecord(user) || user.id === undefined || user.id === null) return { ok: false };
    const userId = String(user.id);
    if (!/^[0-9]+$/.test(userId)) return { ok: false };
    return { ok: true, userId, username: typeof user.username === 'string' ? user.username : null, authDate };
  }

  private handleTelegramInitData(ctx: { body: unknown; requestId: string }): MockResponse {
    const fail = this.failResponse('telegram', ctx.requestId);
    if (fail) return fail;
    if (!isRecord(ctx.body) || typeof ctx.body.init_data !== 'string') {
      return this.error(400, 'VALIDATION_ERROR', 'init_data is required', { requestId: ctx.requestId });
    }
    const parsed = this.validateInitData(ctx.body.init_data);
    if (!parsed.ok) {
      return this.error(401, 'INVALID_INIT_DATA', 'Invalid or expired Telegram initData', { requestId: ctx.requestId });
    }
    const user = this.state.users.find((u) => u.telegram_user_id === parsed.userId);
    if (!user) {
      return this.error(409, 'TELEGRAM_NOT_LINKED', 'Telegram ID is not linked to a web account', { requestId: ctx.requestId });
    }
    if (user.status === 'suspended') return this.error(403, 'FORBIDDEN', 'Account is suspended', { requestId: ctx.requestId });
    user.last_login_at = this.iso();
    const { session, accessToken } = this.createSession(user, this.ms());
    this.addAudit({ user_id: user.user_id, login: user.login, role: user.role }, 'auth.telegram', { type: 'session', id: session.session_id }, 'success', ctx.requestId);
    return this.json(200, this.sessionResponse(user, accessToken, session), {
      'Set-Cookie': this.cookieHeaders(session),
      'Cache-Control': 'no-store',
    });
  }

  private handleTelegramLink(ctx: { body: unknown; requestId: string }): MockResponse {
    if (!isRecord(ctx.body) || typeof ctx.body.init_data !== 'string' || typeof ctx.body.code !== 'string') {
      return this.error(400, 'VALIDATION_ERROR', 'init_data and code are required', { requestId: ctx.requestId });
    }
    const parsed = this.validateInitData(ctx.body.init_data);
    if (!parsed.ok) {
      return this.error(401, 'INVALID_INIT_DATA', 'Invalid or expired Telegram initData', { requestId: ctx.requestId });
    }
    const rawCode = ctx.body.code;
    if (rawCode.length < 6 || rawCode.length > 64) {
      return this.error(400, 'VALIDATION_ERROR', 'code length is invalid', { requestId: ctx.requestId });
    }
    const code = this.state.codes.find(
      (c) => c.purpose === 'telegram_link' && c.code === rawCode && !c.used && c.expires_at > this.ms(),
    );
    if (!code) return this.error(401, 'INVALID_CODE', 'Invalid or expired link code', { requestId: ctx.requestId });
    const owner = this.userById(code.user_id);
    if (!owner) return this.error(401, 'INVALID_CODE', 'Link code owner not found', { requestId: ctx.requestId });
    const occupied = this.state.users.find(
      (u) => u.telegram_user_id === parsed.userId && u.user_id !== owner.user_id,
    );
    if (occupied) {
      return this.error(409, 'TELEGRAM_ALREADY_LINKED', 'Telegram ID is already linked to another account', { requestId: ctx.requestId });
    }
    code.used = true;
    const nowIso = this.iso();
    owner.telegram_user_id = parsed.userId;
    owner.telegram_username = parsed.username;
    owner.telegram_linked_at = nowIso;
    owner.updated_at = nowIso;
    owner.last_login_at = nowIso;
    owner.revision += 1;
    this.addAudit({ user_id: owner.user_id, login: owner.login, role: owner.role }, 'telegram.link', { type: 'user', id: owner.user_id }, 'success', ctx.requestId);
    const { session, accessToken } = this.createSession(owner, this.ms());
    return this.json(
      200,
      {
        user_id: owner.user_id,
        linked: true,
        telegram_user_id: parsed.userId,
        telegram_username: parsed.username,
        linked_at: nowIso,
        session: this.sessionResponse(owner, accessToken, session),
      },
      {
        'Set-Cookie': this.cookieHeaders(session),
        'Cache-Control': 'no-store',
      },
    );
  }

  private handleCreateTelegramLinkCode(req: MockRequest, ctx: { requestId: string }): MockResponse {
    const auth = this.resolveAuth(req);
    if (!auth.ok) return auth.response;
    const denied = this.requireApproved(auth.user);
    if (denied) return denied;
    const code = `LINK-${this.nextUuid().replace(/-/g, '').slice(-6).toUpperCase()}`;
    const expiresAt = this.ms() + 10 * 60_000;
    this.state.codes.push({ code, purpose: 'telegram_link', user_id: auth.user.user_id, expires_at: expiresAt, used: false });
    this.addAudit({ user_id: auth.user.user_id, login: auth.user.login, role: auth.user.role }, 'telegram.link_code', { type: 'user', id: auth.user.user_id }, 'success', ctx.requestId);
    return this.json(201, { code, expires_at: this.iso(expiresAt) }, { 'Cache-Control': 'no-store' });
  }

  private handleGetAvailabilityNotifications(req: MockRequest, _ctx: { requestId: string }): MockResponse {
    const auth = this.resolveAuth(req);
    if (!auth.ok) return auth.response;
    const denied = this.requireApproved(auth.user);
    if (denied) return denied;
    return this.json(200, { enabled: !this.availabilityNotificationsDisabled.has(auth.user.user_id) });
  }

  private handleUpdateAvailabilityNotifications(req: MockRequest, ctx: { method: string; path: string; body: unknown; requestId: string }): MockResponse {
    const auth = this.resolveAuth(req);
    if (!auth.ok) return auth.response;
    const denied = this.requireApproved(auth.user);
    if (denied) return denied;
    if (!isRecord(ctx.body) || typeof ctx.body.enabled !== 'boolean') {
      return this.error(400, 'VALIDATION_ERROR', 'enabled is required', { requestId: ctx.requestId });
    }
    const enabled = ctx.body.enabled;
    if (enabled) this.availabilityNotificationsDisabled.delete(auth.user.user_id);
    else this.availabilityNotificationsDisabled.add(auth.user.user_id);
    this.addAudit({ user_id: auth.user.user_id, login: auth.user.login, role: auth.user.role }, 'availability_notifications.updated', { type: 'user', id: auth.user.user_id }, 'success', ctx.requestId);
    return this.json(200, { enabled });
  }

  private handleUnlinkTelegram(req: MockRequest, ctx: { method: string; path: string; body: unknown; requestId: string }): MockResponse {
    const auth = this.resolveAuth(req);
    if (!auth.ok) return auth.response;
    const denied = this.requireApproved(auth.user);
    if (denied) return denied;
    return this.withIdempotency(auth, ctx, req, () => {
      if (!auth.user.telegram_user_id) {
        return this.error(409, 'TELEGRAM_NOT_LINKED', 'Telegram ID is not linked', { requestId: ctx.requestId });
      }
      auth.user.telegram_user_id = null;
      auth.user.telegram_username = null;
      auth.user.telegram_linked_at = null;
      auth.user.updated_at = this.iso();
      auth.user.revision += 1;
      this.addAudit({ user_id: auth.user.user_id, login: auth.user.login, role: auth.user.role }, 'telegram.unlink', { type: 'user', id: auth.user.user_id }, 'success', ctx.requestId);
      return { status: 204, headers: {} };
    });
  }


  // ---------------------------------------------------------------------------
  // MCP agents (MVP): tokens + pending create-profile actions
  // ---------------------------------------------------------------------------

  private mcpTokenView(t: {
    id: string;
    name: string;
    created_at: string;
    expires_at: number;
    revoked_at: string | null;
    last_used_at: string | null;
  }) {
    return {
      id: t.id,
      name: t.name,
      created_at: t.created_at,
      expires_at: new Date(t.expires_at).toISOString(),
      revoked_at: t.revoked_at,
      last_used_at: t.last_used_at,
      active: t.revoked_at === null && t.expires_at > this.ms(),
    };
  }

  private mcpActionView(a: {
    action_id: string;
    tool: string;
    status: 'pending' | 'accepted' | 'failed' | 'rejected' | 'expired';
    summary: string;
    created_at: string;
    expires_at: number;
    decided_at: string | null;
    profile_id?: string;
    operation_id?: string;
    error?: { code: string; message: string };
  }) {
    return {
      action_id: a.action_id,
      tool: a.tool,
      status: a.status,
      summary: a.summary,
      created_at: a.created_at,
      expires_at: new Date(a.expires_at).toISOString(),
      decided_at: a.decided_at,
      ...(a.profile_id ? { profile_id: a.profile_id } : {}),
      ...(a.operation_id ? { operation_id: a.operation_id } : {}),
      ...(a.error ? { error: a.error } : {}),
    };
  }

  private expireMcpActions(filter: { userId?: string; tokenId?: string; force?: boolean } = {}): void {
    const now = this.ms();
    for (const a of this.mcpActions.values()) {
      if (a.status !== 'pending') continue;
      if (!filter.force && a.expires_at > now) continue;
      if (filter.userId && a.user_id !== filter.userId) continue;
      if (filter.tokenId && a.token_id !== filter.tokenId) continue;
      a.status = 'expired';
      a.decided_at = this.iso();
    }
  }

  private handleListMcpTokens(req: MockRequest, _ctx: { requestId: string }): MockResponse {
    const auth = this.resolveAuth(req);
    if (!auth.ok) return auth.response;
    const denied = this.requireApproved(auth.user);
    if (denied) return denied;
    this.expireMcpActions();
    const items = Array.from(this.mcpTokens.values())
      .filter((t) => t.user_id === auth.user.user_id)
      .sort((a, b) => b.created_at.localeCompare(a.created_at))
      .map((t) => this.mcpTokenView(t));
    return this.json(200, { items }, { 'Cache-Control': 'no-store' });
  }

  private handleCreateMcpToken(req: MockRequest, ctx: { body: unknown; requestId: string }): MockResponse {
    const auth = this.resolveAuth(req);
    if (!auth.ok) return auth.response;
    const denied = this.requireApproved(auth.user);
    if (denied) return denied;
    const body = ctx.body;
    if (!isRecord(body) || typeof body.name !== 'string') {
      return this.error(400, 'VALIDATION_ERROR', 'name is required', { requestId: ctx.requestId });
    }
    const name = body.name.trim();
    if (!name || name.length > 64 || /[\u0000-\u001f\u007f]/.test(name)) {
      return this.error(400, 'VALIDATION_ERROR', 'name must be 1..64 characters', { requestId: ctx.requestId });
    }
    const id = this.nextUuid();
    const raw = `avm_mock_${id.replace(/-/g, '')}`;
    const now = this.iso();
    const expiresAt = this.ms() + 90 * 24 * 3600 * 1000;
    this.mcpTokens.set(id, {
      id,
      user_id: auth.user.user_id,
      name,
      token: raw,
      created_at: now,
      expires_at: expiresAt,
      revoked_at: null,
      last_used_at: null,
      call_count: 0,
    });
    this.addAudit(
      { user_id: auth.user.user_id, login: auth.user.login, role: auth.user.role },
      'mcp_token.issue',
      { type: 'mcp_token', id },
      'success',
      ctx.requestId,
      { metadata: { name } },
    );
    return this.json(
      201,
      { id, name, token: raw, created_at: now, expires_at: new Date(expiresAt).toISOString() },
      { 'Cache-Control': 'no-store' },
    );
  }

  private handleRevokeMcpToken(req: MockRequest, ctx: { requestId: string }, tokenId: string): MockResponse {
    const auth = this.resolveAuth(req);
    if (!auth.ok) return auth.response;
    const denied = this.requireApproved(auth.user);
    if (denied) return denied;
    const token = this.mcpTokens.get(tokenId);
    if (!token || token.user_id !== auth.user.user_id) {
      return this.error(404, 'MCP_TOKEN_NOT_FOUND', 'MCP token not found', { requestId: ctx.requestId });
    }
    if (!token.revoked_at) token.revoked_at = this.iso();
    this.expireMcpActions({ tokenId, force: true });
    this.addAudit(
      { user_id: auth.user.user_id, login: auth.user.login, role: auth.user.role },
      'mcp_token.revoke',
      { type: 'mcp_token', id: tokenId },
      'success',
      ctx.requestId,
    );
    return { status: 204, headers: { 'Cache-Control': 'no-store' } };
  }

  private handleListMcpActions(
    req: MockRequest,
    ctx: { requestId: string; query: URLSearchParams },
  ): MockResponse {
    const auth = this.resolveAuth(req);
    if (!auth.ok) return auth.response;
    const denied = this.requireApproved(auth.user);
    if (denied) return denied;
    this.expireMcpActions({ userId: auth.user.user_id });
    const status = ctx.query.get('status');
    if (status && !['pending', 'accepted', 'failed', 'rejected', 'expired'].includes(status)) {
      return this.error(400, 'VALIDATION_ERROR', 'invalid status', { requestId: ctx.requestId });
    }
    const items = Array.from(this.mcpActions.values())
      .filter((a) => a.user_id === auth.user.user_id && (!status || a.status === status))
      .sort((a, b) => b.created_at.localeCompare(a.created_at))
      .map((a) => this.mcpActionView(a));
    return this.json(200, { items }, { 'Cache-Control': 'no-store' });
  }

  private ownedMcpAction(
    req: MockRequest,
    requestId: string,
    actionId: string,
  ): { ok: true; auth: Extract<ReturnType<MockControlPlane['resolveAuth']>, { ok: true }>; action: NonNullable<ReturnType<MockControlPlane['mcpActions']['get']>> } | { ok: false; response: MockResponse } {
    const auth = this.resolveAuth(req);
    if (!auth.ok) return { ok: false, response: auth.response };
    const denied = this.requireApproved(auth.user);
    if (denied) return { ok: false, response: denied };
    this.expireMcpActions({ userId: auth.user.user_id });
    const action = this.mcpActions.get(actionId);
    if (!action || action.user_id !== auth.user.user_id) {
      return { ok: false, response: this.error(404, 'MCP_ACTION_NOT_FOUND', 'MCP action not found', { requestId }) };
    }
    return { ok: true, auth, action };
  }

  private handleApproveMcpAction(
    req: MockRequest,
    ctx: { requestId: string },
    actionId: string,
  ): MockResponse {
    const own = this.ownedMcpAction(req, ctx.requestId, actionId);
    if (!own.ok) return own.response;
    const { auth, action } = own;
    if (['prepare_rotate_profile', 'prepare_revoke_profile'].includes(action.tool)) {
      const step = this.requireStepUp(auth.token.auth_time);
      if (step) return step;
    }
    if (action.status === 'accepted') {
      return this.json(200, this.mcpActionView(action), { 'Cache-Control': 'no-store' });
    }
    if (action.status === 'expired') {
      return this.error(410, 'MCP_ACTION_EXPIRED', 'Action expired', { requestId: ctx.requestId });
    }
    if (action.status !== 'pending') {
      return this.error(409, 'MCP_ACTION_CONFLICT', 'Action is already closed', { requestId: ctx.requestId });
    }
    const token = this.mcpTokens.get(action.token_id);
    if (!token || token.revoked_at || token.expires_at <= this.ms()) {
      action.status = 'expired';
      action.decided_at = this.iso();
      return this.error(410, 'MCP_ACTION_EXPIRED', 'MCP token is no longer active', { requestId: ctx.requestId });
    }
    const failAction = (resp: MockResponse): MockResponse => {
      const body = resp.body as { error?: { code?: string; message?: string } } | undefined;
      action.status = 'failed';
      action.decided_at = this.iso();
      action.error = { code: body?.error?.code ?? 'INTERNAL_ERROR', message: body?.error?.message ?? 'Action failed' };
      return resp;
    };
    const quotaErr = this.quotaError(auth.user, action.protocol, ctx.requestId);
    if (quotaErr) return failAction(quotaErr);
    const selected = this.selectNode(auth.user, action.protocol, action.route, action.node_id, ctx.requestId);
    if (!selected.ok) return failAction(selected.response);
    const { profile, operation } = this.createProfileRecord(
      auth.user,
      action.protocol,
      action.route,
      selected.node,
      action.label || null,
    );
    action.status = 'accepted';
    action.decided_at = this.iso();
    action.profile_id = profile.profile_id;
    action.operation_id = operation.operation_id;
    this.addAudit(
      { user_id: auth.user.user_id, login: auth.user.login, role: auth.user.role },
      'mcp_action.approve',
      { type: 'mcp_action', id: action.action_id },
      'success',
      ctx.requestId,
      { operationId: operation.operation_id, metadata: { profile_id: profile.profile_id } },
    );
    this.addAudit(
      { user_id: auth.user.user_id, login: auth.user.login, role: auth.user.role },
      'profile.create',
      { type: 'profile', id: profile.profile_id },
      'success',
      ctx.requestId,
      { operationId: operation.operation_id, metadata: { protocol: action.protocol, route: action.route, source: 'mcp' } },
    );
    return this.json(200, this.mcpActionView(action), { 'Cache-Control': 'no-store' });
  }

  private handleRejectMcpAction(req: MockRequest, ctx: { requestId: string }, actionId: string): MockResponse {
    const own = this.ownedMcpAction(req, ctx.requestId, actionId);
    if (!own.ok) return own.response;
    const { auth, action } = own;
    if (action.status === 'rejected') {
      return this.json(200, this.mcpActionView(action), { 'Cache-Control': 'no-store' });
    }
    if (action.status === 'expired') {
      return this.error(410, 'MCP_ACTION_EXPIRED', 'Action expired', { requestId: ctx.requestId });
    }
    if (action.status !== 'pending') {
      return this.error(409, 'MCP_ACTION_CONFLICT', 'Action is already closed', { requestId: ctx.requestId });
    }
    action.status = 'rejected';
    action.decided_at = this.iso();
    this.addAudit(
      { user_id: auth.user.user_id, login: auth.user.login, role: auth.user.role },
      'mcp_action.reject',
      { type: 'mcp_action', id: action.action_id },
      'success',
      ctx.requestId,
    );
    return this.json(200, this.mcpActionView(action), { 'Cache-Control': 'no-store' });
  }

  /** Test/demo helper: create a pending create-profile action for a user. */
  seedMcpAction(userLogin: string, input: { protocol?: Protocol; route?: 'direct' | 'cascade'; label?: string; nodeId?: string } = {}): string {
    const user = this.state.users.find((u) => u.login === userLogin);
    if (!user) throw new Error(`Unknown user: ${userLogin}`);
    let token = Array.from(this.mcpTokens.values()).find((t) => t.user_id === user.user_id && !t.revoked_at);
    if (!token) {
      const id = this.nextUuid();
      token = {
        id,
        user_id: user.user_id,
        name: 'agent',
        token: `avm_mock_${id.replace(/-/g, '')}`,
        created_at: this.iso(),
        expires_at: this.ms() + 90 * 24 * 3600 * 1000,
        revoked_at: null,
        last_used_at: null,
        call_count: 0,
      };
      this.mcpTokens.set(id, token);
    }
    const id = this.nextUuid();
    const protocol = input.protocol ?? 'awg';
    const route = input.route ?? 'direct';
    const label = input.label ?? 'Ключ агента';
    const now = this.iso();
    this.mcpActions.set(id, {
      action_id: id,
      user_id: user.user_id,
      token_id: token.id,
      tool: 'prepare_create_profile',
      request_id: '',
      protocol,
      route,
      label,
      node_id: input.nodeId ?? '',
      summary: `Создать профиль «${label}» · ${protocol.toUpperCase()} · ${route === 'cascade' ? 'каскад' : 'прямой маршрут'}`,
      status: 'pending',
      created_at: now,
      expires_at: this.ms() + 10 * 60 * 1000,
      decided_at: null,
    });
    return id;
  }

  private handlePasswordForgot(ctx: { body: unknown; requestId: string }): MockResponse {
    if (
      !isRecord(ctx.body) ||
      typeof ctx.body.login !== 'string' ||
      (ctx.body.channel !== 'telegram_bot' && ctx.body.channel !== 'admin')
    ) {
      return this.error(400, 'VALIDATION_ERROR', 'login and channel (telegram_bot|admin) are required', { requestId: ctx.requestId });
    }
    const login = ctx.body.login;
    const channel = ctx.body.channel;
    const user = this.state.users.find((u) => u.login === login);
    // Ответ не раскрывает существование аккаунта. Для канала admin код выдаёт администратор
    // в админке (POST /v1/admin/users/{user_id}/reset-code); для telegram_bot mock не отправляет
    // реальное сообщение (реальный CP шлёт OTP через бота).
    if (user && channel === 'telegram_bot' && user.telegram_user_id) {
      const code = `TG-${this.nextUuid().replace(/-/g, '').slice(-6).toUpperCase()}`;
      this.state.codes.push({ code, purpose: 'recovery', user_id: user.user_id, expires_at: this.ms() + 10 * 60_000, used: false });
    }
    return this.json(202, {
      request_id: this.nextUuid(),
      channel,
      message: 'If the account exists, a recovery code will be delivered',
    });
  }

  private handlePasswordReset(ctx: { body: unknown; requestId: string }): MockResponse {
    if (
      !isRecord(ctx.body) ||
      typeof ctx.body.login !== 'string' ||
      typeof ctx.body.code !== 'string' ||
      typeof ctx.body.new_password !== 'string'
    ) {
      return this.error(400, 'VALIDATION_ERROR', 'login, code and new_password are required', { requestId: ctx.requestId });
    }
    const login = ctx.body.login;
    const rawCode = ctx.body.code;
    const newPassword = ctx.body.new_password;
    if (newPassword.length < 6 || newPassword.length > 256 || validatePassword(newPassword)) {
      return this.error(400, 'VALIDATION_ERROR', 'new_password must be 6..256 characters with at least one letter and one digit', { requestId: ctx.requestId });
    }
    const user = this.state.users.find((u) => u.login === login);
    const code = user
      ? this.state.codes.find(
          (c) => c.purpose === 'recovery' && c.code === rawCode && c.user_id === user.user_id && !c.used && c.expires_at > this.ms(),
        )
      : undefined;
    if (!user || !code) return this.error(401, 'INVALID_CODE', 'Invalid or expired recovery code', { requestId: ctx.requestId });
    code.used = true;
    user.password = newPassword;
    user.updated_at = this.iso();
    user.revision += 1;
    const revoked = this.revokeUserSessions(user.user_id);
    this.addAudit({ user_id: user.user_id, login: user.login, role: user.role }, 'auth.password_reset', { type: 'user', id: user.user_id }, 'success', ctx.requestId);
    return this.json(200, { success: true, sessions_revoked: revoked });
  }

  private revokeUserSessions(userId: string): number {
    let count = 0;
    for (const s of this.state.sessions) {
      if (s.user_id === userId && !s.revoked) {
        s.revoked = true;
        count += 1;
      }
    }
    return count;
  }

  // ---------------------------------------------------------------------------
  // Availability / profiles / operations
  // ---------------------------------------------------------------------------

  private handleAvailability(req: MockRequest, ctx: { requestId: string }): MockResponse {
    const auth = this.resolveAuth(req);
    if (!auth.ok) return auth.response;
    const denied = this.requireApproved(auth.user);
    if (denied) return denied;
    const fail = this.failResponse('availability', ctx.requestId);
    if (fail) return fail;
    return this.json(200, this.availabilityFor(auth.user.role));
  }

  private handleListProfiles(req: MockRequest, ctx: { requestId: string; query: URLSearchParams }): MockResponse {
    const auth = this.resolveAuth(req);
    if (!auth.ok) return auth.response;
    const denied = this.requireApproved(auth.user);
    if (denied) return denied;
    const protocol = ctx.query.get('protocol');
    const route = ctx.query.get('route');
    const status = ctx.query.get('status');
    const items = this.state.profiles
      .filter((p) => p.user_id === auth.user.user_id)
      .map((p) => this.publicProfile(p))
      .filter((p) => (!protocol || p.protocol === protocol) && (!route || p.route === route) && (!status || p.status === status));
    return this.json(200, { items, next_cursor: null });
  }

  private handleGetProfile(req: MockRequest, ctx: { requestId: string }, profileId: string): MockResponse {
    const auth = this.resolveAuth(req);
    if (!auth.ok) return auth.response;
    const denied = this.requireApproved(auth.user);
    if (denied) return denied;
    const profile = this.profileById(profileId);
    if (!profile) return this.error(404, 'PROFILE_NOT_FOUND', 'Profile not found', { requestId: ctx.requestId });
    if (profile.user_id !== auth.user.user_id) {
      return this.error(403, 'FORBIDDEN', 'Profile belongs to another user', { requestId: ctx.requestId });
    }
    return this.json(200, this.publicProfile(profile));
  }

  private quotaError(user: MockUser, protocol: Protocol, requestId: string): MockResponse | null {
    const quota = this.quotaSummary(user);
    if (quota.active_profiles >= quota.max_active_profiles) {
      return this.error(409, 'PROFILE_QUOTA_EXCEEDED', `Active profile limit ${quota.max_active_profiles} reached`, {
        requestId,
      });
    }
    if ((quota.profiles_by_protocol[protocol] ?? 0) >= quota.max_per_protocol) {
      return this.error(409, 'PROFILE_QUOTA_EXCEEDED', `Per-protocol profile limit ${quota.max_per_protocol} reached`, {
        requestId,
      });
    }
    return null;
  }

  private capFull(node: MockNode, protocol: Protocol): boolean {
    const cap = this.nodeCap(node, protocol);
    return !!cap && cap.max_credentials > 0 && cap.current_credentials >= cap.max_credentials;
  }

  private selectNode(
    user: MockUser,
    protocol: Protocol,
    route: 'direct' | 'cascade',
    explicitNodeId: string | undefined,
    requestId: string,
  ): { ok: true; node: MockNode } | { ok: false; response: MockResponse } {
    const role = user.role;
    if (!supportsRoute(protocol, route)) {
      return { ok: false, response: this.error(400, 'VALIDATION_ERROR', 'route is not supported for protocol', { requestId }) };
    }
    if (explicitNodeId) {
      const node = this.nodeById(explicitNodeId);
      if (!node) return { ok: false, response: this.error(404, 'NODE_NOT_FOUND', 'Node not found', { requestId }) };
      if (node.admin_only && role !== 'admin') {
        return { ok: false, response: this.error(403, 'ADMIN_ONLY', 'Mithlond is available to administrators only', { requestId }) };
      }
      if (!node.enabled || !this.nodeUsable(node)) {
        return { ok: false, response: this.error(503, 'NODE_UNAVAILABLE', 'Selected node is unavailable', { requestId }) };
      }
      const cap = this.nodeCap(node, protocol);
      if (!cap || (route === 'direct' ? !cap.direct : !cap.cascade_entry)) {
        return { ok: false, response: this.error(409, 'NO_ELIGIBLE_NODE', 'Node does not support requested route/protocol', { requestId }) };
      }
      if (route === 'cascade') {
        const exits = this.state.nodes.filter(
          (n) =>
            n.enabled &&
            this.visibleTo(n, role) &&
            this.nodeCap(n, protocol)?.cascade_exit === true &&
            this.nodeUsable(n) &&
            n.egress_health === 'healthy',
        );
        if (exits.length === 0) {
          return { ok: false, response: this.error(409, 'CASCADE_UNAVAILABLE', 'No healthy Exit in pool', { requestId }) };
        }
      }
      if (this.capFull(node, protocol)) {
        return { ok: false, response: this.error(422, 'NODE_CAPACITY_EXCEEDED', 'Node capacity exceeded', { requestId }) };
      }
      return { ok: true, node };
    }

    if (route === 'direct') {
      const capable = this.state.nodes.filter(
        (n) => n.enabled && this.visibleTo(n, role) && this.nodeCap(n, protocol)?.direct === true,
      );
      if (capable.length === 0) {
        return { ok: false, response: this.error(409, 'NO_ELIGIBLE_NODE', 'No node supports this protocol', { requestId }) };
      }
      const healthy = capable.filter((n) => this.nodeUsable(n));
      if (healthy.length === 0) {
        return { ok: false, response: this.error(503, 'NODE_UNAVAILABLE', 'All direct nodes are unavailable', { requestId }) };
      }
      const withCapacity = healthy
        .filter((n) => !this.capFull(n, protocol))
        .sort((a, b) => {
          const ca = this.nodeCap(a, protocol)!;
          const cb = this.nodeCap(b, protocol)!;
          return ca.current_credentials / ca.max_credentials - cb.current_credentials / cb.max_credentials;
        });
      if (withCapacity.length === 0) {
        return { ok: false, response: this.error(422, 'NODE_CAPACITY_EXCEEDED', 'Node capacity exceeded', { requestId }) };
      }
      return { ok: true, node: withCapacity[0]! };
    }

    const entries = this.state.nodes.filter(
      (n) => n.enabled && this.visibleTo(n, role) && this.nodeCap(n, protocol)?.cascade_entry === true,
    );
    if (entries.length === 0) {
      return { ok: false, response: this.error(409, 'CASCADE_UNAVAILABLE', 'No cascade entry node', { requestId }) };
    }
    const healthyEntries = entries.filter((n) => this.nodeUsable(n));
    if (healthyEntries.length === 0) {
      return { ok: false, response: this.error(409, 'CASCADE_UNAVAILABLE', 'No healthy cascade entry node', { requestId }) };
    }
    const exits = this.state.nodes.filter(
      (n) =>
        n.enabled &&
        this.visibleTo(n, role) &&
        this.nodeCap(n, protocol)?.cascade_exit === true &&
        this.nodeUsable(n) &&
        n.egress_health === 'healthy',
    );
    if (exits.length === 0) {
      return { ok: false, response: this.error(409, 'CASCADE_UNAVAILABLE', 'No healthy Exit in pool', { requestId }) };
    }
    const withCapacity = healthyEntries.filter((n) => !this.capFull(n, protocol));
    if (withCapacity.length === 0) {
      return { ok: false, response: this.error(422, 'NODE_CAPACITY_EXCEEDED', 'Node capacity exceeded', { requestId }) };
    }
    return { ok: true, node: withCapacity[0]! };
  }

  private createProfileRecord(
    user: MockUser,
    protocol: Protocol,
    route: 'direct' | 'cascade',
    node: MockNode,
    label: string | null,
    cascadeMode?: CascadeMode,
  ): { profile: MockProfile; operation: MockOperation } {
    const nowIso = this.iso();
    const cap = this.nodeCap(node, protocol);
    if (cap) cap.current_credentials += 1;
    const profileId = this.nextUuid();
    const credentialId = this.nextUuid();
    const technicalName = nextProfileName(
      {
        serverName: node.display_name,
        country: node.country,
        protocol,
        route,
        device: guessDevice(label),
      },
      this.state.profiles.filter((p) => p.user_id === user.user_id).map((p) => p.technical_name),
    );
    const profile: MockProfile = {
      profile_id: profileId,
      credential_id: credentialId,
      user_id: user.user_id,
      label,
      technical_name: technicalName,
      protocol,
      route,
      ...(protocol === 'awg' && route === 'cascade' ? { cascade_mode: cascadeMode ?? 'split' } : {}),
      node_id: node.node_id,
      admin_only: node.admin_only,
      base_status: 'provisioning',
      revision: 1,
      created_at: nowIso,
      updated_at: nowIso,
      last_observed_at: null,
    };
    const operation: MockOperation = {
      operation_id: this.nextUuid(),
      type: 'create_profile',
      status: 'pending',
      user_id: user.user_id,
      profile_id: profileId,
      credential_id: credentialId,
      node_id: node.node_id,
      protocol,
      error: null,
      attempts: 0,
      created_at: nowIso,
      updated_at: nowIso,
      _apply_at: this.ms() + this.applyDelayMs,
      _action: 'create',
      _target_node_id: node.node_id,
      _target_profile_id: profileId,
      _target_protocol: protocol,
    };
    this.state.profiles.push(profile);
    this.state.operations.push(operation);
    return { profile, operation };
  }

  private handleCreateProfile(req: MockRequest, ctx: { method: string; path: string; body: unknown; requestId: string }): MockResponse {
    const auth = this.resolveAuth(req);
    if (!auth.ok) return auth.response;
    const denied = this.requireApproved(auth.user);
    if (denied) return denied;
    const fail = this.failResponse('create_profile', ctx.requestId);
    if (fail) return fail;
    return this.withIdempotency(auth, ctx, req, () => {
      const body = ctx.body;
      if (!isRecord(body)) return this.error(400, 'VALIDATION_ERROR', 'Body must be an object', { requestId: ctx.requestId });
      const protocol = body.protocol;
      const route = body.route;
      if (typeof protocol !== 'string' || !isProtocol(protocol)) {
        return this.error(400, 'VALIDATION_ERROR', `protocol must be ${PROTOCOLS.join('|')}`, { requestId: ctx.requestId });
      }
      if (typeof route !== 'string' || !isRoute(route)) {
        return this.error(400, 'VALIDATION_ERROR', `route must be ${ROUTES.join('|')}`, { requestId: ctx.requestId });
      }
      if (!supportsRoute(protocol, route)) {
        return this.error(400, 'VALIDATION_ERROR', 'route is not supported for protocol', { requestId: ctx.requestId });
      }
      if (body.label !== undefined && (typeof body.label !== 'string' || body.label.length > 64)) {
        return this.error(400, 'VALIDATION_ERROR', 'label must be <= 64 chars', { requestId: ctx.requestId });
      }
      if (body.node_id !== undefined && typeof body.node_id !== 'string') {
        return this.error(400, 'VALIDATION_ERROR', 'node_id must be a string', { requestId: ctx.requestId });
      }
      let cascadeMode: CascadeMode | undefined;
      const rawMode = body.cascade_mode === '' ? undefined : body.cascade_mode;
      if (rawMode !== undefined) {
        if (rawMode !== 'split' && rawMode !== 'full') {
          return this.error(400, 'VALIDATION_ERROR', 'cascade_mode must be split|full', { requestId: ctx.requestId });
        }
        if (protocol !== 'awg' || route !== 'cascade') {
          return this.error(400, 'VALIDATION_ERROR', 'cascade_mode is only supported for awg cascade', { requestId: ctx.requestId });
        }
        if (rawMode === 'full' && (!this.state.gate_reachable || this.state.awg_cascade_modes === false)) {
          return this.error(409, 'CASCADE_UNAVAILABLE', 'AWG cascade full mode is not available on selected node', { requestId: ctx.requestId });
        }
        cascadeMode = rawMode;
      } else if (protocol === 'awg' && route === 'cascade') {
        // Обратная совместимость: без cascade_mode создаётся legacy split.
        cascadeMode = 'split';
      }
      const quotaErr = this.quotaError(auth.user, protocol, ctx.requestId);
      if (quotaErr) return quotaErr;
      const selected = this.selectNode(auth.user, protocol, route, body.node_id, ctx.requestId);
      if (!selected.ok) return selected.response;
      const label = typeof body.label === 'string' && body.label.trim() ? body.label.trim() : null;
      const { profile, operation } = this.createProfileRecord(auth.user, protocol, route, selected.node, label, cascadeMode);
      this.addAudit(
        { user_id: auth.user.user_id, login: auth.user.login, role: auth.user.role },
        'profile.create',
        { type: 'profile', id: profile.profile_id },
        'success',
        ctx.requestId,
        {
          operationId: operation.operation_id,
          metadata: {
            protocol,
            route,
            display_name: selected.node.display_name,
            ...(cascadeMode ? { cascade_mode: cascadeMode } : {}),
          },
        },
      );
      return this.json(
        202,
        { profile: this.publicProfile(profile), operation_id: operation.operation_id },
        { 'Cache-Control': 'no-store' },
      );
    });
  }

  private ownerProfileForMutation(
    req: MockRequest,
    profileId: string,
    requestId: string,
  ): { ok: true; auth: Extract<ReturnType<MockControlPlane['resolveAuth']>, { ok: true }>; profile: MockProfile } | { ok: false; response: MockResponse } {
    const auth = this.resolveAuth(req);
    if (!auth.ok) return { ok: false, response: auth.response };
    const denied = this.requireApproved(auth.user);
    if (denied) return { ok: false, response: denied };
    const profile = this.profileById(profileId);
    if (!profile) return { ok: false, response: this.error(404, 'PROFILE_NOT_FOUND', 'Profile not found', { requestId }) };
    if (profile.user_id !== auth.user.user_id) {
      return { ok: false, response: this.error(403, 'FORBIDDEN', 'Profile belongs to another user', { requestId }) };
    }
    return { ok: true, auth, profile };
  }

  private handleRotateProfile(req: MockRequest, ctx: { method: string; path: string; body: unknown; requestId: string }, profileId: string): MockResponse {
    const owned = this.ownerProfileForMutation(req, profileId, ctx.requestId);
    if (!owned.ok) return owned.response;
    const { auth, profile } = owned;
    const step = this.requireStepUp(auth.token.auth_time);
    if (step) return step;
    return this.withIdempotency(auth, ctx, req, () => {
      const body = ctx.body;
      if (!isRecord(body) || typeof body.expected_revision !== 'number') {
        return this.error(400, 'VALIDATION_ERROR', 'expected_revision is required', { requestId: ctx.requestId });
      }
      if (body.expected_revision !== profile.revision) {
        return this.error(409, 'REVISION_CONFLICT', 'Profile revision mismatch', { requestId: ctx.requestId });
      }
      const pending = this.state.operations.find(
        (op) => op._target_profile_id === profile.profile_id && (op.status === 'pending' || op.status === 'dispatched'),
      );
      if (pending) return this.error(409, 'OPERATION_PENDING', 'Another operation is already pending', { requestId: ctx.requestId });
      if (profile.base_status === 'revoked' || profile.base_status === 'failed') {
        return this.error(409, 'CREDENTIAL_CONFLICT', 'Revoked profile cannot be rotated', { requestId: ctx.requestId });
      }
      let cascadeMode: CascadeMode | undefined;
      const rawMode = body.cascade_mode === '' ? undefined : body.cascade_mode;
      if (rawMode !== undefined) {
        if (rawMode !== 'split' && rawMode !== 'full') {
          return this.error(400, 'VALIDATION_ERROR', 'cascade_mode must be split|full', { requestId: ctx.requestId });
        }
        if (profile.protocol !== 'awg' || profile.route !== 'cascade') {
          return this.error(400, 'VALIDATION_ERROR', 'cascade_mode is only supported for awg cascade', { requestId: ctx.requestId });
        }
        if (rawMode === 'full' && (!this.state.gate_reachable || this.state.awg_cascade_modes === false)) {
          return this.error(409, 'CASCADE_UNAVAILABLE', 'AWG cascade full mode is not available on selected node', { requestId: ctx.requestId });
        }
        cascadeMode = rawMode;
      }
      const nowIso = this.iso();
      profile.base_status = 'rotation_pending';
      profile.revision += 1;
      profile.updated_at = nowIso;
      const op: MockOperation = {
        operation_id: this.nextUuid(),
        type: 'rotate_profile',
        status: 'pending',
        user_id: auth.user.user_id,
        profile_id: profile.profile_id,
        credential_id: profile.credential_id,
        node_id: profile.node_id,
        protocol: profile.protocol,
        error: null,
        attempts: 0,
        created_at: nowIso,
        updated_at: nowIso,
        _apply_at: this.ms() + this.applyDelayMs,
        _action: 'rotate',
        _target_node_id: profile.node_id,
        _target_profile_id: profile.profile_id,
        _target_protocol: profile.protocol,
        ...(cascadeMode ? { _target_cascade_mode: cascadeMode } : {}),
      };
      this.state.operations.push(op);
      this.addAudit(
        { user_id: auth.user.user_id, login: auth.user.login, role: auth.user.role },
        'profile.rotate',
        { type: 'profile', id: profile.profile_id },
        'success',
        ctx.requestId,
        { operationId: op.operation_id, metadata: cascadeMode ? { cascade_mode: cascadeMode } : {} },
      );
      return this.json(202, { operation_id: op.operation_id, status: 'pending' }, { 'Cache-Control': 'no-store' });
    });
  }

  private handleRevokeProfile(req: MockRequest, ctx: { method: string; path: string; body: unknown; requestId: string }, profileId: string): MockResponse {
    const owned = this.ownerProfileForMutation(req, profileId, ctx.requestId);
    if (!owned.ok) return owned.response;
    const { auth, profile } = owned;
    const step = this.requireStepUp(auth.token.auth_time);
    if (step) return step;
    return this.withIdempotency(auth, ctx, req, () => {
      const body = ctx.body;
      if (!isRecord(body) || typeof body.expected_revision !== 'number') {
        return this.error(400, 'VALIDATION_ERROR', 'expected_revision is required', { requestId: ctx.requestId });
      }
      if (body.expected_revision !== profile.revision) {
        return this.error(409, 'REVISION_CONFLICT', 'Profile revision mismatch', { requestId: ctx.requestId });
      }
      if (body.cascade_mode !== undefined && body.cascade_mode !== '') {
        return this.error(400, 'VALIDATION_ERROR', 'cascade_mode is only supported for profile rotation', { requestId: ctx.requestId });
      }
      const pending = this.state.operations.find(
        (op) => op._target_profile_id === profile.profile_id && (op.status === 'pending' || op.status === 'dispatched'),
      );
      if (pending) return this.error(409, 'OPERATION_PENDING', 'Another operation is already pending', { requestId: ctx.requestId });
      if (profile.base_status === 'revoked') {
        return this.error(409, 'CREDENTIAL_CONFLICT', 'Profile is already revoked', { requestId: ctx.requestId });
      }
      const nowIso = this.iso();
      profile.base_status = 'revocation_pending';
      profile.revision += 1;
      profile.updated_at = nowIso;
      const op: MockOperation = {
        operation_id: this.nextUuid(),
        type: 'revoke_profile',
        status: 'pending',
        user_id: auth.user.user_id,
        profile_id: profile.profile_id,
        credential_id: profile.credential_id,
        node_id: profile.node_id,
        protocol: profile.protocol,
        error: null,
        attempts: 0,
        created_at: nowIso,
        updated_at: nowIso,
        _apply_at: this.ms() + this.applyDelayMs,
        _action: 'revoke',
        _target_node_id: profile.node_id,
        _target_profile_id: profile.profile_id,
        _target_protocol: profile.protocol,
      };
      this.state.operations.push(op);
      this.addAudit(
        { user_id: auth.user.user_id, login: auth.user.login, role: auth.user.role },
        'profile.revoke',
        { type: 'profile', id: profile.profile_id },
        'success',
        ctx.requestId,
        { operationId: op.operation_id, metadata: typeof body.reason === 'string' ? { reason: body.reason.slice(0, 200) } : {} },
      );
      return this.json(202, { operation_id: op.operation_id, status: 'pending' }, { 'Cache-Control': 'no-store' });
    });
  }

  private secretFormat(profile: MockProfile): Format | '' {
    const formats = PROTOCOL_FORMATS[profile.protocol] ?? [];
    if (profile.route === CASCADE_ROUTE) {
      return formats.find((format) => FORMAT_EXTENSIONS[format] === 'yaml') ?? formats[0] ?? '';
    }
    return (
      formats.find((format) => ['uri', 'json', 'conf'].includes(FORMAT_EXTENSIONS[format])) ??
      formats[0] ??
      ''
    );
  }

  private secretPayload(profile: MockProfile): SecretResponse {
    const node = this.nodeById(profile.node_id);
    const host = `example-${node?.slug ?? 'node'}.invalid`;
    const marker = 'EXAMPLE_ONLY_NOT_A_REAL_SECRET';
    const format = this.secretFormat(profile);
    const content_type = (format && FORMAT_CONTENT_TYPES[format]) || 'text/plain; charset=utf-8';
    if (format === 'awg_conf') {
      return {
        format: 'awg_conf',
        content_type,
        payload: `[Interface]\nPrivateKey = ${marker}\nAddress = 10.66.66.32/32\nDNS = 10.66.66.1\nMTU = 1280\nJc = 4\nJmin = 40\nJmax = 70\nS1 = 12\nS2 = 13\nS3 = 14\nS4 = 15\nH1 = 1234-2345\nH2 = 2346-3457\nH3 = 3458-4569\nH4 = 4570-5681\nI1 = <b 0x0102030405060708090a0b0c0d0e0f10>\nHeaderProtectionKey = ${marker}_HPK\nContentPaddingAddition = 32-128\n\n[Peer]\nPublicKey = ${marker}_PEER\nPresharedKey = ${marker}_PSK\nEndpoint = ${host}:51820\nAllowedIPs = 0.0.0.0/0, ::/0\nPersistentKeepalive = 33\n# Avari ${profile.route} / ${profile.label ?? 'profile'} (mock fixture)`,
      };
    }
    if (format === 'mieru_json') {
      return {
        format: 'mieru_json',
        content_type,
        payload: JSON.stringify(
          {
            servers: [{ endpoint: `${host}:28443`, transport: 'TCP' }],
            profiles: [
              {
                profileName: `avari-${profile.route}`,
                userName: `u-${profile.credential_id.slice(-6)}`,
                password: marker,
                portBindings: {},
              },
            ],
            rpc: {},
            splicing: {},
          },
          null,
          2,
        ),
      };
    }
    if (format === 'hysteria2_yaml') {
      return {
        format: 'hysteria2_yaml',
        content_type,
        payload: `server: ${host}:443\n# split-routing: RU -> Mirkwood, foreign -> active Exit (mock fixture)\nauth: "${marker}"\nsocks5:\n  listen: 127.0.0.1:1080\ntls:\n  sni: ${host}\n`,
      };
    }
    if (format === 'hysteria2_uri') {
      return {
        format: 'hysteria2_uri',
        content_type,
        payload: `hy2://${marker}@${host}:443/?sni=${host}&insecure=0#avari-direct`,
      };
    }
    if (format && FORMAT_LINK_SUPPORTED[format]) {
      const scheme = profile.protocol.toLowerCase().replace(/[^a-z0-9]/g, '') || 'avari';
      return {
        format: format as SecretResponse['format'],
        content_type,
        payload: `${scheme}://${marker}@${host}:443/?sni=${host}#avari-${profile.route}`,
      };
    }
    return {
      format: format as SecretResponse['format'],
      content_type,
      payload: JSON.stringify(
        {
          format: format || `${profile.protocol}_config`,
          protocol: profile.protocol,
          route: profile.route,
          endpoint: `${host}:443`,
          secret: marker,
        },
        null,
        2,
      ),
    };
  }

  private handleGetProfileSecret(req: MockRequest, ctx: { requestId: string }, profileId: string): MockResponse {
    const auth = this.resolveAuth(req);
    if (!auth.ok) return auth.response;
    const denied = this.requireApproved(auth.user);
    if (denied) return denied;
    const fail = this.failResponse('secret', ctx.requestId);
    if (fail) return fail;
    const profile = this.profileById(profileId);
    if (!profile) {
      return this.error(404, 'PROFILE_NOT_FOUND', 'Profile not found', { requestId: ctx.requestId, headers: { 'Cache-Control': 'no-store' } });
    }
    if (profile.user_id !== auth.user.user_id) {
      return this.error(403, 'FORBIDDEN', 'Secret is available only to the profile owner', {
        requestId: ctx.requestId,
        headers: { 'Cache-Control': 'no-store' },
      });
    }
    const status = this.effectiveStatus(profile);
    const baseStatus = profile.base_status;
    if (baseStatus === 'provisioning' || baseStatus === 'rotation_pending' || baseStatus === 'revocation_pending') {
      return this.error(409, 'OPERATION_PENDING', 'Secret is not available while operation is pending', {
        requestId: ctx.requestId,
        headers: { 'Cache-Control': 'no-store' },
      });
    }
    if (baseStatus === 'revoked' || baseStatus === 'failed') {
      return this.error(409, 'SECRET_UNAVAILABLE', 'Secret is unavailable for revoked profile', {
        requestId: ctx.requestId,
        headers: { 'Cache-Control': 'no-store' },
      });
    }
    if (status === 'unavailable') {
      if (!this.state.gate_reachable) {
        return this.error(503, 'SECRET_UNAVAILABLE', 'Gate is unreachable; secret cannot be fetched', {
          requestId: ctx.requestId,
          headers: { 'Cache-Control': 'no-store' },
        });
      }
      return this.error(503, 'NODE_UNAVAILABLE', 'Node is unavailable; secret cannot be fetched', {
        requestId: ctx.requestId,
        headers: { 'Cache-Control': 'no-store' },
      });
    }
    this.addAudit(
      { user_id: auth.user.user_id, login: auth.user.login, role: auth.user.role },
      'profile.secret.view',
      { type: 'profile', id: profile.profile_id },
      'success',
      ctx.requestId,
    );
    return this.json(200, this.secretPayload(profile), {
      'Cache-Control': 'no-store',
      Pragma: 'no-cache',
      'X-Content-Type-Options': 'nosniff',
    });
  }

  private handleGetOperation(req: MockRequest, ctx: { requestId: string }, operationId: string): MockResponse {
    const auth = this.resolveAuth(req);
    if (!auth.ok) return auth.response;
    const denied = this.requireApproved(auth.user);
    if (denied) return denied;
    const op = this.state.operations.find((o) => o.operation_id === operationId);
    if (!op) return this.error(404, 'OPERATION_NOT_FOUND', 'Operation not found', { requestId: ctx.requestId });
    const profile = op.profile_id ? this.profileById(op.profile_id) : undefined;
    if (auth.user.role !== 'admin' && op.user_id !== auth.user.user_id && profile?.user_id !== auth.user.user_id) {
      return this.error(403, 'FORBIDDEN', 'Operation belongs to another user', { requestId: ctx.requestId });
    }
    return this.json(200, this.publicOperation(op));
  }

  // ---------------------------------------------------------------------------
  // Admin: registrations
  // ---------------------------------------------------------------------------

  private adminGuard(req: MockRequest): { ok: true; auth: AuthOk } | { ok: false; response: MockResponse } {
    const auth = this.resolveAuth(req);
    if (!auth.ok) return { ok: false, response: auth.response };
    const admin = this.requireAdmin(auth.user);
    if (admin) return { ok: false, response: admin };
    return { ok: true, auth };
  }

  private handleAdminListRegistrations(req: MockRequest, ctx: { query: URLSearchParams }): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const status = ctx.query.get('status');
    const q = (ctx.query.get('q') ?? '').trim().toLowerCase();
    const items = this.state.registrations
      .filter((r) => !status || r.status === status)
      .filter((r) => !q || [r.login, r.note ?? '', r.telegram_username ?? '', r.telegram_user_id ?? '', r.registration_id, r.reason ?? '', r.status].join(' ').toLowerCase().includes(q))
      .sort((a, b) => b.submitted_at.localeCompare(a.submitted_at))
      .map((r) => ({ ...this.publicRegistration(r), bootstrap: this.publicBootstrap(r) }));
    return this.json(200, { items, next_cursor: null });
  }

  private pickBootstrapNode(): MockNode | undefined {
    const candidates = this.state.nodes.filter(
      (n) =>
        n.enabled &&
        !n.admin_only &&
        this.nodeUsable(n) &&
        this.nodeCap(n, 'awg')?.direct === true &&
        !this.capFull(n, 'awg'),
    );
    return candidates.sort((a, b) => {
      const ca = this.nodeCap(a, 'awg')!;
      const cb = this.nodeCap(b, 'awg')!;
      return ca.current_credentials / ca.max_credentials - cb.current_credentials / cb.max_credentials;
    })[0];
  }

  private bootstrapForApprovedRegistration(reg: MockRegistration, requestId: string): { bootstrap: BootstrapProvisioning; operationId: string | null } {
    const user = this.userById(reg.user_id);
    if (!user) return { bootstrap: reg.bootstrap, operationId: null };
    const quotaErr = this.quotaError(user, 'awg', requestId);
    if (quotaErr) {
      reg.bootstrap = {
        ...reg.bootstrap,
        status: 'awaiting_node',
        profile_id: null,
        node_id: null,
        node_display_name: null,
        country: null,
        operation_id: null,
        reason: 'PROFILE_QUOTA_EXCEEDED',
      };
      return { bootstrap: reg.bootstrap, operationId: null };
    }
    const node = this.pickBootstrapNode();
    if (!node) {
      const hasCapable = this.state.nodes.some(
        (n) => n.enabled && !n.admin_only && this.nodeCap(n, 'awg')?.direct === true,
      );
      reg.bootstrap = {
        ...reg.bootstrap,
        status: 'awaiting_node',
        profile_id: null,
        node_id: null,
        node_display_name: null,
        country: null,
        operation_id: null,
        reason: hasCapable ? 'NODE_UNAVAILABLE' : 'NO_ELIGIBLE_NODE',
      };
      return { bootstrap: reg.bootstrap, operationId: null };
    }
    const { profile, operation } = this.createProfileRecord(user, 'awg', 'direct', node, 'Bootstrap AWG Direct');
    reg.bootstrap = {
      status: 'provisioning',
      protocol: 'awg',
      route: 'direct',
      profile_id: profile.profile_id,
      node_id: node.node_id,
      node_display_name: node.display_name,
      country: node.country,
      operation_id: operation.operation_id,
      reason: null,
    };
    return { bootstrap: reg.bootstrap, operationId: operation.operation_id };
  }

  private handleAdminApproveRegistration(req: MockRequest, ctx: { method: string; path: string; body: unknown; requestId: string }, registrationId: string): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const step = this.requireStepUp(guard.auth.token.auth_time);
    if (step) return step;
    const confirm = this.requireConfirm(ctx.body);
    if (confirm) return confirm;
    return this.withIdempotency(guard.auth, ctx, req, () => {
      const reg = this.registrationById(registrationId);
      if (!reg) return this.error(404, 'REGISTRATION_NOT_FOUND', 'Registration not found', { requestId: ctx.requestId });
      if (reg.status !== 'pending') {
        return this.error(409, 'REGISTRATION_ALREADY_DECIDED', 'Registration is already decided', { requestId: ctx.requestId });
      }
      const user = this.userById(reg.user_id);
      if (!user) return this.error(404, 'USER_NOT_FOUND', 'User not found', { requestId: ctx.requestId });
      reg.status = 'approved';
      reg.decided_by = guard.auth.user.user_id;
      reg.decided_at = this.iso();
      reg.reason = null;
      user.status = 'active';
      user.updated_at = this.iso();
      user.revision += 1;
      const { bootstrap, operationId } = this.bootstrapForApprovedRegistration(reg, ctx.requestId);
      this.addAudit(
        { user_id: guard.auth.user.user_id, login: guard.auth.user.login, role: guard.auth.user.role },
        'registration.approve',
        { type: 'registration', id: reg.registration_id },
        'success',
        ctx.requestId,
        { operationId, metadata: { bootstrap_status: bootstrap.status, reason: bootstrap.reason } },
      );
      return this.json(202, {
        registration: this.publicRegistration(reg),
        bootstrap: this.publicBootstrap(reg),
        operation_id: operationId,
      });
    });
  }

  private handleAdminRetryBootstrap(req: MockRequest, ctx: { method: string; path: string; body: unknown; requestId: string }, registrationId: string): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const step = this.requireStepUp(guard.auth.token.auth_time);
    if (step) return step;
    const confirm = this.requireConfirm(ctx.body);
    if (confirm) return confirm;
    return this.withIdempotency(guard.auth, ctx, req, () => {
      const reg = this.registrationById(registrationId);
      if (!reg) return this.error(404, 'REGISTRATION_NOT_FOUND', 'Registration not found', { requestId: ctx.requestId });
      if (reg.status !== 'approved') {
        return this.error(409, 'REGISTRATION_NOT_APPROVED', 'Registration is not approved', { requestId: ctx.requestId });
      }
      if (reg.bootstrap.status === 'provisioning' || reg.bootstrap.status === 'ready') {
        return this.json(200, {
          registration: this.publicRegistration(reg),
          bootstrap: this.publicBootstrap(reg),
          operation_id: reg.bootstrap.operation_id,
        });
      }
      const { bootstrap, operationId } = this.bootstrapForApprovedRegistration(reg, ctx.requestId);
      if (!operationId) {
        return this.error(
          409,
          bootstrap.reason === 'PROFILE_QUOTA_EXCEEDED' ? 'PROFILE_QUOTA_EXCEEDED' : 'NO_ELIGIBLE_NODE',
          'No suitable healthy AWG direct node is available',
          { requestId: ctx.requestId },
        );
      }
      this.addAudit(
        { user_id: guard.auth.user.user_id, login: guard.auth.user.login, role: guard.auth.user.role },
        'registration.bootstrap',
        { type: 'registration', id: reg.registration_id },
        'success',
        ctx.requestId,
        { operationId },
      );
      return this.json(202, {
        registration: this.publicRegistration(reg),
        bootstrap: this.publicBootstrap(reg),
        operation_id: operationId,
      });
    });
  }

  private handleAdminRejectRegistration(req: MockRequest, ctx: { method: string; path: string; body: unknown; requestId: string }, registrationId: string): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const step = this.requireStepUp(guard.auth.token.auth_time);
    if (step) return step;
    const confirm = this.requireConfirm(ctx.body);
    if (confirm) return confirm;
    return this.withIdempotency(guard.auth, ctx, req, () => {
      const body = ctx.body;
      if (!isRecord(body) || typeof body.reason !== 'string' || body.reason.trim().length === 0 || body.reason.length > 500) {
        return this.error(400, 'VALIDATION_ERROR', 'reason is required (1..500 chars)', { requestId: ctx.requestId });
      }
      const reg = this.registrationById(registrationId);
      if (!reg) return this.error(404, 'REGISTRATION_NOT_FOUND', 'Registration not found', { requestId: ctx.requestId });
      if (reg.status !== 'pending') {
        return this.error(409, 'REGISTRATION_ALREADY_DECIDED', 'Registration is already decided', { requestId: ctx.requestId });
      }
      const nowIso = this.iso();
      reg.status = 'rejected';
      reg.reason = body.reason.trim();
      reg.decided_by = guard.auth.user.user_id;
      reg.decided_at = nowIso;
      reg.bootstrap = {
        ...reg.bootstrap,
        status: 'failed',
        reason: reg.reason,
        profile_id: null,
        node_id: null,
        node_display_name: null,
        country: null,
        operation_id: null,
      };
      const user = this.userById(reg.user_id);
      if (user) {
        user.status = 'rejected';
        user.updated_at = nowIso;
        user.revision += 1;
      }
      this.addAudit(
        { user_id: guard.auth.user.user_id, login: guard.auth.user.login, role: guard.auth.user.role },
        'registration.reject',
        { type: 'registration', id: reg.registration_id },
        'success',
        ctx.requestId,
        { metadata: { reason: reg.reason } },
      );
      return this.json(200, this.publicRegistration(reg));
    });
  }

  // ---------------------------------------------------------------------------
  // Admin: users
  // ---------------------------------------------------------------------------

  private accessGroups(): MockAccessGroup[] {
    if (!this.state.accessGroups) this.state.accessGroups = [];
    return this.state.accessGroups;
  }

  private publicAccessGroup(g: MockAccessGroup): Record<string, unknown> {
    return { ...g, node_count: g.node_ids.length, member_count: g.user_ids.length };
  }

  private handleAdminListGroups(req: MockRequest): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    return this.json(200, { items: this.accessGroups().map((g) => this.publicAccessGroup(g)) });
  }

  private handleAdminGetGroup(req: MockRequest, groupId: string): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const g = this.accessGroups().find((x) => x.group_id === groupId);
    if (!g) return this.error(404, 'GROUP_NOT_FOUND', 'Group not found');
    return this.json(200, this.publicAccessGroup(g));
  }

  private handleAdminCreateGroup(req: MockRequest, ctx: { method: string; path: string; body: unknown; requestId: string }): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const step = this.requireStepUp(guard.auth.token.auth_time);
    if (step) return step;
    const body = (ctx.body ?? {}) as Record<string, unknown>;
    const name = String(body.name ?? '').trim();
    if (!name) return this.error(400, 'VALIDATION_ERROR', 'name is required');
    if (this.accessGroups().some((g) => g.name.toLocaleLowerCase() === name.toLocaleLowerCase())) {
      return this.error(409, 'GROUP_NAME_TAKEN', 'Group name is already used');
    }
    const nodeIds = Array.isArray(body.node_ids) ? body.node_ids as string[] : [];
    if (nodeIds.some((id) => this.nodeById(id)?.admin_only)) {
      return this.error(400, 'ADMIN_ONLY_NODE', 'Administrator-only nodes cannot be assigned to groups');
    }
    const now = this.iso();
    const g: MockAccessGroup = {
      group_id: `0192f0a0-7b3c-7d4e-8f60-${String(this.state.sequence++).padStart(12, '0')}`,
      name, description: String(body.description ?? ''), revision: 1,
      node_ids: nodeIds, user_ids: Array.isArray(body.user_ids) ? body.user_ids as string[] : [],
      created_at: now, updated_at: now,
    };
    this.accessGroups().push(g);
    this.addAudit({ user_id: guard.auth.user.user_id, login: guard.auth.user.login, role: guard.auth.user.role }, 'group.create', { type: 'access_group', id: g.group_id }, 'success', ctx.requestId, { metadata: { name } });
    return this.json(201, this.publicAccessGroup(g));
  }

  private handleAdminUpdateGroup(req: MockRequest, ctx: { method: string; path: string; body: unknown; requestId: string }, groupId: string): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const step = this.requireStepUp(guard.auth.token.auth_time);
    if (step) return step;
    const body = (ctx.body ?? {}) as Record<string, unknown>;
    const g = this.accessGroups().find((x) => x.group_id === groupId);
    if (!g) return this.error(404, 'GROUP_NOT_FOUND', 'Group not found');
    if (Number(body.expected_revision) !== g.revision) return this.error(409, 'REVISION_CONFLICT', 'Group revision conflict');
    if (typeof body.name === 'string') {
      const name = body.name.trim();
      if (!name) return this.error(400, 'VALIDATION_ERROR', 'name is required');
      if (this.accessGroups().some((x) => x.group_id !== groupId && x.name.toLocaleLowerCase() === name.toLocaleLowerCase())) {
        return this.error(409, 'GROUP_NAME_TAKEN', 'Group name is already used');
      }
      g.name = name;
    }
    if (typeof body.description === 'string') g.description = body.description;
    if (Array.isArray(body.node_ids)) {
      const ids = body.node_ids as string[];
      if (ids.some((id) => this.nodeById(id)?.admin_only)) return this.error(400, 'ADMIN_ONLY_NODE', 'Administrator-only nodes cannot be assigned to groups');
      g.node_ids = ids;
    }
    if (Array.isArray(body.user_ids)) g.user_ids = body.user_ids as string[];
    g.revision += 1;
    g.updated_at = this.iso();
    return this.json(200, this.publicAccessGroup(g));
  }

  private handleAdminDeleteGroup(req: MockRequest, ctx: { method: string; path: string; body: unknown; requestId: string }, groupId: string): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const step = this.requireStepUp(guard.auth.token.auth_time);
    if (step) return step;
    const body = (ctx.body ?? {}) as Record<string, unknown>;
    const idx = this.accessGroups().findIndex((x) => x.group_id === groupId);
    if (idx < 0) return this.error(404, 'GROUP_NOT_FOUND', 'Group not found');
    if (Number(body.expected_revision) !== this.accessGroups()[idx]!.revision) return this.error(409, 'REVISION_CONFLICT', 'Group revision conflict');
    this.accessGroups().splice(idx, 1);
    return this.json(200, { deleted: true, group_id: groupId });
  }

  private handleAdminSetUserGroups(req: MockRequest, ctx: { method: string; path: string; body: unknown; requestId: string }, userId: string): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const step = this.requireStepUp(guard.auth.token.auth_time);
    if (step) return step;
    const user = this.userById(userId);
    if (!user) return this.error(404, 'USER_NOT_FOUND', 'User not found');
    const body = (ctx.body ?? {}) as Record<string, unknown>;
    const ids = Array.isArray(body.group_ids) ? body.group_ids as string[] : [];
    for (const g of this.accessGroups()) g.user_ids = g.user_ids.filter((id) => id !== userId);
    const selected = this.accessGroups().filter((g) => ids.includes(g.group_id));
    for (const g of selected) g.user_ids.push(userId);
    return this.json(200, { user_id: userId, groups: selected.map((g) => this.publicAccessGroup(g)) });
  }

  private handleAdminListUsers(req: MockRequest, ctx: { query: URLSearchParams }): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const role = ctx.query.get('role');
    const status = ctx.query.get('status');
    const q = (ctx.query.get('q') ?? '').trim().toLowerCase();
    const items = this.state.users
      .filter((u) => (!role || u.role === role) && (!status || u.status === status))
      .filter((u) => !q || [u.login, u.user_id, u.telegram_username ?? '', u.telegram_user_id ?? ''].join(' ').toLowerCase().includes(q))
      .map((u) => this.adminUser(u));
    return this.json(200, { items, next_cursor: null });
  }

  private handleAdminGetUser(req: MockRequest, ctx: { requestId: string }, userId: string): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const user = this.userById(userId);
    if (!user) return this.error(404, 'USER_NOT_FOUND', 'User not found', { requestId: ctx.requestId });
    return this.json(200, this.adminUser(user));
  }

  private handleAdminUpdateUser(req: MockRequest, ctx: { method: string; path: string; body: unknown; requestId: string }, userId: string): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const step = this.requireStepUp(guard.auth.token.auth_time);
    if (step) return step;
    const confirm = this.requireConfirm(ctx.body);
    if (confirm) return confirm;
    return this.withIdempotency(guard.auth, ctx, req, () => {
      const body = ctx.body;
      if (!isRecord(body) || typeof body.expected_revision !== 'number') {
        return this.error(400, 'VALIDATION_ERROR', 'expected_revision is required', { requestId: ctx.requestId });
      }
      const user = this.userById(userId);
      if (!user) return this.error(404, 'USER_NOT_FOUND', 'User not found', { requestId: ctx.requestId });
      if (body.expected_revision !== user.revision) {
        return this.error(409, 'REVISION_CONFLICT', 'User revision mismatch', { requestId: ctx.requestId });
      }
      if (body.role !== undefined && body.role !== 'user' && body.role !== 'admin') {
        return this.error(400, 'VALIDATION_ERROR', 'role must be user|admin', { requestId: ctx.requestId });
      }
      if (body.status !== undefined && !['pending_approval', 'active', 'rejected', 'suspended'].includes(String(body.status))) {
        return this.error(400, 'VALIDATION_ERROR', 'Invalid status', { requestId: ctx.requestId });
      }
      if (body.role === 'user' && user.user_id === guard.auth.user.user_id && user.role === 'admin') {
        return this.error(409, 'VALIDATION_ERROR', 'Admin cannot demote own account in mock', { requestId: ctx.requestId });
      }
      if (body.role !== undefined) user.role = body.role as 'user' | 'admin';
      if (body.billing_role !== undefined) {
        if (!['standard', 'premium', 'exclusive'].includes(String(body.billing_role))) {
          return this.error(400, 'VALIDATION_ERROR', 'Invalid billing_role', { requestId: ctx.requestId });
        }
        user.billing_role = body.billing_role as MockUser['billing_role'];
      }
      if (body.status !== undefined) user.status = body.status as MockUser['status'];
      if (body.quota_override !== undefined) {
        if (body.quota_override === null) user.quota_override = null;
        else if (isRecord(body.quota_override)) {
          const override: NonNullable<MockUser['quota_override']> = {};
          if (body.quota_override.max_active_profiles !== undefined && body.quota_override.max_active_profiles !== null) {
            if (typeof body.quota_override.max_active_profiles !== 'number') {
              return this.error(400, 'VALIDATION_ERROR', 'quota_override.max_active_profiles must be integer', { requestId: ctx.requestId });
            }
            override.max_active_profiles = body.quota_override.max_active_profiles;
          }
          if (body.quota_override.max_per_protocol !== undefined && body.quota_override.max_per_protocol !== null) {
            if (typeof body.quota_override.max_per_protocol !== 'number') {
              return this.error(400, 'VALIDATION_ERROR', 'quota_override.max_per_protocol must be integer', { requestId: ctx.requestId });
            }
            override.max_per_protocol = body.quota_override.max_per_protocol;
          }
          user.quota_override = override;
        } else {
          return this.error(400, 'VALIDATION_ERROR', 'quota_override must be object or null', { requestId: ctx.requestId });
        }
      }
      user.revision += 1;
      user.updated_at = this.iso();
      if (user.status === 'suspended' || user.status === 'rejected') this.revokeUserSessions(user.user_id);
      this.addAudit(
        { user_id: guard.auth.user.user_id, login: guard.auth.user.login, role: guard.auth.user.role },
        'user.update',
        { type: 'user', id: user.user_id },
        'success',
        ctx.requestId,
        { metadata: { role: user.role, status: user.status } },
      );
      return this.json(200, this.adminUser(user));
    });
  }

  private handleAdminIssueRecoveryCode(req: MockRequest, ctx: { method: string; path: string; body: unknown; requestId: string }, userId: string): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const step = this.requireStepUp(guard.auth.token.auth_time);
    if (step) return step;
    const confirm = this.requireConfirm(ctx.body);
    if (confirm) return confirm;
    return this.withIdempotency(guard.auth, ctx, req, () => {
      const user = this.userById(userId);
      if (!user) return this.error(404, 'USER_NOT_FOUND', 'User not found', { requestId: ctx.requestId });
      const code = `RC-${this.nextUuid().replace(/-/g, '').slice(-8).toUpperCase()}`;
      const expiresAt = this.ms() + 30 * 60_000;
      this.state.codes.push({ code, purpose: 'recovery', user_id: user.user_id, expires_at: expiresAt, used: false });
      this.addAudit(
        { user_id: guard.auth.user.user_id, login: guard.auth.user.login, role: guard.auth.user.role },
        'user.reset_code',
        { type: 'user', id: user.user_id },
        'success',
        ctx.requestId,
      );
      return this.json(
        201,
        { user_id: user.user_id, code, expires_at: this.iso(expiresAt) },
        { 'Cache-Control': 'no-store' },
      );
    });
  }

  private handleAdminRevokeUserSessions(req: MockRequest, ctx: { method: string; path: string; body: unknown; requestId: string }, userId: string): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const step = this.requireStepUp(guard.auth.token.auth_time);
    if (step) return step;
    const confirm = this.requireConfirm(ctx.body);
    if (confirm) return confirm;
    return this.withIdempotency(guard.auth, ctx, req, () => {
      const user = this.userById(userId);
      if (!user) return this.error(404, 'USER_NOT_FOUND', 'User not found', { requestId: ctx.requestId });
      const revoked = this.revokeUserSessions(user.user_id);
      this.addAudit(
        { user_id: guard.auth.user.user_id, login: guard.auth.user.login, role: guard.auth.user.role },
        'user.revoke_sessions',
        { type: 'user', id: user.user_id },
        'success',
        ctx.requestId,
        { metadata: { revoked_sessions: revoked } },
      );
      return this.json(200, { revoked_sessions: revoked });
    });
  }

  private handleAdminListProfiles(req: MockRequest, ctx: { query: URLSearchParams }): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const userId = ctx.query.get('user_id');
    const status = ctx.query.get('status');
    const protocol = ctx.query.get('protocol');
    const items = this.state.profiles
      .filter((p) => !userId || p.user_id === userId)
      .map((p) => this.publicProfile(p, { admin: true }))
      .filter((p) => (!status || p.status === status) && (!protocol || p.protocol === protocol));
    return this.json(200, { items, next_cursor: null });
  }

  // ---------------------------------------------------------------------------
  // Admin: nodes & cascades
  // ---------------------------------------------------------------------------

  private handleAdminListNodes(req: MockRequest, ctx: { query: URLSearchParams }): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const q = (ctx.query.get('q') ?? '').trim().toLowerCase();
    const items = this.state.nodes
      .map((n) => this.publicNode(n))
      .filter((n) => !q || [n.node_id, n.slug, n.display_name, n.country, n.ip ?? '', n.gate_exit_id ?? ''].join(' ').toLowerCase().includes(q));
    return this.json(200, { items, next_cursor: null });
  }

  private handleAdminGetDiagnosticsStatus(req: MockRequest): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const probeConfigs = [
      { id: 'ru-mts', vantage_kind: 'ru' as const, url: 'https://ru-probe.example.invalid/probe', host: 'ru-probe.example.invalid', timeout_ms: 2000 },
      { id: 'global-fra', vantage_kind: 'global' as const, url: 'https://global-probe.example.invalid/probe', host: 'global-probe.example.invalid', timeout_ms: 2000 },
    ];
    const diags = this.state.nodes
      .map((n) => this.nodeDiagnostic(n))
      .filter((d) => !!d.checked_at);
    const controlChecks: ProbeCheck[] = [];
    const probeChecks = new Map<string, ProbeCheck[]>();
    for (const probe of probeConfigs) probeChecks.set(probe.id, []);
    for (const d of diags) {
      for (const c of d.checks ?? []) {
        if (c.vantage_kind === 'control' && (c.layer === 'tcp' || c.layer === 'tls' || c.layer === 'protocol')) {
          controlChecks.push(c);
        }
        const list = probeChecks.get(c.vantage);
        if (list) list.push(c);
      }
    }
    const controlLast = controlChecks.map((c) => c.checked_at).sort().pop() ?? null;
    const lastRun = diags.map((d) => d.checked_at).filter((v): v is string => !!v).sort().pop() ?? null;
    const externalProbes: DiagnosticsStatusResponse['external_probes'] = probeConfigs.map((probe) => {
      const checks = probeChecks.get(probe.id) ?? [];
      const events = checks
        .map((c) => ({
          at: c.checked_at,
          ok: !(c.layer === 'sensor' && c.outcome === 'error'),
          errorClass: c.layer === 'sensor' && c.outcome === 'error' ? c.error_class ?? 'sensor_error' : null,
        }))
        .sort((a, b) => new Date(a.at).getTime() - new Date(b.at).getTime());
      const last = events[events.length - 1];
      const lastOK = [...events].reverse().find((e) => e.ok)?.at ?? null;
      const lastError = [...events].reverse().find((e) => !e.ok)?.at ?? null;
      return {
        ...probe,
        status: !last ? 'unknown' : last.ok ? 'ok' : 'error',
        working: !!last && last.ok,
        last_checked_at: last?.at ?? null,
        last_ok_at: lastOK,
        last_error_at: lastError,
        error_class: last && !last.ok ? last.errorClass : null,
        nodes_checked: this.state.nodes.filter((n) => (this.nodeDiagnostic(n).checks ?? []).some((c) => c.vantage === probe.id)).length,
      };
    });
    const body: DiagnosticsStatusResponse = {
      enabled: true,
      interval_seconds: 120,
      timeout_ms: 1500,
      stale_after_seconds: 600,
      notify_cooldown_minutes: 60,
      tcp_ports: [28443],
      tls_probes: [],
      control_point: {
        id: 'control',
        vantage_kind: 'control',
        status: controlChecks.length > 0 ? 'ok' : 'unknown',
        last_checked_at: controlLast,
        error_class: null,
        nodes_checked: new Set(this.state.nodes.filter((n) => (this.nodeDiagnostic(n).checks ?? []).some((c) => c.vantage_kind === 'control' && (c.layer === 'tcp' || c.layer === 'tls' || c.layer === 'protocol'))).map((n) => n.node_id)).size,
      },
      external_probes: externalProbes,
      nodes_with_diagnostics: diags.length,
      total_nodes: this.state.nodes.length,
      last_run_at: lastRun,
      generated_at: this.iso(),
    };
    return this.json(200, body);
  }

  private handleAdminGetNode(req: MockRequest, ctx: { requestId: string }, nodeId: string): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const node = this.nodeById(nodeId);
    if (!node) return this.error(404, 'NODE_NOT_FOUND', 'Node not found', { requestId: ctx.requestId });
    return this.json(200, this.publicNode(node));
  }

  private handleAdminGetNodeDiagnostics(req: MockRequest, ctx: { requestId: string }, nodeId: string): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const node = this.nodeById(nodeId);
    if (!node) return this.error(404, 'NODE_NOT_FOUND', 'Node not found', { requestId: ctx.requestId });
    const diagnostic = this.nodeDiagnostic(node);
    const history = this.nodeDiagnosticHistory(node).map((item) => ({ ...item, effective_health: this.nodeEffectiveHealth(node) }));
    return this.json(200, { node_id: node.node_id, diagnostic, history });
  }

  private readonly healthRechecks = new Map<string, HealthRecheck>();

  private healthMatrixNode(node: MockNode): NodeHealthSummary {
    const view = this.publicNode(node);
    const diagnostic = this.nodeDiagnostic(node);
    const checkedAt = diagnostic.checked_at ?? view.health.last_checked ?? null;
    const roles: NodeHealthSummary['roles'] = [];
    if (view.capabilities.some((cap) => cap.direct)) roles.push('direct');
    if (view.capabilities.some((cap) => cap.cascade_entry)) roles.push('entry');
    if (view.capabilities.some((cap) => cap.cascade_exit)) roles.push('exit');
    const legacy = this.nodeEffectiveHealth(node);
    const warnings = diagnostic.checks.some((check) => check.layer === 'sensor' && check.outcome === 'error')
      ? ['SENSOR_DATA_INCOMPLETE'] : [];
    if (view.capabilities.some((cap) => cap.max_credentials && (cap.current_credentials ?? 0) * 100 / cap.max_credentials >= (cap.capacity_warning_percent ?? 80))) {
      warnings.push('CREDENTIAL_CAPACITY_LOW');
    }
    const status = !node.enabled ? 'unknown' : legacy === 'healthy' && warnings.length ? 'attention' : legacy;
    return {
      node_id: node.node_id, display_name: view.display_name, enabled: node.enabled, admin_only: Boolean(view.admin_only),
      roles, gate_version: '3.7.0', legacy_health: legacy,
      resources: checkedAt && node.enabled ? {
        checked_at: checkedAt, fresh: !diagnostic.stale, cpu_percent: 36.2, memory_percent: 51.8, disk_percent: 28, uptime_seconds: 356400,
      } : undefined,
      availability_24h: { percent: legacy === 'unhealthy' ? 78.9 : 100, samples: 360, unknown: 2 },
      health: {
        status, warnings, checked_at: checkedAt,
        confidence: diagnostic.confidence, freshness: !checkedAt ? 'missing' : diagnostic.stale ? 'stale' : 'fresh',
        reason: !node.enabled ? 'NODE_DISABLED' : status === 'healthy' ? 'CHECKS_PASSED' :
          status === 'attention' ? warnings[0]! : status === 'degraded' ? 'CLIENT_PATH_DEGRADED' :
            status === 'unhealthy' ? 'GATE_AND_CLIENT_PROBES_FAILED' : 'NO_OBSERVATIONS',
      },
      protocols: view.capabilities.map((cap) => {
        const modes: NodeHealthSummary['protocols'][number]['modes'] = [];
        if (cap.direct) modes.push('direct');
        if (cap.cascade_entry) modes.push('cascade_entry');
        if (cap.cascade_exit) modes.push('cascade_exit');
        if (cap.protocol === 'awg' && cap.cascade_entry) {
          modes.push('full');
          if (cap.split_enabled) modes.push('split');
        }
        const check = diagnostic.checks.find((c) => c.protocol === cap.protocol && c.outcome === 'ok');
        return {
          protocol: cap.protocol, modes, latency_ms: check?.latency_ms,
          health: {
            status: check ? 'healthy' : 'unknown', reason: check ? 'CHECKS_PASSED' : 'NO_PROTOCOL_DATA',
            warnings: [], confidence: 'low', checked_at: check?.checked_at ?? null, freshness: check ? 'fresh' : 'missing',
          },
        };
      }),
    };
  }

  private handleHealthMatrixNode(req: MockRequest, ctx: { requestId: string }, id: string): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const node = this.nodeById(id);
    if (!node) return this.error(404, 'NODE_NOT_FOUND', 'Node not found', { requestId: ctx.requestId });
    const existing = this.healthRechecks.get(id);
    if (req.method.toUpperCase() === 'POST') {
      if (!node.enabled) return this.error(409, 'VALIDATION_ERROR', 'Node is disabled', { requestId: ctx.requestId });
      if (existing?.status === 'queued') return this.json(202, existing);
      const job: HealthRecheck = { id: `health-${id}-${this.iso()}`, node_id: id, status: 'queued', requested_at: this.iso() };
      this.healthRechecks.set(id, job);
      return this.json(202, job);
    }
    if (existing?.status === 'queued') {
      this.healthRechecks.set(id, { ...existing, status: 'succeeded' });
    }
    const response: NodeHealthResponse = {
      node: this.healthMatrixNode(node),
      checks: this.nodeDiagnostic(node).checks.map((check) => ({
        ...check, path: check.vantage === 'm1nas' ? 'ssh_jump' : check.vantage_kind === 'control' ? 'direct' : 'external_sensor',
        transport: check.layer === 'gate' ? 'http' : check.layer === 'tcp' || check.layer === 'tls' ? 'tcp' : 'unknown',
        port: Number(check.target.match(/:(\d+)$/)?.[1]) || undefined,
      })),
      recheck: this.healthRechecks.get(id) ?? null,
      history: Array.from({ length: 24 }, (_, i) => ({
        hour: new Date(Date.parse(this.iso()) - (23 - i) * 3_600_000).toISOString(),
        healthy: i % 4 === 0 ? 23 : 29, attention: 1, degraded: 0, unhealthy: i % 4 === 0 ? 6 : 0, unknown: 0,
        cpu_max_percent: 36.2 + i % 6, memory_max_percent: 51.8, disk_max_percent: 28,
      })),
      host: {
        checked_at: this.iso(), network: [{ name: 'eth0', rx_dropped: 0, tx_dropped: 1 }],
        services: [{ name: 'avari-server-gate.service', state: 'active', restarts: 0 }],
        awg_interfaces: [], load_1: 0.48, swap_total_bytes: 0, inodes_percent: 18, conntrack_percent: 12, oom_kills: 0,
        ntp_synchronized: true,
      },
    };
    return this.json(200, response);
  }

  private handleAdminRecheckNodeDiagnostics(req: MockRequest, ctx: { requestId: string }, nodeId: string): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const node = this.nodeById(nodeId);
    if (!node) return this.error(404, 'NODE_NOT_FOUND', 'Node not found', { requestId: ctx.requestId });
    const nowIso = this.iso();
    const previous = this.nodeDiagnostic(node);
    const history = this.nodeDiagnosticHistory(node);
    const next: NodeDiagnostic = {
      ...previous,
      checked_at: nowIso,
      stale: false,
      checks: previous.checks.map((c) => ({ ...c, checked_at: nowIso })),
    };
    node.diagnostics = next;
    next.effective_health = this.nodeEffectiveHealth(node);
    node.last_checked = nowIso;
    history.unshift(next);
    if (history.length > 10) history.length = 10;
    this.addAudit(
      { user_id: guard.auth.user.user_id, login: guard.auth.user.login, role: guard.auth.user.role },
      'node.diagnostics_recheck',
      { type: 'node', id: node.node_id },
      'success',
      ctx.requestId,
      { metadata: { verdict: next.verdict, block_type: next.block_type } },
    );
    return this.json(200, { node_id: node.node_id, diagnostic: next, history });
  }

  private handleAdminUpdateNode(req: MockRequest, ctx: { method: string; path: string; body: unknown; requestId: string }, nodeId: string): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const step = this.requireStepUp(guard.auth.token.auth_time);
    if (step) return step;
    const confirm = this.requireConfirm(ctx.body);
    if (confirm) return confirm;
    return this.withIdempotency(guard.auth, ctx, req, () => {
      const body = ctx.body;
      if (!isRecord(body) || typeof body.expected_revision !== 'number') {
        return this.error(400, 'VALIDATION_ERROR', 'expected_revision is required', { requestId: ctx.requestId });
      }
      const node = this.nodeById(nodeId);
      if (!node) return this.error(404, 'NODE_NOT_FOUND', 'Node not found', { requestId: ctx.requestId });
      if (body.expected_revision !== node.revision) {
        return this.error(409, 'REVISION_CONFLICT', 'Node revision mismatch', { requestId: ctx.requestId });
      }
      if (body.display_name !== undefined) {
        if (typeof body.display_name !== 'string' || body.display_name.length < 1 || body.display_name.length > 64) {
          return this.error(400, 'VALIDATION_ERROR', 'display_name must be 1..64 chars', { requestId: ctx.requestId });
        }
        node.display_name = body.display_name;
      }
      if (body.country !== undefined) {
        if (typeof body.country !== 'string' || !/^[A-Za-z]{2}$/.test(body.country)) {
          return this.error(400, 'VALIDATION_ERROR', 'country must be 2 letters', { requestId: ctx.requestId });
        }
        node.country = body.country.toUpperCase();
      }
      if (body.enabled !== undefined) {
        if (typeof body.enabled !== 'boolean') return this.error(400, 'VALIDATION_ERROR', 'enabled must be boolean', { requestId: ctx.requestId });
        node.enabled = body.enabled;
      }
      if (body.billing_exclusive !== undefined) {
        if (typeof body.billing_exclusive !== 'boolean') return this.error(400, 'VALIDATION_ERROR', 'billing_exclusive must be boolean', { requestId: ctx.requestId });
        node.billing_exclusive = body.billing_exclusive;
      }
      if (body.monthly_cost_lmt !== undefined) {
        if (typeof body.monthly_cost_lmt !== 'number' || body.monthly_cost_lmt < 0) {
          return this.error(400, 'VALIDATION_ERROR', 'monthly_cost_lmt must be non-negative', { requestId: ctx.requestId });
        }
        node.monthly_cost_lmt = Math.floor(body.monthly_cost_lmt);
      }
      if (body.admin_only !== undefined) {
        if (typeof body.admin_only !== 'boolean') return this.error(400, 'VALIDATION_ERROR', 'admin_only must be boolean', { requestId: ctx.requestId });
        node.admin_only = body.admin_only;
      }
      node.revision += 1;
      node.updated_at = this.iso();
      this.addAudit(
        { user_id: guard.auth.user.user_id, login: guard.auth.user.login, role: guard.auth.user.role },
        'node.update',
        { type: 'node', id: node.node_id },
        'success',
        ctx.requestId,
        { metadata: { display_name: node.display_name, enabled: node.enabled, admin_only: node.admin_only } },
      );
      return this.json(200, this.publicNode(node));
    });
  }

  private handleAdminPutNodeCapabilities(req: MockRequest, ctx: { method: string; path: string; body: unknown; requestId: string }, nodeId: string): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const step = this.requireStepUp(guard.auth.token.auth_time);
    if (step) return step;
    const confirm = this.requireConfirm(ctx.body);
    if (confirm) return confirm;
    return this.withIdempotency(guard.auth, ctx, req, () => {
      const body = ctx.body;
      if (!isRecord(body) || typeof body.expected_revision !== 'number' || !Array.isArray(body.capabilities) || body.capabilities.length === 0) {
        return this.error(400, 'VALIDATION_ERROR', 'expected_revision and non-empty capabilities are required', { requestId: ctx.requestId });
      }
      const node = this.nodeById(nodeId);
      if (!node) return this.error(404, 'NODE_NOT_FOUND', 'Node not found', { requestId: ctx.requestId });
      if (body.expected_revision !== node.revision) {
        return this.error(409, 'REVISION_CONFLICT', 'Node revision mismatch', { requestId: ctx.requestId });
      }
      const nextCaps: MockNode['capabilities'] = [];
      for (const raw of body.capabilities) {
        if (!isRecord(raw)) return this.error(400, 'VALIDATION_ERROR', 'Invalid capability item', { requestId: ctx.requestId });
        const protocol = raw.protocol;
        if (typeof protocol !== 'string' || !isProtocol(protocol)) {
          return this.error(400, 'VALIDATION_ERROR', 'Invalid protocol in capabilities', { requestId: ctx.requestId });
        }
        if (nextCaps.some((c) => c.protocol === protocol)) {
          return this.error(400, 'VALIDATION_ERROR', 'Duplicate protocol in capabilities', { requestId: ctx.requestId });
        }
        const existing = node.capabilities.find((c) => c.protocol === protocol);
        const bool = (v: unknown): boolean | null => (typeof v === 'boolean' ? v : null);
        const direct = bool(raw.direct);
        const cascade_entry = bool(raw.cascade_entry);
        const cascade_exit = bool(raw.cascade_exit);
        const split_enabled = bool(raw.split_enabled);
        if (direct === null || cascade_entry === null || cascade_exit === null || split_enabled === null) {
          return this.error(400, 'VALIDATION_ERROR', 'Capability flags must be boolean', { requestId: ctx.requestId });
        }
        const max = raw.max_credentials ?? 0;
        if (typeof max !== 'number' || !Number.isSafeInteger(max) || max < 0) {
          return this.error(400, 'VALIDATION_ERROR', 'max_credentials must be a non-negative integer', { requestId: ctx.requestId });
        }
        nextCaps.push({
          protocol,
          direct,
          cascade_entry,
          cascade_exit,
          split_enabled,
          max_credentials: max,
          current_credentials: existing?.current_credentials ?? 0,
        });
      }
      node.capabilities = nextCaps;
      node.revision += 1;
      node.updated_at = this.iso();
      this.addAudit(
        { user_id: guard.auth.user.user_id, login: guard.auth.user.login, role: guard.auth.user.role },
        'node.capabilities',
        { type: 'node', id: node.node_id },
        'success',
        ctx.requestId,
        { metadata: { protocols: nextCaps.map((c) => c.protocol) } },
      );
      return this.json(200, this.publicNode(node));
    });
  }

  private splitEntriesForAdmin(): AWGEntrySplitView[] {
    const nowIso = this.iso();
    const entries = this.state.nodes.filter(
      (n) => n.enabled && this.nodeCap(n, 'awg')?.cascade_entry === true,
    );
    return entries.map((node) => {
      const split_enabled = this.nodeCap(node, 'awg')?.split_enabled === true;
      if (!this.state.gate_reachable) {
        return {
          node_id: node.node_id,
          split_enabled,
          split_status: { state: 'unknown', sets_state: 'unknown', route_state: 'unknown' },
        };
      }
      const custom = this.state.split_statuses?.[node.node_id];
      if (custom) {
        return { node_id: node.node_id, split_enabled, split_status: { ...custom } };
      }
      const split_status: AWGSplitStatus = {
        state: 'ok',
        sets_state: 'ok',
        checked_at: nowIso,
        last_attempt_at: nowIso,
        last_applied_at: nowIso,
        data_at: nowIso,
        source: 'ipdeny',
        loaded_prefixes: 18432,
        route_state: 'ok',
        route_checked_at: nowIso,
      };
      return { node_id: node.node_id, split_enabled, split_status };
    });
  }

  private handleAdminGetCascades(req: MockRequest): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const availability = this.availabilityFor('admin');
    const protocols: CascadeProtocolView[] = availability.protocols.flatMap((pa) => {
      if (!pa.cascade) return [];
      const cascade = this.state.cascades[pa.protocol];
      return [
        {
          protocol: pa.protocol,
          gate_state: pa.cascade.gate_state,
          revision: cascade.revision,
          available: pa.cascade.available,
          degraded: pa.cascade.degraded,
          reason: pa.cascade.reason ?? null,
          entry_nodes: pa.cascade.entry_nodes,
          exit_pool: pa.cascade.exit_pool,
          active_exit: pa.cascade.active_exit ?? null,
          failover_policy: {
            owner: 'gate',
            probe_interval_seconds: 10,
            timeout_seconds: 3,
            failure_threshold: 3,
            success_threshold: 3,
            cooldown_seconds: 60,
            auto_failback: false,
          },
          ...(pa.protocol === 'awg' ? { split_entries: this.splitEntriesForAdmin() } : {}),
          last_checked: this.state.gate_reachable ? cascade.last_checked : null,
        },
      ];
    });
    return this.json(200, { observed_at: this.iso(), protocols });
  }

  private handleAdminSwitchCascadeExit(req: MockRequest, ctx: { method: string; path: string; body: unknown; requestId: string }, protocolRaw: string): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const step = this.requireStepUp(guard.auth.token.auth_time);
    if (step) return step;
    const confirm = this.requireConfirm(ctx.body);
    if (confirm) return confirm;
    return this.withIdempotency(guard.auth, ctx, req, () => {
      const body = ctx.body;
      if (typeof protocolRaw !== 'string' || !isProtocol(protocolRaw)) {
        return this.error(400, 'VALIDATION_ERROR', 'Unknown protocol', { requestId: ctx.requestId });
      }
      const protocol: Protocol = protocolRaw;
      if (!supportsRoute(protocol, CASCADE_ROUTE)) {
        return this.error(400, 'VALIDATION_ERROR', 'route is not supported for protocol', { requestId: ctx.requestId });
      }
      if (!isRecord(body) || typeof body.expected_revision !== 'number' || typeof body.target_exit_node_id !== 'string') {
        return this.error(400, 'VALIDATION_ERROR', 'expected_revision and target_exit_node_id are required', { requestId: ctx.requestId });
      }
      if (!this.state.gate_reachable) {
        return this.error(503, 'NODE_UNAVAILABLE', 'Gate is unreachable; switch is unavailable', { requestId: ctx.requestId });
      }
      const cascade = this.state.cascades[protocol];
      if (body.expected_revision !== cascade.revision) {
        return this.error(409, 'REVISION_CONFLICT', 'Cascade revision mismatch', { requestId: ctx.requestId });
      }
      const node = this.nodeById(body.target_exit_node_id);
      if (!node) return this.error(404, 'NODE_NOT_FOUND', 'Target Exit node not found', { requestId: ctx.requestId });
      const cap = this.nodeCap(node, protocol);
      if (!cap || !cap.cascade_exit) {
        return this.error(409, 'NO_ELIGIBLE_NODE', 'Target node is not a cascade Exit for this protocol', { requestId: ctx.requestId });
      }
      if (!node.enabled || !this.nodeUsable(node) || node.egress_health !== 'healthy') {
        return this.error(503, 'NODE_UNAVAILABLE', 'Target Exit node is not healthy', { requestId: ctx.requestId });
      }
      const nowIso = this.iso();
      const op: MockOperation = {
        operation_id: this.nextUuid(),
        type: 'switch_cascade_exit',
        status: 'pending',
        user_id: guard.auth.user.user_id,
        profile_id: null,
        credential_id: null,
        node_id: node.node_id,
        protocol,
        error: null,
        attempts: 0,
        created_at: nowIso,
        updated_at: nowIso,
        _apply_at: this.ms() + this.applyDelayMs,
        _action: 'switch_cascade',
        _target_node_id: node.node_id,
        _target_profile_id: null,
        _target_protocol: protocol,
      };
      this.state.operations.push(op);
      this.addAudit(
        { user_id: guard.auth.user.user_id, login: guard.auth.user.login, role: guard.auth.user.role },
        'cascade.switch',
        { type: 'cascade', id: protocol },
        'success',
        ctx.requestId,
        {
          operationId: op.operation_id,
          metadata: {
            target_exit_node_id: node.node_id,
            display_name: node.display_name,
            ...(typeof body.reason === 'string' ? { reason: body.reason.slice(0, 200) } : {}),
          },
        },
      );
      return this.json(
        202,
        { operation_id: op.operation_id, protocol, accepted_at: nowIso },
        { 'Cache-Control': 'no-store' },
      );
    });
  }

  // ---------------------------------------------------------------------------
  // Admin: operations & audit
  // ---------------------------------------------------------------------------

  private handleAdminListOperations(req: MockRequest, ctx: { query: URLSearchParams }): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const status = ctx.query.get('status');
    const userId = ctx.query.get('user_id');
    const type = ctx.query.get('type');
    const q = (ctx.query.get('q') ?? '').trim().toLowerCase();
    const items = this.state.operations
      .filter((op) => (!status || op.status === status) && (!userId || op.user_id === userId) && (!type || op.type === type))
      .filter((op) => !q || [op.operation_id, op.type, op.status, op.user_id ?? '', op.profile_id ?? '', op.node_id ?? '', op.protocol ?? '', op.error?.code ?? '', op.error?.message ?? ''].join(' ').toLowerCase().includes(q))
      .slice()
      .sort((a, b) => b.created_at.localeCompare(a.created_at))
      .map((op) => this.publicOperation(op));
    return this.json(200, { items, next_cursor: null });
  }


  /** Test/demo helper: create an MCP token for a user and simulate N calls. */
  seedMcpToken(userLogin: string, name: string, calls = 0): string {
    const user = this.state.users.find((u) => u.login === userLogin);
    if (!user) throw new Error(`Unknown user: ${userLogin}`);
    const id = this.nextUuid();
    this.mcpTokens.set(id, {
      id,
      user_id: user.user_id,
      name,
      token: `avm_mock_${id.replace(/-/g, '')}`,
      created_at: this.iso(),
      expires_at: this.ms() + 90 * 24 * 3600 * 1000,
      revoked_at: null,
      last_used_at: calls > 0 ? this.iso() : null,
      call_count: calls,
    });
    return id;
  }

  private handleAdminMcpOverview(req: MockRequest, _ctx: { requestId: string }): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    this.expireMcpActions();
    const now = this.ms();
    const items = Array.from(this.mcpTokens.values())
      .map((t) => {
        const user = this.userById(t.user_id);
        const actions = Array.from(this.mcpActions.values()).filter((a) => a.token_id === t.id);
        const status = t.revoked_at ? 'revoked' : t.expires_at <= now ? 'expired' : 'active';
        return {
          id: t.id,
          name: t.name,
          user_id: t.user_id,
          login: user?.login ?? 'unknown',
          role: user?.role ?? 'user',
          user_status: user?.status ?? 'active',
          status,
          created_at: t.created_at,
          expires_at: new Date(t.expires_at).toISOString(),
          revoked_at: t.revoked_at,
          last_used_at: t.last_used_at,
          call_count: t.call_count,
          actions_total: actions.length,
          actions_pending: actions.filter((a) => a.status === 'pending').length,
          actions_accepted: actions.filter((a) => a.status === 'accepted').length,
          actions_failed: actions.filter((a) => a.status === 'failed').length,
          actions_rejected: actions.filter((a) => a.status === 'rejected').length,
          actions_expired: actions.filter((a) => a.status === 'expired').length,
        };
      })
      .sort((a, b) => b.created_at.localeCompare(a.created_at));
    const stats = {
      total_tokens: items.length,
      active_tokens: items.filter((i) => i.status === 'active').length,
      revoked_tokens: items.filter((i) => i.status === 'revoked').length,
      expired_tokens: items.filter((i) => i.status === 'expired').length,
      total_calls: items.reduce((sum, i) => sum + i.call_count, 0),
      calls_24h: items.reduce((sum, i) => sum + i.call_count, 0),
      actions_total: items.reduce((sum, i) => sum + i.actions_total, 0),
      actions_24h: items.reduce((sum, i) => sum + i.actions_total, 0),
      actions_pending: items.reduce((sum, i) => sum + i.actions_pending, 0),
      actions_accepted: items.reduce((sum, i) => sum + i.actions_accepted, 0),
      actions_failed: items.reduce((sum, i) => sum + i.actions_failed, 0),
      actions_rejected: items.reduce((sum, i) => sum + i.actions_rejected, 0),
      actions_expired: items.reduce((sum, i) => sum + i.actions_expired, 0),
    };
    const usageMap = new Map<string, number>();
    for (const ev of this.state.audit ?? []) {
      const rec = ev as unknown as { action?: string; target?: { id?: string } };
      if (rec.action === 'mcp_agent.call' && rec.target?.id) {
        usageMap.set(rec.target.id, (usageMap.get(rec.target.id) ?? 0) + 1);
      }
    }
    const tool_usage = Array.from(usageMap.entries())
      .map(([tool, calls]) => ({ tool, calls }))
      .sort((a, b) => b.calls - a.calls);
    return this.json(200, { generated_at: this.iso(), stats, tool_usage, items }, { 'Cache-Control': 'no-store' });
  }

  private handleAdminRevokeMcpToken(
    req: MockRequest,
    ctx: { method: string; path: string; body: unknown; requestId: string },
    tokenId: string,
  ): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const step = this.requireStepUp(guard.auth.token.auth_time);
    if (step) return step;
    const confirm = this.requireConfirm(ctx.body);
    if (confirm) return confirm;
    return this.withIdempotency(guard.auth, ctx, req, () => {
      const token = this.mcpTokens.get(tokenId);
      if (!token) return this.error(404, 'MCP_TOKEN_NOT_FOUND', 'MCP token not found', { requestId: ctx.requestId });
      if (!token.revoked_at) token.revoked_at = this.iso();
      this.expireMcpActions({ tokenId, force: true });
      this.addAudit(
        { user_id: guard.auth.user.user_id, login: guard.auth.user.login, role: guard.auth.user.role },
        'admin.mcp_token.revoke',
        { type: 'mcp_token', id: tokenId },
        'success',
        ctx.requestId,
      );
      return this.json(200, { token_id: tokenId, revoked: true }, { 'Cache-Control': 'no-store' });
    });
  }

  private handleAdminListAudit(req: MockRequest, ctx: { query: URLSearchParams }): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const actorId = ctx.query.get('actor_id');
    const action = ctx.query.get('action');
    const q = (ctx.query.get('q') ?? '').trim().toLowerCase();
    const items = this.state.audit
      .filter((e) => (!actorId || e.actor.user_id === actorId) && (!action || e.action === action))
      .filter((e) => !q || [e.audit_id, e.action, e.actor.user_id, e.actor.login ?? '', e.target.type, e.target.id, e.operation_id ?? '', e.request_id, e.result].join(' ').toLowerCase().includes(q))
      .slice()
      .sort((a, b) => b.at.localeCompare(a.at));
    return this.json(200, { items, next_cursor: null });
  }

  private handleGetMyNotifications(req: MockRequest, _ctx: { requestId: string }): MockResponse {
    const auth = this.resolveAuth(req);
    if (!auth.ok) return auth.response;
    const denied = this.requireApproved(auth.user);
    if (denied) return denied;
    const user = auth.user;
    const b = this.billingState();
    const role = user.billing_role ?? 'standard';
    const activePlan = role === 'standard' || role === 'premium';
    const balance = b.balances[user.user_id] ?? 0;
    const lowBalance = activePlan && (balance <= 0 || Math.floor(balance / 10) <= 7);
    const items: Array<{ id: string; kind: string; tone: 'info' | 'warning' | 'danger'; title: string; body: string; href: string }> = [];
    if (lowBalance) {
      items.push({
        id: 'billing_low_balance', kind: 'billing', tone: 'warning',
        title: 'Пора пополнить баланс',
        body: balance <= 0 ? 'Баланс исчерпан или отрицательный — пополните кошелёк.' : 'Пополните баланс, чтобы ежедневное списание продолжало работать.',
        href: '/app#billing',
      });
    }
    if (b.notices.some((n) => n.user_id === user.user_id && n.status === 'new')) {
      items.push({
        id: 'billing_notice_pending', kind: 'billing', tone: 'info',
        title: 'Сообщение о пополнении отправлено',
        body: 'Администратор проверит перевод и пополнит баланс.',
        href: '/app#billing',
      });
    }
    this.expireMcpActions({ userId: user.user_id });
    const pendingActions = Array.from(this.mcpActions.values()).filter((a) => a.user_id === user.user_id && a.status === 'pending').length;
    if (pendingActions > 0) {
      items.push({
        id: 'mcp_actions_pending', kind: 'mcp', tone: 'warning',
        title: 'Заявки AI-агентов ждут решения',
        body: `${pendingActions} заявок ждут вашего подтверждения.`,
        href: '/app/agents',
      });
    }
    const unavailableProfiles = this.state.profiles.filter((p) => p.user_id === user.user_id && this.effectiveStatus(p) === 'unavailable').length;
    if (unavailableProfiles > 0) {
      items.push({
        id: 'profiles_unavailable', kind: 'profile', tone: 'danger',
        title: 'Есть недоступные ключи',
        body: `${unavailableProfiles} ключей сейчас недоступны.`,
        href: '/app#keys',
      });
    }
    return this.json(200, { items, total: items.length }, { 'Cache-Control': 'no-store' });
  }

  private handleAdminNotifications(req: MockRequest, _ctx: { requestId: string }): MockResponse {
    const guard = this.adminGuard(req);
    if (!guard.ok) return guard.response;
    const pendingRegs = this.state.registrations.filter((r) => r.status === 'pending').length;
    const pendingOps = this.state.operations.filter((op) => op.status === 'pending' || op.status === 'dispatched').length;
    const newNotices = this.billingState().notices.filter((n) => n.status === 'new').length;
    const problemNodes = this.state.nodes.filter((n) => {
      if (!n.enabled) return false;
      const health = this.nodeEffectiveHealth(n);
      return health === 'unhealthy' || health === 'degraded';
    }).length;
    const items: Array<{ id: string; kind: string; tone: 'info' | 'warning' | 'danger'; title: string; body: string; href: string }> = [];
    if (pendingRegs > 0) {
      items.push({
        id: 'admin_registrations_pending', kind: 'registration', tone: 'warning',
        title: 'Заявки ждут решения', body: `${pendingRegs} заявок ждут подтверждения.`,
        href: '/admin/registrations',
      });
    }
    if (pendingOps > 0) {
      items.push({
        id: 'admin_operations_pending', kind: 'operation', tone: 'info',
        title: 'Операции в работе', body: `${pendingOps} операций ожидают применения.`,
        href: '/admin/operations',
      });
    }
    if (newNotices > 0) {
      items.push({
        id: 'admin_billing_notices', kind: 'billing', tone: 'warning',
        title: 'Новые сообщения о пополнении', body: `${newNotices} сообщений ждут проверки.`,
        href: '/admin/billing',
      });
    }
    if (problemNodes > 0) {
      items.push({
        id: 'admin_nodes_problem', kind: 'node', tone: 'danger',
        title: 'Проблемные узлы', body: `${problemNodes} узлов недоступны или деградированы.`,
        href: '/admin/nodes',
      });
    }
    return this.json(200, {
      items,
      total: items.length,
      counters: {
        pending_registrations: pendingRegs,
        pending_operations: pendingOps,
        new_billing_notices: newNotices,
        problem_nodes: problemNodes,
      },
    }, { 'Cache-Control': 'no-store' });
  }
}

export { EXAMPLE_PASSWORDS };
