import { AnimatedDetails } from '../../../ds/disclosure';
import type { CascadeProtocolView, Node } from '../../../api/types';
import { Badge, Btn, Chip, CountryFlag, Icon, Meter, countryName, showToast } from '../../../ds/ui';
import { formatDateTime } from '../../../lib/format';
import { serverArtSlug, serverArtStyle } from '../../../lib/serverArt';
import { blockTypeDescription, blockTypeLabel, blockTypeTone, confidenceLabel } from '../../../lib/diagnostics';
import { nodeMaxCapacityPercent, type CapacityIssue, type NodeIssue } from './model';

export function MonitoringZones({
  unhealthyNodes,
  partialNodes,
  capacityIssues,
  unavailableCascades,
  unknownGateCascades,
  healthyNodes,
  awgModeCounts,
  recheckBusyId,
  bulkRecheckBusy,
  openDiagnosticSheet,
  recheckNode,
  setSelectedNodeId,
}: {
  unhealthyNodes: NodeIssue[];
  partialNodes: NodeIssue[];
  capacityIssues: CapacityIssue[];
  unavailableCascades: CascadeProtocolView[];
  unknownGateCascades: CascadeProtocolView[];
  healthyNodes: Node[];
  awgModeCounts: { split: number; full: number };
  recheckBusyId: string | null;
  bulkRecheckBusy: boolean;
  openDiagnosticSheet: (node: Node) => void | Promise<void>;
  recheckNode: (node: Node) => void | Promise<void>;
  setSelectedNodeId: (nodeId: string) => void;
}) {
  const totalIssues = unhealthyNodes.length + unavailableCascades.length;
  return (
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
                          <Btn variant="secondary" size="sm" icon="eye" aria-label={`Открыть узел ${node.display_name}`}
                            onClick={() => setSelectedNodeId(node.node_id)}>
                            Открыть узел
                          </Btn>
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
                          <Btn variant="secondary" size="sm" icon="eye" aria-label={`Открыть узел ${node.display_name}`}
                            onClick={() => setSelectedNodeId(node.node_id)}>
                            Открыть узел
                          </Btn>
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
  );
}
