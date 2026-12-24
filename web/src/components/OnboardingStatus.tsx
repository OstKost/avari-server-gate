import { useEffect, useState } from 'react';
import type { Api } from '../api/endpoints';
import { isApiError } from '../api/errors';
import type { MyRegistrationResponse } from '../api/types';
import { formatDateTime } from '../lib/format';
import { Badge, Button, ErrorBanner, Notice, Spinner } from './ui';

const BOOTSTRAP_REASON_TEXT: Record<string, string> = {
  NO_ELIGIBLE_NODE: 'нет подходящего здорового direct-узла с AWG (Mithlond не используется для обычных пользователей)',
  NODE_UNAVAILABLE: 'узлы временно недоступны',
  CASCADE_UNAVAILABLE: 'нет доступного узла',
  PROFILE_QUOTA_EXCEEDED: 'превышена квота профилей',
};

/**
 * Экран статуса заявки: polling `GET /v1/me/registration` до approved/rejected и
 * отслеживание bootstrap AWG Direct профиля (awaiting_node → provisioning → ready).
 */
export function OnboardingStatus({
  api,
  pollIntervalMs = 500,
  onOpenCabinet,
}: {
  api: Api;
  pollIntervalMs?: number;
  onOpenCabinet?: () => void;
}) {
  const [data, setData] = useState<MyRegistrationResponse | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [loading, setLoading] = useState(true);

  useEffect(() => {
    let cancelled = false;
    let timer: number | null = null;
    const tick = async () => {
      try {
        const res = await api.getMyRegistration();
        if (cancelled) return;
        setData(res);
        setError(null);
        setLoading(false);
        if (res.registration.status === 'rejected') return;
      } catch (err) {
        if (cancelled) return;
        setError(err);
        setLoading(false);
        if (isApiError(err) && (err.code === 'SESSION_EXPIRED' || err.status === 401)) return;
      }
      if (!cancelled) timer = window.setTimeout(() => void tick(), pollIntervalMs);
    };
    void tick();
    return () => {
      cancelled = true;
      if (timer !== null) window.clearTimeout(timer);
    };
  }, [api, pollIntervalMs]);

  if (loading && !data) {
    return (
      <div className="panel">
        <Spinner label="Проверяем статус заявки…" />
      </div>
    );
  }

  return (
    <div className="panel onboarding-status" data-testid="onboarding-status">
      {error !== null && <ErrorBanner error={error} title="Не удалось обновить статус:" />}
      {data && (
        <>
          <div className="status-head">
            <h2>Заявка на доступ</h2>
            {data.registration.status === 'pending' && <Badge tone="warning">на рассмотрении</Badge>}
            {data.registration.status === 'approved' && <Badge tone="success">одобрена</Badge>}
            {data.registration.status === 'rejected' && <Badge tone="danger">отклонена</Badge>}
          </div>

          {data.registration.status === 'pending' && (
            <div className="status-block">
              <p>
                <Spinner label="Ожидаем решение администратора…" />
              </p>
              <p className="muted">
                Доступ выдаётся только после ручного одобрения администратором. Страница автоматически опрашивает
                статус заявки.
              </p>
              <dl className="meta-grid">
                <div>
                  <dt>Логин</dt>
                  <dd>{data.registration.login}</dd>
                </div>
                <div>
                  <dt>Подана</dt>
                  <dd>{formatDateTime(data.registration.submitted_at)}</dd>
                </div>
                {data.registration.note && (
                  <div>
                    <dt>Комментарий</dt>
                    <dd>{data.registration.note}</dd>
                  </div>
                )}
                {data.registration.telegram_username && (
                  <div>
                    <dt>Telegram (контакт)</dt>
                    <dd>@{data.registration.telegram_username}</dd>
                  </div>
                )}
              </dl>
            </div>
          )}

          {data.registration.status === 'rejected' && (
            <div className="status-block">
              <Notice tone="error" title="Заявка отклонена">
                <p data-testid="rejection-reason">
                  <strong>Причина:</strong> {data.registration.reason || 'причина не указана'}
                </p>
                {data.registration.decided_at && (
                  <p className="muted small">Решение принято: {formatDateTime(data.registration.decided_at)}</p>
                )}
                <p className="muted small">
                  Если считаете решение ошибочным, свяжитесь с администратором. Повторная регистрация с тем же логином
                  недоступна.
                </p>
              </Notice>
            </div>
          )}

          {data.registration.status === 'approved' && (
            <div className="status-block">
              <Notice tone="success" title="Заявка одобрена">
                Аккаунт активирован. Bootstrap-профиль: AWG Direct.
              </Notice>
              <div className="bootstrap-box" data-bootstrap-status={data.bootstrap.status}>
                {data.bootstrap.status === 'awaiting_node' && (
                  <Notice tone="warning" title="Ожидает доступный узел">
                    <p>
                      Профиль AWG Direct пока не создан:{' '}
                      {data.bootstrap.reason
                        ? (BOOTSTRAP_REASON_TEXT[data.bootstrap.reason] ?? data.bootstrap.reason)
                        : 'нет доступного узла'}
                      . Частичных записей нет. Администратор может повторить создание, либо вы можете создать профиль
                      самостоятельно в кабинете.
                    </p>
                  </Notice>
                )}
                {data.bootstrap.status === 'provisioning' && (
                  <Notice tone="info" title="Создаём AWG Direct профиль…">
                    <p>
                      <Spinner
                        label={
                          data.bootstrap.node_display_name
                            ? `Узел ${data.bootstrap.node_display_name}${data.bootstrap.country ? ` (${data.bootstrap.country})` : ''}`
                            : 'Операция выполняется на узле'
                        }
                      />
                    </p>
                    <p className="muted small">Статус: provisioning → active. Секрет появится в кабинете после готовности.</p>
                  </Notice>
                )}
                {data.bootstrap.status === 'ready' && (
                  <Notice tone="success" title="AWG Direct профиль готов">
                    <p>
                      Профиль активен на узле{' '}
                      <strong>
                        {data.bootstrap.node_display_name ?? '—'}
                        {data.bootstrap.country ? ` (${data.bootstrap.country})` : ''}
                      </strong>
                      . Откройте кабинет, чтобы получить QR/файл .conf.
                    </p>
                  </Notice>
                )}
                {data.bootstrap.status === 'failed' && (
                  <Notice tone="error" title="Не удалось создать bootstrap-профиль">
                    <p>
                      Причина: {data.bootstrap.reason ?? 'неизвестна'}. Попросите администратора повторить создание или
                      создайте профиль вручную в кабинете.
                    </p>
                  </Notice>
                )}
              </div>
              {onOpenCabinet && (
                <div className="form-actions">
                  <Button onClick={onOpenCabinet}>Открыть кабинет</Button>
                </div>
              )}
            </div>
          )}
        </>
      )}
    </div>
  );
}
