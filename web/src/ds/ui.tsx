import {
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type ButtonHTMLAttributes,
  type CSSProperties,
  type ReactNode,
} from 'react';
import { createPortal } from 'react-dom';
import { ICONS } from './icons';
import {
  bindIconMotion,
  buildAnimatedIconMarkup,
  isIconHostActive,
  markLiveIcon,
  runIconTrace,
  stopIconTrace,
  syncIconActive,
} from './animIcons';
import { CountryFlag, countryName } from './flags';
import { errorMessage } from '../api/errors';
import { useSlidingIndicator } from '../hooks/useSlidingIndicator';

export type IconName = keyof typeof ICONS | string;

function prefersReducedMotion(): boolean {
  return (
    typeof window !== 'undefined' &&
    typeof window.matchMedia === 'function' &&
    window.matchMedia('(prefers-reduced-motion: reduce)').matches
  );
}

export function Icon({ name, className, style }: { name: IconName; className?: string; style?: CSSProperties }) {
  const svgRef = useRef<SVGSVGElement | null>(null);
  const reactId = useId();
  const safeName = String(name).replace(/[^a-zA-Z0-9_-]/g, '');
  const safeId = `av-ni-${safeName}-${reactId.replace(/[^a-zA-Z0-9_-]/g, '')}`;
  const markup = useMemo(() => buildAnimatedIconMarkup(String(name), safeId), [name, safeId]);

  useEffect(() => {
    const svg = svgRef.current;
    if (!svg || !markup) return;
    markLiveIcon(svg);
    const host = svg.closest('button, a');
    syncIconActive(svg, isIconHostActive(host), false);
    const unbind = bindIconMotion(svg);
    let observer: MutationObserver | undefined;
    if (host && typeof MutationObserver !== 'undefined') {
      observer = new MutationObserver(() => {
        syncIconActive(svg, isIconHostActive(host), true);
      });
      observer.observe(host, {
        attributes: true,
        attributeFilter: ['class', 'aria-selected', 'aria-pressed', 'aria-current', 'aria-expanded'],
      });
    }
    let introTimer: number | undefined;
    if (svg.closest('.lk-hero, .tma-hero') && !prefersReducedMotion()) {
      introTimer = window.setTimeout(() => {
        if (svg.isConnected) runIconTrace(svg);
      }, 120);
    }
    return () => {
      unbind();
      observer?.disconnect();
      if (introTimer !== undefined) window.clearTimeout(introTimer);
      stopIconTrace(svg);
    };
  }, [markup, name]);

  if (!markup) {
    return (
      <svg className={`icon${className ? ` ${className}` : ''}`} aria-hidden="true" focusable="false" style={style}>
        <use href={`#i-${name}`} />
      </svg>
    );
  }
  return (
    <svg
      ref={svgRef}
      className={`icon av-nav-svg${className ? ` ${className}` : ''}`}
      data-anim-icon={String(name)}
      aria-hidden="true"
      focusable="false"
      viewBox="0 0 24 24"
      style={style}
      dangerouslySetInnerHTML={{ __html: markup }}
    />
  );
}

export function IconSprite() {
  return (
    <svg
      id="avari-icon-sprite"
      aria-hidden="true"
      focusable="false"
      style={{ position: 'absolute', width: 0, height: 0, overflow: 'hidden' }}
    >
      {Object.entries(ICONS).map(([name, markup]) => (
        <symbol key={name} id={`i-${name}`} viewBox="0 0 24 24" dangerouslySetInnerHTML={{ __html: markup }} />
      ))}
    </svg>
  );
}

/* ------------------------------------------------------------------ */
/* Тосты                                                              */
/* ------------------------------------------------------------------ */

type ToastPayload = { message: string; icon?: IconName };
type ToastListener = (payload: ToastPayload) => void;
const toastListeners = new Set<ToastListener>();

export function showToast(message: string, icon?: IconName) {
  toastListeners.forEach((listener) => listener({ message, icon }));
}

export function ToastHost() {
  const [payload, setPayload] = useState<ToastPayload | null>(null);
  const [visible, setVisible] = useState(false);
  const timerRef = useRef<number | null>(null);

  useEffect(() => {
    const listener: ToastListener = (next) => {
      setPayload(next);
      setVisible(true);
      if (timerRef.current !== null) window.clearTimeout(timerRef.current);
      timerRef.current = window.setTimeout(() => setVisible(false), 3200);
    };
    toastListeners.add(listener);
    return () => {
      toastListeners.delete(listener);
      if (timerRef.current !== null) window.clearTimeout(timerRef.current);
    };
  }, []);

  if (!payload) return null;
  return (
    <div className={`toast${visible ? ' is-visible' : ''}`} role="status" aria-live="polite">
      {payload.icon && <Icon name={payload.icon} className="icon--sm" />}
      <span>{payload.message}</span>
    </div>
  );
}

/* ------------------------------------------------------------------ */
/* Тема                                                               */
/* ------------------------------------------------------------------ */

export type ThemeId = 'keys' | 'light' | 'tide';
const THEME_KEY = 'avari-ds-theme';

export function readStoredTheme(): ThemeId {
  try {
    const value = window.localStorage.getItem(THEME_KEY);
    if (value === 'keys' || value === 'light' || value === 'tide') return value;
  } catch {
    // localStorage может быть недоступен
  }
  return 'keys';
}

export function applyTheme(theme: ThemeId) {
  document.documentElement.dataset.theme = theme;
  try {
    window.localStorage.setItem(THEME_KEY, theme);
  } catch {
    // ignore
  }
}

export function useTheme(): [ThemeId, (theme: ThemeId) => void] {
  const [theme, setThemeState] = useState<ThemeId>(() => {
    const current = typeof document !== 'undefined' ? document.documentElement.dataset.theme : undefined;
    if (current === 'keys' || current === 'light' || current === 'tide') return current;
    return readStoredTheme();
  });
  useEffect(() => {
    document.documentElement.dataset.theme = theme;
  }, [theme]);
  const setTheme = (next: ThemeId) => {
    setThemeState(next);
    applyTheme(next);
  };
  return [theme, setTheme];
}

const THEME_ICONS: Record<ThemeId, IconName> = { keys: 'moon', light: 'sun', tide: 'waves' };

export function ThemeSwitch({ block }: { block?: boolean }) {
  const [theme, setTheme] = useTheme();
  const items: Array<[ThemeId, string]> = [
    ['keys', 'Keys'],
    ['light', 'Light'],
    ['tide', 'Tide'],
  ];
  const { groupRef, indicatorRef } = useSlidingIndicator<HTMLDivElement>(theme);
  return (
    <div
      ref={groupRef}
      className={`theme-switch has-sliding-indicator${block ? ' theme-switch--block' : ''}`}
      role="group"
      aria-label="Тема оформления"
    >
      <span ref={indicatorRef} className="ui-indicator" aria-hidden="true" />
      {items.map(([id, label]) => (
        <button
          key={id}
          type="button"
          className={theme === id ? 'is-active' : undefined}
          aria-pressed={theme === id}
          onClick={() => setTheme(id)}
        >
          <Icon name={THEME_ICONS[id]} className="icon--xs" />
          {label}
        </button>
      ))}
    </div>
  );
}

/* ------------------------------------------------------------------ */
/* Базовые элементы                                                   */
/* ------------------------------------------------------------------ */

export type Tone = 'success' | 'warning' | 'danger' | 'info' | 'neutral' | 'gold';

export function Badge({
  tone = 'neutral',
  dot,
  children,
  title,
}: {
  tone?: Tone;
  dot?: boolean;
  children: ReactNode;
  title?: string;
}) {
  return (
    <span className={`badge badge--${tone}`} title={title}>
      {dot && <span className="badge__dot" aria-hidden="true" />}
      {children}
    </span>
  );
}

export function Chip({
  tone,
  children,
  title,
}: {
  tone?: 'gold' | 'teal' | 'success' | 'danger' | 'warning';
  children: ReactNode;
  title?: string;
}) {
  return (
    <span className={`chip${tone ? ` chip--${tone}` : ''}`} title={title}>
      {children}
    </span>
  );
}

export function NoticeBox({
  tone = 'info',
  title,
  icon = 'info',
  children,
  className,
  actions,
}: {
  tone?: 'info' | 'warning' | 'danger' | 'success' | 'gold';
  title?: ReactNode;
  icon?: IconName;
  children?: ReactNode;
  className?: string;
  actions?: ReactNode;
}) {
  const cls =
    tone === 'gold' ? 'notice notice--gold' : tone === 'info' ? 'notice' : `notice notice--${tone}`;
  return (
    <div className={`${cls}${className ? ` ${className}` : ''}`} role={tone === 'danger' ? 'alert' : undefined}>
      <Icon name={icon} />
      <div>
        {title && <strong>{title}</strong>}
        {children}
        {actions && <div className="notice__actions">{actions}</div>}
      </div>
    </div>
  );
}

export function Meter({
  value,
  max = 100,
  tone,
  label,
  className,
}: {
  value: number;
  max?: number;
  tone?: 'teal' | 'success' | 'warning' | 'danger';
  label?: string;
  className?: string;
}) {
  const percent = max > 0 ? Math.max(0, Math.min(100, Math.round((value / max) * 100))) : 0;
  return (
    <div
      className={`meter${tone ? ` meter--${tone}` : ''}${className ? ` ${className}` : ''}`}
      role="progressbar"
      aria-label={label}
      aria-valuemin={0}
      aria-valuemax={max}
      aria-valuenow={value}
    >
      <span className="meter__fill" style={{ width: `${percent}%` }} />
    </div>
  );
}

export function Spinner({ label = 'Загрузка…' }: { label?: string }) {
  return (
    <span className="ui-spinner" role="status" aria-live="polite">
      <span className="ui-spinner__ring" aria-hidden="true" />
      <span>{label}</span>
    </span>
  );
}

export function EmptyState({ children }: { children: ReactNode }) {
  return (
    <div className="empty">
      <Icon name="inbox" />
      <strong>{children}</strong>
    </div>
  );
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
      <Icon name="alert" />
      <div>
        {title && <strong>{title}</strong>}
        <span>{message}</span>
        {retryAfter !== undefined && <span> Retry-After: {retryAfter} с.</span>}
        {requestId && <span className="mono small"> request_id: {requestId}</span>}
      </div>
    </div>
  );
}

/* ------------------------------------------------------------------ */
/* Кнопки и поля                                                      */
/* ------------------------------------------------------------------ */

type BtnVariant = 'primary' | 'secondary' | 'ghost' | 'danger' | 'priority' | 'soft' | 'teal' | 'icon';

export function Btn({
  variant = 'primary',
  size,
  block,
  busy,
  icon,
  children,
  className,
  type = 'button',
  disabled,
  ...rest
}: ButtonHTMLAttributes<HTMLButtonElement> & {
  variant?: BtnVariant;
  size?: 'sm' | 'lg';
  block?: boolean;
  busy?: boolean;
  icon?: IconName;
}) {
  const cls = [
    'btn',
    variant === 'icon' ? 'btn--icon' : `btn--${variant}`,
    size ? `btn--${size}` : '',
    block ? 'btn--block' : '',
    className ?? '',
  ]
    .filter(Boolean)
    .join(' ');
  return (
    <button type={type} className={cls} disabled={disabled || busy} aria-busy={busy ? 'true' : undefined} {...rest}>
      {busy ? <span className="btn__spinner" aria-hidden="true" /> : icon ? <Icon name={icon} className="icon--sm" /> : null}
      {children}
    </button>
  );
}

export function DsField({
  label,
  htmlFor,
  hint,
  error,
  optional,
  children,
}: {
  label: ReactNode;
  htmlFor?: string;
  hint?: ReactNode;
  error?: string | null;
  optional?: ReactNode;
  children: ReactNode;
}) {
  return (
    <div className="field">
      <label className="field__label" htmlFor={htmlFor}>
        {label}
        {optional && <span className="optional">{optional}</span>}
      </label>
      {children}
      {hint && <p className="field__hint">{hint}</p>}
      {error && (
        <p className="field__error" role="alert">
          {error}
        </p>
      )}
    </div>
  );
}

/* ------------------------------------------------------------------ */
/* Шиты (bottom / right / center) + фокус-трап                        */
/* ------------------------------------------------------------------ */

const FOCUSABLE =
  'a[href], button:not([disabled]), textarea:not([disabled]), input:not([disabled]), select:not([disabled]), [tabindex]:not([tabindex="-1"])';

/* Блокировка фона под шитами: скрывает остальную страницу от скринридеров и фокуса,
   а также останавливает прокрутку страницы под оверлеем. */
let openSheetCount = 0;
const lockedSiblings = new Map<Element, { ariaHidden: string | null; inert: boolean }>();
let lockedScroll: {
  htmlOverflow: string;
  bodyOverflow: string;
  bodyPaddingRight: string;
} | null = null;

function lockBackground() {
  if (typeof document === 'undefined') return;
  openSheetCount += 1;
  if (openSheetCount > 1) return;
  for (const el of Array.from(document.body.children)) {
    if (el.classList.contains('sheet-root') || el.tagName === 'SCRIPT' || el.tagName === 'STYLE') continue;
    lockedSiblings.set(el, { ariaHidden: el.getAttribute('aria-hidden'), inert: el.hasAttribute('inert') });
    el.setAttribute('aria-hidden', 'true');
    el.setAttribute('inert', '');
  }
  const html = document.documentElement;
  const body = document.body;
  const viewportWidth = html.clientWidth;
  const scrollbarWidth =
    typeof window !== 'undefined' && viewportWidth > 0 && window.innerWidth > viewportWidth
      ? Math.min(48, window.innerWidth - viewportWidth)
      : 0;
  lockedScroll = {
    htmlOverflow: html.style.overflow,
    bodyOverflow: body.style.overflow,
    bodyPaddingRight: body.style.paddingRight,
  };
  html.classList.add('av-sheet-open');
  html.style.overflow = 'hidden';
  body.style.overflow = 'hidden';
  if (scrollbarWidth > 0) {
    const current = Number.parseFloat(window.getComputedStyle(body).paddingRight) || 0;
    body.style.paddingRight = `${current + scrollbarWidth}px`;
  }
}

function unlockBackground() {
  if (typeof document === 'undefined') return;
  openSheetCount = Math.max(0, openSheetCount - 1);
  if (openSheetCount > 0) return;
  for (const [el, prev] of lockedSiblings) {
    if (prev.ariaHidden === null) el.removeAttribute('aria-hidden');
    else el.setAttribute('aria-hidden', prev.ariaHidden);
    if (!prev.inert) el.removeAttribute('inert');
  }
  lockedSiblings.clear();
  if (lockedScroll) {
    const html = document.documentElement;
    const body = document.body;
    html.style.overflow = lockedScroll.htmlOverflow;
    body.style.overflow = lockedScroll.bodyOverflow;
    body.style.paddingRight = lockedScroll.bodyPaddingRight;
    lockedScroll = null;
  }
  document.documentElement.classList.remove('av-sheet-open');
}

export function Sheet({
  open,
  onClose,
  title,
  eyebrow,
  subtitle,
  variant = 'bottom',
  wide,
  children,
  footer,
  className,
  style,
  returnFocus,
}: {
  open: boolean;
  onClose: () => void;
  title: ReactNode;
  eyebrow?: ReactNode;
  subtitle?: ReactNode;
  variant?: 'bottom' | 'left' | 'right' | 'center';
  wide?: boolean;
  children: ReactNode;
  footer?: ReactNode;
  className?: string;
  style?: CSSProperties;
  returnFocus?: HTMLElement | null;
}) {
  const titleId = useId();
  const panelRef = useRef<HTMLElement | null>(null);
  const previousFocus = useRef<HTMLElement | null>(null);
  const onCloseRef = useRef(onClose);
  onCloseRef.current = onClose;
  const returnFocusRef = useRef(returnFocus);
  returnFocusRef.current = returnFocus;

  useEffect(() => {
    if (!open) return;
    previousFocus.current = returnFocusRef.current ??
      (document.activeElement instanceof HTMLElement ? document.activeElement : null);
    lockBackground();
    const panel = panelRef.current;
    if (panel) {
      const first = panel.querySelector<HTMLElement>(FOCUSABLE);
      (first ?? panel).focus({ preventScroll: true });
    }
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.stopPropagation();
        onCloseRef.current();
        return;
      }
      if (e.key !== 'Tab') return;
      const el = panelRef.current;
      if (!el) return;
      const items = Array.from(el.querySelectorAll<HTMLElement>(FOCUSABLE)).filter(
        (node) => node.offsetParent !== null || node === document.activeElement,
      );
      if (items.length === 0) {
        e.preventDefault();
        return;
      }
      const first = items[0]!;
      const last = items[items.length - 1]!;
      if (e.shiftKey && (document.activeElement === first || document.activeElement === el)) {
        e.preventDefault();
        last.focus();
      } else if (!e.shiftKey && document.activeElement === last) {
        e.preventDefault();
        first.focus();
      }
    };
    document.addEventListener('keydown', onKey);
    return () => {
      document.removeEventListener('keydown', onKey);
      unlockBackground();
      const prev = previousFocus.current;
      if (prev && document.contains(prev)) prev.focus({ preventScroll: true });
    };
  }, [open]);

  if (!open) return null;

  const sheet = (
    <div className="sheet-root is-open" aria-hidden="false">
      <div className="sheet-scrim" onClick={onClose} aria-hidden="true" />
      <section
        ref={panelRef}
        tabIndex={-1}
        className={`sheet sheet--${variant}${wide ? ' is-wide' : ''}${className ? ` ${className}` : ''}`}
        style={style}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
      >
        {variant === 'bottom' && <div className="sheet__handle" aria-hidden="true" />}
        <div className="sheet__head">
          <div className="sheet__head-text">
            {eyebrow && <p className="eyebrow">{eyebrow}</p>}
            <h2 className="sheet__title" id={titleId}>
              {title}
            </h2>
            {subtitle && <p className="sheet__sub">{subtitle}</p>}
          </div>
          <button className="sheet__close" type="button" onClick={onClose} aria-label="Закрыть">
            <Icon name="close" />
          </button>
        </div>
        <div className="sheet__body">{children}</div>
        {footer && <div className="sheet__footer">{footer}</div>}
      </section>
    </div>
  );

  if (typeof document === 'undefined') return sheet;
  return createPortal(sheet, document.body);
}

/* ------------------------------------------------------------------ */
/* Небольшие общие помощники                                          */
/* ------------------------------------------------------------------ */

export function copyToClipboard(text: string, okMessage = 'Скопировано'): Promise<boolean> {
  const done = () => {
    showToast(okMessage, 'copy');
    return true;
  };
  if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
    return navigator.clipboard.writeText(text).then(
      () => done(),
      () => {
        showToast('Не удалось скопировать — выделите текст вручную', 'alert');
        return false;
      },
    );
  }
  showToast('Буфер обмена недоступен', 'alert');
  return Promise.resolve(false);
}

export { CountryFlag, countryName };
