import { useCallback, useEffect, useState } from 'react';
import type { Operation } from '../../api/types';
import { useAuth } from '../../auth/AuthContext';
import { AdminLayout } from '../../components/AdminLayout';
import { Badge, Button, EmptyState, ErrorBanner, Spinner } from '../../components/ui';
import { formatDateTime, shortId } from '../../lib/format';

export function AdminOperationsPage() {
  const { api } = useAuth();
  const [items, setItems] = useState<Operation[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<unknown>(null);
  const [status, setStatus] = useState('');

  const load = useCallback(async () => {
    setError(null);
    try {
      const res = await api.adminListOperations(status ? { status } : {});
      setItems(res.items);
    } catch (err) {
      setError(err);
    } finally {
      setLoading(false);
    }
  }, [api, status]);

  useEffect(() => {
    setLoading(true);
    void load();
  }, [load]);

  return (
    <AdminLayout title="Операции" description="Наблюдение за асинхронными операциями outbox (202 + operation_id). Секретов и payload в операциях нет.">
      <div className="toolbar">
        <label className="inline-field">
          <span>Статус:</span>
          <select value={status} onChange={(e) => setStatus(e.target.value)} aria-label="Фильтр по статусу операции">
            <option value="">Все</option>
            <option value="pending">pending</option>
            <option value="dispatched">dispatched</option>
            <option value="applied">applied</option>
            <option value="failed">failed</option>
            <option value="unknown">unknown</option>
          </select>
        </label>
        <Button variant="secondary" size="sm" onClick={() => void load()} busy={loading}>
          Обновить
        </Button>
      </div>
      {error !== null && <ErrorBanner error={error} title="Не удалось загрузить операции:" />}
      {loading && items.length === 0 ? (
        <Spinner label="Загружаем операции…" />
      ) : items.length === 0 ? (
        <EmptyState>Операций нет.</EmptyState>
      ) : (
        <div className="table-wrap card">
          <table className="table">
            <thead>
              <tr>
                <th>operation_id</th>
                <th>Тип</th>
                <th>Статус</th>
                <th>Профиль</th>
                <th>Узел</th>
                <th>Протокол</th>
                <th>Попыток</th>
                <th>Ошибка</th>
                <th>Создана</th>
                <th>Обновлена</th>
              </tr>
            </thead>
            <tbody>
              {items.map((op) => (
                <tr key={op.operation_id}>
                  <td title={op.operation_id}>
                    <code>{shortId(op.operation_id, 12)}</code>
                  </td>
                  <td>{op.type}</td>
                  <td>
                    <Badge
                      tone={
                        op.status === 'applied'
                          ? 'success'
                          : op.status === 'failed'
                            ? 'danger'
                            : op.status === 'unknown'
                              ? 'warning'
                              : 'info'
                      }
                    >
                      {op.status}
                    </Badge>
                  </td>
                  <td>
                    {op.profile_id ? (
                      <code title={op.profile_id}>{shortId(op.profile_id, 10)}</code>
                    ) : (
                      '—'
                    )}
                  </td>
                  <td>{op.node_id ? <code title={op.node_id}>{shortId(op.node_id, 10)}</code> : '—'}</td>
                  <td>{op.protocol ?? '—'}</td>
                  <td>{op.attempts}</td>
                  <td>{op.error ? `${op.error.code}: ${op.error.message}` : '—'}</td>
                  <td>{formatDateTime(op.created_at)}</td>
                  <td>{formatDateTime(op.updated_at)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </AdminLayout>
  );
}
