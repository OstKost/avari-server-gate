import { AnimatedDetails } from '../../ds/disclosure';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { useAuth } from '../../auth/AuthContext';
import { AdminLayout } from '../../components/AdminLayout';
import { ConfirmDialog, ErrorBanner, Spinner, EmptyState } from '../../components/ui';
import { Badge, Btn, Chip, Icon, NoticeBox } from '../../ds/ui';
import { useAdminAction } from '../../hooks/useAdminAction';
import { useSlidingIndicator } from '../../hooks/useSlidingIndicator';
import { formatDateTime } from '../../lib/format';
import { useRouter } from '../../lib/router';
import type { AccessGroup, BootstrapProvisioning, RegistrationRequest } from '../../api/types';

const BOOTSTRAP_LABELS: Record<string, string> = {
  not_started: 'не запускался',
  awaiting_node: 'ожидает узел',
  provisioning: 'создаётся',
  ready: 'готов',
  failed: 'ошибка',
};

type RegFilter = 'pending' | 'approved' | 'rejected' | 'all';

function needsBootstrapRetry(reg: RegistrationRequest): boolean {
  if (reg.status !== 'approved') return false;
  if (!reg.bootstrap) return true;
  return reg.bootstrap.status === 'awaiting_node' || reg.bootstrap.status === 'failed';
}

function statusView(reg: RegistrationRequest): { label: string; tone: 'warning' | 'success' | 'danger' } {
  if (reg.status === 'pending') return { label: 'Ожидает', tone: 'warning' };
  if (reg.status === 'approved') return { label: 'Одобрена', tone: 'success' };
  return { label: 'Отклонена', tone: 'danger' };
}

function formatDurationMinutes(minutes: number): string {
  const rounded = Math.round(minutes);
  if (rounded < 1) return '<1 мин';
  if (rounded < 60) return `${rounded} мин`;
  const hours = Math.floor(rounded / 60);
  const rest = rounded % 60;
  return rest > 0 ? `${hours} ч ${rest} мин` : `${hours} ч`;
}

export function AdminRegistrationsPage() {
  const { api } = useAuth();
  const { search: locationSearch } = useRouter();
  const urlQuery = new URLSearchParams(locationSearch).get('q') ?? '';
  const action = useAdminAction();
  const [filter, setFilter] = useState<RegFilter>(urlQuery ? 'all' : 'pending');
  const filterIndicator = useSlidingIndicator<HTMLDivElement>(filter);
  const [search, setSearch] = useState(urlQuery);

  useEffect(() => {
    if (urlQuery) {
      setSearch(urlQuery);
      setFilter('all');
    }
  }, [urlQuery]);
  const [all, setAll] = useState<RegistrationRequest[]>([]);
  const [bootstrapById, setBootstrapById] = useState<Record<string, BootstrapProvisioning>>({});
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<unknown>(null);
  const [approveTarget, setApproveTarget] = useState<RegistrationRequest | null>(null);
  const [approveNote, setApproveNote] = useState('');
  const [groups, setGroups] = useState<AccessGroup[]>([]);
  const [approveGroupIds, setApproveGroupIds] = useState<string[]>([]);
  const [rejectTarget, setRejectTarget] = useState<RegistrationRequest | null>(null);
  const [rejectReason, setRejectReason] = useState('');
  const [rejectError, setRejectError] = useState(false);
  const [bootstrapTarget, setBootstrapTarget] = useState<RegistrationRequest | null>(null);
  const [resultNotice, setResultNotice] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoadError(null);
    try {
      const collected: RegistrationRequest[] = [];
      const seenCursors = new Set<string>();
      let cursor: string | undefined;
      for (;;) {
        const res = await api.adminListRegistrations({ cursor, limit: 100 });
        collected.push(...res.items);
        const next = res.next_cursor ?? undefined;
        if (!next || next === cursor || seenCursors.has(next)) break;
        seenCursors.add(next);
        cursor = next;
      }
      setAll(collected);
      const groupRes = await api.adminListGroups();
      setGroups(groupRes.items);
    } catch (err) {
      setLoadError(err);
    } finally {
      setLoading(false);
    }
  }, [api]);

  useEffect(() => {
    void load();
  }, [load]);

  const counts = useMemo(
    () => ({
      pending: all.filter((r) => r.status === 'pending').length,
      approved: all.filter((r) => r.status === 'approved').length,
      rejected: all.filter((r) => r.status === 'rejected').length,
      all: all.length,
    }),
    [all],
  );

  const items = useMemo(() => {
    const q = search.trim().toLowerCase();
    return all.filter((r) => {
      if (filter !== 'all' && r.status !== filter) return false;
      if (!q) return true;
      return [r.login, r.note ?? '', r.telegram_username ?? '', r.telegram_user_id ?? '', r.registration_id]
        .join(' ')
        .toLowerCase()
        .includes(q);
    });
  }, [all, filter, search]);

  const recentDecisions = useMemo(
    () =>
      all
        .filter((r) => r.status !== 'pending')
        .sort((a, b) => new Date(b.decided_at ?? b.submitted_at).getTime() - new Date(a.decided_at ?? a.submitted_at).getTime())
        .slice(0, 4),
    [all],
  );

  const avgDecisionMinutes = useMemo(() => {
    const durations: number[] = [];
    for (const reg of all) {
      if (reg.status === 'pending' || !reg.decided_at) continue;
      const submitted = new Date(reg.submitted_at).getTime();
      const decided = new Date(reg.decided_at).getTime();
      if (!Number.isFinite(submitted) || !Number.isFinite(decided) || decided < submitted) continue;
      durations.push((decided - submitted) / 60000);
    }
    if (durations.length === 0) return null;
    return durations.reduce((sum, value) => sum + value, 0) / durations.length;
  }, [all]);

  const handleApprove = () => {
    if (!approveTarget) return;
    const target = approveTarget;
    const note = approveNote.trim();
    if (approveGroupIds.length === 0) return;
    setApproveTarget(null);
    setApproveNote('');
    setApproveGroupIds([]);
    setResultNotice(null);
    void action.run(async () => {
      const res = await api.adminApproveRegistration(target.registration_id, {
        confirm: true,
        group_ids: approveGroupIds,
        ...(note ? { note } : {}),
      });
      setBootstrapById((prev) => ({ ...prev, [target.registration_id]: res.bootstrap }));
      setResultNotice(
        res.bootstrap.status === 'awaiting_node'
          ? `Заявка ${target.login} одобрена. Первый ключ будет создан, когда появится доступный сервер.`
          : `Заявка ${target.login} одобрена. Первый ключ AmneziaWG создаётся на сервере ${res.bootstrap.node_display_name ?? '—'}.`,
      );
      await load();
    });
  };

  const handleReject = () => {
    if (!rejectTarget) return;
    const target = rejectTarget;
    const reason = rejectReason.trim();
    if (!reason) {
      setRejectError(true);
      return;
    }
    setRejectTarget(null);
    setRejectReason('');
    setRejectError(false);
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
          ? `Первый ключ для ${target.login} всё ещё ожидает доступный сервер.`
          : `Первый ключ для ${target.login} создаётся на сервере ${res.bootstrap.node_display_name ?? '—'}.`,
      );
      await load();
    });
  };

  const tabs: Array<[RegFilter, string, string]> = [
    ['pending', 'Ожидают', 'clock'],
    ['approved', 'Одобренные', 'circle-check'],
    ['rejected', 'Отклонённые', 'circle-x'],
    ['all', 'Все', 'grid'],
  ];

  return (
    <AdminLayout
      title="Заявки"
      srHeading="Очередь заявок"
      eyebrow="Админка / Очередь заявок"
      description="Новые регистрации и сбросы пароля. Одобрение запускает создание первого ключа; при отсутствии доступного узла заявка остаётся в ожидании."
      actions={
        <>
          <Badge tone="warning" dot>
            {counts.pending} ожидают решения
          </Badge>
          <Btn variant="secondary" size="sm" icon="refresh" onClick={() => void load()} busy={loading}>
            Обновить
          </Btn>
        </>
      }
    >
      {loadError !== null && <ErrorBanner error={loadError} title="Не удалось загрузить заявки:" />}
      {action.error !== null && <ErrorBanner error={action.error} title="Действие не выполнено:" />}
      {resultNotice && <NoticeBox tone="success">{resultNotice}</NoticeBox>}

      <div className="ad-main-grid">
        <div className="ad-col">
          <div className="ad-toolbar">
            <div
              ref={filterIndicator.groupRef}
              className="tabs has-sliding-indicator"
              role="tablist"
              aria-label="Фильтр заявок"
            >
              <span ref={filterIndicator.indicatorRef} className="ui-indicator" aria-hidden="true" />
              {tabs.map(([value, label, icon]) => (
                <button
                  key={value}
                  className={`tab${filter === value ? ' is-active' : ''}`}
                  type="button"
                  role="tab"
                  aria-selected={filter === value}
                  aria-label={label}
                  onClick={() => setFilter(value)}
                >
                  <Icon name={icon} className="icon--sm" />
                  {label} <span className="tab__count">{counts[value]}</span>
                </button>
              ))}
            </div>
            <div className="search" style={{ position: 'relative', flex: '1 1 220px', maxWidth: 300 }}>
              <Icon
                name="search"
                style={{ position: 'absolute', left: 11, top: '50%', transform: 'translateY(-50%)', width: 15, height: 15, color: 'var(--color-text-muted)' }}
              />
              <label className="sr-only" htmlFor="ad-request-search">
                Поиск по заявкам
              </label>
              <input
                className="input"
                id="ad-request-search"
                type="search"
                placeholder="Логин или заметка"
                autoComplete="off"
                style={{ paddingLeft: 34, width: '100%' }}
                value={search}
                onChange={(e) => setSearch(e.target.value)}
              />
            </div>
          </div>

          {loading && all.length === 0 ? (
            <Spinner label="Загружаем заявки…" />
          ) : items.length === 0 ? (
            <EmptyState>Заявок в выбранном фильтре нет.</EmptyState>
          ) : (
            <div className="stack">
              {items.map((reg) => {
                const boot = reg.bootstrap ?? bootstrapById[reg.registration_id];
                const sv = statusView(reg);
                const bootTone =
                  boot?.status === 'awaiting_node' || boot?.status === 'failed'
                    ? 'warning'
                    : boot?.status === 'ready'
                      ? 'success'
                      : 'info';
                return (
                  <article key={reg.registration_id} className="card ad-request" data-testid={`registration-${reg.registration_id}`}>
                    <span className={`avatar${reg.status === 'approved' ? ' avatar--teal' : ''}`} aria-hidden="true">
                      {reg.login.slice(0, 1).toUpperCase()}
                    </span>
                    <div className="ad-request__body">
                      <div className="ad-request__title-row">
                        <h2 className="ad-request__login">{reg.login}</h2>
                        <Badge tone={sv.tone} dot>
                          {sv.label}
                        </Badge>
                        <Chip>web</Chip>
                        {reg.status === 'approved' && <Chip tone="gold">Стандарт</Chip>}
                      </div>
                      <div className="ad-request__meta">
                        <span className="ad-request__meta-item">
                          <Icon name="clock" />
                          {formatDateTime(reg.submitted_at)}
                        </span>
                        <span className="ad-request__meta-item">
                          <Icon name="send" />
                          {reg.telegram_username ? `@${reg.telegram_username}` : reg.telegram_user_id ?? 'Telegram не указан'}
                        </span>
                        <span className="ad-request__meta-item">
                          <Icon name="file" />
                          <code>{reg.registration_id}</code>
                        </span>
                      </div>
                      {reg.note && <p className="ad-request__note">«{reg.note}»</p>}
                      {reg.status === 'rejected' && reg.reason && (
                        <p className="ad-request__note" data-testid="registration-reason">
                          <strong>Причина:</strong> {reg.reason}
                        </p>
                      )}
                      {boot && (
                        <div className="ad-request__bootstrap">
                          <span className={`chip${bootTone === 'warning' ? ' chip--warning' : bootTone === 'success' ? ' chip--success' : ''}`}
                            data-testid={`bootstrap-${reg.registration_id}`} data-bootstrap-status={boot.status}>
                            Первый ключ: {BOOTSTRAP_LABELS[boot.status] ?? boot.status}
                          </span>
                          {boot.node_display_name && <span className="small muted">Сервер: {boot.node_display_name}</span>}
                          {(boot.reason || boot.operation_id) && (
                            <AnimatedDetails className="small muted">
                              <summary>Технические детали</summary>
                              <div>
                                {boot.reason && <div>Причина: <code>{boot.reason}</code></div>}
                                {boot.operation_id && <div>Операция: <code>{boot.operation_id}</code></div>}
                              </div>
                            </AnimatedDetails>
                          )}
                        </div>
                      )}
                    </div>
                    <div className="ad-request__actions">
                      {reg.status === 'pending' && (
                        <>
                          <Btn
                            size="sm"
                            icon="check"
                            disabled={action.busy}
                            onClick={() => {
                              setApproveNote('');
                              setApproveGroupIds([]);
                              setApproveTarget(reg);
                            }}
                          >
                            Одобрить
                          </Btn>
                          <Btn
                            size="sm"
                            variant="secondary"
                            disabled={action.busy}
                            onClick={() => {
                              setRejectReason('');
                              setRejectError(false);
                              setRejectTarget(reg);
                            }}
                          >
                            Отклонить
                          </Btn>
                        </>
                      )}
                      {needsBootstrapRetry(reg) && (
                        <Btn
                          size="sm"
                          variant="secondary"
                          icon="refresh"
                          onClick={() => setBootstrapTarget(reg)}
                          disabled={action.busy}
                        >
                          Повторить создание ключа
                        </Btn>
                      )}
                      {reg.status === 'rejected' && <Chip>обработана</Chip>}
                    </div>
                  </article>
                );
              })}
            </div>
          )}
        </div>

        <aside className="ad-aside" aria-label="Сводка по заявкам">
          <section className="card ad-card">
            <div className="ad-card__head">
              <h2>
                <Icon name="inbox" />
                Очередь
              </h2>
              <Badge tone="warning" dot>
                {counts.pending} новых
              </Badge>
            </div>
            <div className="ad-queue-stats">
              <div className="ad-queue-stat">
                <strong>{counts.pending}</strong>
                <span>Ожидают</span>
              </div>
              <div className="ad-queue-stat">
                <strong>{counts.approved}</strong>
                <span>Одобрено</span>
              </div>
              <div className="ad-queue-stat">
                <strong>{counts.rejected}</strong>
                <span>Отклонено</span>
              </div>
            </div>
            <p className="small muted" style={{ lineHeight: 1.5 }}>
              {avgDecisionMinutes !== null && `Среднее время ответа — ${formatDurationMinutes(avgDecisionMinutes)}. `}
              Заявка старше 2 часов подсвечивается в очереди.
            </p>
          </section>

          <section className="card ad-card">
            <div className="ad-card__head">
              <h2>
                <Icon name="shield-check" />
                Правила одобрения
              </h2>
            </div>
            <div className="ad-rules">
              <div className="ad-rule">
                <Icon name="check" />
                <span>Роль по умолчанию — «Стандарт»: лимиты из квоты пользователя.</span>
              </div>
              <div className="ad-rule">
                <Icon name="check" />
                <span>
                  Одобрение запускает создание первого ключа; если подходящий сервер недоступен, ключ будет ждать.
                </span>
              </div>
              <div className="ad-rule">
                <Icon name="check" />
                <span>Отклонение требует причины — пользователь увидит её в статусе заявки.</span>
              </div>
              <div className="ad-rule">
                <Icon name="check" />
                <span>Смена роли и повторное создание ключа доступны только одобренным заявкам.</span>
              </div>
            </div>
          </section>

          <section className="card ad-card">
            <div className="ad-card__head">
              <h2>
                <Icon name="clock" />
                Последние решения
              </h2>
            </div>
            <div className="ad-decisions">
              {recentDecisions.length === 0 && <p className="muted small">Решений ещё не было.</p>}
              {recentDecisions.map((dec) => {
                const boot = dec.bootstrap ?? bootstrapById[dec.registration_id];
                return (
                  <div className="ad-decision" key={dec.registration_id}>
                    <div className="ad-decision__text">
                      <strong>
                        {dec.login} · {dec.status === 'approved' ? 'одобрена' : 'отклонена'}
                      </strong>
                      <span>
                        {dec.status === 'rejected'
                          ? dec.reason ?? 'причина не указана'
                          : boot ? `Первый ключ: ${BOOTSTRAP_LABELS[boot.status] ?? boot.status}` : 'Нет данных о первом ключе'}
                      </span>
                    </div>
                    <span className={`chip ${dec.status === 'approved' ? 'chip--success' : 'chip--danger'}`}>
                      {formatDateTime(dec.decided_at)}
                    </span>
                  </div>
                );
              })}
            </div>
          </section>
        </aside>
      </div>

      {approveTarget && (
        <ConfirmDialog
          title={`Одобрить заявку ${approveTarget.login}?`}
          confirmLabel="Одобрить"
          busy={action.busy}
          confirmDisabled={approveGroupIds.length === 0}
          onClose={() => { setApproveTarget(null); setApproveGroupIds([]); }}
          onConfirm={handleApprove}
        >
          <p>
            Пользователь будет активирован и добавлен в выбранные группы. система начнёт создавать прямой ключ AmneziaWG,
            если в группах есть доступный сервер; иначе заявка останется одобренной и будет ждать сервер.
          </p>
          <div className="field">
            <span className="field__label">Группы доступа</span>
            {groups.length === 0 ? (
              <NoticeBox tone="warning">
                Групп ещё нет. Создайте группу и назначьте ей серверы в разделе <a href="/admin/groups">«Группы»</a>, затем одобрите заявку.
              </NoticeBox>
            ) : (
              <div className="ad-check-list">
                {groups.map((g) => (
                  <label className="ad-check-row" key={g.group_id}>
                    <input
                      type="checkbox"
                      checked={approveGroupIds.includes(g.group_id)}
                      onChange={() => setApproveGroupIds((prev) => prev.includes(g.group_id) ? prev.filter((id) => id !== g.group_id) : [...prev, g.group_id])}
                    />
                    <span><strong>{g.name}</strong> <span className="small muted">{g.node_count} серверов · {g.member_count} участников</span></span>
                  </label>
                ))}
              </div>
            )}
          </div>
          <div className="field">
            <label className="field__label" htmlFor="approve-note">
              Комментарий администратора (необязательно)
            </label>
            <input
              className="input"
              id="approve-note"
              type="text"
              maxLength={500}
              value={approveNote}
              onChange={(e) => setApproveNote(e.target.value)}
            />
          </div>
        </ConfirmDialog>
      )}

      {rejectTarget && (
        <ConfirmDialog
          title={`Отклонить заявку ${rejectTarget.login}?`}
          confirmLabel="Отклонить"
          danger
          busy={action.busy}
          confirmDisabled={rejectReason.trim().length === 0}
          onClose={() => {
            setRejectTarget(null);
            setRejectError(false);
          }}
          onConfirm={handleReject}
        >
          <p>Причина обязательна и будет показана пользователю на экране статуса заявки.</p>
          <div className="field">
            <label className="field__label" htmlFor="reject-reason">
              Причина отклонения
            </label>
            <textarea
              className="textarea"
              id="reject-reason"
              rows={3}
              maxLength={500}
              value={rejectReason}
              onChange={(e) => {
                setRejectReason(e.target.value);
                setRejectError(false);
              }}
              placeholder="Например: Закрытая бета, лимит участников исчерпан"
            />
            {rejectError && (
              <p className="field__error" role="alert">
                Укажите причину — пользователь увидит её в статусе заявки.
              </p>
            )}
          </div>
        </ConfirmDialog>
      )}

      {bootstrapTarget && (
        <ConfirmDialog
          title={`Повторить создание ключа для ${bootstrapTarget.login}?`}
          confirmLabel="Повторить создание ключа"
          busy={action.busy}
          onClose={() => setBootstrapTarget(null)}
          onConfirm={handleRetryBootstrap}
        >
          <p>
            Система попробует создать прямой ключ AmneziaWG на доступном сервере. Если ключ уже создан, второй не появится.
          </p>
        </ConfirmDialog>
      )}

    </AdminLayout>
  );
}
