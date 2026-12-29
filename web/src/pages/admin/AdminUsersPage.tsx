import { Dropdown } from '../../ds/Dropdown';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { useAuth } from '../../auth/AuthContext';
import { AdminLayout } from '../../components/AdminLayout';
import { ConfirmDialog, ErrorBanner, Spinner, EmptyState } from '../../components/ui';
import { Badge, Btn, Chip, Icon, NoticeBox, Sheet } from '../../ds/ui';
import { useAdminAction } from '../../hooks/useAdminAction';
import { formatDateTime } from '../../lib/format';
import { useRouter } from '../../lib/router';
import type { AccessGroup, AdminUser, RecoveryCodeResponse } from '../../api/types';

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

function UserStatus({ user }: { user: AdminUser }) {
  return (
    <span className="ad-node-status">
      <Badge tone={user.role === 'admin' ? 'gold' : 'neutral'}>{user.role}</Badge>
      <Badge tone={statusTone(user.status)} dot>{STATUS_LABELS[user.status] ?? user.status}</Badge>
    </span>
  );
}

function UserDetails({
  user: u,
  busy,
  onClose,
  groups,
  onEdit,
  onGroups,
  onRecovery,
  onRevoke,
}: {
  user: AdminUser;
  groups: AccessGroup[];
  busy: boolean;
  onClose: () => void;
  onEdit: () => void;
  onGroups: () => void;
  onRecovery: () => void;
  onRevoke: () => void;
}) {
  const userGroups = groups.filter((g) => g.user_ids.includes(u.user_id));
  return (
    <Sheet
      open
      title={u.login}
      eyebrow="Пользователь"
      variant="right"
      onClose={onClose}
      footer={
        <div className="ad-node-details__actions">
          <Btn size="sm" variant="secondary" icon="sliders" onClick={onEdit} disabled={busy}>Изменить</Btn>
          {u.role !== 'admin' && <Btn size="sm" variant="secondary" icon="shield" onClick={onGroups} disabled={busy}>Группы</Btn>}
          <Btn size="sm" variant="ghost" icon="key" onClick={onRecovery} disabled={busy}>Код восстановления</Btn>
          <Btn size="sm" variant="ghost" icon="logout" onClick={onRevoke} disabled={busy}>Отозвать сессии</Btn>
        </div>
      }
    >
      <div className="ad-node-details ad-user-details">
        <UserStatus user={u} />
        <p className="small muted">
          ID <code>{u.user_id}</code> · ревизия {u.revision}
        </p>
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
          {u.role !== 'admin' && (
            <div>
              <dt>Группы доступа</dt>
              <dd>{userGroups.length === 0 ? 'нет — новые серверы недоступны' : userGroups.map((g) => g.name).join(', ')}</dd>
            </div>
          )}
        </dl>
        {u.quota_override && (
          <div>
            <Chip tone="warning">
              Ручная квота: {u.quota_override.max_active_profiles ?? '—'} / {u.quota_override.max_per_protocol ?? '—'}
            </Chip>
          </div>
        )}
      </div>
    </Sheet>
  );
}

export function AdminUsersPage() {
  const { api } = useAuth();
  const { search: locationSearch } = useRouter();
  const urlQuery = new URLSearchParams(locationSearch).get('q') ?? '';
  const action = useAdminAction();
  const [users, setUsers] = useState<AdminUser[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<unknown>(null);
  const [roleFilter, setRoleFilter] = useState('');
  const [statusFilter, setStatusFilter] = useState('');
  const [search, setSearch] = useState(urlQuery);

  useEffect(() => {
    if (urlQuery) setSearch(urlQuery);
  }, [urlQuery]);
  const [selectedUserId, setSelectedUserId] = useState<string | null>(null);
  const selectedUser = users.find((user) => user.user_id === selectedUserId);
  const [editTarget, setEditTarget] = useState<AdminUser | null>(null);
  const [editRole, setEditRole] = useState<'user' | 'admin'>('user');
  const [editBillingRole, setEditBillingRole] = useState<'standard' | 'premium' | 'exclusive'>('standard');
  const [editStatus, setEditStatus] = useState('active');
  const [editMaxActive, setEditMaxActive] = useState('');
  const [editMaxPerProtocol, setEditMaxPerProtocol] = useState('');
  const [resetTarget, setResetTarget] = useState<AdminUser | null>(null);
  const [revokeTarget, setRevokeTarget] = useState<AdminUser | null>(null);
  const [groups, setGroups] = useState<AccessGroup[]>([]);
  const [groupTarget, setGroupTarget] = useState<AdminUser | null>(null);
  const [groupIds, setGroupIds] = useState<string[]>([]);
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
      const groupRes = await api.adminListGroups();
      setGroups(groupRes.items);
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

  const openGroups = (user: AdminUser) => {
    setGroupIds(groups.filter((g) => g.user_ids.includes(user.user_id)).map((g) => g.group_id));
    setGroupTarget(user);
  };

  const saveGroups = () => {
    if (!groupTarget) return;
    const target = groupTarget;
    const ids = groupIds;
    setGroupTarget(null);
    setResultNotice(null);
    void action.run(async () => {
      await api.adminSetUserGroups(target.user_id, { confirm: true, group_ids: ids });
      setResultNotice(`Группы пользователя ${target.login} обновлены. Новые доступные серверы: ${ids.length === 0 ? 'нет' : groups.filter((g) => ids.includes(g.group_id)).map((g) => g.name).join(', ')}.`);
      await load();
    }, `Изменить группы пользователя ${target.login}`);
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

      <div className="toolbar ad-user-filters">
        <div className="row row--wrap">
          <div className="inline-field">
            <span>Роль:</span>
            <Dropdown value={roleFilter} onValueChange={setRoleFilter} aria-label="Фильтр по роли">
              <option value="">Все</option>
              <option value="user">user</option>
              <option value="admin">admin</option>
            </Dropdown>
          </div>
          <div className="inline-field">
            <span>Статус:</span>
            <Dropdown value={statusFilter} onValueChange={setStatusFilter} aria-label="Фильтр по статусу">
              <option value="">Все</option>
              <option value="active">активен</option>
              <option value="pending_approval">ожидает одобрения</option>
              <option value="rejected">отклонён</option>
              <option value="suspended">приостановлен</option>
            </Dropdown>
          </div>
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
            <button
              key={u.user_id}
              type="button"
              className="card ad-node ad-node-link ad-user-card"
              data-testid={`user-${u.login}`}
              aria-label={`Открыть пользователя ${u.login}`}
              aria-haspopup="dialog"
              onClick={() => setSelectedUserId(u.user_id)}
            >
              <span className="ad-node-link__main">
                <span className="ad-node__id">
                  <span className="avatar" aria-hidden="true">{(u.login[0] ?? 'U').toUpperCase()}</span>
                  <strong className="ad-node__name">{u.login}</strong>
                </span>
                <Icon name="chevron-right" className="ad-node-link__arrow" />
              </span>
              <UserStatus user={u} />
              <span className="ad-user-card__counts small muted">
                <span>Профили <strong>{u.quotas?.active_profiles ?? u.active_profiles}/{u.quotas?.max_active_profiles ?? '—'}</strong></span>
                <span>Сессии <strong>{u.session_count}</strong></span>
              </span>
            </button>
          ))}
        </div>
      )}

      {selectedUser && (
        <UserDetails
          user={selectedUser}
          groups={groups}
          busy={action.busy}
          onClose={() => setSelectedUserId(null)}
          onEdit={() => {
            setSelectedUserId(null);
            openEdit(selectedUser);
          }}
          onGroups={() => {
            setSelectedUserId(null);
            openGroups(selectedUser);
          }}
          onRecovery={() => {
            setSelectedUserId(null);
            setResetTarget(selectedUser);
          }}
          onRevoke={() => {
            setSelectedUserId(null);
            setRevokeTarget(selectedUser);
          }}
        />
      )}

      {groupTarget && (
        <Sheet
          open
          onClose={() => setGroupTarget(null)}
          title={`Группы пользователя ${groupTarget.login}`}
          eyebrow="Доступ к серверам"
          variant="center"
          footer={
            <>
              <Btn variant="secondary" onClick={() => setGroupTarget(null)}>Отмена</Btn>
              <Btn onClick={saveGroups} busy={action.busy}>Сохранить</Btn>
            </>
          }
        >
          <p className="small muted">
            Доступные серверы — объединение серверов выбранных групп. Без групп новые ключи не выдаются, уже выданные продолжают работать.
          </p>
          <div className="ad-check-list">
            {groups.map((g) => (
              <label className="ad-check-row" key={g.group_id}>
                <input
                  type="checkbox"
                  checked={groupIds.includes(g.group_id)}
                  onChange={() => setGroupIds((prev) => prev.includes(g.group_id) ? prev.filter((id) => id !== g.group_id) : [...prev, g.group_id])}
                />
                <span><strong>{g.name}</strong> <span className="small muted">{g.node_count} серверов</span></span>
              </label>
            ))}
            {groups.length === 0 && <p className="small muted">Групп пока нет — создайте их в разделе «Группы».</p>}
          </div>
        </Sheet>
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
              <Dropdown
                id="edit-role"
                value={editRole}
                onValueChange={(value) => setEditRole(value as 'user' | 'admin')}
              >
                <option value="user">user</option>
                <option value="admin">admin</option>
              </Dropdown>
            </div>
            <div className="field">
              <label className="field__label" htmlFor="edit-billing-role">
                Тариф биллинга
              </label>
              <Dropdown
                id="edit-billing-role"
                value={editBillingRole}
                onValueChange={(value) => setEditBillingRole(value as typeof editBillingRole)}
              >
                <option value="standard">Стандарт</option>
                <option value="premium">Премиум</option>
                <option value="exclusive">Эксклюзив</option>
              </Dropdown>
            </div>
            <div className="field">
              <label className="field__label" htmlFor="edit-status">
                Статус
              </label>
              <Dropdown id="edit-status" value={editStatus} onValueChange={setEditStatus}>
                <option value="active">active</option>
                <option value="pending_approval">pending_approval</option>
                <option value="rejected">rejected</option>
                <option value="suspended">suspended</option>
              </Dropdown>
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
