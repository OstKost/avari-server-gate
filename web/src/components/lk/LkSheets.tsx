import { useEffect, useState, type FormEvent } from 'react';
import type { AvailabilityResponse, MeResponse, Profile, ProfileStatus } from '../../api/types';
import { Badge, Btn, Chip, CountryFlag, ErrorBanner, Icon, NoticeBox, Sheet, ThemeSwitch, countryName, showToast } from '../../ds/ui';
import { formatDateTime } from '../../lib/format';
import { PLACEHOLDER_LOREM } from '../../lib/placeholders';
import { ConfirmDialog } from '../ui';
import { SecuritySettings } from '../portal/SecuritySettings';
import { activeExitFor, cascadeEntryFor, keyStatusView } from '../portal/usePortal';
import { PROTO_LABEL } from '../portal/names';
import { profileTechnicalName } from '../portal/SecretSheet';

const LEGACY_STATUS: Record<ProfileStatus, string> = {
  provisioning: 'создаётся',
  active: 'активен',
  unavailable: 'не работает / сервер недоступен',
  rotation_pending: 'ротация выполняется',
  revocation_pending: 'отзыв выполняется',
  revoked: 'отозван',
  failed: 'ошибка',
};

/* ------------------------------------------------------------------ */
/* Детали ключа                                                        */
/* ------------------------------------------------------------------ */

export function DetailsSheet({
  profile,
  availability,
  onClose,
  onRequestSecret,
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
  onRequestSecret: (profile: Profile) => void;
  onRotate: (profile: Profile) => Promise<void>;
  onRevoke: (profile: Profile, reason?: string) => Promise<void>;
  actionBusy: boolean;
  actionError: unknown;
  secretBusy: boolean;
  secretError: unknown;
  retryAfter: number;
}) {
  const [confirm, setConfirm] = useState<'rotate' | 'revoke' | null>(null);
  const [reason, setReason] = useState('');

  useEffect(() => {
    setConfirm(null);
    setReason('');
  }, [profile?.profile_id]);

  if (!profile) return null;
  const sv = keyStatusView(profile.status);
  const exit = activeExitFor(availability, profile);
  const entry = profile.route === 'cascade' ? cascadeEntryFor(availability, profile.protocol) : null;
  const routeText =
    profile.route === 'cascade'
      ? `Каскад · ${entry ?? 'Entry'} → ${exit?.display_name ?? '—'}`
      : `Прямой · ${profile.node.display_name}`;
  const countryText =
    profile.route === 'cascade' && exit
      ? `${countryName(profile.country)} → ${countryName(exit.country)}`
      : countryName(profile.country);
  const note =
    profile.status === 'active'
      ? 'Активный профиль. Подключение работает в штатном режиме.'
      : profile.status === 'unavailable'
        ? 'Профиль не работает / сервер недоступен. Ключ не отозван автоматически; секрет временно не выдаётся.'
        : profile.status === 'revoked'
          ? 'Профиль отозван — секрет больше не выдаётся.'
          : profile.status === 'provisioning'
            ? 'Профиль создаётся — секрет станет доступен после подтверждения операции.'
            : profile.status === 'rotation_pending'
              ? 'Ротация выполняется — секрет станет доступен после подтверждения операции.'
              : profile.status === 'revocation_pending'
                ? 'Отзыв выполняется — секрет больше не выдаётся до подтверждения Gate.'
                : 'Создание/изменение профиля завершилось ошибкой.';
  const canRequestSecret = profile.status === 'active';
  const isRevoked = profile.status === 'revoked';
  const isBusy = sv.busy;

  return (
    <>
      <Sheet
        open
        onClose={onClose}
        title={profile.label || 'Профиль'}
        eyebrow="Ключ"
        subtitle={profileTechnicalName(profile)}
        variant="right"
        className="lk-sheet-details"
        footer={
          <>
            <Btn variant="ghost" onClick={onClose}>
              Закрыть
            </Btn>
            <Btn
              variant="ghost"
              disabled={actionBusy || isRevoked || isBusy}
              onClick={() => {
                setReason('');
                setConfirm('rotate');
              }}
            >
              Ротация
            </Btn>
            <Btn
              variant="danger"
              disabled={actionBusy || isRevoked || isBusy}
              onClick={() => {
                setReason('');
                setConfirm('revoke');
              }}
            >
              Отозвать
            </Btn>
            <Btn
              variant="primary"
              icon="key"
              busy={secretBusy}
              disabled={!canRequestSecret || secretBusy || retryAfter > 0}
              onClick={() => onRequestSecret(profile)}
            >
              Показать QR и скачать
            </Btn>
          </>
        }
      >
        <div className="row row--wrap">
          <Badge tone={sv.tone} dot title={profile.status}>
            {sv.label}
            <span className="sr-only"> {LEGACY_STATUS[profile.status]}</span>
          </Badge>
          <Chip tone="gold">{PROTO_LABEL[profile.protocol]}</Chip>
          <Chip>{profile.route === 'cascade' ? 'Каскад' : 'Прямой'}</Chip>
        </div>
        <div className="lk-details-meta lk-meta-grid">
          <div className="lk-meta-item">
            <small>Маршрут</small>
            <strong>{routeText}</strong>
          </div>
          <div className="lk-meta-item">
            <small>Страна</small>
            <strong>
              <CountryFlag code={profile.country} variant="xs" />
              {countryText}
            </strong>
          </div>
          <div className="lk-meta-item">
            <small>Узел</small>
            <strong>{profile.node.display_name}</strong>
          </div>
          <div className="lk-meta-item">
            <small>Трафик за месяц</small>
            <strong>{profile.status === 'active' ? '444444 ГБ' : '0 Б'}</strong>
          </div>
          <div className="lk-meta-item">
            <small>Активность</small>
            <strong>{formatDateTime(profile.last_observed_at ?? profile.updated_at, 'нет данных')}</strong>
          </div>
          <div className="lk-meta-item">
            <small>credential_id</small>
            <strong className="mono xs">{profile.credential_id ?? '—'}</strong>
          </div>
        </div>
        <NoticeBox tone={profile.status === 'active' ? 'gold' : 'warning'} title={note} icon="info">
          {profile.status === 'unavailable' && 'Узел недоступен — ключ не отзывается автоматически.'}
        </NoticeBox>
        {!canRequestSecret && (
          <p className="muted small">
            Секрет недоступен в статусе «{profile.status}».
            {retryAfter > 0 ? ` Повторить можно через ${retryAfter} с.` : ''}
          </p>
        )}
        {retryAfter > 0 && canRequestSecret && <p className="muted small">Повторить можно через {retryAfter} с.</p>}
        {secretError !== null && secretError !== undefined && <ErrorBanner error={secretError} title="Секрет недоступен:" />}
        {actionError !== null && actionError !== undefined && <ErrorBanner error={actionError} title="Операция не выполнена:" />}
        <p className="field__hint">
          Секрет ключа не хранится в браузере: он запрашивается заново при каждом открытии через POST
          /v1/profiles/{profile.profile_id}/secret.
        </p>
        <div className="row row--wrap">
          <Btn
            variant="secondary"
            size="sm"
            icon="copy"
            onClick={() => {
              void navigator.clipboard?.writeText(profileTechnicalName(profile));
              showToast('Имя профиля скопировано', 'copy');
            }}
          >
            Копировать имя профиля
          </Btn>
          <Chip>operation outbox · 202</Chip>
        </div>
      </Sheet>

      {confirm === 'rotate' && (
        <ConfirmDialog
          title="Ротировать ключ?"
          confirmLabel="Ротировать"
          busy={actionBusy}
          onClose={() => setConfirm(null)}
          onConfirm={() => {
            setConfirm(null);
            void onRotate(profile);
          }}
        >
          <p>
            Профиль «{profile.label || 'Профиль'}» на узле {profile.node.display_name} ({profile.protocol.toUpperCase()}).
            Gate выпустит новую версию секрета, старый ключ будет инвалидирован. Потребуется заново скачать профиль.
          </p>
          <p className="muted small">
            Операция вернёт 202 Accepted и будет отслеживаться через GET /v1/operations/{'{id}'}.
          </p>
        </ConfirmDialog>
      )}

      {confirm === 'revoke' && (
        <ConfirmDialog
          title="Отозвать профиль?"
          confirmLabel="Отозвать"
          danger
          busy={actionBusy}
          onClose={() => setConfirm(null)}
          onConfirm={() => {
            setConfirm(null);
            void onRevoke(profile, reason);
          }}
        >
          <p>
            Профиль «{profile.label || 'Профиль'}» на узле {profile.node.display_name} ({profile.protocol.toUpperCase()}).
            Доступ по ключу будет прекращён. При недоступном узле отзыв встанет в очередь (revocation_pending).
          </p>
          <div className="field">
            <label className="field__label" htmlFor="revoke-reason">
              Причина отзыва (необязательно)
            </label>
            <input
              className="input"
              id="revoke-reason"
              type="text"
              maxLength={500}
              value={reason}
              onChange={(e) => setReason(e.target.value)}
            />
          </div>
          <p className="muted small">
            Операция вернёт 202 Accepted и будет отслеживаться через GET /v1/operations/{'{id}'}.
          </p>
        </ConfirmDialog>
      )}
    </>
  );
}

/* ------------------------------------------------------------------ */
/* Профиль и безопасность                                              */
/* ------------------------------------------------------------------ */

export function ProfileSheet({
  open,
  onClose,
  user,
  onLogout,
}: {
  open: boolean;
  onClose: () => void;
  user: MeResponse;
  onLogout: () => void;
}) {
  const [displayName, setDisplayName] = useState('Lorem ipsum');
  const letter = (user.login[0] ?? 'A').toUpperCase();
  const tariff = user.role === 'admin' ? 'Администратор' : 'Стандарт';

  return (
    <Sheet
      open={open}
      onClose={onClose}
      title="Профиль и безопасность"
      eyebrow="Аккаунт"
      subtitle="Данные аккаунта, вход без пароля, Telegram и тема оформления."
      variant="right"
      className="lk-sheet-profile"
      footer={
        <>
          <Btn variant="danger" icon="logout" onClick={onLogout}>
            Выйти
          </Btn>
          <span className="spacer" />
          <Btn variant="primary" onClick={onClose}>
            Готово
          </Btn>
        </>
      }
    >
      <div className="lk-profile-card">
        <span className="avatar avatar--lg" aria-hidden="true">
          {letter}
        </span>
        <div className="lk-profile-card__text">
          <div className="lk-profile-card__name">{user.login}</div>
          <div className="lk-profile-card__meta">
            <span>@{user.login}</span>
            <Badge tone="gold">{tariff}</Badge>
            <Badge tone={user.status === 'active' ? 'success' : 'warning'}>{user.status}</Badge>
          </div>
        </div>
      </div>

      <form
        className="field"
        onSubmit={(e) => {
          e.preventDefault();
          showToast('Сохранение отображаемого имени пока не поддерживается API (placeholder 444444)', 'info');
        }}
      >
        <label className="field__label" htmlFor="lk-display-name">
          Отображаемое имя
        </label>
        <div className="row row--nowrap">
          <input
            className="input"
            id="lk-display-name"
            name="displayName"
            value={displayName}
            onChange={(e) => setDisplayName(e.target.value)}
            autoComplete="name"
            maxLength={64}
          />
          <Btn variant="secondary" size="sm" type="submit">
            Сохранить
          </Btn>
        </div>
        <p className="field__hint">
          Поле-заглушка: в API пока нет эндпоинта смены отображаемого имени. Имя показывается в кабинете и не меняет
          логин и роль.
        </p>
      </form>

      <SecuritySettings compact />

      <div>
        <p className="lk-sheet-section-title" style={{ marginBottom: 8 }}>
          Тема оформления
        </p>
        <ThemeSwitch block />
        <p className="field__hint" style={{ marginTop: 7 }}>
          Keys — фирменная тёмная, Light — тёплый пергамент, Tide — классическая палитра Cluster.
        </p>
      </div>

      <NoticeBox tone="gold" title="Секреты не хранятся в браузере" icon="shield-check">
        Конфигурация запрашивается заново при каждом открытии и очищается при закрытии окна.
      </NoticeBox>

      <div className="lk-setting-list">
        <div className="lk-setting-row">
          <span className="lk-setting-row__icon" aria-hidden="true">
            <Icon name="key" />
          </span>
          <div className="lk-setting-row__text">
            <strong>MCP-токены</strong>
            <span>444444 активных · 444444 отозвано · lorem ipsum</span>
          </div>
          <Btn
            variant="ghost"
            size="sm"
            onClick={() => showToast('Раздел MCP-токенов: lorem ipsum 444444 — API пока не реализован', 'key')}
          >
            Открыть
          </Btn>
        </div>
      </div>
    </Sheet>
  );
}

/* ------------------------------------------------------------------ */
/* Оплата (заглушка, API биллинга отсутствует)                         */
/* ------------------------------------------------------------------ */

export function PaySheet({
  open,
  onClose,
  user,
}: {
  open: boolean;
  onClose: () => void;
  user: MeResponse;
}) {
  const [amount, setAmount] = useState('444444');
  const [note, setNote] = useState('');
  const tariff = user.role === 'admin' ? 'Администратор' : 'Стандарт';

  const submit = (e: FormEvent) => {
    e.preventDefault();
    showToast('API оплаты ещё не реализован — заявка не отправлена (lorem ipsum 444444)', 'info');
    onClose();
  };

  return (
    <Sheet
      open={open}
      onClose={onClose}
      title="Оплатить взнос"
      eyebrow="Оплата"
      subtitle={`Тариф «${tariff}» · Lorem ipsum 444444`}
      variant="bottom"
      footer={
        <>
          <Btn variant="ghost" onClick={onClose}>
            Отмена
          </Btn>
          <Btn variant="primary" type="submit" form="lk-pay-form" icon="check">
            Отправить на проверку
          </Btn>
        </>
      }
    >
      <form className="form-grid" id="lk-pay-form" onSubmit={submit} noValidate>
        <div className="field">
          <label className="field__label" htmlFor="lk-pay-amount">
            Сумма <span className="optional">рекомендуемая — 444444 ₮</span>
          </label>
          <div className="lk-pay-field">
            <input
              className="input nums"
              id="lk-pay-amount"
              name="amount"
              inputMode="decimal"
              value={amount}
              onChange={(e) => setAmount(e.target.value)}
              autoComplete="off"
            />
            <span className="lk-pay-field__cur" aria-hidden="true">
              ₮
            </span>
          </div>
          <p className="field__hint">Поле-заглушка: сумма и реквизиты заданы lorem ipsum / 444444 до подключения биллинга.</p>
        </div>
        <div className="field">
          <label className="field__label" htmlFor="lk-pay-note">
            Комментарий <span className="optional">необязательно</span>
          </label>
          <input
            className="input"
            id="lk-pay-note"
            name="note"
            type="text"
            placeholder="Например, перевод СБП в 14:40"
            maxLength={120}
            value={note}
            onChange={(e) => setNote(e.target.value)}
            autoComplete="off"
          />
        </div>
        <div className="secret-row">
          <code>Lorem ipsum · +7 (444) 444-44-44</code>
        </div>
        <NoticeBox icon="info">{PLACEHOLDER_LOREM}</NoticeBox>
      </form>
    </Sheet>
  );
}
