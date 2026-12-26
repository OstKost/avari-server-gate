import { useState, type FormEvent } from 'react';
import { useAuth } from '../auth/AuthContext';
import { AppLayout } from '../components/AppLayout';
import { Button, ErrorBanner, Field, Notice } from '../components/ui';
import { Link } from '../lib/router';
import { PASSWORD_POLICY_HINT, validatePassword } from '../lib/passwordPolicy';

export function ResetPage() {
  const { api } = useAuth();
  const [loginName, setLoginName] = useState('');
  const [code, setCode] = useState('');
  const [newPassword, setNewPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [result, setResult] = useState<{ sessions_revoked: number } | null>(null);

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    setError(null);
    if (!loginName.trim() || !code.trim()) {
      setError('Введите логин и одноразовый код.');
      return;
    }
    const passwordError = validatePassword(newPassword);
    if (passwordError) {
      setError(passwordError);
      return;
    }
    if (newPassword !== confirmPassword) {
      setError('Пароли не совпадают.');
      return;
    }
    setBusy(true);
    try {
      const res = await api.resetPassword(loginName.trim(), code.trim(), newPassword);
      setNewPassword('');
      setConfirmPassword('');
      setCode('');
      setResult({ sessions_revoked: res.sessions_revoked });
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  return (
    <AppLayout>
      <div className="page-narrow">
        <div className="card">
          <h1>Сброс пароля</h1>
          {result ? (
            <>
              <Notice tone="success" title="Пароль изменён">
                Все сессии пользователя отозваны (сброшено сессий: {result.sessions_revoked}). Войдите с новым паролем.
              </Notice>
              <div className="form-actions">
                <Link to="/login" className="btn btn-primary btn-md">
                  Ко входу
                </Link>
              </div>
            </>
          ) : (
            <>
              <p className="muted">
                Введите одноразовый код, полученный через Telegram-бота или выданный администратором, и новый пароль.
              </p>
              <form className="form" onSubmit={(e) => void handleSubmit(e)} noValidate>
                <Field label="Логин" htmlFor="reset-login">
                  <input
                    id="reset-login"
                    type="text"
                    autoComplete="username"
                    value={loginName}
                    onChange={(e) => setLoginName(e.target.value)}
                    disabled={busy}
                    required
                  />
                </Field>
                <Field label="Одноразовый код" htmlFor="reset-code" hint="Код не сохраняется и не логируется.">
                  <input
                    id="reset-code"
                    type="text"
                    autoComplete="one-time-code"
                    value={code}
                    onChange={(e) => setCode(e.target.value)}
                    disabled={busy}
                    required
                  />
                </Field>
                <div className="form-grid">
                  <Field label="Новый пароль" htmlFor="reset-password" hint={PASSWORD_POLICY_HINT}>
                    <input
                      id="reset-password"
                      type="password"
                      autoComplete="new-password"
                      value={newPassword}
                      onChange={(e) => setNewPassword(e.target.value)}
                      disabled={busy}
                      required
                    />
                  </Field>
                  <Field label="Повторите пароль" htmlFor="reset-password2">
                    <input
                      id="reset-password2"
                      type="password"
                      autoComplete="new-password"
                      value={confirmPassword}
                      onChange={(e) => setConfirmPassword(e.target.value)}
                      disabled={busy}
                      required
                    />
                  </Field>
                </div>
                {error !== null && <ErrorBanner error={error} title="Пароль не изменён:" />}
                <div className="form-actions">
                  <Button type="submit" busy={busy}>
                    Сменить пароль
                  </Button>
                  <Link to="/forgot">Запросить код</Link>
                </div>
              </form>
            </>
          )}
        </div>
      </div>
    </AppLayout>
  );
}
