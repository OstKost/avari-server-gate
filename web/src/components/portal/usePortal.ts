import { useCallback, useEffect, useMemo, useState } from 'react';
import { isApiError } from '../../api/errors';
import { useStepUp } from '../../auth/StepUpContext';
import type { Api } from '../../api/endpoints';
import type {
  AvailabilityResponse,
  CascadeMode,
  CreateProfileRequest,
  CreateProfileResponse,
  MeResponse,
  MyBillingResponse,
  MyUsageResponse,
  Profile,
  ProfileStatus,
  Protocol,
  Route,
} from '../../api/types';
import { useOperationPolling } from '../../hooks/useOperation';
import type { Tone } from '../../ds/ui';
import { isUsableHealth } from '../../lib/diagnostics';
import { cascadeModeForRotate } from '../../lib/cascadeMode';
import { CASCADE_ROUTE } from '../../generated/protocols';

export type KeyTone = 'success' | 'info' | 'warning' | 'danger' | 'neutral';

export interface KeyStatusView {
  label: string;
  tone: KeyTone;
  canConnect: boolean;
  busy: boolean;
}

/** Преобразует статус API в человеческий статус нового дизайна. */
export function keyStatusView(status: ProfileStatus): KeyStatusView {
  switch (status) {
    case 'active':
      return { label: 'Работает', tone: 'success', canConnect: true, busy: false };
    case 'provisioning':
      return { label: 'Настраивается', tone: 'info', canConnect: false, busy: true };
    case 'rotation_pending':
      return { label: 'Ротация…', tone: 'warning', canConnect: false, busy: true };
    case 'revocation_pending':
      return { label: 'Отзывается…', tone: 'warning', canConnect: false, busy: true };
    case 'unavailable':
      return { label: 'Не работает', tone: 'danger', canConnect: false, busy: false };
    case 'revoked':
      return { label: 'Отключён', tone: 'neutral', canConnect: false, busy: false };
    case 'failed':
      return { label: 'Ошибка', tone: 'danger', canConnect: false, busy: false };
    default:
      return { label: status, tone: 'neutral', canConnect: false, busy: false };
  }
}

export function statusTone(tone: KeyTone): Tone {
  return tone;
}

export type KeyServerIssueCode =
  | 'GATE_UNKNOWN'
  | 'CASCADE_NO_ENTRY'
  | 'CASCADE_NO_EXIT'
  | 'CASCADE_UNAVAILABLE'
  | 'ENTRY_UNAVAILABLE'
  | 'EXIT_UNAVAILABLE'
  | 'DIRECT_UNAVAILABLE'
  | 'NODE_UNAVAILABLE';

export interface KeyServerIssue {
  code: KeyServerIssueCode;
  message: string;
}

function cascadeReasonMessage(code: string | undefined, message: string | undefined): string {
  switch (code) {
    case 'GATE_UNREACHABLE':
      return 'Gate недоступен — состояние каскада неизвестно.';
    case 'NO_CASCADE_ENTRY':
      return 'нет здорового Entry-сервера.';
    case 'NO_HEALTHY_EXIT':
      return 'нет здорового Exit-сервера.';
    case 'ALL_DIRECT_UNAVAILABLE':
    case 'NO_HEALTHY_NODE':
    case 'NODE_UNREACHABLE':
    case 'EGRESS_UNHEALTHY':
      return message ? `сервер недоступен (${message}).` : 'сервер недоступен.';
    default:
      return message ? `каскад недоступен (${message}).` : 'каскад недоступен.';
  }
}

/**
 * Проверяет, работает ли активный ключ с учётом текущего состояния серверов
 * из /v1/availability. Возвращает null, если ключ доступен или данных ещё нет.
 */
export function keyServerIssue(
  profile: Pick<Profile, 'protocol' | 'route' | 'node'>,
  availability: AvailabilityResponse | null,
): KeyServerIssue | null {
  if (!availability) return null;
  const pa = availability.protocols.find((p) => p.protocol === profile.protocol);
  if (!pa) return null;

  if (profile.route === CASCADE_ROUTE) {
    const cascade = pa.cascade;
    if (!cascade) {
      return { code: 'CASCADE_UNAVAILABLE', message: 'каскад недоступен.' };
    }
    if (cascade.gate_state !== 'known') {
      return { code: 'GATE_UNKNOWN', message: 'Gate недоступен — состояние сервера неизвестно.' };
    }
    const entries = cascade.entry_nodes ?? [];
    const entry = entries.find((n) => n.node_id === profile.node.node_id);
    if (!entry || !isUsableHealth(entry.health)) {
      return { code: 'ENTRY_UNAVAILABLE', message: `Entry-сервер ${profile.node.display_name} недоступен.` };
    }
    if (!cascade.available) {
      const code = cascade.reason?.code;
      if (code === 'NO_CASCADE_ENTRY') {
        return { code: 'CASCADE_NO_ENTRY', message: 'нет здорового Entry-сервера.' };
      }
      if (code === 'NO_HEALTHY_EXIT') {
        return { code: 'CASCADE_NO_EXIT', message: 'нет здорового Exit-сервера.' };
      }
      return {
        code: 'CASCADE_UNAVAILABLE',
        message: cascadeReasonMessage(code, cascade.reason?.message),
      };
    }
    const exit = cascade.active_exit;
    if (!exit) {
      return { code: 'EXIT_UNAVAILABLE', message: 'активный Exit не назначен.' };
    }
    const poolExit = cascade.exit_pool?.exits?.find((e) => e.node_id === exit.node_id);
    if (exit.egress_health !== 'healthy' || (poolExit && (!isUsableHealth(poolExit.node_health) || poolExit.egress_health !== 'healthy'))) {
      return { code: 'EXIT_UNAVAILABLE', message: `Exit-сервер ${exit.display_name} недоступен.` };
    }
    return null;
  }

  const direct = pa.direct;
  if (!direct.available) {
    return {
      code: 'DIRECT_UNAVAILABLE',
      message: direct.reason?.code ? cascadeReasonMessage(direct.reason.code, direct.reason.message) : 'прямой сервер недоступен.',
    };
  }
  const node = (direct.nodes ?? []).find((n) => n.node_id === profile.node.node_id);
  if (!node || !isUsableHealth(node.health)) {
    return { code: 'NODE_UNAVAILABLE', message: `сервер ${profile.node.display_name} недоступен.` };
  }
  return null;
}

/** Статус ключа с поправкой на текущее состояние серверов (для активных профилей). */
export function keyStatusViewFor(
  profile: Pick<Profile, 'status' | 'protocol' | 'route' | 'node'>,
  availability: AvailabilityResponse | null,
): KeyStatusView {
  const base = keyStatusView(profile.status);
  if (profile.status !== 'active') return base;
  if (!keyServerIssue(profile, availability)) return base;
  return { label: 'Не работает', tone: 'danger', canConnect: false, busy: false };
}

/** Пояснение для ключа, который не работает из-за состояния сервера. */
export function keyServerIssueNote(
  profile: Pick<Profile, 'protocol' | 'route' | 'node'>,
  availability: AvailabilityResponse | null,
): string | null {
  const issue = keyServerIssue(profile, availability);
  if (!issue) return null;
  return `Ключ сейчас не работает: ${issue.message} Ключ не отзывается автоматически и заработает, когда сервер вернётся в строй.`;
}

export function activeExitFor(
  availability: AvailabilityResponse | null,
  profile: Pick<Profile, 'route' | 'protocol'>,
): NonNullable<AvailabilityResponse['protocols'][number]['cascade']>['active_exit'] | null {
  if (!availability || profile.route !== CASCADE_ROUTE) return null;
  return availability.protocols.find((p) => p.protocol === profile.protocol)?.cascade?.active_exit ?? null;
}

export function cascadeEntryFor(availability: AvailabilityResponse | null, protocol: Protocol): string | null {
  return availability?.protocols.find((p) => p.protocol === protocol)?.cascade?.entry_nodes[0]?.display_name ?? null;
}

export function protocolAvailability(availability: AvailabilityResponse | null, protocol: Protocol) {
  return availability?.protocols.find((p) => p.protocol === protocol) ?? null;
}

export interface AvailabilityNodeInfo {
  node_id: string;
  display_name: string;
  country: string;
  health: 'healthy' | 'degraded' | 'unhealthy' | 'unknown';
  last_checked: string | null;
  roles: string[];
  protocols: Protocol[];
  egress: 'healthy' | 'unhealthy' | 'unknown' | null;
  checks: string[];
}

function healthRank(health: AvailabilityNodeInfo['health']): number {
  if (health === 'healthy') return 3;
  if (health === 'degraded') return 2;
  if (health === 'unhealthy') return 1;
  return 0;
}

/** Сводит узлы из /v1/availability (direct, entry, exit pool) в единый список. */
export function collectAvailabilityNodes(availability: AvailabilityResponse | null): AvailabilityNodeInfo[] {
  if (!availability) return [];
  const map = new Map<string, AvailabilityNodeInfo>();
  const touch = (nodeId: string, displayName: string, country: string, health: 'healthy' | 'degraded' | 'unhealthy' | 'unknown', lastChecked?: string | null) => {
    let entry = map.get(nodeId);
    if (!entry) {
      entry = {
        node_id: nodeId,
        display_name: displayName,
        country,
        health,
        last_checked: lastChecked ?? null,
        roles: [],
        protocols: [],
        egress: null,
        checks: [],
      };
      map.set(nodeId, entry);
    } else if (healthRank(health) > healthRank(entry.health)) {
      entry.health = health;
    }
    if (!entry.last_checked && lastChecked) entry.last_checked = lastChecked;
    return entry;
  };
  for (const pa of availability.protocols) {
    for (const n of pa.direct.nodes ?? []) {
      const entry = touch(n.node_id, n.display_name, n.country, n.health, n.last_checked);
      if (!entry.roles.includes('Direct')) entry.roles.push('Direct');
      if (!entry.protocols.includes(pa.protocol)) entry.protocols.push(pa.protocol);
    }
    for (const n of pa.cascade?.entry_nodes ?? []) {
      const entry = touch(n.node_id, n.display_name, n.country, n.health, n.last_checked);
      if (!entry.roles.includes('Entry')) entry.roles.push('Entry');
      if (!entry.protocols.includes(pa.protocol)) entry.protocols.push(pa.protocol);
    }
    for (const ex of pa.cascade?.exit_pool?.exits ?? []) {
      const entry = touch(ex.node_id, ex.display_name, ex.country, ex.node_health, ex.last_checked);
      if (!entry.roles.includes('Exit')) entry.roles.push('Exit');
      if (!entry.protocols.includes(pa.protocol)) entry.protocols.push(pa.protocol);
      if (ex.active) {
        entry.egress = ex.egress_health;
        if (!entry.roles.includes('Активный Exit')) entry.roles.push('Активный Exit');
      } else if (entry.egress === null) {
        entry.egress = ex.egress_health;
      }
    }
  }
  return Array.from(map.values());
}

export function nodeChoicesFor(
  availability: AvailabilityResponse | null,
  protocol: Protocol,
  route: Route,
): AvailabilityResponse['protocols'][number]['direct']['nodes'] {
  const pa = protocolAvailability(availability, protocol);
  if (!pa) return [];
  return route === 'direct' ? pa.direct.nodes : (pa.cascade?.entry_nodes ?? []);
}

export interface PortalController {
  profiles: Profile[];
  availability: AvailabilityResponse | null;
  usage: MyUsageResponse | null;
  billing: MyBillingResponse | null;
  usageError: unknown;
  billingError: unknown;
  loading: boolean;
  refreshing: boolean;
  loadError: unknown;
  availabilityError: unknown;
  reload: () => Promise<void>;
  refreshUsage: () => Promise<MyUsageResponse | null>;
  reloadBilling: () => Promise<MyBillingResponse | null>;
  create: (body: CreateProfileRequest) => Promise<CreateProfileResponse>;
  createBusy: boolean;
  createError: unknown;
  resetCreateError: () => void;
  createOp: ReturnType<typeof useOperationPolling>;
  mutate: (type: 'rotate' | 'revoke', profile: Profile, reason?: string, cascadeMode?: CascadeMode) => Promise<void>;
  actionBusy: boolean;
  actionError: unknown;
  actionOp: ReturnType<typeof useOperationPolling>;
}

export function usePortal(
  api: Api,
  _user: MeResponse,
  onRefreshUser?: () => void,
  enabled = true,
  withBilling = true,
): PortalController {
  const { runWithStepUp } = useStepUp();
  const [profiles, setProfiles] = useState<Profile[]>([]);
  const [availability, setAvailability] = useState<AvailabilityResponse | null>(null);
  const [usage, setUsage] = useState<MyUsageResponse | null>(null);
  const [billing, setBilling] = useState<MyBillingResponse | null>(null);
  const [usageError, setUsageError] = useState<unknown>(null);
  const [billingError, setBillingError] = useState<unknown>(null);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [loadError, setLoadError] = useState<unknown>(null);
  const [availabilityError, setAvailabilityError] = useState<unknown>(null);
  const [createBusy, setCreateBusy] = useState(false);
  const [createError, setCreateError] = useState<unknown>(null);
  const [actionBusy, setActionBusy] = useState(false);
  const [actionError, setActionError] = useState<unknown>(null);

  const createOp = useOperationPolling(api);
  const actionOp = useOperationPolling(api);

  const refreshUsage = useCallback(async (): Promise<MyUsageResponse | null> => {
    try {
      const next = await api.getMyUsage();
      setUsage(next);
      setUsageError(null);
      return next;
    } catch (err) {
      setUsageError(err);
      return null;
    }
  }, [api]);

  const reloadBilling = useCallback(async (): Promise<MyBillingResponse | null> => {
    if (!withBilling) return null;
    try {
      const next = await api.getMyBilling();
      setBilling(next);
      setBillingError(null);
      return next;
    } catch (err) {
      setBillingError(err);
      return null;
    }
  }, [api, withBilling]);

  const loadAll = useCallback(async () => {
    setRefreshing(true);
    setLoadError(null);
    setAvailabilityError(null);
    const [profilesRes, availabilityRes, usageRes, billingRes] = await Promise.allSettled([
      api.listProfiles(),
      api.getAvailability(),
      api.getMyUsage(),
      withBilling ? api.getMyBilling() : Promise.resolve<MyBillingResponse | null>(null),
    ]);
    if (profilesRes.status === 'fulfilled') setProfiles(profilesRes.value.items);
    else setLoadError(profilesRes.reason);
    if (availabilityRes.status === 'fulfilled') setAvailability(availabilityRes.value);
    else setAvailabilityError(availabilityRes.reason);
    if (usageRes.status === 'fulfilled') {
      setUsage(usageRes.value);
      setUsageError(null);
    } else {
      setUsageError(usageRes.reason);
    }
    if (withBilling) {
      if (billingRes.status === 'fulfilled' && billingRes.value) {
        setBilling(billingRes.value);
        setBillingError(null);
      } else if (billingRes.status === 'rejected') {
        setBillingError(billingRes.reason);
      }
    }
    setLoading(false);
    setRefreshing(false);
  }, [api, withBilling]);

  useEffect(() => {
    if (!enabled) {
      setLoading(false);
      return;
    }
    void loadAll();
  }, [enabled, loadAll]);

  useEffect(() => {
    if (!enabled) return;
    const refreshIfVisible = () => {
      if (typeof document !== 'undefined' && document.visibilityState === 'hidden') return;
      void refreshUsage();
    };
    const timer = window.setInterval(refreshIfVisible, 60_000);
    window.addEventListener('focus', refreshIfVisible);
    document.addEventListener('visibilitychange', refreshIfVisible);
    return () => {
      window.clearInterval(timer);
      window.removeEventListener('focus', refreshIfVisible);
      document.removeEventListener('visibilitychange', refreshIfVisible);
    };
  }, [enabled, refreshUsage]);

  const refreshAfterOperation = useCallback(
    (op: { status: string }) => {
      void loadAll();
      if (op.status === 'applied') onRefreshUser?.();
    },
    [loadAll, onRefreshUser],
  );

  const create = useCallback(
    async (body: CreateProfileRequest): Promise<CreateProfileResponse> => {
      setCreateError(null);
      createOp.reset();
      setCreateBusy(true);
      try {
        const result = await api.createProfile(body);
        createOp.track(result.operation_id, refreshAfterOperation);
        void loadAll();
        return result;
      } catch (err) {
        setCreateError(err);
        throw err;
      } finally {
        setCreateBusy(false);
      }
    },
    [api, createOp, loadAll, refreshAfterOperation],
  );

  const mutate = useCallback(
    async (type: 'rotate' | 'revoke', profile: Profile, reason?: string, cascadeMode?: CascadeMode): Promise<void> => {
      setActionError(null);
      actionOp.reset();
      setActionBusy(true);
      try {
        const mode = type === 'rotate' ? cascadeModeForRotate(availability, profile, cascadeMode) : undefined;
        const body = {
          expected_revision: profile.revision,
          ...(type === 'revoke' && reason?.trim() ? { reason: reason.trim() } : {}),
          ...(mode ? { cascade_mode: mode } : {}),
        };
        const keyLabel = profile.label || profile.technical_name || 'Профиль';
        const summary =
          type === 'rotate'
            ? `Ротация ключа «${keyLabel}» (${profile.node.display_name})`
            : `Отзыв ключа «${keyLabel}» (${profile.node.display_name})`;
        const result = await runWithStepUp(
          () =>
            type === 'rotate'
              ? api.rotateProfile(profile.profile_id, body)
              : api.revokeProfile(profile.profile_id, body),
          summary,
        );
        actionOp.track(result.operation_id, refreshAfterOperation);
        void loadAll();
      } catch (err) {
        if (!(isApiError(err) && err.code === 'STEP_UP_REQUIRED')) setActionError(err);
      } finally {
        setActionBusy(false);
      }
    },
    [actionOp, api, availability, loadAll, refreshAfterOperation, runWithStepUp],
  );

  const resetCreateError = useCallback(() => setCreateError(null), []);

  return useMemo(
    () => ({
      profiles,
      availability,
      usage,
      billing,
      usageError,
      billingError,
      loading,
      refreshing,
      loadError,
      availabilityError,
      reload: loadAll,
      refreshUsage,
      reloadBilling,
      create,
      createBusy,
      createError,
      resetCreateError,
      createOp,
      mutate,
      actionBusy,
      actionError,
      actionOp,
    }),
    [
      profiles,
      availability,
      usage,
      billing,
      usageError,
      billingError,
      loading,
      refreshing,
      loadError,
      availabilityError,
      loadAll,
      refreshUsage,
      reloadBilling,
      create,
      createBusy,
      createError,
      resetCreateError,
      createOp,
      mutate,
      actionBusy,
      actionError,
      actionOp,
    ],
  );
}

export function useProfileSecret(api: Api) {
  const [secretProfile, setSecretProfile] = useState<Profile | null>(null);
  const [secret, setSecret] = useState<Awaited<ReturnType<Api['getProfileSecret']>> | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [retryAfter, setRetryAfter] = useState(0);

  useEffect(() => {
    if (retryAfter <= 0) return;
    const t = window.setTimeout(() => setRetryAfter((v) => Math.max(0, v - 1)), 1000);
    return () => window.clearTimeout(t);
  }, [retryAfter]);

  const clear = useCallback(() => {
    setSecret(null);
    setSecretProfile(null);
    setError(null);
  }, []);

  const request = useCallback(
    async (profile: Profile, options?: { show?: boolean }) => {
      if (retryAfter > 0) return null;
      setError(null);
      setBusy(true);
      try {
        const res = await api.getProfileSecret(profile.profile_id);
        if (options?.show !== false) {
          setSecret(res);
          setSecretProfile(profile);
        }
        return res;
      } catch (err) {
        setError(err);
        const e = err as { code?: string; retryAfter?: number };
        if (e.code === 'RATE_LIMITED' && e.retryAfter) setRetryAfter(e.retryAfter);
        return null;
      } finally {
        setBusy(false);
      }
    },
    [api, retryAfter],
  );

  return { secret, secretProfile, busy, error, retryAfter, request, clear };
}
