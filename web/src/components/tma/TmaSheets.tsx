import { AnimatedDetails } from '../../ds/disclosure';
import { useEffect, useState } from 'react';
import type { AvailabilityResponse, CascadeMode, MeResponse, Profile, Protocol, SecretResponse } from '../../api/types';
import {
  Badge,
  Btn,
  Chip,
  CountryFlag,
  ErrorBanner,
  Icon,
  Meter,
  NoticeBox,
  Sheet,
  ThemeSwitch,
  countryName,
  showToast,
} from '../../ds/ui';
import { formatDateTime } from '../../lib/format';
import { PLACEHOLDER_LOREM } from '../../lib/placeholders';
import { ConfirmDialog } from '../ui';
import { PROTO_LABEL, PROTO_SHORT, deviceIcon } from '../portal/names';
import { activeExitFor, cascadeEntryFor, keyServerIssue, keyServerIssueNote, keyStatusViewFor, type AvailabilityNodeInfo } from '../portal/usePortal';
import { profileTechnicalName } from '../portal/SecretSheet';
import { CascadeModePicker } from '../portal/CascadeModePicker';
import { canChooseCascadeModeForProfile, currentProfileCascadeMode, profileCascadeModeLabel } from '../../lib/cascadeMode';
import { serverArtStyle } from '../../lib/serverArt';

export function formatForProfile(profile: Pick<Profile, 'protocol' | 'route'>): {
  format: SecretResponse['format'];
  ext: string;
  label: string;
  link: boolean;
} {
  if (profile.protocol === 'awg') return { format: 'awg_conf', ext: 'conf', label: 'AmneziaWG .conf', link: false };
  if (profile.protocol === 'mieru') return { format: 'mieru_json', ext: 'json', label: 'Mieru JSON', link: false };
  if (profile.route === 'cascade') return { format: 'hysteria2_yaml', ext: 'yaml', label: 'Hysteria 2 YAML', link: false };
  return { format: 'hysteria2_uri', ext: 'uri', label: 'Hysteria 2 URI', link: true };
}

/* ------------------------------------------------------------------ */
/* Ключ (детали + конфигурация)                                        */
/* ------------------------------------------------------------------ */

export function TmaKeySheet({
  profile,
  availability,
  onClose,
  onShowSecret,
  onDownloadSecret,
  onCopySecret,
  onRotate,
  onRevoke,
  actionBusy,
  actionError,
  secretBusy,
  secretError,
  retryAfter,
}: {
  profile: Profile | null;
  availability: AvailabilityResponse | null;
  onClose: () => void;
  onShowSecret: (profile: Profile) => void;
  onDownloadSecret: (profile: Profile) => void;
  onCopySecret: (profile: Profile, link?: boolean) => void;
  onRotate: (profile: Profile, cascadeMode?: CascadeMode) => Promise<void>;
  onRevoke: (profile: Profile, reason?: string) => Promise<void>;
  actionBusy: boolean;
  actionError: unknown;
  secretBusy: boolean;
  secretError: unknown;
  retryAfter: number;
}) {
  const [confirmAction, setConfirmAction] = useState<'rotate' | 'revoke' | null>(null);
  const [reason, setReason] = useState('');
  const [rotateMode, setRotateMode] = useState<CascadeMode>('split');

  useEffect(() => {
    setConfirmAction(null);
    setReason('');
    setRotateMode('split');
  }, [profile?.profile_id]);

  if (!profile) return null;
  const sv = keyStatusViewFor(profile, availability);
  const serverIssue = profile.status === 'active' ? keyServerIssue(profile, availability) : null;
  const fmt = formatForProfile(profile);
  const exit = activeExitFor(availability, profile);
  const entry = profile.route === 'cascade' ? cascadeEntryFor(availability, profile.protocol) : null;
  const modeLabel = profileCascadeModeLabel(profile);
  const canRequest = profile.status === 'active' && !serverIssue;
  const tech = profileTechnicalName(profile);
  const isRevoked = profile.status === 'revoked';
  const isBusy = sv.busy;
  const note = serverIssue
    ? (keyServerIssueNote(profile, availability) ?? `Ключ сейчас не работает: ${serverIssue.message}`)
    : profile.status === 'active'
      ? 'Активный профиль. Подключение работает в штатном режиме.'
      : profile.status === 'unavailable'
        ? 'Узел недоступен. Ключ не отозван автоматически: подключение восстановится, когда сервер вернётся в строй.'
        : profile.status === 'revoked'
          ? 'Профиль отозван; секрет больше не выдаётся.'
          : profile.status === 'provisioning'
            ? `Профиль создаётся на узле ${profile.node.display_name}. Статус обновится автоматически.`
            : profile.status === 'rotation_pending'
              ? 'Ротация ключа выполняется — дождитесь подтверждения Gate.'
              : profile.status === 'revocation_pending'
                ? 'Отзыв выполняется — секрет больше не выдаётся до подтверждения Gate.'
                : 'Создание/изменение профиля завершилось ошибкой.';
  const why = canRequest
    ? 'QR, файл и копирование откроются после запроса секрета.'
    : serverIssue
      ? `Ключ сейчас не работает: ${serverIssue.message}`
      : `Будут доступны после статуса «Работает»: QR, файл .${fmt.ext}, копирование конфигурации.`;
  const artServer = profile.route === 'cascade' ? (exit?.display_name ?? profile.node.display_name) : profile.node.display_name;

  return (
    <>
      <Sheet
        open
        onClose={onClose}
        title={profile.label || 'Профиль'}
        eyebrow="Ключ"
        subtitle={tech}
        variant="bottom"
        className="tma-key-sheet"
        style={serverArtStyle(artServer)}
        footer={
          <>
            <Btn variant="ghost" onClick={onClose}>
              Закрыть
            </Btn>
            <Btn
              variant="primary"
              icon="qr"
              busy={secretBusy}
              disabled={!canRequest || secretBusy || retryAfter > 0}
              onClick={() => onShowSecret(profile)}
            >
              Показать QR и скачать
            </Btn>
          </>
        }
      >
        <div className="row row--wrap" style={{ gap: 6 }}>
          <Badge tone={sv.tone} dot title={serverIssue ? serverIssue.message : profile.status}>
            {sv.label}
          </Badge>
          <Chip tone="gold">{PROTO_LABEL[profile.protocol]}</Chip>
          <Chip>
            {fmt.format} · .{fmt.ext}
          </Chip>
          {modeLabel && <Chip>Режим: {modeLabel}</Chip>}
        </div>

        <div className="tma-meta-grid">
          <div className="tma-meta-item">
            <small>Маршрут</small>
            <strong>
              {profile.route === 'cascade'
                ? `Каскад · ${entry ?? 'Entry'} → ${exit?.display_name ?? '—'}`
                : `Прямой · ${profile.node.display_name}`}
            </strong>
          </div>
          {modeLabel && (
            <div className="tma-meta-item">
              <small>Режим каскада</small>
              <strong>{modeLabel}</strong>
            </div>
          )}
          <div className="tma-meta-item">
            <small>Страна</small>
            <strong>
              <CountryFlag code={profile.country} variant="xs" />
              {countryName(profile.country)}
              {profile.route === 'cascade' && exit ? ` → ${countryName(exit.country)}` : ''}
            </strong>
          </div>
          <div className="tma-meta-item">
            <small>Трафик за месяц</small>
            <strong>{profile.status === 'active' ? '444444 ГБ' : '0 Б'}</strong>
          </div>
          <div className="tma-meta-item">
            <small>Активность</small>
            <strong>{formatDateTime(profile.last_observed_at ?? profile.updated_at, 'нет данных')}</strong>
          </div>
        </div>

        <div className="tma-key-config">
          <div className="tma-key-config__head">
            <span className="eyebrow">Конфигурация</span>
            <span className="tma-key-config__hint">{canRequest ? 'Доступна сейчас' : 'Недоступна'}</span>
          </div>
          <div className="tma-key-actions">
            <button
              className="btn btn--secondary btn--sm"
              type="button"
              disabled={!canRequest || retryAfter > 0 || secretBusy}
              onClick={() => onDownloadSecret(profile)}
            >
              <Icon name="download" className="icon--sm" />
              Скачать .{fmt.ext}
            </button>
            <button
              className="btn btn--secondary btn--sm"
              type="button"
              disabled={!canRequest || retryAfter > 0 || secretBusy}
              onClick={() => onCopySecret(profile)}
            >
              <Icon name="copy" className="icon--sm" />
              Копировать конфиг
            </button>
            <button
              className={`btn btn--secondary btn--sm${fmt.link ? ' tma-key-actions__wide' : ''}`}
              type="button"
              disabled={!canRequest || !fmt.link || retryAfter > 0 || secretBusy}
              title={fmt.link ? undefined : 'Для этого протокола ссылка не предусмотрена'}
              onClick={() => onCopySecret(profile, true)}
            >
              <Icon name="copy" className="icon--sm" />
              Копировать ссылку
            </button>
          </div>
          <p className="tma-key-why">
            {why}
            {!fmt.link ? ' Ссылка для этого протокола не предусмотрена.' : ''}
            {retryAfter > 0 ? ` Повторить можно через ${retryAfter} с.` : ''}
          </p>
          {secretError !== null && secretError !== undefined && (
            <ErrorBanner error={secretError} title="Секрет недоступен:" />
          )}
        </div>

        <NoticeBox
          tone={profile.status === 'active' && !serverIssue ? 'gold' : 'warning'}
          title={note}
          icon="info"
        >
          {(profile.status === 'unavailable' || serverIssue) && 'Узел недоступен — ключ не отзывается автоматически.'}
        </NoticeBox>

        <AnimatedDetails className="tma-formats">
          <summary>
            Форматы и действия по протоколам
            <Icon name="chevron-down" />
          </summary>
          <div className="tma-formats__body">
            <div className="tma-format-row">
              <strong>AmneziaWG · прямой и каскад</strong>
              <span>
                QR · файл <code>.conf</code> · копировать конфиг. Ссылка не предусмотрена.
              </span>
            </div>
            <div className="tma-format-row">
              <strong>Hy2 · прямой</strong>
              <span>
                QR · файл <code>.uri</code> · копировать конфиг · копировать ссылку <code>hy2://</code> (это один и тот
                же payload).
              </span>
            </div>
            <div className="tma-format-row">
              <strong>Hy2 · каскад</strong>
              <span>
                QR · файл <code>.yaml</code> · копировать конфиг. Ссылка не предусмотрена.
              </span>
            </div>
            <div className="tma-format-row">
              <strong>Mieru</strong>
              <span>
                QR · файл <code>.json</code> · копировать конфиг. Ссылка не предусмотрена.
              </span>
            </div>
            <p className="tma-formats__note">
              QR кодирует тот же payload, что и файл. Для Hy2 · прямой «Копировать конфиг» и «Копировать ссылку» дают
              один и тот же URI.
            </p>
          </div>
        </AnimatedDetails>

        <div className="row row--wrap">
          <Btn
            variant="ghost"
            size="sm"
            disabled={actionBusy || isRevoked || isBusy}
            onClick={() => {
              setReason('');
              setRotateMode(currentProfileCascadeMode(profile));
              setConfirmAction('rotate');
            }}
          >
            <Icon name="refresh" className="icon--sm" />
            Ротация
          </Btn>
          <Btn
            variant="ghost"
            size="sm"
            disabled={actionBusy || isRevoked || isBusy}
            onClick={() => {
              setReason('');
              setConfirmAction('revoke');
            }}
          >
            <Icon name="trash" className="icon--sm" />
            Отозвать
          </Btn>
        </div>
        {actionError !== null && actionError !== undefined && <ErrorBanner error={actionError} title="Операция не выполнена:" />}
        <p className="field__hint">Секрет ключа не хранится в браузере: он запрашивается заново при каждом открытии конфигурации.</p>
      </Sheet>

      {confirmAction === 'rotate' && (
        <ConfirmDialog
          title="Ротировать ключ?"
          confirmLabel="Ротировать"
          busy={actionBusy}
          onClose={() => setConfirmAction(null)}
          onConfirm={() => {
            setConfirmAction(null);
            const mode = canChooseCascadeModeForProfile(availability, profile) ? rotateMode : undefined;
            void onRotate(profile, mode);
          }}
        >
          <p>
            Профиль «{profile.label || 'Профиль'}» на узле {profile.node.display_name} ({profile.protocol.toUpperCase()}).
            Gate выпустит новую версию секрета, старый ключ будет инвалидирован. Потребуется заново скачать профиль.
          </p>
          {canChooseCascadeModeForProfile(availability, profile) && (
            <CascadeModePicker id="tma-rotate-cascade-mode" value={rotateMode} onChange={setRotateMode} />
          )}
        </ConfirmDialog>
      )}
      {confirmAction === 'revoke' && (
        <ConfirmDialog
          title="Отозвать профиль?"
          confirmLabel="Отозвать"
          danger
          busy={actionBusy}
          onClose={() => setConfirmAction(null)}
          onConfirm={() => {
            setConfirmAction(null);
            void onRevoke(profile, reason);
          }}
        >
          <p>
            Профиль «{profile.label || 'Профиль'}» на узле {profile.node.display_name} ({profile.protocol.toUpperCase()}).
            Доступ по ключу будет прекращён. При недоступном узле отзыв встанет в очередь (revocation_pending).
          </p>
          <div className="field">
            <label className="field__label" htmlFor="tma-revoke-reason">
              Причина отзыва (необязательно)
            </label>
            <input
              className="input"
              id="tma-revoke-reason"
              type="text"
              maxLength={500}
              value={reason}
              onChange={(e) => setReason(e.target.value)}
            />
          </div>
        </ConfirmDialog>
      )}
    </>
  );
}

/* ------------------------------------------------------------------ */
/* Сервер                                                              */
/* ------------------------------------------------------------------ */

export function TmaServerSheet({ node, onClose }: { node: AvailabilityNodeInfo | null; onClose: () => void }) {
  if (!node) return null;
  const status =
    node.health === 'healthy'
      ? { label: 'Доступен', tone: 'success' as const, beacon: 'beacon--green' }
      : node.health === 'degraded'
        ? { label: 'Частично доступен', tone: 'warning' as const, beacon: 'beacon--amber' }
        : node.health === 'unhealthy'
          ? { label: 'Недоступен', tone: 'danger' as const, beacon: 'beacon--red' }
          : { label: 'Проверка', tone: 'warning' as const, beacon: 'beacon--amber' };
  const note =
    node.health === 'degraded'
      ? 'Узел доступен частично: часть проверок, протоколов или точек наблюдения не отвечает. Ключи не отзываются автоматически.'
      : node.health === 'unhealthy'
        ? 'Узел не отвечает на проверки. Ключи на нём не отзываются автоматически и восстановятся после возврата сервера.'
        : node.health === 'unknown'
          ? 'Идёт проверка узла. Данные могут быть неполными.'
          : '';
  return (
    <Sheet
      open
      onClose={onClose}
      title={node.display_name}
      eyebrow="Сервер"
      subtitle={
        <>
          <CountryFlag code={node.country} variant="xs" />
          {countryName(node.country)} · {node.roles.join(' и ')}
        </>
      }
      variant="bottom"
      className="tma-server-sheet"
      style={serverArtStyle(node.display_name)}
      footer={
        <Btn variant="primary" onClick={onClose}>
          Понятно
        </Btn>
      }
    >
      <div className="row row--wrap">
        <Badge tone={status.tone} dot>
          {status.label}
        </Badge>
      </div>
      <div className="tma-meta-grid">
        <div className="tma-meta-item">
          <small>Роль</small>
          <strong>{node.roles.join(' и ') || '—'}</strong>
        </div>
        <div className="tma-meta-item">
          <small>Протоколы</small>
          <strong>{node.protocols.map((p) => PROTO_LABEL[p]).join(', ') || '—'}</strong>
        </div>
        <div className="tma-meta-item">
          <small>Ёмкость</small>
          <strong>444444 / 444444 · {PROTO_SHORT[node.protocols[0] ?? 'awg']}</strong>
        </div>
        <div className="tma-meta-item">
          <small>Проверен</small>
          <strong>{formatDateTime(node.last_checked, 'нет данных')}</strong>
        </div>
      </div>
      <div style={{ display: 'grid', gap: 5 }}>
        <Meter
          value={44}
          tone={node.health === 'unhealthy' ? 'danger' : node.health === 'degraded' || node.health === 'unknown' ? 'warning' : undefined}
          label={`Ёмкость ${node.display_name} (placeholder 444444)`}
        />
        <span className="field__hint">Ёмкость — заглушка 444444 до появления метрик в API.</span>
      </div>
      {note && (
        <NoticeBox tone={node.health === 'unhealthy' ? 'danger' : 'warning'} title={status.label} icon="alert">
          {note}
        </NoticeBox>
      )}
      <p className="field__hint">Внутренние адреса и технические детали не показываются в Mini App.</p>
    </Sheet>
  );
}

/* ------------------------------------------------------------------ */
/* Профиль                                                             */
/* ------------------------------------------------------------------ */

export function TmaProfileSheet({
  open,
  onClose,
  user,
  onLogout,
  onOpenMcp,
}: {
  open: boolean;
  onClose: () => void;
  user: MeResponse;
  onLogout: () => void;
  onOpenMcp?: () => void;
}) {
  const letter = (user.login[0] ?? 'A').toUpperCase();
  const tariff = user.role === 'admin' ? 'Администратор' : 'Стандарт';
  const linked = !!user.telegram?.linked;
  return (
    <Sheet
      open={open}
      onClose={onClose}
      title="Профиль"
      eyebrow="Аккаунт"
      subtitle={`@${user.login} · тариф «${tariff}»`}
      variant="bottom"
      footer={
        <Btn variant="primary" onClick={onClose}>
          Готово
        </Btn>
      }
    >
      <div className="tma-profile-head">
        <span className="avatar avatar--lg" aria-hidden="true">
          {letter}
        </span>
        <div className="tma-profile-head__text">
          <strong>{user.login}</strong>
          <div className="tma-profile-head__meta">
            <span>@{user.login}</span>
            <Badge tone="gold">{tariff}</Badge>
            <Badge tone={user.status === 'active' ? 'success' : 'warning'}>{user.status}</Badge>
          </div>
        </div>
      </div>

      <div className="tma-setting-group">
        <button
          className="tma-setting-row"
          type="button"
          onClick={() =>
            showToast(
              linked
                ? `Telegram привязан: ${user.telegram?.telegram_username ? `@${user.telegram.telegram_username}` : user.telegram?.telegram_user_id ?? 'ID'}`
                : 'Telegram не привязан — код привязки доступен в веб-кабинете (placeholder 444444)',
              'send',
            )
          }
        >
          <span className="tma-setting-row__icon" aria-hidden="true">
            <Icon name="send" />
          </span>
          <span className="tma-setting-row__text">
            <strong>Telegram</strong>
            <span>
              {linked
                ? `${user.telegram?.telegram_username ? `@${user.telegram.telegram_username}` : user.telegram?.telegram_user_id ?? 'ID'} · вход в Mini App и уведомления`
                : 'не привязан · привязка в веб-кабинете'}
            </span>
          </span>
          <Badge tone={linked ? 'success' : 'neutral'}>{linked ? 'Привязан' : 'Не привязан'}</Badge>
        </button>
        <button
          className="tma-setting-row"
          type="button"
          onClick={() => showToast('Управление passkey доступно в веб-кабинете', 'fingerprint')}
        >
          <span className="tma-setting-row__icon" aria-hidden="true">
            <Icon name="fingerprint" />
          </span>
          <span className="tma-setting-row__text">
            <strong>Passkey</strong>
            <span>444444 ключа · lorem ipsum (placeholder)</span>
          </span>
          <Icon name="chevron-right" />
        </button>
        <button
          className="tma-setting-row"
          type="button"
          data-testid="tma-profile-mcp"
          onClick={() => {
            if (onOpenMcp) onOpenMcp();
            else showToast('AI-агенты: управление MCP-токенами', 'sparkles');
          }}
        >
          <span className="tma-setting-row__icon" aria-hidden="true">
            <Icon name="sparkles" />
          </span>
          <span className="tma-setting-row__text">
            <strong>AI-агенты (MCP)</strong>
            <span>Токены, заявки на ключи и инструкция для агента</span>
          </span>
          <Icon name="chevron-right" />
        </button>
      </div>

      <div>
        <p className="tma-block-title" style={{ padding: '0 2px 7px' }}>
          Тема оформления
        </p>
        <ThemeSwitch block />
      </div>

      <div className="tma-setting-group">
        <button
          className="tma-setting-row"
          type="button"
          onClick={() => showToast('Восстановление стартового URL: lorem ipsum 444444 (API не реализован)', 'refresh')}
        >
          <span className="tma-setting-row__icon" aria-hidden="true">
            <Icon name="refresh" />
          </span>
          <span className="tma-setting-row__text">
            <strong>Восстановить стартовый URL</strong>
            <span>Если Mini App не открывается · placeholder</span>
          </span>
          <Icon name="chevron-right" />
        </button>
        <button className="tma-setting-row tma-setting-row--danger" type="button" onClick={onLogout}>
          <span className="tma-setting-row__icon" aria-hidden="true">
            <Icon name="logout" />
          </span>
          <span className="tma-setting-row__text">
            <strong>Выйти</strong>
            <span>Завершить сессию на этом устройстве</span>
          </span>
          <Icon name="chevron-right" />
        </button>
      </div>

      <NoticeBox tone="gold" icon="shield-check">
        {PLACEHOLDER_LOREM}
      </NoticeBox>
    </Sheet>
  );
}

export function TmaDeviceIcon({ label }: { label: string | null }) {
  return <Icon name={deviceIcon(label)} />;
}

export type { Protocol };
