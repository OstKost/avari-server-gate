import type { Operation } from '../api/types';
import { ErrorBanner, Spinner } from './ui';

const OP_STATUS_LABELS: Record<Operation['status'], string> = {
  pending: 'в очереди',
  dispatched: 'отправлена на узел (ожидает подтверждения)',
  applied: 'выполнена',
  failed: 'ошибка',
  unknown: 'состояние неизвестно',
};

const OP_TYPE_LABELS: Record<Operation['type'], string> = {
  create_profile: 'Создание профиля',
  rotate_profile: 'Ротация ключа',
  revoke_profile: 'Отзыв профиля',
  approve_registration: 'Одобрение заявки',
  switch_cascade_exit: 'Переключение активного Exit',
  gate_bootstrap: 'Bootstrap Gate',
};

export function OperationProgress({
  operation,
  error,
  pending,
  onStop,
}: {
  operation: Operation | null;
  error: unknown;
  pending: boolean;
  onStop?: () => void;
}) {
  if (!operation && !error && !pending) return null;
  return (
    <div className="operation-progress" role="status" aria-live="polite" data-operation-status={operation?.status ?? 'loading'}>
      {pending && !operation && <Spinner label="Отслеживаем операцию…" />}
      {operation && (
        <div className="operation-row">
          <span className="operation-title">{OP_TYPE_LABELS[operation.type]}</span>
          <span className={`badge badge-${operation.status === 'applied' ? 'success' : operation.status === 'failed' ? 'danger' : 'warning'}`}>
            {OP_STATUS_LABELS[operation.status]}
          </span>
          <span className="muted">
            operation_id: <code>{operation.operation_id}</code> · попыток: {operation.attempts}
          </span>
          {operation.error && (
            <span className="operation-error">
              {operation.error.code}: {operation.error.message}
            </span>
          )}
          {pending && operation.status !== 'applied' && operation.status !== 'failed' && (
            <span className="muted">
              {operation.status === 'dispatched'
                ? ' Узел недоступен — операция остаётся в очереди до восстановления связи.'
                : ''}
            </span>
          )}
          {pending && onStop && (
            <button type="button" className="link-btn" onClick={onStop}>
              Остановить ожидание
            </button>
          )}
        </div>
      )}
      {error !== null && error !== undefined && <ErrorBanner error={error} title="Не удалось получить статус операции:" />}
    </div>
  );
}
