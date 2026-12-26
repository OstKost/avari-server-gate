import { useCallback, useState } from 'react';
import { isApiError } from '../api/errors';
import { useStepUp } from '../auth/StepUpContext';

/**
 * Обёртка для критических админ-действий: при 403 STEP_UP_REQUIRED открывает
 * глобальный диалог подтверждения (Telegram-кнопка/код, пароль или passkey),
 * после успешного step-up повторяет действие. Page UI показывает ошибки через `error`.
 */
export function useAdminAction() {
  const { runWithStepUp } = useStepUp();
  const [error, setError] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);

  const execute = useCallback(
    async (action: () => Promise<void>, summary?: string) => {
      setError(null);
      setBusy(true);
      try {
        await runWithStepUp(action, summary);
      } catch (err) {
        // Закрытие диалога подтверждения — не ошибка действия.
        if (!(isApiError(err) && err.code === 'STEP_UP_REQUIRED')) {
          setError(err);
        }
      } finally {
        setBusy(false);
      }
    },
    [runWithStepUp],
  );

  return { run: execute, busy, error, setError };
}
