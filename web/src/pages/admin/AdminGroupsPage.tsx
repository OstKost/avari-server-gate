import { useCallback, useEffect, useMemo, useState } from 'react';
import { useAuth } from '../../auth/AuthContext';
import { AdminLayout } from '../../components/AdminLayout';
import { ConfirmDialog, EmptyState, ErrorBanner, Spinner } from '../../components/ui';
import { Badge, Btn, NoticeBox, Sheet } from '../../ds/ui';
import { useAdminAction } from '../../hooks/useAdminAction';
import { formatDateTime } from '../../lib/format';
import type { AccessGroup, AdminUser, Node } from '../../api/types';

export function AdminGroupsPage() {
  const { api } = useAuth();
  const action = useAdminAction();
  const [groups, setGroups] = useState<AccessGroup[]>([]);
  const [nodes, setNodes] = useState<Node[]>([]);
  const [users, setUsers] = useState<AdminUser[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<unknown>(null);
  const [editing, setEditing] = useState<AccessGroup | 'new' | null>(null);
  const [name, setName] = useState('');
  const [description, setDescription] = useState('');
  const [nodeIds, setNodeIds] = useState<string[]>([]);
  const [userIds, setUserIds] = useState<string[]>([]);
  const [deleteTarget, setDeleteTarget] = useState<AccessGroup | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoadError(null);
    try {
      const [groupsRes, nodesRes] = await Promise.all([
        api.adminListGroups(),
        api.adminListNodes({ limit: 100 }),
      ]);
      setGroups(groupsRes.items);
      setNodes(nodesRes.items);
      const collected: AdminUser[] = [];
      let cursor: string | undefined;
      const seen = new Set<string>();
      for (;;) {
        const res = await api.adminListUsers({ cursor, limit: 100 });
        collected.push(...res.items);
        const next = res.next_cursor ?? undefined;
        if (!next || next === cursor || seen.has(next)) break;
        seen.add(next);
        cursor = next;
      }
      setUsers(collected.filter((u) => u.role === 'user'));
    } catch (err) {
      setLoadError(err);
    } finally {
      setLoading(false);
    }
  }, [api]);

  useEffect(() => {
    void load();
  }, [load]);

  const nodeById = useMemo(() => new Map(nodes.map((n) => [n.node_id, n])), [nodes]);
  const userById = useMemo(() => new Map(users.map((u) => [u.user_id, u])), [users]);
  const selectableNodes = useMemo(() => nodes.filter((n) => !n.admin_only), [nodes]);

  const openEditor = (group: AccessGroup | 'new') => {
    setNotice(null);
    if (group === 'new') {
      setEditing('new');
      setName('');
      setDescription('');
      setNodeIds([]);
      setUserIds([]);
      return;
    }
    setEditing(group);
    setName(group.name);
    setDescription(group.description);
    setNodeIds([...group.node_ids]);
    setUserIds([...group.user_ids]);
  };

  const toggle = (list: string[], id: string) => (list.includes(id) ? list.filter((x) => x !== id) : [...list, id]);

  const save = () => {
    if (!editing) return;
    const trimmed = name.trim();
    if (!trimmed) return;
    const target = editing;
    const body = { name: trimmed, description: description.trim(), node_ids: nodeIds, user_ids: userIds };
    void action.run(async () => {
      if (target === 'new') {
        await api.adminCreateGroup({ confirm: true, ...body });
        setNotice(`Группа «${trimmed}» создана.`);
      } else {
        await api.adminUpdateGroup(target.group_id, {
          confirm: true,
          expected_revision: target.revision,
          ...body,
        });
        setNotice(`Группа «${trimmed}» сохранена.`);
      }
      setEditing(null);
      await load();
    }, target === 'new' ? `Создать группу «${trimmed}»` : `Сохранить группу «${trimmed}»`);
  };

  const remove = () => {
    if (!deleteTarget) return;
    const target = deleteTarget;
    setDeleteTarget(null);
    void action.run(async () => {
      await api.adminDeleteGroup(target.group_id, { confirm: true, expected_revision: target.revision });
      setNotice(`Группа «${target.name}» удалена. Существующие профили продолжают работать.`);
      await load();
    }, `Удалить группу «${target.name}»`);
  };

  return (
    <AdminLayout
      title="Группы"
      srHeading="Группы доступа к серверам"
      eyebrow="Админка / Группы"
      description="Группы определяют, какие серверы доступны обычным пользователям. Системная роль admin открывает все серверы независимо от групп."
      actions={
        <>
          <Badge tone="info" dot>{groups.length} групп</Badge>
          <Btn variant="secondary" size="sm" icon="refresh" onClick={() => void load()} busy={loading}>Обновить</Btn>
          <Btn size="sm" icon="plus" onClick={() => openEditor('new')}>Создать группу</Btn>
        </>
      }
    >
      {loadError !== null && <ErrorBanner error={loadError} title="Не удалось загрузить группы:" />}
      {action.error !== null && <ErrorBanner error={action.error} title="Действие не выполнено:" />}
      {notice && <NoticeBox tone="success">{notice}</NoticeBox>}

      {loading && groups.length === 0 ? (
        <Spinner label="Загружаем группы…" />
      ) : groups.length === 0 ? (
        <EmptyState>
          Групп ещё нет. Создайте первую группу, выберите серверы и добавьте участников — без группы обычный пользователь не получит новых серверов.
        </EmptyState>
      ) : (
        <div className="ad-node-grid">
          {groups.map((g) => (
            <article className="card ad-node" key={g.group_id} data-testid={`group-${g.name}`}>
              <div className="ad-node__head">
                <div>
                  <h2 className="ad-node__name">{g.name}</h2>
                  {g.description && <p className="small muted">{g.description}</p>}
                </div>
                <Badge tone="neutral">rev {g.revision}</Badge>
              </div>
              <div className="row row--wrap" style={{ gap: 6 }}>
                <Badge tone={g.node_count > 0 ? 'success' : 'warning'}>{g.node_count} серверов</Badge>
                <Badge tone="info">{g.member_count} участников</Badge>
              </div>
              <div className="small muted">
                Серверы: {g.node_ids.length === 0 ? 'не назначены' : g.node_ids.map((id) => nodeById.get(id)?.display_name ?? id).join(', ')}
              </div>
              <div className="small muted">
                Участники: {g.user_ids.length === 0 ? 'нет' : g.user_ids.map((id) => userById.get(id)?.login ?? id).join(', ')}
              </div>
              <p className="small muted">Изменена {formatDateTime(g.updated_at)}</p>
              <div className="row row--wrap" style={{ gap: 8 }}>
                <Btn size="sm" variant="secondary" icon="sliders" onClick={() => openEditor(g)}>Изменить</Btn>
                <Btn size="sm" variant="ghost" icon="trash" onClick={() => setDeleteTarget(g)}>Удалить</Btn>
              </div>
            </article>
          ))}
        </div>
      )}

      {editing && (
        <Sheet
          open
          onClose={() => setEditing(null)}
          title={editing === 'new' ? 'Новая группа' : `Группа ${editing.name}`}
          eyebrow="Доступ к серверам"
          subtitle={editing === 'new' ? 'Серверы и участники можно изменить позже' : `Ревизия ${editing.revision}`}
          variant="center"
          wide
          footer={
            <>
              <Btn variant="secondary" onClick={() => setEditing(null)}>Отмена</Btn>
              <Btn onClick={save} busy={action.busy} disabled={!name.trim()}>Сохранить</Btn>
            </>
          }
        >
          <div className="form-grid">
            <div className="field">
              <label className="field__label" htmlFor="group-name">Название</label>
              <input id="group-name" className="input" maxLength={64} value={name} onChange={(e) => setName(e.target.value)} placeholder="Например: Семья или Команда" />
            </div>
            <div className="field">
              <label className="field__label" htmlFor="group-description">Описание</label>
              <input id="group-description" className="input" maxLength={500} value={description} onChange={(e) => setDescription(e.target.value)} placeholder="Необязательно" />
            </div>
          </div>

          <h3 className="section-title">Серверы</h3>
          <p className="small muted">Администраторские серверы (admin_only) нельзя назначить группе — они всегда доступны только роли admin.</p>
          <div className="ad-check-list">
            {selectableNodes.map((n) => (
              <label className="ad-check-row" key={n.node_id}>
                <input type="checkbox" checked={nodeIds.includes(n.node_id)} onChange={() => setNodeIds((prev) => toggle(prev, n.node_id))} />
                <span>
                  <strong>{n.display_name}</strong> <span className="small muted">{n.country} · {n.enabled ? n.health.state : 'выключен'}</span>
                  {n.billing_exclusive && <Badge tone="neutral">эксклюзивный</Badge>}
                </span>
              </label>
            ))}
            {selectableNodes.length === 0 && <p className="muted small">Нет доступных для групп серверов.</p>}
          </div>

          <h3 className="section-title">Участники</h3>
          <p className="small muted">Пользователь получает объединение серверов всех своих групп. Без групп новые ключи не выдаются, существующие продолжают работать.</p>
          <div className="ad-check-list">
            {users.map((u) => (
              <label className="ad-check-row" key={u.user_id}>
                <input type="checkbox" checked={userIds.includes(u.user_id)} onChange={() => setUserIds((prev) => toggle(prev, u.user_id))} />
                <span><strong>{u.login}</strong> <span className="small muted">{u.status}</span></span>
              </label>
            ))}
            {users.length === 0 && <p className="muted small">Нет обычных пользователей.</p>}
          </div>
        </Sheet>
      )}

      {deleteTarget && (
        <ConfirmDialog
          title={`Удалить группу «${deleteTarget.name}»?`}
          confirmLabel="Удалить"
          danger
          busy={action.busy}
          onClose={() => setDeleteTarget(null)}
          onConfirm={remove}
        >
          <p>
            Группа и её назначения будут удалены. Участники, у которых нет других групп, перестанут получать новые серверы.
            Уже выданные профили и подключения продолжат работать. Серверы останутся в системе.
          </p>
        </ConfirmDialog>
      )}
    </AdminLayout>
  );
}

export default AdminGroupsPage;
