import { useState, type FormEvent } from 'react';
import { useAuth } from '../auth/AuthContext';
import { AppLayout } from '../components/AppLayout';
import { Button, ErrorBanner, Field, Notice } from '../components/ui';
import { Link, Navigate, useRouter } from '../lib/router';
import { PASSKEY_ORIGIN, passkeysAvailableOnHost } from '../lib/publicUrls';

export function LoginPage() {
  const { api, status, user, login, loginWithPasskey, loginWithTelegramSession, expiredNotice, clearExpiredNotice } = useAuth();
  const { navigate } = useRouter();
  const passkeysAvailable = passkeysAvailableOnHost();
  const [loginName, setLoginName] = useState('');
  const [password, setPassword] = useState('');
  const [busy, setBusy] = useState(false);
  const [passkeyBusy, setPasskeyBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [tgBusy, setTgBusy] = useState(false);
  const [tgWaiting, setTgWaiting] = useState(false);
  const [tgLink, setTgLink] = useState('');
  const [tgError, setTgError] = useState<unknown>(null);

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

  const handleTelegramLogin = async () => {
    setError(null);
    setTgError(null);
    setTgBusy(true);
    try {
      const start = await api.telegramBotLoginStart();
      setTgLink(start.deep_link);
      setTgWaiting(true);
      window.open(start.deep_link, '_blank', 'noopener,noreferrer');
      const expires = Date.parse(start.expires_at);
      for (;;) {
        await new Promise((resolve) => setTimeout(resolve, 1500));
        if (Number.isFinite(expires) && Date.now() > expires + 2000) {
          setTgWaiting(false);
          setTgError('Срок действия входа истёк. Начните вход снова.');
          return;
        }
        try {
          const res = await api.telegramBotLoginExchange(start.poll_token);
          if ('access_token' in res) {
            setTgWaiting(false);
            const me = await loginWithTelegramSession(res);
            clearExpiredNotice();
            afterLogin(me.status);
            return;
          }
        } catch (err) {
          const code = err && typeof err === 'object' && 'code' in err ? String((err as { code?: unknown }).code) : '';
          if (['LOGIN_REQUEST_CANCELLED', 'LOGIN_REQUEST_EXPIRED', 'LOGIN_REQUEST_INVALID', 'LOGIN_REQUEST_CONSUMED'].includes(code)) {
            setTgWaiting(false);
            setTgError(err);
            return;
          }
        }
      }
    } catch (err) {
      setTgWaiting(false);
      setTgError(err);
    } finally {
      setTgBusy(false);
    }
  };

  return (
    <AppLayout>
      <div className="page-narrow">
        <div className="card">
          <h1>Вход в кабинет</h1>
          <p className="muted">
            Аккаунт Avari Keys не зависит от Telegram. Администратор также входит здесь по логину и паролю
            {passkeysAvailable ? ' или passkey' : ''}.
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
              {passkeysAvailable && (
                <Button variant="secondary" onClick={() => void handlePasskey()} busy={passkeyBusy} disabled={busy || tgBusy}>
                  Войти по passkey
                </Button>
              )}
              <Button variant="secondary" onClick={() => void handleTelegramLogin()} busy={tgBusy} disabled={busy || passkeyBusy}>
                Войти через Telegram
              </Button>
            </div>
            {!passkeysAvailable && (
              <p className="muted small" style={{ marginBottom: 0 }}>
                Вход по passkey доступен на{' '}
                <a href={`${PASSKEY_ORIGIN}/login`}>cp.avari.dev</a>.
              </p>
            )}
          </form>
          {tgWaiting && (
            <Notice tone="info" title="Подтвердите вход в Telegram">
              Откройте бота и нажмите «Подтвердить вход». Страница обновится автоматически.{' '}
              {tgLink && (
                <a href={tgLink} target="_blank" rel="noreferrer">
                  Открыть Telegram ещё раз
                </a>
              )}
            </Notice>
          )}
          {tgError !== null && <ErrorBanner error={tgError} title="Вход через Telegram не выполнен:" />}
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
