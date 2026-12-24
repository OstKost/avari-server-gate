import { useCallback, useEffect, useState } from 'react';
import { useAuth } from '../../auth/AuthContext';
import { AdminLayout } from '../../components/AdminLayout';
import { StepUpDialog } from '../../components/StepUpDialog';
import {
  Badge,
  Button,
  ConfirmDialog,
  EmptyState,
  ErrorBanner,
  Field,
  Modal,
  Notice,
  Spinner,
} from '../../components/ui';
import { useAdminAction } from '../../hooks/useAdminAction';
import { formatDateTime } from '../../lib/format';
import type { AdminUser, RecoveryCodeResponse } from '../../api/types';

const STATUS_LABELS: Record<string, string> = {
  pending_approval: 'ожидает одобрения',
  active: 'активен',
  rejected: 'отклонён',
  suspended: 'приостановлен',
};

export function AdminUsersPage() {
  const { api } = useAuth();
  const action = useAdminAction();
  const [users, setUsers] = useState<AdminUser[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<unknown>(null);
  const [roleFilter, setRoleFilter] = useState('');
  const [editTarget, setEditTarget] = useState<AdminUser | null>(null);
  const [editRole, setEditRole] = useState<'user' | 'admin'>('user');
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
      const res = await api.adminListUsers(roleFilter ? { role: roleFilter } : {});
      setUsers(res.items);
    } catch (err) {
      setLoadError(err);
    } finally {
      setLoading(false);
    }
  }, [api, roleFilter]);

  useEffect(() => {
    setLoading(true);
    void load();
  }, [load]);

  const openEdit = (user: AdminUser) => {
    setEditTarget(user);
    setEditRole(user.role);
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
      description="Роли, статусы, квоты, одноразовые коды восстановления и отзыв сессий. Все мутации требуют step-up и confirm: true."
    >
      <div className="toolbar">
        <label className="inline-field">
          <span>Роль:</span>
          <select value={roleFilter} onChange={(e) => setRoleFilter(e.target.value)} aria-label="Фильтр по роли">
            <option value="">Все</option>
            <option value="user">user</option>
            <option value="admin">admin</option>
          </select>
        </label>
        <Button variant="secondary" size="sm" onClick={() => void load()} busy={loading}>
          Обновить
        </Button>
      </div>

      {resultNotice && <Notice tone="success">{resultNotice}</Notice>}
      {action.error !== null && <ErrorBanner error={action.error} title="Действие не выполнено:" />}
      {loadError !== null && <ErrorBanner error={loadError} title="Не удалось загрузить пользователей:" />}

      {loading && users.length === 0 ? (
        <Spinner label="Загружаем пользователей…" />
      ) : users.length === 0 ? (
        <EmptyState>Пользователей нет.</EmptyState>
      ) : (
        <div className="stack">
          {users.map((u) => (
            <article key={u.user_id} className="card admin-card" data-testid={`user-${u.login}`}>
              <div className="admin-card-head">
                <div>
                  <h3>
                    {u.login}{' '}
                    <Badge tone={u.role === 'admin' ? 'info' : 'neutral'}>{u.role}</Badge>{' '}
                    <Badge
                      tone={
                        u.status === 'active'
                          ? 'success'
                          : u.status === 'pending_approval'
                            ? 'warning'
                            : 'danger'
                      }
                    >
                      {STATUS_LABELS[u.status] ?? u.status}
                    </Badge>
                  </h3>
                  <p className="muted small">
                    user_id <code>{u.user_id}</code> · revision {u.revision}
                  </p>
                </div>
              </div>
              <dl className="meta-grid">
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
              </dl>
              <div className="profile-actions">
                <Button size="sm" variant="secondary" onClick={() => openEdit(u)} disabled={action.busy}>
                  Изменить
                </Button>
                <Button size="sm" variant="ghost" onClick={() => setResetTarget(u)} disabled={action.busy}>
                  Код восстановления
                </Button>
                <Button size="sm" variant="ghost" onClick={() => setRevokeTarget(u)} disabled={action.busy}>
                  Отозвать сессии
                </Button>
              </div>
            </article>
          ))}
        </div>
      )}

      {editTarget && (
        <Modal
          title={`Изменить пользователя ${editTarget.login}`}
          onClose={() => setEditTarget(null)}
          footer={
            <>
              <Button variant="secondary" onClick={() => setEditTarget(null)}>
                Отмена
              </Button>
              <Button onClick={handleSaveEdit} busy={action.busy}>
                Сохранить
              </Button>
            </>
          }
        >
          <div className="form">
            <div className="form-grid">
              <Field label="Роль" htmlFor="edit-role">
                <select id="edit-role" value={editRole} onChange={(e) => setEditRole(e.target.value as 'user' | 'admin')}>
                  <option value="user">user</option>
                  <option value="admin">admin</option>
                </select>
              </Field>
              <Field label="Статус" htmlFor="edit-status">
                <select id="edit-status" value={editStatus} onChange={(e) => setEditStatus(e.target.value)}>
                  <option value="active">active</option>
                  <option value="pending_approval">pending_approval</option>
                  <option value="rejected">rejected</option>
                  <option value="suspended">suspended</option>
                </select>
              </Field>
            </div>
            <div className="form-grid">
              <Field label="Лимит активных профилей (override)" htmlFor="edit-max-active" hint="Пусто — использовать значение по умолчанию.">
                <input
                  id="edit-max-active"
                  type="number"
                  min={1}
                  max={100}
                  value={editMaxActive}
                  onChange={(e) => setEditMaxActive(e.target.value)}
                />
              </Field>
              <Field label="Лимит профилей на протокол (override)" htmlFor="edit-max-per" hint="Пусто — значение по умолчанию.">
                <input
                  id="edit-max-per"
                  type="number"
                  min={1}
                  max={50}
                  value={editMaxPerProtocol}
                  onChange={(e) => setEditMaxPerProtocol(e.target.value)}
                />
              </Field>
            </div>
            <p className="muted small">
              Будет отправлен PATCH с <code>confirm: true</code> и <code>expected_revision: {editTarget.revision}</code>.
              При расхождении ревизии вернётся 409 REVISION_CONFLICT.
            </p>
          </div>
        </Modal>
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
        <Modal
          title="Одноразовый код восстановления"
          onClose={() => setRecovery(null)}
          footer={
            <>
              <Button variant="secondary" onClick={() => setRecovery(null)}>
                Закрыть и очистить
              </Button>
            </>
          }
        >
          <Notice tone="warning" title="Код показывается один раз">
            Хранится только в памяти страницы и будет очищен при закрытии. Заголовок ответа:{' '}
            <Badge tone="success">{recovery.cacheControl ?? 'no-store'}</Badge>
          </Notice>
          <p className="one-time-code-line">
            <code className="one-time-code" data-testid="recovery-code">
              {recovery.data.code}
            </code>
          </p>
          <p className="muted small">
            Пользователь: <code>{recovery.data.user_id}</code> · действует до {formatDateTime(recovery.data.expires_at)}
          </p>
        </Modal>
      )}

      <StepUpDialog open={action.stepUpOpen} onClose={action.closeStepUp} onSubmit={action.submitStepUp} />
    </AdminLayout>
  );
}
