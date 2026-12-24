import { useCallback, useEffect, useState } from 'react';
import type { Node, NodeCapability, NodeCapabilityInput, Protocol } from '../../api/types';
import { PROTOCOLS, PROTOCOL_LABELS } from '../../api/types';
import { useAuth } from '../../auth/AuthContext';
import { AdminLayout } from '../../components/AdminLayout';
import { StepUpDialog } from '../../components/StepUpDialog';
import {
  Badge,
  Button,
  EmptyState,
  ErrorBanner,
  Field,
  Modal,
  Notice,
  Spinner,
} from '../../components/ui';
import { useAdminAction } from '../../hooks/useAdminAction';
import { formatDateTime } from '../../lib/format';

interface CapFormRow {
  include: boolean;
  direct: boolean;
  cascade_entry: boolean;
  cascade_exit: boolean;
  split_enabled: boolean;
  max_credentials: string;
}

function capToForm(cap: NodeCapability | undefined): CapFormRow {
  return {
    include: !!cap,
    direct: cap?.direct ?? false,
    cascade_entry: cap?.cascade_entry ?? false,
    cascade_exit: cap?.cascade_exit ?? false,
    split_enabled: cap?.split_enabled ?? false,
    max_credentials: String(cap?.max_credentials ?? (cap ? 500 : 500)),
  };
}

function NodeCapabilitiesTable({ node }: { node: Node }) {
  if (node.capabilities.length === 0) return <p className="muted">Capabilities не заданы.</p>;
  return (
    <div className="table-wrap">
      <table className="table">
        <thead>
          <tr>
            <th>Протокол</th>
            <th>direct</th>
            <th>cascade_entry</th>
            <th>cascade_exit</th>
            <th>split</th>
            <th>Ёмкость</th>
          </tr>
        </thead>
        <tbody>
          {node.capabilities.map((c) => {
            const current = c.current_credentials ?? 0;
            const percent = c.max_credentials ? Math.round((current / c.max_credentials) * 100) : 0;
            const capacityWarning = percent >= 80;
            return (
              <tr key={c.protocol}>
                <td>{PROTOCOL_LABELS[c.protocol]}</td>
                <td>{c.direct ? '✓' : '—'}</td>
                <td>{c.cascade_entry ? '✓' : '—'}</td>
                <td>{c.cascade_exit ? '✓' : '—'}</td>
                <td>{c.split_enabled ? '✓' : '—'}</td>
                <td>
                  {current}/{c.max_credentials}{' '}
                  {capacityWarning && <Badge tone="warning">{percent}% ≥ 80%</Badge>}
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

export function AdminNodesPage() {
  const { api } = useAuth();
  const action = useAdminAction();
  const [nodes, setNodes] = useState<Node[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<unknown>(null);
  const [editTarget, setEditTarget] = useState<Node | null>(null);
  const [editName, setEditName] = useState('');
  const [editCountry, setEditCountry] = useState('');
  const [editEnabled, setEditEnabled] = useState(true);
  const [editAdminOnly, setEditAdminOnly] = useState(false);
  const [capTarget, setCapTarget] = useState<Node | null>(null);
  const [capForm, setCapForm] = useState<Record<Protocol, CapFormRow>>(() => ({
    mieru: capToForm(undefined),
    hy2: capToForm(undefined),
    awg: capToForm(undefined),
  }));
  const [resultNotice, setResultNotice] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoadError(null);
    try {
      const res = await api.adminListNodes();
      setNodes(res.items);
    } catch (err) {
      setLoadError(err);
    } finally {
      setLoading(false);
    }
  }, [api]);

  useEffect(() => {
    void load();
  }, [load]);

  const openEdit = (node: Node) => {
    setEditTarget(node);
    setEditName(node.display_name);
    setEditCountry(node.country);
    setEditEnabled(node.enabled);
    setEditAdminOnly(node.admin_only);
  };

  const handleSaveEdit = () => {
    if (!editTarget) return;
    const target = editTarget;
    const next = {
      display_name: editName.trim(),
      country: editCountry.trim().toUpperCase(),
      enabled: editEnabled,
      admin_only: editAdminOnly,
    };
    setEditTarget(null);
    setResultNotice(null);
    void action.run(async () => {
      await api.adminUpdateNode(target.node_id, {
        confirm: true,
        expected_revision: target.revision,
        ...next,
      });
      setResultNotice(
        `Узел обновлён: ${next.display_name}. Отображаемое имя не меняет node_id/credential_id и не перевыпускает ключи.`,
      );
      await load();
    });
  };

  const openCaps = (node: Node) => {
    setCapTarget(node);
    setCapForm({
      mieru: capToForm(node.capabilities.find((c) => c.protocol === 'mieru')),
      hy2: capToForm(node.capabilities.find((c) => c.protocol === 'hy2')),
      awg: capToForm(node.capabilities.find((c) => c.protocol === 'awg')),
    });
  };

  const handleSaveCaps = () => {
    if (!capTarget) return;
    const target = capTarget;
    const capabilities: NodeCapabilityInput[] = [];
    for (const protocol of PROTOCOLS) {
      const row = capForm[protocol];
      if (!row.include) continue;
      const max = Number(row.max_credentials);
      capabilities.push({
        protocol,
        direct: row.direct,
        cascade_entry: row.cascade_entry,
        cascade_exit: row.cascade_exit,
        split_enabled: row.split_enabled,
        max_credentials: Number.isFinite(max) && max >= 1 ? Math.floor(max) : 500,
      });
    }
    if (capabilities.length === 0) {
      action.setError('Выберите хотя бы один протокол в capabilities.');
      return;
    }
    setCapTarget(null);
    setResultNotice(null);
    void action.run(async () => {
      await api.adminPutNodeCapabilities(target.node_id, {
        confirm: true,
        expected_revision: target.revision,
        capabilities,
      });
      setResultNotice(`Capabilities узла ${target.display_name} обновлены.`);
      await load();
    });
  };

  const updateCapRow = (protocol: Protocol, patch: Partial<CapFormRow>) => {
    setCapForm((prev) => ({ ...prev, [protocol]: { ...prev[protocol], ...patch } }));
  };

  return (
    <AdminLayout
      title="Узлы и capabilities"
      description="Отображаемые имена, включение, admin_only (Mithlond) и capabilities по протоколам. Переименование не влияет на credential_id."
    >
      <div className="toolbar">
        <Button variant="secondary" size="sm" onClick={() => void load()} busy={loading}>
          Обновить
        </Button>
      </div>
      {resultNotice && <Notice tone="success">{resultNotice}</Notice>}
      {action.error !== null && <ErrorBanner error={action.error} title="Действие не выполнено:" />}
      {loadError !== null && <ErrorBanner error={loadError} title="Не удалось загрузить узлы:" />}
      {loading && nodes.length === 0 ? (
        <Spinner label="Загружаем узлы…" />
      ) : nodes.length === 0 ? (
        <EmptyState>Узлы не найдены.</EmptyState>
      ) : (
        <div className="stack">
          {nodes.map((node) => (
            <article key={node.node_id} className="card admin-card" data-testid={`node-${node.slug}`}>
              <div className="admin-card-head">
                <div>
                  <h3>
                    {node.display_name}{' '}
                    <span className="muted small">
                      ({node.slug}, {node.country})
                    </span>
                  </h3>
                  <p className="muted small">
                    node_id <code>{node.node_id}</code> · revision {node.revision} · обновлён {formatDateTime(node.updated_at)}
                  </p>
                </div>
                <div className="badge-row">
                  <Badge tone={node.enabled ? 'success' : 'muted'}>{node.enabled ? 'enabled' : 'disabled'}</Badge>
                  <Badge tone={node.admin_only ? 'info' : 'neutral'}>{node.admin_only ? 'admin_only' : 'для всех'}</Badge>
                  <Badge
                    tone={
                      node.health.state === 'healthy' ? 'success' : node.health.state === 'unhealthy' ? 'danger' : 'warning'
                    }
                  >
                    health: {node.health.state}
                  </Badge>
                  <Badge tone={node.health.gate_reachable ? 'success' : 'danger'}>
                    gate: {node.health.gate_reachable ? 'reachable' : 'unreachable'}
                  </Badge>
                </div>
              </div>
              <p className="muted small">
                Последняя проверка: {formatDateTime(node.health.last_checked, 'нет данных')}
                {node.health.last_error_class ? ` · последняя ошибка: ${node.health.last_error_class}` : ''}
              </p>
              <NodeCapabilitiesTable node={node} />
              <div className="profile-actions">
                <Button size="sm" variant="secondary" onClick={() => openEdit(node)} disabled={action.busy}>
                  Изменить
                </Button>
                <Button size="sm" variant="ghost" onClick={() => openCaps(node)} disabled={action.busy}>
                  Capabilities
                </Button>
              </div>
            </article>
          ))}
        </div>
      )}

      {editTarget && (
        <Modal
          title={`Изменить узел ${editTarget.display_name}`}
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
              <Field label="Отображаемое имя" htmlFor="node-display-name" hint="Меняется без перевыпуска ключей и смены credential_id.">
                <input
                  id="node-display-name"
                  type="text"
                  maxLength={64}
                  value={editName}
                  onChange={(e) => setEditName(e.target.value)}
                />
              </Field>
              <Field label="Страна (ISO 3166-1 alpha-2)" htmlFor="node-country">
                <input
                  id="node-country"
                  type="text"
                  maxLength={2}
                  value={editCountry}
                  onChange={(e) => setEditCountry(e.target.value.toUpperCase())}
                />
              </Field>
            </div>
            <label className="checkbox-row">
              <input type="checkbox" checked={editEnabled} onChange={(e) => setEditEnabled(e.target.checked)} />
              <span>Узел включён (enabled)</span>
            </label>
            <label className="checkbox-row">
              <input type="checkbox" checked={editAdminOnly} onChange={(e) => setEditAdminOnly(e.target.checked)} />
              <span>admin_only (Mithlond: только администраторы, не fallback)</span>
            </label>
            <p className="muted small">
              Отправляется PATCH с <code>confirm: true</code> и <code>expected_revision: {editTarget.revision}</code>.
            </p>
          </div>
        </Modal>
      )}

      {capTarget && (
        <Modal
          title={`Capabilities: ${capTarget.display_name}`}
          onClose={() => setCapTarget(null)}
          wide
          footer={
            <>
              <Button variant="secondary" onClick={() => setCapTarget(null)}>
                Отмена
              </Button>
              <Button onClick={handleSaveCaps} busy={action.busy}>
                Сохранить capabilities
              </Button>
            </>
          }
        >
          <p className="muted">
            PUT заменяет список capabilities узла. Отметьте протоколы и флаги; текущее число credentials сохраняется.
          </p>
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th>Протокол</th>
                  <th>вкл.</th>
                  <th>direct</th>
                  <th>entry</th>
                  <th>exit</th>
                  <th>split</th>
                  <th>max</th>
                </tr>
              </thead>
              <tbody>
                {PROTOCOLS.map((protocol) => {
                  const row = capForm[protocol];
                  return (
                    <tr key={protocol}>
                      <td>{PROTOCOL_LABELS[protocol]}</td>
                      <td>
                        <input
                          type="checkbox"
                          aria-label={`${protocol} включён`}
                          checked={row.include}
                          onChange={(e) => updateCapRow(protocol, { include: e.target.checked })}
                        />
                      </td>
                      <td>
                        <input
                          type="checkbox"
                          aria-label={`${protocol} direct`}
                          checked={row.direct}
                          disabled={!row.include}
                          onChange={(e) => updateCapRow(protocol, { direct: e.target.checked })}
                        />
                      </td>
                      <td>
                        <input
                          type="checkbox"
                          aria-label={`${protocol} cascade_entry`}
                          checked={row.cascade_entry}
                          disabled={!row.include}
                          onChange={(e) => updateCapRow(protocol, { cascade_entry: e.target.checked })}
                        />
                      </td>
                      <td>
                        <input
                          type="checkbox"
                          aria-label={`${protocol} cascade_exit`}
                          checked={row.cascade_exit}
                          disabled={!row.include}
                          onChange={(e) => updateCapRow(protocol, { cascade_exit: e.target.checked })}
                        />
                      </td>
                      <td>
                        <input
                          type="checkbox"
                          aria-label={`${protocol} split_enabled`}
                          checked={row.split_enabled}
                          disabled={!row.include}
                          onChange={(e) => updateCapRow(protocol, { split_enabled: e.target.checked })}
                        />
                      </td>
                      <td>
                        <input
                          type="number"
                          min={1}
                          aria-label={`${protocol} max_credentials`}
                          className="input-narrow"
                          value={row.max_credentials}
                          disabled={!row.include}
                          onChange={(e) => updateCapRow(protocol, { max_credentials: e.target.value })}
                        />
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
          <p className="muted small">
            Отправляется PUT с <code>confirm: true</code> и <code>expected_revision: {capTarget.revision}</code>.
          </p>
        </Modal>
      )}

      <StepUpDialog open={action.stepUpOpen} onClose={action.closeStepUp} onSubmit={action.submitStepUp} />
    </AdminLayout>
  );
}
