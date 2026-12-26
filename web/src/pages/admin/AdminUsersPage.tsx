import { useCallback, useEffect, useMemo, useState } from 'react';
import { useAuth } from '../../auth/AuthContext';
import { AdminLayout } from '../../components/AdminLayout';
import { ConfirmDialog, ErrorBanner, Spinner, EmptyState } from '../../components/ui';
import { Badge, Btn, Chip, Icon, NoticeBox, Sheet } from '../../ds/ui';
import { useAdminAction } from '../../hooks/useAdminAction';
import { formatDateTime, shortId } from '../../lib/format';
import type { AdminUser, RecoveryCodeResponse } from '../../api/types';

const STATUS_LABELS: Record<string, string> = {
  pending_approval: 'ожидает одобрения',
  active: 'активен',
  rejected: 'отклонён',
  suspended: 'приостановлен',
};

function statusTone(status: string): 'success' | 'warning' | 'danger' | 'neutral' {
  if (status === 'active') return 'success';
  if (status === 'pending_approval') return 'warning';
  if (status === 'rejected' || status === 'suspended') return 'danger';
  return 'neutral';
}

export function AdminUsersPage() {
  const { api } = useAuth();
  const action = useAdminAction();
  const [users, setUsers] = useState<AdminUser[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<unknown>(null);
  const [roleFilter, setRoleFilter] = useState('');
  const [statusFilter, setStatusFilter] = useState('');
  const [search, setSearch] = useState('');
  const [editTarget, setEditTarget] = useState<AdminUser | null>(null);
  const [editRole, setEditRole] = useState<'user' | 'admin'>('user');
  const [editBillingRole, setEditBillingRole] = useState<'standard' | 'premium' | 'exclusive'>('standard');
  const [editStatus, setEditStatus] = useState('active');
  const [editMaxActive, setEditMaxActive] = useState('');
  const [editMaxPerProtocol, setEditMaxPerProtocol] = useState('');
  const [resetTarget, setResetTarget] = useState<AdminUser | null>(null);
  const [revokeTarget, setRevokeTarget] = useState<AdminUser | null>(null);
  const [recovery, setRecovery] = useState<{ data: RecoveryCodeResponse; cacheControl: string | null } | null>(null);
  const [resultNotice, setResultNotice] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoadError(null);
    try {
      const res = await api.adminListUsers({
        ...(roleFilter ? { role: roleFilter } : {}),
        ...(statusFilter ? { status: statusFilter } : {}),
      });
      setUsers(res.items);
    } catch (err) {
      setLoadError(err);
    } finally {
      setLoading(false);
    }
  }, [api, roleFilter, statusFilter]);

  useEffect(() => {
    setLoading(true);
    void load();
  }, [load]);

  const visibleUsers = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return users;
    return users.filter((u) => [u.login, u.user_id, u.telegram?.telegram_username ?? '', u.telegram?.telegram_user_id ?? ''].join(' ').toLowerCase().includes(q));
  }, [users, search]);

  const totals = useMemo(
    () => ({
      all: users.length,
      admins: users.filter((u) => u.role === 'admin').length,
      active: users.filter((u) => u.status === 'active').length,
      pending: users.filter((u) => u.status === 'pending_approval').length,
    }),
    [users],
  );

  const openEdit = (user: AdminUser) => {
    setEditTarget(user);
    setEditRole(user.role);
    setEditBillingRole(user.billing_role ?? 'standard');
    setEditStatus(user.status);
    setEditMaxActive(user.quota_override?.max_active_profiles?.toString() ?? '');
    setEditMaxPerProtocol(user.quota_override?.max_per_protocol?.toString() ?? '');
  };

  const handleSaveEdit = () => {
    if (!editTarget) return;
    const target = editTarget;
    const maxActive = editMaxActive.trim() ? Number(editMaxActive) : null;
    const maxPer = editMaxPerProtocol.trim() ? Number(editMaxPerProtocol) : null;
    setEditTarget(null);
    setResultNotice(null);
    void action.run(async () => {
      await api.adminUpdateUser(target.user_id, {
        confirm: true,
        expected_revision: target.revision,
        role: editRole,
        billing_role: editBillingRole,
        status: editStatus as AdminUser['status'],
        ...(maxActive !== null || maxPer !== null
          ? { quota_override: { max_active_profiles: maxActive, max_per_protocol: maxPer } }
          : {}),
      });
      setResultNotice(`Пользователь ${target.login} обновлён.`);
      await load();
    });
  };

  const handleResetCode = () => {
    if (!resetTarget) return;
    const target = resetTarget;
    setResetTarget(null);
    setResultNotice(null);
    void action.run(async () => {
      const res = await api.adminIssueRecoveryCode(target.user_id, { confirm: true });
      setRecovery({ data: res.data, cacheControl: res.cacheControl });
      setResultNotice(`Одноразовый код восстановления для ${target.login} выдан.`);
    });
  };

  const handleRevokeSessions = () => {
    if (!revokeTarget) return;
    const target = revokeTarget;
    setRevokeTarget(null);
    setResultNotice(null);
    void action.run(async () => {
      const res = await api.adminRevokeUserSessions(target.user_id, { confirm: true });
      setResultNotice(`Сессии ${target.login} отозваны: ${res.revoked_sessions}.`);
      await load();
    });
  };

  return (
    <AdminLayout
      title="Пользователи и роли"
      eyebrow="Админка / Пользователи"
      description="Роли, статусы, квоты, одноразовые коды восстановления и отзыв сессий. Все мутации требуют step-up и confirm: true."
      actions={
        <Btn variant="secondary" size="sm" icon="refresh" onClick={() => void load()} busy={loading}>
          Обновить
        </Btn>
      }
    >
      <div className="ad-metrics">
        <div className="ad-metric">
          <span className="ad-metric__icon" aria-hidden="true">
            <Icon name="users" />
          </span>
          <div className="ad-metric__body">
            <div className="ad-metric__value">{totals.all}</div>
            <span className="ad-metric__label">Всего пользователей</span>
          </div>
        </div>
        <div className="ad-metric">
          <span className="ad-metric__icon ad-metric__icon--teal" aria-hidden="true">
            <Icon name="shield" />
          </span>
          <div className="ad-metric__body">
            <div className="ad-metric__value">{totals.admins}</div>
            <span className="ad-metric__label">Администраторов</span>
          </div>
        </div>
        <div className="ad-metric">
          <span className="ad-metric__icon ad-metric__icon--success" aria-hidden="true">
            <Icon name="circle-check" />
          </span>
          <div className="ad-metric__body">
            <div className="ad-metric__value">{totals.active}</div>
            <span className="ad-metric__label">Активных</span>
          </div>
        </div>
        <div className="ad-metric">
          <span className="ad-metric__icon ad-metric__icon--warning" aria-hidden="true">
            <Icon name="clock" />
          </span>
          <div className="ad-metric__body">
            <div className="ad-metric__value">{totals.pending}</div>
            <span className="ad-metric__label">Ожидают одобрения</span>
          </div>
        </div>
      </div>

      <div className="toolbar">
        <div className="row row--wrap">
          <label className="inline-field">
            <span>Роль:</span>
            <select value={roleFilter} onChange={(e) => setRoleFilter(e.target.value)} aria-label="Фильтр по роли">
              <option value="">Все</option>
              <option value="user">user</option>
              <option value="admin">admin</option>
            </select>
          </label>
          <label className="inline-field">
            <span>Статус:</span>
            <select value={statusFilter} onChange={(e) => setStatusFilter(e.target.value)} aria-label="Фильтр по статусу">
              <option value="">Все</option>
              <option value="active">активен</option>
              <option value="pending_approval">ожидает одобрения</option>
              <option value="rejected">отклонён</option>
              <option value="suspended">приостановлен</option>
            </select>
          </label>
        </div>
        <div style={{ position: 'relative', flex: '1 1 220px', maxWidth: 320 }}>
          <Icon
            name="search"
            style={{ position: 'absolute', left: 11, top: '50%', transform: 'translateY(-50%)', width: 15, height: 15, color: 'var(--color-text-muted)' }}
          />
          <input
            className="input"
            type="search"
            placeholder="Логин или Telegram"
            aria-label="Поиск пользователей"
            style={{ paddingLeft: 34, width: '100%' }}
            value={search}
            onChange={(e) => setSearch(e.target.value)}
          />
        </div>
      </div>

      {resultNotice && <NoticeBox tone="success">{resultNotice}</NoticeBox>}
      {action.error !== null && <ErrorBanner error={action.error} title="Действие не выполнено:" />}
      {loadError !== null && <ErrorBanner error={loadError} title="Не удалось загрузить пользователей:" />}

      {loading && users.length === 0 ? (
        <Spinner label="Загружаем пользователей…" />
      ) : visibleUsers.length === 0 ? (
        <EmptyState>Пользователей нет.</EmptyState>
      ) : (
        <div className="ad-node-grid">
          {visibleUsers.map((u) => (
            <article key={u.user_id} className="card ad-node ad-user-card" data-testid={`user-${u.login}`}>
              <div className="ad-node__head">
                <div className="ad-node__id">
                  <span className="avatar" aria-hidden="true">
                    {(u.login[0] ?? 'U').toUpperCase()}
                  </span>
                  <div>
                    <h3 className="ad-node__name">{u.login}</h3>
                    <div className="ad-node__country">
                      user_id <code>{shortId(u.user_id, 12)}</code> · revision {u.revision}
                    </div>
                  </div>
                </div>
                <div className="row row--wrap" style={{ gap: 5 }}>
                  <Badge tone={u.role === 'admin' ? 'gold' : 'neutral'}>{u.role}</Badge>
                  <Badge tone={statusTone(u.status)} dot>
                    {STATUS_LABELS[u.status] ?? u.status}
                  </Badge>
                </div>
              </div>

              <div className="meta-grid">
                <div>
                  <dt>Telegram</dt>
                  <dd>
                    {u.telegram?.linked
                      ? `${u.telegram.telegram_user_id}${u.telegram.telegram_username ? ` (@${u.telegram.telegram_username})` : ''}`
                      : 'не привязан'}
                  </dd>
                </div>
                <div>
                  <dt>Активные профили</dt>
                  <dd>{u.active_profiles}</dd>
                </div>
                <div>
                  <dt>Passkeys</dt>
                  <dd>{u.passkeys_count ?? 0}</dd>
                </div>
                <div>
                  <dt>Сессии</dt>
                  <dd>{u.session_count}</dd>
                </div>
                <div>
                  <dt>Квота</dt>
                  <dd>
                    {u.quotas?.active_profiles ?? 0}/{u.quotas?.max_active_profiles ?? '—'} · до{' '}
                    {u.quotas?.max_per_protocol ?? '—'} на протокол
                    {u.quota_override ? ' (override)' : ''}
                  </dd>
                </div>
                <div>
                  <dt>Последний вход</dt>
                  <dd>{formatDateTime(u.last_login_at, 'нет данных')}</dd>
                </div>
              </div>

              <div className="ad-node__foot">
                <span className="ad-node__checked">
                  {u.quota_override && (
                    <Chip tone="warning">
                      override: {u.quota_override.max_active_profiles ?? '—'} / {u.quota_override.max_per_protocol ?? '—'}
                    </Chip>
                  )}
                </span>
                <div className="profile-actions">
                  <Btn size="sm" variant="secondary" icon="sliders" onClick={() => openEdit(u)} disabled={action.busy}>
                    Изменить
                  </Btn>
                  <Btn size="sm" variant="ghost" icon="key" onClick={() => setResetTarget(u)} disabled={action.busy}>
                    Код восстановления
                  </Btn>
                  <Btn size="sm" variant="ghost" icon="logout" onClick={() => setRevokeTarget(u)} disabled={action.busy}>
                    Отозвать сессии
                  </Btn>
                </div>
              </div>
            </article>
          ))}
        </div>
      )}

      {editTarget && (
        <Sheet
          open
          onClose={() => setEditTarget(null)}
          title={`Изменить пользователя ${editTarget.login}`}
          eyebrow="Пользователь"
          subtitle={`PATCH · expected_revision ${editTarget.revision}`}
          variant="center"
          wide
          footer={
            <>
              <Btn variant="secondary" onClick={() => setEditTarget(null)}>
                Отмена
              </Btn>
              <Btn onClick={handleSaveEdit} busy={action.busy}>
                Сохранить
              </Btn>
            </>
          }
        >
          <div className="form-grid">
            <div className="field">
              <label className="field__label" htmlFor="edit-role">
                Роль
              </label>
              <div className="select-wrap">
                <select
                  className="select"
                  id="edit-role"
                  value={editRole}
                  onChange={(e) => setEditRole(e.target.value as 'user' | 'admin')}
                >
                  <option value="user">user</option>
                  <option value="admin">admin</option>
                </select>
              </div>
            </div>
            <div className="field">
              <label className="field__label" htmlFor="edit-billing-role">
                Тариф биллинга
              </label>
              <div className="select-wrap">
                <select
                  className="select"
                  id="edit-billing-role"
                  value={editBillingRole}
                  onChange={(e) => setEditBillingRole(e.target.value as typeof editBillingRole)}
                >
                  <option value="standard">Стандарт</option>
                  <option value="premium">Премиум</option>
                  <option value="exclusive">Эксклюзив</option>
                </select>
              </div>
            </div>
            <div className="field">
              <label className="field__label" htmlFor="edit-status">
                Статус
              </label>
              <div className="select-wrap">
                <select className="select" id="edit-status" value={editStatus} onChange={(e) => setEditStatus(e.target.value)}>
                  <option value="active">active</option>
                  <option value="pending_approval">pending_approval</option>
                  <option value="rejected">rejected</option>
                  <option value="suspended">suspended</option>
                </select>
              </div>
            </div>
          </div>
          <div className="form-grid">
            <div className="field">
              <label className="field__label" htmlFor="edit-max-active">
                Лимит активных профилей (override)
              </label>
              <input
                className="input"
                id="edit-max-active"
                type="number"
                min={1}
                max={100}
                value={editMaxActive}
                onChange={(e) => setEditMaxActive(e.target.value)}
              />
              <p className="field__hint">Пусто — использовать значение по умолчанию.</p>
            </div>
            <div className="field">
              <label className="field__label" htmlFor="edit-max-per">
                Лимит профилей на протокол (override)
              </label>
              <input
                className="input"
                id="edit-max-per"
                type="number"
                min={1}
                max={50}
                value={editMaxPerProtocol}
                onChange={(e) => setEditMaxPerProtocol(e.target.value)}
              />
              <p className="field__hint">Пусто — значение по умолчанию.</p>
            </div>
          </div>
          <p className="muted small">
            Будет отправлен PATCH с <code>confirm: true</code> и <code>expected_revision: {editTarget.revision}</code>.
            При расхождении ревизии вернётся 409 REVISION_CONFLICT.
          </p>
        </Sheet>
      )}

      {resetTarget && (
        <ConfirmDialog
          title={`Выдать код восстановления ${resetTarget.login}?`}
          confirmLabel="Выдать код"
          busy={action.busy}
          onClose={() => setResetTarget(null)}
          onConfirm={handleResetCode}
        >
          <p>
            Будет создан одноразовый код (TTL 30 минут), который показывается один раз с заголовком{' '}
            <code>Cache-Control: no-store</code>. Передайте его пользователю вне публичного канала.
          </p>
        </ConfirmDialog>
      )}

      {revokeTarget && (
        <ConfirmDialog
          title={`Отозвать все сессии ${revokeTarget.login}?`}
          confirmLabel="Отозвать сессии"
          danger
          busy={action.busy}
          onClose={() => setRevokeTarget(null)}
          onConfirm={handleRevokeSessions}
        >
          <p>Все refresh-семейства и access-токены пользователя будут отозваны. Потребуется повторный вход.</p>
        </ConfirmDialog>
      )}

      {recovery && (
        <Sheet
          open
          onClose={() => setRecovery(null)}
          title="Одноразовый код восстановления"
          eyebrow="Одноразовый доступ"
          variant="center"
          footer={
            <Btn variant="secondary" onClick={() => setRecovery(null)}>
              Закрыть и очистить
            </Btn>
          }
        >
          <NoticeBox tone="warning" title="Код показывается один раз" icon="alert">
            Хранится только в памяти страницы и будет очищен при закрытии. Заголовок ответа:{' '}
            <Badge tone="success">{recovery.cacheControl ?? 'no-store'}</Badge>
          </NoticeBox>
          <p className="one-time-code-line">
            <code className="one-time-code" data-testid="recovery-code">
              {recovery.data.code}
            </code>
          </p>
          <p className="muted small">
            Пользователь: <code>{recovery.data.user_id}</code> · действует до {formatDateTime(recovery.data.expires_at)}
          </p>
        </Sheet>
      )}

    </AdminLayout>
  );
}
