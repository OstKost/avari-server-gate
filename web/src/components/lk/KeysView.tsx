import { AwgReimportNotice } from '../portal/AwgReimportNotice';
import { useEffect, useMemo, useRef, useState } from 'react';
import type { AvailabilityResponse, MeResponse, MyBillingResponse, MyUsageResponse, Profile, Protocol } from '../../api/types';
import { PROTOCOLS } from '../../api/types';
import {
  Badge,
  Btn,
  Chip,
  CountryFlag,
  ErrorBanner,
  Icon,
  NoticeBox,
  countryName,
} from '../../ds/ui';
import { formatDateTime } from '../../lib/format';
import { formatTrafficBytes, formatTrafficValue } from '../../lib/billing';
import { isUsableHealth } from '../../lib/diagnostics';
import { serverArtSlug, serverArtStyle } from '../../lib/serverArt';
import {
  activeExitFor,
  cascadeEntryFor,
  collectAvailabilityNodes,
  keyServerIssue,
  keyServerIssueNote,
  keyStatusViewFor,
} from '../portal/usePortal';
import { PROTO_LABEL, PROTO_SHORT, deviceIcon, randomKeyTitleExample } from '../portal/names';
import { useSlidingIndicator } from '../../hooks/useSlidingIndicator';
import { mcpSummaryText, passkeySummaryText, useSecuritySummary } from '../../hooks/useSecuritySummary';
import { profileTechnicalName } from '../portal/SecretSheet';
import type { ProfileStatus } from '../../api/types';
import { profileCascadeMode, profileCascadeModeLabel } from '../../lib/cascadeMode';

const LEGACY_STATUS: Record<ProfileStatus, string> = {
  provisioning: 'создаётся',
  active: 'активен',
  unavailable: 'не работает / сервер недоступен',
  rotation_pending: 'ротация выполняется',
  revocation_pending: 'отзыв выполняется',
  revoked: 'отозван',
  failed: 'ошибка',
};

type FilterId = 'all' | 'active' | 'pending' | 'archive';

function activityTime(profile: Profile): number {
  const ts = new Date(profile.last_observed_at ?? profile.created_at).getTime();
  return Number.isFinite(ts) ? ts : 0;
}

function filterOf(profile: Profile): Exclude<FilterId, 'all'> {
  switch (profile.status) {
    case 'active':
      return 'active';
    case 'provisioning':
    case 'rotation_pending':
    case 'revocation_pending':
      return 'pending';
    default:
      return 'archive';
  }
}

function KeyCard({
  profile,
  availability,
  trafficBytes,
  onConnect,
  onDetails,
  onAskAction,
}: {
  profile: Profile;
  availability: AvailabilityResponse | null;
  trafficBytes: number | null;
  onConnect: (p: Profile) => void;
  onDetails: (p: Profile) => void;
  onAskAction?: (type: 'rotate' | 'revoke', profile: Profile) => void;
}) {
  const sv = keyStatusViewFor(profile, availability);
  const serverIssue = profile.status === 'active' ? keyServerIssue(profile, availability) : null;
  const protoShort = PROTO_SHORT[profile.protocol];
  const protoLabel = PROTO_LABEL[profile.protocol];
  const routeRu = profile.route === 'cascade' ? 'Каскад' : 'Прямой';
  const mode = profileCascadeMode(profile);
  const modeLabel = profileCascadeModeLabel(profile);
  const exit = activeExitFor(availability, profile);
  const entry = profile.route === 'cascade' ? cascadeEntryFor(availability, profile.protocol) : null;
  const routeText =
    profile.route === 'cascade'
      ? exit
        ? `${entry ?? 'Entry'} → ${exit.display_name}`
        : 'Состояние Exit неизвестно'
      : `Прямой · ${profile.node.display_name}`;
  const countryText = profile.route === 'cascade' && exit ? `${countryName(profile.country)} → ${countryName(exit.country)}` : countryName(profile.country);
  const tech = profileTechnicalName(profile);
  const note = serverIssue
    ? keyServerIssueNote(profile, availability)
    : profile.status === 'unavailable'
      ? 'Узел недоступен; ключ не отзывается автоматически — подключение восстановится, когда сервер вернётся в строй.'
      : profile.status === 'revoked'
        ? 'Профиль отозван; credential удалён на узле.'
        : profile.status === 'provisioning'
          ? `Профиль создаётся на узле ${profile.node.display_name}. Статус обновится автоматически, обычно это занимает до минуты.`
          : profile.status === 'rotation_pending'
            ? 'Ротация ключа выполняется — дождитесь подтверждения Gate.'
            : profile.status === 'revocation_pending'
              ? 'Отзыв выполняется — секрет больше не выдаётся до подтверждения Gate.'
              : 'Активный профиль. Подключение работает в штатном режиме.';
  const muted = profile.status === 'revoked' || profile.status === 'unavailable' || !!serverIssue;
  const effectiveStatus = serverIssue ? 'unavailable' : profile.status;
  const legacyStatus = serverIssue ? LEGACY_STATUS.unavailable : LEGACY_STATUS[profile.status];
  const artServer = profile.route === 'cascade' ? (exit?.display_name ?? profile.node.display_name) : profile.node.display_name;
  const artSlug = serverArtSlug(artServer);

  return (
    <article
      className={`card lk-key-card${profile.protocol === 'hy2' ? ' lk-key-card--teal' : ''}${muted ? ' lk-key-card--muted' : ''}`}
      data-testid={`profile-${profile.profile_id}`}
      data-status={effectiveStatus}
      data-key-name={tech}
      data-key-server-issue={serverIssue?.code}
      data-cascade-mode={mode ?? undefined}
      data-server-art={artSlug ?? undefined}
      style={serverArtStyle(artServer)}
    >
      <span className="lk-key-card__icon" aria-hidden="true">
        <Icon name={deviceIcon(profile.label)} className="icon--lg" />
      </span>
      <div className="lk-key-card__body">
        <div className="lk-key-card__title-row">
          <h3 className={`lk-key-card__name${muted ? ' lk-key-card__name--muted' : ''}`}>{profile.label || 'Профиль'}</h3>
          <Badge tone={sv.tone} dot title={serverIssue ? serverIssue.message : profile.status}>
            {sv.label}
            <span className="sr-only"> {legacyStatus}</span>
          </Badge>
        </div>
        <div className="lk-key-card__auto" title={tech}>
          {tech}
        </div>
        <div className="lk-key-card__meta">
          <Chip tone="gold">
            {protoShort}
            <span className="sr-only"> {protoLabel}</span>
          </Chip>
          <Chip>
            {routeRu}
            <span className="sr-only"> {profile.route === 'cascade' ? 'Cascade' : 'Direct'}</span>
          </Chip>
          {modeLabel && <Chip>Режим: {modeLabel}</Chip>}
          <span className="lk-key-card__meta-item">
            <Icon name={profile.route === 'cascade' ? 'route' : 'server'} />
            {routeText}
          </span>
          <span className="lk-key-card__meta-item">
            <CountryFlag code={profile.country} variant="xs" />
            {countryText} · {profile.country}
          </span>
          <span className="lk-key-card__meta-item">
            <Icon name="activity" />
            {formatTrafficValue(trafficBytes)}
          </span>
        </div>
        {muted && note && (
          <p className="small muted lk-key-card__note" data-key-note>
            {note}
          </p>
        )}
      </div>
      <div className="lk-key-card__actions">
        {sv.canConnect ? (
          <Btn variant="primary" size="sm" icon="key" onClick={() => onConnect(profile)}>
            Подключиться
          </Btn>
        ) : sv.busy ? (
          <Btn variant="secondary" size="sm" disabled>
            <span className="btn__spinner" aria-hidden="true" />
            {sv.label}…
          </Btn>
        ) : null}
        <Btn variant="ghost" size="sm" onClick={() => onDetails(profile)}>
          Подробнее
        </Btn>
        {profile.status !== 'revoked' && onAskAction && (
          <>
            <button
              type="button"
              className="btn btn--icon btn--ghost btn--sm"
              aria-label="Ротация"
              title="Ротация"
              disabled={sv.busy}
              onClick={() => onAskAction('rotate', profile)}
            >
              <Icon name="refresh" className="icon--sm" />
            </button>
            <button
              type="button"
              className="btn btn--icon btn--ghost btn--sm"
              aria-label="Отозвать"
              title="Отозвать"
              disabled={sv.busy}
              onClick={() => onAskAction('revoke', profile)}
            >
              <Icon name="trash" className="icon--sm" />
            </button>
          </>
        )}
      </div>
    </article>
  );
}

export function KeysView({
  user,
  profiles,
  availability,
  usage,
  billing,
  onConnect,
  onDetails,
  onOpenCreate,
  onOpenProfile,
  onGoArchitecture,
  secretError,
  availabilityError,
  trafficError,
  onRetryTraffic,
  progress,
  onAskAction,
  legacyCreateError,
}: {
  user: MeResponse;
  profiles: Profile[];
  availability: AvailabilityResponse | null;
  usage: MyUsageResponse | null;
  billing: MyBillingResponse | null;
  onConnect: (profile: Profile) => void;
  onDetails: (profile: Profile) => void;
  onOpenCreate: (title?: string) => void;
  onOpenProfile: () => void;
  onGoArchitecture: () => void;
  secretError?: unknown;
  availabilityError?: unknown;
  trafficError?: unknown;
  onRetryTraffic?: () => void;
  progress?: import('react').ReactNode;
  onAskAction?: (type: 'rotate' | 'revoke', profile: Profile) => void;
  legacyCreateError?: unknown;
}) {
  const [filter, setFilter] = useState<FilterId>('all');
  const [quickTitle, setQuickTitle] = useState('');
  const [quickPlaceholder, setQuickPlaceholder] = useState(() => randomKeyTitleExample());
  const filterIndicator = useSlidingIndicator<HTMLDivElement>(filter);
  const [slide, setSlide] = useState(0);
  const touchStart = useRef<number | null>(null);
  const security = useSecuritySummary();

  const active = useMemo(
    () => profiles.filter((p) => p.status === 'active').sort((a, b) => activityTime(b) - activityTime(a)),
    [profiles],
  );
  const counts = useMemo(
    () => ({
      all: profiles.length,
      active: active.length,
      pending: profiles.filter((p) => filterOf(p) === 'pending').length,
      archive: profiles.filter((p) => filterOf(p) === 'archive').length,
    }),
    [profiles, active.length],
  );
  const visible = useMemo(
    () => (filter === 'all' ? profiles : profiles.filter((p) => filterOf(p) === filter)),
    [profiles, filter],
  );

  useEffect(() => {
    if (slide >= active.length) setSlide(Math.max(0, active.length - 1));
  }, [active.length, slide]);

  const nodes = useMemo(() => collectAvailabilityNodes(availability), [availability]);
  const healthyNodes = nodes.filter((n) => isUsableHealth(n.health)).length;
  const trafficByProfile = useMemo(
    () => (usage ? new Map(usage.profiles.map((item) => [item.profile_id, item.traffic_bytes])) : null),
    [usage],
  );
  const trafficFor = (profileId: string): number | null =>
    trafficByProfile === null ? null : (trafficByProfile.get(profileId) ?? 0);
  const totalTraffic = billing
    ? formatTrafficBytes(billing.explanation.traffic_bytes)
    : usage
      ? formatTrafficBytes(usage.total_bytes)
      : '—';
  const linkedTelegram = !!user.telegram?.linked;
  const quota = user.quotas ?? {
    max_active_profiles: 99,
    max_per_protocol: 99,
    active_profiles: profiles.length,
    profiles_by_protocol: Object.fromEntries(PROTOCOLS.map((p) => [p, 0])) as Record<Protocol, number>,
    source: 'default',
  };
  const currentSlide = active[slide] ?? active[0] ?? null;

  const goSlide = (next: number) => {
    if (active.length === 0) return;
    const idx = (next + active.length) % active.length;
    setSlide(idx);
  };

  return (
    <section className="lk-view" data-view="keys" data-title="Ключи" aria-labelledby="lk-keys-title">
      <div className="lk-grid">
        <div className="lk-feed">
          <div className="lk-greeting">
            <div>
              <p className="eyebrow">Личный кабинет</p>
              <h1 id="lk-keys-title">Привет, {user.login}</h1>
              <p>
                Ключи, маршруты и оплата — в одном месте. Подключение остаётся активным, даже если панель временно
                недоступна.
              </p>
            </div>
            <Badge tone={user.status === 'active' ? 'success' : 'warning'} dot>
              {user.status === 'active' ? 'Доступ активен' : 'Доступ по заявке'}
            </Badge>
          </div>

          {secretError !== null && secretError !== undefined && (
            <ErrorBanner error={secretError} title="Секрет недоступен:" />
          )}
          {availabilityError !== null && availabilityError !== undefined && (
            <ErrorBanner error={availabilityError} title="Не удалось загрузить доступность:" />
          )}
          {trafficError !== null && trafficError !== undefined && (
            <NoticeBox
              tone="warning"
              title="Не удалось загрузить трафик"
              icon="alert"
              actions={
                onRetryTraffic ? (
                  <Btn variant="secondary" size="sm" onClick={onRetryTraffic}>
                    Повторить
                  </Btn>
                ) : undefined
              }
            >
              Показаны последние доступные значения или «—».
            </NoticeBox>
          )}
          <AwgReimportNotice profiles={active} />
          {progress}

          {availability && (() => {
            const data = availability.protocols.flatMap((pa) => {
              if (!pa.cascade) return [];
              return [
                {
                  protocol: pa.protocol,
                  cascade: pa.cascade,
                  entryName: pa.cascade.entry_nodes[0]?.display_name ?? 'Entry',
                },
              ];
            });
            const allKnown = data.every((d) => d.cascade.gate_state === 'known');
            if (!allKnown) {
              return (
                <section className="card" aria-label="Состояние каскада">
                  <h3>Общий каскад</h3>
                  <NoticeBox tone="warning" title="Каскад: состояние неизвестно">
                    Gate недоступен — активный Exit и здоровье пула неизвестны. Прямые (Direct) профили при этом
                    доступны.
                  </NoticeBox>
                </section>
              );
            }
            const availableOnes = data.filter((d) => d.cascade.available && d.cascade.active_exit);
            const anyDegraded = availableOnes.some((d) => d.cascade.degraded);
            const first = availableOnes[0];
            const sameActive =
              availableOnes.length === data.length &&
              !!first?.cascade.active_exit &&
              availableOnes.every(
                (d) =>
                  d.cascade.active_exit?.node_id === first.cascade.active_exit?.node_id && d.entryName === first.entryName,
              );
            if (data.length === 0) return null;
            return (
              <section className="card" aria-label="Состояние каскада">
                <div className="section-head">
                  <h3>Общий каскад</h3>
                  <Badge tone={anyDegraded ? 'warning' : 'success'}>
                    {anyDegraded ? 'degraded' : 'норма'}
                  </Badge>
                </div>
                {sameActive && first?.cascade.active_exit ? (
                  <p className="small" style={{ margin: 0 }}>
                    Активный маршрут: <strong>{first.entryName} → {first.cascade.active_exit.display_name}</strong>{' '}
                    <span className="muted">
                      ({countryName(first.cascade.active_exit.country)},{' '}
                      {first.cascade.active_exit.source === 'manual' ? 'ручной switch' : 'gate failover'}; общий для всех
                      протоколов)
                    </span>
                  </p>
                ) : (
                  <ul className="small" style={{ margin: 0, paddingLeft: 18, display: 'grid', gap: 4 }}>
                    {data.map((d) => (
                      <li key={d.protocol}>
                        <strong>{PROTO_LABEL[d.protocol]}:</strong>{' '}
                        {d.cascade.gate_state === 'known' && d.cascade.available && d.cascade.active_exit ? (
                          <>
                            {d.entryName} → {d.cascade.active_exit.display_name}
                            {d.cascade.degraded ? ' · 1 Exit' : ' · резервный Exit есть'}
                          </>
                        ) : (
                          <>
                            недоступен — {d.cascade.reason?.message ?? 'нет здорового Entry/Exit'}
                          </>
                        )}
                      </li>
                    ))}
                  </ul>
                )}
                {anyDegraded && (
                  <NoticeBox tone="warning" title="1 Exit — резервный Exit недоступен">
                    В пуле один здоровый Exit. Каскад работает в degraded-режиме; при его недоступности иностранный
                    трафик будет заблокирован (fail-closed).
                  </NoticeBox>
                )}
              </section>
            );
          })()}
          {legacyCreateError !== null && legacyCreateError !== undefined && (
            <ErrorBanner error={legacyCreateError} title="Профиль не создан:" />
          )}

          {/* Активное подключение */}
          {currentSlide ? (
            <div className="gold-frame lk-hero" data-slider>
              <div className="gold-frame__inner lk-hero__inner">
                <div
                  className="lk-hero__viewport"
                  data-slider-viewport
                  onTouchStart={(e) => {
                    touchStart.current = e.touches[0]?.clientX ?? null;
                  }}
                  onTouchEnd={(e) => {
                    const start = touchStart.current;
                    const end = e.changedTouches[0]?.clientX ?? null;
                    touchStart.current = null;
                    if (start === null || end === null) return;
                    if (start - end > 40) goSlide(slide + 1);
                    else if (end - start > 40) goSlide(slide - 1);
                  }}
                  onKeyDown={(e) => {
                    if (e.key === 'ArrowRight') goSlide(slide + 1);
                    if (e.key === 'ArrowLeft') goSlide(slide - 1);
                  }}
                  tabIndex={0}
                  aria-label="Активные подключения"
                >
                  <div className="lk-hero__track" data-slider-track style={{ transform: `translateX(-${slide * 100}%)` }}>
                    {active.map((profile, idx) => {
                      const sv = keyStatusViewFor(profile, availability);
                      const serverIssue = keyServerIssue(profile, availability);
                      const mode = profileCascadeMode(profile);
                      const modeLabel = profileCascadeModeLabel(profile);
                      const exit = activeExitFor(availability, profile);
                      const entry = profile.route === 'cascade' ? cascadeEntryFor(availability, profile.protocol) : null;
                      const routeLabel = profile.route === 'cascade' ? (exit ? `${entry ?? 'Entry'} → ${exit.display_name}` : 'состояние Exit неизвестно') : profile.node.display_name;
                      const artServer = profile.route === 'cascade' ? (exit?.display_name ?? profile.node.display_name) : profile.node.display_name;
                      return (
                        <article
                          key={profile.profile_id}
                          className="lk-hero__slide"
                          data-slide
                          data-status={serverIssue ? 'unavailable' : profile.status}
                          data-key-server-issue={serverIssue?.code}
                          data-cascade-mode={mode ?? undefined}
                          data-server-art={serverArtSlug(artServer) ?? undefined}
                          style={serverArtStyle(artServer)}
                          aria-hidden={idx !== slide}
                          inert={idx !== slide ? true : undefined}
                          aria-label={`${idx + 1} из ${active.length}`}
                        >
                          <div className="lk-hero__top">
                            <span className="eyebrow">Активное подключение</span>
                            <div className="lk-hero__badges">
                              <Badge tone={sv.tone} dot title={serverIssue ? serverIssue.message : profile.status}>
                                {sv.label}
                                {serverIssue && <span className="sr-only"> не работает / сервер недоступен</span>}
                              </Badge>
                              <Chip tone="gold">{PROTO_LABEL[profile.protocol]}</Chip>
                              <Chip>{profile.route === 'cascade' ? 'Каскад' : 'Прямой'}</Chip>
                              {modeLabel && <Chip>Режим: {modeLabel}</Chip>}
                            </div>
                          </div>
                          <div>
                            <h2 className="lk-hero__title">
                              {profile.label || 'Профиль'} · {PROTO_LABEL[profile.protocol]} ·{' '}
                              {profile.route === 'cascade' ? 'Каскад' : 'Прямой'}
                            </h2>
                            <div className="lk-hero__profile">{profileTechnicalName(profile)}</div>
                            <p className="lk-hero__sub">
                              {profile.label || 'Профиль'} · {PROTO_LABEL[profile.protocol]} ·{' '}
                              {profile.route === 'cascade' ? `каскад ${entry ?? 'Entry'} → ${exit?.display_name ?? '—'}` : `прямой через ${profile.node.display_name}`}{modeLabel ? ` · режим ${modeLabel.toLowerCase()}` : ''}.
                              Последнее наблюдение — {formatDateTime(profile.last_observed_at ?? profile.updated_at, 'нет данных')}.
                              {serverIssue && (
                                <>
                                  {' '}
                                  <strong>Ключ сейчас не работает: {serverIssue.message}</strong>
                                </>
                              )}
                            </p>
                          </div>
                          <div className="lk-hero__meta">
                            <div className="lk-hero__meta-item">
                              <Icon name={deviceIcon(profile.label)} className="icon--sm" />
                              <div>
                                <small>Устройство</small>
                                <strong>
                                  {profile.label || 'Профиль'} · {PROTO_SHORT[profile.protocol]}
                                </strong>
                              </div>
                            </div>
                            <div className="lk-hero__meta-item">
                              <Icon name="route" className="icon--sm" />
                              <div>
                                <small>Маршрут</small>
                                <strong>{routeLabel}</strong>
                              </div>
                            </div>
                            <div className="lk-hero__meta-item">
                              <span className="country-flag-stack" aria-hidden="true">
                                <CountryFlag code={profile.country} variant="lg" />
                                {exit && exit.country !== profile.country && <CountryFlag code={exit.country} variant="lg" />}
                              </span>
                              <div>
                                <small>Страна</small>
                                <strong>
                                  {countryName(profile.country)}
                                  {exit && exit.country !== profile.country ? ` → ${countryName(exit.country)}` : ''}
                                </strong>
                              </div>
                            </div>
                            <div className="lk-hero__meta-item">
                              <Icon name="activity" className="icon--sm" />
                              <div>
                                <small>Трафик за месяц</small>
                                <strong>{formatTrafficValue(trafficFor(profile.profile_id))}</strong>
                              </div>
                            </div>
                          </div>
                          <div className="lk-hero__actions">
                            <Btn
                              variant="primary"
                              icon="key"
                              disabled={!sv.canConnect}
                              title={serverIssue ? serverIssue.message : undefined}
                              onClick={() => onConnect(profile)}
                            >
                              Подключиться
                            </Btn>
                            <Btn variant="secondary" icon="plus" onClick={() => onOpenCreate('')}>
                              Создать ещё ключ
                            </Btn>
                          </div>
                        </article>
                      );
                    })}
                  </div>
                </div>
                <div className="lk-hero__footer">
                  <button
                    className="lk-hero__nav"
                    type="button"
                    aria-label="Предыдущее подключение"
                    onClick={() => goSlide(slide - 1)}
                    disabled={active.length < 2}
                  >
                    <Icon name="chevron-left" />
                  </button>
                  <div className="lk-hero__dots" role="group" aria-label="Выбор подключения">
                    {active.map((p, idx) => (
                      <button
                        key={p.profile_id}
                        className={`lk-hero__dot${idx === slide ? ' is-active' : ''}`}
                        type="button"
                        aria-label={`Подключение ${idx + 1}: ${p.label || 'Профиль'}`}
                        aria-current={idx === slide ? 'true' : undefined}
                        onClick={() => setSlide(idx)}
                      />
                    ))}
                  </div>
                  <span className="lk-hero__count">
                    {active.length ? slide + 1 : 0} / {active.length}
                  </span>
                  <span className="spacer" />
                  <button
                    className="lk-hero__nav"
                    type="button"
                    aria-label="Следующее подключение"
                    onClick={() => goSlide(slide + 1)}
                    disabled={active.length < 2}
                  >
                    <Icon name="chevron-right" />
                  </button>
                </div>
                <span className="sr-only" aria-live="polite">
                  Показано подключение {slide + 1} из {active.length}
                </span>
              </div>
            </div>
          ) : (
            <div className="gold-frame lk-hero">
              <div className="gold-frame__inner lk-hero__inner">
                <div className="lk-hero__top">
                  <span className="eyebrow">Активное подключение</span>
                  <Badge tone="neutral" dot>
                    Нет активных ключей
                  </Badge>
                </div>
                <div>
                  <h2 className="lk-hero__title">Активных подключений пока нет</h2>
                  <p className="lk-hero__sub">
                    Создайте первый ключ — он появится здесь и будет выбран для быстрого подключения. Прямой маршрут
                    или каскад, протокол и сервер можно выбрать при создании.
                  </p>
                </div>
                <div className="lk-hero__actions">
                  <Btn variant="primary" icon="plus" onClick={() => onOpenCreate('')}>
                    Создать первый ключ
                  </Btn>
                  <Btn variant="secondary" icon="refresh" onClick={onGoArchitecture}>
                    Посмотреть архитектуру
                  </Btn>
                </div>
              </div>
            </div>
          )}

          <section aria-labelledby="lk-keys-list-title">
            <div className="lk-section-head">
              <h2 id="lk-keys-list-title">
                Мои ключи <span className="count count--soft">{counts.all}</span>
              </h2>
              <button className="lk-section-head__link" type="button" onClick={() => onOpenCreate('')}>
                <Icon name="plus" />
                Создать ключ
              </button>
            </div>
            <h2 className="sr-only">Мои профили</h2>

            <div className="lk-keys-bar">
              <div
                ref={filterIndicator.groupRef}
                className="tabs has-sliding-indicator"
                role="tablist"
                aria-label="Фильтр ключей"
              >
                <span ref={filterIndicator.indicatorRef} className="ui-indicator" aria-hidden="true" />
                {(
                  [
                    ['all', 'Все', 'grid', counts.all],
                    ['active', 'Активные', 'circle-check', counts.active],
                    ['pending', 'На ожидании', 'clock', counts.pending],
                    ['archive', 'Архив', 'archive', counts.archive],
                  ] as const
                ).map(([id, label, icon, count]) => (
                  <button
                    key={id}
                    className={`tab${filter === id ? ' is-active' : ''}`}
                    type="button"
                    role="tab"
                    aria-selected={filter === id}
                    onClick={() => setFilter(id)}
                  >
                    <Icon name={icon} className="icon--sm" />
                    {label} <span className="tab__count">{count}</span>
                  </button>
                ))}
              </div>
              <span className="lk-keys-bar__total">{visible.length} конфигурации</span>
            </div>

            <div className="lk-keys" data-filter-items="lk-keys">
              {visible.length === 0 ? (
                <div className="empty">
                  <Icon name="key" />
                  <strong>{profiles.length === 0 ? 'Профилей пока нет' : 'Ключей в этом фильтре нет'}</strong>
                  <span className="muted small">
                    {profiles.length === 0
                      ? 'Создайте первый ключ — он появится в списке и начнёт настраиваться.'
                      : 'Выберите другой фильтр или создайте новый ключ.'}
                  </span>
                </div>
              ) : (
                visible.map((p) => (
                  <KeyCard
                    key={p.profile_id}
                    profile={p}
                    availability={availability}
                    trafficBytes={trafficFor(p.profile_id)}
                    onConnect={onConnect}
                    onDetails={onDetails}
                    onAskAction={onAskAction}
                  />
                ))
              )}
            </div>
          </section>
        </div>

        <aside className="lk-rail" aria-label="Сводка и быстрые действия">
          <section className="card lk-rail-new" aria-labelledby="lk-new-key-title">
            <div className="lk-rail-new__head">
              <span className="lk-rail-new__icon" aria-hidden="true">
                <Icon name="plus" />
              </span>
              <div className="lk-rail-new__text">
                <h2 id="lk-new-key-title">Новый ключ</h2>
                <p>Профиль для устройства: прямой или каскад, AmneziaWG по умолчанию.</p>
              </div>
            </div>
            <div className="field lk-rail-new__field">
              <label className="field__label" htmlFor="lk-quick-title">
                Название нового ключа
              </label>
              <input
                className="input"
                id="lk-quick-title"
                type="text"
                placeholder={`Например, ${quickPlaceholder}`}
                maxLength={64}
                autoComplete="off"
                value={quickTitle}
                onChange={(e) => setQuickTitle(e.target.value)}
              />
            </div>
            <Btn
              variant="primary"
              block
              icon="plus"
              onClick={() => {
                const t = quickTitle.trim();
                setQuickTitle('');
                setQuickPlaceholder(randomKeyTitleExample(quickPlaceholder));
                onOpenCreate(t);
              }}
            >
              Создать ключ
            </Btn>
            <p className="lk-rail-new__meta">
              Свободно слотов: <strong>{Math.max(0, quota.max_active_profiles - quota.active_profiles)}</strong> из{' '}
              {quota.max_active_profiles} (до {quota.max_per_protocol} на протокол). Название — для списка; имя профиля
              соберётся автоматически из выбранных параметров.
            </p>
          </section>

          <section className="card">
            <h2 className="rail-title">
              Сводка <Chip tone="gold">{user.role === 'admin' ? 'Администратор' : 'Стандарт'}</Chip>
            </h2>
            <div className="lk-summary-grid">
              <div className="lk-summary-stat">
                <strong>{profiles.length}</strong>
                <span>Ключа</span>
              </div>
              <div className="lk-summary-stat">
                <strong>{active.length}</strong>
                <span>Активны</span>
              </div>
              <div className="lk-summary-stat">
                <strong>{totalTraffic}</strong>
                <span>Трафик</span>
              </div>
              <div className="lk-summary-stat">
                <strong>{nodes.length ? `${healthyNodes} / ${nodes.length}` : '—'}</strong>
                <span>Узлов онлайн</span>
              </div>
            </div>
            <div className="meter-row">
              <div className="meter-row__head">
                <span>Трафик за месяц</span>
                <strong>{totalTraffic}</strong>
              </div>
            </div>
            <button className="lk-rail__link" type="button" onClick={onGoArchitecture}>
              Посмотреть маршруты
              <Icon name="arrow-right" />
            </button>
          </section>

          <section className="card">
            <h2 className="rail-title">
              Безопасность{' '}
              <Badge tone={linkedTelegram ? 'success' : 'neutral'} dot>
                {linkedTelegram ? 'Telegram привязан' : 'Telegram не привязан'}
              </Badge>
            </h2>
            <div className="lk-security-list">
              <div className="lk-security-row">
                <span className="lk-security-row__icon" aria-hidden="true">
                  <Icon name="fingerprint" />
                </span>
                <div className="lk-security-row__text">
                  <strong>Passkey</strong>
                  <span>
                    {security.passkeysStatus === 'loading'
                      ? 'Загрузка…'
                      : security.passkeysStatus === 'error'
                        ? 'Не удалось загрузить'
                        : `${passkeySummaryText(security.passkeys ?? 0)} · управление в профиле`}
                  </span>
                </div>
              </div>
              <div className="lk-security-row">
                <span className="lk-security-row__icon" aria-hidden="true">
                  <Icon name="send" />
                </span>
                <div className="lk-security-row__text">
                  <strong>Telegram</strong>
                  <span>
                    {linkedTelegram
                      ? `${user.telegram?.telegram_username ? `@${user.telegram.telegram_username}` : user.telegram?.telegram_user_id ?? 'ID'} · вход в Mini App`
                      : 'не привязан · привязка в профиле и безопасности'}
                  </span>
                </div>
                <Badge tone={linkedTelegram ? 'success' : 'neutral'}>{linkedTelegram ? 'Привязан' : 'Не привязан'}</Badge>
              </div>
              <div className="lk-security-row">
                <span className="lk-security-row__icon" aria-hidden="true">
                  <Icon name="key" />
                </span>
                <div className="lk-security-row__text">
                  <strong>MCP-токены</strong>
                  <span>
                    {security.mcpStatus === 'loading'
                      ? 'Загрузка…'
                      : security.mcpStatus === 'error'
                        ? 'Не удалось загрузить'
                        : mcpSummaryText(security.mcpActive ?? 0, security.mcpRevoked ?? 0)}
                  </span>
                </div>
              </div>
            </div>
            <Btn variant="secondary" size="sm" block className="lk-rail__cta" onClick={onOpenProfile}>
              Настроить безопасность
            </Btn>
          </section>

        </aside>
      </div>
      {quota && (
        <p className="sr-only">
          Квота: активно {quota.active_profiles} из {quota.max_active_profiles}, до {quota.max_per_protocol} на протокол
        </p>
      )}
    </section>
  );
}
