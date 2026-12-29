import { Dropdown } from '../ds/Dropdown';
import { useCallback, useEffect, useMemo, useState } from 'react';
import type { Api } from '../api/endpoints';
import { isApiError } from '../api/errors';
import {
  PROTOCOLS,
  PROTOCOL_LABELS,
  ROUTE_LABELS,
  type AvailabilityResponse,
  type CascadeMode,
  type MeResponse,
  type Profile,
  type Protocol,
  type Route,
} from '../api/types';
import { useOperationPolling } from '../hooks/useOperation';
import { formatDateTime, quotaLabel, shortId } from '../lib/format';
import { CASCADE_ROUTE, PROTOCOL_ROUTES, ROUTES } from '../generated/protocols';
import { OperationProgress } from './OperationProgress';
import { ProfileDetailPanel } from './ProfileDetailPanel';
import { CascadeModePicker } from './portal/CascadeModePicker';
import {
  canChooseCascadeModeForCreate,
  canChooseCascadeModeForProfile,
  cascadeModeForCreate,
  cascadeModeForRotate,
  currentProfileCascadeMode,
  profileCascadeMode,
  profileCascadeModeLabel,
} from '../lib/cascadeMode';
import {
  Badge,
  Button,
  ConfirmDialog,
  EmptyState,
  ErrorBanner,
  Field,
  Notice,
  Spinner,
  StatusBadge,
} from './ui';

const DEFAULT_ROUTE: Route = ROUTES.find((route) => route !== CASCADE_ROUTE) ?? ROUTES[0] ?? 'direct';

function routesForProtocol(protocol: Protocol): Route[] {
  return PROTOCOL_ROUTES[protocol] ?? [];
}

function cascadeEntryName(availability: AvailabilityResponse, protocol: Protocol): string {
  const pa = availability.protocols.find((p) => p.protocol === protocol);
  return pa?.cascade?.entry_nodes[0]?.display_name ?? 'Entry';
}

export function CascadeStateSummary({ availability }: { availability: AvailabilityResponse }) {
  const data = availability.protocols.flatMap((pa) => {
    if (!pa.cascade || !routesForProtocol(pa.protocol).includes(CASCADE_ROUTE)) return [];
    return [
      {
        protocol: pa.protocol,
        cascade: pa.cascade,
        entryName: pa.cascade.entry_nodes[0]?.display_name ?? 'Entry',
      },
    ];
  });
  if (data.length === 0) return null;
  const allGatewayKnown = data.every((d) => d.cascade.gate_state === 'known');
  const availableOnes = data.filter((d) => d.cascade.available && d.cascade.active_exit);
  const anyDegraded = availableOnes.some((d) => d.cascade.degraded);
  const first = availableOnes[0];
  const sameActive =
    availableOnes.length === data.length &&
    first?.cascade.active_exit &&
    availableOnes.every(
      (d) =>
        d.cascade.active_exit?.node_id === first.cascade.active_exit?.node_id &&
        d.entryName === first.entryName,
    );

  if (!allGatewayKnown) {
    return (
      <section className="card cascade-summary" aria-label="Состояние каскада">
        <h3>Общий каскад</h3>
        <Notice tone="warning" title="Каскад: состояние неизвестно">
          Gate недоступен — активный Exit и здоровье пула неизвестны. Прямые (Direct) профили при этом доступны.
        </Notice>
      </section>
    );
  }

  return (
    <section className="card cascade-summary" aria-label="Состояние каскада">
      <div className="section-head">
        <h3>Общий каскад</h3>
        <Badge tone={anyDegraded ? 'warning' : 'success'}>{anyDegraded ? 'degraded' : 'норма'}</Badge>
      </div>
      {sameActive && first?.cascade.active_exit ? (
        <div className="cascade-common">
          <p>
            Активный маршрут:{' '}
            <strong>
              {first.entryName} → {first.cascade.active_exit.display_name}
            </strong>{' '}
            <span className="muted">
              ({first.cascade.active_exit.country},{' '}
              {first.cascade.active_exit.source === 'manual' ? 'ручной switch' : 'gate failover'}; общий для всех
              протоколов)
            </span>
          </p>
          {anyDegraded && (
            <Notice tone="warning" title="1 Exit — резервный Exit недоступен">
              В пуле один здоровый Exit. Каскад работает в degraded-режиме; при его недоступности иностранный трафик
              будет заблокирован (fail-closed).
            </Notice>
          )}
        </div>
      ) : (
        <ul className="cascade-protocol-list">
          {data.map((d) => (
            <li key={d.protocol}>
              <strong>{PROTOCOL_LABELS[d.protocol]}:</strong>{' '}
              {d.cascade.gate_state === 'unknown' ? (
                <Badge tone="warning">состояние неизвестно</Badge>
              ) : d.cascade.available && d.cascade.active_exit ? (
                <>
                  {d.entryName} → {d.cascade.active_exit.display_name}{' '}
                  {d.cascade.degraded && <Badge tone="warning">1 Exit</Badge>}
                  {d.cascade.reason?.code === 'SINGLE_EXIT_NO_RESERVE' && (
                    <span className="muted"> — резервный Exit недоступен</span>
                  )}
                  {!d.cascade.degraded && <span className="muted"> — резервный Exit есть</span>}
                </>
              ) : (
                <>
                  <Badge tone="danger">недоступен</Badge>{' '}
                  <span className="muted">{d.cascade.reason?.message ?? 'нет здорового Entry/Exit'}</span>
                </>
              )}
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

export function ProfileWorkspace({
  api,
  user,
  mode,
  onOpenProfile,
  onRefreshUser,
}: {
  api: Api;
  user: MeResponse;
  mode: 'web' | 'tma';
  onOpenProfile?: (profileId: string) => void;
  onRefreshUser?: () => void;
}) {
  const [profiles, setProfiles] = useState<Profile[]>([]);
  const [availability, setAvailability] = useState<AvailabilityResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<unknown>(null);
  const [availabilityError, setAvailabilityError] = useState<unknown>(null);

  const [protocol, setProtocol] = useState<Protocol>('awg');
  const [route, setRoute] = useState<Route>(DEFAULT_ROUTE);
  const [nodeId, setNodeId] = useState('');
  const [cascadeMode, setCascadeMode] = useState<CascadeMode>('split');
  const [label, setLabel] = useState('');
  const [createBusy, setCreateBusy] = useState(false);
  const [createError, setCreateError] = useState<unknown>(null);
  const [createdProfile, setCreatedProfile] = useState<Profile | null>(null);

  const [confirmAction, setConfirmAction] = useState<{ type: 'rotate' | 'revoke'; profile: Profile } | null>(null);
  const [actionReason, setActionReason] = useState('');
  const [rotateMode, setRotateMode] = useState<CascadeMode>('split');
  const [actionBusy, setActionBusy] = useState(false);
  const [actionError, setActionError] = useState<unknown>(null);
  const [detailProfileId, setDetailProfileId] = useState<string | null>(null);

  const createOp = useOperationPolling(api);
  const actionOp = useOperationPolling(api);

  const loadAll = useCallback(async () => {
    setLoadError(null);
    setAvailabilityError(null);
    const [profilesRes, availabilityRes] = await Promise.allSettled([
      api.listProfiles(),
      api.getAvailability(),
    ]);
    if (profilesRes.status === 'fulfilled') {
      setProfiles(profilesRes.value.items);
    } else {
      setLoadError(profilesRes.reason);
    }
    if (availabilityRes.status === 'fulfilled') {
      setAvailability(availabilityRes.value);
    } else {
      setAvailabilityError(availabilityRes.reason);
    }
    setLoading(false);
  }, [api]);

  useEffect(() => {
    void loadAll();
  }, [loadAll]);

  useEffect(() => {
    setNodeId('');
    setCascadeMode('split');
  }, [protocol, route]);

  useEffect(() => {
    const routes = routesForProtocol(protocol);
    if (routes.length > 0 && !routes.includes(route)) {
      setRoute(routes[0]!);
    }
  }, [protocol, route]);

  const selectedProtocolAvailability = availability?.protocols.find((p) => p.protocol === protocol) ?? null;
  const routeOptions = routesForProtocol(protocol);
  const supportsCascade = routeOptions.includes(CASCADE_ROUTE);
  const directInfo = selectedProtocolAvailability?.direct ?? null;
  const cascadeInfo = supportsCascade ? (selectedProtocolAvailability?.cascade ?? null) : null;
  const canChooseCreateMode =
    supportsCascade && canChooseCascadeModeForCreate(availability, protocol, route);
  const nodeChoices = useMemo(() => {
    if (!selectedProtocolAvailability) return [];
    return route === 'direct'
      ? selectedProtocolAvailability.direct.nodes
      : (selectedProtocolAvailability.cascade?.entry_nodes ?? []);
  }, [route, selectedProtocolAvailability]);

  const directLabel = directInfo?.available
    ? `доступно узлов: ${directInfo.nodes.length}`
    : 'недоступно';
  const cascadeLabel = !cascadeInfo
    ? ''
    : cascadeInfo.gate_state === 'unknown'
      ? 'состояние неизвестно'
      : cascadeInfo.available
        ? cascadeInfo.degraded
          ? 'доступно, 1 Exit (degraded)'
          : 'доступно'
        : 'недоступно';

  const handleCreate = async () => {
    setCreateError(null);
    setCreatedProfile(null);
    createOp.reset();
    setCreateBusy(true);
    try {
      const mode = cascadeModeForCreate(availability, protocol, route, cascadeMode);
      const payload = {
        protocol,
        route,
        ...(label.trim() ? { label: label.trim() } : {}),
        ...(nodeId ? { node_id: nodeId } : {}),
        ...(mode ? { cascade_mode: mode } : {}),
      };
      const result = await api.createProfile(payload);
      setCreatedProfile(result.profile);
      setLabel('');
      createOp.track(result.operation_id, (op) => {
        void loadAll();
        if (op.status === 'applied') onRefreshUser?.();
      });
      void loadAll();
    } catch (err) {
      setCreateError(err);
    } finally {
      setCreateBusy(false);
    }
  };

  const openProfile = (profile: Profile) => {
    if (mode === 'web' && onOpenProfile) onOpenProfile(profile.profile_id);
    else setDetailProfileId(profile.profile_id);
  };

  const runAction = async (type: 'rotate' | 'revoke', profile: Profile, reason = '', mode?: CascadeMode) => {
    setActionError(null);
    setActionReason('');
    setActionBusy(true);
    actionOp.reset();
    try {
      const rotateModeValue = type === 'rotate' ? cascadeModeForRotate(availability, profile, mode) : undefined;
      const body = {
        expected_revision: profile.revision,
        ...(type === 'revoke' && reason.trim() ? { reason: reason.trim() } : {}),
        ...(rotateModeValue ? { cascade_mode: rotateModeValue } : {}),
      };
      const result =
        type === 'rotate'
          ? await api.rotateProfile(profile.profile_id, body)
          : await api.revokeProfile(profile.profile_id, body);
      actionOp.track(result.operation_id, (op) => {
        void loadAll();
        if (op.status === 'applied') onRefreshUser?.();
      });
      void loadAll();
    } catch (err) {
      setActionError(err);
    } finally {
      setActionBusy(false);
    }
  };

  const handleConfirmAction = async () => {
    if (!confirmAction) return;
    const { type, profile } = confirmAction;
    const reason = actionReason;
    const mode = type === 'rotate' ? rotateMode : undefined;
    setConfirmAction(null);
    await runAction(type, profile, reason, mode);
  };

  if (detailProfileId) {
    return (
      <div className="workspace">
        <ProfileDetailPanel api={api} profileId={detailProfileId} onBack={() => setDetailProfileId(null)} />
      </div>
    );
  }

  const canCreate =
    !!availability &&
    (route === 'direct' ? !!directInfo?.available : !!cascadeInfo?.available) &&
    !createBusy;

  const activeExitFor = (profile: Profile) => {
    if (!availability || profile.route !== CASCADE_ROUTE) return null;
    const pa = availability.protocols.find((p) => p.protocol === profile.protocol);
    return pa?.cascade?.active_exit ?? null;
  };

  return (
    <div className="workspace">
      {loading && !availability && profiles.length === 0 ? (
        <div className="panel">
          <Spinner label="Загружаем профили и доступность…" />
        </div>
      ) : (
        <>
          <div className="workspace-top">
            <div>
              <h2>Мои профили</h2>
              <p className="muted small">
                Квота: {quotaLabel(user.quotas ?? { active_profiles: 0, max_active_profiles: 99, max_per_protocol: 99 })} · роль: {user.role === 'admin' ? 'администратор' : 'пользователь'}
              </p>
            </div>
            <Button
              variant="secondary"
              size="sm"
              onClick={() => void loadAll()}
              busy={loading}
              aria-label="Обновить профили"
            >
              Обновить
            </Button>
          </div>

          {availability && <CascadeStateSummary availability={availability} />}
          {availabilityError !== null && (
            <ErrorBanner error={availabilityError} title="Не удалось загрузить доступность:" />
          )}

          <section className="card create-card" aria-label="Создание профиля">
            <div className="section-head">
              <h3>Создать профиль</h3>
              {availability && (
                <span className="muted small">
                  Снимок доступности: {formatDateTime(availability.generated_at)}
                </span>
              )}
            </div>

            <fieldset className="segmented-fieldset">
              <legend>Протокол</legend>
              <div className="segmented-row">
                {PROTOCOLS.map((p) => {
                  const pa = availability?.protocols.find((x) => x.protocol === p);
                  const pDirect = pa?.direct.available ? 'direct ✓' : 'direct —';
                  const pSupportsCascade = routesForProtocol(p).includes(CASCADE_ROUTE);
                  const pCascade =
                    !pa || !pSupportsCascade || !pa.cascade
                      ? ''
                      : pa.cascade.gate_state === 'unknown'
                        ? 'cascade ?'
                        : pa.cascade.available
                          ? `cascade ✓${pa.cascade.degraded ? ' (1 Exit)' : ''}`
                          : 'cascade —';
                  return (
                    <label key={p} className={`segmented-option ${protocol === p ? 'selected' : ''}`}>
                      <input
                        type="radio"
                        name="protocol"
                        value={p}
                        checked={protocol === p}
                        onChange={() => setProtocol(p)}
                      />
                      <span className="segmented-title">{PROTOCOL_LABELS[p]}</span>
                      <span className="segmented-sub">
                        {pDirect}
                        {pCascade ? ` · ${pCascade}` : ''}
                      </span>
                    </label>
                  );
                })}
              </div>
            </fieldset>

            <fieldset className="segmented-fieldset">
              <legend>Маршрут</legend>
              <div className="segmented-row">
                {routeOptions.map((option) => (
                  <label
                    key={option}
                    className={`segmented-option ${route === option ? 'selected' : ''}`}
                  >
                    <input
                      type="radio"
                      name="route"
                      value={option}
                      checked={route === option}
                      onChange={() => setRoute(option)}
                    />
                    <span className="segmented-title">{ROUTE_LABELS[option]}</span>
                    <span className="segmented-sub">
                      {option === CASCADE_ROUTE
                        ? cascadeInfo
                          ? cascadeLabel
                          : '—'
                        : directInfo
                          ? directLabel
                          : '—'}
                    </span>
                  </label>
                ))}
              </div>
            </fieldset>

            {canChooseCreateMode && (
              <CascadeModePicker id="profile-create-cascade-mode" value={cascadeMode} onChange={setCascadeMode} />
            )}

            {directInfo?.available === false && (
              <Notice tone="warning" title="Direct недоступен">
                {directInfo.reason?.message ?? 'Нет доступных узлов для выбранного протокола.'}
                {directInfo.reason?.code ? <span className="muted"> Код: {directInfo.reason.code}</span> : null}
              </Notice>
            )}

            {cascadeInfo && cascadeInfo.gate_state === 'unknown' && (
              <Notice tone="warning" title="Каскад: состояние неизвестно">
                Gate недоступен — каскадный профиль сейчас создать нельзя. Прямой (Direct) профиль доступен.
              </Notice>
            )}

            {cascadeInfo &&
              !cascadeInfo.available &&
              cascadeInfo.gate_state === 'known' &&
              route === CASCADE_ROUTE && (
                <Notice tone="warning" title="Каскад недоступен">
                  {cascadeInfo.reason?.message ?? 'Нет здорового Entry или Exit.'}{' '}
                  <span className="muted">Код: {cascadeInfo.reason?.code ?? 'CASCADE_UNAVAILABLE'}.</span> Можно создать
                  прямой (Direct) профиль.
                  <div className="notice-actions">
                    <Button variant="secondary" size="sm" onClick={() => setRoute(DEFAULT_ROUTE)}>
                      Создать Direct
                    </Button>
                  </div>
                </Notice>
              )}

            {route === CASCADE_ROUTE && cascadeInfo?.available && (
              <Notice tone={cascadeInfo.degraded ? 'warning' : 'info'} title="Общий каскад">
                {cascadeInfo.degraded ? '1 Exit — резервный Exit недоступен. ' : ''}
                Entry:{' '}
                {cascadeInfo.entry_nodes.map((n) => `${n.display_name} (${n.country})`).join(', ') || '—'}
                {cascadeInfo.active_exit
                  ? ` → активный Exit: ${cascadeInfo.active_exit.display_name} (${cascadeInfo.active_exit.country})`
                  : ''}
                {cascadeInfo.split_enabled ? ' · split-routing включён' : ''}
              </Notice>
            )}

            <div className="form-grid">
              <Field label="Узел" htmlFor="create-node" hint="Mithlond доступен только администраторам и не показывается обычным пользователям.">
                <Dropdown
                  id="create-node"
                  value={nodeId}
                  onValueChange={setNodeId}
                  disabled={nodeChoices.length === 0}
                >
                  <option value="">Автоматически (по политике CP)</option>
                  {nodeChoices.map((n) => (
                    <option key={n.node_id} value={n.node_id}>
                      {n.display_name} ({n.country})
                    </option>
                  ))}
                </Dropdown>
              </Field>
              <Field label="Название профиля" htmlFor="create-label">
                <input
                  id="create-label"
                  type="text"
                  maxLength={64}
                  placeholder="Например, Ноутбук"
                  value={label}
                  onChange={(e) => setLabel(e.target.value)}
                />
              </Field>
            </div>

            <div className="form-actions">
              <Button onClick={() => void handleCreate()} busy={createBusy} disabled={!canCreate}>
                Создать профиль
              </Button>
              {nodeChoices.length > 0 && route === 'direct' && (
                <span className="muted small">
                  Узлы Direct: {nodeChoices.map((n) => `${n.display_name} (${n.country})`).join(', ')}
                </span>
              )}
            </div>

            {createError !== null && (
              <div className="inline-error">
                <ErrorBanner error={createError} title="Профиль не создан:" />
                {isApiError(createError) && (createError.code === 'CASCADE_UNAVAILABLE' || createError.code === 'NO_ELIGIBLE_NODE') && (
                  <Button variant="secondary" size="sm" onClick={() => setRoute(DEFAULT_ROUTE)}>
                    Создать Direct
                  </Button>
                )}
              </div>
            )}

            {createdProfile && (
              <div className="created-box">
                <Notice tone="info">
                  Профиль «{createdProfile.label || 'Профиль'}» создаётся на узле{' '}
                  {createdProfile.node.display_name}: статус <StatusBadge status={createdProfile.status} />.
                </Notice>
              </div>
            )}
            <OperationProgress
              operation={createOp.operation}
              error={createOp.error}
              pending={createOp.pending}
              onStop={createOp.stop}
            />
          </section>

          {actionError !== null && (
            <div className="inline-error">
              <ErrorBanner error={actionError} title="Операция не выполнена:" />
            </div>
          )}
          <OperationProgress
            operation={actionOp.operation}
            error={actionOp.error}
            pending={actionOp.pending}
            onStop={actionOp.stop}
          />

          <section className="profiles-section" aria-label="Список профилей">
            <div className="section-head">
              <h3>Профили ({profiles.length})</h3>
            </div>
            {loadError !== null && <ErrorBanner error={loadError} title="Не удалось загрузить профили:" />}
            {!loading && profiles.length === 0 && !loadError && (
              <EmptyState>Профилей пока нет. Создайте первый профиль из формы выше.</EmptyState>
            )}
            <div className="profile-list">
              {profiles.map((p) => {
                const activeExit = activeExitFor(p);
                const listMode = profileCascadeMode(p);
                const listModeLabel = profileCascadeModeLabel(p);
                const busyStatus =
                  p.status === 'provisioning' || p.status === 'rotation_pending' || p.status === 'revocation_pending';
                return (
                  <article
                    key={p.profile_id}
                    className={`card profile-card status-${p.status}`}
                    data-testid={`profile-${p.profile_id}`}
                    data-cascade-mode={listMode ?? undefined}
                  >
                    <div className="profile-card-head">
                      <div>
                        <h4>{p.label || 'Профиль'}</h4>
                        <p className="muted small">
                          {p.node.display_name} · {p.country} · {PROTOCOL_LABELS[p.protocol]} · {ROUTE_LABELS[p.route]}
                        </p>
                      </div>
                      <StatusBadge status={p.status} />
                    </div>
                    <dl className="profile-meta">
                      <div>
                        <dt>Узел</dt>
                        <dd>{p.node.display_name}</dd>
                      </div>
                      <div>
                        <dt>Страна</dt>
                        <dd>{p.country}</dd>
                      </div>
                      <div>
                        <dt>Протокол</dt>
                        <dd>{PROTOCOL_LABELS[p.protocol]}</dd>
                      </div>
                      <div>
                        <dt>Маршрут</dt>
                        <dd>{ROUTE_LABELS[p.route]}</dd>
                      </div>
                      {listModeLabel && (
                        <div>
                          <dt>Режим каскада</dt>
                          <dd>{listModeLabel}</dd>
                        </div>
                      )}
                      <div>
                        <dt>credential</dt>
                        <dd title={p.credential_id}>
                          <code>{shortId(p.credential_id, 10)}</code>
                        </dd>
                      </div>
                      <div>
                        <dt>Обновлён</dt>
                        <dd>{formatDateTime(p.updated_at)}</dd>
                      </div>
                    </dl>
                    {p.route === CASCADE_ROUTE && (
                      <p className="cascade-route small">
                        Маршрут каскада:{' '}
                        {activeExit ? (
                          <>
                            <strong>
                              {cascadeEntryName(availability!, p.protocol)} → {activeExit.display_name}
                            </strong>{' '}
                            <span className="muted">
                              ({activeExit.source === 'manual' ? 'ручной switch' : 'gate failover'})
                            </span>
                          </>
                        ) : (
                          <span className="muted">состояние Exit неизвестно</span>
                        )}
                      </p>
                    )}
                    {p.status === 'unavailable' && (
                      <Notice tone="warning">
                        Не работает / сервер недоступен. Профиль сохранён в списке; ключ не отзывается автоматически.
                      </Notice>
                    )}
                    {p.status === 'revocation_pending' && (
                      <Notice tone="warning">
                        Отзыв выполняется: секрет больше не выдаётся, профиль останется в списке до подтверждения Gate.
                      </Notice>
                    )}
                    {p.status === 'rotation_pending' && (
                      <Notice tone="info">Ротация ключа выполняется — дождитесь подтверждения Gate.</Notice>
                    )}
                    {p.status === 'provisioning' && (
                      <Notice tone="info">Профиль создаётся на узле — секрет появится после статуса «активен».</Notice>
                    )}
                    {p.status === 'revoked' && <Notice tone="info">Профиль отозван; credential удалён на узле.</Notice>}
                    <div className="profile-actions">
                      <Button variant="secondary" size="sm" onClick={() => openProfile(p)}>
                        {p.status === 'active' ? 'QR и скачать' : 'Открыть профиль'}
                      </Button>
                      {p.status !== 'revoked' && (
                        <>
                          <Button
                            variant="ghost"
                            size="sm"
                            disabled={busyStatus || actionBusy}
                            onClick={() => {
                              setActionReason('');
                              setRotateMode(currentProfileCascadeMode(p));
                              setConfirmAction({ type: 'rotate', profile: p });
                            }}
                          >
                            Ротация
                          </Button>
                          <Button
                            variant="ghost"
                            size="sm"
                            disabled={busyStatus || actionBusy}
                            onClick={() => {
                              setActionReason('');
                              setConfirmAction({ type: 'revoke', profile: p });
                            }}
                          >
                            Отозвать
                          </Button>
                        </>
                      )}
                    </div>
                  </article>
                );
              })}
            </div>
          </section>
        </>
      )}

      {confirmAction && (
        <ConfirmDialog
          title={confirmAction.type === 'rotate' ? 'Ротировать ключ?' : 'Отозвать профиль?'}
          danger={confirmAction.type === 'revoke'}
          confirmLabel={confirmAction.type === 'rotate' ? 'Ротировать' : 'Отозвать'}
          busy={actionBusy}
          onClose={() => {
            setConfirmAction(null);
            setActionReason('');
          }}
          onConfirm={() => void handleConfirmAction()}
        >
          <p>
            Профиль «{confirmAction.profile.label || 'Профиль'}» на узле {confirmAction.profile.node.display_name} (
            {confirmAction.profile.protocol.toUpperCase()}).{' '}
            {confirmAction.type === 'rotate'
              ? 'Gate выпустит новую версию секрета, старый ключ будет инвалидирован. Потребуется заново скачать профиль.'
              : 'Доступ по ключу будет прекращён. При недоступном узле отзыв встанет в очередь (revocation_pending).'}
          </p>
          {confirmAction.type === 'rotate' && canChooseCascadeModeForProfile(availability, confirmAction.profile) && (
            <CascadeModePicker id="profile-rotate-cascade-mode" value={rotateMode} onChange={setRotateMode} />
          )}
          {confirmAction.type === 'revoke' && (
            <Field label="Причина отзыва (необязательно)" htmlFor="revoke-reason">
              <input
                id="revoke-reason"
                type="text"
                maxLength={500}
                value={actionReason}
                onChange={(e) => setActionReason(e.target.value)}
              />
            </Field>
          )}
          <p className="muted small">Операция вернёт 202 Accepted и будет отслеживаться через GET /v1/operations/{'{id}'}.</p>
        </ConfirmDialog>
      )}
    </div>
  );
}
