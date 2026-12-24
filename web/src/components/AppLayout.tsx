import type { ReactNode } from 'react';
import { useAuth } from '../auth/AuthContext';
import { Link, useRouter } from '../lib/router';
import { Badge, Button } from './ui';

export function AppLayout({ children, active }: { children: ReactNode; active?: 'profiles' | 'security' | 'admin' | null }) {
  const { user, status, logout } = useAuth();
  const { navigate } = useRouter();
  return (
    <div className="app-shell">
      <header className="app-header">
        <div className="app-header-inner">
          <Link to={user ? (user.status === 'active' ? '/app' : '/start') : '/start'} className="brand">
            <span className="brand-mark" aria-hidden="true">
              A
            </span>
            <span>
              Avari <span className="muted">Control Plane</span>
            </span>
          </Link>
          {status === 'authenticated' && user && (
            <nav className="main-nav" aria-label="Основная навигация">
              {user.status === 'active' && (
                <>
                  <Link to="/app" className={active === 'profiles' ? 'active' : ''}>
                    Профили
                  </Link>
                  <Link to="/app/security" className={active === 'security' ? 'active' : ''}>
                    Безопасность
                  </Link>
                </>
              )}
              {user.role === 'admin' && (
                <Link to="/admin" className={active === 'admin' ? 'active' : ''}>
                  Админ-панель
                </Link>
              )}
            </nav>
          )}
          <div className="header-actions">
            {status === 'authenticated' && user ? (
              <>
                <span className="user-chip">
                  <span>{user.login}</span>
                  <Badge tone={user.role === 'admin' ? 'info' : 'neutral'}>
                    {user.role === 'admin' ? 'admin' : 'user'}
                  </Badge>
                </span>
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={() => {
                    void logout().then(() => navigate('/login', { replace: true }));
                  }}
                >
                  Выйти
                </Button>
              </>
            ) : (
              <Link to="/login" className="nav-link">
                Войти
              </Link>
            )}
          </div>
        </div>
      </header>
      <main className="app-main">{children}</main>
      <footer className="app-footer">
        <span>Avari Server Gate · Control Plane</span>
        <span className="muted">https://cp.avari.dev · секреты не хранятся в браузере</span>
      </footer>
    </div>
  );
}
