import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react';
import { ApiError, isApiError } from '../api/errors';
import { useAuth } from '../auth/AuthContext';
import type { StepUpOtpResponse } from '../api/types';
import { openTelegramBotChat } from '../lib/telegram';
import { Button, ErrorBanner, Field, Modal, Notice } from './ui';

function challengeFailureMessage(status: string, reason?: string): string {
  if (status === 'expired' || reason === 'expired') return 'Время подтверждения истекло. Запросите новое подтверждение.';
  if (reason === 'too_many_attempts') return 'Слишком много неверных попыток. Запросите новый код.';
  if (status === 'cancelled') return 'Подтверждение отменено.';
  if (status === 'failed') return 'Не удалось подтвердить действие. Запросите новое подтверждение.';
  return 'Подтверждение больше не действует. Запросите новое подтверждение.';
}

export function StepUpDialog({
  open,
  summary,
  onSuccess,
  onClose,
}: {
  open: boolean;
  summary?: string;
  onSuccess: () => void;
  onClose: () => void;
}) {
  const { api, user, stepUp, stepUpWithPasskey, requestStepUpOtp, stepUpVerifyOtp, stepUpConfirmTelegram } = useAuth();
  const telegramLinked = Boolean(user?.telegram?.linked);

  const [mode, setMode] = useState<'telegram' | 'password'>('password');
  const [challenge, setChallenge] = useState<StepUpOtpResponse | null>(null);
  const [challengeStatus, setChallengeStatus] = useState<'active' | 'failed' | 'expired' | 'cancelled'>('active');
  const [code, setCode] = useState('');
  const [password, setPassword] = useState('');
  const [busy, setBusy] = useState(false);
  const [requesting, setRequesting] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [resendIn, setResendIn] = useState(0);
  const [passkeyCount, setPasskeyCount] = useState(0);

  const activeRef = useRef(false);
  const confirmingRef = useRef(false);
  const autoRequestedRef = useRef(false);

  const requestOtp = useCallback(async () => {
    setRequesting(true);
    setError(null);
    setChallenge(null);
    setChallengeStatus('active');
    setMode('telegram');
    confirmingRef.current = false;
    try {
      const res = await requestStepUpOtp(summary);
      if (!activeRef.current) return;
      setChallenge(res);
      setResendIn(res.resend_after_seconds || 0);
      setCode('');
    } catch (err) {
      if (!activeRef.current) return;
      setChallenge(null);
      setMode('password');
      setError(err);
    } finally {
      if (activeRef.current) setRequesting(false);
    }
  }, [requestStepUpOtp, summary]);

  useEffect(() => {
    if (!open) return;
    activeRef.current = true;
    confirmingRef.current = false;
    setMode('password');
    setChallenge(null);
    setChallengeStatus('active');
    setCode('');
    setPassword('');
    setBusy(false);
    setRequesting(false);
    setError(null);
    setResendIn(0);
    setPasskeyCount(0);
    void api
      .listMyPasskeys()
      .then((res) => {
        if (activeRef.current) setPasskeyCount(res.items.length);
      })
      .catch(() => {
        // passkey — необязательная альтернатива
      });
    if (telegramLinked && !autoRequestedRef.current) {
      autoRequestedRef.current = true;
      void requestOtp();
    }
    return () => {
      activeRef.current = false;
    };
    // requestOtp стабильен для открытого диалога; перезапуск только при открытии/смене сводки.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, summary, telegramLinked]);

  useEffect(() => {
    if (resendIn <= 0) return;
    const timer = window.setTimeout(() => setResendIn((v) => Math.max(0, v - 1)), 1000);
    return () => window.clearTimeout(timer);
  }, [resendIn]);

  // Polling статуса: если пользователь нажал «Подтвердить» в Telegram-боте,
  // TMA/веб автоматически завершают step-up без ввода кода.
  useEffect(() => {
    if (!open || mode !== 'telegram' || !challenge || challengeStatus !== 'active') return;
    let cancelled = false;
    let timer: number | undefined;
    const tick = async () => {
      if (cancelled || confirmingRef.current) return;
      try {
        const res = await api.getStepUpOtpStatus(challenge.challenge_id);
        if (cancelled) return;
        if (res.status === 'confirmed' || res.status === 'consumed') {
          confirmingRef.current = true;
          try {
            await stepUpConfirmTelegram(challenge.challenge_id);
            if (cancelled) return;
            onSuccess();
          } catch (err) {
            confirmingRef.current = false;
            if (!cancelled) {
              setError(err);
              setChallengeStatus('failed');
            }
          }
          return;
        }
        if (res.status === 'failed' || res.status === 'expired' || res.status === 'cancelled') {
          setChallengeStatus(res.status);
          setError(challengeFailureMessage(res.status, res.failure_reason));
          return;
        }
      } catch {
        // временная ошибка сети — повторим опрос
      }
      if (!cancelled) timer = window.setTimeout(() => void tick(), 2000);
    };
    timer = window.setTimeout(() => void tick(), 1500);
    return () => {
      cancelled = true;
      if (timer) window.clearTimeout(timer);
    };
  }, [activeRef, api, challenge, challengeStatus, mode, onSuccess, open, stepUpConfirmTelegram]);

  if (!open) return null;

  const cancelActiveChallenge = () => {
    if (challenge && challengeStatus === 'active') {
      void api.cancelStepUpOtp(challenge.challenge_id).catch(() => {
        // сообщение всё равно истечёт по TTL
      });
    }
  };

  const handleClose = () => {
    if (busy || requesting) return;
    cancelActiveChallenge();
    setCode('');
    setPassword('');
    setError(null);
    onClose();
  };

  const switchToPassword = () => {
    cancelActiveChallenge();
    setMode('password');
    setChallenge(null);
    setCode('');
    setError(null);
  };

  const handleRetryOtp = () => {
    if (requesting) return;
    void requestOtp();
  };

  const handleSubmitCode = async (e: FormEvent) => {
    e.preventDefault();
    if (!challenge || challengeStatus !== 'active') {
      setError('Запросите новый код подтверждения.');
      return;
    }
    const trimmed = code.trim();
    if (!/^\d{6}$/.test(trimmed)) {
      setError('Введите 6-значный код из сообщения Telegram.');
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await stepUpVerifyOtp(challenge.challenge_id, trimmed);
      onSuccess();
    } catch (err) {
      setError(err instanceof ApiError ? err : err);
      if (isApiError(err) && err.code === 'INVALID_CODE') {
        try {
          const status = await api.getStepUpOtpStatus(challenge.challenge_id);
          if (status.status === 'failed' || status.status === 'expired' || status.status === 'cancelled') {
            setChallengeStatus(status.status);
            setError(challengeFailureMessage(status.status, status.failure_reason));
          }
        } catch {
          // ошибку ввода уже показали
        }
      }
    } finally {
      setBusy(false);
    }
  };

  const handleSubmitPassword = async (e: FormEvent) => {
    e.preventDefault();
    if (!password) {
      setError('Введите пароль для подтверждения.');
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await stepUp(password);
      setPassword('');
      onSuccess();
    } catch (err) {
      setError(err instanceof ApiError ? err : err);
    } finally {
      setBusy(false);
    }
  };

  const handlePasskey = async () => {
    setBusy(true);
    setError(null);
    try {
      await stepUpWithPasskey();
      onSuccess();
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  const otpActive = mode === 'telegram' && challenge && challengeStatus === 'active';
  const footer = (
    <>
      <Button variant="secondary" onClick={handleClose} disabled={busy || requesting}>
        Отмена
      </Button>
      {mode === 'telegram' && otpActive ? (
        <Button type="submit" form="step-up-otp-form" busy={busy} disabled={requesting || !otpActive}>
          Подтвердить
        </Button>
      ) : mode === 'password' ? (
        <Button type="submit" form="step-up-password-form" busy={busy} disabled={requesting}>
          Подтвердить
        </Button>
      ) : (
        <Button variant="secondary" onClick={handleRetryOtp} busy={requesting}>
          Получить новый код
        </Button>
      )}
    </>
  );

  return (
    <Modal title="Подтверждение действия" onClose={handleClose} footer={footer}>
      <div className="stack stack--sm">
        <p className="muted" style={{ margin: 0 }}>
          {summary || 'Подтвердите действие в Avari Keys.'} После подтверждения критические действия не требуют
          повторного подтверждения 10 минут.
        </p>

        {mode === 'telegram' && (
          <>
            {requesting && !challenge && <p className="muted small">Отправляем подтверждение в Telegram…</p>}
            {challenge && (
              <>
                <Notice
                  tone={challengeStatus === 'active' ? 'info' : 'warning'}
                  title={
                    challengeStatus === 'active'
                      ? 'Подтверждение отправлено в Telegram'
                      : 'Подтверждение не выполнено'
                  }
                >
                  <p style={{ margin: 0 }}>
                    Нажмите кнопку «Подтвердить» в сообщении бота — окно закроется автоматически. Или введите код из
                    того же сообщения.
                  </p>
                </Notice>
                {challenge.bot_username && (
                  <div>
                    <Button
                      variant="secondary"
                      size="sm"
                      icon="send"
                      onClick={() => openTelegramBotChat(challenge.bot_username || '')}
                    >
                      Открыть Telegram
                    </Button>
                  </div>
                )}
                {challengeStatus === 'active' ? (
                  <form id="step-up-otp-form" onSubmit={handleSubmitCode} className="form">
                    <Field label="Код из Telegram" htmlFor="step-up-code" hint="6 цифр из сообщения бота.">
                      <input
                        id="step-up-code"
                        type="text"
                        inputMode="numeric"
                        autoComplete="one-time-code"
                        pattern="[0-9]*"
                        maxLength={6}
                        value={code}
                        onChange={(e) => setCode(e.target.value.replace(/\D/g, '').slice(0, 6))}
                        disabled={busy}
                      />
                    </Field>
                    <div className="row row--wrap" style={{ gap: 8 }}>
                      <Button
                        type="button"
                        variant="ghost"
                        size="sm"
                        onClick={handleRetryOtp}
                        disabled={requesting || resendIn > 0 || busy}
                      >
                        {resendIn > 0 ? `Отправить ещё раз через ${resendIn} с` : 'Отправить код ещё раз'}
                      </Button>
                      <Button type="button" variant="ghost" size="sm" onClick={switchToPassword} disabled={busy}>
                        Подтвердить паролем или passkey
                      </Button>
                    </div>
                  </form>
                ) : (
                  <div className="row row--wrap" style={{ gap: 8 }}>
                    <Button type="button" variant="secondary" size="sm" onClick={handleRetryOtp} busy={requesting}>
                      Получить новый код
                    </Button>
                    <Button type="button" variant="ghost" size="sm" onClick={switchToPassword} disabled={busy}>
                      Подтвердить паролем или passkey
                    </Button>
                  </div>
                )}
              </>
            )}
            {requesting && challenge && <p className="muted small">Отправляем новое сообщение в Telegram…</p>}
          </>
        )}

        {mode === 'password' && (
          <>
            {telegramLinked && (
              <div>
                <Button variant="secondary" size="sm" icon="send" onClick={handleRetryOtp} busy={requesting}>
                  Подтвердить через Telegram
                </Button>
              </div>
            )}
            <form id="step-up-password-form" onSubmit={handleSubmitPassword} className="form">
              <Field label="Пароль" htmlFor="step-up-password" hint="Пароль используется только для этого запроса и не сохраняется.">
                <input
                  id="step-up-password"
                  type="password"
                  autoComplete="current-password"
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                  disabled={busy || requesting}
                />
              </Field>
              {passkeyCount > 0 && (
                <div>
                  <Button
                    type="button"
                    variant="secondary"
                    size="sm"
                    icon="fingerprint"
                    onClick={() => void handlePasskey()}
                    busy={busy}
                    disabled={requesting}
                  >
                    Подтвердить passkey
                  </Button>
                </div>
              )}
            </form>
          </>
        )}

        {error !== null && <ErrorBanner error={error} />}
      </div>
    </Modal>
  );
}
