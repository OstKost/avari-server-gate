import { useState, type FormEvent } from 'react';
import type { Channel } from '../api/endpoints';
import { useAuth } from '../auth/AuthContext';
import { AppLayout } from '../components/AppLayout';
import { Button, ErrorBanner, Field, Notice } from '../components/ui';
import { Link } from '../lib/router';

export function ForgotPage() {
  const { api } = useAuth();
  const [loginName, setLoginName] = useState('');
  const [channel, setChannel] = useState<Channel>('telegram_bot');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [accepted, setAccepted] = useState(false);

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    setError(null);
    if (!loginName.trim()) {
      setError('Введите логин.');
      return;
    }
    setBusy(true);
    try {
      await api.requestPasswordRecovery(loginName.trim(), channel);
      setAccepted(true);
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
          <h1>Восстановление пароля</h1>
          <p className="muted">
            Запрос не раскрывает существование аккаунта: ответ всегда 202 Accepted. Код одноразовый и ограничен по
            времени.
          </p>
          {accepted ? (
            <>
              <Notice tone="info" title="Запрос принят (202 Accepted)">
                {channel === 'telegram_bot'
                  ? 'Если аккаунт существует и Telegram привязан, OTP придёт через Telegram-бота (TTL 10 минут).'
                  : 'Если аккаунт существует, администратор выдаст одноразовый код восстановления (TTL 30 минут).'}{' '}
                Затем введите код на странице сброса пароля.
              </Notice>
              <div className="form-actions">
                <Link to="/reset" className="btn btn-primary btn-md">
                  Ввести код
                </Link>
                <Button variant="secondary" onClick={() => setAccepted(false)}>
                  Отправить ещё раз
                </Button>
              </div>
            </>
          ) : (
            <form className="form" onSubmit={(e) => void handleSubmit(e)} noValidate>
              <Field label="Логин" htmlFor="forgot-login">
                <input
                  id="forgot-login"
                  type="text"
                  autoComplete="username"
                  value={loginName}
                  onChange={(e) => setLoginName(e.target.value)}
                  disabled={busy}
                  required
                />
              </Field>
              <fieldset className="segmented-fieldset">
                <legend>Канал получения кода</legend>
                <div className="segmented-row">
                  <label className={`segmented-option ${channel === 'telegram_bot' ? 'selected' : ''}`}>
                    <input
                      type="radio"
                      name="channel"
                      value="telegram_bot"
                      checked={channel === 'telegram_bot'}
                      onChange={() => setChannel('telegram_bot')}
                    />
                    <span className="segmented-title">Telegram-бот</span>
                    <span className="segmented-sub">OTP на привязанный Telegram ID</span>
                  </label>
                  <label className={`segmented-option ${channel === 'admin' ? 'selected' : ''}`}>
                    <input
                      type="radio"
                      name="channel"
                      value="admin"
                      checked={channel === 'admin'}
                      onChange={() => setChannel('admin')}
                    />
                    <span className="segmented-title">Код администратора</span>
                    <span className="segmented-sub">Если Telegram недоступен</span>
                  </label>
                </div>
              </fieldset>
              {error !== null && <ErrorBanner error={error} title="Запрос не отправлен:" />}
              <div className="form-actions">
                <Button type="submit" busy={busy}>
                  Запросить код
                </Button>
                <Link to="/login">← Ко входу</Link>
              </div>
            </form>
          )}
        </div>
      </div>
    </AppLayout>
  );
}
