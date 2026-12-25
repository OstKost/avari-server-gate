import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react';
import { isApiError } from '../api/errors';
import { useAuth } from '../auth/AuthContext';
import { OnboardingStatus } from '../components/OnboardingStatus';
import { ProfileWorkspace } from '../components/ProfileWorkspace';
import { Badge, Button, ErrorBanner, Field, Notice, Spinner } from '../components/ui';
import { Link, useRouter } from '../lib/router';
import {
  buildMockInitData,
  initTelegramWebApp,
  isMockMode,
  readRawInitData,
  TELEGRAM_SDK_URL,
} from '../lib/telegram';

/**
 * Telegram Mini App (`/tma`). Официальный SDK подключается только здесь; читается
 * только сырой `Telegram.WebApp.initData` и передаётся на `POST /v1/auth/telegram/initdata`
 * и `POST /v1/auth/telegram/link`. `initDataUnsafe` не используется.
 */
export function TmaPage() {
  const { api, status, user, loginWithInitData, loginWithTelegramSession, logout, refreshMe } = useAuth();
  const { navigate } = useRouter();
  const [initState, setInitState] = useState<'loading' | 'no-telegram' | 'ready'>('loading');
  const [initData, setInitData] = useState('');
  const [loginError, setLoginError] = useState<unknown>(null);
  const [attempting, setAttempting] = useState(false);
  const [linkCode, setLinkCode] = useState('');
  const [linkBusy, setLinkBusy] = useState(false);
  const [linkError, setLinkError] = useState<unknown>(null);
  const attemptedRef = useRef(false);

  useEffect(() => {
    let cancelled = false;
    (async () => {
      const wa = await initTelegramWebApp();
      if (cancelled) return;
      const raw = readRawInitData(wa);
      if (!raw) {
        setInitState('no-telegram');
        return;
      }
      setInitData(raw);
      setInitState('ready');
    })();
    return () => {
      cancelled = true;
    };
  }, []);

  const attemptLogin = useCallback(
    async (raw: string, force = false) => {
      if (!raw) return;
      if (!force && attemptedRef.current) return;
      attemptedRef.current = true;
      setLoginError(null);
      setAttempting(true);
      try {
        await loginWithInitData(raw);
      } catch (err) {
        setLoginError(err);
      } finally {
        setAttempting(false);
      }
    },
    [loginWithInitData],
  );

  useEffect(() => {
    if (initState === 'ready' && initData && status === 'anonymous') {
      void attemptLogin(initData);
    }
  }, [attemptLogin, initData, initState, status]);

  const startMockSession = (telegramUserId: string) => {
    const raw = buildMockInitData(telegramUserId, telegramUserId === '100000001' ? 'example_admin_tg' : 'example_demo_tg');
    attemptedRef.current = false;
    setLoginError(null);
    setLinkError(null);
    setInitData(raw);
    setInitState('ready');
  };

  const handleLinkSubmit = async (e: FormEvent) => {
    e.preventDefault();
    setLinkError(null);
    if (linkCode.trim().length < 6) {
      setLinkError('Введите код привязки из веб-кабинета (минимум 6 символов).');
      return;
    }
    setLinkBusy(true);
    try {
      // Сырой initData + одноразовый код; успешная привязка сразу возвращает сессию,
      // повторно использовать тот же initData для входа нельзя (one-time).
      const res = await api.telegramLink(initData, linkCode.trim());
      setLinkCode('');
      setLoginError(null);
      await loginWithTelegramSession(res.session);
    } catch (err) {
      setLinkError(err);
    } finally {
      setLinkBusy(false);
    }
  };

  const linkedError = isApiError(loginError) && loginError.code === 'TELEGRAM_NOT_LINKED';
  const invalidInitData = isApiError(loginError) && loginError.code === 'INVALID_INIT_DATA';

  return (
    <div className="tma-shell">
      <header className="tma-header">
        <div className="brand">
          <span className="brand-mark" aria-hidden="true">
            A
          </span>
          <span>
            Avari VPN <span className="muted">Telegram Mini App</span>
          </span>
        </div>
        {status === 'authenticated' && user && (
          <div className="header-actions">
            <span className="user-chip">
              <span>{user.login}</span>
              <Badge tone={user.role === 'admin' ? 'info' : 'neutral'}>{user.role === 'admin' ? 'admin' : 'user'}</Badge>
            </span>
            <Button
              variant="ghost"
              size="sm"
              onClick={() => {
                attemptedRef.current = false;
                setLoginError(null);
                setInitData('');
                setInitState('no-telegram');
                void logout();
              }}
            >
              Выйти
            </Button>
          </div>
        )}
      </header>

      <main className="tma-main">
        {status === 'loading' && <Spinner label="Проверяем сессию…" />}

        {status === 'authenticated' && user && (
          <>
            {user.status !== 'active' ? (
              <div className="page-narrow">
                <h1>Доступ по заявке</h1>
                <p className="muted">
                  Telegram ID привязан к аккаунту <strong>{user.login}</strong>. Доступ откроется после одобрения
                  заявки.
                </p>
                <OnboardingStatus
                  api={api}
                  onOpenCabinet={() => {
                    void refreshMe().then(() => navigate('/app'));
                  }}
                />
              </div>
            ) : (
              <div className="tma-content">
                {user.role === 'admin' && (
                  <Notice tone="info">
                    Доступны административные функции.{' '}
                    <Link to="/admin">Открыть админ-панель</Link>
                  </Notice>
                )}
                <ProfileWorkspace api={api} user={user} mode="tma" onRefreshUser={() => void refreshMe()} />
              </div>
            )}
          </>
        )}

        {status === 'anonymous' && (
          <div className="tma-onboarding">
            {initState === 'loading' && <Spinner label="Подключаем Telegram WebApp SDK…" />}

            {initState === 'no-telegram' && (
              <div className="card">
                <h1>Откройте через Telegram</h1>
                <p className="muted">
                  Mini App использует официальный Telegram WebApp SDK (<code>{TELEGRAM_SDK_URL}</code>) и сырой{' '}
                  <code>initData</code>. В обычном браузере Telegram SDK не загружается; для веб-доступа используйте{' '}
                  <Link to="/start">веб-кабинет</Link>.
                </p>
                {isMockMode() && (
                  <Notice tone="info" title="Mock-режим (dev)">
                    <p>Имитация запуска Mini App с фиктивным сырым initData (mock CP проверяет структуру и свежесть):</p>
                    <div className="notice-actions">
                      <Button size="sm" onClick={() => startMockSession('100000002')}>
                        Войти как demo
                      </Button>
                      <Button size="sm" variant="secondary" onClick={() => startMockSession('100000001')}>
                        Войти как admin
                      </Button>
                      <Button size="sm" variant="ghost" onClick={() => startMockSession('555000003')}>
                        demo2 (показать привязку)
                      </Button>
                    </div>
                  </Notice>
                )}
              </div>
            )}

            {initState === 'ready' && (
              <>
                {attempting && !loginError && <Spinner label="Выполняем вход по Telegram initData…" />}

                {linkedError && (
                  <div className="card">
                    <h1>Привязка Telegram</h1>
                    <Notice tone="warning" title="Telegram ID не привязан">
                      Этот Telegram ID не привязан к веб-аккаунту. Получите одноразовый код в веб-кабинете (раздел
                      «Безопасность») и введите его ниже. После привязки станут доступны те же профили, что и в вебе.
                    </Notice>
                    <form className="form" onSubmit={(e) => void handleLinkSubmit(e)} noValidate>
                      <Field label="Одноразовый код привязки" htmlFor="tma-link-code" hint="Код действует короткое время и используется один раз.">
                        <input
                          id="tma-link-code"
                          type="text"
                          autoComplete="one-time-code"
                          value={linkCode}
                          onChange={(e) => setLinkCode(e.target.value)}
                          disabled={linkBusy}
                          placeholder="LINK-XXXXXX"
                        />
                      </Field>
                      {linkError !== null && <ErrorBanner error={linkError} title="Привязка не выполнена:" />}
                      <div className="form-actions">
                        <Button type="submit" busy={linkBusy}>
                          Привязать Telegram
                        </Button>
                        <Link to="/start">Получить код в веб-кабинете</Link>
                      </div>
                    </form>
                  </div>
                )}

                {loginError !== null && !linkedError && (
                  <div className="card">
                    {invalidInitData ? (
                      <Notice tone="error" title="Данные Telegram недействительны">
                        initData просрочен или не прошёл проверку. Закройте и откройте Mini App заново.
                      </Notice>
                    ) : (
                      <ErrorBanner error={loginError} title="Вход через Telegram не выполнен:" />
                    )}
                    <div className="form-actions">
                      <Button onClick={() => void attemptLogin(initData, true)} disabled={attempting}>
                        Повторить вход
                      </Button>
                      <Link to="/start">Веб-кабинет</Link>
                    </div>
                  </div>
                )}
              </>
            )}

            {isMockMode() && initState !== 'no-telegram' && (
              <div className="mock-switcher">
                <span className="muted small">Mock-режим:</span>
                <button type="button" className="link-btn" onClick={() => startMockSession('100000002')}>
                  demo
                </button>
                <button type="button" className="link-btn" onClick={() => startMockSession('100000001')}>
                  admin
                </button>
                <button type="button" className="link-btn" onClick={() => startMockSession('555000003')}>
                  demo2 (привязка)
                </button>
              </div>
            )}
          </div>
        )}
      </main>
    </div>
  );
}
