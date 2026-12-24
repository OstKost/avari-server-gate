import { useState, type FormEvent } from 'react';
import { ApiError, errorMessage } from '../api/errors';
import { Button, ErrorBanner, Field, Modal } from './ui';

export function StepUpDialog({
  open,
  onClose,
  onSubmit,
}: {
  open: boolean;
  onClose: () => void;
  onSubmit: (password: string) => Promise<void>;
}) {
  const [password, setPassword] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  if (!open) return null;

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (!password) {
      setError('Введите пароль для подтверждения.');
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await onSubmit(password);
      setPassword('');
    } catch (err) {
      setError(errorMessage(err instanceof ApiError ? err : err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      title="Подтверждение личности (step-up)"
      onClose={() => {
        setPassword('');
        setError(null);
        onClose();
      }}
      footer={
        <>
          <Button
            variant="secondary"
            onClick={() => {
              setPassword('');
              setError(null);
              onClose();
            }}
            disabled={busy}
          >
            Отмена
          </Button>
          <Button type="submit" form="step-up-form" busy={busy}>
            Подтвердить
          </Button>
        </>
      }
    >
      <p>
        Критическое действие требует свежего подтверждения (не старше 30 минут). Введите пароль аккаунта — пароль
        используется только для этого запроса и не сохраняется.
      </p>
      <form id="step-up-form" onSubmit={submit} className="form">
        <Field label="Пароль" htmlFor="step-up-password">
          <input
            id="step-up-password"
            type="password"
            autoComplete="current-password"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            disabled={busy}
          />
        </Field>
        {error && <ErrorBanner error={error} />}
      </form>
    </Modal>
  );
}
