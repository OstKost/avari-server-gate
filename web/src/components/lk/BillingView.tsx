import { useCallback, useEffect, useState } from 'react';
import type { BillingTransaction, MeResponse, MyBillingResponse } from '../../api/types';
import { useAuth } from '../../auth/AuthContext';
import { ErrorBanner, Spinner } from '../ui';
import { Badge, Btn, Chip, Icon, NoticeBox, showToast } from '../../ds/ui';
import { formatDateTime } from '../../lib/format';

const ROLE_LABELS: Record<string, string> = {
  standard: 'Стандарт',
  premium: 'Премиум',
  exclusive: 'Эксклюзив',
};

function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 Б';
  const units = ['Б', 'КиБ', 'МиБ', 'ГиБ', 'ТиБ'];
  let value = bytes;
  let i = 0;
  while (value >= 1024 && i < units.length - 1) {
    value /= 1024;
    i++;
  }
  return `${value >= 100 ? Math.round(value) : value.toFixed(1)} ${units[i]}`;
}

function transactionTitle(tx: BillingTransaction): string {
  if (tx.kind === 'topup') return 'Пополнение баланса';
  if (tx.kind === 'adjustment') return 'Корректировка баланса';
  return `Списание${tx.charge_date ? ` · ${tx.charge_date}` : ''}`;
}

export function BillingView({ user }: { user: MeResponse }) {
  const { api } = useAuth();
  const [data, setData] = useState<MyBillingResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<unknown>(null);
  const [amount, setAmount] = useState('');
  const [submitting, setSubmitting] = useState(false);

  const load = useCallback(async () => {
    setError(null);
    try {
      setData(await api.getMyBilling());
    } catch (err) {
      setError(err);
    } finally {
      setLoading(false);
    }
  }, [api]);

  useEffect(() => {
    void load();
  }, [load]);

  const activeNotice = data?.notices.find((n) => n.status === 'new') ?? null;
  const roleLabel = ROLE_LABELS[data?.billing_role ?? 'standard'] ?? user.role;

  const submitNotice = async () => {
    const value = Number(amount);
    if (!Number.isFinite(value) || value <= 0 || !Number.isInteger(value)) {
      showToast('Введите целую сумму в Ł', 'alert');
      return;
    }
    setSubmitting(true);
    try {
      await api.createMyBillingPaymentNotice({ amount_lmt: value });
      setAmount('');
      showToast('Сообщение администратору отправлено', 'check');
      await load();
    } catch (err) {
      setError(err);
    } finally {
      setSubmitting(false);
    }
  };

  if (loading && !data) {
    return (
      <section className="lk-view" data-view="billing" data-title="Оплата">
        <Spinner label="Загружаем баланс…" />
      </section>
    );
  }

  return (
    <section className="lk-view" data-view="billing" data-title="Оплата" aria-labelledby="lk-billing-title">
      <div className="lk-grid">
        <div className="lk-feed">
          <header className="lk-page-head">
            <div>
              <p className="eyebrow">Лимит · Ł · LMT</p>
              <h1 id="lk-billing-title">Баланс и оплата</h1>
              <p>
                Баланс в баллах «Лимит» (1 Ł = 1 ₽). Списание — ежедневное, пополнение вносит администратор после
                перевода по реквизитам.
              </p>
            </div>
            <div className="lk-page-head__actions">
              <Badge tone={data && data.balance_lmt < 0 ? 'danger' : data?.low_balance ? 'warning' : 'success'} dot>
                {ROLE_LABELS[data?.billing_role ?? 'standard'] ?? roleLabel}
              </Badge>
            </div>
          </header>

          {error !== null && <ErrorBanner error={error} title="Не удалось загрузить данные биллинга:" />}

          {data && (
            <>
              {data.low_balance && (
                <NoticeBox tone="warning" title="Пора пополнить баланс" icon="clock">
                  {data.balance_lmt <= 0
                    ? 'Баланс исчерпан или отрицательный. Пополните кошелёк — списание продолжает идти ежедневно.'
                    : `По прогнозу баланса хватит примерно на ${data.days_left ?? 'менее 7'} дн. Пополните кошелёк заранее.`}
                </NoticeBox>
              )}

              <div className="gold-frame lk-billing-hero">
                <div className="gold-frame__inner">
                  <div className="lk-billing-hero__top">
                    <div>
                      <span className="eyebrow">Текущий баланс</span>
                      <div className="lk-amount">
                        <strong className="gold-text" data-testid="billing-balance">
                          {data.balance_lmt}
                        </strong>
                        <span className="cur">{data.symbol}</span>
                      </div>
                      <p className="lk-billing-hero__meta">
                        Тариф «{roleLabel}» · валюта {data.currency}
                        {data.plan && ` · списание ${data.plan.daily_amount_lmt} ${data.symbol}/день`}
                      </p>
                    </div>
                    {data.plan && (
                      <Badge tone="info" dot>
                        План месяца {data.plan.monthly_amount_lmt} {data.symbol}
                      </Badge>
                    )}
                  </div>

                  {data.estimate && (
                    <NoticeBox icon="info" title="Ориентировочно с 1-го числа">
                      ~{data.estimate.estimated_monthly_lmt} {data.symbol} за месяц, около{' '}
                      {data.estimate.estimated_daily_lmt} {data.symbol} в день. Оценка предварительная и может измениться.
                    </NoticeBox>
                  )}

                  <div className="lk-billing-hero__actions" style={{ marginTop: 14 }}>
                    {activeNotice ? (
                      <NoticeBox tone="info" title="Сообщение о пополнении отправлено">
                        {activeNotice.amount_lmt} {data.symbol} · {formatDateTime(activeNotice.created_at)}. Администратор
                        проверит перевод и пополнит баланс.
                      </NoticeBox>
                    ) : (
                      <div className="row row--wrap" style={{ gap: 8, alignItems: 'flex-end' }}>
                        <div className="field" style={{ minWidth: 180 }}>
                          <label className="field__label" htmlFor="billing-notice-amount">
                            Сумма пополнения, {data.symbol}
                          </label>
                          <input
                            className="input nums"
                            id="billing-notice-amount"
                            inputMode="numeric"
                            type="number"
                            min={1}
                            step={1}
                            placeholder="500"
                            value={amount}
                            onChange={(e) => setAmount(e.target.value)}
                          />
                        </div>
                        <Btn variant="priority" icon="send" onClick={() => void submitNotice()} busy={submitting} disabled={!amount}>
                          Я пополнил
                        </Btn>
                      </div>
                    )}
                  </div>
                  <p className="lk-billing-hero__note">
                    Введите сумму перевода и нажмите «Я пополнил» — администратор увидит сообщение и подтвердит
                    зачисление после проверки.
                  </p>
                </div>
              </div>

              <section className="card" aria-labelledby="lk-requisites-title">
                <div className="lk-card-head">
                  <h2 id="lk-requisites-title">Реквизиты для пополнения</h2>
                  <Chip>перевод по телефону / СБП</Chip>
                </div>
                {data.requisites_text ? (
                  <pre
                    data-testid="billing-requisites"
                    style={{ whiteSpace: 'pre-wrap', fontFamily: 'inherit', margin: 0, lineHeight: 1.55 }}
                  >
                    {data.requisites_text}
                  </pre>
                ) : (
                  <p className="muted">Реквизиты пока не заполнены администратором.</p>
                )}
              </section>

              <section className="card" aria-labelledby="lk-history-title">
                <div className="lk-card-head">
                  <h2 id="lk-history-title">История операций</h2>
                  <Chip>{data.transactions.length} записей</Chip>
                </div>
                {data.transactions.length === 0 ? (
                  <p className="muted">Операций пока нет.</p>
                ) : (
                  <div className="lk-history">
                    {data.transactions.map((tx) => (
                      <div className="lk-history__row" key={tx.id}>
                        <div className="lk-history__main">
                          <span className="lk-history__icon" aria-hidden="true">
                            <Icon name={tx.kind === 'charge' ? 'clock' : 'send'} />
                          </span>
                          <div className="lk-history__text">
                            <strong>{transactionTitle(tx)}</strong>
                            <span>
                              {formatDateTime(tx.created_at)}
                              {tx.comment ? ` · ${tx.comment}` : ''}
                            </span>
                          </div>
                        </div>
                        <span className="lk-history__amount">
                          {tx.amount_lmt > 0 ? '+' : ''}
                          {tx.amount_lmt} {data.symbol}
                        </span>
                      </div>
                    ))}
                  </div>
                )}
              </section>
            </>
          )}
        </div>

        <aside className="lk-rail" aria-label="Из чего складывается расчёт">
          <section className="card">
            <h2 className="rail-title">Из чего складывается расчёт</h2>
            {data ? (
              <div className="lk-formula">
                <div className="lk-formula__row">
                  <span>Ваши профили с трафиком</span>
                  <strong>{data.explanation.profiles_with_traffic} шт.</strong>
                </div>
                <div className="lk-formula__row">
                  <span>Ваш трафик за месяц</span>
                  <strong>{formatBytes(data.explanation.traffic_bytes)}</strong>
                </div>
                <div className="lk-formula__row">
                  <span>Общие серверы</span>
                  <strong>распределяется на всех</strong>
                </div>
                <hr className="divider" />
                <p className="small muted" style={{ lineHeight: 1.5 }}>
                  {data.explanation.server_share_note}. {data.explanation.note}.
                </p>
              </div>
            ) : (
              <p className="muted">Нет данных.</p>
            )}
          </section>

          <section className="card">
            <h2 className="rail-title">Полезное</h2>
            <p className="small muted" style={{ lineHeight: 1.55 }}>
              Списание идёт небольшими частями каждый день. Если баланс станет отрицательным, доступ не отключается
              автоматически — администратор увидит ситуацию и свяжется с вами.
            </p>
          </section>
        </aside>
      </div>
    </section>
  );
}
