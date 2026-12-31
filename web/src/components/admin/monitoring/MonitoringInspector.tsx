import type { ReactNode } from 'react';
import type { Node, NodeDiagnostic, Operation, ProbeCheck } from '../../../api/types';
import { Badge, Btn, Chip, CountryFlag, Icon, countryName } from '../../../ds/ui';
import { formatDateTime, shortId } from '../../../lib/format';
import { serverArtSlug, serverArtStyle } from '../../../lib/serverArt';
import {
  blockTypeDescription,
  blockTypeLabel,
  blockTypeTone,
  effectiveHealthLabel,
  nodeEffectiveHealth,
  probeLayerLabel,
  probeOutcomeLabel,
  probeOutcomeTone,
  verdictLabel,
  verdictTone,
} from '../../../lib/diagnostics';
import { OP_STATUS_TONE } from './model';

export function MonitoringInspector({
  selectedNode,
  selectedHealth,
  selectedDiagnostic,
  selectedChecks,
  profileCountForNode,
  trackedOp,
  trackedStep,
  recheckBusyId,
  bulkRecheckBusy,
  openDiagnosticSheet,
  recheckNode,
  matrix,
  compact,
}: {
  selectedNode: Node | null;
  selectedHealth: ReturnType<typeof nodeEffectiveHealth>;
  selectedDiagnostic: NodeDiagnostic | null;
  selectedChecks: ProbeCheck[];
  profileCountForNode: (nodeId: string) => number;
  trackedOp: Operation | null;
  trackedStep: number;
  recheckBusyId: string | null;
  bulkRecheckBusy: boolean;
  openDiagnosticSheet: (node: Node) => void | Promise<void>;
  recheckNode: (node: Node) => void | Promise<void>;
  matrix?: ReactNode;
  compact?: boolean;
}) {
  return (
            <aside className="ad-aside" aria-label="Инспектор">
              <section className={compact ? "ad-inspector" : "card ad-inspector"}>
                {!compact && <div className="ad-inspector__head">
                  <h2>
                    <Icon name="eye" />
                    Инспектор
                  </h2>
                  <Chip>{selectedNode?.display_name ?? '—'}</Chip>
                </div>}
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
                    {matrix}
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
  );
}
