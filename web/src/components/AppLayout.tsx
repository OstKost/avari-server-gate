import type { ReactNode } from 'react';
import { useAuth } from '../auth/AuthContext';
import { Link, useRouter } from '../lib/router';
import { siteHost } from '../lib/publicUrls';
import { Badge } from './ui';
import { SnowfallToggle } from './Snowfall';
import { ThemeSwitch } from '../ds/ui';
import markUrl from '../ds/assets/avari-mark.svg';

export function AppLayout({ children, active }: { children: ReactNode; active?: 'profiles' | 'security' | 'agents' | 'admin' | null }) {
  const { user, status, logout } = useAuth();
  const { navigate } = useRouter();
  return (
    <div className="auth-shell">
      <div className="ambient" aria-hidden="true">
        <span className="ambient__orb" />
      </div>
      <header className="auth-header">
        <Link to={user ? (user.status === 'active' ? '/app' : '/start') : '/start'} className="brand">
          <img className="brand__mark" src={markUrl} alt="" />
          <span className="brand__text">
            <span className="brand__name">
              Avari<span className="brand__accent">.Keys</span>
            </span>
            <span className="brand__caption">Avari Server Gate</span>
          </span>
        </Link>
        {status === 'authenticated' && user && (
          <nav className="main-nav row row--wrap" aria-label="Основная навигация">
            {user.status === 'active' && (
              <>
                <Link to="/app" className={active === 'profiles' ? 'btn btn--secondary btn--sm' : 'btn btn--ghost btn--sm'}>
                  Профили
                </Link>
                <Link to="/app/security" className={active === 'security' ? 'btn btn--secondary btn--sm' : 'btn btn--ghost btn--sm'}>
                  Безопасность
                </Link>
                <Link to="/app/agents" className={active === 'agents' ? 'btn btn--secondary btn--sm' : 'btn btn--ghost btn--sm'}>
                  AI-агенты
                </Link>
              </>
            )}
            {user.role === 'admin' && (
              <Link to="/admin" className={active === 'admin' ? 'btn btn--secondary btn--sm' : 'btn btn--ghost btn--sm'}>
                Админ-панель
              </Link>
            )}
          </nav>
        )}
        <div className="auth-header__actions">
          <SnowfallToggle className="auth-snow-toggle" />
          {status === 'authenticated' && user ? (
            <>
              <span className="row" style={{ gap: 6 }}>
                <span className="small">{user.login}</span>
                <Badge tone={user.role === 'admin' ? 'info' : 'neutral'}>{user.role === 'admin' ? 'admin' : 'user'}</Badge>
              </span>
              <button
                type="button"
                className="btn btn--ghost btn--sm"
                onClick={() => {
                  void logout().then(() => navigate('/login', { replace: true }));
                }}
              >
                Выйти
              </button>
            </>
          ) : (
            <Link to="/login" className="btn btn--secondary btn--sm">
              Войти
            </Link>
          )}
        </div>
      </header>
      <main className="auth-main">{children}</main>
      <footer className="auth-footer">
        <span>Avari Keys · Avari Server Gate</span>
        <ThemeSwitch />
        <span>{siteHost()} · секреты не хранятся в браузере</span>
      </footer>
    </div>
  );
}
