import { AnimatedDetails } from '../../ds/disclosure';
import { AvailabilityChart } from '../../components/AvailabilityChart';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { useAuth } from '../../auth/AuthContext';
import { AdminLayout } from '../../components/AdminLayout';
import { Badge, Btn, Chip, CountryFlag, ErrorBanner, Icon, Meter, NoticeBox, Sheet, Spinner, countryName, showToast } from '../../ds/ui';
import { formatDateTime, shortId } from '../../lib/format';
import { serverArtSlug, serverArtStyle } from '../../lib/serverArt';
import {
  blockTypeDescription,
  blockTypeLabel,
  blockTypeTone,
  confidenceLabel,
  diagnosticDegradedExplanation,
  effectiveHealthLabel,
  effectiveHealthTone,
  nodeEffectiveHealth,
  probeLayerLabel,
  probeOutcomeLabel,
  probeOutcomeTone,
  summarizeVantages,
  vantageKindLabel,
  verdictLabel,
  verdictTone,
} from '../../lib/diagnostics';
import type { CascadeOverviewResponse, Node, NodeDiagnostic, Operation, Profile, RegistrationRequest } from '../../api/types';
import { profileCascadeMode } from '../../lib/cascadeMode';

const OP_STATUS_TONE: Record<string, 'success' | 'warning' | 'danger' | 'info' | 'neutral'> = {
  applied: 'success',
  pending: 'warning',
  dispatched: 'info',
  failed: 'danger',
  unknown: 'neutral',
};

function opTarget(op: Operation): string {
  if (op.profile_id) return shortId(op.profile_id, 12);
  if (op.node_id) return shortId(op.node_id, 12);
  if (op.user_id) return shortId(op.user_id, 12);
  return '—';
}

function nodeMaxCapacityPercent(node: Node): number | null {
  let maxPercent: number | null = null;
  for (const cap of node.capabilities) {
    if (!cap.max_credentials || cap.max_credentials <= 0) continue;
    const percent = Math.round(((cap.current_credentials ?? 0) / cap.max_credentials) * 100);
    maxPercent = maxPercent === null ? percent : Math.max(maxPercent, percent);
  }
  return maxPercent;
}

interface NodeIssue {
  node: Node;
  affectedProfiles: number;
}

export function AdminMonitoringPage() {
  const { api } = useAuth();
  const [nodes, setNodes] = useState<Node[]>([]);
  const [cascades, setCascades] = useState<CascadeOverviewResponse | null>(null);
  const [pendingRegs, setPendingRegs] = useState<RegistrationRequest[]>([]);
  const [operations, setOperations] = useState<Operation[]>([]);
  const [profiles, setProfiles] = useState<Profile[]>([]);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [sources, setSources] = useState({ nodes: false, cascades: false, registrations: false, operations: false });
  const [selectedNodeId, setSelectedNodeId] = useState<string | null>(null);
  const [checkNode, setCheckNode] = useState<Node | null>(null);
  const [checkHistory, setCheckHistory] = useState<NodeDiagnostic[]>([]);
  const [recheckBusyId, setRecheckBusyId] = useState<string | null>(null);
  const [bulkRecheckBusy, setBulkRecheckBusy] = useState(false);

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
  }, [load]);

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
  const healthyNodes = nodes.filter((n) => nodeEffectiveHealth(n) === 'healthy' && n.health.gate_reachable);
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

  const totalIssues = unhealthyNodes.length + unavailableCascades.length;
  const selectedHealth = selectedNode ? nodeEffectiveHealth(selectedNode) : 'unknown';
  const selectedDiagnostic = selectedNode?.diagnostics ?? null;
  const selectedChecks = selectedDiagnostic?.checks?.slice(0, 6) ?? [];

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
          <Btn variant="secondary" size="sm" icon="refresh" onClick={() => void load()} busy={refreshing}>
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
          <div className="ad-metrics">
            <div className="ad-metric">
              <span className="ad-metric__icon ad-metric__icon--warning" aria-hidden="true">
                <Icon name="server" />
              </span>
              <div className="ad-metric__body">
                <div className="ad-metric__value">
                  {sources.nodes ? `${healthyNodes.length} / ${nodes.length}` : '—'}
                </div>
                <span className="ad-metric__label">Узлы онлайн</span>
              </div>
            </div>
            <div className="ad-metric">
              <span className="ad-metric__icon ad-metric__icon--warning" aria-hidden="true">
                <Icon name="route" />
              </span>
              <div className="ad-metric__body">
                <div className="ad-metric__value">
                  {sources.cascades ? `${activeExits} / ${protocols.length}` : '—'}
                </div>
                <span className="ad-metric__label">Активные Exit</span>
              </div>
            </div>
            <div className="ad-metric">
              <span className="ad-metric__icon" aria-hidden="true">
                <Icon name="inbox" />
              </span>
              <div className="ad-metric__body">
                <div className="ad-metric__value">{sources.registrations ? pendingRegs.length : '—'}</div>
                <span className="ad-metric__label">Заявки ждут решения</span>
              </div>
            </div>
            <div className="ad-metric">
              <span className="ad-metric__icon ad-metric__icon--teal" aria-hidden="true">
                <Icon name="activity" />
              </span>
              <div className="ad-metric__body">
                <div className="ad-metric__value">{sources.operations ? pendingOps.length : '—'}</div>
                <span className="ad-metric__label">Операции pending / applying</span>
              </div>
            </div>
          </div>

          <AvailabilityChart />
          <div className="ad-main-grid" style={{ marginTop: 18 }}>
            <div className="ad-col">
              <section aria-label="Зоны мониторинга">
                <AnimatedDetails className="ad-zone ad-zone--critical" open>
                  <summary className="ad-zone__head">
                    <span className="ad-zone__title">
                      <span className="ad-zone__count">{totalIssues}</span>
                      Проблемы и аварии
                    </span>
                    <span className="ad-zone__head-right">
                      <span className="ad-zone__meta">Требуют действия</span>
                      <Icon name="chevron-down" className="ad-zone__chevron" />
                    </span>
                  </summary>
                  <div className="ad-zone__body">
                    {unhealthyNodes.length === 0 && unavailableCascades.length === 0 && (
                      <p className="muted small">Аварий нет — все узлы и каскады отвечают.</p>
                    )}
                    {unhealthyNodes.map(({ node, affectedProfiles }) => (
                      <article
                        className="ad-issue"
                        key={node.node_id}
                        data-server-art={serverArtSlug(node.display_name) ?? undefined}
                        style={serverArtStyle(node.display_name)}
                      >
                        <div className="ad-issue__head">
                          <div className="ad-issue__identity">
                            <span className="ad-issue__icon" aria-hidden="true">
                              <Icon name="alert" />
                            </span>
                            <div>
                              <h2 className="ad-issue__title">Узел {node.display_name} недоступен</h2>
                              <p className="ad-issue__consequence">
                                {node.diagnostics?.summary ??
                                  `Узел не отвечает на проверки${node.health.last_checked ? ` (${formatDateTime(node.health.last_checked)})` : ''}.`}
                                {affectedProfiles > 0
                                  ? ` ${affectedProfiles} профилей на узле недоступны, резервный Exit выведен из пула.`
                                  : ' Профилей на узле нет.'}{' '}
                                Ключи не отзываются автоматически — дождитесь восстановления узла.
                              </p>
                            </div>
                          </div>
                          <div className="row row--wrap" style={{ gap: 6, justifyContent: 'flex-end' }}>
                            {node.diagnostics?.block_type && node.diagnostics.block_type !== 'unknown' && (
                              <Badge tone={blockTypeTone(node.diagnostics.block_type, node.diagnostics.verdict)} dot>
                                {blockTypeLabel(node.diagnostics.block_type)}
                              </Badge>
                            )}
                            <Badge tone="danger" dot>
                              Недоступен
                            </Badge>
                          </div>
                        </div>
                        <div className="ad-issue__meta">
                          {affectedProfiles > 0 && <Chip tone="danger">{affectedProfiles} профиля</Chip>}
                          <Chip>
                            <CountryFlag code={node.country} variant="xs" />
                            {countryName(node.country)} · {node.country}
                          </Chip>
                          <Chip>{node.capabilities.map((c) => c.protocol.toUpperCase()).join(' · ') || 'нет capabilities'}</Chip>
                          <Chip>
                            последняя проверка{' '}
                            {formatDateTime(node.diagnostics?.checked_at ?? node.health.last_checked, '—')}
                          </Chip>
                          {node.diagnostics && (
                            <Chip>
                              уверенность: {confidenceLabel(node.diagnostics.confidence)}
                              {node.diagnostics.stale ? ' · устарела' : ''}
                            </Chip>
                          )}
                        </div>
                        <div className="ad-issue__actions">
                          <Btn
                            variant="secondary"
                            size="sm"
                            icon="search"
                            onClick={() => void openDiagnosticSheet(node)}
                          >
                            Детальная проверка
                          </Btn>
                          <Btn
                            variant="primary"
                            size="sm"
                            icon="refresh"
                            busy={recheckBusyId === node.node_id}
                            disabled={bulkRecheckBusy}
                            onClick={() => void recheckNode(node)}
                          >
                            Повторить проверку
                          </Btn>
                          <span className="ad-issue__note">
                            Рекомендация: {blockTypeDescription(node.diagnostics?.block_type)}
                          </span>
                        </div>
                      </article>
                    ))}
                    {unavailableCascades.map((view) => (
                      <article className="ad-issue" key={`unavail-${view.protocol}`}>
                        <div className="ad-issue__head">
                          <div className="ad-issue__identity">
                            <span className="ad-issue__icon" aria-hidden="true">
                              <Icon name="route" />
                            </span>
                            <div>
                              <h2 className="ad-issue__title">Каскад {view.protocol.toUpperCase()} недоступен</h2>
                              <p className="ad-issue__consequence">
                                {view.reason?.message ?? 'Нет здорового Entry или Exit'} ({view.reason?.code ?? 'CASCADE_UNAVAILABLE'}). Прямые
                                подключения могут быть доступны.
                              </p>
                            </div>
                          </div>
                          <Badge tone="danger" dot>
                            Недоступен
                          </Badge>
                        </div>
                        <div className="ad-issue__meta">
                          <Chip>protocol {view.protocol}</Chip>
                          <Chip>проверено {formatDateTime(view.last_checked, '—')}</Chip>
                        </div>
                      </article>
                    ))}
                  </div>
                </AnimatedDetails>

                <AnimatedDetails className="ad-zone ad-zone--warning" open style={{ marginTop: 10 }}>
                  <summary className="ad-zone__head">
                    <span className="ad-zone__title">
                      <span className="ad-zone__count">{capacityIssues.length + unknownGateCascades.length + partialNodes.length}</span>
                      Потенциальные проблемы
                    </span>
                    <span className="ad-zone__head-right">
                      <span className="ad-zone__meta">Наблюдать</span>
                      <Icon name="chevron-down" className="ad-zone__chevron" />
                    </span>
                  </summary>
                  <div className="ad-zone__body">
                    {capacityIssues.length === 0 && unknownGateCascades.length === 0 && partialNodes.length === 0 && (
                      <p className="muted small">Потенциальных проблем нет.</p>
                    )}
                    {partialNodes.map(({ node, affectedProfiles }) => (
                      <article
                        className="ad-issue ad-issue--warning"
                        key={`partial-${node.node_id}`}
                        data-server-art={serverArtSlug(node.display_name) ?? undefined}
                        style={serverArtStyle(node.display_name)}
                      >
                        <div className="ad-issue__head">
                          <div className="ad-issue__identity">
                            <span className="ad-issue__icon" aria-hidden="true">
                              <Icon name="alert" />
                            </span>
                            <div>
                              <h2 className="ad-issue__title">Узел {node.display_name} доступен частично</h2>
                              <p className="ad-issue__consequence">
                                {node.diagnostics?.summary ??
                                  'Часть проверок, протоколов или точек наблюдения не отвечает.'}{' '}
                                {node.health.gate_reachable
                                  ? 'Gate отвечает, остальная часть сервисов узла работает.'
                                  : 'Gate недоступен, но часть сетевых проверок проходит.'}
                                {affectedProfiles > 0
                                  ? ` ${affectedProfiles} профилей на узле могут работать через доступные протоколы/точки.`
                                  : ' Профилей на узле нет.'}
                              </p>
                            </div>
                          </div>
                          <div className="row row--wrap" style={{ gap: 6, justifyContent: 'flex-end' }}>
                            {node.diagnostics?.block_type && node.diagnostics.block_type !== 'unknown' && (
                              <Badge tone={blockTypeTone(node.diagnostics.block_type, node.diagnostics.verdict)} dot>
                                {blockTypeLabel(node.diagnostics.block_type)}
                              </Badge>
                            )}
                            <Badge tone="warning" dot>
                              Частично доступен
                            </Badge>
                          </div>
                        </div>
                        <div className="ad-issue__meta">
                          {affectedProfiles > 0 && <Chip tone="warning">{affectedProfiles} профиля</Chip>}
                          <Chip>
                            <CountryFlag code={node.country} variant="xs" />
                            {countryName(node.country)} · {node.country}
                          </Chip>
                          <Chip>{node.capabilities.map((c) => c.protocol.toUpperCase()).join(' · ') || 'нет capabilities'}</Chip>
                          <Chip>
                            последняя проверка{' '}
                            {formatDateTime(node.diagnostics?.checked_at ?? node.health.last_checked, '—')}
                          </Chip>
                          {node.diagnostics && (
                            <Chip>
                              уверенность: {confidenceLabel(node.diagnostics.confidence)}
                              {node.diagnostics.stale ? ' · устарела' : ''}
                            </Chip>
                          )}
                        </div>
                        <div className="ad-issue__actions">
                          <Btn
                            variant="secondary"
                            size="sm"
                            icon="search"
                            onClick={() => void openDiagnosticSheet(node)}
                          >
                            Детальная проверка
                          </Btn>
                          <Btn
                            variant="primary"
                            size="sm"
                            icon="refresh"
                            busy={recheckBusyId === node.node_id}
                            disabled={bulkRecheckBusy}
                            onClick={() => void recheckNode(node)}
                          >
                            Повторить проверку
                          </Btn>
                          <span className="ad-issue__note">
                            Рекомендация: {blockTypeDescription(node.diagnostics?.block_type)}
                          </span>
                        </div>
                      </article>
                    ))}
                    {capacityIssues.map(({ node, protocol, current, max, percent }) => (
                      <article
                        className="ad-issue"
                        key={`${node.node_id}-${protocol}`}
                        data-server-art={serverArtSlug(node.display_name) ?? undefined}
                        style={serverArtStyle(node.display_name)}
                      >
                        <div className="ad-issue__head">
                          <div className="ad-issue__identity">
                            <span className="ad-issue__icon" aria-hidden="true">
                              <Icon name="activity" />
                            </span>
                            <div>
                              <h2 className="ad-issue__title">
                                Ёмкость {node.display_name} · {protocol.toUpperCase()} — {percent}%
                              </h2>
                              <p className="ad-issue__consequence">
                                Свободно {Math.max(0, max - current)} слотов из {max}. При заполнении новые профили начнут
                                получать отказ NO_ELIGIBLE_NODE.
                              </p>
                            </div>
                          </div>
                          <Badge tone="warning" dot>
                            Порог {node.capabilities.find((c) => c.protocol === protocol)?.capacity_warning_percent ?? 80}%
                          </Badge>
                        </div>
                        <div className="ad-issue__meta">
                          <span className="chip">
                            <CountryFlag code={node.country} variant="xs" />
                            {node.display_name} · {node.country}
                          </span>
                          <span className="chip chip--warning">
                            {protocol.toUpperCase()} {current} / {max}
                          </span>
                          <span className="chip">проверен {formatDateTime(node.health.last_checked, '—')}</span>
                        </div>
                        <div className="ad-issue__actions">
                          <div style={{ width: 180, flex: '0 1 180px' }}>
                            <Meter value={percent} tone="warning" label={`Заполненность ${node.display_name} ${protocol}`} />
                          </div>
                          <Btn
                            variant="secondary"
                            size="sm"
                            onClick={() => {
                              setSelectedNodeId(node.node_id);
                              showToast(`Узел ${node.display_name} выбран в инспекторе`, 'server');
                            }}
                          >
                            Открыть узел
                          </Btn>
                          <span className="ad-issue__note">Порог предупреждения — 80% заполненности протокола.</span>
                        </div>
                      </article>
                    ))}
                    {unknownGateCascades.map((view) => (
                      <article className="ad-issue" key={`gate-${view.protocol}`}>
                        <div className="ad-issue__head">
                          <div className="ad-issue__identity">
                            <span className="ad-issue__icon" aria-hidden="true">
                              <Icon name="shield-alert" />
                            </span>
                            <div>
                              <h2 className="ad-issue__title">{view.protocol.toUpperCase()}: состояние Gate неизвестно</h2>
                              <p className="ad-issue__consequence">
                                Gate не ответил на последнюю проверку. Активный Exit и здоровье пула могут быть устаревшими,
                                ручной switch заблокирован до восстановления связи. Прямые подключения работают.
                              </p>
                            </div>
                          </div>
                          <Badge tone="warning" dot>
                            gate: unknown
                          </Badge>
                        </div>
                        <div className="ad-issue__meta">
                          <Chip>последние данные {formatDateTime(view.last_checked, '—')}</Chip>
                          <Chip>прямой маршрут доступен</Chip>
                        </div>
                      </article>
                    ))}
                  </div>
                </AnimatedDetails>

                <AnimatedDetails className="ad-zone ad-zone--healthy" open style={{ marginTop: 10 }}>
                  <summary className="ad-zone__head">
                    <span className="ad-zone__title">
                      <span className="ad-zone__count">{healthyNodes.length}</span>
                      Рабочие объекты
                    </span>
                    <span className="ad-zone__head-right">
                      <span className="ad-zone__meta">Норма · Collector отвечает</span>
                      <Icon name="chevron-down" className="ad-zone__chevron" />
                    </span>
                  </summary>
                  <div className="ad-zone__body">
                    <div className="ad-health-grid">
                      {healthyNodes.map((node) => {
                        const maxPercent = nodeMaxCapacityPercent(node);
                        return (
                          <button
                            type="button"
                            className="ad-health-item"
                            key={node.node_id}
                            data-server-art={serverArtSlug(node.display_name) ?? undefined}
                            style={{ cursor: 'pointer', textAlign: 'left', ...serverArtStyle(node.display_name) }}
                            onClick={() => setSelectedNodeId(node.node_id)}
                          >
                            <span className="beacon beacon--green" aria-hidden="true" />
                            <CountryFlag code={node.country} variant="xs" />
                            <strong>{node.display_name}</strong>
                            <span>
                              {maxPercent !== null ? `${maxPercent}% · ` : ''}
                              {formatDateTime(node.health.last_checked, '—')}
                            </span>
                          </button>
                        );
                      })}
                      {healthyNodes.length === 0 && <p className="muted small">Нет доступных узлов.</p>}
                    </div>
                    <div className="row row--wrap" style={{ gap: 6, marginTop: 10 }} data-testid="awg-cascade-mode-counts">
                      <strong className="small">AWG-каскад · режимы:</strong>
                      <Chip>Раздельный: {awgModeCounts.split}</Chip>
                      <Chip>Полный: {awgModeCounts.full}</Chip>
                    </div>
                  </div>
                </AnimatedDetails>
              </section>

              <section className="card ad-card" aria-labelledby="ad-ops-title">
                <div className="ad-card__head">
                  <h2 id="ad-ops-title">
                    <Icon name="terminal" />
                    Последние операции
                  </h2>
                  <a
                    className="btn btn--ghost btn--sm"
                    href="/admin/operations"
                    onClick={(e) => {
                      e.preventDefault();
                      window.history.pushState({}, '', '/admin/operations');
                      window.dispatchEvent(new PopStateEvent('popstate'));
                    }}
                  >
                    Все операции
                    <Icon name="arrow-right" className="icon--sm" />
                  </a>
                </div>
                <div className="table-wrap">
                  <table className="table table--compact">
                    <thead>
                      <tr>
                        <th>operation_id</th>
                        <th>Тип</th>
                        <th>Статус</th>
                        <th>Цель</th>
                        <th>Создана</th>
                      </tr>
                    </thead>
                    <tbody>
                      {recentOps.length === 0 && (
                        <tr>
                          <td colSpan={5} className="muted">
                            Операций пока нет.
                          </td>
                        </tr>
                      )}
                      {recentOps.map((op) => (
                        <tr key={op.operation_id}>
                          <td>
                            <code title={op.operation_id}>{shortId(op.operation_id, 8)}</code>
                          </td>
                          <td>{op.type}</td>
                          <td>
                            <Badge tone={OP_STATUS_TONE[op.status] ?? 'neutral'} dot>
                              {op.status}
                            </Badge>
                          </td>
                          <td className="mono xs">{opTarget(op)}</td>
                          <td className="mono xs">{formatDateTime(op.created_at)}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </section>
            </div>

            <aside className="ad-aside" aria-label="Инспектор">
              <section className="card ad-inspector">
                <div className="ad-inspector__head">
                  <h2>
                    <Icon name="eye" />
                    Инспектор
                  </h2>
                  <Chip>{selectedNode?.display_name ?? '—'}</Chip>
                </div>
                {selectedNode ? (
                  <>
                    <div
                      className={`ad-inspector__entity${selectedHealth === 'healthy' ? '' : ' ad-inspector__entity--issue'}`}
                      data-server-art={serverArtSlug(selectedNode.display_name) ?? undefined}
                      style={{
                        ...(selectedHealth === 'healthy'
                          ? { borderColor: 'var(--color-border-subtle)', background: 'var(--color-surface-input)' }
                          : undefined),
                        ...serverArtStyle(selectedNode.display_name),
                      }}
                    >
                      <span
                        className="ad-inspector__entity-icon"
                        aria-hidden="true"
                        style={
                          selectedHealth === 'healthy'
                            ? { color: 'var(--color-status-success)', background: 'var(--color-status-success-soft)' }
                            : undefined
                        }
                      >
                        <Icon name={selectedHealth === 'healthy' ? 'shield-check' : 'alert'} />
                      </span>
                      <div className="ad-inspector__entity-text">
                        <strong>{selectedNode.display_name}</strong>
                        <span>
                          <CountryFlag code={selectedNode.country} variant="xs" />
                          {countryName(selectedNode.country)} ·{' '}
                          {selectedNode.capabilities.map((c) => c.protocol).join(', ') || 'нет протоколов'}
                        </span>
                      </div>
                    </div>
                    <div className="ad-inspector__meta">
                      <div className="ad-inspector__meta-item">
                        <small>Профилей</small>
                        <strong>{profileCountForNode(selectedNode.node_id)} затронуто</strong>
                      </div>
                      <div className="ad-inspector__meta-item">
                        <small>Последняя проверка</small>
                        <strong>{formatDateTime(selectedDiagnostic?.checked_at ?? selectedNode.health.last_checked, 'нет данных')}</strong>
                      </div>
                      <div className="ad-inspector__meta-item">
                        <small>Итог для пользователя</small>
                        <strong>{effectiveHealthLabel(selectedHealth)}</strong>
                      </div>
                      <div className="ad-inspector__meta-item">
                        <small>Тип недоступности</small>
                        <strong>{blockTypeLabel(selectedDiagnostic?.block_type)}</strong>
                      </div>
                      <div className="ad-inspector__meta-item">
                        <small>Gate</small>
                        <strong>{selectedNode.health.gate_reachable ? 'reachable' : 'unreachable'}</strong>
                      </div>
                    </div>

                    <div className="row row--wrap" style={{ gap: 6, marginBottom: 8 }}>
                      <Badge tone={blockTypeTone(selectedDiagnostic?.block_type, selectedDiagnostic?.verdict)} dot>
                        {blockTypeLabel(selectedDiagnostic?.block_type)}
                      </Badge>
                      {selectedDiagnostic && (
                        <Badge tone={verdictTone(selectedDiagnostic.verdict)}>{verdictLabel(selectedDiagnostic.verdict)}</Badge>
                      )}
                      {selectedDiagnostic?.stale && <Badge tone="warning">диагностика устарела</Badge>}
                    </div>
                    {selectedDiagnostic?.summary && (
                      <p className="field__hint" style={{ marginTop: 0 }}>
                        {selectedDiagnostic.summary}
                      </p>
                    )}

                    <p className="ad-subhead">
                      Проверки{' '}
                      <span>{formatDateTime(selectedDiagnostic?.checked_at ?? selectedNode.health.last_checked, 'нет данных')}</span>
                    </p>
                    <div className="ad-checks">
                      {selectedChecks.map((check, idx) => (
                        <div className="ad-check-row" key={`${check.vantage}-${check.layer}-${check.target}-${idx}`}>
                          <span className="ad-check-row__name" title={`${check.target}${check.error_class ? ` · ${check.error_class}` : ''}`}>
                            <Icon name={check.layer === 'gate' ? 'route' : check.layer === 'tls' ? 'shield-alert' : 'globe'} />
                            {probeLayerLabel(check.layer)} {check.protocol ? check.protocol.toUpperCase() : ''} · {check.vantage}
                          </span>
                          <Badge tone={probeOutcomeTone(check.outcome)} dot>
                            {probeOutcomeLabel(check.outcome)}
                            {(check.latency_ms ?? 0) > 0 ? ` · ${check.latency_ms} мс` : ''}
                          </Badge>
                        </div>
                      ))}
                      {selectedChecks.length === 0 && (
                        <p className="muted small">История probe-проверок пока пуста — запустите проверку.</p>
                      )}
                    </div>
                    <p className="field__hint">
                      {blockTypeDescription(selectedDiagnostic?.block_type)} Точки: контроль, РФ, внешняя.
                    </p>

                    <div className="ad-inspector__actions">
                      <Btn variant="secondary" size="sm" icon="search" onClick={() => void openDiagnosticSheet(selectedNode)}>
                        Детальная проверка
                      </Btn>
                      <Btn
                        variant="primary"
                        size="sm"
                        icon="refresh"
                        busy={recheckBusyId === selectedNode.node_id}
                        disabled={bulkRecheckBusy}
                        onClick={() => void recheckNode(selectedNode)}
                      >
                        Проверить
                      </Btn>
                    </div>

                    {trackedOp && (
                      <div className="ad-tracker">
                        <div className="ad-tracker__head">
                          <span className="ad-subhead" style={{ margin: 0 }}>
                            Операция
                          </span>
                          <span className="ad-tracker__id">
                            {shortId(trackedOp.operation_id, 8)} · {trackedOp.type}
                          </span>
                        </div>
                        <div className="row row--wrap" style={{ gap: 6, marginBottom: 8 }}>
                          <Badge tone={OP_STATUS_TONE[trackedOp.status] ?? 'neutral'} dot>
                            {trackedOp.status}
                          </Badge>
                          <span className="small muted">попыток: {trackedOp.attempts}</span>
                        </div>
                        {trackedStep >= 0 && (
                          <div className="ad-tracker__steps">
                            {['Создана', 'Отправлена', 'Применена'].map((label, index) => {
                              const done = trackedOp.status === 'applied' || index < trackedStep;
                              const current = index === trackedStep && trackedOp.status !== 'applied';
                              return (
                                <div
                                  key={label}
                                  className={`ad-tracker__step${done ? ' is-done' : ''}${current ? ' is-current' : ''}`}
                                >
                                  <span className="ad-tracker__marker" aria-hidden="true" />
                                  {label}
                                </div>
                              );
                            })}
                          </div>
                        )}
                        <p className="ad-tracker__foot">
                          создана {formatDateTime(trackedOp.created_at)} · обновлена {formatDateTime(trackedOp.updated_at)}
                          {trackedOp.error ? ` · ошибка ${trackedOp.error.code}: ${trackedOp.error.message}` : ''}
                        </p>
                      </div>
                    )}
                  </>
                ) : (
                  <p className="muted small">Нет узлов для инспектора.</p>
                )}
              </section>
            </aside>
          </div>
        </>
      )}

      <Sheet
        open={!!checkNode}
        onClose={() => setCheckNode(null)}
        title={checkNode ? `${checkNode.display_name} · детальная проверка` : 'Детальная проверка'}
        eyebrow="Проверка узла"
        subtitle={
          checkNode
            ? `${checkNode.capabilities.map((c) => c.protocol).join(' · ') || '—'} · последняя проверка ${formatDateTime(checkNode.diagnostics?.checked_at ?? checkNode.health.last_checked, '—')}`
            : ''
        }
        variant="right"
        wide
        className="ad-check-sheet"
        style={serverArtStyle(checkNode?.display_name)}
        footer={
          <>
            <Btn variant="ghost" onClick={() => setCheckNode(null)}>
              Закрыть
            </Btn>
            <Btn
              variant="primary"
              icon="refresh"
              busy={!!checkNode && recheckBusyId === checkNode.node_id}
              disabled={bulkRecheckBusy}
              onClick={() => checkNode && void recheckNode(checkNode)}
            >
              Повторить проверку
            </Btn>
          </>
        }
      >
        {checkNode && (() => {
          const diagnostic = checkNode.diagnostics;
          const effective = nodeEffectiveHealth(checkNode);
          const checks = diagnostic?.checks ?? [];
          return (
            <>
              <div className="ad-sheet-summary">
                <span
                  className="ad-inspector__entity-icon"
                  aria-hidden="true"
                  style={
                    effective === 'healthy'
                      ? { color: 'var(--color-status-success)', background: 'var(--color-status-success-soft)' }
                      : undefined
                  }
                >
                  <Icon name={effective === 'healthy' ? 'shield-check' : 'alert'} />
                </span>
                <div className="ad-sheet-summary__text">
                  <strong>
                    {effective === 'healthy'
                      ? 'Узел отвечает на проверки'
                      : effective === 'degraded'
                        ? `Узел частично доступен: ${blockTypeLabel(diagnostic?.block_type)}`
                        : effective === 'unhealthy'
                          ? `Узел недоступен: ${blockTypeLabel(diagnostic?.block_type)}`
                          : 'Состояние узла неизвестно'}
                  </strong>
                  <span>
                    {profileCountForNode(checkNode.node_id)} профилей на узле · Gate: {checkNode.health.gate_reachable ? 'reachable' : 'unreachable'} · класс ошибки:{' '}
                    {checkNode.health.last_error_class ?? '—'}
                  </span>
                </div>
              </div>

              <div className="row row--wrap" style={{ gap: 6, marginBottom: 10 }}>
                <Badge tone={verdictTone(diagnostic?.verdict)} dot>
                  {verdictLabel(diagnostic?.verdict)}
                </Badge>
                <Badge tone={blockTypeTone(diagnostic?.block_type, diagnostic?.verdict)} dot>
                  {blockTypeLabel(diagnostic?.block_type)}
                </Badge>
                <Badge tone={effectiveHealthTone(effective)}>
                  Пользователи видят: {effectiveHealthLabel(effective)}
                </Badge>
                {diagnostic && <Chip>уверенность: {confidenceLabel(diagnostic.confidence)}</Chip>}
                {diagnostic?.stale && <Chip tone="warning">устарела</Chip>}
                {diagnostic?.checked_at && <Chip>проверено {formatDateTime(diagnostic.checked_at, '—')}</Chip>}
              </div>

              {diagnostic && (
                <div className="ad-node__vantages" data-testid="diagnostic-vantages" style={{ marginBottom: 10 }}>
                  {summarizeVantages(diagnostic.checks).map((v) => (
                    <Badge key={v.kind} tone={v.outcome ? probeOutcomeTone(v.outcome) : 'neutral'} dot={!!v.outcome}>
                      {v.label}: {v.outcome ? probeOutcomeLabel(v.outcome) : 'нет данных'}
                    </Badge>
                  ))}
                </div>
              )}
              <NoticeBox
                tone={effective === 'healthy' ? 'success' : effective === 'degraded' || diagnostic?.block_type === 'unknown' ? 'warning' : 'danger'}
                title={blockTypeLabel(diagnostic?.block_type)}
                icon={effective === 'healthy' ? 'shield-check' : 'alert'}
              >
                <p style={{ margin: 0 }}>{diagnostic?.summary || 'Проверка ещё не выполнялась.'}</p>
                <p style={{ margin: '6px 0 0' }}>{blockTypeDescription(diagnostic?.block_type)}</p>
              </NoticeBox>
              {diagnostic && diagnosticDegradedExplanation(diagnostic) && (
                <NoticeBox tone="warning" title="Недостаточно точек наблюдения" icon="alert">
                  {diagnosticDegradedExplanation(diagnostic)}
                </NoticeBox>
              )}

              <p className="ad-subhead">
                Probe-проверки <span>{checks.length}</span>
              </p>
              <div className="table-wrap">
                <table className="table table--compact" data-testid="diagnostic-checks">
                  <thead>
                    <tr>
                      <th>Проверка</th>
                      <th>Точка</th>
                      <th>Результат</th>
                      <th>Детали</th>
                    </tr>
                  </thead>
                  <tbody>
                    {checks.map((check, idx) => (
                      <tr key={`${check.vantage}-${check.layer}-${check.target}-${idx}`}>
                        <td>
                          <strong>{probeLayerLabel(check.layer)}</strong>
                          {check.protocol ? ` ${check.protocol.toUpperCase()}` : ''}
                          <div className="mono xs muted">{check.target}</div>
                        </td>
                        <td>
                          {check.vantage}
                          <div className="small muted">{vantageKindLabel(check.vantage_kind)}</div>
                        </td>
                        <td>
                          <Badge tone={probeOutcomeTone(check.outcome)} dot>
                            {probeOutcomeLabel(check.outcome)}
                          </Badge>
                        </td>
                        <td className="mono xs">
                          {(check.latency_ms ?? 0) > 0 ? `${check.latency_ms} мс` : '—'}
                          {check.error_class ? ` · ${check.error_class}` : ''}
                          <div className="muted">{formatDateTime(check.checked_at, '—')}</div>
                        </td>
                      </tr>
                    ))}
                    {checks.length === 0 && (
                      <tr>
                        <td colSpan={4} className="muted">
                          Probe-проверки ещё не запускались.
                        </td>
                      </tr>
                    )}
                  </tbody>
                </table>
              </div>

              {checkHistory.length > 0 && (
                <>
                  <p className="ad-subhead">
                    История проверок <span>{checkHistory.length}</span>
                  </p>
                  <div className="table-wrap">
                    <table className="table table--compact" data-testid="diagnostic-history">
                      <thead>
                        <tr>
                          <th>Время</th>
                          <th>Вердикт</th>
                          <th>Источник</th>
                          <th>Сводка</th>
                        </tr>
                      </thead>
                      <tbody>
                        {checkHistory.slice(0, 10).map((run, idx) => (
                          <tr key={`${run.run_id ?? run.checked_at ?? 'run'}-${idx}`}>
                            <td className="mono xs">{formatDateTime(run.checked_at, '—')}</td>
                            <td>
                              <Badge tone={blockTypeTone(run.block_type, run.verdict)}>{blockTypeLabel(run.block_type)}</Badge>
                            </td>
                            <td className="small">{run.source ?? '—'}</td>
                            <td className="small">{run.summary}</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                </>
              )}

              <NoticeBox tone={effective === 'healthy' ? 'success' : 'warning'} title="Ключи не отзываются автоматически" icon="info">
                Профили остаются в списке и восстановятся, когда узел вернётся в строй. Пользователи видят только итоговый
                статус «{effectiveHealthLabel(effective)}» без типа блокировки.
              </NoticeBox>
              <div className="ad-inspector__meta">
                {checkNode.capabilities.map((c) => {
                  const max = c.max_credentials ?? 0;
                  const current = c.current_credentials ?? 0;
                  const percent = max > 0 ? Math.round((current / max) * 100) : 0;
                  return (
                    <div className="ad-inspector__meta-item" key={c.protocol}>
                      <small>{c.protocol} · ёмкость</small>
                      <strong>
                        {current} / {max} · {percent}%
                      </strong>
                    </div>
                  );
                })}
              </div>
            </>
          );
        })()}
      </Sheet>
    </AdminLayout>
  );
}
