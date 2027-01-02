import { Dropdown } from '../../ds/Dropdown';
import { useCallback, useEffect, useMemo, useState } from 'react';
import type { AdminBillingOverview, AdminUser, Node } from '../../api/types';
import { useAuth } from '../../auth/AuthContext';
import { useMediaQuery } from '../../hooks/useMediaQuery';
import { AdminLayout } from '../../components/AdminLayout';
import { EmptyState, ErrorBanner, Spinner } from '../../components/ui';
import { Badge, Btn, Chip, NoticeBox, Sheet } from '../../ds/ui';
import { useAdminAction } from '../../hooks/useAdminAction';
import { formatDateTime, shortId } from '../../lib/format';

const ROLE_LABELS: Record<string, string> = {
  standard: 'Стандарт',
  premium: 'Премиум',
  exclusive: 'Эксклюзив',
};

function toBps(percent: string): number {
  const n = Number(percent.replace(',', '.'));
  return Number.isFinite(n) ? Math.round(n * 100) : NaN;
}

export function AdminBillingPage() {
  const { api } = useAuth();
  const compact = useMediaQuery('(max-width: 760px)');
  const action = useAdminAction();
  const [overview, setOverview] = useState<AdminBillingOverview | null>(null);
  const [users, setUsers] = useState<AdminUser[]>([]);
  const [nodes, setNodes] = useState<Node[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<unknown>(null);
  const [notice, setNotice] = useState<string | null>(null);

  const [requisites, setRequisites] = useState('');
  const [profileShare, setProfileShare] = useState('37.5');
  const [serverShare, setServerShare] = useState('37.5');
  const [trafficShare, setTrafficShare] = useState('25');
  const [markup, setMarkup] = useState('50');

  const [target, setTarget] = useState<AdminBillingOverview['users'][number] | null>(null);
  const [targetRole, setTargetRole] = useState<'standard' | 'premium' | 'exclusive'>('standard');
  const [topupAmount, setTopupAmount] = useState('');
  const [topupComment, setTopupComment] = useState('');
  const [adjustAmount, setAdjustAmount] = useState('');
  const [adjustComment, setAdjustComment] = useState('');
  const [nodeDraft, setNodeDraft] = useState<Record<string, { cost: string; exclusive: boolean }>>({});

  const load = useCallback(async () => {
    setError(null);
    try {
      const [ov, adminUsers, adminNodes] = await Promise.all([
        api.adminBillingOverview(),
        api.adminListUsers({ limit: 100 }),
        api.adminListNodes(),
      ]);
      setOverview(ov);
      setUsers(adminUsers.items);
      setNodes(adminNodes.items);
      setRequisites(ov.settings.requisites_text);
      setProfileShare((ov.settings.profile_share_bps / 100).toString());
      setServerShare((ov.settings.server_share_bps / 100).toString());
      setTrafficShare((ov.settings.traffic_share_bps / 100).toString());
      setMarkup((ov.settings.markup_bps / 100).toString());
      const drafts: Record<string, { cost: string; exclusive: boolean }> = {};
      for (const n of adminNodes.items) {
        drafts[n.node_id] = { cost: String(n.monthly_cost_lmt ?? 0), exclusive: !!n.billing_exclusive };
      }
      setNodeDraft(drafts);
    } catch (err) {
      setError(err);
    } finally {
      setLoading(false);
    }
  }, [api]);

  useEffect(() => {
    void load();
  }, [load]);

  const userRevision = useMemo(() => new Map(users.map((u) => [u.user_id, u])), [users]);
  const nodeRevision = useMemo(() => new Map(nodes.map((n) => [n.node_id, n])), [nodes]);

  const saveSettings = () => {
    const p = toBps(profileShare);
    const s = toBps(serverShare);
    const t = toBps(trafficShare);
    const m = toBps(markup);
    if (![p, s, t, m].every(Number.isFinite) || p < 0 || s < 0 || t < 0 || p + s + t !== 10000) {
      action.setError(new Error('Доли должны быть неотрицательными и в сумме давать 100%.'));
      return;
    }
    if (m < 0) {
      action.setError(new Error('Наценка не может быть отрицательной.'));
      return;
    }
    setNotice(null);
    void action.run(async () => {
      await api.adminUpdateBillingSettings({
        confirm: true,
        requisites_text: requisites,
        profile_share_bps: p,
        server_share_bps: s,
        traffic_share_bps: t,
        markup_bps: m,
      });
      setNotice('Настройки биллинга сохранены. Изменения формулы и наценки применятся к следующему расчёту 1-го числа.');
      await load();
    }, 'Сохранение настроек биллинга и реквизитов');
  };

  const openUser = (u: AdminBillingOverview['users'][number]) => {
    setTarget(u);
    setTargetRole(u.billing_role);
    setTopupAmount('');
    setTopupComment('');
    setAdjustAmount('');
    setAdjustComment('');
  };

  const saveRole = () => {
    if (!target) return;
    const adminUser = userRevision.get(target.user_id);
    if (!adminUser) {
      action.setError(new Error('Не удалось получить revision пользователя, обновите страницу.'));
      return;
    }
    setNotice(null);
    void action.run(async () => {
      await api.adminUpdateUser(target.user_id, {
        confirm: true,
        expected_revision: adminUser.revision,
        billing_role: targetRole,
      });
      setNotice(`Роль ${target.login} изменена на «${ROLE_LABELS[targetRole]}».`);
      await load();
    }, `Изменение тарифа пользователя ${target.login}`);
  };

  const submitTopup = () => {
    if (!target) return;
    const amount = Number(topupAmount);
    if (!Number.isFinite(amount) || amount <= 0 || !Number.isInteger(amount)) {
      action.setError(new Error('Сумма пополнения должна быть целым положительным числом.'));
      return;
    }
    setNotice(null);
    void action.run(async () => {
      await api.adminBillingTopup(target.user_id, {
        confirm: true,
        amount_lmt: amount,
        ...(topupComment.trim() ? { comment: topupComment.trim() } : {}),
      });
      setTopupAmount('');
      setTopupComment('');
      setNotice(`Баланс ${target.login} пополнен на ${amount} Ł.`);
      await load();
    }, `Пополнение баланса ${target.login} на ${amount} Ł`);
  };

  const submitAdjust = () => {
    if (!target) return;
    const amount = Number(adjustAmount);
    if (!Number.isFinite(amount) || amount === 0 || !Number.isInteger(amount)) {
      action.setError(new Error('Введите целую ненулевую сумму корректировки.'));
      return;
    }
    if (!adjustComment.trim()) {
      action.setError(new Error('Для корректировки нужен комментарий.'));
      return;
    }
    setNotice(null);
    void action.run(async () => {
      await api.adminBillingAdjust(target.user_id, {
        confirm: true,
        amount_lmt: amount,
        comment: adjustComment.trim(),
      });
      setAdjustAmount('');
      setAdjustComment('');
      setNotice(`Корректировка баланса ${target.login} выполнена на ${amount} Ł.`);
      await load();
    }, `Корректировка баланса ${target.login} на ${amount} Ł`);
  };

  const confirmNotice = (noticeId: string, login: string, amount: number) => {
    setNotice(null);
    void action.run(async () => {
      await api.adminBillingNoticeConfirm(noticeId, { confirm: true });
      setNotice(`Пополнение ${login} на ${amount} Ł подтверждено.`);
      await load();
    }, `Подтверждение пополнения ${login} на ${amount} Ł`);
  };

  const dismissNotice = (noticeId: string, login: string) => {
    setNotice(null);
    void action.run(async () => {
      await api.adminBillingNoticeDismiss(noticeId, { confirm: true });
      setNotice(`Сообщение о пополнении от ${login} отклонено.`);
      await load();
    }, `Отклонение сообщения о пополнении от ${login}`);
  };

  const saveNode = (nodeId: string) => {
    const node = nodeRevision.get(nodeId);
    const draft = nodeDraft[nodeId];
    if (!node || !draft) return;
    const cost = Number(draft.cost);
    if (!Number.isFinite(cost) || cost < 0 || !Number.isInteger(cost)) {
      action.setError(new Error('Стоимость сервера должна быть целым неотрицательным числом Ł.'));
      return;
    }
    setNotice(null);
    void action.run(async () => {
      await api.adminUpdateNode(nodeId, {
        confirm: true,
        expected_revision: node.revision,
        monthly_cost_lmt: cost,
        billing_exclusive: draft.exclusive,
      });
      setNotice(`Сервер ${node.display_name} обновлён.`);
      await load();
    }, `Изменение стоимости сервера ${node.display_name}`);
  };

  const pendingNotices = overview?.notices.filter((n) => n.status === 'new') ?? [];
  const totalBalance = overview?.users.reduce((sum, u) => sum + u.balance_lmt, 0) ?? 0;

  return (
    <AdminLayout
      title="Биллинг «Лимит»"
      eyebrow="Админка / Биллинг"
      description="Балансы пользователей, пополнения, реквизиты, формула и наценка, стоимость серверов. Валюта Ł (LMT), 1 Ł = 1 ₽."
      actions={
        <Btn variant="secondary" size="sm" icon="refresh" onClick={() => void load()} busy={loading}>
          Обновить
        </Btn>
      }
    >
      {error !== null && <ErrorBanner error={error} title="Не удалось загрузить биллинг:" />}
      {action.error !== null && <ErrorBanner error={action.error} title="Действие не выполнено:" />}
      {notice && <NoticeBox tone="success">{notice}</NoticeBox>}

      {loading && !overview ? (
        <Spinner label="Загружаем биллинг…" />
      ) : !overview ? (
        <EmptyState>Нет данных биллинга.</EmptyState>
      ) : (
        <div className="stack stack--md">
          <div className="ad-metrics">
            <div className="ad-metric">
              <div className="ad-metric__body">
                <div className="ad-metric__value">{overview.users.length}</div>
                <span className="ad-metric__label">Пользователей</span>
              </div>
            </div>
            <div className="ad-metric">
              <div className="ad-metric__body">
                <div className="ad-metric__value">{totalBalance} Ł</div>
                <span className="ad-metric__label">Суммарный баланс</span>
              </div>
            </div>
            <div className="ad-metric">
              <div className="ad-metric__body">
                <div className="ad-metric__value">{pendingNotices.length}</div>
                <span className="ad-metric__label">Сообщений о пополнении</span>
              </div>
            </div>
            <div className="ad-metric">
              <div className="ad-metric__body">
                <div className="ad-metric__value">{overview.preview.total_lmt} Ł</div>
                <span className="ad-metric__label">Предпросмотр месяца · расходы {overview.monthly_cost_lmt} Ł</span>
              </div>
            </div>
          </div>

          <section className="card">
            <div className="lk-card-head">
              <h2>Сообщения о пополнении</h2>
              <Chip>{pendingNotices.length} новых</Chip>
            </div>
            {pendingNotices.length === 0 ? (
              <p className="muted">Новых сообщений нет.</p>
            ) : (
              <div className="stack stack--sm">
                {pendingNotices.map((n) => (
                  <div key={n.id} className="row row--between row--wrap" style={{ gap: 10 }}>
                    <div>
                      <strong>{n.login || shortId(n.user_id)}</strong> · {n.amount_lmt} Ł ·{' '}
                      <span className="muted">{formatDateTime(n.created_at)}</span>
                    </div>
                    <div className="row" style={{ gap: 6 }}>
                      <Btn size="sm" variant="priority" icon="check" busy={action.busy} onClick={() => confirmNotice(n.id, n.login || shortId(n.user_id), n.amount_lmt)}>
                        Зачислить
                      </Btn>
                      <Btn size="sm" variant="ghost" icon="close" disabled={action.busy} onClick={() => dismissNotice(n.id, n.login || shortId(n.user_id))}>
                        Отклонить
                      </Btn>
                    </div>
                  </div>
                ))}
              </div>
            )}
          </section>

          <section className="card">
            <div className="lk-card-head">
              <h2>Пользователи</h2>
              <Chip>балансы и тарифы</Chip>
            </div>
            {overview.users.length === 0 ? (
              <EmptyState>Пользователей нет.</EmptyState>
            ) : compact ? (
              <div className="stack stack--sm">
                {overview.users.map((u) => (
                  <article className="card ad-billing-user" key={u.user_id}>
                    <div className="row row--wrap">
                      <strong>{u.login}</strong>
                      <Badge tone={u.balance_lmt < 0 ? 'danger' : 'neutral'}>{u.balance_lmt} Ł</Badge>
                    </div>
                    <span className="small muted">
                      {ROLE_LABELS[u.billing_role] ?? u.billing_role} · {u.monthly_amount_lmt} Ł / мес
                      {u.estimate_monthly_lmt > 0 ? ` · ~${u.estimate_monthly_lmt} Ł` : ''}
                    </span>
                    <Btn size="sm" variant="secondary" icon="sliders" onClick={() => openUser(u)}
                      aria-label={`Баланс и тариф: ${u.login}`}>
                      Баланс и тариф
                    </Btn>
                  </article>
                ))}
              </div>
            ) : (
              <div className="table-wrap" style={{ overflowX: 'auto' }}>
                <table className="table">
                  <thead>
                    <tr>
                      <th>Пользователь</th>
                      <th>Тариф</th>
                      <th>Баланс</th>
                      <th>План / оценка</th>
                      <th>Действия</th>
                    </tr>
                  </thead>
                  <tbody>
                    {overview.users.map((u) => (
                      <tr key={u.user_id}>
                        <td>
                          <strong>{u.login}</strong>
                          <div className="muted small">{shortId(u.user_id, 12)}</div>
                        </td>
                        <td>{ROLE_LABELS[u.billing_role] ?? u.billing_role}</td>
                        <td>
                          <Badge tone={u.balance_lmt < 0 ? 'danger' : 'neutral'}>{u.balance_lmt} Ł</Badge>
                        </td>
                        <td>
                          {u.monthly_amount_lmt} Ł / мес
                          {u.estimate_monthly_lmt > 0 ? ` · ~${u.estimate_monthly_lmt} Ł` : ''}
                        </td>
                        <td>
                          <Btn size="sm" variant="secondary" icon="sliders" onClick={() => openUser(u)}>
                            Баланс и тариф
                          </Btn>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </section>

          <section className="card">
            <div className="lk-card-head">
              <h2>Реквизиты, формула и наценка</h2>
              <Chip>{overview.currency} · {overview.settings.symbol}</Chip>
            </div>
            <div className="form-grid">
              <div className="field" style={{ gridColumn: '1 / -1' }}>
                <label className="field__label" htmlFor="billing-requisites">
                  Текст реквизитов для пополнения (виден пользователям)
                </label>
                <textarea
                  className="input"
                  id="billing-requisites"
                  rows={5}
                  maxLength={4000}
                  value={requisites}
                  onChange={(e) => setRequisites(e.target.value)}
                  placeholder="Например: СБП +7..., получатель ..., комментарий ..."
                />
              </div>
              <div className="field">
                <label className="field__label" htmlFor="billing-profile-share">
                  Доля профилей, %
                </label>
                <input className="input" id="billing-profile-share" type="number" step="0.01" min={0} max={100} value={profileShare} onChange={(e) => setProfileShare(e.target.value)} />
              </div>
              <div className="field">
                <label className="field__label" htmlFor="billing-server-share">
                  Доля серверов, %
                </label>
                <input className="input" id="billing-server-share" type="number" step="0.01" min={0} max={100} value={serverShare} onChange={(e) => setServerShare(e.target.value)} />
              </div>
              <div className="field">
                <label className="field__label" htmlFor="billing-traffic-share">
                  Доля трафика, %
                </label>
                <input className="input" id="billing-traffic-share" type="number" step="0.01" min={0} max={100} value={trafficShare} onChange={(e) => setTrafficShare(e.target.value)} />
              </div>
              <div className="field">
                <label className="field__label" htmlFor="billing-markup">
                  Наценка на расходы, %
                </label>
                <input className="input" id="billing-markup" type="number" step="0.01" min={0} max={1000} value={markup} onChange={(e) => setMarkup(e.target.value)} />
              </div>
            </div>
            <p className="muted small">
              Доли должны давать в сумме 100%. Изменения применятся к следующему расчёту 1-го числа; уже рассчитанный
              период не пересчитывается. Пользователи видят только примерное объяснение, без коэффициентов и стоимости
              серверов.
            </p>
            <div className="form-actions">
              <Btn variant="priority" icon="check" busy={action.busy} onClick={saveSettings}>
                Сохранить настройки
              </Btn>
            </div>
          </section>

          <section className="card">
            <div className="lk-card-head">
              <h2>Стоимость серверов</h2>
              <Chip>общие: {overview.monthly_cost_lmt} Ł / мес</Chip>
            </div>
            <div className="stack stack--sm">
              {overview.nodes.map((n) => {
                const revNode = nodeRevision.get(n.node_id);
                const draft = nodeDraft[n.node_id] ?? { cost: String(n.monthly_cost_lmt), exclusive: n.billing_exclusive };
                return (
                  <div key={n.node_id} className="row row--between row--wrap" style={{ gap: 10 }}>
                    <div>
                      <strong>{n.display_name}</strong> <span className="muted">({n.slug})</span>{' '}
                      {draft.exclusive && <Badge tone="info">вне общего пула расходов</Badge>}
                    </div>
                    <div className="row row--wrap" style={{ gap: 8, alignItems: 'center' }}>
                      <label className="inline-field">
                        <span>₽/Ł в месяц:</span>
                        <input
                          className="input"
                          style={{ width: 120 }}
                          type="number"
                          min={0}
                          step={1}
                          value={draft.cost}
                          onChange={(e) => setNodeDraft((prev) => ({ ...prev, [n.node_id]: { ...draft, cost: e.target.value } }))}
                        />
                      </label>
                      <label className="inline-field">
                        <input
                          type="checkbox"
                          checked={draft.exclusive}
                          onChange={(e) => setNodeDraft((prev) => ({ ...prev, [n.node_id]: { ...draft, exclusive: e.target.checked } }))}
                        />
                        <span>Не включать в общий пул</span>
                      </label>
                      <Btn size="sm" variant="secondary" icon="check" busy={action.busy} disabled={!revNode} onClick={() => saveNode(n.node_id)}>
                        Сохранить
                      </Btn>
                    </div>
                  </div>
                );
              })}
            </div>
          </section>

          <section className="card">
            <div className="lk-card-head">
              <h2>Полнота данных трафика</h2>
              <Chip>{overview.usage_nodes.length} узлов</Chip>
            </div>
            {overview.usage_nodes.length === 0 ? (
              <p className="muted">Опрос трафика ещё не выполнялся или включите billing.enabled в конфиге CP.</p>
            ) : (
              <div className="stack stack--sm">
                {overview.usage_nodes.map((s) => (
                  <div key={s.node_id} className="row row--between row--wrap">
                    <span>{nodes.find((n) => n.node_id === s.node_id)?.display_name ?? shortId(s.node_id)}</span>
                    <span className="small muted">
                      успех: {formatDateTime(s.last_success_at, 'нет')}
                      {s.last_error ? ` · ошибка: ${s.last_error}` : ''}
                    </span>
                  </div>
                ))}
              </div>
            )}
          </section>
        </div>
      )}

      {target && (
        <Sheet
          open
          onClose={() => setTarget(null)}
          title={`Баланс и тариф: ${target.login}`}
          eyebrow="Биллинг"
          subtitle={`Текущий баланс ${target.balance_lmt} Ł`}
          variant="center"
          wide
          footer={
            <Btn variant="secondary" onClick={() => setTarget(null)}>
              Закрыть
            </Btn>
          }
        >
          <div className="stack stack--md">
            <div className="field">
              <label className="field__label" htmlFor="billing-target-role">
                Тариф
              </label>
              <div className="row row--wrap" style={{ gap: 8 }}>
                <div style={{ flex: '1 1 180px' }}>
                  <Dropdown id="billing-target-role" value={targetRole} onValueChange={(value) => setTargetRole(value as typeof targetRole)}>
                    <option value="standard">Стандарт</option>
                    <option value="premium">Премиум</option>
                    <option value="exclusive">Эксклюзив (без списаний)</option>
                  </Dropdown>
                </div>
                <Btn size="sm" variant="secondary" busy={action.busy} onClick={saveRole}>
                  Сохранить тариф
                </Btn>
              </div>
            </div>

            <div className="field">
              <label className="field__label" htmlFor="billing-topup-amount">
                Пополнить баланс, Ł (1 Ł = 1 ₽)
              </label>
              <div className="row row--wrap" style={{ gap: 8 }}>
                <input
                  className="input"
                  id="billing-topup-amount"
                  type="number"
                  min={1}
                  step={1}
                  style={{ width: 140 }}
                  value={topupAmount}
                  onChange={(e) => setTopupAmount(e.target.value)}
                />
                <input
                  className="input"
                  type="text"
                  placeholder="Комментарий (необязательно)"
                  style={{ flex: '1 1 200px' }}
                  value={topupComment}
                  onChange={(e) => setTopupComment(e.target.value)}
                />
                <Btn size="sm" variant="priority" icon="check" busy={action.busy} onClick={submitTopup}>
                  Пополнить
                </Btn>
              </div>
            </div>

            <div className="field">
              <label className="field__label" htmlFor="billing-adjust-amount">
                Ручная корректировка баланса, Ł (можно минус)
              </label>
              <div className="row row--wrap" style={{ gap: 8 }}>
                <input
                  className="input"
                  id="billing-adjust-amount"
                  type="number"
                  step={1}
                  style={{ width: 140 }}
                  value={adjustAmount}
                  onChange={(e) => setAdjustAmount(e.target.value)}
                />
                <input
                  className="input"
                  type="text"
                  placeholder="Причина (обязательно)"
                  style={{ flex: '1 1 200px' }}
                  value={adjustComment}
                  onChange={(e) => setAdjustComment(e.target.value)}
                />
                <Btn size="sm" variant="secondary" busy={action.busy} onClick={submitAdjust}>
                  Скорректировать
                </Btn>
              </div>
            </div>
            <p className="muted small">
              Операции требуют подтверждения (step-up) и записываются в аудит. Отрицательный баланс разрешён; доступ
              автоматически не отключается.
            </p>
          </div>
        </Sheet>
      )}
    </AdminLayout>
  );
}
