import { JournalId, JournalRow } from '../../components/admin/JournalRows';
import { Dropdown } from '../../ds/Dropdown';
import { useCallback, useEffect, useState } from 'react';
import type { Operation } from '../../api/types';
import { useAuth } from '../../auth/AuthContext';
import { useMediaQuery } from '../../hooks/useMediaQuery';
import { AdminLayout } from '../../components/AdminLayout';
import { ErrorBanner, Spinner, EmptyState } from '../../components/ui';
import { Badge, Btn, Icon } from '../../ds/ui';
import { formatDateTime, shortId } from '../../lib/format';
import { useRouter } from '../../lib/router';

const OP_STATUS_TONE: Record<string, 'success' | 'warning' | 'danger' | 'info' | 'neutral'> = {
  applied: 'success',
  pending: 'warning',
  dispatched: 'info',
  failed: 'danger',
  unknown: 'neutral',
};

const OP_STATUS_LABEL = {
  pending: 'В очереди',
  dispatched: 'Отправлена',
  applied: 'Выполнена',
  failed: 'Ошибка',
  unknown: 'Результат неизвестен',
} satisfies Record<Operation['status'], string>;

const OP_TYPE_LABEL: Record<string, string> = {
  create_profile: 'Создание профиля',
  rotate_profile: 'Ротация ключа',
  revoke_profile: 'Отзыв профиля',
  approve_registration: 'Одобрение заявки',
  switch_cascade_exit: 'Переключение активного Exit',
  gate_bootstrap: 'Bootstrap Gate',
};

export function AdminOperationsPage() {
  const { api } = useAuth();
  const compact = useMediaQuery('(max-width: 760px)');
  const { search: locationSearch } = useRouter();
  const urlQuery = new URLSearchParams(locationSearch).get('q') ?? '';
  const [items, setItems] = useState<Operation[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<unknown>(null);
  const [status, setStatus] = useState('');
  const [typeFilter, setTypeFilter] = useState('');
  const [search, setSearch] = useState(urlQuery);

  useEffect(() => {
    if (urlQuery) setSearch(urlQuery);
  }, [urlQuery]);

  const load = useCallback(async () => {
    setError(null);
    setLoading(true);
    try {
      const res = await api.adminListOperations({
        ...(status ? { status } : {}),
        ...(typeFilter ? { type: typeFilter } : {}),
        ...(search.trim() ? { q: search.trim() } : {}),
      });
      setItems(res.items);
    } catch (err) {
      setError(err);
    } finally {
      setLoading(false);
    }
  }, [api, status, typeFilter, search]);

  useEffect(() => {
    void load();
  }, [load]);

  return (
    <AdminLayout
      title="Операции"
      eyebrow="Админка / Журнал outbox"
      description="Наблюдение за асинхронными операциями outbox (202 + operation_id). Секретов и payload в операциях нет."
      actions={
        <Btn variant="secondary" size="sm" icon="refresh" onClick={() => void load()} busy={loading}>
          Обновить
        </Btn>
      }
    >
      <div className="toolbar">
        <label className="inline-field">
          <span>Поиск:</span>
          <input
            type="search"
            placeholder="ID, тип, узел, ошибка"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            aria-label="Поиск операций"
          />
        </label>
        <div className="inline-field">
          <span>Статус:</span>
          <Dropdown value={status} onValueChange={setStatus} aria-label="Фильтр по статусу операции">
            <option value="">Все</option>
            <option value="pending">{OP_STATUS_LABEL.pending}</option>
            <option value="dispatched">{OP_STATUS_LABEL.dispatched}</option>
            <option value="applied">{OP_STATUS_LABEL.applied}</option>
            <option value="failed">{OP_STATUS_LABEL.failed}</option>
            <option value="unknown">{OP_STATUS_LABEL.unknown}</option>
          </Dropdown>
        </div>
        <div className="inline-field">
          <span>Тип:</span>
          <Dropdown value={typeFilter} onValueChange={setTypeFilter} aria-label="Фильтр по типу операции">
            <option value="">Все</option>
            {Object.entries(OP_TYPE_LABEL).map(([value, label]) => (
              <option key={value} value={value}>
                {label}
              </option>
            ))}
          </Dropdown>
        </div>
      </div>
      {error !== null && <ErrorBanner error={error} title="Не удалось загрузить операции:" />}
      {loading && items.length === 0 ? (
        <Spinner label="Загружаем операции…" />
      ) : items.length === 0 ? (
        <EmptyState>Операций нет.</EmptyState>
      ) : compact ? (
        <div className="stack stack--sm">
          {items.map((op) => (
            <JournalRow key={op.operation_id} summary={<>
              <strong>{OP_TYPE_LABEL[op.type] ?? op.type}</strong>
              <Badge tone={OP_STATUS_TONE[op.status]} dot>{OP_STATUS_LABEL[op.status]}</Badge>
              <span className="small muted">
                {op.profile_id ? `Профиль ${shortId(op.profile_id)} · ` : op.node_id ? `Узел ${shortId(op.node_id)} · ` : ''}
                {formatDateTime(op.created_at)}
              </span>
            </>} fields={[
              ['Операция', <JournalId value={op.operation_id} />],
              ['Тип и статус', <code>{op.type} · {op.status}</code>],
              ['Профиль', <JournalId value={op.profile_id} />],
              ['Узел', <JournalId value={op.node_id} />],
              ['Протокол', op.protocol],
              ['Попыток', op.attempts],
              ['Ошибка', op.error && `${op.error.code}: ${op.error.message}`],
              ['Обновлена', formatDateTime(op.updated_at)],
            ]} />
          ))}
        </div>
      ) : (
        <div className="table-wrap card" style={{ padding: 0 }}>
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
                  <td>
                    {OP_TYPE_LABEL[op.type] ?? op.type} <span className="mono xs muted">{op.type}</span>
                  </td>
                  <td>
                    <Badge tone={OP_STATUS_TONE[op.status] ?? 'neutral'} dot>
                      {OP_STATUS_LABEL[op.status] ?? op.status}
                    </Badge>
                  </td>
                  <td>{op.profile_id ? <code title={op.profile_id}>{shortId(op.profile_id, 10)}</code> : '—'}</td>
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
      <p className="small muted row">
        <Icon name="shield-check" />
        Идемпотентность: повторная отправка с тем же Idempotency-Key не создаёт дубль — возвращается исходный
        operation_id. Секреты и payload в операциях не хранятся.
      </p>
    </AdminLayout>
  );
}
