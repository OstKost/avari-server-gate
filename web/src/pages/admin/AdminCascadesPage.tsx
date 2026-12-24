import { useCallback, useEffect, useMemo, useState } from 'react';
import type { CascadeOverviewResponse, CascadeProtocolView, Protocol } from '../../api/types';
import { PROTOCOL_LABELS } from '../../api/types';
import { useAuth } from '../../auth/AuthContext';
import { AdminLayout } from '../../components/AdminLayout';
import { OperationProgress } from '../../components/OperationProgress';
import { StepUpDialog } from '../../components/StepUpDialog';
import {
  Badge,
  Button,
  ConfirmDialog,
  EmptyState,
  ErrorBanner,
  Field,
  Notice,
  Spinner,
} from '../../components/ui';
import { useAdminAction } from '../../hooks/useAdminAction';
import { useOperationPolling } from '../../hooks/useOperation';
import { formatDateTime } from '../../lib/format';
import { isApiError } from '../../api/errors';

function ProtocolCascadeCard({
  view,
  onSwitch,
  busy,
}: {
  view: CascadeProtocolView;
  onSwitch: (targetNodeId: string, reason: string) => void;
  busy: boolean;
}) {
  const healthyExits = view.exit_pool.exits.filter((e) => e.node_health === 'healthy' && e.egress_health === 'healthy');
  const defaultTarget = healthyExits.find((e) => e.node_id !== view.active_exit?.node_id)?.node_id ?? '';
  const [target, setTarget] = useState(defaultTarget);
  const [reason, setReason] = useState('');

  useEffect(() => {
    if (!target || !healthyExits.some((e) => e.node_id === target)) {
      setTarget(defaultTarget);
    }
  }, [defaultTarget, healthyExits, target]);

  const canSwitch = view.gate_state === 'known' && healthyExits.length > 0 && !!target && !busy;

  return (
    <article className="card admin-card" data-testid={`cascade-${view.protocol}`}>
      <div className="admin-card-head">
        <div>
          <h3>{PROTOCOL_LABELS[view.protocol]}</h3>
          <p className="muted small">
            protocol <code>{view.protocol}</code> · revision {view.revision} · last checked{' '}
            {formatDateTime(view.last_checked, 'нет данных')}
          </p>
        </div>
        <div className="badge-row">
          <Badge tone={view.gate_state === 'known' ? 'success' : 'warning'}>
            gate: {view.gate_state === 'known' ? 'known' : 'unknown'}
          </Badge>
          <Badge tone={view.available ? (view.degraded ? 'warning' : 'success') : 'danger'}>
            {view.available ? (view.degraded ? 'degraded' : 'доступен') : 'недоступен'}
          </Badge>
        </div>
      </div>

      {view.gate_state === 'unknown' ? (
        <Notice tone="warning" title="Каскад: состояние неизвестно">
          Gate недоступен — активный Exit и здоровье пула неизвестны. Показано без выдуманного состояния; ручной switch
          недоступен до восстановления связи.
        </Notice>
      ) : (
        <>
          <div className="cascade-active-line">
            {view.active_exit ? (
              <p>
                Активный Exit:{' '}
                <strong>
                  {view.active_exit.display_name} ({view.active_exit.country})
                </strong>{' '}
                <Badge tone={view.active_exit.source === 'manual' ? 'info' : 'neutral'}>
                  {view.active_exit.source === 'manual' ? 'manual' : 'gate_failover'}
                </Badge>{' '}
                <span className="muted small">egress: {view.active_exit.egress_health}</span>
              </p>
            ) : (
              <p className="muted">Активный Exit не выбран.</p>
            )}
            {view.degraded && view.reason?.code === 'SINGLE_EXIT_NO_RESERVE' && (
              <Notice tone="warning" title="1 Exit — резервный Exit недоступен">
                В пуле один здоровый Exit. Каскад работает в degraded-режиме; клиентские профили не меняются при
                switch/failover.
              </Notice>
            )}
            {!view.available && (
              <Notice tone="error" title="Каскад недоступен">
                {view.reason?.message ?? 'Нет здорового Entry или Exit'} ({view.reason?.code ?? 'CASCADE_UNAVAILABLE'})
              </Notice>
            )}
          </div>

          <dl className="meta-grid">
            <div>
              <dt>Entry-узлы</dt>
              <dd>{view.entry_nodes.map((n) => `${n.display_name} (${n.country}, ${n.health})`).join(', ') || '—'}</dd>
            </div>
            <div>
              <dt>Пул Exit</dt>
              <dd>
                здоровых: {view.exit_pool.healthy_count} / всего: {view.exit_pool.exits.length}
              </dd>
            </div>
            <div>
              <dt>Наблюдение пула</dt>
              <dd>{formatDateTime(view.exit_pool.observed_at, 'нет данных')}</dd>
            </div>
            <div>
              <dt>Политика Gate (read-only)</dt>
              <dd>
                owner: {view.failover_policy.owner} · probe {view.failover_policy.probe_interval_seconds}с · fail
                threshold {view.failover_policy.failure_threshold} · success threshold{' '}
                {view.failover_policy.success_threshold} · cooldown {view.failover_policy.cooldown_seconds}с ·
                auto_failback: {String(view.failover_policy.auto_failback)}
              </dd>
            </div>
          </dl>

          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th>Exit</th>
                  <th>Страна</th>
                  <th>node health</th>
                  <th>egress health</th>
                  <th>active</th>
                  <th>last checked</th>
                </tr>
              </thead>
              <tbody>
                {view.exit_pool.exits.map((exit) => (
                  <tr key={exit.node_id}>
                    <td>{exit.display_name}</td>
                    <td>{exit.country}</td>
                    <td>{exit.node_health}</td>
                    <td>{exit.egress_health}</td>
                    <td>{exit.active ? '✓ active' : '—'}</td>
                    <td>{formatDateTime(exit.last_checked, '—')}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>

          <div className="switch-form">
            <h4>Ручной switch активного Exit</h4>
            <p className="muted small">
              Меняет маршрут всех пользователей протокола без перевыпуска клиентских профилей. Требует подтверждения
              (confirm + step-up), фиксируется в аудите, возвращает 202 + operation_id.
            </p>
            <div className="form-grid">
              <Field label="Целевой Exit" htmlFor={`switch-target-${view.protocol}`}>
                <select
                  id={`switch-target-${view.protocol}`}
                  value={target}
                  onChange={(e) => setTarget(e.target.value)}
                  disabled={!canSwitch && view.gate_state !== 'known'}
                >
                  {healthyExits.length === 0 && <option value="">Нет здоровых Exit</option>}
                  {healthyExits.map((exit) => (
                    <option key={exit.node_id} value={exit.node_id}>
                      {exit.display_name} ({exit.country})
                      {exit.node_id === view.active_exit?.node_id ? ' — текущий' : ''}
                    </option>
                  ))}
                </select>
              </Field>
              <Field label="Причина (необязательно)" htmlFor={`switch-reason-${view.protocol}`}>
                <input
                  id={`switch-reason-${view.protocol}`}
                  type="text"
                  maxLength={500}
                  value={reason}
                  onChange={(e) => setReason(e.target.value)}
                />
              </Field>
            </div>
            <div className="form-actions">
              <Button
                variant="secondary"
                onClick={() => onSwitch(target, reason.trim())}
                disabled={!canSwitch}
              >
                Переключить Exit
              </Button>
            </div>
          </div>
        </>
      )}
    </article>
  );
}

export function AdminCascadesPage() {
  const { api } = useAuth();
  const action = useAdminAction();
  const switchOp = useOperationPolling(api);
  const [data, setData] = useState<CascadeOverviewResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<unknown>(null);
  const [confirmTarget, setConfirmTarget] = useState<{ view: CascadeProtocolView; targetId: string; reason: string } | null>(null);
  const [resultNotice, setResultNotice] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoadError(null);
    try {
      const res = await api.adminGetCascades();
      setData(res);
    } catch (err) {
      setLoadError(err);
    } finally {
      setLoading(false);
    }
  }, [api]);

  useEffect(() => {
    void load();
  }, [load]);

  const protocolViews = useMemo(() => data?.protocols ?? [], [data]);
  const targetNodeName = (protocol: Protocol, nodeId: string): string => {
    const view = protocolViews.find((p) => p.protocol === protocol);
    return view?.exit_pool.exits.find((e) => e.node_id === nodeId)?.display_name ?? nodeId;
  };

  const handleConfirmSwitch = () => {
    if (!confirmTarget) return;
    const { view, targetId, reason } = confirmTarget;
    setConfirmTarget(null);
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

  return (
    <AdminLayout
      title="Каскады и активный Exit"
      description="Общий активный Exit на протокол (вариант A). Политика failover принадлежит Gate; CP отображает состояние и выполняет ручной switch с step-up и аудитом."
    >
      <div className="toolbar">
        <span className="muted small">
          {data ? `Снимок: ${formatDateTime(data.observed_at)}` : 'Загрузка состояния…'}
        </span>
        <Button variant="secondary" size="sm" onClick={() => void load()} busy={loading}>
          Обновить
        </Button>
      </div>

      {resultNotice && <Notice tone="success">{resultNotice}</Notice>}
      {action.error !== null && (
        <div className="inline-error">
          <ErrorBanner error={action.error} title="Switch не выполнен:" />
          {isApiError(action.error) && action.error.code === 'REVISION_CONFLICT' && (
            <Button variant="secondary" size="sm" onClick={() => void load()}>
              Обновить состояние
            </Button>
          )}
        </div>
      )}
      <OperationProgress
        operation={switchOp.operation}
        error={switchOp.error}
        pending={switchOp.pending}
        onStop={switchOp.stop}
      />
      {loadError !== null && <ErrorBanner error={loadError} title="Не удалось загрузить каскады:" />}

      {loading && !data ? (
        <Spinner label="Загружаем состояние каскадов…" />
      ) : protocolViews.length === 0 ? (
        <EmptyState>Нет данных о каскадах.</EmptyState>
      ) : (
        <div className="stack">
          {protocolViews.map((view) => (
            <ProtocolCascadeCard
              key={view.protocol}
              view={view}
              busy={action.busy}
              onSwitch={(targetId, reason) => setConfirmTarget({ view, targetId, reason })}
            />
          ))}
        </div>
      )}

      {confirmTarget && (
        <ConfirmDialog
          title={`Переключить Exit для ${PROTOCOL_LABELS[confirmTarget.view.protocol]}?`}
          confirmLabel="Переключить"
          busy={action.busy}
          onClose={() => setConfirmTarget(null)}
          onConfirm={handleConfirmSwitch}
        >
          <p>
            Активный Exit протокола <strong>{PROTOCOL_LABELS[confirmTarget.view.protocol]}</strong> будет переключён на{' '}
            <strong>{targetNodeName(confirmTarget.view.protocol, confirmTarget.targetId)}</strong>. Маршрут изменится для
            всех пользователей протокола сразу; клиентские профили и credential_id не изменятся. Действие требует
            подтверждения личности (step-up) и будет записано в аудит.
          </p>
          {confirmTarget.reason && <p className="muted">Причина: {confirmTarget.reason}</p>}
          <p className="muted small">
            Ожидаемая ревизия состояния: {confirmTarget.view.revision}. При расхождении вернётся 409 REVISION_CONFLICT.
          </p>
        </ConfirmDialog>
      )}

      <StepUpDialog open={action.stepUpOpen} onClose={action.closeStepUp} onSubmit={action.submitStepUp} />
    </AdminLayout>
  );
}
