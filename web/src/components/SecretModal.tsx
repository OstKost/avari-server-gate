import { useEffect, useState } from 'react';
import type { Profile, SecretResponse } from '../api/types';
import { downloadText } from '../lib/download';
import { secretDownloadExtension } from '../lib/format';
import { qrSvgDataUrl } from '../lib/qr';
import { profileDownloadBaseName } from './portal/names';
import { profileCascadeModeLabel } from '../lib/cascadeMode';
import { Badge, Button, ErrorBanner, Modal, Notice } from './ui';
import { FORMAT_LABELS } from '../generated/protocols';

/**
 * Модалка секрета профиля. Payload живёт только в памяти React и очищается при закрытии
 * (родитель сбрасывает состояние). QR строится локально self-hosted библиотекой.
 */
export function SecretModal({
  profile,
  secret,
  cacheControl,
  onClose,
}: {
  profile: Profile;
  secret: SecretResponse;
  cacheControl: string | null;
  onClose: () => void;
}) {
  const [qrDataUrl, setQrDataUrl] = useState<string | null>(null);
  const [qrError, setQrError] = useState<unknown>(null);
  const [copied, setCopied] = useState(false);
  const [actionError, setActionError] = useState<unknown>(null);
  const extension = secretDownloadExtension(secret.format);
  const baseName = profileDownloadBaseName(profile);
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
    downloadText(`${baseName}.${extension}`, secret.payload, secret.content_type, { forceDownload: true });
  };

  const handleDownloadQr = () => {
    if (!qrDataUrl) return;
    const comma = qrDataUrl.indexOf(',');
    const svg = comma >= 0 ? decodeURIComponent(qrDataUrl.slice(comma + 1)) : '';
    downloadText(`${baseName}-qr.svg`, svg, 'image/svg+xml');
  };

  const handleCopy = async () => {
    setActionError(null);
    try {
      if (navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(secret.payload);
        setCopied(true);
        setTimeout(() => setCopied(false), 2000);
      } else {
        throw new Error('Буфер обмена недоступен');
      }
    } catch (err) {
      setActionError(err instanceof Error ? err.message : String(err));
    }
  };

  return (
    <Modal
      title="QR и секрет профиля"
      onClose={onClose}
      wide
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            Скрыть секрет
          </Button>
          <div className="modal-actions-right">
            <Button variant="ghost" onClick={() => void handleCopy()}>
              {copied ? 'Скопировано' : 'Копировать'}
            </Button>
            <Button variant="ghost" onClick={handleDownloadQr} disabled={!qrDataUrl}>
              Скачать QR (SVG)
            </Button>
            <Button onClick={handleDownload}>Скачать .{extension}</Button>
          </div>
        </>
      }
    >
      <div className="secret-grid">
        <div className="secret-qr-col">
          {qrDataUrl ? (
            <img src={qrDataUrl} alt="QR-код профиля" className="qr-image" width={360} height={360} />
          ) : qrError ? (
            <ErrorBanner error="Не удалось построить QR-код" />
          ) : (
            <div className="qr-placeholder" aria-label="Построение QR-кода">
              …
            </div>
          )}
          <div className="secret-badges">
            <Badge tone="info">{FORMAT_LABELS[secret.format]}</Badge>
            <Badge tone="success">{cacheControl ?? 'no-store'}</Badge>
          </div>
        </div>
        <div className="secret-info-col">
          <h3>{profile.label || 'Профиль'}</h3>
          <p className="muted">
            {profile.node.display_name} · {profile.country} · {profile.protocol.toUpperCase()} · {profile.route}
            {modeLabel ? ` · режим ${modeLabel.toLowerCase()}` : ''}
          </p>
          <Notice tone="warning" title="Секрет только в памяти">
            Получен через <code>POST /v1/profiles/{profile.profile_id}/secret</code> с заголовком{' '}
            <code>Cache-Control: no-store</code>. Не сохраняется в localStorage/sessionStorage, URL и логи. Будет
            очищен при закрытии окна.
          </Notice>
          <pre className="secret-payload" data-testid="secret-payload" aria-label="Содержимое профиля">
            {secret.payload}
          </pre>
          {actionError !== null && <ErrorBanner error={actionError} />}
          <p className="muted small">
            Файл: <code>{baseName}.{extension}</code>
          </p>
          {secret.format === 'awg_conf' && (
            <p className="muted small" data-testid="awg-import-name-hint">
              Для AmneziaWG имя до <code>.conf</code> — 1–15 символов <code>A–Z a–z 0–9 _ = + . -</code>. Если
              браузер добавил <code>(1)</code> или пробел, переименуйте файл.
            </p>
          )}
        </div>
      </div>
    </Modal>
  );
}
