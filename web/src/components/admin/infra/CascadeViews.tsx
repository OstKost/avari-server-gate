import { useEffect, useState } from 'react';
import type { AWGSplitStatus, CascadeProtocolView } from '../../../api/types';
import { PROTOCOL_LABELS } from '../../../api/types';
import { Dropdown } from '../../../ds/Dropdown';
import { Badge, Chip, CountryFlag, Icon, NoticeBox, Sheet } from '../../../ds/ui';
import { formatDateTime } from '../../../lib/format';
import { isUsableHealth } from '../../../lib/diagnostics';
import { serverArtSlug, serverArtStyle } from '../../../lib/serverArt';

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

export function SplitStatusPanel({ view }: { view: CascadeProtocolView }) {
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

export function CascadeOverviewCard({ view, onOpen }: { view: CascadeProtocolView; onOpen: () => void }) {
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

export function ProtocolCascadeDetails({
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

            {view.available && view.reason?.code === 'SINGLE_EXIT_NO_RESERVE' && (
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
