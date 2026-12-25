import { useCallback, useEffect, useMemo, useState } from 'react';
import { useAuth } from '../../auth/AuthContext';
import { AdminLayout } from '../../components/AdminLayout';
import { Badge, Btn, Chip, CountryFlag, ErrorBanner, Icon, Meter, NoticeBox, Sheet, Spinner, countryName, showToast } from '../../ds/ui';
import { formatDateTime, shortId } from '../../lib/format';
import { serverArtSlug, serverArtStyle } from '../../lib/serverArt';
import { PLACEHOLDER_LOREM } from '../../lib/placeholders';
import type { CascadeOverviewResponse, Node, Operation, Profile, RegistrationRequest } from '../../api/types';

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
  const [selectedNodeId, setSelectedNodeId] = useState<string | null>(null);
  const [checkNode, setCheckNode] = useState<Node | null>(null);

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
    const firstError = results.find((r) => r.status === 'rejected');
    if (firstError && firstError.status === 'rejected') setError(firstError.reason);
    setLoading(false);
    setRefreshing(false);
  }, [api]);

  useEffect(() => {
    void load();
  }, [load]);

  const protocols = cascades?.protocols ?? [];

  const profileCountForNode = useCallback(
    (nodeId: string) => profiles.filter((p) => p.node?.node_id === nodeId).length,
    [profiles],
  );

  const unhealthyNodes: NodeIssue[] = useMemo(
    () =>
      nodes
        .filter((n) => n.health.state === 'unhealthy' || !n.health.gate_reachable)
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
  const healthyNodes = nodes.filter((n) => n.health.state === 'healthy' && n.health.gate_reachable);
  const activeExits = protocols.filter((p) => p.gate_state === 'known' && p.active_exit).length;
  const pendingOps = operations.filter((o) => o.status === 'pending' || o.status === 'dispatched');
  const recentOps = useMemo(
    () => [...operations].sort((a, b) => new Date(b.created_at).getTime() - new Date(a.created_at).getTime()).slice(0, 6),
    [operations],
  );
  const trackedOp = pendingOps[0] ?? operations[0] ?? null;

  const selectedNode = useMemo(() => {
    if (selectedNodeId) {
      const found = nodes.find((n) => n.node_id === selectedNodeId);
      if (found) return found;
    }
    return unhealthyNodes[0]?.node ?? (capacityIssues[0] ? capacityIssues[0].node : null) ?? nodes[0] ?? null;
  }, [capacityIssues, nodes, selectedNodeId, unhealthyNodes]);

  const syncTime = useMemo(() => {
    const latest = nodes
      .map((n) => n.health.last_checked)
      .filter((v): v is string => !!v)
      .sort()
      .pop();
    return latest ? formatDateTime(latest) : '444444';
  }, [nodes]);

  const totalIssues = unhealthyNodes.length + unavailableCascades.length;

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
          <Btn
            variant="primary"
            size="sm"
            icon="zap"
            onClick={() => showToast('Проверка всех зон запущена: lorem ipsum 444444 (операция recheck не реализована в API)', 'zap')}
          >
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
                  {healthyNodes.length} / {nodes.length}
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
                  {activeExits} / {protocols.length || 444444}
                </div>
                <span className="ad-metric__label">Активные Exit</span>
              </div>
            </div>
            <div className="ad-metric">
              <span className="ad-metric__icon" aria-hidden="true">
                <Icon name="inbox" />
              </span>
              <div className="ad-metric__body">
                <div className="ad-metric__value">{pendingRegs.length}</div>
                <span className="ad-metric__label">Заявки ждут решения</span>
              </div>
            </div>
            <div className="ad-metric">
              <span className="ad-metric__icon ad-metric__icon--teal" aria-hidden="true">
                <Icon name="activity" />
              </span>
              <div className="ad-metric__body">
                <div className="ad-metric__value">{pendingOps.length || 444444}</div>
                <span className="ad-metric__label">Операции pending / applying</span>
              </div>
            </div>
          </div>

          <div className="ad-main-grid">
            <div className="ad-col">
              <section aria-label="Зоны мониторинга">
                <details className="ad-zone ad-zone--critical" open>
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
                                Узел не отвечает на проверки{node.health.last_checked ? ` (${formatDateTime(node.health.last_checked)})` : ''}.
                                {affectedProfiles > 0
                                  ? ` ${affectedProfiles} профилей на узле недоступны, резервный Exit выведен из пула.`
                                  : ' Профилей на узле нет.'}{' '}
                                Ключи не отзываются автоматически — дождитесь восстановления узла.
                              </p>
                            </div>
                          </div>
                          <Badge tone="danger" dot>
                            Недоступен
                          </Badge>
                        </div>
                        <div className="ad-issue__meta">
                          {affectedProfiles > 0 && <Chip tone="danger">{affectedProfiles} профиля</Chip>}
                          <Chip>
                            <CountryFlag code={node.country} variant="xs" />
                            {countryName(node.country)} · {node.country}
                          </Chip>
                          <Chip>{node.capabilities.map((c) => c.protocol.toUpperCase()).join(' · ') || 'нет capabilities'}</Chip>
                          <Chip>последняя проверка {formatDateTime(node.health.last_checked, '—')}</Chip>
                        </div>
                        <div className="ad-issue__actions">
                          <Btn
                            variant="secondary"
                            size="sm"
                            icon="search"
                            onClick={() => {
                              setSelectedNodeId(node.node_id);
                              setCheckNode(node);
                            }}
                          >
                            Детальная проверка
                          </Btn>
                          <Btn
                            variant="primary"
                            size="sm"
                            icon="refresh"
                            onClick={() =>
                              showToast(`Проверка ${node.display_name}: lorem ipsum 444444 (API ручного recheck пока нет)`, 'refresh')
                            }
                          >
                            Повторить проверку
                          </Btn>
                          <span className="ad-issue__note">
                            Рекомендация: проверить сеть узла или исключить {node.display_name} из пула Exit до
                            восстановления.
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
                </details>

                <details className="ad-zone ad-zone--warning" open style={{ marginTop: 10 }}>
                  <summary className="ad-zone__head">
                    <span className="ad-zone__title">
                      <span className="ad-zone__count">{capacityIssues.length + unknownGateCascades.length}</span>
                      Потенциальные проблемы
                    </span>
                    <span className="ad-zone__head-right">
                      <span className="ad-zone__meta">Наблюдать</span>
                      <Icon name="chevron-down" className="ad-zone__chevron" />
                    </span>
                  </summary>
                  <div className="ad-zone__body">
                    {capacityIssues.length === 0 && unknownGateCascades.length === 0 && (
                      <p className="muted small">Потенциальных проблем нет.</p>
                    )}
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
                </details>

                <details className="ad-zone ad-zone--healthy" open style={{ marginTop: 10 }}>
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
                        const maxPercent = Math.max(
                          0,
                          ...node.capabilities.map((c) =>
                            c.max_credentials ? Math.round(((c.current_credentials ?? 0) / c.max_credentials) * 100) : 0,
                          ),
                        );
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
                              {maxPercent ? `${maxPercent}%` : '444444'} · {formatDateTime(node.health.last_checked, '—')}
                            </span>
                          </button>
                        );
                      })}
                      {healthyNodes.length === 0 && <p className="muted small">Нет доступных узлов.</p>}
                    </div>
                  </div>
                </details>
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
                      className={`ad-inspector__entity${
                        selectedNode.health.state === 'healthy' ? '' : ''
                      }`}
                      data-server-art={serverArtSlug(selectedNode.display_name) ?? undefined}
                      style={{
                        ...(selectedNode.health.state === 'healthy'
                          ? { borderColor: 'var(--color-border-subtle)', background: 'var(--color-surface-input)' }
                          : undefined),
                        ...serverArtStyle(selectedNode.display_name),
                      }}
                    >
                      <span
                        className="ad-inspector__entity-icon"
                        aria-hidden="true"
                        style={
                          selectedNode.health.state === 'healthy'
                            ? { color: 'var(--color-status-success)', background: 'var(--color-status-success-soft)' }
                            : undefined
                        }
                      >
                        <Icon name="server" />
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
                        <strong>{formatDateTime(selectedNode.health.last_checked, 'нет данных')}</strong>
                      </div>
                      <div className="ad-inspector__meta-item">
                        <small>Gate</small>
                        <strong>{selectedNode.health.gate_reachable ? 'reachable' : 'unreachable'}</strong>
                      </div>
                      <div className="ad-inspector__meta-item">
                        <small>admin_only</small>
                        <strong>{selectedNode.admin_only ? 'да' : 'нет'}</strong>
                      </div>
                    </div>

                    <p className="ad-subhead">
                      Проверки <span>{formatDateTime(selectedNode.health.last_checked, '444444')}</span>
                    </p>
                    <div className="ad-checks">
                      <div className="ad-check-row">
                        <span className="ad-check-row__name">
                          <Icon name="globe" />
                          TCP 443
                        </span>
                        <Badge tone="success" dot>
                          Доступен
                        </Badge>
                      </div>
                      <div className="ad-check-row">
                        <span className="ad-check-row__name">
                          <Icon name="wifi" />
                          UDP 51820
                        </span>
                        <Badge tone={selectedNode.health.state === 'healthy' ? 'success' : 'danger'} dot>
                          {selectedNode.health.state === 'healthy' ? 'Доступен' : 'Таймаут'}
                        </Badge>
                      </div>
                      <div className="ad-check-row">
                        <span className="ad-check-row__name">
                          <Icon name="route" />
                          Gate egress
                        </span>
                        <Badge tone={selectedNode.health.gate_reachable ? 'success' : 'warning'} dot>
                          {selectedNode.health.gate_reachable ? 'Доступен' : 'Degraded'}
                        </Badge>
                      </div>
                      <div className="ad-check-row">
                        <span className="ad-check-row__name">
                          <Icon name="hard-drive" />
                          Collector
                        </span>
                        <Badge tone="neutral">444444 · lorem ipsum</Badge>
                      </div>
                    </div>
                    <p className="field__hint">Детальные сетевые проверки — заглушка 444444 / lorem ipsum: в API нет истории probe-проверок.</p>

                    <div className="ad-inspector__actions">
                      <Btn variant="secondary" size="sm" icon="search" onClick={() => setCheckNode(selectedNode)}>
                        Детальная проверка
                      </Btn>
                      <Btn
                        variant="primary"
                        size="sm"
                        icon="refresh"
                        onClick={() =>
                          showToast(`Проверка ${selectedNode.display_name}: lorem ipsum 444444 (API recheck не реализован)`, 'refresh')
                        }
                      >
                        Проверить
                      </Btn>
                    </div>

                    <div className="ad-tracker">
                      <div className="ad-tracker__head">
                        <span className="ad-subhead" style={{ margin: 0 }}>
                          Операция
                        </span>
                        <span className="ad-tracker__id">
                          {trackedOp ? `${shortId(trackedOp.operation_id, 8)} · ${trackedOp.type}` : '444444 · lorem ipsum'}
                        </span>
                      </div>
                      <div className="ad-tracker__steps">
                        <div className="ad-tracker__step is-done">
                          <span className="ad-tracker__marker" aria-hidden="true" />
                          Принято локально
                        </div>
                        <div className={`ad-tracker__step${trackedOp ? ' is-done' : ''}`}>
                          <span className="ad-tracker__marker" aria-hidden="true" />
                          Реплицировано на Owner
                        </div>
                        <div className={`ad-tracker__step${trackedOp && trackedOp.status !== 'applied' && trackedOp.status !== 'failed' ? ' is-current' : trackedOp ? ' is-done' : ''}`}>
                          <span className="ad-tracker__marker" aria-hidden="true" />
                          Применяется · ожидание Gate
                        </div>
                        <div className={`ad-tracker__step${trackedOp?.status === 'applied' ? ' is-done' : ''}`}>
                          <span className="ad-tracker__marker" aria-hidden="true" />
                          Применено
                        </div>
                      </div>
                      <p className="ad-tracker__foot">
                        {trackedOp
                          ? `${trackedOp.type} · попыток ${trackedOp.attempts} · ${trackedOp.status}`
                          : 'Lorem ipsum dolor sit amet, consectetur adipiscing elit. 444444.'}
                      </p>
                    </div>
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
            ? `${checkNode.capabilities.map((c) => c.protocol).join(' · ') || '—'} · последняя проверка ${formatDateTime(checkNode.health.last_checked, '—')}`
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
              onClick={() => {
                showToast('Проверка запущена · lorem ipsum 444444 (API recheck не реализован)', 'refresh');
                setCheckNode(null);
              }}
            >
              Повторить проверку
            </Btn>
          </>
        }
      >
        {checkNode && (
          <>
            <div className="ad-sheet-summary">
              <span
                className="ad-inspector__entity-icon"
                aria-hidden="true"
                style={
                  checkNode.health.state === 'healthy'
                    ? { color: 'var(--color-status-success)', background: 'var(--color-status-success-soft)' }
                    : undefined
                }
              >
                <Icon name={checkNode.health.state === 'healthy' ? 'shield-check' : 'alert'} />
              </span>
              <div className="ad-sheet-summary__text">
                <strong>
                  {checkNode.health.state === 'healthy'
                    ? 'Узел отвечает на проверки'
                    : checkNode.health.state === 'unhealthy'
                      ? 'Узел не отвечает на проверки'
                      : 'Состояние узла неизвестно'}
                </strong>
                <span>
                  {profileCountForNode(checkNode.node_id)} профилей на узле · класс ошибки: {checkNode.health.last_error_class ?? '—'}
                </span>
              </div>
            </div>
            <div className="table-wrap">
              <table className="table table--compact">
                <thead>
                  <tr>
                    <th>Проверка</th>
                    <th>Результат</th>
                    <th>Детали</th>
                  </tr>
                </thead>
                <tbody>
                  <tr>
                    <td>TCP 443</td>
                    <td>
                      <Badge tone={checkNode.health.state === 'healthy' ? 'success' : 'warning'} dot>
                        {checkNode.health.state === 'healthy' ? 'Доступен' : '444444'}
                      </Badge>
                    </td>
                    <td className="mono xs">444444 ms · lorem ipsum</td>
                  </tr>
                  <tr>
                    <td>UDP 51820</td>
                    <td>
                      <Badge tone={checkNode.health.state === 'healthy' ? 'success' : 'danger'} dot>
                        {checkNode.health.state === 'healthy' ? 'Доступен' : 'Таймаут'}
                      </Badge>
                    </td>
                    <td className="mono xs">444444 из 444444 · lorem ipsum</td>
                  </tr>
                  <tr>
                    <td>Gate connectivity</td>
                    <td>
                      <Badge tone={checkNode.health.gate_reachable ? 'success' : 'danger'} dot>
                        {checkNode.health.gate_reachable ? 'Доступен' : 'Недоступен'}
                      </Badge>
                    </td>
                    <td className="mono xs">{checkNode.health.gate_reachable ? '444444 ms' : 'lorem ipsum'}</td>
                  </tr>
                  <tr>
                    <td>Collector freshness</td>
                    <td>
                      <Badge tone="neutral" dot>
                        444444
                      </Badge>
                    </td>
                    <td className="mono xs">{PLACEHOLDER_LOREM}</td>
                  </tr>
                </tbody>
              </table>
            </div>
            <NoticeBox tone={checkNode.health.state === 'healthy' ? 'success' : 'warning'} title="Ключи не отзываются автоматически" icon="info">
              Профили остаются в списке и восстановятся, когда узел вернётся в строй. Пользователи увидят статус
              «Недоступен».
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
        )}
      </Sheet>
    </AdminLayout>
  );
}
