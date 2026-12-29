import type { Node, NodeDiagnostic } from '../../../api/types';
import { Badge, Btn, Chip, Icon, NoticeBox, Sheet } from '../../../ds/ui';
import { formatDateTime } from '../../../lib/format';
import { serverArtStyle } from '../../../lib/serverArt';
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
} from '../../../lib/diagnostics';

export function MonitoringDiagnosticSheet({
  checkNode,
  checkHistory,
  profileCountForNode,
  recheckBusyId,
  bulkRecheckBusy,
  onClose,
  recheckNode,
}: {
  checkNode: Node | null;
  checkHistory: NodeDiagnostic[];
  profileCountForNode: (nodeId: string) => number;
  recheckBusyId: string | null;
  bulkRecheckBusy: boolean;
  onClose: () => void;
  recheckNode: (node: Node) => void | Promise<void>;
}) {
  return (
      <Sheet
        open={!!checkNode}
        onClose={onClose}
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
            <Btn variant="ghost" onClick={onClose}>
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
  );
}
