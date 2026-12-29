import type { Node, NodeCapability } from '../../../api/types';
import { PROTOCOL_LABELS } from '../../../api/types';
import {
  Badge,
  Btn,
  Chip,
  CountryFlag,
  Icon,
  Meter,
  Sheet,
  copyToClipboard,
  countryName,
} from '../../../ds/ui';
import { formatDateTime } from '../../../lib/format';
import {
  blockTypeLabel,
  blockTypeTone,
  diagnosticDegradedExplanation,
  nodeEffectiveHealth,
  probeOutcomeLabel,
  probeOutcomeTone,
  summarizeVantages,
} from '../../../lib/diagnostics';
import { serverArtSlug, serverArtStyle } from '../../../lib/serverArt';

export interface CapFormRow {
  include: boolean;
  direct: boolean;
  cascade_entry: boolean;
  cascade_exit: boolean;
  split_enabled: boolean;
  max_credentials: string;
}

export function capToForm(cap: NodeCapability | undefined): CapFormRow {
  return {
    include: !!cap,
    direct: cap?.direct ?? false,
    cascade_entry: cap?.cascade_entry ?? false,
    cascade_exit: cap?.cascade_exit ?? false,
    split_enabled: cap?.split_enabled ?? false,
    max_credentials: cap?.max_credentials ? String(cap.max_credentials) : '',
  };
}

function nodeHealthView(node: Node): { label: string; tone: 'success' | 'danger' | 'warning' } {
  const effective = nodeEffectiveHealth(node);
  // Частичная доступность (жёлтый) важнее недоступности Gate: например, Gate
  // не отвечает, но внешняя точка видит узел — это не полный отказ.
  if (effective === 'degraded') return { label: 'Частично доступен', tone: 'warning' };
  if (effective === 'unhealthy' || !node.health.gate_reachable) return { label: 'Недоступен', tone: 'danger' };
  if (effective === 'healthy') return { label: 'Здоров', tone: 'success' };
  return { label: 'Проверка', tone: 'warning' };
}

function nodeCapacityPercent(capability: NodeCapability) {
  return capability.max_credentials
    ? Math.round(((capability.current_credentials ?? 0) / capability.max_credentials) * 100)
    : 0;
}

function NodeStatus({ node }: { node: Node }) {
  const health = nodeHealthView(node);
  const diagnostic = node.diagnostics;
  return (
    <span className="ad-node-status">
      <Badge tone={health.tone} dot>{health.label}</Badge>
      {diagnostic && diagnostic.block_type !== 'none' && diagnostic.block_type !== 'unknown' && (
        <Badge tone={blockTypeTone(diagnostic.block_type, diagnostic.verdict)}>
          {blockTypeLabel(diagnostic.block_type)}
        </Badge>
      )}
      {!node.enabled && <Badge>Выключен</Badge>}
    </span>
  );
}

export function NodeCard({ node, onOpen }: { node: Node; onOpen: () => void }) {
  const health = nodeHealthView(node);
  const capacityWarning = node.capabilities.find(
    (capability) => nodeCapacityPercent(capability) >= (capability.capacity_warning_percent ?? 80),
  );
  return (
    <button
      type="button"
      className={`card ad-node ad-node-link${health.tone === 'success' ? '' : ` ad-node--${health.tone}`}`}
      data-testid={`node-${node.slug}`}
      data-server-art={serverArtSlug(node.display_name) ?? undefined}
      style={serverArtStyle(node.display_name)}
      aria-haspopup="dialog"
      aria-label={`Открыть узел ${node.display_name}`}
      onClick={onOpen}
    >
      <span className="ad-node-link__main">
        <span className="ad-node__id">
          <span className="ad-node__cc" aria-hidden="true"><CountryFlag code={node.country} /></span>
          <span className="ad-node-link__identity">
            <strong className="ad-node__name">{node.display_name}</strong>
            <span className="ad-node__country">{countryName(node.country)}</span>
          </span>
        </span>
        <Icon name="chevron-right" className="ad-node-link__arrow" />
      </span>
      <span className="ad-node-link__address mono" title={node.ip || undefined}>{node.ip || 'IP не задан'}</span>
      <NodeStatus node={node} />
      <span className="ad-node-status">
        {node.capabilities.map((capability) => <Chip key={capability.protocol}>{capability.protocol.toUpperCase()}</Chip>)}
        {capacityWarning && (
          <Chip tone="warning">
            {capacityWarning.protocol.toUpperCase()} {nodeCapacityPercent(capacityWarning)}% ≥ {capacityWarning.capacity_warning_percent ?? 80}%
          </Chip>
        )}
      </span>
    </button>
  );
}

export function NodeDetails({
  node,
  busy,
  onClose,
  onEdit,
  onEditCapabilities,
}: {
  node: Node;
  busy: boolean;
  onClose: () => void;
  onEdit: () => void;
  onEditCapabilities: () => void;
}) {
  const ip = node.ip;
  const diagnostic = node.diagnostics;
  const lastChecked = diagnostic?.checked_at ?? node.health.last_checked;
  const vantages = diagnostic ? summarizeVantages(diagnostic.checks) : [];
  const hint = diagnostic ? diagnosticDegradedExplanation(diagnostic) : null;
  return (
    <Sheet
      open
      variant="right"
      title={node.display_name}
      subtitle={countryName(node.country)}
      onClose={onClose}
      footer={
        <div className="ad-node-details__actions">
          <Btn size="sm" variant="secondary" disabled={busy} onClick={onEdit}>Изменить</Btn>
          <Btn size="sm" variant="secondary" disabled={busy} onClick={onEditCapabilities}>Capabilities</Btn>
        </div>
      }
    >
      <div className="ad-node-details">
        <NodeStatus node={node} />
        {(node.admin_only || node.billing_exclusive || (node.monthly_cost_lmt ?? 0) > 0) && (
          <div className="ad-node-status">
            {node.admin_only && <Badge tone="info">admin_only</Badge>}
            {node.billing_exclusive && <Badge tone="gold">вне общего пула</Badge>}
            {(node.monthly_cost_lmt ?? 0) > 0 && !node.billing_exclusive && <Badge>{node.monthly_cost_lmt} Ł/мес</Badge>}
          </div>
        )}
        <div className="ad-node-details__address">
          <div>
            <div className="small muted">IP сервера</div>
            <span className="mono">{ip || 'Не задан'}</span>
          </div>
          {ip && (
            <Btn size="sm" variant="secondary" icon="copy" onClick={() => void copyToClipboard(ip, 'IP скопирован')}>
              Копировать
            </Btn>
          )}
        </div>

        <section className="ad-node-details__section">
          <h3>Протоколы и ёмкость</h3>
          {node.capabilities.length === 0 && <p className="small muted">Протоколы не настроены.</p>}
          {node.capabilities.map((capability) => {
            const percent = nodeCapacityPercent(capability);
            const roles = [
              ['Direct', capability.direct],
              ['Cascade Entry', capability.cascade_entry],
              ['Cascade Exit', capability.cascade_exit],
              ['Split', capability.split_enabled],
            ] as const;
            return (
              <div key={capability.protocol} className="ad-node-details__protocol">
                <div className="ad-node__meter-head">
                  <strong>{PROTOCOL_LABELS[capability.protocol]}</strong>
                  <span className="mono">
                    {capability.current_credentials ?? 0} / {capability.max_credentials ?? '—'}
                    {capability.max_credentials ? ` · ${percent}%` : ''}
                  </span>
                </div>
                {capability.max_credentials && (
                  <Meter
                    value={Math.min(percent, 100)}
                    tone={percent >= (capability.capacity_warning_percent ?? 80) ? 'warning' : undefined}
                    label={`Заполненность ${PROTOCOL_LABELS[capability.protocol]}`}
                  />
                )}
                <div className="ad-node-status">
                  {roles.map(([role, enabled]) => (
                    <Badge key={role} tone={enabled ? 'success' : 'neutral'}>
                      {role} · {enabled ? 'да' : 'нет'}
                    </Badge>
                  ))}
                </div>
              </div>
            );
          })}
        </section>

        <section className="ad-node-details__section">
          <h3>Диагностика</h3>
          {diagnostic && (
            <div className="ad-node__diagnostics" data-testid={`node-vantage-${node.slug}`}>
              <div className="ad-node__vantages">
                {vantages.map((vantage) => (
                  <Badge key={vantage.kind} tone={vantage.outcome ? probeOutcomeTone(vantage.outcome) : 'neutral'} dot={!!vantage.outcome}>
                    {vantage.label}: {vantage.outcome ? probeOutcomeLabel(vantage.outcome) : 'нет данных'}
                  </Badge>
                ))}
              </div>
              {hint && <p className="ad-node__diag-hint">{hint}</p>}
            </div>
          )}
          <p className="small muted">
            Проверен {formatDateTime(lastChecked, 'нет данных')}
            {node.health.last_error_class && ` · ${node.health.last_error_class}`}
          </p>
          {node.diagnostics?.summary && <p className="small muted">{node.diagnostics.summary}</p>}
        </section>
      </div>
    </Sheet>
  );
}
