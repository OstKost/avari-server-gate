import { useCallback, useEffect, useRef, useState } from 'react';
import type { Api } from '../api/endpoints';
import type { Operation } from '../api/types';

export function useOperationPolling(api: Api, pollMs = 400) {
  const [operation, setOperation] = useState<Operation | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [pending, setPending] = useState(false);
  const timerRef = useRef<number | null>(null);
  const cancelledRef = useRef(true);

  const stop = useCallback(() => {
    cancelledRef.current = true;
    if (timerRef.current !== null) {
      window.clearTimeout(timerRef.current);
      timerRef.current = null;
    }
    setPending(false);
  }, []);

  useEffect(() => () => stop(), [stop]);

  const reset = useCallback(() => {
    stop();
    setOperation(null);
    setError(null);
  }, [stop]);

  const track = useCallback(
    (operationId: string, onDone?: (op: Operation) => void) => {
      stop();
      cancelledRef.current = false;
      setError(null);
      setOperation(null);
      setPending(true);
      const tick = async () => {
        if (cancelledRef.current) return;
        try {
          const op = await api.getOperation(operationId);
          if (cancelledRef.current) return;
          setOperation(op);
          // `unknown` — тоже конечное состояние: дальше опрашивать нечего.
          if (op.status === 'applied' || op.status === 'failed' || op.status === 'unknown') {
            setPending(false);
            onDone?.(op);
            return;
          }
          timerRef.current = window.setTimeout(() => {
            void tick();
          }, pollMs);
        } catch (err) {
          if (cancelledRef.current) return;
          setError(err);
          setPending(false);
        }
      };
      void tick();
    },
    [api, pollMs, stop],
  );

  return { operation, error, pending, track, stop, reset };
}
