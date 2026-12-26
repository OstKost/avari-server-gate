import { useEffect, type ButtonHTMLAttributes, type ComponentProps, type ReactNode } from 'react';
import { errorMessage } from '../api/errors';
import { STATUS_LABELS, type ProfileStatus } from '../api/types';
import {
  Badge as DsBadge,
  Btn,
  EmptyState as DsEmptyState,
  ErrorBanner as DsErrorBanner,
  Icon,
  NoticeBox,
  Sheet,
  Spinner as DsSpinner,
  type Tone,
} from '../ds/ui';

export function FileIcon({ size = 16 }: { size?: number }) {
  return <Icon name="file" className="icon--sm" style={{ width: size, height: size }} />;
}

export function Spinner({ label = 'Загрузка…' }: { label?: string }) {
  return <DsSpinner label={label} />;
}

export function ErrorBanner({ error, title }: { error: unknown; title?: string }) {
  if (!error) return null;
  const message = typeof error === 'string' ? error : errorMessage(error);
  const apiErr = error as { code?: string; retryAfter?: number; requestId?: string };
  const code = typeof apiErr?.code === 'string' ? apiErr.code : undefined;
  const retryAfter = typeof apiErr?.retryAfter === 'number' ? apiErr.retryAfter : undefined;
  const requestId = typeof apiErr?.requestId === 'string' ? apiErr.requestId : undefined;
  return (
    <div className="notice notice--danger" role="alert" data-error-code={code}>
      <span className="ui-alert-mark" aria-hidden="true">
        !
      </span>
      <div>
        {title && <strong>{title}</strong>}
        <span>{message}</span>
        {retryAfter !== undefined && <span> Retry-After: {retryAfter} с.</span>}
        {requestId && <span className="mono small"> request_id: {requestId}</span>}
      </div>
    </div>
  );
}

export function Notice({
  tone = 'info',
  title,
  children,
}: {
  tone?: 'info' | 'warning' | 'success' | 'error';
  title?: string;
  children?: ReactNode;
}) {
  const mapped = tone === 'error' ? 'danger' : tone;
  return (
    <NoticeBox tone={mapped} title={title}>
      {children}
    </NoticeBox>
  );
}

type BadgeTone = 'neutral' | 'success' | 'warning' | 'danger' | 'info' | 'muted';

function mapTone(tone: BadgeTone): Tone {
  return tone === 'muted' ? 'neutral' : tone;
}

export function Badge({ tone = 'neutral', children, title }: { tone?: BadgeTone; children: ReactNode; title?: string }) {
  return (
    <DsBadge tone={mapTone(tone)} title={title}>
      {children}
    </DsBadge>
  );
}

const STATUS_TONES: Record<ProfileStatus, BadgeTone> = {
  provisioning: 'info',
  active: 'success',
  unavailable: 'danger',
  rotation_pending: 'warning',
  revocation_pending: 'warning',
  revoked: 'muted',
  failed: 'danger',
};

export function StatusBadge({ status }: { status: ProfileStatus }) {
  return (
    <DsBadge tone={mapTone(STATUS_TONES[status])}>
      <span data-status={status}>{STATUS_LABELS[status]}</span>
    </DsBadge>
  );
}

export function Button({
  variant = 'primary',
  size = 'md',
  busy,
  icon,
  children,
  disabled,
  ...rest
}: ButtonHTMLAttributes<HTMLButtonElement> & {
  variant?: 'primary' | 'secondary' | 'ghost' | 'danger';
  size?: 'sm' | 'md';
  busy?: boolean;
  icon?: ComponentProps<typeof Btn>['icon'];
}) {
  return (
    <Btn
      variant={variant}
      size={size === 'sm' ? 'sm' : undefined}
      busy={busy}
      icon={icon}
      disabled={disabled}
      {...rest}
    >
      {children}
    </Btn>
  );
}

export function Field({
  label,
  hint,
  error,
  children,
  htmlFor,
}: {
  label: string;
  hint?: ReactNode;
  error?: string;
  children: ReactNode;
  htmlFor?: string;
}) {
  return (
    <div className="field">
      <label className="field__label" htmlFor={htmlFor}>
        {label}
      </label>
      {children}
      {hint && <small className="field__hint">{hint}</small>}
      {error && (
        <span className="field__error" role="alert">
          {error}
        </span>
      )}
    </div>
  );
}

export function Modal({
  title,
  onClose,
  children,
  footer,
  wide,
}: {
  title: string;
  onClose: () => void;
  children: ReactNode;
  footer?: ReactNode;
  wide?: boolean;
}) {
  useEffect(() => {
    // Закрытие по Escape обрабатывает Sheet; хук оставлен для совместимости.
  }, []);
  return (
    <Sheet open title={title} onClose={onClose} variant="center" wide={wide} footer={footer}>
      {children}
    </Sheet>
  );
}

export function ConfirmDialog({
  title,
  children,
  confirmLabel = 'Подтвердить',
  cancelLabel = 'Отмена',
  danger,
  busy,
  confirmDisabled,
  onConfirm,
  onClose,
}: {
  title: string;
  children?: ReactNode;
  confirmLabel?: string;
  cancelLabel?: string;
  danger?: boolean;
  busy?: boolean;
  confirmDisabled?: boolean;
  onConfirm: () => void;
  onClose: () => void;
}) {
  return (
    <Modal
      title={title}
      onClose={onClose}
      footer={
        <>
          <Button variant="secondary" onClick={onClose} disabled={busy}>
            {cancelLabel}
          </Button>
          <Button variant={danger ? 'danger' : 'primary'} onClick={onConfirm} busy={busy} disabled={confirmDisabled}>
            {confirmLabel}
          </Button>
        </>
      }
    >
      <div className="confirm-body">{children}</div>
    </Modal>
  );
}

export function EmptyState({ children }: { children: ReactNode }) {
  return <DsEmptyState>{children}</DsEmptyState>;
}

export { DsErrorBanner };
