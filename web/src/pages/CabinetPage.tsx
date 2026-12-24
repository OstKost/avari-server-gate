import { useAuth } from '../auth/AuthContext';
import { AppLayout } from '../components/AppLayout';
import { ProfileWorkspace } from '../components/ProfileWorkspace';
import { Spinner } from '../components/ui';
import { Navigate, useRouter } from '../lib/router';

export function CabinetPage() {
  const { api, status, user, refreshMe } = useAuth();
  const { navigate } = useRouter();

  if (status === 'loading') {
    return (
      <AppLayout active="profiles">
        <Spinner label="Загружаем кабинет…" />
      </AppLayout>
    );
  }
  if (status !== 'authenticated' || !user) return <Navigate to="/login" />;
  if (user.status !== 'active') return <Navigate to="/start" />;

  return (
    <AppLayout active="profiles">
      <div className="page">
        <ProfileWorkspace
          api={api}
          user={user}
          mode="web"
          onOpenProfile={(id) => navigate(`/app/profiles/${encodeURIComponent(id)}`)}
          onRefreshUser={() => void refreshMe()}
        />
      </div>
    </AppLayout>
  );
}
