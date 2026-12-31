import { version as appVersion } from '../../../package.json';
import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react';
import type { MeResponse, MyBillingResponse, NotificationItem, NotificationListResponse } from '../../api/types';
import { errorMessage } from '../../api/errors';
import { useAuth } from '../../auth/AuthContext';
import { useRouter } from '../../lib/router';
import { AdminAreaLink, AdminAreaNav } from '../AdminAreaNav';
import { SnowfallToggle } from '../Snowfall';
import { Btn, Icon, ThemeSwitch } from '../../ds/ui';
import { billingRoleLabel } from '../../lib/billing';
import markUrl from '../../ds/assets/avari-mark.svg';

export type LkView = 'keys' | 'agents' | 'architecture' | 'billing' | 'security';

const VIEW_TITLES: Record<LkView, string> = {
  keys: 'Ключи',
  agents: 'AI-агенты',
  architecture: 'Маршруты',
  billing: 'Оплата',
  security: 'Безопасность',
};

function avatarLetter(login: string): string {
  return (login.trim()[0] ?? 'A').toUpperCase();
}

export function LkShell({
  view,
  onView,
  user,
  keysCount,
  onOpenProfile,
  onLogout,
  refreshing,
  onRefresh,
  apiError,
  billing: billingProp,
  children,
}: {
  view: LkView;
  onView: (view: LkView) => void;
  user: MeResponse;
  keysCount?: number;
  onOpenProfile: () => void;
  onLogout: () => void;
  refreshing?: boolean;
  onRefresh?: () => void;
  apiError?: unknown;
  /** Внешний биллинг (например, из usePortal), чтобы не запрашивать /v1/me/billing дважды. */
  billing?: MyBillingResponse | null;
  children: ReactNode;
}) {
  const { api } = useAuth();
  const { navigate } = useRouter();
  const [menuOpen, setMenuOpen] = useState(false);
  const [internalBilling, setInternalBilling] = useState<MyBillingResponse | null>(null);
  const billing = billingProp !== undefined ? billingProp : internalBilling;
  const [notifications, setNotifications] = useState<NotificationListResponse | null>(null);
  const [notifOpen, setNotifOpen] = useState(false);
  const [notifLoading, setNotifLoading] = useState(false);
  const [notifError, setNotifError] = useState<unknown>(null);
  const notifRef = useRef<HTMLDivElement>(null);
  const isAdmin = user.role === 'admin';
  const tariff = isAdmin ? 'Администратор' : billingRoleLabel(billing?.billing_role);
  const symbol = billing?.symbol ?? 'Ł';
  const letter = avatarLetter(user.login);

  useEffect(() => {
    if (billingProp !== undefined) return;
    let cancelled = false;
    void api
      .getMyBilling()
      .then((next) => {
        if (!cancelled) setInternalBilling(next);
      })
      .catch(() => {
        // Баланс в сайдбаре не критичен для работы кабинета.
      });
    return () => {
      cancelled = true;
    };
  }, [api, billingProp]);

  const loadNotifications = useCallback(async () => {
    setNotifLoading(true);
    setNotifError(null);
    try {
      setNotifications(await api.getMyNotifications());
    } catch (err) {
      setNotifError(err);
    } finally {
      setNotifLoading(false);
    }
  }, [api]);

  useEffect(() => {
    void loadNotifications();
  }, [loadNotifications]);

  useEffect(() => {
    if (!notifOpen) return;
    const onPointerDown = (event: PointerEvent) => {
      const target = event.target instanceof Node ? event.target : null;
      if (notifRef.current && target && !notifRef.current.contains(target)) setNotifOpen(false);
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') setNotifOpen(false);
    };
    document.addEventListener('pointerdown', onPointerDown);
    document.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('pointerdown', onPointerDown);
      document.removeEventListener('keydown', onKeyDown);
    };
  }, [notifOpen]);

  const go = (next: LkView) => {
    onView(next);
    setMenuOpen(false);
  };

  const openNotification = (item: NotificationItem) => {
    setNotifOpen(false);
    const hashIndex = item.href.indexOf('#');
    if (item.href.startsWith('/app#') && hashIndex >= 0) {
      const target = item.href.slice(hashIndex + 1);
      if (target === 'keys' || target === 'architecture' || target === 'billing') {
        onView(target);
        return;
      }
    }
    navigate(item.href);
  };

  const notifCount = notifications?.total ?? 0;
  const apiErrorText = apiError ? errorMessage(apiError) : null;

  return (
    <div className="lk-app">
      <div className="ambient" aria-hidden="true">
        <span className="ambient__orb" />
      </div>
      <div
        className={`lk-sidebar-scrim${menuOpen ? ' is-open' : ''}`}
        onClick={() => setMenuOpen(false)}
        aria-hidden="true"
      />
      <aside
        className={`lk-sidebar${menuOpen ? ' is-open' : ''}`}
        aria-label="Навигация личного кабинета"
      >
        <div className="lk-sidebar__top">
          <a
            className="brand"
            href="#keys"
            onClick={(e) => {
              e.preventDefault();
              go('keys');
            }}
            aria-label="Avari Keys — личный кабинет"
          >
            <img className="brand__mark" src={markUrl} alt="" />
            <span className="brand__text">
              <span className="brand__name">
                Avari<span className="brand__accent">.Keys</span>
              </span>
              <span className="brand__caption">Личный кабинет · v{appVersion}</span>
            </span>
          </a>
        </div>

        {isAdmin && <AdminAreaNav current="cabinet" onNavigate={() => setMenuOpen(false)} />}

        <div className="lk-profile">
          <span className="avatar" aria-hidden="true">
            {letter}
          </span>
          <div className="lk-profile__info">
            <div className="lk-profile__name" title={user.login}>
              {user.login}
            </div>
            <div className="lk-profile__meta">
              <span className="lk-profile__handle" title={`@${user.login}`}>
                @{user.login}
              </span>
              <span className="badge badge--gold">{tariff}</span>
            </div>
          </div>
        </div>

        <nav className="lk-nav" aria-label="Разделы кабинета">
          <button
            className={`lk-nav__item${view === 'keys' ? ' is-active' : ''}`}
            type="button"
            aria-current={view === 'keys' ? 'page' : undefined}
            onClick={() => go('keys')}
          >
            <Icon name="key" />
            <span>Мои ключи</span>
            {keysCount !== undefined && <span className="count count--soft">{keysCount}</span>}
          </button>
          <button
            className={`lk-nav__item${view === 'agents' ? ' is-active' : ''}`}
            type="button"
            aria-current={view === 'agents' ? 'page' : undefined}
            onClick={() => go('agents')}
          >
            <Icon name="sparkles" />
            <span>AI-агенты</span>
          </button>
          <button
            className={`lk-nav__item${view === 'architecture' ? ' is-active' : ''}`}
            type="button"
            aria-current={view === 'architecture' ? 'page' : undefined}
            onClick={() => go('architecture')}
          >
            <Icon name="route" />
            <span>Маршруты</span>
          </button>
          <button
            className={`lk-nav__item${view === 'billing' ? ' is-active' : ''}`}
            type="button"
            aria-current={view === 'billing' ? 'page' : undefined}
            onClick={() => go('billing')}
          >
            <Icon name="wallet" />
            <span>Оплата</span>
          </button>
        </nav>

        <div className="lk-sidebar__balance">
          <span className="lk-sidebar__balance-label">Текущий баланс</span>
          <span className="lk-sidebar__balance-value" data-testid="sidebar-balance">
            {billing ? billing.balance_lmt : '—'} <span className="cur">{symbol}</span>
          </span>
          <span className="lk-sidebar__balance-meta">
            Тариф «{tariff}»
            {billing?.plan ? ` · ${billing.plan.daily_amount_lmt} ${symbol}/день` : ''}
          </span>
          <Btn variant="secondary" size="sm" onClick={() => go('billing')}>
            Перейти к оплате
          </Btn>
        </div>

        <div className="lk-sidebar__footer">
          <ThemeSwitch block />
          <Btn variant="ghost" size="sm" block icon="sliders" onClick={onOpenProfile}>
            Профиль и безопасность
          </Btn>
        </div>
      </aside>

      <div className="lk-shell">
        <header className="lk-topbar">
          <div className="lk-topbar__inner">
            <div className="lk-topbar__left">
              <button
                className="btn btn--icon btn--ghost btn--sm lk-topbar__menu"
                type="button"
                aria-label="Открыть меню"
                aria-expanded={menuOpen}
                onClick={() => setMenuOpen((v) => !v)}
              >
                <Icon name="menu" />
              </button>
              <a
                className="brand brand--sm lk-brand-mobile"
                href="#keys"
                onClick={(e) => {
                  e.preventDefault();
                  go('keys');
                }}
                aria-label="Avari Keys — личный кабинет"
              >
                <img className="brand__mark" src={markUrl} alt="" />
                <span className="brand__text">
                  <span className="brand__name">
                    Avari<span className="brand__accent">.Keys</span>
                  </span>
                  <span className="brand__caption">Личный кабинет</span>
                </span>
              </a>
              <div className="lk-breadcrumb" aria-label="Текущий раздел">
                <span>Личный кабинет</span>
                <span className="lk-breadcrumb__slash" aria-hidden="true">
                  /
                </span>
                <strong>{VIEW_TITLES[view]}</strong>
              </div>
            </div>
            <div className="lk-topbar__right">
              {isAdmin && <AdminAreaLink current="cabinet" />}
              {apiErrorText && (
                <span className="lk-api lk-api--error" role="status" title={apiErrorText}>
                  <Icon name="alert" className="icon--sm" />
                  <span>API недоступен</span>
                </span>
              )}
              {onRefresh && (
                <button
                  className="btn btn--icon btn--ghost lk-refresh"
                  type="button"
                  aria-label="Обновить профили"
                  title="Обновить профили"
                  onClick={onRefresh}
                  disabled={refreshing}
                >
                  <Icon name="refresh" />
                </button>
              )}
              <SnowfallToggle className="lk-snow-toggle" />
              <div className="lk-notif" ref={notifRef}>
                <button
                  className="btn btn--icon btn--ghost lk-bell"
                  type="button"
                  aria-label={notifCount > 0 ? `Уведомления: ${notifCount}` : 'Уведомления'}
                  aria-expanded={notifOpen}
                  onClick={() => {
                    const next = !notifOpen;
                    setNotifOpen(next);
                    if (next) void loadNotifications();
                  }}
                >
                  <Icon name="bell" />
                  {notifCount > 0 && (
                    <span className="count" aria-hidden="true">
                      {notifCount}
                    </span>
                  )}
                </button>
                {notifOpen && (
                  <div className="lk-notif-panel" role="dialog" aria-label="Уведомления">
                    <div className="lk-notif-panel__head">
                      <strong>Уведомления</strong>
                      <button
                        type="button"
                        className="lk-notif-panel__refresh"
                        onClick={() => void loadNotifications()}
                        aria-label="Обновить уведомления"
                      >
                        <Icon name="refresh" className="icon--sm" />
                      </button>
                    </div>
                    {notifLoading && !notifications ? (
                      <div className="lk-notif-panel__state">Загружаем…</div>
                    ) : notifError !== null && !notifications ? (
                      <div className="lk-notif-panel__state">Не удалось загрузить уведомления.</div>
                    ) : !notifications || notifications.items.length === 0 ? (
                      <div className="lk-notif-panel__state">Нет новых уведомлений.</div>
                    ) : (
                      <div className="lk-notif-panel__list">
                        {notifications.items.map((item) => (
                          <button
                            key={item.id}
                            type="button"
                            className={`lk-notif-item lk-notif-item--${item.tone}`}
                            onClick={() => openNotification(item)}
                          >
                            <strong>{item.title}</strong>
                            <span>{item.body}</span>
                          </button>
                        ))}
                      </div>
                    )}
                  </div>
                )}
              </div>
              <Btn variant="ghost" size="sm" icon="logout" onClick={onLogout} className="lk-topbar__logout">
                Выйти
              </Btn>
              <button className="lk-avatar-btn" type="button" onClick={onOpenProfile} aria-label="Профиль и безопасность">
                <span className="avatar" aria-hidden="true">
                  {letter}
                </span>
              </button>
            </div>
          </div>
        </header>

        <main className="lk-content" id="lk-main">
          {children}
        </main>
      </div>

      <nav className="lk-tabbar" aria-label="Основная навигация">
        <button
          className={`lk-tabbar__item${view === 'keys' ? ' is-active' : ''}`}
          type="button"
          onClick={() => go('keys')}
        >
          <Icon name="key" />
          <span>Ключи</span>
        </button>
        <button
          className={`lk-tabbar__item${view === 'agents' ? ' is-active' : ''}`}
          type="button"
          onClick={() => go('agents')}
        >
          <Icon name="sparkles" />
          <span>AI-агенты</span>
        </button>
        <button
          className={`lk-tabbar__item${view === 'architecture' ? ' is-active' : ''}`}
          type="button"
          onClick={() => go('architecture')}
        >
          <Icon name="route" />
          <span>Маршруты</span>
        </button>
        <button
          className={`lk-tabbar__item${view === 'billing' ? ' is-active' : ''}`}
          type="button"
          onClick={() => go('billing')}
        >
          <Icon name="wallet" />
          <span>Оплата</span>
        </button>
        <button className={`lk-tabbar__item${view === 'security' ? ' is-active' : ''}`} type="button"
          aria-current={view === 'security' ? 'page' : undefined} onClick={onOpenProfile}>
          <Icon name="user" />
          <span>Профиль</span>
        </button>
      </nav>
    </div>
  );
}
