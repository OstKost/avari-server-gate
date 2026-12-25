import { useState, type FormEvent } from 'react';
import { useAuth } from '../auth/AuthContext';
import { AppLayout } from '../components/AppLayout';
import { OnboardingStatus } from '../components/OnboardingStatus';
import { Button, ErrorBanner, Field, Notice, Spinner } from '../components/ui';
import { Link, Navigate, useRouter } from '../lib/router';
import { PASSWORD_POLICY_HINT, validatePassword } from '../lib/passwordPolicy';

export function StartPage() {
  const { api, status, user, login, refreshMe } = useAuth();
  const { navigate } = useRouter();
  const [loginName, setLoginName] = useState('');
  const [password, setPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [note, setNote] = useState('');
  const [telegramUsername, setTelegramUsername] = useState('');
  const [telegramUserId, setTelegramUserId] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({});

  if (status === 'loading') {
    return (
      <AppLayout>
        <Spinner label="Проверяем сессию…" />
      </AppLayout>
    );
  }

  if (status === 'authenticated' && user) {
    if (user.status === 'active' && user.registration_status === 'approved') {
      return <Navigate to="/app" />;
    }
    if (user.status === 'active') {
      return <Navigate to="/app" />;
    }
    return (
      <AppLayout>
        <div className="page-narrow">
          <h1>Доступ по заявке</h1>
          <p className="muted">
            Вы вошли как <strong>{user.login}</strong>. Доступ к профилям откроется после одобрения заявки.
          </p>
          <OnboardingStatus
            api={api}
            onOpenCabinet={() => {
              void refreshMe().then(() => navigate('/app'));
            }}
          />
        </div>
      </AppLayout>
    );
  }

  const validate = (): boolean => {
    const errors: Record<string, string> = {};
    if (!/^[a-zA-Z0-9._-]{3,64}$/.test(loginName)) {
      errors.login = 'Логин: 3–64 символа, только латиница, цифры, точка, _ и -.';
    }
    const passwordError = validatePassword(password);
    if (passwordError) errors.password = passwordError;
    if (password !== confirmPassword) errors.confirmPassword = 'Пароли не совпадают.';
    if (note.length > 500) errors.note = 'Не более 500 символов.';
    if (telegramUsername.length > 64) errors.telegramUsername = 'Не более 64 символов.';
    if (telegramUserId && !/^[0-9]{1,32}$/.test(telegramUserId)) {
      errors.telegramUserId = 'Telegram ID должен состоять только из цифр.';
    }
    setFieldErrors(errors);
    return Object.keys(errors).length === 0;
  };

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    setError(null);
    if (!validate()) return;
    setBusy(true);
    try {
      await api.register({
        login: loginName,
        password,
        ...(note.trim() ? { note: note.trim() } : {}),
        ...(telegramUsername.trim() ? { telegram_username: telegramUsername.trim().replace(/^@/, '') } : {}),
        ...(telegramUserId.trim() ? { telegram_user_id: telegramUserId.trim() } : {}),
      });
      // Пароль очищаем сразу после отправки.
      setPassword('');
      setConfirmPassword('');
      await login(loginName, password || '');
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  return (
    <AppLayout>
      <div className="page-narrow">
        <div className="hero">
          <h1>Avari VPN — доступ по заявке</h1>
          <p className="muted">
            Веб-кабинет Control Plane работает без Telegram. Регистрация открыта, но ключи выдаются только после
            ручного одобрения администратором.
          </p>
        </div>
        <div className="card">
          <h2>Регистрация</h2>
          <form className="form" onSubmit={(e) => void handleSubmit(e)} noValidate>
            <Field label="Логин" htmlFor="reg-login" error={fieldErrors.login} hint="Латиница, цифры, точка, _ и -, 3–64 символа.">
              <input
                id="reg-login"
                type="text"
                autoComplete="username"
                value={loginName}
                onChange={(e) => setLoginName(e.target.value)}
                disabled={busy}
                required
              />
            </Field>
            <div className="form-grid">
              <Field label="Пароль" htmlFor="reg-password" error={fieldErrors.password} hint={`${PASSWORD_POLICY_HINT} Хранится только в памяти формы.`}>
                <input
                  id="reg-password"
                  type="password"
                  autoComplete="new-password"
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                  disabled={busy}
                  required
                />
              </Field>
              <Field label="Повторите пароль" htmlFor="reg-password2" error={fieldErrors.confirmPassword}>
                <input
                  id="reg-password2"
                  type="password"
                  autoComplete="new-password"
                  value={confirmPassword}
                  onChange={(e) => setConfirmPassword(e.target.value)}
                  disabled={busy}
                  required
                />
              </Field>
            </div>
            <Field label="Комментарий для администратора" htmlFor="reg-note" error={fieldErrors.note}>
              <textarea
                id="reg-note"
                rows={3}
                maxLength={500}
                value={note}
                onChange={(e) => setNote(e.target.value)}
                disabled={busy}
                placeholder="Например: доступ для личного ноутбука"
              />
            </Field>
            <div className="form-grid">
              <Field
                label="Telegram username (необязательно)"
                htmlFor="reg-tg-username"
                error={fieldErrors.telegramUsername}
                hint="Только контакт для администратора; не подтверждает личность и не выполняет автопривязку."
              >
                <input
                  id="reg-tg-username"
                  type="text"
                  maxLength={64}
                  value={telegramUsername}
                  onChange={(e) => setTelegramUsername(e.target.value)}
                  disabled={busy}
                  placeholder="example_tg"
                />
              </Field>
              <Field label="Telegram ID (необязательно)" htmlFor="reg-tg-id" error={fieldErrors.telegramUserId}>
                <input
                  id="reg-tg-id"
                  type="text"
                  inputMode="numeric"
                  maxLength={32}
                  value={telegramUserId}
                  onChange={(e) => setTelegramUserId(e.target.value)}
                  disabled={busy}
                  placeholder="100000001"
                />
              </Field>
            </div>
            <Notice tone="info">
              Passkey можно добавить позже в кабинете после одобрения. Привязка Telegram выполняется отдельно: код из
              кабинета + Telegram initData.
            </Notice>
            {error !== null && <ErrorBanner error={error} title="Регистрация не выполнена:" />}
            <div className="form-actions">
              <Button type="submit" busy={busy}>
                Зарегистрироваться
              </Button>
              <Link to="/login" className="nav-link">
                Уже есть аккаунт? Войти
              </Link>
            </div>
          </form>
        </div>
        <p className="muted small center">
          <Link to="/tma">Telegram Mini App</Link> · <Link to="/forgot">Восстановление пароля</Link>
        </p>
      </div>
    </AppLayout>
  );
}
