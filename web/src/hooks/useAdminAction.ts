import { useCallback, useRef, useState } from 'react';
import { isApiError } from '../api/errors';
import { useAuth } from '../auth/AuthContext';

/**
 * Обёртка для критических админ-действий: при 403 STEP_UP_REQUIRED открывает
 * диалог подтверждения паролем, после успешного step-up повторяет действие.
 * Page UI показывает ошибки через `error`.
 */
export function useAdminAction() {
  const { stepUp } = useAuth();
  const [error, setError] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);
  const [stepUpOpen, setStepUpOpen] = useState(false);
  const retryRef = useRef<(() => Promise<void>) | null>(null);

  const execute = useCallback(async (action: () => Promise<void>) => {
    setError(null);
    setBusy(true);
    try {
      await action();
    } catch (err) {
      if (isApiError(err) && err.code === 'STEP_UP_REQUIRED') {
        retryRef.current = action;
        setStepUpOpen(true);
      } else {
        setError(err);
      }
    } finally {
      setBusy(false);
    }
  }, []);

  const closeStepUp = useCallback(() => {
    retryRef.current = null;
    setStepUpOpen(false);
  }, []);

  const submitStepUp = useCallback(
    async (password: string) => {
      await stepUp(password);
      const retry = retryRef.current;
      retryRef.current = null;
      setStepUpOpen(false);
      if (retry) await execute(retry);
    },
    [stepUp, execute],
  );

  return { run: execute, busy, error, setError, stepUpOpen, closeStepUp, submitStepUp };
}
