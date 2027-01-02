import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { CascadeOverviewResponse, HealthMatrixResponse, Node, NodeDiagnostic, Operation, Profile, RegistrationRequest } from '../../api/types';
import { useAuth } from '../../auth/AuthContext';
import { useMediaQuery } from '../../hooks/useMediaQuery';
import { AdminLayout } from '../../components/AdminLayout';
import { AvailabilityChart } from '../../components/AvailabilityChart';
import { Btn, ErrorBanner, Sheet, Spinner, showToast } from '../../ds/ui';
import { formatDateTime } from '../../lib/format';
import { blockTypeLabel, nodeEffectiveHealth } from '../../lib/diagnostics';
import { profileCascadeMode } from '../../lib/cascadeMode';
import { MonitoringMetrics } from '../../components/admin/monitoring/MonitoringMetrics';
import { MonitoringZones } from '../../components/admin/monitoring/MonitoringZones';
import { MonitoringOperations } from '../../components/admin/monitoring/MonitoringOperations';
import { MonitoringInspector } from '../../components/admin/monitoring/MonitoringInspector';
import { MonitoringNodeHealth } from '../../components/admin/monitoring/MonitoringNodeHealth';
import { MonitoringDiagnosticSheet } from '../../components/admin/monitoring/MonitoringDiagnosticSheet';
import type { NodeIssue } from '../../components/admin/monitoring/model';

export function AdminMonitoringPage() {
  const { api } = useAuth();
  const [nodes, setNodes] = useState<Node[]>([]);
  const [healthMatrix, setHealthMatrix] = useState<HealthMatrixResponse | null>(null);
  const [cascades, setCascades] = useState<CascadeOverviewResponse | null>(null);
  const [pendingRegs, setPendingRegs] = useState<RegistrationRequest[]>([]);
  const [operations, setOperations] = useState<Operation[]>([]);
  const [profiles, setProfiles] = useState<Profile[]>([]);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [sources, setSources] = useState({ nodes: false, cascades: false, registrations: false, operations: false });
  const [selectedNodeId, setSelectedNodeId] = useState<string | null>(null);
  const inspectorTrigger = useRef<HTMLElement | null>(null);
  const [inspectorOpen, setInspectorOpen] = useState(false);
  const compact = useMediaQuery('(max-width: 1279px)');
  const [checkNode, setCheckNode] = useState<Node | null>(null);
  const [checkHistory, setCheckHistory] = useState<NodeDiagnostic[]>([]);
  const [recheckBusyId, setRecheckBusyId] = useState<string | null>(null);
  const [bulkRecheckBusy, setBulkRecheckBusy] = useState(false);

  const loadMatrix = useCallback(async () => {
    try {
      const response = await api.adminListHealth();
      setHealthMatrix(response);
    } catch {
      // Older Control Plane versions continue to supply the inspector's existing diagnostics.
    }
  }, [api]);

  const load = useCallback(async () => {
    setRefreshing(true);
    setError(null);
    const results = await Promise.allSettled([
      api.adminListNodes(),
      api.adminGetCascades(),
      api.adminListRegistrations({ status: 'pending' }),
      api.adminListOperations(),
      api.adminListProfiles(),
    ]);
    const [nodesRes, cascadesRes, regsRes, opsRes, profilesRes] = results;
    if (nodesRes.status === 'fulfilled') setNodes(nodesRes.value.items);
    if (cascadesRes.status === 'fulfilled') setCascades(cascadesRes.value);
    if (regsRes.status === 'fulfilled') setPendingRegs(regsRes.value.items);
    if (opsRes.status === 'fulfilled') setOperations(opsRes.value.items);
    if (profilesRes.status === 'fulfilled') setProfiles(profilesRes.value.items);
    setSources((prev) => ({
      nodes: prev.nodes || nodesRes.status === 'fulfilled',
      cascades: prev.cascades || cascadesRes.status === 'fulfilled',
      registrations: prev.registrations || regsRes.status === 'fulfilled',
      operations: prev.operations || opsRes.status === 'fulfilled',
    }));
    const firstError = results.find((r) => r.status === 'rejected');
    if (firstError && firstError.status === 'rejected') setError(firstError.reason);
    setLoading(false);
    setRefreshing(false);
  }, [api]);

  useEffect(() => {
    void load();
    void loadMatrix();
    const timer = setInterval(() => {
      if (document.visibilityState === 'visible') void loadMatrix();
    }, 30_000);
    return () => clearInterval(timer);
  }, [load, loadMatrix]);

  const protocols = cascades?.protocols ?? [];
  const awgModeCounts = useMemo(() => {
    const counts = { split: 0, full: 0 };
    for (const profile of profiles) {
      if (profile.protocol !== 'awg' || profile.route !== 'cascade') continue;
      if (profile.status === 'revoked' || profile.status === 'failed') continue;
      counts[profileCascadeMode(profile) ?? 'split'] += 1;
    }
    return counts;
  }, [profiles]);

  const profileCountForNode = useCallback(
    (nodeId: string) => profiles.filter((p) => p.node?.node_id === nodeId).length,
    [profiles],
  );

  const unhealthyNodes: NodeIssue[] = useMemo(
    () =>
      nodes
        .filter((n) => {
          const effective = nodeEffectiveHealth(n);
          if (n.presentation_health) return effective === 'unhealthy';
          return effective === 'unhealthy' || (effective !== 'degraded' && !n.health.gate_reachable);
        })
        .map((node) => ({ node, affectedProfiles: profileCountForNode(node.node_id) })),
    [nodes, profileCountForNode],
  );

  const partialNodes: NodeIssue[] = useMemo(
    () =>
      nodes
        .filter((n) => nodeEffectiveHealth(n) === 'degraded')
        .map((node) => ({ node, affectedProfiles: profileCountForNode(node.node_id) })),
    [nodes, profileCountForNode],
  );

  const capacityIssues = useMemo(() => {
    const out: Array<{ node: Node; protocol: string; current: number; max: number; percent: number }> = [];
    for (const node of nodes) {
      for (const cap of node.capabilities) {
        const max = cap.max_credentials ?? 0;
        const current = cap.current_credentials ?? 0;
        const percent = max > 0 ? Math.round((current / max) * 100) : 0;
        if (percent >= (cap.capacity_warning_percent ?? 80)) {
          out.push({ node, protocol: cap.protocol, current, max, percent });
        }
      }
    }
    return out;
  }, [nodes]);

  const unknownGateCascades = protocols.filter((p) => p.gate_state === 'unknown');
  const unavailableCascades = protocols.filter((p) => p.gate_state === 'known' && !p.available);
  const healthyNodes = nodes.filter((n) => nodeEffectiveHealth(n) === 'healthy' && (n.presentation_health != null || n.health.gate_reachable));
  const activeExits = protocols.filter((p) => p.gate_state === 'known' && p.active_exit).length;
  const pendingOps = operations.filter((o) => o.status === 'pending' || o.status === 'dispatched');
  const sortedOps = useMemo(
    () => [...operations].sort((a, b) => new Date(b.created_at).getTime() - new Date(a.created_at).getTime()),
    [operations],
  );
  const recentOps = useMemo(() => sortedOps.slice(0, 6), [sortedOps]);
  const trackedOp =
    sortedOps.find((o) => o.status === 'pending' || o.status === 'dispatched') ?? sortedOps[0] ?? null;
  const trackedStep =
    trackedOp?.status === 'pending' ? 0 : trackedOp?.status === 'dispatched' ? 1 : trackedOp?.status === 'applied' ? 2 : -1;

  const selectedNode = useMemo(() => {
    if (selectedNodeId) {
      const found = nodes.find((n) => n.node_id === selectedNodeId);
      if (found) return found;
    }
    return unhealthyNodes[0]?.node ?? partialNodes[0]?.node ?? (capacityIssues[0] ? capacityIssues[0].node : null) ?? nodes[0] ?? null;
  }, [capacityIssues, nodes, selectedNodeId, unhealthyNodes, partialNodes]);
  const selectedMatrix = healthMatrix?.nodes.find((item) => item.node_id === selectedNode?.node_id);

  const syncTime = useMemo(() => {
    const latest = nodes
      .map((n) => n.diagnostics?.checked_at ?? n.health.last_checked)
      .filter((v): v is string => !!v)
      .sort()
      .pop();
    return latest ? formatDateTime(latest) : '—';
  }, [nodes]);

  const openDiagnosticSheet = useCallback(
    async (node: Node) => {
      setSelectedNodeId(node.node_id);
      setCheckNode(node);
      setCheckHistory([]);
      try {
        const res = await api.adminGetNodeDiagnostics(node.node_id);
        setCheckNode((prev) => (prev && prev.node_id === node.node_id ? { ...prev, diagnostics: res.diagnostic } : prev));
        setCheckHistory(res.history);
      } catch {
        // fallback to node.diagnostics from /v1/admin/nodes
      }
    },
    [api],
  );

  const recheckNode = useCallback(
    async (node: Node) => {
      setRecheckBusyId(node.node_id);
      try {
        const res = await api.adminRecheckNodeDiagnostics(node.node_id);
        setCheckNode((prev) =>
          prev && prev.node_id === node.node_id
            ? {
                ...prev,
                diagnostics: res.diagnostic,
                health: {
                  ...prev.health,
                  last_checked: res.diagnostic.checked_at ?? prev.health.last_checked,
                },
              }
            : prev,
        );
        setCheckHistory(res.history);
        await load();
        showToast(`Проверка ${node.display_name}: ${blockTypeLabel(res.diagnostic.block_type)}`, 'refresh');
      } catch (err) {
        showToast(`Проверка ${node.display_name} не выполнена: ${err instanceof Error ? err.message : 'ошибка'}`, 'alert');
      } finally {
        setRecheckBusyId(null);
      }
    },
    [api, load],
  );

  const recheckAll = useCallback(async () => {
    setBulkRecheckBusy(true);
    try {
      const results = await Promise.allSettled(nodes.map((n) => api.adminRecheckNodeDiagnostics(n.node_id)));
      const failed = results.filter((r) => r.status === 'rejected').length;
      await load();
      showToast(
        failed === 0
          ? `Диагностика выполнена для ${nodes.length} узлов`
          : `Диагностика: ${nodes.length - failed} ок, ${failed} с ошибкой`,
        failed === 0 ? 'refresh' : 'alert',
      );
    } finally {
      setBulkRecheckBusy(false);
    }
  }, [api, load, nodes]);

  const selectedHealth = selectedNode ? nodeEffectiveHealth(selectedNode) : 'unknown';
  const selectedDiagnostic = selectedNode?.diagnostics ?? null;
  const selectedChecks = selectedDiagnostic?.checks?.slice(0, 6) ?? [];
  const inspector = (
    <MonitoringInspector compact={compact}
      selectedNode={selectedNode}
      selectedHealth={selectedHealth}
      selectedDiagnostic={selectedDiagnostic}
      selectedChecks={selectedChecks}
      profileCountForNode={profileCountForNode}
      trackedOp={trackedOp}
      trackedStep={trackedStep}
      recheckBusyId={recheckBusyId}
      bulkRecheckBusy={bulkRecheckBusy}
      openDiagnosticSheet={openDiagnosticSheet}
      recheckNode={recheckNode}
      matrix={selectedMatrix && (
        <MonitoringNodeHealth key={selectedMatrix.node_id} api={api} summary={selectedMatrix} refresh={loadMatrix}
          controlPlane={healthMatrix?.control_plane} sensors={healthMatrix?.sensors} />
      )}
    />
  );

  return (
    <AdminLayout
      title="Мониторинг кластера"
      eyebrow="Админка / Обзор кластера"
      description="Сначала аварии и проблемы, затем потенциальные блокировки и рабочие объекты. Проверки выполняются с выбранного API-узла."
      actions={
        <>
          <span className="ad-sync" title="Последняя синхронизация">
            <span className="beacon beacon--green" aria-hidden="true" />
            Данные свежие · <span>{syncTime}</span>
          </span>
          <Btn variant="secondary" size="sm" icon="refresh" onClick={() => {
            void load();
            void loadMatrix();
          }} busy={refreshing}>
            Обновить
          </Btn>
          <Btn variant="primary" size="sm" icon="zap" onClick={() => void recheckAll()} busy={bulkRecheckBusy} disabled={nodes.length === 0}>
            Проверить все
          </Btn>
        </>
      }
    >
      {error !== null && error !== undefined && <ErrorBanner error={error} title="Часть данных не загрузилась:" />}
      {loading && nodes.length === 0 ? (
        <Spinner label="Загружаем мониторинг кластера…" />
      ) : (
        <>
          <MonitoringMetrics
            sources={sources}
            healthyNodeCount={healthyNodes.length}
            totalNodes={nodes.length}
            activeExits={activeExits}
            protocolCount={protocols.length}
            pendingRegistrations={pendingRegs.length}
            pendingOperations={pendingOps.length}
          />

          <AvailabilityChart />
          <div className="ad-main-grid" style={{ marginTop: 18 }}>
            <div className="ad-col">
              <MonitoringZones
                unhealthyNodes={unhealthyNodes}
                partialNodes={partialNodes}
                capacityIssues={capacityIssues}
                unavailableCascades={unavailableCascades}
                unknownGateCascades={unknownGateCascades}
                healthyNodes={healthyNodes}
                awgModeCounts={awgModeCounts}
                recheckBusyId={recheckBusyId}
                bulkRecheckBusy={bulkRecheckBusy}
                openDiagnosticSheet={openDiagnosticSheet}
                recheckNode={recheckNode}
                setSelectedNodeId={(id) => {
                  setSelectedNodeId(id);
                  if (compact) {
                    inspectorTrigger.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
                    setInspectorOpen(true);
                  }
                }}
              />

              <MonitoringOperations recentOps={recentOps} />
            </div>

            {compact ? (
              <Sheet open={inspectorOpen && !checkNode} onClose={() => setInspectorOpen(false)}
                title={selectedNode?.display_name ?? 'Узел'} eyebrow="Инспектор" returnFocus={inspectorTrigger.current}>
                {inspector}
              </Sheet>
            ) : inspector}
          </div>
        </>
      )}

      <MonitoringDiagnosticSheet
        checkNode={checkNode}
        checkHistory={checkHistory}
        profileCountForNode={profileCountForNode}
        recheckBusyId={recheckBusyId}
        bulkRecheckBusy={bulkRecheckBusy}
        onClose={() => setCheckNode(null)}
        recheckNode={recheckNode}
      />
    </AdminLayout>
  );
}
