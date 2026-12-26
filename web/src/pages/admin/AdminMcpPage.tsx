import { useCallback, useEffect, useMemo, useState } from 'react';
import type { MCPAdminOverview, MCPAdminToken } from '../../api/types';
import { useAuth } from '../../auth/AuthContext';
import { AdminLayout } from '../../components/AdminLayout';
import { StepUpDialog } from '../../components/StepUpDialog';
import { ConfirmDialog, EmptyState, ErrorBanner, Spinner } from '../../components/ui';
import { Badge, Btn, Icon, NoticeBox } from '../../ds/ui';
import { useAdminAction } from '../../hooks/useAdminAction';
import { formatDateTime, shortId } from '../../lib/format';

type StatusFilter = '' | 'active' | 'revoked' | 'expired';

const TOKEN_STATUS: Record<MCPAdminToken['status'], { label: string; tone: 'success' | 'neutral' | 'danger' }> = {
  active: { label: 'активен', tone: 'success' },
  revoked: { label: 'отозван', tone: 'neutral' },
  expired: { label: 'истёк', tone: 'danger' },
};

function userStatusTone(status: string): 'success' | 'warning' | 'danger' | 'neutral' {
  if (status === 'active') return 'success';
  if (status === 'pending_approval') return 'warning';
  return 'neutral';
}

export function AdminMcpPage() {
  const { api } = useAuth();
  const action = useAdminAction();
  const [overview, setOverview] = useState<MCPAdminOverview | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<unknown>(null);
  const [statusFilter, setStatusFilter] = useState<StatusFilter>('');
  const [search, setSearch] = useState('');
  const [revokeTarget, setRevokeTarget] = useState<MCPAdminToken | null>(null);
  const [revokeReason, setRevokeReason] = useState('');
  const [resultNotice, setResultNotice] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoadError(null);
    try {
      const res = await api.adminMcpOverview();
      setOverview(res);
    } catch (err) {
      setLoadError(err);
    } finally {
      setLoading(false);
    }
  }, [api]);

  useEffect(() => {
    void load();
  }, [load]);

  const items = overview?.items ?? [];
  const stats = overview?.stats;

  const visibleItems = useMemo(() => {
    const q = search.trim().toLowerCase();
    return items.filter((t) => {
      if (statusFilter && t.status !== statusFilter) return false;
      if (!q) return true;
      return [t.name, t.id, t.login, t.user_id, t.login].join(' ').toLowerCase().includes(q);
    });
  }, [items, statusFilter, search]);

  const handleRevoke = () => {
    if (!revokeTarget) return;
    const target = revokeTarget;
    const reason = revokeReason.trim();
    setRevokeTarget(null);
    setRevokeReason('');
    setResultNotice(null);
    void action.run(async () => {
      await api.adminRevokeMcpToken(target.id, { confirm: true, ...(reason ? { reason } : {}) });
      setResultNotice(
        `MCP-токен «${target.name}» пользователя ${target.login} отозван; ожидающие заявки токена истекли.`,
      );
      await load();
    });
  };

  return (
    <AdminLayout
      title="MCP-агенты"
      eyebrow="Админка / MCP"
      description="Все MCP-токены пользователей и статистика использования: запросы агентов, заявки на создание ключей, последняя активность. Админский отзыв токена требует step-up и подтверждения."
      actions={
        <Btn variant="secondary" size="sm" icon="refresh" onClick={() => void load()} busy={loading}>
          Обновить
        </Btn>
      }
    >
      <div className="ad-metrics" data-testid="admin-mcp-metrics">
        <div className="ad-metric">
          <span className="ad-metric__icon" aria-hidden="true">
            <Icon name="key" />
          </span>
          <div className="ad-metric__body">
            <div className="ad-metric__value">{stats?.active_tokens ?? 0}</div>
            <span className="ad-metric__label">
              Активных токенов · всего {stats?.total_tokens ?? 0}
            </span>
          </div>
        </div>
        <div className="ad-metric">
          <span className="ad-metric__icon ad-metric__icon--teal" aria-hidden="true">
            <Icon name="activity" />
          </span>
          <div className="ad-metric__body">
            <div className="ad-metric__value">{stats?.total_calls ?? 0}</div>
            <span className="ad-metric__label">
              Запросов агентов · за 24ч {stats?.calls_24h ?? 0}
            </span>
          </div>
        </div>
        <div className="ad-metric">
          <span className="ad-metric__icon ad-metric__icon--success" aria-hidden="true">
            <Icon name="circle-check" />
          </span>
          <div className="ad-metric__body">
            <div className="ad-metric__value">{stats?.actions_total ?? 0}</div>
            <span className="ad-metric__label">
              Заявок · за 24ч {stats?.actions_24h ?? 0} · подтверждено {stats?.actions_accepted ?? 0}
            </span>
          </div>
        </div>
        <div className="ad-metric">
          <span className="ad-metric__icon ad-metric__icon--warning" aria-hidden="true">
            <Icon name="clock" />
          </span>
          <div className="ad-metric__body">
            <div className="ad-metric__value">{stats?.actions_pending ?? 0}</div>
            <span className="ad-metric__label">
              Ждут подтверждения · ошибок {stats?.actions_failed ?? 0}
            </span>
          </div>
        </div>
      </div>

      <div className="toolbar">
        <div className="row row--wrap">
          <label className="inline-field">
            <span>Статус токена:</span>
            <select
              value={statusFilter}
              onChange={(e) => setStatusFilter(e.target.value as StatusFilter)}
              aria-label="Фильтр по статусу токена"
            >
              <option value="">Все</option>
              <option value="active">активные</option>
              <option value="revoked">отозванные</option>
              <option value="expired">истёкшие</option>
            </select>
          </label>
          <span className="muted small">
            Показано {visibleItems.length} из {items.length}
          </span>
        </div>
        <div style={{ position: 'relative', flex: '1 1 220px', maxWidth: 360 }}>
          <Icon
            name="search"
            style={{ position: 'absolute', left: 11, top: '50%', transform: 'translateY(-50%)', width: 15, height: 15, color: 'var(--color-text-muted)' }}
          />
          <input
            className="input"
            type="search"
            placeholder="Логин, имя токена или id"
            aria-label="Поиск по MCP-токенам"
            style={{ paddingLeft: 34, width: '100%' }}
            value={search}
            onChange={(e) => setSearch(e.target.value)}
          />
        </div>
      </div>

      <div className="card stack" data-testid="admin-mcp-tool-usage">
        <div className="row row--between row--wrap">
          <div>
            <h3 style={{ margin: 0 }}>Использование инструментов</h3>
            <p className="muted small" style={{ margin: 0 }}>
              Вызовы agent API по методам (накопительно, по журналу аудита <code>mcp_agent.call</code>).
            </p>
          </div>
          <Badge tone="info">{overview?.tool_usage?.reduce((sum, u) => sum + u.calls, 0) ?? 0} вызовов</Badge>
        </div>
        {!overview?.tool_usage?.length ? (
          <p className="muted small" style={{ margin: 0 }}>
            Вызовов агентов пока нет.
          </p>
        ) : (
          <div className="row row--wrap">
            {overview.tool_usage.map((u) => (
              <Badge key={u.tool} tone="neutral">
                <code>{u.tool}</code> · {u.calls}
              </Badge>
            ))}
          </div>
        )}
      </div>

      {resultNotice && <NoticeBox tone="success">{resultNotice}</NoticeBox>}
      {action.error !== null && <ErrorBanner error={action.error} title="Действие не выполнено:" />}
      {loadError !== null && <ErrorBanner error={loadError} title="Не удалось загрузить MCP-сводку:" />}

      {loading && !overview ? (
        <Spinner label="Загружаем MCP-токены и статистику…" />
      ) : visibleItems.length === 0 ? (
        <EmptyState>{items.length === 0 ? 'MCP-токенов пока нет.' : 'По фильтру токенов нет.'}</EmptyState>
      ) : (
        <div className="table-wrap card" style={{ padding: 0 }}>
          <table className="table" data-testid="admin-mcp-table">
            <thead>
              <tr>
                <th>Токен</th>
                <th>Пользователь</th>
                <th>Статус</th>
                <th>Создан / истекает</th>
                <th>Последнее использование</th>
                <th>Запросы</th>
                <th>Заявки агента</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {visibleItems.map((t) => {
                const st = TOKEN_STATUS[t.status] ?? { label: t.status, tone: 'neutral' as const };
                return (
                  <tr key={t.id} data-testid={`admin-mcp-token-${t.id}`}>
                    <td>
                      <strong>{t.name}</strong>
                      <div className="muted small">
                        <code>{shortId(t.id, 12)}</code>
                      </div>
                    </td>
                    <td>
                      <strong>{t.login}</strong>
                      <div className="row row--wrap" style={{ gap: 4, marginTop: 2 }}>
                        <Badge tone={t.role === 'admin' ? 'gold' : 'neutral'}>{t.role}</Badge>
                        <Badge tone={userStatusTone(t.user_status)}>{t.user_status}</Badge>
                      </div>
                    </td>
                    <td>
                      <Badge tone={st.tone} dot>
                        {st.label}
                      </Badge>
                      {t.revoked_at && <div className="muted small">отозван {formatDateTime(t.revoked_at)}</div>}
                    </td>
                    <td>
                      <div className="small">{formatDateTime(t.created_at)}</div>
                      <div className="muted small">до {formatDateTime(t.expires_at)}</div>
                    </td>
                    <td>{formatDateTime(t.last_used_at, 'не использовался')}</td>
                    <td>
                      <strong>{t.call_count}</strong>
                    </td>
                    <td>
                      <div className="small">
                        всего {t.actions_total} · ждут {t.actions_pending} · ок {t.actions_accepted}
                      </div>
                      <div className="muted small">
                        ошибок {t.actions_failed} · отклонено {t.actions_rejected} · истекло {t.actions_expired}
                      </div>
                    </td>
                    <td>
                      {t.status !== 'revoked' ? (
                        <Btn
                          variant="ghost"
                          size="sm"
                          icon="trash"
                          disabled={action.busy}
                          onClick={() => {
                            setRevokeReason('');
                            setRevokeTarget(t);
                          }}
                        >
                          Отозвать
                        </Btn>
                      ) : (
                        <span className="muted small">—</span>
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}

      <p className="muted small">
        Сырые MCP-токены и их хеши в админке не показываются: CP хранит только SHA-256. Статистика запросов ведётся по
        счётчику токена, статистика заявок — по таблице MCP-действий; секреты и содержимое ключей сюда не попадают.
        {overview ? ` Сводка на ${formatDateTime(overview.generated_at)}.` : ''}
      </p>

      {revokeTarget && (
        <ConfirmDialog
          title={`Отозвать MCP-токен «${revokeTarget.name}»?`}
          confirmLabel="Отозвать токен"
          danger
          busy={action.busy}
          onClose={() => {
            setRevokeTarget(null);
            setRevokeReason('');
          }}
          onConfirm={handleRevoke}
        >
          <p>
            Пользователь <strong>{revokeTarget.login}</strong> ({revokeTarget.user_id}). Токен сразу перестанет
            работать, а его ожидающие заявки на создание ключей будут помечены как истёкшие. Действие попадёт в аудит.
          </p>
          <div className="field">
            <label className="field__label" htmlFor="mcp-revoke-reason">
              Причина отзыва (необязательно)
            </label>
            <input
              className="input"
              id="mcp-revoke-reason"
              type="text"
              maxLength={500}
              value={revokeReason}
              onChange={(e) => setRevokeReason(e.target.value)}
            />
          </div>
        </ConfirmDialog>
      )}

      <StepUpDialog open={action.stepUpOpen} onClose={action.closeStepUp} onSubmit={action.submitStepUp} />
    </AdminLayout>
  );
}
