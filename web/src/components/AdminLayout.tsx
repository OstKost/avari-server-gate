import type { ReactNode } from 'react';
import { AppLayout } from './AppLayout';
import { Link, useRouter } from '../lib/router';

const ADMIN_TABS = [
  { to: '/admin/registrations', label: 'Заявки' },
  { to: '/admin/users', label: 'Пользователи' },
  { to: '/admin/nodes', label: 'Узлы' },
  { to: '/admin/cascades', label: 'Каскады / Exit' },
  { to: '/admin/operations', label: 'Операции' },
  { to: '/admin/audit', label: 'Аудит' },
];

export function AdminLayout({ children, title, description }: { children: ReactNode; title: string; description?: string }) {
  const { path } = useRouter();
  return (
    <AppLayout active="admin">
      <div className="page">
        <div className="admin-head">
          <div>
            <h1>{title}</h1>
            {description && <p className="muted">{description}</p>}
          </div>
        </div>
        <nav className="admin-tabs" aria-label="Разделы админ-панели">
          {ADMIN_TABS.map((tab) => (
            <Link key={tab.to} to={tab.to} className={path === tab.to ? 'active' : ''}>
              {tab.label}
            </Link>
          ))}
        </nav>
        {children}
      </div>
    </AppLayout>
  );
}

export function ForbiddenPage() {
  return (
    <AppLayout>
      <div className="page-narrow">
        <div className="card">
          <h1>403 · Доступ запрещён</h1>
          <p className="muted">
            Административные разделы доступны только пользователям с ролью <code>admin</code>. Ваша учётная запись не
            имеет прав на просмотр этой страницы; запрос к API также вернёт <code>403 ADMIN_ONLY</code>.
          </p>
          <div className="form-actions">
            <Link to="/app" className="btn btn-primary btn-md">
              Вернуться в кабинет
            </Link>
          </div>
        </div>
      </div>
    </AppLayout>
  );
}
