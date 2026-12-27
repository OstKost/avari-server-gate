import { useEffect, useState, type ReactNode } from 'react';
import type { MeResponse, MyBillingResponse } from '../../api/types';
import { useAuth } from '../../auth/AuthContext';
import { Link } from '../../lib/router';
import { Btn, Icon, ThemeSwitch, showToast } from '../../ds/ui';
import { billingRoleLabel } from '../../lib/billing';
import markUrl from '../../ds/assets/avari-mark.svg';

export type LkView = 'keys' | 'agents' | 'architecture' | 'billing';

const VIEW_TITLES: Record<LkView, string> = {
  keys: 'Ключи',
  agents: 'AI-агенты',
  architecture: 'Архитектура',
  billing: 'Оплата',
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
  children: ReactNode;
}) {
  const { api } = useAuth();
  const [menuOpen, setMenuOpen] = useState(false);
  const [billing, setBilling] = useState<MyBillingResponse | null>(null);
  const isAdmin = user.role === 'admin';
  const tariff = isAdmin ? 'Администратор' : billingRoleLabel(billing?.billing_role);
  const symbol = billing?.symbol ?? 'Ł';
  const letter = avatarLetter(user.login);

  useEffect(() => {
    let cancelled = false;
    void api
      .getMyBilling()
      .then((next) => {
        if (!cancelled) setBilling(next);
      })
      .catch(() => {
        // Баланс в сайдбаре не критичен для работы кабинета.
      });
    return () => {
      cancelled = true;
    };
  }, [api]);

  const go = (next: LkView) => {
    onView(next);
    setMenuOpen(false);
  };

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
              <span className="brand__caption">Личный кабинет · v3.0</span>
            </span>
          </a>
        </div>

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
            <span>Архитектура</span>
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
          {isAdmin && (
            <Link to="/admin" className="lk-nav__item" onClick={() => setMenuOpen(false)}>
              <Icon name="shield" />
              <span>Админ-панель</span>
            </Link>
          )}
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
              {onRefresh && (
                <button
                  className="btn btn--icon btn--ghost btn--sm"
                  type="button"
                  aria-label="Обновить профили"
                  title="Обновить профили"
                  onClick={onRefresh}
                  disabled={refreshing}
                >
                  <Icon name="refresh" />
                </button>
              )}
              <span className="lk-api" title="Связь с сервером Avari Keys">
                <span className="lk-api__dot" aria-hidden="true" />
                <span>API · на связи</span>
              </span>
              <button
                className="btn btn--icon btn--ghost lk-bell"
                type="button"
                aria-label="Уведомления"
                onClick={() => showToast('Уведомления: API пока не отдаёт ленту событий — lorem ipsum 444444', 'bell')}
              >
                <Icon name="bell" />
                <span className="count" aria-hidden="true">
                  444
                </span>
              </button>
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
          <span>Архитектура</span>
        </button>
        <button
          className={`lk-tabbar__item${view === 'billing' ? ' is-active' : ''}`}
          type="button"
          onClick={() => go('billing')}
        >
          <Icon name="wallet" />
          <span>Оплата</span>
        </button>
        <button className="lk-tabbar__item" type="button" onClick={onOpenProfile}>
          <Icon name="user" />
          <span>Профиль</span>
        </button>
      </nav>
    </div>
  );
}
