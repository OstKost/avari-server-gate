import { AwgReimportNotice } from './AwgReimportNotice';
import { useEffect, useRef, useState } from 'react';
import type { AvailabilityResponse, Profile, SecretResponse } from '../../api/types';
import { downloadText } from '../../lib/download';
import { secretDownloadExtension } from '../../lib/format';
import { qrSvgDataUrl } from '../../lib/qr';
import { Badge, Btn, Chip, ErrorBanner, Icon, NoticeBox, Sheet, copyToClipboard } from '../../ds/ui';
import { PROTO_LABEL, profileTechnicalName } from './names';
import { activeExitFor, cascadeEntryFor } from './usePortal';
import { profileCascadeModeLabel } from '../../lib/cascadeMode';

export { profileTechnicalName };

const FORMAT_LABELS: Record<SecretResponse['format'], string> = {
  awg_conf: 'AmneziaWG .conf',
  hysteria2_uri: 'Hysteria 2 URI',
  hysteria2_yaml: 'Hysteria 2 YAML',
  mieru_json: 'Mieru JSON',
};

const FORMAT_SHORT: Record<SecretResponse['format'], string> = {
  awg_conf: 'AWG .conf',
  hysteria2_uri: 'Hy2 .uri',
  hysteria2_yaml: 'Hy2 .yaml',
  mieru_json: 'Mieru .json',
};

export function SecretSheet({
  profile,
  secret,
  cacheControl,
  availability,
  onClose,
  variant = 'center',
}: {
  profile: Profile;
  secret: SecretResponse;
  cacheControl: string | null;
  availability?: AvailabilityResponse | null;
  onClose: () => void;
  variant?: 'center' | 'bottom';
}) {
  const [qrDataUrl, setQrDataUrl] = useState<string | null>(null);
  const [qrError, setQrError] = useState<unknown>(null);
  const [copied, setCopied] = useState(false);
  const copyTimerRef = useRef<number | null>(null);
  const [actionError, setActionError] = useState<unknown>(null);
  const extension = secretDownloadExtension(secret.format);
  const techName = profileTechnicalName(profile);
  const supportsLink = secret.format === 'hysteria2_uri';
  const isHttpsLink = /^https?:\/\//i.test(secret.payload);
  const linkAvailable = supportsLink && isHttpsLink;
  const activeExit = activeExitFor(availability ?? null, profile);
  const entryName = profile.route === 'cascade' ? cascadeEntryFor(availability ?? null, profile.protocol) : null;
  const modeLabel = profileCascadeModeLabel(profile);

  useEffect(() => {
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
  }, [secret.payload]);

  const handleDownload = () => {
    downloadText(`${techName}.${extension}`, secret.payload, secret.content_type, { forceDownload: true });
  };

  const handleDownloadQr = () => {
    if (!qrDataUrl) return;
    const comma = qrDataUrl.indexOf(',');
    const svg = comma >= 0 ? decodeURIComponent(qrDataUrl.slice(comma + 1)) : '';
    downloadText(`${techName}-qr.svg`, svg, 'image/svg+xml');
  };

  useEffect(() => () => {
    if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
  }, []);

  const handleCopyFooter = async () => {
    setActionError(null);
    try {
      if (!navigator.clipboard?.writeText) throw new Error('Буфер обмена недоступен');
      await navigator.clipboard.writeText(secret.payload);
      setCopied(true);
      if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
      copyTimerRef.current = window.setTimeout(() => setCopied(false), 2000);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : String(err));
    }
  };

  const handleCopyPayload = async () => {
    setActionError(null);
    try {
      if (!navigator.clipboard?.writeText) throw new Error('Буфер обмена недоступен');
      await navigator.clipboard.writeText(secret.payload);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 2000);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : String(err));
    }
  };

  return (
    <Sheet
      open
      onClose={onClose}
      title="QR и секрет профиля"
      eyebrow={`Подключение · ${profile.label || 'Профиль'}`}
      subtitle={techName}
      variant={variant}
      wide
      className={variant === 'center' ? undefined : 'lk-config-sheet'}
      footer={
        <>
          <Btn variant="ghost" onClick={onClose}>
            Скрыть секрет
          </Btn>
          <Btn variant="secondary" onClick={() => void handleCopyFooter()}>
            {copied ? 'Скопировано' : 'Копировать'}
          </Btn>
          <Btn variant="secondary" onClick={handleDownloadQr} disabled={!qrDataUrl}>
            Скачать QR (SVG)
          </Btn>
          <Btn variant="primary" onClick={handleDownload}>
            <Icon name="download" className="icon--sm" />
            Скачать .{extension}
          </Btn>
        </>
      }
    >
      <div className="lk-config-grid">
        <div className="lk-qr">
          {qrDataUrl ? (
            <img src={qrDataUrl} alt="QR-код профиля" width={220} height={220} />
          ) : qrError ? (
            <ErrorBanner error="Не удалось построить QR-код" />
          ) : (
            <div className="qr-placeholder" aria-label="Построение QR-кода">
              …
            </div>
          )}
          <div className="lk-qr__caption">{FORMAT_LABELS[secret.format]}</div>
          <div className="secret-badges">
            <Badge tone="info">{FORMAT_SHORT[secret.format]}</Badge>
            <Badge tone="success">{cacheControl ?? 'no-store'}</Badge>
          </div>
        </div>
        <div className="lk-config-info">
          <div>
            <div className="lk-config-title">{profile.label || 'Профиль'}</div>
            <div className="lk-config-sub mono">{techName}</div>
          </div>
          <AwgReimportNotice profiles={[profile]} />
          <div className="lk-meta-grid">
            <div className="lk-meta-item">
              <small>Протокол</small>
              <strong>{PROTO_LABEL[profile.protocol]}</strong>
            </div>
            <div className="lk-meta-item">
              <small>Маршрут</small>
              <strong>{profile.route === 'cascade' ? 'Каскад' : 'Прямой'}</strong>
            </div>
            {modeLabel && (
              <div className="lk-meta-item">
                <small>Режим каскада</small>
                <strong>{modeLabel}</strong>
              </div>
            )}
            <div className="lk-meta-item">
              <small>Узел</small>
              <strong>{profile.node.display_name}</strong>
            </div>
            <div className="lk-meta-item">
              <small>Страна</small>
              <strong>{profile.country}</strong>
            </div>
            {profile.route === 'cascade' && (
              <>
                <div className="lk-meta-item">
                  <small>Entry</small>
                  <strong>{entryName ?? '—'}</strong>
                </div>
                <div className="lk-meta-item">
                  <small>Exit</small>
                  <strong>{activeExit ? `${activeExit.display_name} · ${activeExit.country}` : '—'}</strong>
                </div>
              </>
            )}
          </div>
          <div className="secret-row">
            <code id="secret-config-uri">{secret.payload.slice(0, 140)}{secret.payload.length > 140 ? '…' : ''}</code>
            <button
              className="btn btn--icon btn--sm"
              type="button"
              onClick={() => void handleCopyPayload()}
              aria-label="Скопировать конфигурацию"
            >
              <Icon name="copy" className="icon--sm" />
            </button>
          </div>
          <pre className="secret-payload" data-testid="secret-payload" aria-label="Содержимое профиля">
            {secret.payload}
          </pre>
          <div className="lk-config-actions">
            <Btn
              variant="secondary"
              size="sm"
              onClick={() => void copyToClipboard(secret.payload, 'Конфигурация скопирована')}
            >
              <Icon name="copy" className="icon--sm" />
              Копировать конфиг
            </Btn>
            {supportsLink ? (
              <Btn
                variant="secondary"
                size="sm"
                disabled={!linkAvailable}
                onClick={() => void copyToClipboard(secret.payload, 'Ссылка скопирована')}
              >
                <Icon name="copy" className="icon--sm" />
                Копировать ссылку
              </Btn>
            ) : (
              <Chip>Ссылка не предусмотрена</Chip>
            )}
          </div>
          <p className="field__hint">
            {supportsLink
              ? linkAvailable
                ? 'Ссылка hy2:// — это тот же payload, что и файл .uri.'
                : 'В ответе нет hy2://-ссылки — используйте файл .uri и QR.'
              : `Для ${PROTO_LABEL[profile.protocol]} ссылка не предусмотрена — используйте файл .${extension} или QR.`}
          </p>
          {copied && <Badge tone="success">Скопировано</Badge>}
          {actionError !== null && <ErrorBanner error={actionError} />}
          <NoticeBox tone="gold" title="Секрет показывается по запросу" icon="shield-check">
            Получен через <code>POST /v1/profiles/{profile.profile_id}/secret</code> с заголовком{' '}
            <code>Cache-Control: no-store</code>. Не сохраняется в localStorage/sessionStorage, URL и логи. Очищается при
            закрытии окна.
          </NoticeBox>
        </div>
      </div>
    </Sheet>
  );
}
