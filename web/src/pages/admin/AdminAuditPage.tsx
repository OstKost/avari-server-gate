import { JournalId, JournalRow } from '../../components/admin/JournalRows';
import { useCallback, useEffect, useState } from 'react';
import type { AuditEvent } from '../../api/types';
import { useAuth } from '../../auth/AuthContext';
import { useMediaQuery } from '../../hooks/useMediaQuery';
import { AdminLayout } from '../../components/AdminLayout';
import { ErrorBanner, Spinner, EmptyState } from '../../components/ui';
import { Badge, Btn, Icon } from '../../ds/ui';
import { formatDateTime, shortId } from '../../lib/format';
import { useRouter } from '../../lib/router';

export function AdminAuditPage() {
  const { api } = useAuth();
  const compact = useMediaQuery('(max-width: 760px)');
  const { search: locationSearch } = useRouter();
  const urlQuery = new URLSearchParams(locationSearch).get('q') ?? '';
  const [items, setItems] = useState<AuditEvent[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<unknown>(null);
  const [actionFilter, setActionFilter] = useState(urlQuery);

  useEffect(() => {
    if (urlQuery) setActionFilter(urlQuery);
  }, [urlQuery]);

  const load = useCallback(async () => {
    setError(null);
    setLoading(true);
    try {
      const res = await api.adminListAudit(actionFilter.trim() ? { action: actionFilter.trim() } : {});
      setItems(res.items);
    } catch (err) {
      setError(err);
    } finally {
      setLoading(false);
    }
  }, [api, actionFilter]);

  useEffect(() => {
    void load();
  }, [load]);

  return (
    <AdminLayout
      title="Журнал аудита"
      eyebrow="Админка / Аудит"
      description="События содержат актора, действие, цель, operation_id, результат и request_id; секреты и payload не логируются."
      actions={
        <Btn variant="secondary" size="sm" icon="refresh" onClick={() => void load()} busy={loading}>
          Обновить
        </Btn>
      }
    >
      <div className="toolbar">
        <label className="inline-field">
          <span>Действие:</span>
          <input
            type="text"
            placeholder="например, cascade.switch"
            value={actionFilter}
            onChange={(e) => setActionFilter(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter') void load();
            }}
            aria-label="Фильтр по действию"
          />
        </label>
      </div>
      {error !== null && <ErrorBanner error={error} title="Не удалось загрузить аудит:" />}
      {loading && items.length === 0 ? (
        <Spinner label="Загружаем аудит…" />
      ) : items.length === 0 ? (
        <EmptyState>Событий аудита нет.</EmptyState>
      ) : compact ? (
        <div className="stack stack--sm">
          {items.map((event) => (
            <JournalRow key={event.audit_id} summary={<>
              <strong>{event.action}</strong>
              <Badge tone={event.result === 'success' ? 'success' : event.result === 'denied' ? 'warning' : 'danger'}>
                {event.result === 'success' ? 'Успешно' : event.result === 'denied' ? 'Отказано' : 'Ошибка'}
              </Badge>
              <span className="small muted">{event.actor.login ?? shortId(event.actor.user_id)} · {formatDateTime(event.at)}</span>
            </>} fields={[
              ['Роль', event.actor.role],
              ['Цель', `${event.target.type}: ${event.target.id}`],
              ['Операция', <JournalId value={event.operation_id} />],
              ['Запрос', <JournalId value={event.request_id} />],
              ['Метаданные', event.metadata && <code>{JSON.stringify(event.metadata)}</code>],
            ]} />
          ))}
        </div>
      ) : (
        <div className="table-wrap card" style={{ padding: 0 }}>
          <table className="table">
            <thead>
              <tr>
                <th>Время</th>
                <th>Актор</th>
                <th>Действие</th>
                <th>Цель</th>
                <th>Результат</th>
                <th>operation_id</th>
                <th>request_id</th>
                <th>Метаданные</th>
              </tr>
            </thead>
            <tbody>
              {items.map((event) => (
                <tr key={event.audit_id}>
                  <td>{formatDateTime(event.at)}</td>
                  <td>
                    {event.actor.login ?? shortId(event.actor.user_id)}{' '}
                    {event.actor.role && (
                      <Badge tone={event.actor.role === 'admin' ? 'info' : 'neutral'}>{event.actor.role}</Badge>
                    )}
                  </td>
                  <td>
                    <code>{event.action}</code>
                  </td>
                  <td>
                    {event.target.type}: {event.target.id}
                  </td>
                  <td>
                    <Badge
                      tone={
                        event.result === 'success'
                          ? 'success'
                          : event.result === 'denied'
                            ? 'warning'
                            : 'danger'
                      }
                    >
                      {event.result}
                    </Badge>
                  </td>
                  <td>{event.operation_id ? <code title={event.operation_id}>{shortId(event.operation_id, 10)}</code> : '—'}</td>
                  <td>
                    <code>{event.request_id}</code>
                  </td>
                  <td>
                    {event.metadata ? <code className="metadata-json">{JSON.stringify(event.metadata)}</code> : '—'}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <p className="small muted row">
        <Icon name="shield-check" />
        Журнал только для чтения: записи аудита неизменяемы, секреты и payload не записываются.
      </p>
    </AdminLayout>
  );
}
