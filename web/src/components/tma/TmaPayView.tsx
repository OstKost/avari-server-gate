import { useCallback, useEffect, useState } from 'react';
import type { MeResponse, MyBillingResponse } from '../../api/types';
import { useAuth } from '../../auth/AuthContext';
import { Badge, Btn, Icon, NoticeBox, showToast } from '../../ds/ui';
import { billingRoleLabel, billingTransactionTitle, formatTrafficBytes } from '../../lib/billing';
import { formatDateTime } from '../../lib/format';
import { ErrorBanner, Spinner } from '../ui';

export function TmaPayView({ user }: { user: MeResponse }) {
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
  const roleLabel = billingRoleLabel(data?.billing_role ?? (user.role === 'admin' ? 'admin' : 'standard'));
  const tariff = user.role === 'admin' ? 'Администратор' : roleLabel;

  const submitNotice = async () => {
    const value = Number(amount);
    if (!Number.isFinite(value) || value <= 0 || !Number.isInteger(value)) {
      showToast('Введите целую сумму в Ł', 'alert');
      return;
    }
    setSubmitting(true);
    setError(null);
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
      <section className="tma-view" data-view="pay" data-title="Оплата" aria-labelledby="tma-pay-title">
        <Spinner label="Загружаем баланс…" />
      </section>
    );
  }

  const symbol = data?.symbol ?? 'Ł';

  return (
    <section className="tma-view" data-view="pay" data-title="Оплата" aria-labelledby="tma-pay-title">
      <div className="tma-title-row">
        <div className="tma-title-row__text">
          <h1 id="tma-pay-title">Оплата</h1>
          <p>
            Баланс «Лимит» · тариф «{tariff}»
          </p>
        </div>
        {data && (
          <Badge
            tone={data.balance_lmt < 0 ? 'danger' : data.low_balance ? 'warning' : 'success'}
            dot
          >
            {data.balance_lmt < 0 ? 'Отрицательный баланс' : data.low_balance ? 'Пора пополнить' : 'Баланс в норме'}
          </Badge>
        )}
      </div>

      {error !== null && <ErrorBanner error={error} title="Не удалось загрузить данные биллинга:" />}

      {data && (
        <>
          <div className="gold-frame tma-pay-hero">
            <div className="gold-frame__inner tma-pay-hero__inner">
              <div className="tma-pay-hero__top">
                <div>
                  <span className="eyebrow">Текущий баланс</span>
                  <div className="tma-pay-amount">
                    <strong className="gold-text" data-testid="tma-billing-balance">
                      {data.balance_lmt}
                    </strong>
                    <span className="cur">{symbol}</span>
                  </div>
                  <p className="tma-pay-meta">
                    Валюта {data.currency}
                    {data.plan
                      ? ` · списание ${data.plan.daily_amount_lmt} ${symbol}/день`
                      : ' · месячный план ещё не сформирован'}
                  </p>
                </div>
                {data.plan && (
                  <Badge tone="warning" dot>
                    {data.plan.monthly_amount_lmt} {symbol}/мес
                  </Badge>
                )}
              </div>

              {data.low_balance && (
                <NoticeBox tone="warning" title="Пора пополнить баланс" icon="clock">
                  {data.balance_lmt <= 0
                    ? 'Баланс исчерпан или отрицательный. Пополните кошелёк — списание продолжает идти ежедневно.'
                    : `По прогнозу баланса хватит примерно на ${data.days_left ?? 'менее 7'} дн. Пополните кошелёк заранее.`}
                </NoticeBox>
              )}

              <div className="tma-pay-breakdown" aria-label="Из чего складывается расчёт">
                <div className="tma-bd-row">
                  <div className="tma-bd-row__head">
                    <span>Профили с трафиком за месяц</span>
                    <strong>{data.explanation.profiles_with_traffic} шт.</strong>
                  </div>
                </div>
                <div className="tma-bd-row">
                  <div className="tma-bd-row__head">
                    <span>Ваш трафик за месяц</span>
                    <strong>{formatTrafficBytes(data.explanation.traffic_bytes)}</strong>
                  </div>
                </div>
                {data.plan && (
                  <div className="tma-bd-row">
                    <div className="tma-bd-row__head">
                      <span>План на {data.plan.period}</span>
                      <strong>
                        {data.plan.monthly_amount_lmt} {symbol}
                      </strong>
                    </div>
                  </div>
                )}
                {data.estimate && (
                  <div className="tma-bd-row">
                    <div className="tma-bd-row__head">
                      <span>Оценка на месяц</span>
                      <strong>
                        ~{data.estimate.estimated_monthly_lmt} {symbol}
                      </strong>
                    </div>
                  </div>
                )}
              </div>

              <div className="tma-pay-actions">
                {activeNotice ? (
                  <NoticeBox tone="info" title="Сообщение о пополнении отправлено">
                    {activeNotice.amount_lmt} {symbol} · {formatDateTime(activeNotice.created_at)}. Администратор
                    проверит перевод и пополнит баланс.
                  </NoticeBox>
                ) : (
                  <>
                    <div className="field">
                      <label className="field__label" htmlFor="tma-billing-amount">
                        Сумма пополнения, {symbol}
                      </label>
                      <div className="tma-pay-field">
                        <input
                          className="input nums"
                          id="tma-billing-amount"
                          inputMode="numeric"
                          type="number"
                          min={1}
                          step={1}
                          placeholder="500"
                          value={amount}
                          onChange={(e) => setAmount(e.target.value)}
                        />
                        <span className="tma-pay-field__cur" aria-hidden="true">
                          {symbol}
                        </span>
                      </div>
                    </div>
                    <Btn
                      variant="priority"
                      icon="send"
                      busy={submitting}
                      disabled={!amount}
                      onClick={() => void submitNotice()}
                    >
                      Я пополнил
                    </Btn>
                  </>
                )}
              </div>
              <p className="tma-pay-note">
                Введите сумму перевода и нажмите «Я пополнил» — администратор увидит сообщение и подтвердит зачисление
                после проверки.
              </p>
            </div>
          </div>

          <div>
            <p className="tma-block-title">Реквизиты для пополнения</p>
            {data.requisites_text ? (
              <div className="tma-note">
                <Icon name="info" />
                <pre
                  data-testid="tma-billing-requisites"
                  style={{ whiteSpace: 'pre-wrap', fontFamily: 'inherit', margin: 0, lineHeight: 1.5 }}
                >
                  {data.requisites_text}
                </pre>
              </div>
            ) : (
              <div className="tma-note">
                <Icon name="info" />
                <div>Реквизиты пока не заполнены администратором.</div>
              </div>
            )}
          </div>

          <div>
            <p className="tma-block-title">
              История операций <span>{data.transactions.length} записей</span>
            </p>
            {data.transactions.length === 0 ? (
              <div className="tma-list" style={{ marginTop: 8 }}>
                <div className="empty">
                  <Icon name="wallet" />
                  <strong>Операций пока нет</strong>
                </div>
              </div>
            ) : (
              <div className="tma-list" style={{ marginTop: 8 }}>
                {data.transactions.map((tx) => (
                  <div className="tma-pay-row" key={tx.id}>
                    <div className="tma-pay-row__main">
                      <strong>{billingTransactionTitle(tx)}</strong>
                      <span>
                        {formatDateTime(tx.created_at)}
                        {tx.comment ? ` · ${tx.comment}` : ''}
                      </span>
                    </div>
                    <div className="tma-pay-row__trail">
                      <span className="tma-pay-row__amount">
                        {tx.amount_lmt > 0 ? '+' : ''}
                        {tx.amount_lmt} {symbol}
                      </span>
                    </div>
                  </div>
                ))}
              </div>
            )}
          </div>

          <div className="tma-note">
            <Icon name="info" />
            <div>
              <strong>{data.explanation.server_share_note}.</strong> {data.explanation.note}.
            </div>
          </div>
        </>
      )}
    </section>
  );
}
