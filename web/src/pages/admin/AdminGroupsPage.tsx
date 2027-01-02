import { useCallback, useEffect, useMemo, useState, type ReactNode } from 'react';
import { useAuth } from '../../auth/AuthContext';
import { AdminLayout } from '../../components/AdminLayout';
import { ConfirmDialog, EmptyState, ErrorBanner, Spinner } from '../../components/ui';
import { Badge, Btn, Icon, NoticeBox, Sheet } from '../../ds/ui';
import { useAdminAction } from '../../hooks/useAdminAction';
import { AnimatedDetails } from '../../ds/disclosure';
import { useMediaQuery } from '../../hooks/useMediaQuery';
import { formatDateTime } from '../../lib/format';
import type { AccessGroup, AdminUser, Node } from '../../api/types';

function selectionChange(saved: string[], current: string[]) {
  const added = current.filter((id) => !saved.includes(id)).length;
  const removed = saved.filter((id) => !current.includes(id)).length;
  return added || removed ? `+${added} / −${removed}` : null;
}

function GroupAvailable({ compact, label, children }: { compact: boolean; label: string; children: ReactNode }) {
  if (!compact) return children;
  return (
    <AnimatedDetails className="group-transfer__add">
      <summary className="btn btn--secondary"><Icon name="plus" />{label}</summary>
      <div>{children}</div>
    </AnimatedDetails>
  );
}

type EditorTab = 'servers' | 'members';

const NODE_HEALTH_LABELS: Record<string, string> = {
  healthy: 'доступен',
  degraded: 'частично доступен',
  unhealthy: 'недоступен',
  unknown: 'статус неизвестен',
};

const USER_STATUS_LABELS: Record<string, string> = {
  pending_approval: 'ожидает одобрения',
  active: 'активен',
  rejected: 'отклонён',
  suspended: 'приостановлен',
};

function userStatusTone(status: string): 'success' | 'warning' | 'danger' | 'neutral' {
  if (status === 'active') return 'success';
  if (status === 'pending_approval') return 'warning';
  if (status === 'rejected' || status === 'suspended') return 'danger';
  return 'neutral';
}

function nodeProtocols(node: Node): string {
  const protocols = [...new Set(node.capabilities.map((cap) => cap.protocol.toUpperCase()))];
  return protocols.length > 0 ? protocols.join(' · ') : 'без протоколов';
}

function nodeSubtitle(node: Node): string {
  const state = node.presentation_health ?? node.health.state;
  const health = node.enabled ? NODE_HEALTH_LABELS[state] ?? state : 'выключен';
  return [node.country, nodeProtocols(node), health].filter(Boolean).join(' · ');
}

function matchesQuery(values: string[], query: string): boolean {
  const q = query.trim().toLowerCase();
  if (!q) return true;
  return values.join(' ').toLowerCase().includes(q);
}

function TransferEmpty({ text }: { text: string }) {
  return <div className="group-transfer__empty">{text}</div>;
}

export function AdminGroupsPage() {
  const compact = useMediaQuery('(max-width: 760px)');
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
  const [editorTab, setEditorTab] = useState<EditorTab>('servers');
  const [serverQuery, setServerQuery] = useState('');
  const [memberQuery, setMemberQuery] = useState('');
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
  const selectableIds = useMemo(() => new Set(selectableNodes.map((n) => n.node_id)), [selectableNodes]);

  const selectedNodes = useMemo(
    () => nodeIds.map((id) => nodeById.get(id)).filter((n): n is Node => Boolean(n && !n.admin_only)),
    [nodeById, nodeIds],
  );
  const selectedUsers = useMemo(
    () => userIds.map((id) => userById.get(id)).filter((u): u is AdminUser => Boolean(u)),
    [userById, userIds],
  );
  const savedNodes = editing && editing !== 'new' ? editing.node_ids : [];
  const savedUsers = editing && editing !== 'new' ? editing.user_ids : [];
  const nodeChange = selectionChange(savedNodes, nodeIds);
  const userChange = selectionChange(savedUsers, userIds);

  const availableNodes = useMemo(() => {
    const selected = new Set(nodeIds);
    return selectableNodes.filter(
      (n) => !selected.has(n.node_id) && matchesQuery([n.display_name, n.slug, n.country, n.presentation_health ?? n.health.state, ...n.capabilities.map((c) => c.protocol)], serverQuery),
    );
  }, [nodeIds, selectableNodes, serverQuery]);
  const availableUsers = useMemo(() => {
    const selected = new Set(userIds);
    return users.filter(
      (u) => !selected.has(u.user_id) && matchesQuery([u.login, u.status, u.telegram?.telegram_username ?? ''], memberQuery),
    );
  }, [memberQuery, userIds, users]);

  const openEditor = (group: AccessGroup | 'new') => {
    setNotice(null);
    setEditorTab('servers');
    setServerQuery('');
    setMemberQuery('');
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
    // admin_only nodes cannot belong to a group; drop stale links from the form.
    setNodeIds(group.node_ids.filter((id) => selectableIds.has(id)));
    setUserIds([...group.user_ids]);
  };

  const addNode = (id: string) => setNodeIds((prev) => (prev.includes(id) ? prev : [...prev, id]));
  const removeNode = (id: string) => setNodeIds((prev) => prev.filter((x) => x !== id));
  const addUser = (id: string) => setUserIds((prev) => (prev.includes(id) ? prev : [...prev, id]));
  const removeUser = (id: string) => setUserIds((prev) => prev.filter((x) => x !== id));
  const addVisibleNodes = () => {
    const ids = availableNodes.map((n) => n.node_id);
    setNodeIds((prev) => [...prev, ...ids.filter((id) => !prev.includes(id))]);
  };
  const addVisibleUsers = () => {
    const ids = availableUsers.map((u) => u.user_id);
    setUserIds((prev) => [...prev, ...ids.filter((id) => !prev.includes(id))]);
  };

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
          subtitle={editing === 'new' ? 'Выберите серверы и участников' : `Ревизия ${editing.revision}`}
          variant="center"
          wide
          footer={
            <>
              {(nodeChange || userChange) && (
                <div className="small muted group-selection-change" aria-live="polite">
                  {nodeChange && <span>Серверы {nodeChange}</span>}
                  {userChange && <span>Участники {userChange}</span>}
                </div>
              )}
              <Btn variant="secondary" onClick={() => setEditing(null)}>Отмена</Btn>
              <Btn icon="check" onClick={save} busy={action.busy} disabled={!name.trim()}>Сохранить группу</Btn>
            </>
          }
        >
          <div className="group-designer">
            <div className="group-designer__identity">
              <div className="field">
                <label className="field__label" htmlFor="group-name">Название</label>
                <input id="group-name" className="input" maxLength={64} value={name} onChange={(e) => setName(e.target.value)} placeholder="Например: Семья или Команда" />
              </div>
              <div className="field">
                <label className="field__label" htmlFor="group-description">Описание</label>
                <input id="group-description" className="input" maxLength={500} value={description} onChange={(e) => setDescription(e.target.value)} placeholder="Необязательно" />
              </div>
            </div>

            <div className="group-designer__bar">
              <div className="group-designer__summary">
                <span className="group-stat"><Icon name="server" /> <strong>{selectedNodes.length}</strong> серверов</span>
                <span className="group-stat"><Icon name="users" /> <strong>{selectedUsers.length}</strong> участников</span>
              </div>
              <div className="group-tabs" role="tablist" aria-label="Что настроить в группе">
                <button
                  type="button"
                  role="tab"
                  aria-selected={editorTab === 'servers'}
                  className={`group-tab${editorTab === 'servers' ? ' is-active' : ''}`}
                  onClick={() => setEditorTab('servers')}
                >
                  <Icon name="server" /> Серверы <span>{selectedNodes.length}</span>
                </button>
                <button
                  type="button"
                  role="tab"
                  aria-selected={editorTab === 'members'}
                  className={`group-tab${editorTab === 'members' ? ' is-active' : ''}`}
                  onClick={() => setEditorTab('members')}
                >
                  <Icon name="users" /> Участники <span>{selectedUsers.length}</span>
                </button>
              </div>
            </div>

            {editorTab === 'servers' ? (
              <div className="group-transfer" role="tabpanel" aria-label="Серверы группы">
                <section className="group-transfer__panel group-transfer__panel--selected">
                  <header className="group-transfer__head">
                    <div>
                      <h3>В группе</h3>
                      <p>Участники получат доступ к этим серверам.</p>
                    </div>
                    <Badge tone={selectedNodes.length > 0 ? 'success' : 'warning'}>{selectedNodes.length}</Badge>
                  </header>
                  <div className="group-transfer__list group-transfer__list--selected">
                    {selectedNodes.map((n) => (
                      <button
                        key={n.node_id}
                        type="button"
                        className="group-pick group-pick--selected"
                        aria-label={`Убрать сервер ${n.display_name}`}
                        onClick={() => removeNode(n.node_id)}
                      >
                        <span className="group-pick__main">
                          <span className="group-pick__title">
                            <strong>{n.display_name}</strong>
                            {!n.enabled && <Badge tone="warning">выключен</Badge>}
                            {n.billing_exclusive && <Badge tone="neutral">вне общего пула</Badge>}
                          </span>
                          <span className="group-pick__meta">{nodeSubtitle(n)}</span>
                        </span>
                        <span className="group-pick__action" aria-hidden="true"><Icon name="close" /></span>
                      </button>
                    ))}
                    {selectedNodes.length === 0 && <TransferEmpty text="Серверы ещё не выбраны. Добавьте их из списка доступных." />}
                  </div>
                  <footer className="group-transfer__foot">
                    <Btn size="sm" variant="ghost" icon="trash" onClick={() => setNodeIds([])} disabled={selectedNodes.length === 0}>Убрать все</Btn>
                  </footer>
                </section>
                <GroupAvailable compact={compact} label="Добавить серверы">
                  <section className="group-transfer__panel">
                    <header className="group-transfer__head">
                      <div>
                        <h3>Доступные серверы</h3>
                        <p>Нажмите на сервер, чтобы добавить его в группу.</p>
                      </div>
                      <Badge tone="neutral">{availableNodes.length}</Badge>
                    </header>
                    <div className="group-transfer__search">
                      <Icon name="search" />
                      <input
                        className="input"
                        type="search"
                        aria-label="Поиск доступных серверов"
                        placeholder="Название, страна или протокол"
                        value={serverQuery}
                        onChange={(e) => setServerQuery(e.target.value)}
                      />
                    </div>
                    <div className="group-transfer__list">
                      {availableNodes.map((n) => (
                        <button
                          key={n.node_id}
                          type="button"
                          className="group-pick"
                          aria-label={`Добавить сервер ${n.display_name}`}
                          onClick={() => addNode(n.node_id)}
                        >
                          <span className="group-pick__main">
                            <span className="group-pick__title">
                              <strong>{n.display_name}</strong>
                              {!n.enabled && <Badge tone="warning">выключен</Badge>}
                              {n.billing_exclusive && <Badge tone="neutral">вне общего пула</Badge>}
                            </span>
                            <span className="group-pick__meta">{nodeSubtitle(n)}</span>
                          </span>
                          <span className="group-pick__action" aria-hidden="true"><Icon name="plus" /></span>
                        </button>
                      ))}
                      {availableNodes.length === 0 && (
                        <TransferEmpty text={serverQuery.trim() ? 'Ничего не найдено. Измените запрос.' : selectableNodes.length === 0 ? 'Нет серверов, доступных для групп.' : 'Все доступные серверы уже в группе.'} />
                      )}
                    </div>
                    <footer className="group-transfer__foot">
                      {availableNodes.length > 0 && <Btn size="sm" variant="secondary" icon="plus" onClick={addVisibleNodes}>Добавить все</Btn>}
                      <span className="small muted">Серверы только для администраторов здесь недоступны.</span>
                    </footer>
                  </section>
                </GroupAvailable>
              </div>
            ) : (
              <div className="group-transfer" role="tabpanel" aria-label="Участники группы">
                <section className="group-transfer__panel group-transfer__panel--selected">
                  <header className="group-transfer__head">
                    <div>
                      <h3>В группе</h3>
                      <p>Без групп новые ключи не выдаются, старые продолжают работать.</p>
                    </div>
                    <Badge tone={selectedUsers.length > 0 ? 'success' : 'warning'}>{selectedUsers.length}</Badge>
                  </header>
                  <div className="group-transfer__list group-transfer__list--selected">
                    {selectedUsers.map((u) => (
                      <button
                        key={u.user_id}
                        type="button"
                        className="group-pick group-pick--selected"
                        aria-label={`Убрать участника ${u.login}`}
                        onClick={() => removeUser(u.user_id)}
                      >
                        <span className="group-pick__avatar" aria-hidden="true">{(u.login[0] ?? 'U').toUpperCase()}</span>
                        <span className="group-pick__main">
                          <span className="group-pick__title">
                            <strong>{u.login}</strong>
                            <Badge tone={userStatusTone(u.status)}>{USER_STATUS_LABELS[u.status] ?? u.status}</Badge>
                          </span>
                          {u.telegram?.telegram_username && <span className="group-pick__meta">@{u.telegram.telegram_username}</span>}
                        </span>
                        <span className="group-pick__action" aria-hidden="true"><Icon name="close" /></span>
                      </button>
                    ))}
                    {selectedUsers.length === 0 && <TransferEmpty text="Участники ещё не выбраны. Добавьте их из списка доступных." />}
                  </div>
                  <footer className="group-transfer__foot">
                    <Btn size="sm" variant="ghost" icon="trash" onClick={() => setUserIds([])} disabled={selectedUsers.length === 0}>Убрать всех</Btn>
                  </footer>
                </section>
                <GroupAvailable compact={compact} label="Добавить участников">
                  <section className="group-transfer__panel">
                    <header className="group-transfer__head">
                      <div>
                        <h3>Доступные пользователи</h3>
                        <p>Нажмите на пользователя, чтобы добавить его в группу.</p>
                      </div>
                      <Badge tone="neutral">{availableUsers.length}</Badge>
                    </header>
                    <div className="group-transfer__search">
                      <Icon name="search" />
                      <input
                        className="input"
                        type="search"
                        aria-label="Поиск доступных пользователей"
                        placeholder="Логин, статус или Telegram"
                        value={memberQuery}
                        onChange={(e) => setMemberQuery(e.target.value)}
                      />
                    </div>
                    <div className="group-transfer__list">
                      {availableUsers.map((u) => (
                        <button
                          key={u.user_id}
                          type="button"
                          className="group-pick"
                          aria-label={`Добавить участника ${u.login}`}
                          onClick={() => addUser(u.user_id)}
                        >
                          <span className="group-pick__avatar" aria-hidden="true">{(u.login[0] ?? 'U').toUpperCase()}</span>
                          <span className="group-pick__main">
                            <span className="group-pick__title">
                              <strong>{u.login}</strong>
                              <Badge tone={userStatusTone(u.status)}>{USER_STATUS_LABELS[u.status] ?? u.status}</Badge>
                            </span>
                            {u.telegram?.telegram_username && <span className="group-pick__meta">@{u.telegram.telegram_username}</span>}
                          </span>
                          <span className="group-pick__action" aria-hidden="true"><Icon name="plus" /></span>
                        </button>
                      ))}
                      {availableUsers.length === 0 && (
                        <TransferEmpty text={memberQuery.trim() ? 'Ничего не найдено. Измените запрос.' : users.length === 0 ? 'Нет обычных пользователей.' : 'Все пользователи уже в группе.'} />
                      )}
                    </div>
                    <footer className="group-transfer__foot">
                      {availableUsers.length > 0 && <Btn size="sm" variant="secondary" icon="plus" onClick={addVisibleUsers}>Добавить всех</Btn>}
                      <span className="small muted">Администраторы видят все серверы без групп.</span>
                    </footer>
                  </section>
                </GroupAvailable>
              </div>
            )}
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
