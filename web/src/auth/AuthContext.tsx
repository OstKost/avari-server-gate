import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { Api } from '../api/endpoints';
import { HttpClient } from '../api/http';
import type { MeResponse, PasskeyOptionsResponse, SessionResponse, StepUpOtpResponse, StepUpResponse } from '../api/types';
import { readCookie } from '../lib/cookies';
import { makePasskeyAssertion, makePasskeyAttestation } from '../lib/webauthn';

type AuthStatus = 'loading' | 'anonymous' | 'authenticated';

interface AuthContextValue {
  api: Api;
  status: AuthStatus;
  user: MeResponse | null;
  expiredNotice: boolean;
  clearExpiredNotice: () => void;
  login: (login: string, password: string) => Promise<MeResponse>;
  loginWithPasskey: (login?: string) => Promise<MeResponse>;
  loginWithInitData: (initData: string) => Promise<MeResponse>;
  loginWithTelegramSession: (session: SessionResponse) => Promise<MeResponse>;
  stepUp: (password: string) => Promise<void>;
  stepUpWithPasskey: () => Promise<void>;
  requestStepUpOtp: (summary?: string) => Promise<StepUpOtpResponse>;
  stepUpVerifyOtp: (challengeId: string, code: string) => Promise<void>;
  stepUpConfirmTelegram: (challengeId: string) => Promise<void>;
  logout: () => Promise<void>;
  refreshMe: () => Promise<MeResponse | null>;
  setUser: (user: MeResponse | null) => void;
  getAccessTokenForTests?: () => string | null;
}

const AuthContext = createContext<AuthContextValue | null>(null);

export function AuthProvider({
  children,
  fetchImpl,
  bootstrapOnMount = true,
}: {
  children: ReactNode;
  /** Для тестов: подменить fetch (mock transport). */
  fetchImpl?: typeof fetch;
  bootstrapOnMount?: boolean;
}) {
  const accessTokenRef = useRef<string | null>(null);
  const csrfTokenRef = useRef<string | null>(null);
  const [status, setStatus] = useState<AuthStatus>('loading');
  const [user, setUser] = useState<MeResponse | null>(null);
  const [expiredNotice, setExpiredNotice] = useState(false);

  const clearTokens = useCallback(() => {
    accessTokenRef.current = null;
    csrfTokenRef.current = null;
  }, []);

  const [api] = useState<Api>(() => {
    const http = new HttpClient({
      baseUrl: import.meta.env.VITE_API_BASE_URL ?? '',
      fetchImpl,
      getAccessToken: () => accessTokenRef.current,
      getCsrfToken: () => csrfTokenRef.current ?? readCookie('avari_csrf'),
      onRefresh: (session: SessionResponse) => {
        accessTokenRef.current = session.access_token;
        csrfTokenRef.current = session.csrf_token;
        setExpiredNotice(false);
      },
      onSessionExpired: () => {
        accessTokenRef.current = null;
        csrfTokenRef.current = null;
        setUser(null);
        setStatus('anonymous');
        setExpiredNotice(true);
      },
    });
    return new Api(http);
  });

  const fetchMe = useCallback(async (): Promise<MeResponse> => {
    const me = await api.getMe();
    setUser(me);
    setStatus('authenticated');
    return me;
  }, [api]);

  const adoptSession = useCallback(
    async (session: SessionResponse): Promise<MeResponse> => {
      accessTokenRef.current = session.access_token;
      csrfTokenRef.current = session.csrf_token;
      setExpiredNotice(false);
      return fetchMe();
    },
    [fetchMe],
  );

  // Восстановление сессии после перезагрузки: refresh cookie HttpOnly + CSRF из memory/cookie.
  useEffect(() => {
    if (!bootstrapOnMount) {
      setStatus('anonymous');
      return;
    }
    // Без ref-гварда: в StrictMode эффект монтируется дважды; single-flight refresh в HttpClient
    // безопасно объединяет параллельные refresh, а cleanup отменяет устаревший результат.
    const csrf = readCookie('avari_csrf');
    if (!csrf) {
      setStatus('anonymous');
      return;
    }
    let cancelled = false;
    (async () => {
      try {
        // access token отсутствует — getMe вернёт 401, HttpClient выполнит refresh по cookie и повторит запрос.
        const me = await api.getMe();
        if (!cancelled) {
          setUser(me);
          setStatus('authenticated');
        }
      } catch {
        if (!cancelled) {
          clearTokens();
          setUser(null);
          setStatus('anonymous');
        }
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [api, bootstrapOnMount, clearTokens]);

  const login = useCallback(
    async (loginName: string, password: string): Promise<MeResponse> => {
      const session = await api.login({ login: loginName, password });
      return adoptSession(session);
    },
    [api, adoptSession],
  );

  const loginWithPasskey = useCallback(
    async (loginName?: string): Promise<MeResponse> => {
      const options: PasskeyOptionsResponse = await api.passkeyLoginOptions(loginName);
      const credential = await makePasskeyAssertion(options);
      const session = await api.passkeyLoginVerify({ challenge_id: options.challenge_id, credential });
      return adoptSession(session);
    },
    [api, adoptSession],
  );

  const loginWithInitData = useCallback(
    async (initData: string): Promise<MeResponse> => {
      const session = await api.telegramInitData(initData);
      return adoptSession(session);
    },
    [api, adoptSession],
  );

  const loginWithTelegramSession = useCallback(
    async (session: SessionResponse): Promise<MeResponse> => adoptSession(session),
    [adoptSession],
  );

  const adoptStepUp = useCallback(
    async (result: StepUpResponse): Promise<void> => {
      accessTokenRef.current = result.access_token;
      try {
        const me = await api.getMe();
        setUser(me);
      } catch {
        // не критично для самого действия
      }
    },
    [api],
  );

  const stepUp = useCallback(
    async (password: string): Promise<void> => {
      const result = await api.stepUp({ method: 'password', password });
      await adoptStepUp(result);
    },
    [api, adoptStepUp],
  );

  const stepUpWithPasskey = useCallback(async (): Promise<void> => {
    const options: PasskeyOptionsResponse = await api.passkeyLoginOptions();
    const credential = await makePasskeyAssertion(options);
    const result = await api.stepUp({ method: 'passkey', challenge_id: options.challenge_id, credential });
    await adoptStepUp(result);
  }, [api, adoptStepUp]);

  const requestStepUpOtp = useCallback(
    (summary?: string): Promise<StepUpOtpResponse> => api.requestStepUpOtp(summary),
    [api],
  );

  const stepUpVerifyOtp = useCallback(
    async (challengeId: string, code: string): Promise<void> => {
      const result = await api.stepUp({ method: 'telegram_otp', challenge_id: challengeId, code });
      await adoptStepUp(result);
    },
    [api, adoptStepUp],
  );

  const stepUpConfirmTelegram = useCallback(
    async (challengeId: string): Promise<void> => {
      const result = await api.stepUp({ method: 'telegram_confirm', challenge_id: challengeId });
      await adoptStepUp(result);
    },
    [api, adoptStepUp],
  );

  const logout = useCallback(async (): Promise<void> => {
    try {
      await api.logout();
    } catch {
      // даже если сервер недоступен/сессия уже отозвана — очищаем память
    } finally {
      clearTokens();
      setUser(null);
      setStatus('anonymous');
      setExpiredNotice(false);
    }
  }, [api, clearTokens]);

  const refreshMe = useCallback(async (): Promise<MeResponse | null> => {
    try {
      return await fetchMe();
    } catch {
      return null;
    }
  }, [fetchMe]);

  const clearExpiredNotice = useCallback(() => setExpiredNotice(false), []);

  const value = useMemo<AuthContextValue>(
    () => ({
      api,
      status,
      user,
      expiredNotice,
      clearExpiredNotice,
      login,
      loginWithPasskey,
      loginWithInitData,
      loginWithTelegramSession,
      stepUp,
      stepUpWithPasskey,
      requestStepUpOtp,
      stepUpVerifyOtp,
      stepUpConfirmTelegram,
      logout,
      refreshMe,
      setUser,
      getAccessTokenForTests: () => accessTokenRef.current,
    }),
    [
      api,
      status,
      user,
      expiredNotice,
      clearExpiredNotice,
      login,
      loginWithPasskey,
      loginWithInitData,
      loginWithTelegramSession,
      stepUp,
      stepUpWithPasskey,
      requestStepUpOtp,
      stepUpVerifyOtp,
      stepUpConfirmTelegram,
      logout,
      refreshMe,
    ],
  );

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

export function useAuth(): AuthContextValue {
  const ctx = useContext(AuthContext);
  if (!ctx) throw new Error('useAuth must be used within AuthProvider');
  return ctx;
}

/** Регистрация passkey из веб-кабинета (options -> WebAuthn -> verify). */
export async function registerPasskeyWithApi(api: Api, label: string | undefined): Promise<void> {
  const options = await api.passkeyRegisterOptions(label);
  const credential = await makePasskeyAttestation(options);
  await api.passkeyRegisterVerify({ challenge_id: options.challenge_id, credential, ...(label ? { label } : {}) });
}
