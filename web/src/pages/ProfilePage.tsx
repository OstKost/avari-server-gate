import { useAuth } from '../auth/AuthContext';
import { AppLayout } from '../components/AppLayout';
import { ProfileDetailPanel } from '../components/ProfileDetailPanel';
import { Spinner } from '../components/ui';
import { Navigate, useRouter } from '../lib/router';

export function ProfilePage({ profileId }: { profileId: string }) {
  const { api, status, user } = useAuth();
  const { navigate } = useRouter();

  if (status === 'loading') {
    return (
      <AppLayout active="profiles">
        <Spinner label="Загружаем профиль…" />
      </AppLayout>
    );
  }
  if (status !== 'authenticated' || !user) return <Navigate to="/login" />;
  if (user.status !== 'active') return <Navigate to="/start" />;

  return (
    <AppLayout active="profiles">
      <div className="page page-narrow">
        <ProfileDetailPanel api={api} profileId={profileId} onBack={() => navigate('/app')} />
      </div>
    </AppLayout>
  );
}
