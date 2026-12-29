import { useEffect, type ReactNode } from 'react';
import { useAuth } from './auth/AuthContext';
import { StepUpProvider } from './auth/StepUpContext';
import { ForbiddenPage } from './components/AdminLayout';
import { AppLayout } from './components/AppLayout';
import { Spinner } from './components/ui';
import { Snowfall } from './components/Snowfall';
import { IconSprite, ToastHost } from './ds/ui';
import { Link, Navigate, matchProfileRoute, useRouter } from './lib/router';
import { pageTitleFor } from './lib/pageTitle';
import { AdminAuditPage } from './pages/admin/AdminAuditPage';
import { AdminBillingPage } from './pages/admin/AdminBillingPage';
import { AdminCascadesPage } from './pages/admin/AdminCascadesPage';
import { AdminMcpPage } from './pages/admin/AdminMcpPage';
import { AdminMonitoringPage } from './pages/admin/AdminMonitoringPage';
import { AdminGroupsPage } from './pages/admin/AdminGroupsPage';
import { AdminNodesPage } from './pages/admin/AdminNodesPage';
import { AdminPultPage } from './pages/admin/AdminPultPage';
import { AdminOperationsPage } from './pages/admin/AdminOperationsPage';
import { AdminRegistrationsPage } from './pages/admin/AdminRegistrationsPage';
import { AdminUsersPage } from './pages/admin/AdminUsersPage';
import { AgentsPage } from './pages/AgentsPage';
import { CabinetPage } from './pages/CabinetPage';
import { ForgotPage } from './pages/ForgotPage';
import { LandingPage } from './pages/LandingPage';
import { LoginPage } from './pages/LoginPage';
import { McpGuidePage } from './pages/McpGuidePage';
import { ProfilePage } from './pages/ProfilePage';
import { ResetPage } from './pages/ResetPage';
import { SecurityPage } from './pages/SecurityPage';
import { StartPage } from './pages/StartPage';
import { TmaPage } from './pages/TmaPage';

function AdminGate({ children }: { children: ReactNode }) {
  const { status, user } = useAuth();
  if (status === 'loading') {
    return (
      <AppLayout active="admin">
        <Spinner label="Проверяем права доступа…" />
      </AppLayout>
    );
  }
  if (status !== 'authenticated' || !user) return <Navigate to="/login" />;
  if (user.role !== 'admin') return <ForbiddenPage />;
  return <>{children}</>;
}

function RootGate() {
  const { status, user } = useAuth();
  if (status === 'loading') {
    return (
      <AppLayout>
        <Spinner label="Загрузка…" />
      </AppLayout>
    );
  }
  if (status === 'authenticated' && user) {
    return <Navigate to={user.status === 'active' ? '/app' : '/start'} />;
  }
  return <LandingPage />;
}

function NotFoundPage() {
  return (
    <AppLayout>
      <div className="page-narrow">
        <div className="card">
          <h1>404 · Страница не найдена</h1>
          <p className="muted">Проверьте адрес. Секреты и токены никогда не передаются через URL.</p>
          <div className="form-actions">
            <Link to="/" className="btn btn--primary">
              На главную
            </Link>
          </div>
        </div>
      </div>
    </AppLayout>
  );
}

function AppRoutes() {
  const { path } = useRouter();

  useEffect(() => {
    document.title = pageTitleFor(path);
  }, [path]);

  if (path === '/mcp-guide') return <McpGuidePage />;
  if (path === '/tma') return <TmaPage />;
  if (path === '/start') return <StartPage />;
  if (path === '/login') return <LoginPage />;
  if (path === '/forgot') return <ForgotPage />;
  if (path === '/reset') return <ResetPage />;
  if (path === '/') return <RootGate />;
  if (path === '/app') return <CabinetPage />;
  if (path === '/app/security') return <SecurityPage />;
  if (path === '/app/agents') return <AgentsPage />;
  const profileId = matchProfileRoute(path);
  if (profileId) return <ProfilePage profileId={profileId} />;
  if (path === '/admin') {
    return (
      <AdminGate>
        <Navigate to="/admin/monitoring" />
      </AdminGate>
    );
  }
  if (path === '/admin/monitoring') {
    return (
      <AdminGate>
        <AdminMonitoringPage />
      </AdminGate>
    );
  }
  if (path === '/admin/registrations') {
    return (
      <AdminGate>
        <AdminRegistrationsPage />
      </AdminGate>
    );
  }
  if (path === '/admin/users') {
    return (
      <AdminGate>
        <AdminUsersPage />
      </AdminGate>
    );
  }
  if (path === '/admin/groups') {
    return (
      <AdminGate>
        <AdminGroupsPage />
      </AdminGate>
    );
  }
  if (path === '/admin/billing') {
    return (
      <AdminGate>
        <AdminBillingPage />
      </AdminGate>
    );
  }
  if (path === '/admin/mcp') {
    return (
      <AdminGate>
        <AdminMcpPage />
      </AdminGate>
    );
  }
  if (path === '/admin/pult') {
    return (
      <AdminGate>
        <AdminPultPage />
      </AdminGate>
    );
  }
  if (path === '/admin/nodes') {
    return (
      <AdminGate>
        <AdminNodesPage />
      </AdminGate>
    );
  }
  if (path === '/admin/cascades') {
    return (
      <AdminGate>
        <AdminCascadesPage />
      </AdminGate>
    );
  }
  if (path === '/admin/operations') {
    return (
      <AdminGate>
        <AdminOperationsPage />
      </AdminGate>
    );
  }
  if (path === '/admin/audit') {
    return (
      <AdminGate>
        <AdminAuditPage />
      </AdminGate>
    );
  }
  return <NotFoundPage />;
}

export function App() {
  return (
    <StepUpProvider>
      <IconSprite />
      <AppRoutes />
      <Snowfall />
      <ToastHost />
    </StepUpProvider>
  );
}

export function AppErrorBoundaryFallback() {
  return (
    <div className="page-narrow">
      <div className="card">
        <h1>Что-то пошло не так</h1>
        <p className="muted">Обновите страницу. Если ошибка повторяется, проверьте соединение с сервером Avari Keys.</p>
        <button type="button" className="btn btn--primary" onClick={() => window.location.reload()}>
          Перезагрузить
        </button>
      </div>
    </div>
  );
}
