import { useState, type ReactNode } from 'react';
import { useAuth } from '../auth/AuthContext';
import { Link, useRouter } from '../lib/router';
import { AppLayout } from './AppLayout';
import { useBodyClass } from '../hooks/useBodyClass';
import {
  Badge,
  Btn,
  CountryFlag,
  Icon,
  NoticeBox,
  Sheet,
  ThemeSwitch,
  showToast,
} from '../ds/ui';
import markUrl from '../ds/assets/avari-mark.svg';

interface NavItem {
  key: string;
  to: string;
  label: string;
  icon: string;
  count?: string;
  matches: (path: string) => boolean;
}

const CONTOUR_NAV: NavItem[] = [
  {
    key: 'monitoring',
    to: '/admin/monitoring',
    label: 'Мониторинг',
    icon: 'activity',
    matches: (p) => p === '/admin' || p === '/admin/monitoring',
  },
  {
    key: 'pult',
    to: '/admin/pult',
    label: 'Пульт',
    icon: 'route',
    matches: (p) => p === '/admin/pult',
  },
  {
    key: 'registrations',
    to: '/admin/registrations',
    label: 'Заявки',
    icon: 'inbox',
    count: '444444',
    matches: (p) => p === '/admin/registrations',
  },
  {
    key: 'users',
    to: '/admin/users',
    label: 'Пользователи',
    icon: 'users',
    matches: (p) => p === '/admin/users',
  },
  {
    key: 'billing',
    to: '/admin/billing',
    label: 'Биллинг',
    icon: 'card',
    matches: (p) => p === '/admin/billing',
  },
  {
    key: 'mcp',
    to: '/admin/mcp',
    label: 'MCP-агенты',
    icon: 'sparkles',
    matches: (p) => p === '/admin/mcp',
  },
  {
    key: 'infra',
    to: '/admin/cascades',
    label: 'Узлы и каскады',
    icon: 'server',
    matches: (p) => p === '/admin/nodes' || p === '/admin/cascades',
  },
];

const SERVICE_NAV: NavItem[] = [
  {
    key: 'operations',
    to: '/admin/operations',
    label: 'Операции',
    icon: 'terminal',
    count: '444444',
    matches: (p) => p === '/admin/operations',
  },
  {
    key: 'audit',
    to: '/admin/audit',
    label: 'Аудит',
    icon: 'file',
    matches: (p) => p === '/admin/audit',
  },
];

export function AdminLayout({
  title,
  description,
  eyebrow,
  actions,
  children,
  srHeading,
}: {
  title: string;
  description?: string;
  eyebrow?: string;
  actions?: ReactNode;
  children: ReactNode;
  srHeading?: string;
}) {
  useBodyClass('ad-body');
  const { path, navigate } = useRouter();
  const { user, logout } = useAuth();
  const [menuOpen, setMenuOpen] = useState(false);
  const [profileOpen, setProfileOpen] = useState(false);
  const letter = (user?.login?.[0] ?? 'A').toUpperCase();

  const go = (to: string) => {
    setMenuOpen(false);
    navigate(to);
  };

  const handleLogout = () => {
    setProfileOpen(false);
    void logout().then(() => navigate('/login', { replace: true }));
  };

  return (
    <div className="ad-app">
      <div
        className={`ad-sidebar-scrim${menuOpen ? ' is-open' : ''}`}
        onClick={() => setMenuOpen(false)}
        aria-hidden="true"
      />
      <aside className={`ad-sidebar${menuOpen ? ' is-open' : ''}`} id="ad-sidebar" aria-label="Навигация админ-панели">
        <a
          className="brand ad-sidebar__brand"
          href="/admin/monitoring"
          onClick={(e) => {
            e.preventDefault();
            go('/admin/monitoring');
          }}
          aria-label="Avari Keys — админ-панель"
        >
          <img className="brand__mark" src={markUrl} alt="" />
          <span className="brand__text">
            <span className="brand__name">
              Avari<span className="brand__accent">.Keys</span>
            </span>
            <span className="brand__caption">Администрирование · v3.3.0</span>
          </span>
        </a>

        <div className="ad-group">
          <p className="ad-group__label">Контур</p>
          <nav className="ad-nav" aria-label="Разделы админ-панели">
            {CONTOUR_NAV.map((item) => {
              const active = item.matches(path);
              return (
                <a
                  key={item.key}
                  className={`ad-nav__item${active ? ' is-active' : ''}`}
                  href={item.to}
                  aria-label={item.label}
                  aria-current={active ? 'page' : undefined}
                  onClick={(e) => {
                    e.preventDefault();
                    go(item.to);
                  }}
                >
                  <Icon name={item.icon} />
                  <span>{item.label}</span>
                  {item.count && <span className="count">{item.count}</span>}
                </a>
              );
            })}
          </nav>
        </div>

        <div className="ad-group">
          <p className="ad-group__label">Служебное</p>
          <nav className="ad-nav" aria-label="Служебные разделы">
            {SERVICE_NAV.map((item) => {
              const active = item.matches(path);
              return (
                <a
                  key={item.key}
                  className={`ad-nav__item${active ? ' is-active' : ''}`}
                  href={item.to}
                  aria-label={item.label}
                  aria-current={active ? 'page' : undefined}
                  onClick={(e) => {
                    e.preventDefault();
                    go(item.to);
                  }}
                >
                  <Icon name={item.icon} />
                  <span>{item.label}</span>
                  {item.count && <span className="chip">{item.count}</span>}
                </a>
              );
            })}
          </nav>
        </div>

        <div className="ad-sidebar__spacer" />

        <div className="ad-sidebar__note">
          <strong>Изменения — через outbox</strong>
          Критические действия требуют свежий step-up и создают запись в аудите. Секреты не логируются.
        </div>

        <div className="ad-sidebar__footer">
          <ThemeSwitch block />
          <button className="ad-me" type="button" onClick={() => setProfileOpen(true)} aria-label="Профиль администратора">
            <span className="avatar avatar--sm" aria-hidden="true">
              {letter}
            </span>
            <span className="ad-me__text">
              <strong>{user?.login ?? 'admin'}</strong>
              <span>{user?.role ?? 'admin'} · root</span>
            </span>
            <Icon name="sliders" />
          </button>
        </div>
      </aside>

      <div className="ad-main">
        <header className="ad-topbar">
          <div className="ad-topbar__inner">
            <button
              className="btn btn--icon btn--ghost btn--sm ad-topbar__menu"
              type="button"
              aria-label="Открыть меню"
              aria-expanded={menuOpen}
              aria-controls="ad-sidebar"
              onClick={() => setMenuOpen((v) => !v)}
            >
              <Icon name="menu" />
            </button>
            <div className="ad-breadcrumb" aria-label="Текущий раздел">
              <span>Админка</span>
              <span className="ad-crumb-slash" aria-hidden="true">
                /
              </span>
              <strong>{title}</strong>
            </div>
            <div className="ad-topbar__spacer" />
            <div className="ad-topbar__actions">
              <div className="ad-api" title="Активный API-узел и состояние связи">
                <span className="ad-api__dot" aria-hidden="true" />
                <span className="ad-api__status">API · Avari Server Gate · стабильно</span>
              </div>
              <div className="ad-search" role="search">
                <Icon name="search" />
                <label className="sr-only" htmlFor="ad-global-search">
                  Поиск по кластеру
                </label>
                <input
                  className="input"
                  id="ad-global-search"
                  type="search"
                  placeholder="Поиск по кластеру"
                  autoComplete="off"
                  onKeyDown={(e) => {
                    if (e.key === 'Enter') {
                      showToast('Глобальный поиск по кластеру: lorem ipsum 444444 (API поиска не реализован)', 'search');
                    }
                  }}
                />
              </div>
              <button
                className="btn btn--icon btn--ghost ad-icon-btn"
                type="button"
                aria-label="Уведомления: 444444"
                onClick={() => showToast('Уведомления: lorem ipsum 444444 (API ленты уведомлений нет)', 'bell')}
              >
                <Icon name="bell" />
                <span className="count" aria-hidden="true">
                  444
                </span>
              </button>
              <button className="ad-admin-btn" type="button" onClick={() => setProfileOpen(true)} aria-label="Профиль администратора">
                <span className="avatar" aria-hidden="true">
                  {letter}
                </span>
                <span className="ad-admin-btn__name" aria-hidden="true">
                  {user?.login ?? 'admin'}
                </span>
              </button>
            </div>
          </div>
        </header>

        <main className="ad-content" id="ad-main">
          <div className="ad-view">
            <header className="ad-page-head">
              <div>
                <p className="eyebrow">{eyebrow ?? 'Админка / Контур'}</p>
                <h1>{title}</h1>
                {srHeading && <h2 className="sr-only">{srHeading}</h2>}
                {description && <p>{description}</p>}
              </div>
              {actions && <div className="ad-page-head__actions">{actions}</div>}
            </header>
            {children}
          </div>
        </main>
      </div>

      <Sheet
        open={profileOpen}
        onClose={() => setProfileOpen(false)}
        title="Администратор"
        eyebrow="Аккаунт"
        subtitle="Сессия, тема оформления и переходы между контурами."
        variant="right"
        footer={
          <>
            <Btn variant="danger" icon="logout" onClick={handleLogout}>
              Выйти
            </Btn>
            <span className="spacer" />
            <Btn variant="primary" onClick={() => setProfileOpen(false)}>
              Готово
            </Btn>
          </>
        }
      >
        <div className="ad-profile-card">
          <span className="avatar avatar--lg" aria-hidden="true">
            {letter}
          </span>
          <div className="ad-profile-card__text">
            <div className="ad-profile-card__name">{user?.login ?? 'admin'}</div>
            <div className="row" style={{ gap: 6, marginTop: 5, flexWrap: 'wrap' }}>
              <span className="mono xs muted">{user?.login ?? 'admin'}@avari</span>
              <Badge tone="gold">{user?.role ?? 'admin'}</Badge>
            </div>
          </div>
        </div>
        <div className="ad-setting-list">
          <div className="ad-setting-row">
            <span className="ad-setting-row__icon" aria-hidden="true">
              <Icon name="server" />
            </span>
            <div className="ad-setting-row__text">
              <strong>Активный API-узел</strong>
              <span>API · Avari Server Gate · связь стабильна</span>
            </div>
            <Badge tone="success">online</Badge>
          </div>
          <div className="ad-setting-row">
            <span className="ad-setting-row__icon" aria-hidden="true">
              <Icon name="shield-check" />
            </span>
            <div className="ad-setting-row__text">
              <strong>Step-up подтверждение</strong>
              <span>Требуется для критических действий</span>
            </div>
            <Badge tone="success">активно</Badge>
          </div>
          <div className="ad-setting-row">
            <span className="ad-setting-row__icon" aria-hidden="true">
              <Icon name="clock" />
            </span>
            <div className="ad-setting-row__text">
              <strong>Сессия</strong>
              <span>Access JWT в памяти · refresh в HttpOnly cookie</span>
            </div>
          </div>
        </div>
        <div>
          <p className="eyebrow" style={{ marginBottom: 8 }}>
            Тема оформления
          </p>
          <ThemeSwitch block />
        </div>
        <Link to="/app" className="btn btn--secondary btn--block" onClick={() => setProfileOpen(false)}>
          <Icon name="user" className="icon--sm" />
          Открыть личный кабинет
        </Link>
        <NoticeBox tone="gold" icon="shield-check">
          Админ-контур и личный кабинет разделены. Пользователь с ролью <code>user</code> не видит админ-разделы и не
          отправляет запросы к <code>/admin/*</code>.
        </NoticeBox>
      </Sheet>
    </div>
  );
}

export function ForbiddenPage() {
  return (
    <AppLayout>
      <div className="page-narrow">
        <div className="card">
          <p className="eyebrow">403 · ADMIN_ONLY</p>
          <h1>403 · Доступ запрещён</h1>
          <p className="muted">
            Административные разделы доступны только пользователям с ролью <code>admin</code>. Ваша учётная запись
            не имеет прав на просмотр этой страницы; запрос к API также вернёт <code>403 ADMIN_ONLY</code>.
          </p>
          <div className="form-actions">
            <Link to="/app" className="btn btn--primary">
              Вернуться в кабинет
            </Link>
          </div>
        </div>
      </div>
    </AppLayout>
  );
}

export { CountryFlag };
