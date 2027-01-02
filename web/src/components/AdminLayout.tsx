import { version as appVersion } from '../../package.json';
import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react';
import type {
  AdminNotificationsResponse,
  AdminUser,
  AuditEvent,
  Node as ApiNode,
  Operation,
  RegistrationRequest,
} from '../api/types';
import { useAuth } from '../auth/AuthContext';
import { Link, useRouter } from '../lib/router';
import { AppLayout } from './AppLayout';
import { AdminAreaLink, AdminAreaNav } from './AdminAreaNav';
import { useBodyClass } from '../hooks/useBodyClass';
import { useMediaQuery } from '../hooks/useMediaQuery';
import { shortId } from '../lib/format';
import {
  Badge,
  Btn,
  CountryFlag,
  Icon,
  NoticeBox,
  Sheet,
  Spinner,
  ThemeSwitch,
} from '../ds/ui';
import markUrl from '../ds/assets/avari-mark.svg';

interface NavItem {
  key: string;
  to: string;
  label: string;
  icon: string;
  matches: (path: string) => boolean;
}

interface SearchResults {
  users: AdminUser[];
  registrations: RegistrationRequest[];
  operations: Operation[];
  audit: AuditEvent[];
  nodes: ApiNode[];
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
    key: 'groups',
    to: '/admin/groups',
    label: 'Группы',
    icon: 'shield',
    matches: (p) => p === '/admin/groups',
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
  const { api, user, logout } = useAuth();
  const [menuOpen, setMenuOpen] = useState(false);
  const compact = useMediaQuery('(max-width: 1023px)');
  const [profileOpen, setProfileOpen] = useState(false);
  const letter = (user?.login?.[0] ?? 'A').toUpperCase();
  const [notifications, setNotifications] = useState<AdminNotificationsResponse | null>(null);
  const [notifOpen, setNotifOpen] = useState(false);
  const [notifLoading, setNotifLoading] = useState(false);
  const [notifError, setNotifError] = useState<unknown>(null);
  const notifRef = useRef<HTMLDivElement>(null);
  const [searchQuery, setSearchQuery] = useState('');
  const [searchResults, setSearchResults] = useState<SearchResults | null>(null);
  const [searchLoading, setSearchLoading] = useState(false);
  const [searchError, setSearchError] = useState<unknown>(null);
  const [searchOpen, setSearchOpen] = useState(false);
  const searchRef = useRef<HTMLDivElement>(null);

  const loadNotifications = useCallback(async () => {
    setNotifLoading(true);
    setNotifError(null);
    try {
      setNotifications(await api.getAdminNotifications());
    } catch (err) {
      setNotifError(err);
    } finally {
      setNotifLoading(false);
    }
  }, [api]);

  useEffect(() => {
    void loadNotifications();
  }, [loadNotifications, path]);

  useEffect(() => {
    const q = searchQuery.trim();
    if (q.length < 2) {
      setSearchResults(null);
      setSearchError(null);
      setSearchLoading(false);
      return;
    }
    let cancelled = false;
    const timer = window.setTimeout(async () => {
      setSearchLoading(true);
      setSearchError(null);
      try {
        const [users, registrations, operations, audit, nodes] = await Promise.all([
          api.adminListUsers({ q, limit: 5 }),
          api.adminListRegistrations({ q, limit: 5 }),
          api.adminListOperations({ q, limit: 5 }),
          api.adminListAudit({ q, limit: 5 }),
          api.adminListNodes({ q }),
        ]);
        if (cancelled) return;
        setSearchResults({
          users: users.items.slice(0, 5),
          registrations: registrations.items.slice(0, 5),
          operations: operations.items.slice(0, 5),
          audit: audit.items.slice(0, 5),
          nodes: nodes.items.slice(0, 5),
        });
        setSearchOpen(true);
      } catch (err) {
        if (!cancelled) {
          setSearchError(err);
          setSearchOpen(true);
        }
      } finally {
        if (!cancelled) setSearchLoading(false);
      }
    }, 250);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [api, searchQuery]);

  useEffect(() => {
    const onPointerDown = (event: PointerEvent) => {
      const target = event.target instanceof Node ? event.target : null;
      if (searchRef.current && target && !searchRef.current.contains(target)) setSearchOpen(false);
      if (notifRef.current && target && !notifRef.current.contains(target)) setNotifOpen(false);
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        setSearchOpen(false);
        setNotifOpen(false);
      }
    };
    document.addEventListener('pointerdown', onPointerDown);
    document.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('pointerdown', onPointerDown);
      document.removeEventListener('keydown', onKeyDown);
    };
  }, []);

  const go = (to: string) => {
    setMenuOpen(false);
    setSearchOpen(false);
    setNotifOpen(false);
    navigate(to);
  };

  const openNotification = (href: string) => {
    setNotifOpen(false);
    navigate(href);
  };

  const counters = notifications?.counters;
  const navCount = (key: string): number => {
    if (key === 'registrations') return counters?.pending_registrations ?? 0;
    if (key === 'operations') return counters?.pending_operations ?? 0;
    return 0;
  };
  const notifCount = notifications?.total ?? 0;
  const searchTotal = searchResults
    ? searchResults.users.length +
      searchResults.registrations.length +
      searchResults.operations.length +
      searchResults.audit.length +
      searchResults.nodes.length
    : 0;

  const handleLogout = () => {
    setProfileOpen(false);
    void logout().then(() => navigate('/login', { replace: true }));
  };

  const sidebar = (
    <>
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
          <span className="brand__caption">Администрирование · v{appVersion}</span>
        </span>
      </a>

      {user?.role === 'admin' && <AdminAreaNav current="admin" onNavigate={() => setMenuOpen(false)} />}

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
                {navCount(item.key) > 0 && <span className="count">{navCount(item.key)}</span>}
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
                {navCount(item.key) > 0 && <span className="chip">{navCount(item.key)}</span>}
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
        <button className="ad-me" type="button" onClick={() => {
          setMenuOpen(false);
          setProfileOpen(true);
        }} aria-label="Профиль администратора">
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
    </>
  );

  return (
    <div className="ad-app">
      {!compact && <aside className="ad-sidebar" aria-label="Навигация админ-панели">{sidebar}</aside>}
      <Sheet
        open={compact && menuOpen}
        onClose={() => setMenuOpen(false)}
        title="Навигация админ-панели"
        variant="left"
        className="ad-menu-sheet"
      >
        <div id="ad-sidebar">{sidebar}</div>
      </Sheet>

      <div className="ad-main">
        <header className="ad-topbar">
          <div className="ad-topbar__inner">
            <button
              className="btn btn--icon btn--ghost btn--sm ad-topbar__menu"
              type="button"
              aria-label="Открыть меню"
              aria-expanded={compact && menuOpen}
              aria-haspopup="dialog"
              aria-controls={menuOpen ? "ad-sidebar" : undefined}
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
              {user?.role === 'admin' && <AdminAreaLink current="admin" />}
              <div className="ad-search" role="search" ref={searchRef}>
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
                  value={searchQuery}
                  onChange={(e) => {
                    setSearchQuery(e.target.value);
                    setSearchOpen(e.target.value.trim().length >= 2);
                  }}
                  onFocus={() => {
                    if (searchQuery.trim().length >= 2) setSearchOpen(true);
                  }}
                  onKeyDown={(e) => {
                    if (e.key === 'Escape') {
                      setSearchOpen(false);
                      e.currentTarget.blur();
                    }
                  }}
                />
                {searchOpen && searchQuery.trim().length >= 2 && (
                  <div className="ad-search-panel" role="dialog" aria-label="Результаты поиска">
                    {searchLoading && (
                      <div className="ad-search-panel__state">
                        <Spinner label="Ищем…" />
                      </div>
                    )}
                    {!searchLoading && searchError !== null && (
                      <div className="ad-search-panel__state">Не удалось выполнить поиск. Попробуйте ещё раз.</div>
                    )}
                    {!searchLoading && searchError === null && searchResults && searchTotal === 0 && (
                      <div className="ad-search-panel__state">Ничего не найдено по запросу «{searchQuery.trim()}».</div>
                    )}
                    {!searchLoading && searchError === null && searchResults && searchTotal > 0 && (
                      <div className="ad-search-panel__groups">
                        {searchResults.users.length > 0 && (
                          <div className="ad-search-group">
                            <div className="ad-search-group__title">Пользователи</div>
                            {searchResults.users.map((u) => (
                              <button
                                key={u.user_id}
                                type="button"
                                className="ad-search-result"
                                onClick={() => go(`/admin/users?q=${encodeURIComponent(u.login)}`)}
                              >
                                <strong>{u.login}</strong>
                                <span>{u.role} · {u.status}</span>
                              </button>
                            ))}
                          </div>
                        )}
                        {searchResults.registrations.length > 0 && (
                          <div className="ad-search-group">
                            <div className="ad-search-group__title">Заявки</div>
                            {searchResults.registrations.map((r) => (
                              <button
                                key={r.registration_id}
                                type="button"
                                className="ad-search-result"
                                onClick={() => go(`/admin/registrations?q=${encodeURIComponent(r.login)}`)}
                              >
                                <strong>{r.login}</strong>
                                <span>{r.status}{r.note ? ` · ${r.note}` : ''}</span>
                              </button>
                            ))}
                          </div>
                        )}
                        {searchResults.operations.length > 0 && (
                          <div className="ad-search-group">
                            <div className="ad-search-group__title">Операции</div>
                            {searchResults.operations.map((op) => (
                              <button
                                key={op.operation_id}
                                type="button"
                                className="ad-search-result"
                                onClick={() => go(`/admin/operations?q=${encodeURIComponent(op.operation_id)}`)}
                              >
                                <strong>{shortId(op.operation_id, 10)} · {op.type}</strong>
                                <span>{op.status}</span>
                              </button>
                            ))}
                          </div>
                        )}
                        {searchResults.audit.length > 0 && (
                          <div className="ad-search-group">
                            <div className="ad-search-group__title">Аудит</div>
                            {searchResults.audit.map((e) => (
                              <button
                                key={e.audit_id}
                                type="button"
                                className="ad-search-result"
                                onClick={() => go(`/admin/audit?q=${encodeURIComponent(e.action)}`)}
                              >
                                <strong>{e.action}</strong>
                                <span>{e.actor.login ?? shortId(e.actor.user_id)} · {e.target.type}:{e.target.id}</span>
                              </button>
                            ))}
                          </div>
                        )}
                        {searchResults.nodes.length > 0 && (
                          <div className="ad-search-group">
                            <div className="ad-search-group__title">Узлы</div>
                            {searchResults.nodes.map((n) => (
                              <button
                                key={n.node_id}
                                type="button"
                                className="ad-search-result"
                                onClick={() => go('/admin/nodes')}
                              >
                                <strong>{n.display_name}</strong>
                                <span>{n.country} · {n.slug}</span>
                              </button>
                            ))}
                          </div>
                        )}
                      </div>
                    )}
                  </div>
                )}
              </div>
              <div className="ad-notif" ref={notifRef}>
                <button
                  className="btn btn--icon btn--ghost ad-icon-btn"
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
                  <div className="ad-notif-panel" role="dialog" aria-label="Уведомления">
                    <div className="ad-notif-panel__head">
                      <strong>Уведомления</strong>
                      <button type="button" className="ad-notif-panel__refresh" onClick={() => void loadNotifications()} aria-label="Обновить уведомления">
                        <Icon name="refresh" className="icon--sm" />
                      </button>
                    </div>
                    {notifLoading && !notifications ? (
                      <div className="ad-notif-panel__state">Загружаем…</div>
                    ) : notifError !== null && !notifications ? (
                      <div className="ad-notif-panel__state">Не удалось загрузить уведомления.</div>
                    ) : !notifications || notifications.items.length === 0 ? (
                      <div className="ad-notif-panel__state">Нет новых уведомлений.</div>
                    ) : (
                      <div className="ad-notif-panel__list">
                        {notifications.items.map((item) => (
                          <button
                            key={item.id}
                            type="button"
                            className={`ad-notif-item ad-notif-item--${item.tone}`}
                            onClick={() => openNotification(item.href)}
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
