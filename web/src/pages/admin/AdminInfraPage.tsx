import { Dropdown } from '../../ds/Dropdown';
import { AnimatedDetails } from '../../ds/disclosure';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { isApiError } from '../../api/errors';
import type {
  AvailabilityResponse,
  AWGSplitStatus,
  CascadeOverviewResponse,
  CascadeProtocolView,
  DiagnosticsStatusResponse,
  Node,
  NodeCapability,
  NodeCapabilityInput,
  Profile,
  Protocol,
} from '../../api/types';
import { PROTOCOLS, PROTOCOL_LABELS } from '../../api/types';
import { useAuth } from '../../auth/AuthContext';
import { AdminLayout } from '../../components/AdminLayout';
import { OperationProgress } from '../../components/OperationProgress';
import { ConfirmDialog, ErrorBanner, Spinner, EmptyState } from '../../components/ui';
import { Badge, Btn, Chip, CountryFlag, Icon, Meter, NoticeBox, Sheet, copyToClipboard, countryName } from '../../ds/ui';
import { useAdminAction } from '../../hooks/useAdminAction';
import { useOperationPolling } from '../../hooks/useOperation';
import { formatDateTime } from '../../lib/format';
import {
  blockTypeLabel,
  blockTypeTone,
  diagnosticDegradedExplanation,
  isUsableHealth,
  nodeEffectiveHealth,
  probeOutcomeLabel,
  probeOutcomeTone,
  sensorBeaconClass,
  sensorStatusLabel,
  sensorStatusTone,
  summarizeVantages,
} from '../../lib/diagnostics';
import { serverArtSlug, serverArtStyle } from '../../lib/serverArt';
import { useRouter } from '../../lib/router';
import { profileCascadeMode, supportsAwgCascadeModes } from '../../lib/cascadeMode';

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

function NodeCard({ node, onOpen }: { node: Node; onOpen: () => void }) {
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

function NodeDetails({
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
            {node.billing_exclusive && <Badge tone="gold">эксклюзив</Badge>}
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

function splitStateTone(state: AWGSplitStatus['state']): 'success' | 'warning' | 'danger' | 'neutral' {
  switch (state) {
    case 'ok':
      return 'success';
    case 'degraded':
    case 'stale':
      return 'warning';
    case 'missing':
      return 'danger';
    default:
      return 'neutral';
  }
}

function splitAgeLabel(dataAt: string | undefined): string {
  if (!dataAt) return 'неизвестен';
  const ms = Date.now() - new Date(dataAt).getTime();
  if (!Number.isFinite(ms) || ms < 0) return 'неизвестен';
  const minutes = Math.floor(ms / 60000);
  if (minutes < 1) return 'меньше минуты';
  if (minutes < 60) return `${minutes} мин`;
  const hours = Math.floor(minutes / 60);
  if (hours < 48) return `${hours} ч`;
  return `${Math.floor(hours / 24)} дн`;
}

function SplitStatusPanel({ view }: { view: CascadeProtocolView }) {
  if (view.protocol !== 'awg' || !view.split_entries) return null;
  const names = new Map(view.entry_nodes.map((node) => [node.node_id, node.display_name]));
  return (
    <div className="stack stack--sm" data-testid="awg-split-status">
      <div className="row row--between">
        <strong className="small">RU split (Entry)</strong>
        <span className="mono xs muted">split_status</span>
      </div>
      {view.split_entries.length === 0 ? (
        <span className="small muted">AWG Entry не настроены.</span>
      ) : (
        view.split_entries.map((entry) => {
          const split = entry.split_status;
          return (
            <div key={entry.node_id} data-testid={`awg-split-entry-${entry.node_id}`} className="stack stack--sm">
              <div className="row row--between">
                <strong className="small">{names.get(entry.node_id) ?? entry.node_id}</strong>
                <Badge tone={splitStateTone(split.state)} dot>
                  {split.state}
                </Badge>
              </div>
              <span className="small muted">
                настройка split: {entry.split_enabled ? 'включён' : 'выключен'}
              </span>
              <span className="small muted">
                наборы: <code>{split.sets_state}</code> · маршрут: <code>{split.route_state}</code>
              </span>
              <span className="small muted">
                источник: <code>{split.source ?? '—'}</code> · возраст списка: {splitAgeLabel(split.data_at)}
                {split.data_at ? ` (${formatDateTime(split.data_at, '—')})` : ''}
              </span>
              <span className="small muted">
                префиксов: {split.loaded_prefixes ?? 0}
                {split.last_applied_at ? ` · применено: ${formatDateTime(split.last_applied_at, '—')}` : ''}
              </span>
              <span className="small muted">
                проверено: {formatDateTime(split.checked_at, 'нет данных')}
                {split.route_checked_at ? ` · маршрут проверен: ${formatDateTime(split.route_checked_at, '—')}` : ''}
              </span>
              {split.last_attempt_at && (
                <span className="small muted">попытка загрузки: {formatDateTime(split.last_attempt_at, '—')}</span>
              )}
              {split.last_error && (
                <span className="small" style={{ color: 'var(--color-status-danger)' }}>
                  последняя ошибка: <code>{split.last_error}</code>
                </span>
              )}
            </div>
          );
        })
      )}
    </div>
  );
}

function CascadeOverviewCard({ view, onOpen }: { view: CascadeProtocolView; onOpen: () => void }) {
  const unknown = view.gate_state === 'unknown';
  const activeExit = unknown ? null : view.active_exit;
  const status = unknown
    ? { tone: 'warning', label: 'Состояние неизвестно' } as const
    : !view.available
      ? { tone: 'danger', label: 'Недоступен' } as const
      : view.degraded
        ? { tone: 'warning', label: 'Ограниченная доступность' } as const
        : { tone: 'success', label: 'Доступен' } as const;

  return (
    <button
      type="button"
      className="card ad-cascade ad-cascade-link"
      data-testid={`cascade-${view.protocol}`}
      data-server-art={serverArtSlug(activeExit?.display_name) ?? undefined}
      style={serverArtStyle(activeExit?.display_name)}
      aria-haspopup="dialog"
      aria-label={`Открыть каскад ${PROTOCOL_LABELS[view.protocol]}`}
      onClick={onOpen}
    >
      <span className="ad-node-link__main">
        <strong className="ad-node__name">{PROTOCOL_LABELS[view.protocol]}</strong>
        <Icon name="chevron-right" className="ad-node-link__arrow" />
      </span>
      <span className="ad-node-status"><Badge tone={status.tone} dot>{status.label}</Badge></span>
      {!unknown && (
        <>
          <span className="cascade-active-line small">
            {activeExit ? <>Активный Exit: <strong>{activeExit.display_name} ({activeExit.country})</strong></> : 'Активный Exit не выбран'}
          </span>
          <span className="small muted">
            Доступно Exit: {view.exit_pool.healthy_count} из {view.exit_pool.exits.length}
          </span>
        </>
      )}
    </button>
  );
}

function ProtocolCascadeDetails({
  view,
  open,
  onClose,
  onSwitch,
  busy,
  awgModes,
}: {
  view: CascadeProtocolView;
  open: boolean;
  onClose: () => void;
  onSwitch: (targetNodeId: string, reason: string) => void;
  busy: boolean;
  awgModes?: { supported: boolean; split: number; full: number };
}) {
  const healthyExits = view.exit_pool.exits.filter((e) => isUsableHealth(e.node_health) && e.egress_health === 'healthy');
  const defaultTarget = healthyExits.find((e) => e.node_id !== view.active_exit?.node_id)?.node_id ?? healthyExits[0]?.node_id ?? '';
  const [target, setTarget] = useState(defaultTarget);
  const [reason, setReason] = useState('');

  useEffect(() => {
    if (!target || !healthyExits.some((e) => e.node_id === target)) setTarget(defaultTarget);
  }, [defaultTarget, healthyExits, target]);

  const canSwitch = view.gate_state === 'known' && healthyExits.length > 0 && !!target && !busy;

  return (
    <Sheet open={open} variant="right" title={PROTOCOL_LABELS[view.protocol]} eyebrow="Каскад" onClose={onClose}>
      <div className="ad-cascade-details">
        {view.gate_state === 'unknown' ? (
          <>
            <NoticeBox tone="warning" title="Каскад: состояние неизвестно" icon="shield-alert">
              Gate недоступен — активный Exit и здоровье пула неизвестны. Показано без выдуманного состояния; ручной switch
              недоступен до восстановления связи.
            </NoticeBox>
            <div className="ad-cascade__pool">
              {view.exit_pool.exits.map((exit) => (
                <div className="ad-pool-row" key={exit.node_id}>
                  <span className="ad-pool-row__name">
                    <span className="beacon beacon--muted" aria-hidden="true" />
                    <CountryFlag code={exit.country} variant="xs" />
                    {exit.display_name}
                  </span>
                  <Badge tone="neutral">{formatDateTime(exit.last_checked, 'нет данных')}</Badge>
                </div>
              ))}
            </div>
            <div className="ad-cascade__actions">
              <span className="chip chip--warning">Switch недоступен</span>
              <span className="small muted">Ожидаем ответ Gate (gate_state = unknown)</span>
            </div>
          </>
        ) : (
          <>
            <div
              className="ad-cascade__active"
              style={!view.available ? { borderColor: 'var(--color-status-danger-border)', background: 'var(--color-status-danger-soft)' } : undefined}
            >
              <div className="cascade-active-line ad-cascade__active-text" style={{ display: 'grid', gap: 2 }}>
                <small>Активный Exit: </small>
                {view.active_exit ? (
                  <strong>
                    {view.active_exit.display_name} ({view.active_exit.country})
                  </strong>
                ) : (
                  <strong>Активный Exit не выбран</strong>
                )}
                {view.active_exit && (
                  <span className="row" style={{ gap: 6, flexWrap: 'wrap' }}>
                    <Badge tone={view.active_exit.source === 'manual' ? 'info' : 'neutral'}>
                      {view.active_exit.source === 'manual' ? 'manual' : 'gate_failover'}
                    </Badge>
                    <span className="muted small">egress: {view.active_exit.egress_health}</span>
                  </span>
                )}
              </div>
              <Badge tone={view.available ? (view.degraded ? 'warning' : 'success') : 'danger'} dot>
                {view.available ? (view.degraded ? 'degraded' : 'доступен') : 'недоступен'}
              </Badge>
            </div>

            <div className="row row--wrap small muted" style={{ gap: '4px 12px' }}>
              <span>
                здоровых: {view.exit_pool.healthy_count} / всего: {view.exit_pool.exits.length}
              </span>
              <span>owner: {view.failover_policy.owner}</span>
              <span>probe {view.failover_policy.probe_interval_seconds}с</span>
              <span>fail threshold {view.failover_policy.failure_threshold}</span>
              <span>success threshold {view.failover_policy.success_threshold}</span>
              <span>cooldown {view.failover_policy.cooldown_seconds}с</span>
              <span>auto_failback: {String(view.failover_policy.auto_failback)}</span>
              <span>наблюдение: {formatDateTime(view.exit_pool.observed_at, 'нет данных')}</span>
            </div>

            {view.degraded && view.reason?.code === 'SINGLE_EXIT_NO_RESERVE' && (
              <NoticeBox tone="warning" title="1 Exit — резервный Exit недоступен" icon="alert">
                В пуле один здоровый Exit. Каскад работает в degraded-режиме; клиентские профили не меняются при
                switch/failover.
              </NoticeBox>
            )}
            {!view.available && (
              <NoticeBox tone="danger" title="Каскад недоступен" icon="alert">
                {view.reason?.message ?? 'Нет здорового Entry или Exit'} ({view.reason?.code ?? 'CASCADE_UNAVAILABLE'})
              </NoticeBox>
            )}

            <div className="ad-cascade__pool">
              {view.exit_pool.exits.map((exit) => (
                <div className="ad-pool-row" key={exit.node_id}>
                  <span className="ad-pool-row__name">
                    <span
                      className={`beacon ${exit.node_health === 'healthy' && exit.egress_health === 'healthy' ? 'beacon--green' : exit.node_health === 'unhealthy' ? 'beacon--red' : 'beacon--amber'}`}
                      aria-hidden="true"
                    />
                    <CountryFlag code={exit.country} variant="xs" />
                    {exit.display_name}
                    {exit.active ? ' · активный' : ' · резерв'}
                  </span>
                  <span className="row" style={{ gap: 6 }}>
                    <Badge
                      tone={
                        exit.node_health === 'healthy' && exit.egress_health === 'healthy'
                          ? 'success'
                          : exit.node_health === 'unhealthy'
                            ? 'danger'
                            : 'warning'
                      }
                    >
                      {exit.node_health === 'healthy' && exit.egress_health === 'healthy'
                        ? 'Здоров'
                        : exit.node_health === 'degraded'
                          ? 'Частично доступен'
                          : exit.node_health === 'unhealthy'
                            ? 'Недоступен'
                            : 'Проверка'}
                    </Badge>
                    <span className="mono xs muted">{formatDateTime(exit.last_checked, '—')}</span>
                  </span>
                </div>
              ))}
            </div>

            <div className="ad-cascade__actions" style={{ display: 'grid', gap: 7 }}>
              <div className="form-row">
                <div className="field">
                  <label className="field__label" htmlFor={`switch-target-${view.protocol}`}>
                    Целевой Exit
                  </label>
                  <Dropdown
                    id={`switch-target-${view.protocol}`}
                    value={target}
                    onValueChange={setTarget}
                    disabled={view.gate_state !== 'known'}
                  >
                    {healthyExits.length === 0 && <option value="">Нет здоровых Exit</option>}
                    {healthyExits.map((exit) => (
                      <option key={exit.node_id} value={exit.node_id}>
                        {exit.display_name} ({exit.country})
                        {exit.node_id === view.active_exit?.node_id ? ' — текущий' : ''}
                      </option>
                    ))}
                  </Dropdown>
                </div>
                <div className="field">
                  <label className="field__label" htmlFor={`switch-reason-${view.protocol}`}>
                    Причина (необязательно)
                  </label>
                  <input
                    className="input"
                    id={`switch-reason-${view.protocol}`}
                    type="text"
                    maxLength={500}
                    value={reason}
                    onChange={(e) => setReason(e.target.value)}
                  />
                </div>
              </div>
              <div className="row row--wrap">
                <button
                  className="btn btn--primary btn--sm"
                  type="button"
                  disabled={!canSwitch}
                  onClick={() => onSwitch(target, reason.trim())}
                >
                  <Icon name="swap" className="icon--sm" />
                  Переключить Exit
                </button>
                <span className="small muted">
                  Пул: {view.exit_pool.healthy_count} из {view.exit_pool.exits.length} доступны · revision {view.revision}
                </span>
              </div>
            </div>
          </>
        )}
        {view.protocol === 'awg' && awgModes && (
          <div className="stack stack--sm" data-testid="awg-cascade-modes">
            <div className="row row--between">
              <strong className="small">Режимы AWG-каскада</strong>
              <Badge tone={awgModes.supported ? 'success' : 'neutral'} dot>
                {awgModes.supported ? 'выбор доступен' : 'legacy split'}
              </Badge>
            </div>
            <div className="row row--wrap" style={{ gap: 6 }}>
              <Chip>Раздельный: {awgModes.split}</Chip>
              <Chip>Полный: {awgModes.full}</Chip>
            </div>
            <span className="small muted">
              {awgModes.supported
                ? 'Пользователи могут выбрать раздельный или полный режим для AWG-каскада.'
                : 'Gate не подтвердил возможность выбора режима; новые профили используют раздельный (split).'}
            </span>
          </div>
        )}
        <SplitStatusPanel view={view} />
      </div>
    </Sheet>
  );
}

function DiagnosticsSensorsCard({ status }: { status: DiagnosticsStatusResponse }) {
  const probes = status.external_probes;
  return (
    <article className="card ad-diag" data-testid="diagnostics-sensors">
      <div className="ad-diag__config">
        <div className="row row--wrap" style={{ gap: 6 }}>
          <Badge tone={status.enabled ? 'success' : 'neutral'} dot>
            {status.enabled ? 'Диагностика включена' : 'Диагностика выключена'}
          </Badge>
          <Chip>config.yaml → diagnostics</Chip>
          <Chip>интервал {status.interval_seconds}с</Chip>
          <Chip>таймаут {status.timeout_ms}мс</Chip>
          <Chip>stale {status.stale_after_seconds}с</Chip>
          <Chip>TCP {status.tcp_ports.join(', ') || '—'}</Chip>
        </div>
        <span className="small muted">
          Узлов с диагностикой: {status.nodes_with_diagnostics} / {status.total_nodes} · последний прогон{' '}
          {formatDateTime(status.last_run_at, '—')}
        </span>
      </div>
      <div className="ad-diag__points">
        <div className="ad-diag-point" data-testid="diagnostics-control-point">
          <span
            className={status.control_point.status === 'ok' ? 'beacon beacon--green' : 'beacon beacon--amber'}
            aria-hidden="true"
          />
          <div className="ad-diag-point__body">
            <strong>
              {status.control_point.id}{' '}
              <span className="mono xs muted">· встроенная точка Control Plane</span>
            </strong>
            <span className="small muted">
              TCP/TLS-пробы с CP · узлов: {status.control_point.nodes_checked}
            </span>
            <span className="mono xs muted">
              последний ответ: {formatDateTime(status.control_point.last_checked_at, '—')}
              {status.control_point.error_class ? ` · ${status.control_point.error_class}` : ''}
            </span>
          </div>
          <Badge tone={status.control_point.status === 'ok' ? 'success' : 'neutral'} dot>
            {status.control_point.status === 'ok' ? 'работает' : 'нет данных'}
          </Badge>
        </div>
        {probes.map((probe) => (
          <div key={probe.id} className="ad-diag-point" data-testid={`diagnostics-probe-${probe.id}`}>
            <span className={sensorBeaconClass(probe.status)} aria-hidden="true" />
            <div className="ad-diag-point__body">
              <strong>
                {probe.id}{' '}
                <span className="mono xs muted">· {probe.vantage_kind === 'ru' ? 'РФ' : 'внешняя'}</span>
              </strong>
              <span className="small muted">
                <code>{probe.host || '—'}</code> · {probe.url || 'URL не задан'} · таймаут {probe.timeout_ms}мс · узлов:{' '}
                {probe.nodes_checked}
              </span>
              <span className="mono xs muted">
                последний ответ: {formatDateTime(probe.last_ok_at, '—')}
                {probe.last_checked_at ? ` · проверен ${formatDateTime(probe.last_checked_at, '—')}` : ''}
                {probe.error_class ? ` · ошибка: ${probe.error_class}` : ''}
              </span>
            </div>
            <Badge tone={sensorStatusTone(probe.status)} dot>
              {sensorStatusLabel(probe.status)}
            </Badge>
          </div>
        ))}
        {probes.length === 0 && (
          <NoticeBox tone="warning" title="Внешние сенсоры не настроены" icon="alert">
            Добавьте <code>diagnostics.external_probes</code> в config.yaml: без внешней точки сбой виден только с control, и
            узел остаётся degraded (нужна внешняя точка).
          </NoticeBox>
        )}
      </div>
    </article>
  );
}

export function AdminInfraPage() {
  const { api } = useAuth();
  const { path } = useRouter();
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

  const legacyTitle = path === '/admin/nodes' ? 'Узлы и capabilities' : 'Каскады и активный Exit';
  const healthyNodes = nodes.filter((n) => nodeEffectiveHealth(n) === 'healthy' && n.health.gate_reachable).length;

  return (
    <AdminLayout
      title="Узлы и каскады"
      srHeading={legacyTitle}
      eyebrow="Админка / Инфраструктура"
      description="Метаданные узлов, capabilities и ёмкость по протоколам. Переключение активного Exit создаёт операцию outbox и требует подтверждения."
      actions={
        <>
          <Chip tone={healthyNodes === nodes.length && nodes.length > 0 ? 'success' : 'warning'}>
            Collector: {nodes.length > 0 && healthyNodes === nodes.length ? 'отвечает' : 'есть замечания'}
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

      {loading && nodes.length === 0 && !cascades ? (
        <Spinner label="Загружаем узлы и каскады…" />
      ) : (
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
        <Sheet
          open
          onClose={() => setEditTarget(null)}
          title={`Изменить узел ${editTarget.display_name}`}
          eyebrow="Узел"
          subtitle={`revision ${editTarget.revision} · ${editTarget.node_id}`}
          variant="center"
          footer={
            <>
              <Btn variant="secondary" onClick={() => setEditTarget(null)}>
                Отмена
              </Btn>
              <Btn onClick={handleSaveEdit} busy={action.busy}>
                Сохранить
              </Btn>
            </>
          }
        >
          <div className="form-grid">
            <div className="field">
              <label className="field__label" htmlFor="node-display-name">
                Отображаемое имя
              </label>
              <input
                className="input"
                id="node-display-name"
                type="text"
                maxLength={64}
                value={editName}
                onChange={(e) => setEditName(e.target.value)}
              />
              <p className="field__hint">Меняется без перевыпуска ключей и смены credential_id.</p>
            </div>
            <div className="field">
              <label className="field__label" htmlFor="node-country">
                Страна (ISO 3166-1 alpha-2)
              </label>
              <input
                className="input"
                id="node-country"
                type="text"
                maxLength={2}
                value={editCountry}
                onChange={(e) => setEditCountry(e.target.value.toUpperCase())}
              />
            </div>
          </div>
          <label className="checkbox-row">
            <input type="checkbox" checked={editEnabled} onChange={(e) => setEditEnabled(e.target.checked)} />
            <span>Узел включён (enabled)</span>
          </label>
          <label className="checkbox-row">
            <input type="checkbox" checked={editAdminOnly} onChange={(e) => setEditAdminOnly(e.target.checked)} />
            <span>admin_only (Mithlond: только администраторы, не fallback)</span>
          </label>
          <div className="field">
            <label className="field__label" htmlFor="node-monthly-cost">
              Стоимость сервера, Ł в месяц (для общих серверов биллинга)
            </label>
            <input
              className="input"
              id="node-monthly-cost"
              type="number"
              min={0}
              step={1}
              value={editMonthlyCost}
              onChange={(e) => setEditMonthlyCost(e.target.value)}
            />
          </div>
          <label className="checkbox-row">
            <input
              type="checkbox"
              checked={editBillingExclusive}
              onChange={(e) => setEditBillingExclusive(e.target.checked)}
            />
            <span>Эксклюзивный сервер (например Entmoot): бесплатный, только для тарифа Эксклюзив</span>
          </label>
          <p className="muted small">
            Отправляется PATCH с <code>confirm: true</code> и <code>expected_revision: {editTarget.revision}</code>.
          </p>
        </Sheet>
      )}

      {capTarget && (
        <Sheet
          open
          onClose={() => setCapTarget(null)}
          title={`Capabilities: ${capTarget.display_name}`}
          eyebrow="Capabilities узла"
          subtitle={`PUT · expected_revision ${capTarget.revision}`}
          variant="center"
          wide
          footer={
            <>
              <Btn variant="secondary" onClick={() => setCapTarget(null)}>
                Отмена
              </Btn>
              <Btn onClick={handleSaveCaps} busy={action.busy}>
                Сохранить capabilities
              </Btn>
            </>
          }
        >
          <p className="muted small" style={{ margin: 0 }}>
            PUT заменяет список capabilities узла. Отметьте протоколы и флаги; текущее число credentials сохраняется.
          </p>
          <div className="table-wrap">
            <table className="table table--compact">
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
                          className="input"
                          style={{ width: 84, minHeight: 34, padding: '6px 8px' }}
                          type="number"
                          min={0}
                          placeholder="без лимита"
                          aria-label={`${protocol} max_credentials`}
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
          <p className="muted small" style={{ margin: 0 }}>
            Пустое поле max — без лимита (0). Отправляется PUT с <code>confirm: true</code> и{' '}
            <code>expected_revision: {capTarget.revision}</code>.
          </p>
        </Sheet>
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
