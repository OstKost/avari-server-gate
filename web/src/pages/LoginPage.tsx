import { useState, type FormEvent } from 'react';
import { useAuth } from '../auth/AuthContext';
import { AppLayout } from '../components/AppLayout';
import { Button, ErrorBanner, Field, Notice } from '../components/ui';
import { Link, Navigate, useRouter } from '../lib/router';

export function LoginPage() {
  const { status, user, login, loginWithPasskey, expiredNotice, clearExpiredNotice } = useAuth();
  const { navigate } = useRouter();
  const [loginName, setLoginName] = useState('');
  const [password, setPassword] = useState('');
  const [busy, setBusy] = useState(false);
  const [passkeyBusy, setPasskeyBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);

  if (status === 'authenticated' && user) {
    return <Navigate to={user.status === 'active' ? '/app' : '/start'} />;
  }

  const afterLogin = (userStatus: string) => {
    if (userStatus === 'active') navigate('/app', { replace: true });
    else navigate('/start', { replace: true });
  };

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    setError(null);
    if (!loginName.trim() || !password) {
      setError('Введите логин и пароль.');
      return;
    }
    setBusy(true);
    try {
      const me = await login(loginName.trim(), password);
      setPassword('');
      clearExpiredNotice();
      afterLogin(me.status);
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  const handlePasskey = async () => {
    setError(null);
    setPasskeyBusy(true);
    try {
      const me = await loginWithPasskey(loginName.trim() || undefined);
      clearExpiredNotice();
      afterLogin(me.status);
    } catch (err) {
      setError(err);
    } finally {
      setPasskeyBusy(false);
    }
  };

  return (
    <AppLayout>
      <div className="page-narrow">
        <div className="card">
          <h1>Вход в кабинет</h1>
          <p className="muted">
            Веб-аккаунт Control Plane не зависит от Telegram. Администратор также входит здесь по логину и паролю или
            passkey.
          </p>
          {expiredNotice && (
            <Notice tone="warning" title="Сессия истекла">
              Срок действия сессии закончился или refresh-токен отозван. Войдите снова.
            </Notice>
          )}
          <form className="form" onSubmit={(e) => void handleSubmit(e)} noValidate>
            <Field label="Логин" htmlFor="login-name">
              <input
                id="login-name"
                type="text"
                autoComplete="username"
                value={loginName}
                onChange={(e) => setLoginName(e.target.value)}
                disabled={busy || passkeyBusy}
                required
              />
            </Field>
            <Field label="Пароль" htmlFor="login-password" hint="Пароль передаётся только в теле POST /v1/auth/login и не сохраняется.">
              <input
                id="login-password"
                type="password"
                autoComplete="current-password"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                disabled={busy || passkeyBusy}
                required
              />
            </Field>
            {error !== null && <ErrorBanner error={error} title="Вход не выполнен:" />}
            <div className="form-actions">
              <Button type="submit" busy={busy} disabled={passkeyBusy}>
                Войти
              </Button>
              <Button variant="secondary" onClick={() => void handlePasskey()} busy={passkeyBusy} disabled={busy}>
                Войти по passkey
              </Button>
            </div>
          </form>
          <div className="card-footer-links">
            <Link to="/start">Регистрация по заявке</Link>
            <Link to="/forgot">Забыли пароль?</Link>
            <Link to="/tma">Telegram Mini App</Link>
          </div>
        </div>
        <p className="muted small center">
          Access JWT хранится только в памяти вкладки (15 минут), refresh — в HttpOnly cookie. При 401 выполняется
          refresh и повтор запроса.
        </p>
      </div>
    </AppLayout>
  );
}
