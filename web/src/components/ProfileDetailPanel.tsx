import { useCallback, useEffect, useRef, useState } from 'react';
import type { Api } from '../api/endpoints';
import { isApiError } from '../api/errors';
import { PROTOCOL_LABELS, ROUTE_LABELS, type AvailabilityResponse, type Profile, type SecretResponse } from '../api/types';
import { formatDateTime, shortId } from '../lib/format';
import { SecretModal } from './SecretModal';
import { keyServerIssue, keyServerIssueNote } from './portal/usePortal';
import { profileCascadeMode, profileCascadeModeLabel } from '../lib/cascadeMode';
import { Badge, Button, ErrorBanner, Notice, Spinner, StatusBadge } from './ui';

export function ProfileDetailPanel({
  api,
  profileId,
  onBack,
}: {
  api: Api;
  profileId: string;
  onBack?: () => void;
}) {
  const [profile, setProfile] = useState<Profile | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<unknown>(null);
  const [availability, setAvailability] = useState<AvailabilityResponse | null>(null);
  const [secret, setSecret] = useState<SecretResponse | null>(null);
  const [cacheControl, setCacheControl] = useState<string | null>(null);
  const [secretError, setSecretError] = useState<unknown>(null);
  const [secretBusy, setSecretBusy] = useState(false);
  const [retryLeft, setRetryLeft] = useState(0);
  const mountedRef = useRef(true);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  useEffect(() => {
    if (retryLeft <= 0) return;
    const timer = window.setTimeout(() => setRetryLeft((v) => Math.max(0, v - 1)), 1000);
    return () => window.clearTimeout(timer);
  }, [retryLeft]);

  const loadProfile = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const data = await api.getProfile(profileId);
      if (mountedRef.current) setProfile(data);
    } catch (err) {
      if (mountedRef.current) setError(err);
    } finally {
      if (mountedRef.current) setLoading(false);
    }
    try {
      const avail = await api.getAvailability();
      if (mountedRef.current) setAvailability(avail);
    } catch {
      // Для карточки профиля доступность каскада — дополнительная информация.
    }
  }, [api, profileId]);

  useEffect(() => {
    void loadProfile();
    return () => {
      // При уходе со страницы секрет очищается из памяти.
      setSecret(null);
      setCacheControl(null);
    };
  }, [loadProfile]);

  const clearSecret = useCallback(() => {
    setSecret(null);
    setCacheControl(null);
    setSecretError(null);
  }, []);

  const requestSecret = useCallback(async () => {
    if (retryLeft > 0) return;
    setSecretError(null);
    setSecretBusy(true);
    try {
      // Только POST /v1/profiles/{id}/secret — без query-параметров и тела.
      const response = await api.getProfileSecret(profileId);
      if (!mountedRef.current) return;
      setSecret(response.data);
      setCacheControl(response.cacheControl);
    } catch (err) {
      if (!mountedRef.current) return;
      if (isApiError(err) && err.code === 'RATE_LIMITED' && err.retryAfter) {
        setRetryLeft(err.retryAfter);
      }
      setSecretError(err);
    } finally {
      if (mountedRef.current) setSecretBusy(false);
    }
  }, [api, profileId, retryLeft]);

  if (loading && !profile) {
    return (
      <div className="panel">
        <Spinner label="Загружаем профиль…" />
      </div>
    );
  }

  if (error && !profile) {
    return (
      <div className="panel">
        {onBack && (
          <Button variant="ghost" size="sm" onClick={onBack}>
            ← Назад
          </Button>
        )}
        <ErrorBanner error={error} title="Не удалось открыть профиль:" />
      </div>
    );
  }

  if (!profile) return null;

  const cascadeAvailability =
    availability?.protocols.find((p) => p.protocol === profile.protocol)?.cascade ?? null;
  const mode = profileCascadeMode(profile);
  const modeLabel = profileCascadeModeLabel(profile);
  const serverIssue = profile.status === 'active' ? keyServerIssue(profile, availability) : null;
  const displayStatus = serverIssue ? 'unavailable' : profile.status;
  const canRequestSecret = displayStatus === 'active';
  const statusNotice = serverIssue
    ? (keyServerIssueNote(profile, availability) ?? `Ключ сейчас не работает: ${serverIssue.message}`)
    : profile.status === 'unavailable'
      ? 'Профиль не работает / сервер недоступен. Ключ не отозван автоматически; секрет временно не выдаётся.'
      : profile.status === 'revoked'
        ? 'Профиль отозван — секрет больше не выдаётся.'
        : profile.status === 'provisioning'
          ? 'Профиль создаётся — секрет станет доступен после подтверждения операции.'
          : profile.status === 'rotation_pending'
            ? 'Ротация выполняется — секрет станет доступен после подтверждения операции.'
            : profile.status === 'revocation_pending'
              ? 'Отзыв выполняется — секрет больше не выдаётся до подтверждения Gate.'
              : profile.status === 'failed'
                ? 'Создание/изменение профиля завершилось ошибкой.'
                : null;

  return (
    <div className="panel profile-detail" data-cascade-mode={mode ?? undefined}>
      {onBack && (
        <Button variant="ghost" size="sm" onClick={onBack}>
          ← Назад к профилям
        </Button>
      )}
      <div className="profile-detail-head">
        <div>
          <h2>{profile.label || 'Профиль'}</h2>
          <p className="muted">
            {profile.node.display_name} · {profile.country} · {PROTOCOL_LABELS[profile.protocol]} ·{' '}
            {ROUTE_LABELS[profile.route]}
            {modeLabel ? ` · режим ${modeLabel.toLowerCase()}` : ''}
          </p>
        </div>
        <StatusBadge status={displayStatus} />
      </div>

      <dl className="meta-grid">
        <div>
          <dt>Узел</dt>
          <dd>
            {profile.node.display_name}{' '}
            {profile.node.slug && <span className="muted">({profile.node.slug})</span>}
          </dd>
        </div>
        <div>
          <dt>Страна</dt>
          <dd>{profile.country}</dd>
        </div>
        <div>
          <dt>Протокол</dt>
          <dd>{PROTOCOL_LABELS[profile.protocol]}</dd>
        </div>
        <div>
          <dt>Маршрут</dt>
          <dd>{ROUTE_LABELS[profile.route]}</dd>
        </div>
        {modeLabel && (
          <div>
            <dt>Режим каскада</dt>
            <dd>{modeLabel}</dd>
          </div>
        )}
        <div>
          <dt>credential_id</dt>
          <dd title={profile.credential_id}>
            <code>{shortId(profile.credential_id, 12)}</code>
          </dd>
        </div>
        <div>
          <dt>Обновлён</dt>
          <dd>{formatDateTime(profile.updated_at)}</dd>
        </div>
        <div>
          <dt>Последнее наблюдение</dt>
          <dd>{formatDateTime(profile.last_observed_at)}</dd>
        </div>
        <div>
          <dt>admin_only</dt>
          <dd>{profile.admin_only ? 'да (только администраторы)' : 'нет'}</dd>
        </div>
      </dl>

      {profile.route === 'cascade' && cascadeAvailability && (
        <div className="cascade-inline">
          {cascadeAvailability.active_exit ? (
            <p>
              Активный Exit:{' '}
              <strong>
                {cascadeAvailability.entry_nodes[0]?.display_name ?? 'Entry'} → {cascadeAvailability.active_exit.display_name}
              </strong>{' '}
              <span className="muted">
                ({cascadeAvailability.active_exit.country},{' '}
                {cascadeAvailability.active_exit.source === 'manual' ? 'ручной switch' : 'gate failover'})
              </span>
            </p>
          ) : (
            <p className="muted">Активный Exit неизвестен.</p>
          )}
          {cascadeAvailability.gate_state === 'unknown' && (
            <Notice tone="warning" title="Каскад: состояние неизвестно">
              Gate недоступен — показано последнее известное состояние без выдуманных данных.
            </Notice>
          )}
          {cascadeAvailability.reason?.code === 'SINGLE_EXIT_NO_RESERVE' && (
            <Notice tone="warning" title="Каскад в degraded-режиме: 1 Exit">
              Резервный Exit недоступен. Каскад работает через единственный здоровый Exit; клиентский профиль менять не
              нужно.
            </Notice>
          )}
        </div>
      )}

      {statusNotice && <Notice tone={displayStatus === 'unavailable' ? 'warning' : 'info'}>{statusNotice}</Notice>}

      <div className="secret-section">
        <div className="secret-section-head">
          <h3>QR, файл и защищённая страница</h3>
          <Badge tone="muted">POST /v1/profiles/{shortId(profile.profile_id, 8)}/secret</Badge>
        </div>
        <p className="muted">
          Секрет запрашивается у Gate по требованию через POST и не хранится на сервере Avari Keys. Действует только для
          владельца профиля.
        </p>
        {secret ? (
          <SecretModal profile={profile} secret={secret} cacheControl={cacheControl} onClose={clearSecret} />
        ) : (
          <div className="secret-actions">
            <Button onClick={() => void requestSecret()} busy={secretBusy} disabled={!canRequestSecret || retryLeft > 0}>
              Показать QR и скачать
            </Button>
            {!canRequestSecret && (
              <span className="muted">Секрет недоступен в статусе «{displayStatus}».</span>
            )}
            {retryLeft > 0 && <span className="muted">Повторить можно через {retryLeft} с.</span>}
          </div>
        )}
        {secretError !== null && !secret && (
          <div className="secret-error">
            <ErrorBanner error={secretError} title="Секрет недоступен:" />
          </div>
        )}
      </div>
    </div>
  );
}
