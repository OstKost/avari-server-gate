import { useEffect, useState } from 'react';
import type { Api } from '../api/endpoints';
import { isApiError } from '../api/errors';
import type { MyRegistrationResponse, SecretResponse } from '../api/types';
import { downloadText } from '../lib/download';
import { formatDateTime, secretDownloadExtension } from '../lib/format';
import { qrSvgDataUrl } from '../lib/qr';
import { buildAwgVpnUri } from '../lib/vpnUri';
import { buildProfileName, guessDevice, sanitizeAwgImportBaseName } from './portal/names';
import { Badge, Button, ErrorBanner, FileIcon, Notice, Spinner } from './ui';

const BOOTSTRAP_REASON_TEXT: Record<string, string> = {
  NO_ELIGIBLE_NODE: 'нет подходящего здорового direct-узла с AWG (Mithlond не используется для обычных пользователей)',
  NODE_UNAVAILABLE: 'узлы временно недоступны',
  CASCADE_UNAVAILABLE: 'нет доступного узла',
  PROFILE_QUOTA_EXCEEDED: 'превышена квота профилей',
};

function localErrorMessage(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}

/**
 * Экран статуса заявки: polling `GET /v1/me/registration` до approved/rejected и
 * отслеживание bootstrap AWG Direct профиля (awaiting_node → provisioning → ready).
 * Polling останавливается после rejected и после approved+ready, чтобы не
 * нагружать Control Plane, пока пользователь изучает готовый профиль.
 * При готовности bootstrap сразу запрашивает секрет владельца через
 * `POST /v1/profiles/{id}/secret` и показывает QR, скачивание .conf и ссылку vpn://.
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

  const [secret, setSecret] = useState<SecretResponse | null>(null);
  const [secretBusy, setSecretBusy] = useState(false);
  const [secretError, setSecretError] = useState<unknown>(null);
  const [secretRetryNonce, setSecretRetryNonce] = useState(0);
  const [secretRetryLeft, setSecretRetryLeft] = useState(0);
  const [qrDataUrl, setQrDataUrl] = useState<string | null>(null);
  const [qrError, setQrError] = useState<unknown>(null);
  const [vpnUri, setVpnUri] = useState<string | null>(null);
  const [vpnUriError, setVpnUriError] = useState<unknown>(null);
  const [linkCopied, setLinkCopied] = useState(false);
  const [copyError, setCopyError] = useState<unknown>(null);

  const readyProfileId =
    data?.registration.status === 'approved' && data.bootstrap.status === 'ready'
      ? data.bootstrap.profile_id
      : null;
  const vpnDescription = data?.bootstrap.node_display_name
    ? `Avari · ${data.bootstrap.node_display_name}${data.bootstrap.country ? ` (${data.bootstrap.country})` : ''}`
    : 'Avari VPN';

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
        if (
          res.registration.status === 'rejected' ||
          (res.registration.status === 'approved' && res.bootstrap.status === 'ready')
        ) {
          return;
        }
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

  useEffect(() => {
    if (secretRetryLeft <= 0) return;
    const timer = window.setTimeout(() => setSecretRetryLeft((value) => Math.max(0, value - 1)), 1000);
    return () => window.clearTimeout(timer);
  }, [secretRetryLeft]);

  // Секрет запрашивается один раз при переходе bootstrap в ready (или по кнопке
  // «Повторить») и живёт только в состоянии компонента до ухода/размонтирования.
  useEffect(() => {
    let cancelled = false;
    setSecret(null);
    setSecretError(null);
    setQrDataUrl(null);
    setQrError(null);
    setVpnUri(null);
    setVpnUriError(null);
    setCopyError(null);
    setLinkCopied(false);
    if (!readyProfileId) {
      setSecretBusy(false);
      return;
    }
    setSecretBusy(true);
    void api
      .getProfileSecret(readyProfileId)
      .then((response) => {
        if (cancelled) return;
        setSecret(response.data);
        setSecretError(null);
      })
      .catch((err: unknown) => {
        if (cancelled) return;
        setSecretError(err);
        if (isApiError(err) && err.code === 'RATE_LIMITED' && err.retryAfter) {
          setSecretRetryLeft(err.retryAfter);
        }
      })
      .finally(() => {
        if (!cancelled) setSecretBusy(false);
      });
    return () => {
      cancelled = true;
    };
  }, [api, readyProfileId, secretRetryNonce]);

  useEffect(() => {
    if (!secret) return;
    let cancelled = false;
    setQrDataUrl(null);
    setQrError(null);
    void qrSvgDataUrl(secret.payload)
      .then((url) => {
        if (!cancelled) setQrDataUrl(url);
      })
      .catch((err: unknown) => {
        if (!cancelled) setQrError(err);
      });
    return () => {
      cancelled = true;
    };
  }, [secret]);

  useEffect(() => {
    if (!secret) return;
    if (secret.format !== 'awg_conf') {
      setVpnUri(null);
      setVpnUriError(new Error('Ссылка vpn:// формируется только для AWG .conf'));
      return;
    }
    let cancelled = false;
    setVpnUri(null);
    setVpnUriError(null);
    void buildAwgVpnUri(secret.payload, vpnDescription)
      .then((uri) => {
        if (!cancelled) setVpnUri(uri);
      })
      .catch((err: unknown) => {
        if (!cancelled) setVpnUriError(err);
      });
    return () => {
      cancelled = true;
    };
  }, [secret, vpnDescription]);

  const handleDownload = () => {
    if (!secret || !data) return;
    const extension = secretDownloadExtension(secret.format);
    const rawBaseName =
      data.bootstrap.technical_name ||
      buildProfileName({
        serverName: data.bootstrap.node_display_name ?? 'Node',
        country: data.bootstrap.country ?? undefined,
        protocol: data.bootstrap.protocol,
        route: data.bootstrap.route,
        device: guessDevice(null),
      });
    const baseName = secret.format === 'awg_conf' ? sanitizeAwgImportBaseName(rawBaseName) : rawBaseName;
    downloadText(`${baseName}.${extension}`, secret.payload, secret.content_type, { forceDownload: true });
  };

  const handleCopyLink = async () => {
    if (!vpnUri) return;
    setCopyError(null);
    try {
      if (!navigator.clipboard?.writeText) throw new Error('Буфер обмена недоступен');
      await navigator.clipboard.writeText(vpnUri);
      setLinkCopied(true);
      window.setTimeout(() => setLinkCopied(false), 2000);
    } catch (err) {
      setCopyError(err);
    }
  };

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
                      .
                    </p>
                    <div className="onboarding-secret" data-testid="onboarding-secret">
                      {secretBusy && !secret && <Spinner label="Получаем QR, .conf и ссылку подключения…" />}
                      {secretError !== null && !secret && (
                        <div className="inline-error">
                          <ErrorBanner error={secretError} title="Не удалось получить профиль:" />
                          <div className="form-actions">
                            <Button
                              size="sm"
                              variant="secondary"
                              onClick={() => setSecretRetryNonce((value) => value + 1)}
                              disabled={secretRetryLeft > 0}
                              busy={secretBusy}
                            >
                              Повторить
                            </Button>
                            {secretRetryLeft > 0 && (
                              <span className="muted small">Повторить можно через {secretRetryLeft} с.</span>
                            )}
                          </div>
                        </div>
                      )}
                      {secret && (
                        <div className="onboarding-secret-grid">
                          <div className="secret-qr-col">
                            {qrDataUrl ? (
                              <img src={qrDataUrl} alt="QR-код профиля" className="qr-image" width={360} height={360} />
                            ) : qrError !== null ? (
                              <ErrorBanner error="Не удалось построить QR-код" />
                            ) : (
                              <div className="qr-placeholder" aria-label="Построение QR-кода">
                                …
                              </div>
                            )}
                          </div>
                          <div className="onboarding-secret-info">
                            <Notice tone="warning" title="Секрет только в памяти">
                              <p className="small">
                                Получен через <code>POST /v1/profiles/{data.bootstrap.profile_id}/secret</code> с{' '}
                                <code>Cache-Control: no-store</code>. Не сохраняется в браузере и очищается при уходе со
                                страницы.
                              </p>
                            </Notice>
                            <div className="secret-actions">
                              <Button onClick={handleDownload}>
                                <FileIcon />
                                Скачать .{secretDownloadExtension(secret.format)}
                              </Button>
                              {secret.format === 'awg_conf' && !vpnUri && vpnUriError === null && (
                                <Spinner label="Готовим ссылку vpn://…" />
                              )}
                            </div>
                            {vpnUri && (
                              <div className="vpn-link-box" data-testid="vpn-link-box">
                                <span className="muted small">Ссылка для подключения в Amnezia:</span>
                                <div className="vpn-link-row">
                                  <a
                                    href={vpnUri}
                                    className="vpn-link"
                                    data-testid="vpn-uri-link"
                                    title="Открыть ссылку vpn:// в приложении Amnezia"
                                  >
                                    Открыть в Amnezia (vpn://)
                                  </a>
                                  <Button variant="ghost" size="sm" onClick={() => void handleCopyLink()}>
                                    {linkCopied ? 'Ссылка скопирована' : 'Копировать ссылку'}
                                  </Button>
                                </div>
                              </div>
                            )}
                            {vpnUriError !== null && (
                              <p className="muted small" data-testid="vpn-uri-error">
                                Ссылка vpn:// недоступна: {localErrorMessage(vpnUriError)}
                              </p>
                            )}
                            {copyError !== null && <ErrorBanner error={localErrorMessage(copyError)} />}
                          </div>
                        </div>
                      )}
                    </div>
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
