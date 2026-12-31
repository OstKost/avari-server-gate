import { useState } from 'react';
import { ProfileSheet } from '../components/lk/LkSheets';
import { useAuth } from '../auth/AuthContext';
import { AppLayout } from '../components/AppLayout';
import { LkShell } from '../components/lk/LkShell';
import { useBodyClass } from '../hooks/useBodyClass';
import { SecuritySettings } from '../components/portal/SecuritySettings';
import { Spinner } from '../components/ui';
import { NoticeBox } from '../ds/ui';
import { useFirstVisit } from '../hooks/useFirstVisit';
import { Navigate, useRouter } from '../lib/router';

export function SecurityPage() {
  const { status, user, logout } = useAuth();
  const { navigate } = useRouter();
  const [profileOpen, setProfileOpen] = useState(false);
  useBodyClass('lk-body');
  useFirstVisit('cabinet');

  if (status === 'loading') {
    return (
      <AppLayout active="security">
        <Spinner label="Загружаем настройки безопасности…" />
      </AppLayout>
    );
  }
  if (status !== 'authenticated' || !user) return <Navigate to="/login" />;
  if (user.status !== 'active') return <Navigate to="/start" />;

  const handleLogout = () => {
    setProfileOpen(false);
    void logout().then(() => navigate('/login', { replace: true }));
  };

  return (
    <LkShell view="security" user={user}
      onView={(view) => {
        if (view === 'security') return;
        navigate(view === 'agents' ? '/app/agents' : view === 'keys' ? '/app' : `/app#${view}`);
      }}
      onOpenProfile={() => setProfileOpen(true)}
      onLogout={handleLogout}
    >
      <div className="stack page-medium">
        <header className="lk-page-head">
          <div>
            <h1>Безопасность аккаунта</h1>
            <p>Ключи входа, привязка Telegram и восстановление доступа.</p>
          </div>
        </header>
        <div className="card">
          <SecuritySettings />
        </div>
        <NoticeBox tone="gold" title="Где хранятся секреты" icon="shield-check">
          Данные для подключения доступны только в открытой карточке ключа. Храните скачанные файлы в безопасном месте.
        </NoticeBox>
      </div>
      <ProfileSheet open={profileOpen} onClose={() => setProfileOpen(false)} user={user} onLogout={handleLogout} />
    </LkShell>
  );
}
