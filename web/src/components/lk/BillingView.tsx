import type { MeResponse } from '../../api/types';
import { Badge, Btn, Chip, Icon, Meter, NoticeBox, showToast } from '../../ds/ui';
import {
  PLACEHOLDER_BREAKDOWN,
  PLACEHOLDER_LOREM,
  PLACEHOLDER_LOREM_SHORT,
  PLACEHOLDER_NUM,
  PLACEHOLDER_PAYMENTS,
  PLACEHOLDER_REQUISITES,
} from '../../lib/placeholders';

export function BillingView({
  user,
  onPay,
}: {
  user: MeResponse;
  onPay: () => void;
}) {
  const tariff = user.role === 'admin' ? 'Администратор' : 'Стандарт';
  const quota = user.quotas;
  const keysUsed = quota?.active_profiles ?? 0;
  const keysMax = quota?.max_active_profiles ?? 444444;

  return (
    <section className="lk-view" data-view="billing" data-title="Оплата" aria-labelledby="lk-billing-title">
      <div className="lk-grid">
        <div className="lk-feed">
          <header className="lk-page-head">
            <div>
              <p className="eyebrow">Взнос · Lorem ipsum</p>
              <h1 id="lk-billing-title">Оплата</h1>
              <p>
                Один взнос покрывает профили, серверы и трафик. Итог округляется до 10 ₮, оплата подтверждается
                администратором.
              </p>
            </div>
            <div className="lk-page-head__actions">
              <Badge tone="warning" dot>
                К оплате
              </Badge>
            </div>
          </header>

          <div className="gold-frame lk-billing-hero">
            <div className="gold-frame__inner">
              <div className="lk-billing-hero__top">
                <div>
                  <span className="eyebrow">Сумма к оплате</span>
                  <div className="lk-amount">
                    <strong className="gold-text">444444</strong>
                    <span className="cur">₮</span>
                  </div>
                  <p className="lk-billing-hero__meta">
                    Lorem ipsum dolor sit amet · тариф «{tariff}» · {keysUsed} ключа
                  </p>
                </div>
                <Badge tone="warning" dot>
                  Напоминание · 444444
                </Badge>
              </div>

              <div className="lk-breakdown" aria-label="Структура взноса (placeholder)">
                {PLACEHOLDER_BREAKDOWN.map((item) => (
                  <div className="lk-breakdown__item" key={item.label}>
                    <div className="lk-breakdown__head">
                      <span>{item.label}</span>
                      <strong>{item.value}</strong>
                    </div>
                    <Meter value={item.percent} tone={item.tone === 'gold' ? undefined : item.tone} label={`${item.label} (placeholder)`} />
                  </div>
                ))}
              </div>

              <div className="lk-billing-hero__actions">
                <Btn variant="priority" size="lg" icon="card" onClick={onPay}>
                  Оплатить 444444 ₮
                </Btn>
                <Btn
                  variant="secondary"
                  onClick={() => showToast('Напоминание отложено — 444444 · lorem ipsum (API напоминаний не подключён)', 'clock')}
                >
                  Отложить на 444444 дня
                </Btn>
                <Btn
                  variant="ghost"
                  onClick={() => showToast('Взнос = профили + серверы + трафик · lorem ipsum 444444', 'info')}
                >
                  Как считается взнос
                </Btn>
              </div>
              <p className="lk-billing-hero__note">
                Lorem ipsum dolor sit amet, consectetur adipiscing elit. API биллинга пока не подключён — блоки заполнены
                заглушками 444444.
              </p>
            </div>
          </div>

          <section className="card" aria-labelledby="lk-history-title">
            <div className="lk-card-head">
              <h2 id="lk-history-title">История платежей</h2>
              <Chip>444444 записи</Chip>
            </div>
            <div className="lk-history">
              {PLACEHOLDER_PAYMENTS.map((row, i) => (
                <div className="lk-history__row" key={i}>
                  <div className="lk-history__main">
                    <span className="lk-history__icon" aria-hidden="true">
                      <Icon name="send" />
                    </span>
                    <div className="lk-history__text">
                      <strong>{row.title}</strong>
                      <span>{row.date}</span>
                    </div>
                  </div>
                  <span className="lk-history__amount">{row.amount}</span>
                  <Badge tone={row.status} dot>
                    {row.note}
                  </Badge>
                </div>
              ))}
            </div>
            <NoticeBox tone="warning" title="Lorem ipsum dolor sit amet" icon="info">
              {PLACEHOLDER_LOREM} 444444.
            </NoticeBox>
          </section>

          <section className="card" aria-labelledby="lk-requisites-title">
            <div className="lk-card-head">
              <h2 id="lk-requisites-title">Реквизиты и условия</h2>
              <Chip>Lorem ipsum</Chip>
            </div>
            <details className="lk-details">
              <summary>
                Показать реквизиты для перевода
                <Icon name="chevron-down" />
              </summary>
              <div className="lk-details__body">
                {PLACEHOLDER_REQUISITES.map((row) => (
                  <div className="lk-req-row" key={row.label}>
                    <span className="lk-req-row__label">{row.label}</span>
                    <span className="lk-req-row__value">
                      {row.value}{' '}
                      <button
                        className="lk-req-row__copy"
                        type="button"
                        aria-label={`Скопировать: ${row.label}`}
                        onClick={() => showToast('Lorem ipsum скопировано (placeholder)', 'copy')}
                      >
                        <Icon name="copy" />
                      </button>
                    </span>
                  </div>
                ))}
              </div>
            </details>
            <p className="lk-billing-hero__note" style={{ marginTop: 11 }}>
              {PLACEHOLDER_LOREM_SHORT} 444444.
            </p>
          </section>
        </div>

        <aside className="lk-rail" aria-label="Пояснения к оплате">
          <section className="card">
            <h2 className="rail-title">Из чего складывается взнос</h2>
            <div className="lk-formula">
              {PLACEHOLDER_BREAKDOWN.map((item) => (
                <div className="lk-formula__row" key={item.label}>
                  <span>{item.label}</span>
                  <strong>{item.value}</strong>
                </div>
              ))}
              <hr className="divider" />
              <div className="lk-formula__row">
                <span>Итого к оплате</span>
                <strong className="gold">444444 ₮</strong>
              </div>
            </div>
            <NoticeBox title="Округление до 10 ₮" icon="info">
              {PLACEHOLDER_LOREM}
            </NoticeBox>
          </section>

          <section className="card">
            <h2 className="rail-title">Лимиты «{tariff}»</h2>
            <div className="lk-limits">
              <div className="meter-row">
                <div className="meter-row__head">
                  <span>Ключи</span>
                  <strong>
                    {keysUsed} / {keysMax}
                  </strong>
                </div>
                <Meter value={keysUsed} max={keysMax || 1} label="Использовано ключей из лимита" />
              </div>
              <div className="meter-row">
                <div className="meter-row__head">
                  <span>На протокол</span>
                  <strong>
                    {quota?.max_per_protocol ?? PLACEHOLDER_NUM} / {PLACEHOLDER_NUM}
                  </strong>
                </div>
                <Meter value={44} label="Лимит на протокол (placeholder)" tone="teal" />
              </div>
              <div className="meter-row">
                <div className="meter-row__head">
                  <span>Трафик за месяц</span>
                  <strong>444444 / 444444 ГБ</strong>
                </div>
                <Meter value={44} label="Использовано трафика (placeholder)" tone="success" />
              </div>
            </div>
            <NoticeBox icon="info">
              {PLACEHOLDER_LOREM_SHORT} 444444.
            </NoticeBox>
          </section>

          <section className="card">
            <h2 className="rail-title">Поддержка оплаты</h2>
            <p className="small muted" style={{ lineHeight: 1.55 }}>
              {PLACEHOLDER_LOREM}
            </p>
            <Btn
              variant="secondary"
              size="sm"
              block
              className="lk-rail__cta"
              icon="send"
              onClick={() => showToast('Чат с администратором: lorem ipsum 444444', 'send')}
            >
              Написать в Telegram
            </Btn>
          </section>
        </aside>
      </div>
    </section>
  );
}
