import { useAuth } from '../auth/AuthContext';
import { AppLayout } from '../components/AppLayout';
import { SecuritySettings } from '../components/portal/SecuritySettings';
import { Spinner } from '../components/ui';
import { NoticeBox } from '../ds/ui';
import { useFirstVisit } from '../hooks/useFirstVisit';
import { Navigate } from '../lib/router';

export function SecurityPage() {
  const { status, user } = useAuth();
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

  return (
    <AppLayout active="security">
      <div className="page page-medium">
        <div className="auth-hero">
          <p className="eyebrow">Аккаунт</p>
          <h1>Безопасность аккаунта</h1>
          <p>Passkey, привязка Telegram, одноразовые коды и правила хранения секретов.</p>
        </div>
        <div className="card">
          <SecuritySettings />
        </div>
        <NoticeBox tone="gold" title="Где хранятся секреты" icon="shield-check">
          Access JWT и CSRF-токен хранятся только в памяти вкладки; refresh — в HttpOnly/Secure/SameSite=Lax cookie.
          Секреты профилей запрашиваются через <code>POST /v1/profiles/{'{id}'}/secret</code> с{' '}
          <code>Cache-Control: no-store</code>, не попадают в localStorage/sessionStorage/URL и очищаются при закрытии
          карточки.
        </NoticeBox>
      </div>
    </AppLayout>
  );
}
