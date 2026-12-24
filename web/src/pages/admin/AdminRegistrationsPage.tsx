import { useCallback, useEffect, useState } from 'react';
import { useAuth } from '../../auth/AuthContext';
import { AdminLayout } from '../../components/AdminLayout';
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
import { formatDateTime } from '../../lib/format';
import type { BootstrapProvisioning, RegistrationRequest } from '../../api/types';

const BOOTSTRAP_LABELS: Record<string, string> = {
  not_started: 'не запускался',
  awaiting_node: 'ожидает узел',
  provisioning: 'создаётся',
  ready: 'готов',
  failed: 'ошибка',
};

/**
 * Ручной retry bootstrap доступен только одобренной заявке, которой он реально нужен:
 * awaiting_node/failed. Если CP не прислал поле bootstrap (старый контракт/сервер),
 * сохраняем прежнее поведение — кнопка для всех одобренных (сервер идемпотентен).
 */
function needsBootstrapRetry(reg: RegistrationRequest): boolean {
  if (reg.status !== 'approved') return false;
  if (!reg.bootstrap) return true;
  return reg.bootstrap.status === 'awaiting_node' || reg.bootstrap.status === 'failed';
}

export function AdminRegistrationsPage() {
  const { api } = useAuth();
  const action = useAdminAction();
  const [filter, setFilter] = useState<'pending' | 'all' | 'approved' | 'rejected'>('pending');
  const [items, setItems] = useState<RegistrationRequest[]>([]);
  const [bootstrapById, setBootstrapById] = useState<Record<string, BootstrapProvisioning>>({});
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<unknown>(null);
  const [approveTarget, setApproveTarget] = useState<RegistrationRequest | null>(null);
  const [approveNote, setApproveNote] = useState('');
  const [rejectTarget, setRejectTarget] = useState<RegistrationRequest | null>(null);
  const [rejectReason, setRejectReason] = useState('');
  const [bootstrapTarget, setBootstrapTarget] = useState<RegistrationRequest | null>(null);
  const [resultNotice, setResultNotice] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoadError(null);
    try {
      const res = await api.adminListRegistrations(filter === 'all' ? {} : { status: filter });
      setItems(res.items);
      // Админский список отдаёт bootstrap для каждой заявки; ответы approve/bootstrap
      // дополнительно сохраняются в bootstrapById как fallback для старого сервера.
    } catch (err) {
      setLoadError(err);
    } finally {
      setLoading(false);
    }
  }, [api, filter]);

  useEffect(() => {
    setLoading(true);
    void load();
  }, [load]);

  const handleApprove = () => {
    if (!approveTarget) return;
    const target = approveTarget;
    const note = approveNote.trim();
    setApproveTarget(null);
    setApproveNote('');
    setResultNotice(null);
    void action.run(async () => {
      const res = await api.adminApproveRegistration(target.registration_id, {
        confirm: true,
        ...(note ? { note } : {}),
      });
      setBootstrapById((prev) => ({ ...prev, [target.registration_id]: res.bootstrap }));
      setResultNotice(
        res.bootstrap.status === 'awaiting_node'
          ? `Заявка ${target.login} одобрена. Bootstrap ожидает доступный узел (${res.bootstrap.reason ?? 'NO_ELIGIBLE_NODE'}), профиль не создан частично.`
          : `Заявка ${target.login} одобрена. Bootstrap AWG Direct создаётся на узле ${res.bootstrap.node_display_name ?? '—'} (operation ${res.bootstrap.operation_id ?? '—'}).`,
      );
      await load();
    });
  };

  const handleReject = () => {
    if (!rejectTarget) return;
    const target = rejectTarget;
    const reason = rejectReason.trim();
    if (!reason) return;
    setRejectTarget(null);
    setRejectReason('');
    setResultNotice(null);
    void action.run(async () => {
      await api.adminRejectRegistration(target.registration_id, { confirm: true, reason });
      setResultNotice(`Заявка ${target.login} отклонена. Причина видна пользователю: «${reason}».`);
      await load();
    });
  };

  const handleRetryBootstrap = () => {
    if (!bootstrapTarget) return;
    const target = bootstrapTarget;
    setBootstrapTarget(null);
    setResultNotice(null);
    void action.run(async () => {
      const res = await api.adminRetryBootstrap(target.registration_id, { confirm: true });
      setBootstrapById((prev) => ({ ...prev, [target.registration_id]: res.bootstrap }));
      setResultNotice(
        res.bootstrap.status === 'awaiting_node'
          ? `Повтор bootstrap для ${target.login}: всё ещё ожидает узел (${res.bootstrap.reason ?? 'NO_ELIGIBLE_NODE'}).`
          : `Повтор bootstrap для ${target.login}: профиль создаётся на узле ${res.bootstrap.node_display_name ?? '—'}.`,
      );
      await load();
    });
  };

  return (
    <AdminLayout
      title="Очередь заявок"
      description="Ручное одобрение/отклонение заявок на доступ. Критические действия требуют step-up (auth_time ≤ 30 минут) и confirm: true."
    >
      <div className="toolbar">
        <div className="tabs" role="tablist" aria-label="Фильтр заявок">
          {(
            [
              ['pending', 'Ожидают'],
              ['all', 'Все'],
              ['approved', 'Одобренные'],
              ['rejected', 'Отклонённые'],
            ] as const
          ).map(([value, label]) => (
            <button
              key={value}
              type="button"
              role="tab"
              aria-selected={filter === value}
              className={filter === value ? 'active' : ''}
              onClick={() => setFilter(value)}
            >
              {label}
            </button>
          ))}
        </div>
        <Button variant="secondary" size="sm" onClick={() => void load()} busy={loading}>
          Обновить
        </Button>
      </div>

      {resultNotice && <Notice tone="success">{resultNotice}</Notice>}
      {action.error !== null && <ErrorBanner error={action.error} title="Действие не выполнено:" />}
      {loadError !== null && <ErrorBanner error={loadError} title="Не удалось загрузить заявки:" />}

      {loading && items.length === 0 ? (
        <Spinner label="Загружаем заявки…" />
      ) : items.length === 0 ? (
        <EmptyState>Заявок в выбранном фильтре нет.</EmptyState>
      ) : (
        <div className="stack">
          {items.map((reg) => {
            const boot = reg.bootstrap ?? bootstrapById[reg.registration_id];
            return (
              <article key={reg.registration_id} className="card admin-card" data-testid={`registration-${reg.registration_id}`}>
                <div className="admin-card-head">
                  <div>
                    <h3>{reg.login}</h3>
                    <p className="muted small">
                      Заявка <code>{reg.registration_id}</code> · подана {formatDateTime(reg.submitted_at)}
                    </p>
                  </div>
                  <Badge tone={reg.status === 'pending' ? 'warning' : reg.status === 'approved' ? 'success' : 'danger'}>
                    {reg.status === 'pending' ? 'ожидает' : reg.status === 'approved' ? 'одобрена' : 'отклонена'}
                  </Badge>
                </div>
                <dl className="meta-grid">
                  <div>
                    <dt>Комментарий</dt>
                    <dd>{reg.note || '—'}</dd>
                  </div>
                  <div>
                    <dt>Telegram username (контакт)</dt>
                    <dd>{reg.telegram_username ? `@${reg.telegram_username}` : '—'}</dd>
                  </div>
                  <div>
                    <dt>Telegram ID (контакт)</dt>
                    <dd>{reg.telegram_user_id || '—'}</dd>
                  </div>
                  {reg.reason && (
                    <div>
                      <dt>Причина решения</dt>
                      <dd>{reg.reason}</dd>
                    </div>
                  )}
                  {reg.decided_at && (
                    <div>
                      <dt>Решение принято</dt>
                      <dd>{formatDateTime(reg.decided_at)}</dd>
                    </div>
                  )}
                </dl>
                {boot && (
                  <Notice
                    tone={
                      boot.status === 'awaiting_node' || boot.status === 'failed'
                        ? 'warning'
                        : boot.status === 'ready'
                          ? 'success'
                          : 'info'
                    }
                  >
                    <span data-testid={`bootstrap-${reg.registration_id}`} data-bootstrap-status={boot.status}>
                      Bootstrap: {BOOTSTRAP_LABELS[boot.status] ?? boot.status}
                      {BOOTSTRAP_LABELS[boot.status] ? ` (${boot.status})` : ''}
                      {boot.node_display_name ? ` · узел ${boot.node_display_name}` : ''}
                      {boot.reason ? ` · причина ${boot.reason}` : ''}
                      {boot.operation_id ? ` · operation ${boot.operation_id}` : ''}
                    </span>
                  </Notice>
                )}
                <div className="profile-actions">
                  {reg.status === 'pending' && (
                    <>
                      <Button
                        size="sm"
                        onClick={() => {
                          setApproveTarget(reg);
                          setApproveNote('');
                        }}
                        disabled={action.busy}
                      >
                        Одобрить
                      </Button>
                      <Button
                        size="sm"
                        variant="danger"
                        onClick={() => {
                          setRejectTarget(reg);
                          setRejectReason('');
                        }}
                        disabled={action.busy}
                      >
                        Отклонить
                      </Button>
                    </>
                  )}
                  {needsBootstrapRetry(reg) && (
                    <Button size="sm" variant="secondary" onClick={() => setBootstrapTarget(reg)} disabled={action.busy}>
                      Повторить bootstrap
                    </Button>
                  )}
                </div>
              </article>
            );
          })}
        </div>
      )}

      {approveTarget && (
        <ConfirmDialog
          title={`Одобрить заявку ${approveTarget.login}?`}
          confirmLabel="Одобрить"
          busy={action.busy}
          onClose={() => setApproveTarget(null)}
          onConfirm={handleApprove}
        >
          <p>
            Пользователь будет активирован, CP запустит создание bootstrap AWG Direct профиля на здоровом direct-узле
            (Mithlond исключён для обычного пользователя). Если узла нет — заявка будет одобрена, bootstrap перейдёт в
            awaiting_node без частичных записей.
          </p>
          <Field label="Комментарий администратора (необязательно)" htmlFor="approve-note">
            <input id="approve-note" type="text" maxLength={500} value={approveNote} onChange={(e) => setApproveNote(e.target.value)} />
          </Field>
        </ConfirmDialog>
      )}

      {rejectTarget && (
        <ConfirmDialog
          title={`Отклонить заявку ${rejectTarget.login}?`}
          confirmLabel="Отклонить"
          danger
          busy={action.busy}
          confirmDisabled={rejectReason.trim().length === 0}
          onClose={() => setRejectTarget(null)}
          onConfirm={handleReject}
        >
          <p>Причина обязательна и будет показана пользователю на экране статуса заявки.</p>
          <Field label="Причина отклонения" htmlFor="reject-reason">
            <textarea
              id="reject-reason"
              rows={3}
              maxLength={500}
              value={rejectReason}
              onChange={(e) => setRejectReason(e.target.value)}
              placeholder="Например: Закрытая бета, лимит участников исчерпан"
            />
          </Field>
        </ConfirmDialog>
      )}

      {bootstrapTarget && (
        <ConfirmDialog
          title={`Повторить bootstrap для ${bootstrapTarget.login}?`}
          confirmLabel="Повторить bootstrap"
          busy={action.busy}
          onClose={() => setBootstrapTarget(null)}
          onConfirm={handleRetryBootstrap}
        >
          <p>
            CP попытается создать bootstrap AWG Direct профиль на здоровом direct-узле. При отсутствии узла вернётся
            ошибка без частичных записей; дубль существующего bootstrap-профиля не создаётся.
          </p>
        </ConfirmDialog>
      )}

      <StepUpDialog open={action.stepUpOpen} onClose={action.closeStepUp} onSubmit={action.submitStepUp} />
    </AdminLayout>
  );
}
