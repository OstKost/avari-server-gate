import { AnimatedDetails } from '../../ds/disclosure';
import { useState, type FormEvent } from 'react';
import { useAuth } from '../../auth/AuthContext';
import { Btn, DsField, ErrorBanner, NoticeBox } from '../../ds/ui';
import { Link } from '../../lib/router';
import { PASSWORD_POLICY_HINT, validatePassword } from '../../lib/passwordPolicy';
import { PASSKEY_ORIGIN, passkeysAvailableOnHost } from '../../lib/publicUrls';

export type LandingAuthTab = 'login' | 'register';

/**
 * Форма входа/регистрации на главной странице.
 * Логика повторяет /login и /start: пароль не сохраняется, после успешного входа
 * RootGate сам переводит пользователя в /app (активен) или /start (заявка на рассмотрении).
 */
export function LandingAuth({
  tab,
  onTabChange,
}: {
  tab: LandingAuthTab;
  onTabChange: (tab: LandingAuthTab) => void;
}) {
  const {
    api,
    login,
    loginWithPasskey,
    loginWithTelegramSession,
    expiredNotice,
    clearExpiredNotice,
  } = useAuth();
  const passkeysAvailable = passkeysAvailableOnHost();

  /* ---------- Вход ---------- */
  const [loginName, setLoginName] = useState('');
  const [password, setPassword] = useState('');
  const [loginBusy, setLoginBusy] = useState(false);
  const [passkeyBusy, setPasskeyBusy] = useState(false);
  const [loginError, setLoginError] = useState<unknown>(null);
  const [tgBusy, setTgBusy] = useState(false);
  const [tgWaiting, setTgWaiting] = useState(false);
  const [tgLink, setTgLink] = useState('');
  const [tgError, setTgError] = useState<unknown>(null);

  /* ---------- Регистрация ---------- */
  const [regLogin, setRegLogin] = useState('');
  const [regPassword, setRegPassword] = useState('');
  const [regConfirm, setRegConfirm] = useState('');
  const [regNote, setRegNote] = useState('');
  const [regTgUsername, setRegTgUsername] = useState('');
  const [regTgId, setRegTgId] = useState('');
  const [regBusy, setRegBusy] = useState(false);
  const [regError, setRegError] = useState<unknown>(null);
  const [regFieldErrors, setRegFieldErrors] = useState<Record<string, string>>({});

  const handleLogin = async (e: FormEvent) => {
    e.preventDefault();
    setLoginError(null);
    if (!loginName.trim() || !password) {
      setLoginError('Введите логин и пароль.');
      return;
    }
    setLoginBusy(true);
    try {
      await login(loginName.trim(), password);
      setPassword('');
      clearExpiredNotice();
    } catch (err) {
      setLoginError(err);
    } finally {
      setLoginBusy(false);
    }
  };

  const handlePasskey = async () => {
    setLoginError(null);
    setPasskeyBusy(true);
    try {
      await loginWithPasskey(loginName.trim() || undefined);
      clearExpiredNotice();
    } catch (err) {
      setLoginError(err);
    } finally {
      setPasskeyBusy(false);
    }
  };

  const handleTelegramLogin = async () => {
    setLoginError(null);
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
            await loginWithTelegramSession(res);
            clearExpiredNotice();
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

  const validateRegistration = (): boolean => {
    const errors: Record<string, string> = {};
    if (!/^[a-zA-Z0-9._-]{3,64}$/.test(regLogin)) {
      errors.login = 'Логин: 3–64 символа, только латиница, цифры, точка, _ и -.';
    }
    const passwordError = validatePassword(regPassword);
    if (passwordError) errors.password = passwordError;
    if (regPassword !== regConfirm) errors.confirmPassword = 'Пароли не совпадают.';
    if (regNote.length > 500) errors.note = 'Не более 500 символов.';
    if (regTgUsername.length > 64) errors.telegramUsername = 'Не более 64 символов.';
    if (regTgId && !/^[0-9]{1,32}$/.test(regTgId)) {
      errors.telegramUserId = 'Telegram ID должен состоять только из цифр.';
    }
    setRegFieldErrors(errors);
    return Object.keys(errors).length === 0;
  };

  const handleRegister = async (e: FormEvent) => {
    e.preventDefault();
    setRegError(null);
    if (!validateRegistration()) return;
    setRegBusy(true);
    const submittedPassword = regPassword;
    try {
      await api.register({
        login: regLogin,
        password: submittedPassword,
        ...(regNote.trim() ? { note: regNote.trim() } : {}),
        ...(regTgUsername.trim() ? { telegram_username: regTgUsername.trim().replace(/^@/, '') } : {}),
        ...(regTgId.trim() ? { telegram_user_id: regTgId.trim() } : {}),
      });
      // Пароли очищаем сразу после отправки.
      setRegPassword('');
      setRegConfirm('');
      await login(regLogin, submittedPassword);
    } catch (err) {
      setRegError(err);
    } finally {
      setRegBusy(false);
    }
  };

  const busyAnywhere = loginBusy || passkeyBusy || tgBusy;

  return (
    <div className="landing-auth card" id="auth">
      <div className="landing-auth__top">
        <span className="landing-label">
          <span className="landing-beacon" aria-hidden="true" />
          Avari Keys · личный кабинет
        </span>
        <div className="segmented segmented--block landing-auth__tabs" role="group" aria-label="Вход или регистрация">
          <button
            type="button"
            className={`segmented__item${tab === 'login' ? ' is-active' : ''}`}
            aria-pressed={tab === 'login'}
            onClick={() => onTabChange('login')}
          >
            Вход
          </button>
          <button
            type="button"
            className={`segmented__item${tab === 'register' ? ' is-active' : ''}`}
            aria-pressed={tab === 'register'}
            onClick={() => onTabChange('register')}
          >
            Регистрация
          </button>
        </div>
      </div>

      {tab === 'login' ? (
        <>
          <div className="landing-auth__heading">
            <h2>Вход в кабинет</h2>
            <p>
              {passkeysAvailable
                ? 'Логин и пароль, passkey или Telegram — выбирайте удобный способ.'
                : 'Логин и пароль или Telegram — выбирайте удобный способ.'}
            </p>
          </div>
          {expiredNotice && (
            <NoticeBox tone="warning" title="Сессия истекла">
              Срок действия сессии закончился или refresh-токен отозван. Войдите снова.
            </NoticeBox>
          )}
          <form className="form landing-auth__form" onSubmit={(e) => void handleLogin(e)} noValidate>
            <DsField label="Логин" htmlFor="landing-login">
              <input
                id="landing-login"
                type="text"
                autoComplete="username"
                value={loginName}
                onChange={(e) => setLoginName(e.target.value)}
                disabled={busyAnywhere}
                required
              />
            </DsField>
            <DsField
              label="Пароль"
              htmlFor="landing-login-password"
              hint="Пароль передаётся только в POST /v1/auth/login и не сохраняется."
            >
              <input
                id="landing-login-password"
                type="password"
                autoComplete="current-password"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                disabled={busyAnywhere}
                required
              />
            </DsField>
            {loginError !== null && <ErrorBanner error={loginError} title="Вход не выполнен:" />}
            <Btn type="submit" block busy={loginBusy} disabled={passkeyBusy || tgBusy}>
              Войти
            </Btn>
            <div className="landing-auth__alt">
              {passkeysAvailable && (
                <Btn
                  variant="secondary"
                  onClick={() => void handlePasskey()}
                  busy={passkeyBusy}
                  disabled={loginBusy || tgBusy}
                >
                  Войти по passkey
                </Btn>
              )}
              <Btn
                variant="secondary"
                onClick={() => void handleTelegramLogin()}
                busy={tgBusy}
                disabled={loginBusy || passkeyBusy}
              >
                Войти через Telegram
              </Btn>
            </div>
            {!passkeysAvailable && (
              <p className="muted small" style={{ margin: 0 }}>
                Вход по passkey доступен на{' '}
                <a href={`${PASSKEY_ORIGIN}/login`}>cp.avari.dev</a>.
              </p>
            )}
          </form>
          {tgWaiting && (
            <NoticeBox tone="info" title="Подтвердите вход в Telegram">
              Откройте бота и нажмите «Подтвердить вход». Страница обновится автоматически.{' '}
              {tgLink && (
                <a href={tgLink} target="_blank" rel="noreferrer">
                  Открыть Telegram ещё раз
                </a>
              )}
            </NoticeBox>
          )}
          {tgError !== null && <ErrorBanner error={tgError} title="Вход через Telegram не выполнен:" />}
          <div className="landing-auth__links">
            <Link to="/forgot">Забыли пароль?</Link>
            <Link to="/tma">Telegram Mini App</Link>
            <button type="button" className="link-arrow" onClick={() => onTabChange('register')}>
              Регистрация по заявке
            </button>
          </div>
        </>
      ) : (
        <>
          <div className="landing-auth__heading">
            <h2>Заявка на доступ</h2>
            <p>Регистрация открыта. Ключи и оплата откроются после ручного одобрения администратором.</p>
          </div>
          <form className="form landing-auth__form" onSubmit={(e) => void handleRegister(e)} noValidate>
            <DsField
              label="Логин"
              htmlFor="landing-reg-login"
              error={regFieldErrors.login}
              hint="Латиница, цифры, точка, _ и -, 3–64 символа."
            >
              <input
                id="landing-reg-login"
                type="text"
                autoComplete="username"
                value={regLogin}
                onChange={(e) => setRegLogin(e.target.value)}
                disabled={regBusy}
                required
              />
            </DsField>
            <div className="landing-auth__row">
              <DsField
                label="Пароль"
                htmlFor="landing-reg-password"
                error={regFieldErrors.password}
                hint={`${PASSWORD_POLICY_HINT} Не сохраняется.`}
              >
                <input
                  id="landing-reg-password"
                  type="password"
                  autoComplete="new-password"
                  value={regPassword}
                  onChange={(e) => setRegPassword(e.target.value)}
                  disabled={regBusy}
                  required
                />
              </DsField>
              <DsField label="Повторите пароль" htmlFor="landing-reg-password2" error={regFieldErrors.confirmPassword}>
                <input
                  id="landing-reg-password2"
                  type="password"
                  autoComplete="new-password"
                  value={regConfirm}
                  onChange={(e) => setRegConfirm(e.target.value)}
                  disabled={regBusy}
                  required
                />
              </DsField>
            </div>
            <DsField label="Комментарий для администратора" htmlFor="landing-reg-note" error={regFieldErrors.note}>
              <textarea
                id="landing-reg-note"
                rows={2}
                maxLength={500}
                value={regNote}
                onChange={(e) => setRegNote(e.target.value)}
                disabled={regBusy}
                placeholder="Например: доступ для личного ноутбука"
              />
            </DsField>
            <AnimatedDetails className="landing-auth__more">
              <summary>Telegram и контакты (необязательно)</summary>
              <div className="landing-auth__row landing-auth__more-body">
                <DsField
                  label="Telegram username (необязательно)"
                  htmlFor="landing-reg-tg-username"
                  error={regFieldErrors.telegramUsername}
                >
                  <input
                    id="landing-reg-tg-username"
                    type="text"
                    maxLength={64}
                    value={regTgUsername}
                    onChange={(e) => setRegTgUsername(e.target.value)}
                    disabled={regBusy}
                    placeholder="example_tg"
                  />
                </DsField>
                <DsField label="Telegram ID (необязательно)" htmlFor="landing-reg-tg-id" error={regFieldErrors.telegramUserId}>
                  <input
                    id="landing-reg-tg-id"
                    type="text"
                    inputMode="numeric"
                    maxLength={32}
                    value={regTgId}
                    onChange={(e) => setRegTgId(e.target.value)}
                    disabled={regBusy}
                    placeholder="100000001"
                  />
                </DsField>
              </div>
            </AnimatedDetails>
            {regError !== null && <ErrorBanner error={regError} title="Регистрация не выполнена:" />}
            <Btn type="submit" block busy={regBusy}>
              Отправить заявку
            </Btn>
          </form>
          <div className="landing-auth__links">
            <button type="button" className="link-arrow" onClick={() => onTabChange('login')}>
              Уже есть аккаунт? Войти
            </button>
            <Link to="/forgot">Забыли пароль?</Link>
          </div>
        </>
      )}

      <p className="landing-auth__fine">
        <IconShield /> Пароли и секреты не сохраняются в браузере. Конфигурация запрашивается по требованию и
        очищается при закрытии.
      </p>
    </div>
  );
}

function IconShield() {
  return (
    <svg className="icon icon--xs" viewBox="0 0 24 24" aria-hidden="true">
      <path d="M12 3 5 6v5c0 4.5 3 7.5 7 10 4-2.5 7-5.5 7-10V6l-7-3Z" />
      <path d="m9 12 2 2 4-4" />
    </svg>
  );
}
