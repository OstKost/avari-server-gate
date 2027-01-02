import { AnimatedDetails } from '../../ds/disclosure';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { isApiError } from '../../api/errors';
import type {
  AvailabilityResponse,
  CascadeOverviewResponse,
  CascadeProtocolView,
  DiagnosticsStatusResponse,
  Node,
  NodeCapabilityInput,
  Profile,
  Protocol,
} from '../../api/types';
import { PROTOCOLS, PROTOCOL_LABELS } from '../../api/types';
import { useAuth } from '../../auth/AuthContext';
import { AdminLayout } from '../../components/AdminLayout';
import { OperationProgress } from '../../components/OperationProgress';
import { ConfirmDialog, ErrorBanner, EmptyState, Spinner } from '../../components/ui';
import { Btn, Chip, Icon, NoticeBox } from '../../ds/ui';
import { useSlidingIndicator } from '../../hooks/useSlidingIndicator';
import { useAdminAction } from '../../hooks/useAdminAction';
import { useOperationPolling } from '../../hooks/useOperation';
import { nodeEffectiveHealth } from '../../lib/diagnostics';
import { Link, useRouter } from '../../lib/router';
import { profileCascadeMode, supportsAwgCascadeModes } from '../../lib/cascadeMode';
import { capToForm, NodeCard, NodeDetails, type CapFormRow } from '../../components/admin/infra/NodeCards';
import { CascadeOverviewCard, ProtocolCascadeDetails } from '../../components/admin/infra/CascadeViews';
import { DiagnosticsSensorsCard } from '../../components/admin/infra/DiagnosticsSensorsCard';
import { CapabilitiesSheet, NodeEditSheet } from '../../components/admin/infra/NodeSheets';

export function AdminInfraPage() {
  const { api } = useAuth();
  const { path, search } = useRouter();
  const section = new URLSearchParams(search).get('section') === 'diagnostics'
    ? 'diagnostics'
    : path === '/admin/cascades' ? 'cascades' : 'nodes';
  const indicator = useSlidingIndicator<HTMLElement>(section);
  const action = useAdminAction();
  const switchOp = useOperationPolling(api);
  const [nodes, setNodes] = useState<Node[]>([]);
  const [cascades, setCascades] = useState<CascadeOverviewResponse | null>(null);
  const [profiles, setProfiles] = useState<Profile[]>([]);
  const [availability, setAvailability] = useState<AvailabilityResponse | null>(null);
  const [diagStatus, setDiagStatus] = useState<DiagnosticsStatusResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [loadError, setLoadError] = useState<unknown>(null);
  const [resultNotice, setResultNotice] = useState<string | null>(null);

  const [selectedNodeId, setSelectedNodeId] = useState<string | null>(null);
  const selectedNode = nodes.find((node) => node.node_id === selectedNodeId);
  const [editTarget, setEditTarget] = useState<Node | null>(null);
  const [editName, setEditName] = useState('');
  const [editCountry, setEditCountry] = useState('');
  const [editEnabled, setEditEnabled] = useState(true);
  const [editAdminOnly, setEditAdminOnly] = useState(false);
  const [editBillingExclusive, setEditBillingExclusive] = useState(false);
  const [editMonthlyCost, setEditMonthlyCost] = useState('0');
  const [capTarget, setCapTarget] = useState<Node | null>(null);
  const [capForm, setCapForm] = useState<Record<Protocol, CapFormRow>>(
    () =>
      Object.fromEntries(PROTOCOLS.map((protocol) => [protocol, capToForm(undefined)])) as Record<
        Protocol,
        CapFormRow
      >,
  );
  const [selectedProtocol, setSelectedProtocol] = useState<Protocol | null>(null);
  const [confirmSwitch, setConfirmSwitch] = useState<{ view: CascadeProtocolView; targetId: string; reason: string } | null>(null);

  const load = useCallback(async () => {
    setRefreshing(true);
    setLoadError(null);
    const [nodesRes, cascadesRes, diagRes, profilesRes, availabilityRes] = await Promise.allSettled([
      api.adminListNodes(),
      api.adminGetCascades(),
      api.adminGetDiagnosticsStatus(),
      api.adminListProfiles(),
      api.getAvailability(),
    ]);
    if (nodesRes.status === 'fulfilled') setNodes(nodesRes.value.items);
    if (cascadesRes.status === 'fulfilled') setCascades(cascadesRes.value);
    if (diagRes.status === 'fulfilled') setDiagStatus(diagRes.value);
    if (profilesRes.status === 'fulfilled') setProfiles(profilesRes.value.items);
    if (availabilityRes.status === 'fulfilled') setAvailability(availabilityRes.value);
    const err = [nodesRes, cascadesRes, diagRes].find((r) => r.status === 'rejected');
    if (err && err.status === 'rejected') setLoadError(err.reason);
    setLoading(false);
    setRefreshing(false);
  }, [api]);

  useEffect(() => {
    void load();
  }, [load]);

  const protocolViews = useMemo(() => cascades?.protocols ?? [], [cascades]);
  const selectedCascade = protocolViews.find((view) => view.protocol === selectedProtocol);
  const awgModeCounts = useMemo(() => {
    const counts = { split: 0, full: 0 };
    for (const profile of profiles) {
      if (profile.protocol !== 'awg' || profile.route !== 'cascade') continue;
      if (profile.status === 'revoked' || profile.status === 'failed') continue;
      counts[profileCascadeMode(profile) ?? 'split'] += 1;
    }
    return counts;
  }, [profiles]);
  const awgModesSupported = supportsAwgCascadeModes(availability, 'awg');
  const targetNodeName = (protocol: Protocol, nodeId: string): string => {
    const view = protocolViews.find((p) => p.protocol === protocol);
    return view?.exit_pool.exits.find((e) => e.node_id === nodeId)?.display_name ?? nodeId;
  };

  const openEdit = (node: Node) => {
    setEditTarget(node);
    setEditName(node.display_name);
    setEditCountry(node.country);
    setEditEnabled(node.enabled);
    setEditAdminOnly(node.admin_only);
    setEditBillingExclusive(!!node.billing_exclusive);
    setEditMonthlyCost(String(node.monthly_cost_lmt ?? 0));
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
    const nextCost = Math.max(0, Math.floor(Number(editMonthlyCost) || 0));
    setEditTarget(null);
    setResultNotice(null);
    void action.run(async () => {
      await api.adminUpdateNode(target.node_id, {
        confirm: true,
        expected_revision: target.revision,
        ...next,
        ...(editBillingExclusive !== !!target.billing_exclusive ? { billing_exclusive: editBillingExclusive } : {}),
        ...(nextCost !== (target.monthly_cost_lmt ?? 0) ? { monthly_cost_lmt: nextCost } : {}),
      });
      setResultNotice(
        `Узел обновлён: ${next.display_name}. Отображаемое имя не меняет node_id/credential_id и не перевыпускает ключи.`,
      );
      await load();
    });
  };

  const openCaps = (node: Node) => {
    setCapTarget(node);
    setCapForm(
      Object.fromEntries(
        PROTOCOLS.map((protocol) => [
          protocol,
          capToForm(node.capabilities.find((c) => c.protocol === protocol)),
        ]),
      ) as Record<Protocol, CapFormRow>,
    );
  };

  const updateCapRow = (protocol: Protocol, patch: Partial<CapFormRow>) => {
    setCapForm((prev) => ({ ...prev, [protocol]: { ...prev[protocol], ...patch } }));
  };

  const handleSaveCaps = () => {
    if (!capTarget) return;
    const target = capTarget;
    const capabilities: NodeCapabilityInput[] = [];
    for (const protocol of PROTOCOLS) {
      const row = capForm[protocol];
      if (!row.include) continue;
      const rawMax = row.max_credentials.trim();
      const max = rawMax === '' ? 0 : Number(rawMax);
      if (!Number.isSafeInteger(max) || max < 0) {
        action.setError(`${PROTOCOL_LABELS[protocol]}: max_credentials должен быть целым числом ≥ 0 или пустым (без лимита).`);
        return;
      }
      capabilities.push({
        protocol,
        direct: row.direct,
        cascade_entry: row.cascade_entry,
        cascade_exit: row.cascade_exit,
        split_enabled: row.split_enabled,
        max_credentials: max,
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

  const handleConfirmSwitch = () => {
    if (!confirmSwitch) return;
    const { view, targetId, reason } = confirmSwitch;
    setSelectedProtocol(null);
    setConfirmSwitch(null);
    setResultNotice(null);
    switchOp.reset();
    void action.run(async () => {
      const res = await api.adminSwitchCascadeExit(view.protocol, {
        confirm: true,
        expected_revision: view.revision,
        target_exit_node_id: targetId,
        ...(reason ? { reason } : {}),
      });
      setResultNotice(
        `Switch ${PROTOCOL_LABELS[view.protocol]} → ${targetNodeName(view.protocol, targetId)} принят (202): operation ${res.operation_id}.`,
      );
      switchOp.track(res.operation_id, (op) => {
        if (op.status === 'applied') void load();
      });
      void load();
    });
  };

  const sensorIssues = diagStatus?.enabled
    ? diagStatus.external_probes.filter((probe) => probe.status !== 'ok').length
    : 0;
  const legacyTitle = path === '/admin/nodes' ? 'Узлы и capabilities' : 'Каскады и активный Exit';
  const healthyNodes = nodes.filter((n) => nodeEffectiveHealth(n) === 'healthy' && (n.presentation_health != null || n.health.gate_reachable)).length;

  return (
    <AdminLayout
      title="Узлы и каскады"
      srHeading={legacyTitle}
      eyebrow="Админка / Инфраструктура"
      description="Управление серверами, каскадами и результатами проверок."
      actions={
        <>
          <Chip tone={healthyNodes === nodes.length && nodes.length > 0 ? 'success' : 'warning'}>
            Доступно узлов: {healthyNodes} из {nodes.length}
          </Chip>
          <Btn variant="secondary" size="sm" icon="refresh" onClick={() => void load()} busy={refreshing}>
            Обновить данные
          </Btn>
        </>
      }
    >
      {loadError !== null && loadError !== undefined && <ErrorBanner error={loadError} title="Не удалось загрузить инфраструктуру:" />}
      {action.error !== null && (
        <div className="stack stack--sm">
          <ErrorBanner error={action.error} title="Действие не выполнено:" />
          {isApiError(action.error) && action.error.code === 'REVISION_CONFLICT' && (
            <div>
              <Btn variant="secondary" size="sm" onClick={() => void load()}>
                Обновить состояние
              </Btn>
            </div>
          )}
        </div>
      )}
      {resultNotice && <NoticeBox tone="success">{resultNotice}</NoticeBox>}
      <OperationProgress
        operation={switchOp.operation}
        error={switchOp.error}
        pending={switchOp.pending}
        onStop={switchOp.stop}
      />

      <nav ref={indicator.groupRef} className="tabs ad-infra-nav has-sliding-indicator" aria-label="Раздел инфраструктуры">
        <span ref={indicator.indicatorRef} className="ui-indicator" aria-hidden="true" />
        {([
          ['nodes', '/admin/nodes', 'Узлы'],
          ['cascades', '/admin/cascades', 'Каскады'],
          ['diagnostics', '/admin/nodes?section=diagnostics', 'Диагностика'],
        ] as const).map(([id, to, label]) => (
          <Link key={id} to={to} className={`tab${section === id ? ' is-active' : ''}`}
            aria-current={section === id ? 'page' : undefined}>
            {label}
            {id === 'diagnostics' && sensorIssues > 0 && (
              <span className="count" title="Сенсоры, требующие внимания">
                {sensorIssues}<span className="sr-only"> требуют внимания</span>
              </span>
            )}
          </Link>
        ))}
      </nav>

      {loading && nodes.length === 0 && !cascades ? (
        <Spinner label="Загружаем узлы и каскады…" />
      ) : (
        <>
          {section === 'diagnostics' && (
            <>
              <div className="ad-section-head">
                <h2>
                  Диагностика и сенсоры <span className="count count--soft">{diagStatus?.external_probes.length ?? 0}</span>
                </h2>
                <span className="small muted">config.yaml → diagnostics · control-точка и внешние probe-сенсоры</span>
              </div>
              {diagStatus ? (
                <DiagnosticsSensorsCard status={diagStatus} />
              ) : (
                <EmptyState>Нет данных о диагностике и сенсорах.</EmptyState>
              )}
            </>
          )}
          {section === 'nodes' && (
            <AnimatedDetails className="ad-nodes" open>
              <summary className="ad-nodes__summary">
                <h2>Узлы <span className="count count--soft">{nodes.length}</span></h2>
                <Icon name="chevron-down" />
              </summary>
              <div>
                {nodes.length === 0 ? (
                  <EmptyState>Узлы не найдены.</EmptyState>
                ) : (
                  <div className="ad-node-grid">
                    {nodes.map((node) => <NodeCard key={node.node_id} node={node} onOpen={() => setSelectedNodeId(node.node_id)} />)}
                  </div>
                )}
              </div>
            </AnimatedDetails>
          )}

          {section === 'cascades' && (
            <AnimatedDetails className="ad-nodes" open>
              <summary className="ad-nodes__summary">
                <h2>Каскады по протоколам <span className="count count--soft">{protocolViews.length}</span></h2>
                <Icon name="chevron-down" />
              </summary>
              <div>
                {protocolViews.length === 0 ? (
                  <EmptyState>Нет данных о каскадах.</EmptyState>
                ) : (
                  <div className="ad-cascade-grid">
                    {protocolViews.map((view) => (
                      <CascadeOverviewCard key={view.protocol} view={view} onOpen={() => setSelectedProtocol(view.protocol)} />
                    ))}
                  </div>
                )}
              </div>
            </AnimatedDetails>
          )}
        </>
      )}

      {selectedCascade && (
        <ProtocolCascadeDetails
          key={selectedCascade.protocol}
          view={selectedCascade}
          open={!confirmSwitch}
          onClose={() => setSelectedProtocol(null)}
          busy={action.busy}
          awgModes={selectedCascade.protocol === 'awg' ? { supported: awgModesSupported, ...awgModeCounts } : undefined}
          onSwitch={(targetId, reason) => setConfirmSwitch({ view: selectedCascade, targetId, reason })}
        />
      )}

      {selectedNode && (
        <NodeDetails
          node={selectedNode}
          busy={action.busy}
          onClose={() => setSelectedNodeId(null)}
          onEdit={() => {
            setSelectedNodeId(null);
            openEdit(selectedNode);
          }}
          onEditCapabilities={() => {
            setSelectedNodeId(null);
            openCaps(selectedNode);
          }}
        />
      )}
      {editTarget && (
        <NodeEditSheet
          target={editTarget}
          name={editName}
          setName={setEditName}
          country={editCountry}
          setCountry={setEditCountry}
          enabled={editEnabled}
          setEnabled={setEditEnabled}
          adminOnly={editAdminOnly}
          setAdminOnly={setEditAdminOnly}
          billingExclusive={editBillingExclusive}
          setBillingExclusive={setEditBillingExclusive}
          monthlyCost={editMonthlyCost}
          setMonthlyCost={setEditMonthlyCost}
          busy={action.busy}
          onClose={() => setEditTarget(null)}
          onSave={handleSaveEdit}
        />
      )}

      {capTarget && (
        <CapabilitiesSheet
          target={capTarget}
          form={capForm}
          onUpdate={updateCapRow}
          busy={action.busy}
          onClose={() => setCapTarget(null)}
          onSave={handleSaveCaps}
        />
      )}

      {confirmSwitch && (
        <ConfirmDialog
          title={`Переключить Exit для ${PROTOCOL_LABELS[confirmSwitch.view.protocol]}?`}
          confirmLabel="Переключить"
          busy={action.busy}
          onClose={() => setConfirmSwitch(null)}
          onConfirm={handleConfirmSwitch}
        >
          <p>
            Активный Exit протокола <strong>{PROTOCOL_LABELS[confirmSwitch.view.protocol]}</strong> будет переключён на{' '}
            <strong>{targetNodeName(confirmSwitch.view.protocol, confirmSwitch.targetId)}</strong>. Маршрут изменится для
            всех пользователей протокола сразу; клиентские профили и credential_id не изменятся. Действие требует
            подтверждения личности (step-up) и будет записано в аудит.
          </p>
          {confirmSwitch.reason && <p className="muted">Причина: {confirmSwitch.reason}</p>}
          <p className="muted small">
            Ожидаемая ревизия состояния: {confirmSwitch.view.revision}. При расхождении вернётся 409 REVISION_CONFLICT.
          </p>
        </ConfirmDialog>
      )}

    </AdminLayout>
  );
}
