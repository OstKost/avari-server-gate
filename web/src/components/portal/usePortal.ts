import { useCallback, useEffect, useMemo, useState } from 'react';
import { isApiError } from '../../api/errors';
import { useStepUp } from '../../auth/StepUpContext';
import type { Api } from '../../api/endpoints';
import type {
  AvailabilityResponse,
  CreateProfileRequest,
  CreateProfileResponse,
  MeResponse,
  Profile,
  ProfileStatus,
  Protocol,
  Route,
} from '../../api/types';
import { useOperationPolling } from '../../hooks/useOperation';
import type { Tone } from '../../ds/ui';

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
      return { label: 'Недоступен', tone: 'danger', canConnect: false, busy: false };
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

export function activeExitFor(
  availability: AvailabilityResponse | null,
  profile: Pick<Profile, 'route' | 'protocol'>,
): AvailabilityResponse['protocols'][number]['cascade']['active_exit'] | null {
  if (!availability || profile.route !== 'cascade') return null;
  return availability.protocols.find((p) => p.protocol === profile.protocol)?.cascade.active_exit ?? null;
}

export function cascadeEntryFor(availability: AvailabilityResponse | null, protocol: Protocol): string | null {
  return availability?.protocols.find((p) => p.protocol === protocol)?.cascade.entry_nodes[0]?.display_name ?? null;
}

export function protocolAvailability(availability: AvailabilityResponse | null, protocol: Protocol) {
  return availability?.protocols.find((p) => p.protocol === protocol) ?? null;
}

export interface AvailabilityNodeInfo {
  node_id: string;
  display_name: string;
  country: string;
  health: 'healthy' | 'unhealthy' | 'unknown';
  last_checked: string | null;
  roles: string[];
  protocols: Protocol[];
  egress: 'healthy' | 'unhealthy' | 'unknown' | null;
  checks: string[];
}

/** Сводит узлы из /v1/availability (direct, entry, exit pool) в единый список. */
export function collectAvailabilityNodes(availability: AvailabilityResponse | null): AvailabilityNodeInfo[] {
  if (!availability) return [];
  const map = new Map<string, AvailabilityNodeInfo>();
  const touch = (nodeId: string, displayName: string, country: string, health: 'healthy' | 'unhealthy' | 'unknown', lastChecked?: string | null) => {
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
    } else if (entry.health === 'unknown' && health !== 'unknown') {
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
    for (const n of pa.cascade.entry_nodes ?? []) {
      const entry = touch(n.node_id, n.display_name, n.country, n.health, n.last_checked);
      if (!entry.roles.includes('Entry')) entry.roles.push('Entry');
      if (!entry.protocols.includes(pa.protocol)) entry.protocols.push(pa.protocol);
    }
    for (const ex of pa.cascade.exit_pool?.exits ?? []) {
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
  return route === 'direct' ? pa.direct.nodes : pa.cascade.entry_nodes;
}

export interface PortalController {
  profiles: Profile[];
  availability: AvailabilityResponse | null;
  loading: boolean;
  refreshing: boolean;
  loadError: unknown;
  availabilityError: unknown;
  reload: () => Promise<void>;
  create: (body: CreateProfileRequest) => Promise<CreateProfileResponse>;
  createBusy: boolean;
  createError: unknown;
  resetCreateError: () => void;
  createOp: ReturnType<typeof useOperationPolling>;
  mutate: (type: 'rotate' | 'revoke', profile: Profile, reason?: string) => Promise<void>;
  actionBusy: boolean;
  actionError: unknown;
  actionOp: ReturnType<typeof useOperationPolling>;
}

export function usePortal(api: Api, _user: MeResponse, onRefreshUser?: () => void, enabled = true): PortalController {
  const { runWithStepUp } = useStepUp();
  const [profiles, setProfiles] = useState<Profile[]>([]);
  const [availability, setAvailability] = useState<AvailabilityResponse | null>(null);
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

  const loadAll = useCallback(async () => {
    setRefreshing(true);
    setLoadError(null);
    setAvailabilityError(null);
    const [profilesRes, availabilityRes] = await Promise.allSettled([api.listProfiles(), api.getAvailability()]);
    if (profilesRes.status === 'fulfilled') setProfiles(profilesRes.value.items);
    else setLoadError(profilesRes.reason);
    if (availabilityRes.status === 'fulfilled') setAvailability(availabilityRes.value);
    else setAvailabilityError(availabilityRes.reason);
    setLoading(false);
    setRefreshing(false);
  }, [api]);

  useEffect(() => {
    if (!enabled) {
      setLoading(false);
      return;
    }
    void loadAll();
  }, [enabled, loadAll]);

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
    async (type: 'rotate' | 'revoke', profile: Profile, reason?: string): Promise<void> => {
      setActionError(null);
      actionOp.reset();
      setActionBusy(true);
      try {
        const body = {
          expected_revision: profile.revision,
          ...(type === 'revoke' && reason?.trim() ? { reason: reason.trim() } : {}),
        };
        const keyLabel = profile.label || profile.technical_name || 'Профиль';
        const summary = type === 'rotate'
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
    [actionOp, api, loadAll, refreshAfterOperation, runWithStepUp],
  );

  const resetCreateError = useCallback(() => setCreateError(null), []);

  return useMemo(
    () => ({
      profiles,
      availability,
      loading,
      refreshing,
      loadError,
      availabilityError,
      reload: loadAll,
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
      loading,
      refreshing,
      loadError,
      availabilityError,
      loadAll,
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
  const { runWithStepUp } = useStepUp();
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
        const keyLabel = profile.label || profile.technical_name || 'Профиль';
        const res = await runWithStepUp(
          () => api.getProfileSecret(profile.profile_id),
          `Показать секрет ключа «${keyLabel}» (${profile.node.display_name})`,
        );
        if (options?.show !== false) {
          setSecret(res);
          setSecretProfile(profile);
        }
        return res;
      } catch (err) {
        if (!(isApiError(err) && err.code === 'STEP_UP_REQUIRED')) setError(err);
        const e = err as { code?: string; retryAfter?: number };
        if (e.code === 'RATE_LIMITED' && e.retryAfter) setRetryAfter(e.retryAfter);
        return null;
      } finally {
        setBusy(false);
      }
    },
    [api, retryAfter, runWithStepUp],
  );

  return { secret, secretProfile, busy, error, retryAfter, request, clear };
}
