import { createContext, useCallback, useContext, useRef, useState, type ReactNode } from 'react';
import { isApiError } from '../api/errors';
import { StepUpDialog } from '../components/StepUpDialog';

interface PendingStepUp {
  action: () => Promise<unknown>;
  summary: string;
  originalError: unknown;
  resolve: (value: unknown) => void;
  reject: (reason?: unknown) => void;
}

interface StepUpContextValue {
  runWithStepUp: <T>(action: () => Promise<T>, summary?: string) => Promise<T>;
}

const StepUpContext = createContext<StepUpContextValue | null>(null);

/**
 * Глобальный перехватчик 403 STEP_UP_REQUIRED: открывает диалог подтверждения
 * (кнопка/код в Telegram, пароль/passkey), после успеха повторяет действие.
 */
export function StepUpProvider({ children }: { children: ReactNode }) {
  const [pending, setPending] = useState<PendingStepUp | null>(null);
  const pendingRef = useRef<PendingStepUp | null>(null);

  const setPendingBoth = useCallback((entry: PendingStepUp | null) => {
    pendingRef.current = entry;
    setPending(entry);
  }, []);

  const runWithStepUp = useCallback(
    async function run<T>(action: () => Promise<T>, summary?: string): Promise<T> {
      try {
        return await action();
      } catch (err) {
        if (isApiError(err) && err.code === 'STEP_UP_REQUIRED') {
          return new Promise<T>((resolve, reject) => {
            setPendingBoth({
              action: action as () => Promise<unknown>,
              summary: summary?.trim() || 'Подтверждение действия в Avari Keys',
              originalError: err,
              resolve: resolve as (value: unknown) => void,
              reject,
            });
          });
        }
        throw err;
      }
    },
    [setPendingBoth],
  );

  const handleConfirmed = useCallback(() => {
    const entry = pendingRef.current;
    if (!entry) return;
    setPendingBoth(null);
    void (async () => {
      try {
        const result = await entry.action();
        entry.resolve(result);
      } catch (err) {
        entry.reject(err);
      }
    })();
  }, [setPendingBoth]);

  const handleClose = useCallback(() => {
    const entry = pendingRef.current;
    if (!entry) return;
    setPendingBoth(null);
    entry.reject(entry.originalError);
  }, [setPendingBoth]);

  return (
    <StepUpContext.Provider value={{ runWithStepUp }}>
      {children}
      {pending && <StepUpDialog open summary={pending.summary} onSuccess={handleConfirmed} onClose={handleClose} />}
    </StepUpContext.Provider>
  );
}

export function useStepUp(): StepUpContextValue {
  const ctx = useContext(StepUpContext);
  if (!ctx) throw new Error('useStepUp must be used within StepUpProvider');
  return ctx;
}
