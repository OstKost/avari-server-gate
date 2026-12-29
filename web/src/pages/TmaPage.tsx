import { version as appVersion } from '../../package.json';
import { AvailabilityChart } from '../components/AvailabilityChart';
import { AwgReimportNotice } from '../components/portal/AwgReimportNotice';
import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react';
import { isApiError } from '../api/errors';
import { useAuth } from '../auth/AuthContext';
import { OnboardingStatus } from '../components/OnboardingStatus';
import { ErrorBanner, Field as LegacyField, Notice as LegacyNotice, Spinner as LegacySpinner } from '../components/ui';
import { CreateKeySheet } from '../components/portal/CreateKeySheet';
import { SecretSheet, profileTechnicalName } from '../components/portal/SecretSheet';
import { profileDownloadBaseName } from '../components/portal/names';
import {
  activeExitFor,
  cascadeEntryFor,
  collectAvailabilityNodes,
  keyServerIssue,
  keyStatusViewFor,
  usePortal,
  useProfileSecret,
} from '../components/portal/usePortal';
import { PROTO_LABEL, deviceIcon } from '../components/portal/names';
import { AuroraRoutes } from '../components/routes/AuroraRoutes';
import { SnowfallToggle } from '../components/Snowfall';
import { TmaKeySheet, TmaProfileSheet, TmaServerSheet } from '../components/tma/TmaSheets';
import { TmaMcpSheet } from '../components/tma/TmaMcpSheet';
import { TmaPayView } from '../components/tma/TmaPayView';
import {
  Badge,
  Btn,
  Chip,
  CountryFlag,
  Icon,
  Meter,
  NoticeBox,
  copyToClipboard,
  countryName,
  showToast,
} from '../ds/ui';
import { useBodyClass } from '../hooks/useBodyClass';
import { useSlidingIndicator } from '../hooks/useSlidingIndicator';
import { useFirstVisit } from '../hooks/useFirstVisit';
import { downloadText } from '../lib/download';
import { formatDateTime, secretDownloadExtension } from '../lib/format';
import { formatTrafficValue, profileTrafficBytes } from '../lib/billing';
import { Link } from '../lib/router';
import {
  buildMockInitData,
  initTelegramWebApp,
  isMockMode,
  readRawInitData,
  TELEGRAM_SDK_URL,
} from '../lib/telegram';
import markUrl from '../ds/assets/avari-mark.svg';
import { serverArtSlug, serverArtStyle } from '../lib/serverArt';
import type { MeResponse, Profile, ProfileStatus } from '../api/types';
import { profileCascadeMode, profileCascadeModeLabel } from '../lib/cascadeMode';

const LEGACY_STATUS: Record<ProfileStatus, string> = {
  provisioning: 'создаётся',
  active: 'активен',
  unavailable: 'не работает / сервер недоступен',
  rotation_pending: 'ротация выполняется',
  revocation_pending: 'отзыв выполняется',
  revoked: 'отозван',
  failed: 'ошибка',
};

function TmaBrand() {
  return (
    <span className="brand brand--sm" style={{ pointerEvents: 'none' }}>
      <img className="brand__mark" src={markUrl} alt="" />
      <span className="brand__text">
        <span className="brand__name">
          Avari<span className="brand__accent">.Keys</span>
        </span>
      </span>
    </span>
  );
}

function TmaFrame({ children }: { children: React.ReactNode }) {
  return (
    <div className="tma-stage">
      <span className="tma-stage__label">Avari Keys · Telegram Mini App</span>
      <span className="tma-stage__hint">
        Konsta UI patterns · iOS 26 / Material 2025
        <br />
        Avari Keys palette &amp; type · v{appVersion}
      </span>
      <div className="tma-device">
        <div className="tma-screen">{children}</div>
      </div>
    </div>
  );
}

const fallbackUser = { login: '', role: 'user', status: 'active' } as MeResponse;

export function TmaPage() {
  useBodyClass('tma-body');
  const { api, status, user, loginWithInitData, loginWithTelegramSession, logout, refreshMe } = useAuth();
  useFirstVisit('tma');

  const [initState, setInitState] = useState<'loading' | 'no-telegram' | 'ready'>('loading');
  const [initData, setInitData] = useState('');
  const [loginError, setLoginError] = useState<unknown>(null);
  const [attempting, setAttempting] = useState(false);
  const [linkInput, setLinkInput] = useState('');
  const [linkBusy, setLinkBusy] = useState(false);
  const [linkError, setLinkError] = useState<unknown>(null);
  const attemptedRef = useRef(false);

  const [view, setView] = useState<'keys' | 'monitor' | 'pay'>('keys');
  const [keyFilter, setKeyFilter] = useState<'all' | 'active' | 'archive'>('all');
  const filterIndicator = useSlidingIndicator<HTMLDivElement>(keyFilter);
  const [createOpen, setCreateOpen] = useState(false);
  const [detailsId, setDetailsId] = useState<string | null>(null);
  const [serverNodeId, setServerNodeId] = useState<string | null>(null);
  const [profileOpen, setProfileOpen] = useState(false);
  const [mcpOpen, setMcpOpen] = useState(false);

  const active = status === 'authenticated' && !!user && user.status === 'active';
  const portal = usePortal(api, user ?? fallbackUser, () => void refreshMe(), active, false);
  const secret = useProfileSecret(api);

  useEffect(() => {
    let cancelled = false;
    (async () => {
      const wa = await initTelegramWebApp();
      if (cancelled) return;
      const raw = readRawInitData(wa);
      if (!raw) {
        setInitState('no-telegram');
        return;
      }
      setInitData(raw);
      setInitState('ready');
    })();
    return () => {
      cancelled = true;
    };
  }, []);

  const attemptLogin = useCallback(
    async (raw: string, force = false) => {
      if (!raw) return;
      if (!force && attemptedRef.current) return;
      attemptedRef.current = true;
      setLoginError(null);
      setAttempting(true);
      try {
        await loginWithInitData(raw);
      } catch (err) {
        setLoginError(err);
      } finally {
        setAttempting(false);
      }
    },
    [loginWithInitData],
  );

  useEffect(() => {
    if (initState === 'ready' && initData && status === 'anonymous') {
      void attemptLogin(initData);
    }
  }, [attemptLogin, initData, initState, status]);

  // Секрет очищается только при размонтировании TMA (clear стабилен).
  const clearSecretRef = useRef(secret.clear);
  clearSecretRef.current = secret.clear;
  useEffect(() => () => clearSecretRef.current(), []);

  const startMockSession = (telegramUserId: string) => {
    const raw = buildMockInitData(telegramUserId, telegramUserId === '100000001' ? 'example_admin_tg' : 'example_demo_tg');
    attemptedRef.current = false;
    setLoginError(null);
    setLinkError(null);
    setInitData(raw);
    setInitState('ready');
  };

  const handleLogout = () => {
    attemptedRef.current = false;
    setLoginError(null);
    setInitData('');
    setInitState('no-telegram');
    setProfileOpen(false);
    setDetailsId(null);
    secret.clear();
    void logout();
  };

  const handleLinkSubmit = async (e: FormEvent) => {
    e.preventDefault();
    setLinkError(null);
    if (linkInput.trim().length < 6) {
      setLinkError('Введите код привязки из веб-кабинета (минимум 6 символов).');
      return;
    }
    setLinkBusy(true);
    try {
      const res = await api.telegramLink(initData, linkInput.trim());
      setLinkInput('');
      setLoginError(null);
      await loginWithTelegramSession(res.session);
    } catch (err) {
      setLinkError(err);
    } finally {
      setLinkBusy(false);
    }
  };

  const linkedError = isApiError(loginError) && loginError.code === 'TELEGRAM_NOT_LINKED';
  const invalidInitData = isApiError(loginError) && loginError.code === 'INVALID_INIT_DATA';

  /* ---------- Anonymous states ---------- */
  if (status === 'loading') {
    return (
      <TmaFrame>
        <header className="tma-navbar">
          <TmaBrand />
          <span className="tma-navbar__spacer" />
          <SnowfallToggle className="tma-snow-toggle btn--sm" />
        </header>
        <main className="tma-scroll">
          <div className="tma-view">
            <LegacySpinner label="Проверяем сессию…" />
          </div>
        </main>
      </TmaFrame>
    );
  }

  if (status !== 'authenticated' || !user) {
    return (
      <TmaFrame>
        <header className="tma-navbar">
          <TmaBrand />
          <span className="tma-navbar__spacer" />
          <SnowfallToggle className="tma-snow-toggle btn--sm" />
        </header>
        <main className="tma-scroll">
          <div className="tma-view">
            {initState === 'loading' && <LegacySpinner label="Подключаем Telegram WebApp SDK…" />}

            {initState === 'no-telegram' && (
              <>
                <div className="tma-title-row">
                  <div className="tma-title-row__text">
                    <h1>Откройте через Telegram</h1>
                    <p>
                      Mini App использует официальный Telegram WebApp SDK (<code>{TELEGRAM_SDK_URL}</code>) и сырой{' '}
                      <code>initData</code>. В обычном браузере Telegram SDK не загружается; для веб-доступа используйте{' '}
                      <Link to="/start">веб-кабинет</Link>.
                    </p>
                  </div>
                </div>
                {isMockMode() && (
                  <NoticeBox tone="gold" title="Mock-режим (dev)" icon="info">
                    <p>Имитация запуска Mini App с фиктивным сырым initData (mock CP проверяет структуру и свежесть):</p>
                    <div className="notice__actions">
                      <Btn size="sm" onClick={() => startMockSession('100000002')}>
                        Войти как demo
                      </Btn>
                      <Btn size="sm" variant="secondary" onClick={() => startMockSession('100000001')}>
                        Войти как admin
                      </Btn>
                      <Btn size="sm" variant="ghost" onClick={() => startMockSession('555000003')}>
                        demo2 (показать привязку)
                      </Btn>
                    </div>
                  </NoticeBox>
                )}
              </>
            )}

            {initState === 'ready' && (
              <>
                {attempting && !loginError && <LegacySpinner label="Выполняем вход по Telegram initData…" />}

                {linkedError && (
                  <div className="card">
                    <h1>Привязка Telegram</h1>
                    <NoticeBox tone="warning" title="Telegram ID не привязан" icon="alert">
                      Этот Telegram ID не привязан к веб-аккаунту. Получите одноразовый код в веб-кабинете (раздел
                      «Безопасность») и введите его ниже. После привязки станут доступны те же профили, что и в вебе.
                    </NoticeBox>
                    <form className="form" onSubmit={(e) => void handleLinkSubmit(e)} noValidate>
                      <LegacyField
                        label="Одноразовый код привязки"
                        htmlFor="tma-link-code"
                        hint="Код действует короткое время и используется один раз."
                      >
                        <input
                          id="tma-link-code"
                          type="text"
                          autoComplete="one-time-code"
                          value={linkInput}
                          onChange={(e) => setLinkInput(e.target.value)}
                          disabled={linkBusy}
                          placeholder="LINK-XXXXXX"
                        />
                      </LegacyField>
                      {linkError !== null && <ErrorBanner error={linkError} title="Привязка не выполнена:" />}
                      <div className="form-actions">
                        <Btn type="submit" busy={linkBusy}>
                          Привязать Telegram
                        </Btn>
                        <Link to="/start" className="btn btn--ghost btn--sm">
                          Получить код в веб-кабинете
                        </Link>
                      </div>
                    </form>
                  </div>
                )}

                {loginError !== null && !linkedError && (
                  <div className="card">
                    {invalidInitData ? (
                      <LegacyNotice tone="error" title="Данные Telegram недействительны">
                        initData просрочен или не прошёл проверку. Закройте и откройте Mini App заново.
                      </LegacyNotice>
                    ) : (
                      <ErrorBanner error={loginError} title="Вход через Telegram не выполнен:" />
                    )}
                    <div className="form-actions">
                      <Btn onClick={() => void attemptLogin(initData, true)} disabled={attempting}>
                        Повторить вход
                      </Btn>
                      <Link to="/start" className="btn btn--ghost btn--sm">
                        Веб-кабинет
                      </Link>
                    </div>
                  </div>
                )}
              </>
            )}

            {isMockMode() && initState !== 'no-telegram' && (
              <div className="row row--wrap small muted">
                <span>Mock-режим:</span>
                <button type="button" className="btn btn--ghost btn--sm" onClick={() => startMockSession('100000002')}>
                  demo
                </button>
                <button type="button" className="btn btn--ghost btn--sm" onClick={() => startMockSession('100000001')}>
                  admin
                </button>
                <button type="button" className="btn btn--ghost btn--sm" onClick={() => startMockSession('555000003')}>
                  demo2 (привязка)
                </button>
              </div>
            )}
          </div>
        </main>
      </TmaFrame>
    );
  }

  /* ---------- Authenticated, not active ---------- */
  if (user.status !== 'active') {
    return (
      <TmaFrame>
        <header className="tma-navbar">
          <TmaBrand />
          <span className="tma-navbar__spacer" />
          <SnowfallToggle className="tma-snow-toggle btn--sm" />
        </header>
        <main className="tma-scroll">
          <div className="tma-view">
            <div className="tma-title-row">
              <div className="tma-title-row__text">
                <h1>Доступ по заявке</h1>
                <p>
                  Telegram ID привязан к аккаунту <strong>{user.login}</strong>. Доступ откроется после одобрения
                  заявки.
                </p>
              </div>
            </div>
            <OnboardingStatus
              api={api}
              onOpenCabinet={() => {
                void refreshMe();
              }}
            />
          </div>
        </main>
      </TmaFrame>
    );
  }

  /* ---------- Active TMA ---------- */
  const profiles = portal.profiles;
  const activeProfiles = profiles.filter((p) => p.status === 'active');
  const sortedActive = [...activeProfiles].sort(
    (a, b) =>
      new Date(b.last_observed_at ?? b.created_at).getTime() -
      new Date(a.last_observed_at ?? a.created_at).getTime(),
  );
  const heroProfile = sortedActive[0] ?? null;
  const heroWhen = heroProfile ? heroProfile.last_observed_at ?? heroProfile.created_at : null;
  const heroModeLabel = heroProfile ? profileCascadeModeLabel(heroProfile) : null;
  const heroIssue = heroProfile ? keyServerIssue(heroProfile, portal.availability) : null;
  const heroStatus = heroProfile ? keyStatusViewFor(heroProfile, portal.availability) : null;
  const heroWhy = !heroProfile
    ? ''
    : heroIssue
      ? `Ключ сейчас не работает: ${heroIssue.message}`
      : `Последний активный ключ · ${formatDateTime(heroWhen)}`;
  const heroExit =
    heroProfile && heroProfile.route === 'cascade' ? activeExitFor(portal.availability, heroProfile) : null;
  const heroEntry =
    heroProfile && heroProfile.route === 'cascade'
      ? cascadeEntryFor(portal.availability, heroProfile.protocol) ?? heroProfile.node.display_name
      : null;
  const heroServer = !heroProfile
    ? null
    : heroProfile.route === 'cascade'
      ? heroExit
        ? {
            name: heroExit.display_name,
            country: heroExit.country,
            detail: `${heroEntry ?? 'Entry'} → ${heroExit.display_name}`,
          }
        : null
      : {
          name: heroProfile.node.display_name,
          country: heroProfile.country,
          detail: heroProfile.node.display_name,
        };

  const detailsProfile = detailsId ? profiles.find((p) => p.profile_id === detailsId) ?? null : null;
  const nodes = collectAvailabilityNodes(portal.availability);
  const serverNode = serverNodeId ? nodes.find((n) => n.node_id === serverNodeId) ?? null : null;
  const healthy = nodes.filter((n) => n.health === 'healthy').length;
  const degraded = nodes.filter((n) => n.health === 'degraded').length;
  const unknown = nodes.filter((n) => n.health === 'unknown').length;
  const unhealthy = nodes.filter((n) => n.health === 'unhealthy').length;

  const visibleKeys = profiles.filter((p) => {
    if (keyFilter === 'all') return true;
    if (keyFilter === 'active') return p.status === 'active';
    return p.status === 'revoked' || p.status === 'unavailable' || p.status === 'failed';
  });

  const stream = activeProfiles.length;
  const quota = user.quotas;
  const keysMax = quota?.max_active_profiles ?? null;
  const keysUsed = quota?.active_profiles ?? activeProfiles.length;

  const handleConnect = (profile: Profile) => void secret.request(profile);

  const handleTmaDownloadSecret = async (profile: Profile) => {
    const res = await secret.request(profile, { show: false });
    if (!res) return;
    const extension = secretDownloadExtension(res.data.format);
    const filename = `${profileDownloadBaseName(profile)}.${extension}`;
    downloadText(filename, res.data.payload, res.data.content_type, { forceDownload: true });
    showToast(`Файл ${filename} скачивается`, 'download');
  };

  const handleTmaCopySecret = async (profile: Profile, link = false) => {
    const res = await secret.request(profile, { show: false });
    if (!res) return;
    await copyToClipboard(
      res.data.payload,
      link ? 'Ссылка скопирована' : 'Конфигурация скопирована',
    );
  };

  const handleCreate = async (body: Parameters<typeof portal.create>[0]) => {
    const res = await portal.create(body);
    setView('keys');
    setKeyFilter('all');
    showToast(`Ключ «${res.profile.label || 'Профиль'}» создаётся на узле ${res.profile.node.display_name}`, 'key');
    return res;
  };

  return (
    <>
      <TmaFrame>
        <header className="tma-navbar">
          <button
            type="button"
            className="btn btn--ghost btn--sm"
            style={{ padding: 0, minHeight: 0, border: 0, background: 'transparent' }}
            onClick={() => setView('keys')}
            aria-label="Avari Keys — Ключи"
          >
            <TmaBrand />
          </button>
          <span className="tma-navbar__spacer" />
          {heroServer && (
            <span
              className="tma-server"
              title={`Сервер активного подключения: ${heroServer.detail} (${countryName(heroServer.country)})`}
            >
              <span className="tma-server__dot" aria-hidden="true" />
              <CountryFlag code={heroServer.country} variant="xs" />
              <span className="tma-server__name">{heroServer.name}</span>
            </span>
          )}
          <SnowfallToggle className="tma-snow-toggle btn--sm" />
          <span className="tma-user" title={`Пользователь из Системы: ${user.login}`}>
            <span className="tma-user__name">{user.login}</span>
          </span>
        </header>

        <main className="tma-scroll scroll-root" id="tma-scroll">
          {view === 'keys' && (
            <section className="tma-view" data-view="keys" data-title="Ключи" aria-labelledby="tma-keys-title">
              {user.role === 'admin' && (
                <NoticeBox tone="gold" icon="shield">
                  Доступны административные функции. <Link to="/admin/registrations">Открыть админ-панель</Link>
                </NoticeBox>
              )}

              <div className="tma-title-row">
                <div className="tma-title-row__text">
                  <h1 id="tma-keys-title">Ключи</h1>
                  <h2 className="sr-only">Мои профили</h2>
                  <p>Профили, конфигурации и быстрый доступ к подключению.</p>
                </div>
                <button
                  className="btn btn--primary tma-add-btn tma-title-row__action"
                  type="button"
                  data-sheet-open="tma-create-sheet"
                  aria-label="Создать ключ"
                  onClick={() => setCreateOpen(true)}
                >
                  <Icon name="plus" />
                </button>
              </div>

              {portal.loadError !== null && <ErrorBanner error={portal.loadError} title="Не удалось загрузить ключи:" />}
              {portal.availabilityError !== null && (
                <ErrorBanner error={portal.availabilityError} title="Не удалось загрузить доступность:" />
              )}
              {portal.usageError !== null && (
                <NoticeBox
                  tone="warning"
                  title="Не удалось загрузить трафик"
                  icon="alert"
                  actions={
                    <Btn variant="secondary" size="sm" onClick={() => void portal.refreshUsage()}>
                      Повторить
                    </Btn>
                  }
                >
                  Показаны последние доступные значения или «—».
                </NoticeBox>
              )}
              {secret.error !== null && secret.error !== undefined && (
                <ErrorBanner error={secret.error} title="Секрет недоступен:" />
              )}

              {heroProfile ? (
                <div className="gold-frame tma-hero">
                  <div
                    className="gold-frame__inner tma-hero__inner"
                    data-server-art={
                      serverArtSlug(
                        heroProfile.route === 'cascade'
                          ? (activeExitFor(portal.availability, heroProfile)?.display_name ?? heroProfile.node.display_name)
                          : heroProfile.node.display_name,
                      ) ?? undefined
                    }
                    style={serverArtStyle(
                      heroProfile.route === 'cascade'
                        ? (activeExitFor(portal.availability, heroProfile)?.display_name ?? heroProfile.node.display_name)
                        : heroProfile.node.display_name,
                    )}
                  >
                    <div className="tma-hero__top">
                      <span className="eyebrow">Активное подключение</span>
                      <Badge tone={heroStatus?.tone ?? 'success'} dot title={heroIssue?.message}>
                        {heroStatus?.label}
                        {heroIssue && <span className="sr-only"> не работает / сервер недоступен</span>}
                      </Badge>
                    </div>
                    <div>
                      <h2 className="tma-hero__title">
                        {heroProfile.label || 'Профиль'} · {PROTO_LABEL[heroProfile.protocol]}
                      </h2>
                      <div className="tma-hero__auto">{profileTechnicalName(heroProfile)}</div>
                      <div className="tma-hero__chips">
                        <Chip tone="gold">{PROTO_LABEL[heroProfile.protocol]}</Chip>
                        <Chip>{heroProfile.route === 'cascade' ? 'Каскад' : 'Прямой'}</Chip>
                        {heroModeLabel && <Chip>Режим: {heroModeLabel}</Chip>}
                        {heroProfile.route === 'cascade' && (
                          <Chip>
                            {cascadeEntryFor(portal.availability, heroProfile.protocol) ?? 'Entry'} →{' '}
                            {activeExitFor(portal.availability, heroProfile)?.display_name ?? '—'}
                          </Chip>
                        )}
                      </div>
                    </div>
                    <div className="tma-hero__stats">
                      <div className="tma-stat">
                        <small>Трафик за месяц</small>
                        <strong>{formatTrafficValue(profileTrafficBytes(portal.usage, heroProfile.profile_id))}</strong>
                      </div>
                      <div className="tma-stat">
                        <small>Активность</small>
                        <strong>{formatDateTime(heroProfile.last_observed_at ?? heroProfile.updated_at)}</strong>
                      </div>
                    </div>
                    <p className="tma-hero__why">
                      <Icon name="sparkles" />
                      <span>{heroWhy}</span>
                    </p>
                    <div className="tma-hero__actions">
                      <Btn
                        variant="primary"
                        icon="key"
                        busy={secret.busy}
                        disabled={heroStatus ? !heroStatus.canConnect : false}
                        title={heroIssue?.message}
                        onClick={() => handleConnect(heroProfile)}
                      >
                        Подключиться
                      </Btn>
                      <button
                        className="btn btn--secondary btn--icon"
                        type="button"
                        aria-label={`Подробнее о ключе ${heroProfile.label || 'Профиль'}`}
                        onClick={() => setDetailsId(heroProfile.profile_id)}
                      >
                        <Icon name="qr" />
                      </button>
                    </div>
                  </div>
                </div>
              ) : (
                <div className="gold-frame tma-hero">
                  <div className="gold-frame__inner tma-hero__inner">
                    <div className="tma-hero__top">
                      <span className="eyebrow">Активное подключение</span>
                      <Badge tone="neutral" dot>
                        Нет активных ключей
                      </Badge>
                    </div>
                    <div>
                      <h2 className="tma-hero__title">Активных ключей пока нет</h2>
                      <p className="tma-hero__why">
                        <Icon name="sparkles" />
                        <span>Создайте первый ключ — он появится здесь и станет активным подключением.</span>
                      </p>
                    </div>
                    <div className="tma-hero__actions">
                      <Btn variant="primary" icon="plus" onClick={() => setCreateOpen(true)}>
                        Создать первый ключ
                      </Btn>
                    </div>
                  </div>
                </div>
              )}

              {(portal.availability?.protocols ?? []).some(
                (pa) => pa.cascade?.gate_state === 'known' && pa.cascade.available && pa.cascade.degraded,
              ) && (
                <NoticeBox tone="warning" title="1 Exit — резервный Exit недоступен" icon="alert">
                  Каскад работает в degraded-режиме: в пуле один здоровый Exit. Клиентские профили менять не нужно.
                </NoticeBox>
              )}

              <AwgReimportNotice profiles={activeProfiles} />
              <div>
                <p className="tma-block-title">
                  Мои ключи <span>{profiles.length}</span>
                </p>
                <div
                  ref={filterIndicator.groupRef}
                  className="segmented segmented--block tma-filter-seg has-sliding-indicator"
                  role="tablist"
                  aria-label="Фильтр ключей"
                >
                  <span ref={filterIndicator.indicatorRef} className="ui-indicator" aria-hidden="true" />
                  {(
                    [
                      ['all', 'Все', 'grid'],
                      ['active', 'Активные', 'circle-check'],
                      ['archive', 'Архив', 'archive'],
                    ] as const
                  ).map(([id, label, icon]) => (
                    <button
                      key={id}
                      className={`segmented__item${keyFilter === id ? ' is-active' : ''}`}
                      type="button"
                      role="tab"
                      aria-selected={keyFilter === id}
                      onClick={() => setKeyFilter(id)}
                    >
                      <Icon name={icon} className="icon--sm" />
                      {label}
                    </button>
                  ))}
                </div>

                <div className="tma-list" style={{ marginTop: 8 }}>
                  {visibleKeys.length === 0 ? (
                    <div className="empty">
                      <Icon name="key" />
                      <strong>{profiles.length === 0 ? 'Профилей пока нет' : 'Ключей в этом фильтре нет'}</strong>
                    </div>
                  ) : (
                    visibleKeys.map((p) => {
                      const sv = keyStatusViewFor(p, portal.availability);
                      const serverIssue = p.status === 'active' ? keyServerIssue(p, portal.availability) : null;
                      const tone =
                        sv.tone === 'success'
                          ? 'ok'
                          : sv.tone === 'info'
                            ? 'info'
                            : sv.tone === 'warning'
                              ? 'wait'
                              : sv.tone === 'danger'
                                ? 'danger'
                                : 'muted';
                      const beacon =
                        sv.tone === 'success'
                          ? 'beacon--green'
                          : sv.tone === 'info' || sv.tone === 'warning'
                            ? 'beacon--amber'
                            : sv.tone === 'danger'
                              ? 'beacon--red'
                              : 'beacon--muted';
                      const mode = profileCascadeMode(p);
                      const modeLabel = profileCascadeModeLabel(p);
                      const artServer =
                        p.route === 'cascade'
                          ? (activeExitFor(portal.availability, p)?.display_name ?? p.node.display_name)
                          : p.node.display_name;
                      return (
                        <div
                          key={p.profile_id}
                          className="tma-row tma-row--group"
                          data-testid={`profile-${p.profile_id}`}
                          data-status={serverIssue ? 'unavailable' : p.status}
                          data-key-server-issue={serverIssue?.code}
                          data-cascade-mode={mode ?? undefined}
                          data-server-art={serverArtSlug(artServer) ?? undefined}
                          style={serverArtStyle(artServer)}
                        >
                          <button
                            className="tma-row__hit"
                            type="button"
                            onClick={() => setDetailsId(p.profile_id)}
                          >
                            <span className="tma-row__icon" aria-hidden="true">
                              <Icon name={deviceIcon(p.label)} />
                              <span className="tma-row__country">
                                <CountryFlag code={p.country} variant="xs" />
                              </span>
                            </span>
                            <span className="tma-row__main">
                              <span className="tma-row__title">{p.label || 'Профиль'}</span>
                              <span className="tma-row__sub tma-row__sub--mono">{profileTechnicalName(p)}</span>
                              {modeLabel && <span className="tma-row__sub">Режим: {modeLabel}</span>}
                              {serverIssue && (
                                <span className="tma-row__sub tma-row__sub--danger">{serverIssue.message}</span>
                              )}
                            </span>
                            <span className="tma-row__trail">
                              <span className={`tma-status tma-status--${tone}`} title={serverIssue?.message}>
                                <span className={`beacon ${beacon}`} />
                                {sv.label}
                                <span className="sr-only">
                                  {' '}
                                  {serverIssue ? LEGACY_STATUS.unavailable : LEGACY_STATUS[p.status]}
                                </span>
                              </span>
                              <Icon name="chevron-right" />
                            </span>
                          </button>
                          <button
                            className="tma-row__qr"
                            type="button"
                            aria-label="QR и скачать"
                            title="QR и скачать"
                            onClick={() => setDetailsId(p.profile_id)}
                          >
                            <Icon name="qr" />
                          </button>
                        </div>
                      );
                    })
                  )}
                </div>
              </div>

              {keysMax !== null && (
                <div className="tma-limit">
                  <div className="tma-limit__head">
                    <span>Лимит «{user.role === 'admin' ? 'Администратор' : 'Стандарт'}»</span>
                    <strong>
                      {keysUsed} / {keysMax} ключей
                    </strong>
                  </div>
                  <Meter value={keysUsed} max={keysMax || 1} label="Использовано ключей из лимита" />
                  <p>Сверх лимита новый ключ создаётся черновиком и ждёт одобрения администратора.</p>
                </div>
              )}

              <div className="tma-note">
                <Icon name="shield-check" />
                <div>
                  <strong>Секреты не сохраняются в браузере.</strong> Конфигурация запрашивается заново при каждом
                  подключении и очищается при закрытии окна.
                </div>
              </div>
              <span className="sr-only">Активных ключей: {stream}</span>
            </section>
          )}

          {view === 'monitor' && (
            <section className="tma-view" data-view="monitor" data-title="Мониторинг" aria-labelledby="tma-mon-title">
              <div className="tma-title-row">
                <div className="tma-title-row__text">
                  <h1 id="tma-mon-title">Мониторинг</h1>
                  <p>Доступность серверов кластера и последние проверки.</p>
                </div>
                <button
                  className="btn btn--secondary btn--icon tma-title-row__action"
                  type="button"
                  aria-label="Обновить проверки"
                  onClick={() => {
                    void portal.reload();
                    showToast('Проверки обновлены', 'refresh');
                  }}
                >
                  <Icon name="refresh" />
                </button>
              </div>

              <div className="tma-aurora">
                <AuroraRoutes availability={portal.availability} surface="tma" compact />
              </div>

              <div className="tma-summary">
                <div className="tma-summary__head">
                  <span className="tma-summary__icon" aria-hidden="true">
                    <Icon name="server" />
                  </span>
                  <div className="tma-summary__text">
                    <strong>{healthy > 0 ? 'Связь стабильна' : 'Нет данных о связи'}</strong>
                    <span>Avari Keys · узлов: {nodes.length}</span>
                  </div>
                  <Badge tone={healthy > 0 && degraded === 0 ? 'success' : 'warning'} dot>
                    {healthy > 0 && degraded === 0 ? 'Онлайн' : degraded > 0 ? 'Частично' : 'Проверка'}
                  </Badge>
                </div>
                <div className="tma-summary__stats">
                  <div className="tma-mini-stat">
                    <strong>{healthy}</strong>
                    <span>Доступны</span>
                  </div>
                  <div className="tma-mini-stat">
                    <strong className="warning">{degraded}</strong>
                    <span>Частично</span>
                  </div>
                  <div className="tma-mini-stat">
                    <strong className="warning">{unknown}</strong>
                    <span>Проверка</span>
                  </div>
                  <div className="tma-mini-stat">
                    <strong className="danger">{unhealthy}</strong>
                    <span>Недоступны</span>
                  </div>
                </div>
                <div className="tma-summary__foot">
                  <span>
                    Обновлено {portal.availability ? formatDateTime(portal.availability.generated_at) : '—'}
                  </span>
                  <span className="chip">
                    {healthy} / {nodes.length} онлайн
                  </span>
                </div>
              </div>

              <AvailabilityChart />
              <div>
                <p className="tma-block-title">
                  Серверы <span>{nodes.length}</span>
                </p>
                <div className="tma-list" style={{ marginTop: 8 }}>
                  {nodes.length === 0 && (
                    <div className="empty">
                      <Icon name="server" />
                      <strong>Нет данных об узлах</strong>
                    </div>
                  )}
                  {nodes.map((node) => {
                    const status =
                      node.health === 'healthy'
                        ? { label: 'Доступен', tone: 'ok', beacon: 'beacon--green' }
                        : node.health === 'degraded'
                          ? { label: 'Частично доступен', tone: 'wait', beacon: 'beacon--amber' }
                          : node.health === 'unhealthy'
                            ? { label: 'Недоступен', tone: 'danger', beacon: 'beacon--red' }
                            : { label: 'Проверка', tone: 'wait', beacon: 'beacon--amber' };
                    return (
                      <button
                        key={node.node_id}
                        className="tma-row"
                        type="button"
                        data-server-art={serverArtSlug(node.display_name) ?? undefined}
                        style={serverArtStyle(node.display_name)}
                        onClick={() => setServerNodeId(node.node_id)}
                      >
                        <span className="tma-row__cc" aria-hidden="true">
                          <CountryFlag code={node.country} variant="lg" />
                        </span>
                        <span className="tma-row__main">
                          <span className="tma-row__title">{node.display_name}</span>
                          <span className="tma-row__sub">
                            {countryName(node.country)} · {node.roles.join(' и ')}
                          </span>
                        </span>
                        <span className="tma-row__trail">
                          <span className={`tma-status tma-status--${status.tone}`}>
                            <span className={`beacon ${status.beacon}`} />
                            {status.label}
                          </span>
                          <Icon name="chevron-right" />
                        </span>
                      </button>
                    );
                  })}
                </div>
              </div>

              <div className="tma-note">
                <Icon name="info" />
                <div>
                  <strong>Здесь только доступность ваших серверов.</strong> Полная диагностика и управление узлами
                  доступны в веб-админке.
                </div>
              </div>
            </section>
          )}

          {view === 'pay' && <TmaPayView user={user} />}
        </main>

        <nav className="tma-tabbar" aria-label="Основная навигация">
          <button
            className={`tma-tabbar__item${view === 'keys' ? ' is-active' : ''}`}
            type="button"
            aria-current={view === 'keys' ? 'page' : undefined}
            onClick={() => setView('keys')}
          >
            <Icon name="key" />
            <span>Ключи</span>
          </button>
          <button
            className={`tma-tabbar__item${view === 'monitor' ? ' is-active' : ''}`}
            type="button"
            aria-current={view === 'monitor' ? 'page' : undefined}
            onClick={() => setView('monitor')}
          >
            <Icon name="activity" />
            <span>Мониторинг</span>
          </button>
          <button
            className={`tma-tabbar__item${view === 'pay' ? ' is-active' : ''}`}
            type="button"
            aria-current={view === 'pay' ? 'page' : undefined}
            onClick={() => setView('pay')}
          >
            <Icon name="wallet" />
            <span>Оплата</span>
          </button>
          <button
            className={`tma-tabbar__item${profileOpen ? ' is-active' : ''}`}
            type="button"
            aria-haspopup="dialog"
            aria-expanded={profileOpen}
            onClick={() => setProfileOpen(true)}
          >
            <Icon name="user" />
            <span>Профиль</span>
          </button>
        </nav>
      </TmaFrame>

      <CreateKeySheet
        open={createOpen}
        onClose={() => {
          setCreateOpen(false);
          portal.resetCreateError();
        }}
        availability={portal.availability}
        profiles={profiles}
        quota={quota}
        onCreate={handleCreate}
        busy={portal.createBusy}
        error={portal.createError}
      />

      <TmaKeySheet
        profile={detailsProfile}
        availability={portal.availability}
        usage={portal.usage}
        onClose={() => {
          setDetailsId(null);
          secret.clear();
        }}
        onShowSecret={(p) => void secret.request(p)}
        onDownloadSecret={(p) => void handleTmaDownloadSecret(p)}
        onCopySecret={(p, link) => void handleTmaCopySecret(p, link)}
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
          variant="bottom"
        />
      )}

      <TmaServerSheet node={serverNode} onClose={() => setServerNodeId(null)} />
      <TmaProfileSheet
        open={profileOpen}
        onClose={() => setProfileOpen(false)}
        user={user}
        onLogout={handleLogout}
        onOpenMcp={() => {
          setProfileOpen(false);
          setMcpOpen(true);
        }}
      />
      <TmaMcpSheet open={mcpOpen} onClose={() => setMcpOpen(false)} />
    </>
  );
}

export type { MeResponse };
