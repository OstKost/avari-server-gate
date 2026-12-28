import { useCallback, useEffect, useState, type ReactNode } from 'react';
import type { AvailabilityResponse, CascadeMode, CreateProfileRequest, Profile } from '../api/types';
import { useAuth } from '../auth/AuthContext';
import { ConfirmDialog, Spinner } from '../components/ui';
import { OperationProgress } from '../components/OperationProgress';
import { ArchitectureView } from '../components/lk/ArchitectureView';
import { BillingView } from '../components/lk/BillingView';
import { KeysView } from '../components/lk/KeysView';
import { LkShell, type LkView } from '../components/lk/LkShell';
import { DetailsSheet, ProfileSheet } from '../components/lk/LkSheets';
import { CreateKeySheet } from '../components/portal/CreateKeySheet';
import { CascadeModePicker } from '../components/portal/CascadeModePicker';
import { SecretSheet } from '../components/portal/SecretSheet';
import { usePortal, useProfileSecret } from '../components/portal/usePortal';
import { canChooseCascadeModeForProfile, currentProfileCascadeMode } from '../lib/cascadeMode';
import { ErrorBanner } from '../ds/ui';
import { showToast } from '../ds/ui';
import { useBodyClass } from '../hooks/useBodyClass';
import { useFirstVisit } from '../hooks/useFirstVisit';
import { Navigate, useRouter } from '../lib/router';

function initialViewFromHash(): LkView {
  const h = window.location.hash.replace('#', '');
  if (h === 'architecture' || h === 'billing' || h === 'keys') return h;
  return 'keys';
}

export function CabinetPage({ initialDetailProfileId }: { initialDetailProfileId?: string } = {}) {
  useBodyClass('lk-body');
  useFirstVisit('cabinet');
  const { api, status, user, refreshMe, logout } = useAuth();
  const { navigate } = useRouter();
  const [view, setViewState] = useState<LkView>(() => initialViewFromHash());
  const [createOpen, setCreateOpen] = useState(false);
  const [createTitle, setCreateTitle] = useState('');
  const [profileOpen, setProfileOpen] = useState(false);
  const [detailsId, setDetailsId] = useState<string | null>(initialDetailProfileId ?? null);
  const [externalProfile, setExternalProfile] = useState<Profile | null>(null);
  const [externalError, setExternalError] = useState<unknown>(null);
  const [confirmAction, setConfirmAction] = useState<{ type: 'rotate' | 'revoke'; profile: Profile } | null>(null);
  const [actionReason, setActionReason] = useState('');
  const [rotateMode, setRotateMode] = useState<CascadeMode>('split');

  const portal = usePortal(
    api,
    user ?? ({ login: '', role: 'user', status: 'active' } as never),
    () => void refreshMe(),
    status === 'authenticated' && !!user && user.status === 'active',
  );
  const secret = useProfileSecret(api);

  const setView = useCallback(
    (next: LkView) => {
      // AI-агенты — отдельная страница со своим маршрутом и меню.
      if (next === 'agents') {
        navigate('/app/agents');
        return;
      }
      setViewState(next);
      try {
        window.scrollTo(0, 0);
      } catch {
        // ignore
      }
      try {
        window.history.replaceState({}, '', `${window.location.pathname}#${next}`);
      } catch {
        // ignore
      }
    },
    [navigate],
  );

  useEffect(() => {
    if (!initialDetailProfileId || portal.loading) return;
    if (portal.profiles.some((p) => p.profile_id === initialDetailProfileId)) {
      setExternalProfile(null);
      return;
    }
    let cancelled = false;
    void api
      .getProfile(initialDetailProfileId)
      .then((p) => {
        if (!cancelled) setExternalProfile(p);
      })
      .catch((err: unknown) => {
        if (!cancelled) setExternalError(err);
      });
    return () => {
      cancelled = true;
    };
  }, [api, initialDetailProfileId, portal.loading, portal.profiles]);

  useEffect(() => {
    const op = portal.createOp.operation;
    if (op?.status === 'applied') showToast('Операция создания ключа применена', 'check');
    if (op?.status === 'failed') showToast('Операция создания ключа завершилась ошибкой', 'alert');
  }, [portal.createOp.operation]);

  useEffect(() => {
    const op = portal.actionOp.operation;
    if (op?.status === 'applied') showToast('Операция применена', 'check');
    if (op?.status === 'failed') showToast('Операция завершилась ошибкой', 'alert');
  }, [portal.actionOp.operation]);

  if (status === 'loading') {
    return (
      <div className="lk-body" style={{ minHeight: '100vh', display: 'grid', placeItems: 'center' }}>
        <Spinner label="Загружаем кабинет…" />
      </div>
    );
  }
  if (status !== 'authenticated' || !user) return <Navigate to="/login" />;
  if (user.status !== 'active') return <Navigate to="/start" />;

  const detailsProfile =
    (detailsId ? portal.profiles.find((p) => p.profile_id === detailsId) : null) ??
    (detailsId && externalProfile?.profile_id === detailsId ? externalProfile : null);

  const closeDetails = () => {
    setDetailsId(null);
    setExternalProfile(null);
    secret.clear();
    if (initialDetailProfileId) navigate('/app', { replace: true });
  };

  const handleCreate = async (body: CreateProfileRequest) => {
    const res = await portal.create(body);
    setView('keys');
    showToast(`Ключ «${res.profile.label || 'Профиль'}» создаётся на узле ${res.profile.node.display_name}`, 'key');
    return res;
  };

  const handleConnect = (profile: Profile) => {
    void secret.request(profile);
  };

  const handleLogout = () => {
    void logout().then(() => navigate('/login', { replace: true }));
  };

  const feed: ReactNode[] = [];
  if (view === 'keys') {
    feed.push(
      <KeysView
        key="keys"
        user={user}
        profiles={portal.profiles}
        availability={portal.availability}
        usage={portal.usage}
        billing={portal.billing}
        onConnect={handleConnect}
        onDetails={(p) => setDetailsId(p.profile_id)}
        onAskAction={(type, profile) => {
          setActionReason('');
          setRotateMode(currentProfileCascadeMode(profile));
          setConfirmAction({ type, profile });
        }}
        onOpenCreate={(title) => {
          setCreateTitle(title ?? '');
          setCreateOpen(true);
        }}
        onOpenProfile={() => setProfileOpen(true)}
        onGoArchitecture={() => setView('architecture')}
        secretError={secret.error}
        availabilityError={portal.availabilityError}
        trafficError={portal.usageError}
        onRetryTraffic={() => void portal.refreshUsage()}
        progress={
          <div className="stack stack--sm">
            <OperationProgress
              operation={portal.createOp.operation}
              error={portal.createOp.error}
              pending={portal.createOp.pending}
              onStop={portal.createOp.stop}
            />
            <OperationProgress
              operation={portal.actionOp.operation}
              error={portal.actionOp.error}
              pending={portal.actionOp.pending}
              onStop={portal.actionOp.stop}
            />
          </div>
        }
      />,
    );
  } else if (view === 'architecture') {
    feed.push(
      <ArchitectureView
        key="architecture"
        availability={portal.availability}
        error={portal.availabilityError}
        onRefresh={() => void portal.reload()}
        refreshing={portal.refreshing}
        onOpenCreate={(title) => {
          setCreateTitle(title ?? '');
          setCreateOpen(true);
        }}
      />,
    );
  } else if (view === 'billing') {
    feed.push(
      <BillingView
        key="billing"
        user={user}
        billing={portal.billing}
        billingError={portal.billingError}
        onReloadBilling={portal.reloadBilling}
      />,
    );
  }

  return (
    <>
      <LkShell
        view={view}
        onView={setView}
        user={user}
        keysCount={portal.profiles.length}
        onOpenProfile={() => setProfileOpen(true)}
        onLogout={handleLogout}
        refreshing={portal.refreshing}
        onRefresh={() => void portal.reload()}
        apiError={portal.loadError ?? portal.availabilityError}
        billing={portal.billing}
      >
        {portal.loadError !== null && (
          <div style={{ maxWidth: 1060, margin: '0 auto 14px' }}>
            <ErrorBanner error={portal.loadError} title="Не удалось загрузить ключи:" />
          </div>
        )}
        {externalError !== null && (
          <div style={{ maxWidth: 1060, margin: '0 auto 14px' }}>
            <ErrorBanner error={externalError} title="Не удалось открыть профиль:" />
          </div>
        )}
        {portal.loading && !portal.availability && portal.profiles.length === 0 ? (
          <div style={{ display: 'grid', placeItems: 'center', minHeight: 320 }}>
            <Spinner label="Загружаем ключи и доступность…" />
          </div>
        ) : (
          feed
        )}
      </LkShell>

      <CreateKeySheet
        open={createOpen}
        onClose={() => {
          setCreateOpen(false);
          portal.resetCreateError();
        }}
        availability={portal.availability}
        profiles={portal.profiles}
        quota={user.quotas}
        onCreate={handleCreate}
        busy={portal.createBusy}
        error={portal.createError}
        initialTitle={createTitle}
      />

      <DetailsSheet
        profile={detailsProfile}
        availability={portal.availability}
        usage={portal.usage}
        onClose={closeDetails}
        onRequestSecret={(p) => void secret.request(p)}
        onRotate={(p, mode) => portal.mutate('rotate', p, undefined, mode)}
        onRevoke={(p, reason) => portal.mutate('revoke', p, reason)}
        actionBusy={portal.actionBusy}
        actionError={portal.actionError}
        secretBusy={secret.busy}
        secretError={secret.error}
        retryAfter={secret.retryAfter}
      />

      {secret.secret && secret.secretProfile && (
        <SecretSheet
          profile={secret.secretProfile}
          secret={secret.secret.data}
          cacheControl={secret.secret.cacheControl}
          availability={portal.availability}
          onClose={secret.clear}
        />
      )}

      <ProfileSheet open={profileOpen} onClose={() => setProfileOpen(false)} user={user} onLogout={handleLogout} />

      {confirmAction && (
        <ConfirmDialog
          title={confirmAction.type === 'rotate' ? 'Ротировать ключ?' : 'Отозвать профиль?'}
          danger={confirmAction.type === 'revoke'}
          confirmLabel={confirmAction.type === 'rotate' ? 'Ротировать' : 'Отозвать'}
          busy={portal.actionBusy}
          onClose={() => {
            setConfirmAction(null);
            setActionReason('');
          }}
          onConfirm={() => {
            const target = confirmAction;
            setConfirmAction(null);
            const reason = actionReason;
            const mode = target.type === 'rotate' ? rotateMode : undefined;
            setActionReason('');
            void portal.mutate(target.type, target.profile, reason, mode);
          }}
        >
          <p>
            Профиль «{confirmAction.profile.label || 'Профиль'}» на узле {confirmAction.profile.node.display_name} (
            {confirmAction.profile.protocol.toUpperCase()}).{' '}
            {confirmAction.type === 'rotate'
              ? 'Gate выпустит новую версию секрета, старый ключ будет инвалидирован. Потребуется заново скачать профиль.'
              : 'Доступ по ключу будет прекращён. При недоступном узле отзыв встанет в очередь (revocation_pending).'}
          </p>
          {confirmAction.type === 'rotate' && canChooseCascadeModeForProfile(portal.availability, confirmAction.profile) && (
            <CascadeModePicker id="rotate-cascade-mode" value={rotateMode} onChange={setRotateMode} />
          )}
          {confirmAction.type === 'revoke' && (
            <div className="field">
              <label className="field__label" htmlFor="revoke-reason">
                Причина отзыва (необязательно)
              </label>
              <input
                className="input"
                id="revoke-reason"
                type="text"
                maxLength={500}
                value={actionReason}
                onChange={(e) => setActionReason(e.target.value)}
              />
            </div>
          )}
          <p className="muted small">Операция вернёт 202 Accepted и будет отслеживаться через GET /v1/operations/{'{id}'}.</p>
        </ConfirmDialog>
      )}
    </>
  );
}

export type { AvailabilityResponse };
