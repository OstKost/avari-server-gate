import { useCallback, useEffect, useRef, useState } from 'react';
import { useAuth, registerPasskeyWithApi } from '../../auth/AuthContext';
import type { Passkey, TelegramDeepLinkResponse, TelegramLinkCodeResponse } from '../../api/types';
import { formatDateTime } from '../../lib/format';
import { Badge, Btn, ErrorBanner, Icon, NoticeBox, showToast } from '../../ds/ui';
import { ConfirmDialog } from '../ui';
import { Link } from '../../lib/router';
import { PASSKEY_ORIGIN, passkeysAvailableOnHost } from '../../lib/publicUrls';
import { notifySecurityChanged } from '../../hooks/useSecuritySummary';

export function SecuritySettings({ compact = false }: { compact?: boolean }) {
  const { api, user, refreshMe } = useAuth();
  const passkeysAvailable = passkeysAvailableOnHost();
  const [passkeys, setPasskeys] = useState<Passkey[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<unknown>(null);
  const [label, setLabel] = useState('');
  const [addBusy, setAddBusy] = useState(false);
  const [addError, setAddError] = useState<unknown>(null);
  const [deleteTarget, setDeleteTarget] = useState<Passkey | null>(null);
  const [deleteBusy, setDeleteBusy] = useState(false);
  const [linkCode, setLinkCode] = useState<TelegramLinkCodeResponse | null>(null);
  const [linkCacheControl, setLinkCacheControl] = useState<string | null>(null);
  const [linkBusy, setLinkBusy] = useState(false);
  const [linkError, setLinkError] = useState<unknown>(null);
  const [deepLink, setDeepLink] = useState<TelegramDeepLinkResponse | null>(null);
  const [deepLinkBusy, setDeepLinkBusy] = useState(false);
  const [deepLinkError, setDeepLinkError] = useState<unknown>(null);
  const [unlinkOpen, setUnlinkOpen] = useState(false);
  const [unlinkBusy, setUnlinkBusy] = useState(false);
  const [unlinkError, setUnlinkError] = useState<unknown>(null);
  const [availabilityEnabled, setAvailabilityEnabled] = useState<boolean | null>(null);
  const [availabilityBusy, setAvailabilityBusy] = useState(false);
  const [availabilityError, setAvailabilityError] = useState<unknown>(null);
  const mountedRef = useRef(true);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const loadPasskeys = useCallback(async () => {
    setError(null);
    try {
      const res = await api.listMyPasskeys();
      if (mountedRef.current) setPasskeys(res.items);
    } catch (err) {
      if (mountedRef.current) setError(err);
    } finally {
      if (mountedRef.current) setLoading(false);
    }
  }, [api]);

  useEffect(() => {
    void loadPasskeys();
  }, [loadPasskeys]);

  useEffect(() => {
    if (!deepLink || user?.telegram?.linked) return;
    const timer = window.setInterval(() => void refreshMe(), 2000);
    return () => window.clearInterval(timer);
  }, [deepLink, refreshMe, user?.telegram?.linked]);

  useEffect(() => {
    if (user?.telegram?.linked) setDeepLink(null);
  }, [user?.telegram?.linked]);

  useEffect(() => {
    if (!user?.telegram?.linked) {
      setAvailabilityEnabled(null);
      return;
    }
    let cancelled = false;
    api
      .getAvailabilityNotifications()
      .then((res) => {
        if (!cancelled && mountedRef.current) setAvailabilityEnabled(res.enabled);
      })
      .catch((err) => {
        if (!cancelled && mountedRef.current) setAvailabilityError(err);
      });
    return () => {
      cancelled = true;
    };
  }, [api, user?.telegram?.linked]);

  const handleToggleAvailability = async () => {
    if (availabilityEnabled === null) return;
    setAvailabilityError(null);
    setAvailabilityBusy(true);
    try {
      const res = await api.updateAvailabilityNotifications(!availabilityEnabled);
      if (!mountedRef.current) return;
      setAvailabilityEnabled(res.enabled);
      showToast(res.enabled ? 'Уведомления о доступности включены' : 'Уведомления о доступности отключены', 'bell');
    } catch (err) {
      if (mountedRef.current) setAvailabilityError(err);
    } finally {
      if (mountedRef.current) setAvailabilityBusy(false);
    }
  };

  const handleAddPasskey = async () => {
    setAddError(null);
    setAddBusy(true);
    try {
      await registerPasskeyWithApi(api, label.trim() || undefined);
      setLabel('');
      await loadPasskeys();
      notifySecurityChanged();
      showToast('Passkey добавлен', 'fingerprint');
    } catch (err) {
      setAddError(err);
    } finally {
      setAddBusy(false);
    }
  };

  const handleDeletePasskey = async () => {
    if (!deleteTarget) return;
    setDeleteBusy(true);
    setError(null);
    try {
      await api.deleteMyPasskey(deleteTarget.passkey_id);
      showToast(`Passkey «${deleteTarget.label}» удалён`, 'trash');
      setDeleteTarget(null);
      await loadPasskeys();
      notifySecurityChanged();
    } catch (err) {
      setError(err);
      setDeleteTarget(null);
    } finally {
      setDeleteBusy(false);
    }
  };

  const handleGenerateLinkCode = async () => {
    setLinkError(null);
    setLinkBusy(true);
    try {
      const res = await api.createTelegramLinkCode();
      if (!mountedRef.current) return;
      setLinkCode(res.data);
      setLinkCacheControl(res.cacheControl);
    } catch (err) {
      setLinkError(err);
    } finally {
      setLinkBusy(false);
    }
  };

  const handleTelegramDeepLink = async () => {
    setDeepLinkError(null);
    setDeepLinkBusy(true);
    try {
      const res = await api.createTelegramDeepLink();
      if (!mountedRef.current) return;
      setDeepLink(res);
      window.open(res.deep_link, '_blank', 'noopener,noreferrer');
    } catch (err) {
      setDeepLinkError(err);
    } finally {
      setDeepLinkBusy(false);
    }
  };

  const handleUnlink = async () => {
    setUnlinkBusy(true);
    setUnlinkError(null);
    try {
      await api.unlinkTelegram();
      showToast('Telegram отвязан', 'send');
      setUnlinkOpen(false);
      setLinkCode(null);
      setLinkCacheControl(null);
      await refreshMe();
    } catch (err) {
      setUnlinkError(err);
      setUnlinkOpen(false);
    } finally {
      setUnlinkBusy(false);
    }
  };

  return (
    <div className="stack">
      <section aria-label="Passkey" className="stack stack--sm">
        <div className="row row--between">
          <p className="lk-sheet-section-title">Вход без пароля · Passkey</p>
          <Badge tone="neutral">WebAuthn</Badge>
        </div>
        {loading ? (
          <p className="muted small">Загружаем passkey…</p>
        ) : passkeys.length === 0 ? (
          <p className="muted small">Passkey пока не добавлены.</p>
        ) : (
          <ul className="lk-setting-list" style={{ margin: 0, padding: 0, listStyle: 'none' }}>
            {passkeys.map((pk) => (
              <li key={pk.passkey_id} className="lk-setting-row">
                <span className="lk-setting-row__icon" aria-hidden="true">
                  <Icon name="fingerprint" />
                </span>
                <div className="lk-setting-row__text">
                  <strong>{pk.label}</strong>
                  <span>
                    Добавлен: {formatDateTime(pk.created_at)} · Последнее использование:{' '}
                    {formatDateTime(pk.last_used_at, 'не использовался')}
                  </span>
                </div>
                <Btn variant="ghost" size="sm" onClick={() => setDeleteTarget(pk)}>
                  Удалить
                </Btn>
              </li>
            ))}
          </ul>
        )}
        {error !== null && <ErrorBanner error={error} />}
        {passkeysAvailable ? (
          <>
            <div className="row row--wrap" style={{ alignItems: 'flex-end' }}>
              <div className="field grow">
                <label className="field__label" htmlFor="passkey-label">
                  Название нового passkey
                </label>
                <input
                  className="input"
                  id="passkey-label"
                  type="text"
                  maxLength={64}
                  placeholder="Например, Ключ ноутбука"
                  value={label}
                  onChange={(e) => setLabel(e.target.value)}
                  disabled={addBusy}
                />
              </div>
              <Btn variant={compact ? 'secondary' : 'primary'} onClick={() => void handleAddPasskey()} busy={addBusy}>
                <Icon name="plus" className="icon--sm" />
                Добавить passkey
              </Btn>
            </div>
            {addError !== null && <ErrorBanner error={addError} title="Passkey не добавлен:" />}
          </>
        ) : (
          <p className="muted small" style={{ margin: 0 }}>
            Добавление новых passkey доступно на <a href={`${PASSKEY_ORIGIN}/app/security`}>cp.avari.dev</a>. Уже
            добавленные passkey можно удалить здесь.
          </p>
        )}
      </section>

      <section aria-label="Привязка Telegram" className="stack stack--sm">
        <div className="row row--between">
          <p className="lk-sheet-section-title">Telegram</p>
          {user?.telegram?.linked ? <Badge tone="success">привязан</Badge> : <Badge tone="neutral">не привязан</Badge>}
        </div>
        {user?.telegram?.linked ? (
          <div className="lk-setting-list">
            <div className="lk-setting-row">
              <span className="lk-setting-row__icon" aria-hidden="true">
                <Icon name="send" />
              </span>
              <div className="lk-setting-row__text">
                <strong>
                  Telegram ID: <code>{user.telegram.telegram_user_id}</code>
                  {user.telegram.telegram_username ? ` (@${user.telegram.telegram_username})` : ''}
                </strong>
                <span>Привязан: {formatDateTime(user.telegram.linked_at)}</span>
              </div>
              <Btn variant="ghost" size="sm" onClick={() => setUnlinkOpen(true)}>
                Отвязать Telegram
              </Btn>
            </div>
            <div className="lk-setting-row">
              <span className="lk-setting-row__icon" aria-hidden="true">
                <Icon name="bell" />
              </span>
              <div className="lk-setting-row__text">
                <strong>Уведомления о доступности серверов</strong>
                <span>
                  {availabilityEnabled === null
                    ? 'Загружаем настройку…'
                    : availabilityEnabled
                      ? 'Включены: сообщения о недоступности и восстановлении серверов.'
                      : 'Отключены: сообщения о доступности серверов не отправляются.'}
                </span>
              </div>
              <Btn
                variant="ghost"
                size="sm"
                onClick={() => void handleToggleAvailability()}
                busy={availabilityBusy}
                disabled={availabilityEnabled === null}
              >
                {availabilityEnabled ? 'Отключить' : 'Включить'}
              </Btn>
            </div>
          </div>
        ) : (
          <p className="muted small">
            Telegram ещё не привязан. Создайте одноразовый код и введите его в Telegram Mini App.
          </p>
        )}
        <div className="row row--wrap">
          <Btn variant="secondary" size="sm" onClick={() => void handleTelegramDeepLink()} busy={deepLinkBusy}>
            Привязать через Telegram
          </Btn>
          <Btn variant="secondary" size="sm" onClick={() => void handleGenerateLinkCode()} busy={linkBusy}>
            Получить код привязки
          </Btn>
        </div>
        {deepLinkError !== null && <ErrorBanner error={deepLinkError} title="Ссылка не создана:" />}
        {deepLink && !user?.telegram?.linked && (
          <NoticeBox tone="info" title="Подтвердите привязку в Telegram" icon="send">
            Откройте бота и отправьте появившееся сообщение. Ссылка действует до {formatDateTime(deepLink.expires_at)}.{' '}
            <a href={deepLink.deep_link} target="_blank" rel="noreferrer">
              Открыть Telegram ещё раз
            </a>
          </NoticeBox>
        )}
        {linkError !== null && <ErrorBanner error={linkError} title="Код не создан:" />}
        {linkCode && (
          <div className="one-time-code-box" role="status">
            <div className="row row--between">
              <strong>Одноразовый код привязки</strong>
              <Badge tone="success">{linkCacheControl ?? 'no-store'}</Badge>
            </div>
            <code className="one-time-code" data-testid="telegram-link-code">
              {linkCode.code}
            </code>
            <p className="muted small" style={{ margin: 0 }}>
              Действует до {formatDateTime(linkCode.expires_at)}. Код показывается один раз и хранится только в памяти
              страницы. Введите его в Telegram Mini App — после подтверждения Telegram ID появится здесь.
            </p>
            <div>
              <Btn
                variant="ghost"
                size="sm"
                onClick={() => {
                  setLinkCode(null);
                  setLinkCacheControl(null);
                }}
              >
                Скрыть код
              </Btn>
            </div>
          </div>
        )}
        {availabilityError !== null && <ErrorBanner error={availabilityError} title="Не удалось изменить уведомления:" />}
        {unlinkError !== null && <ErrorBanner error={unlinkError} title="Не удалось отвязать Telegram:" />}
        {!compact && (
          <p className="muted small" style={{ margin: 0 }}>
            <Link to="/tma">Открыть Telegram Mini App</Link>
          </p>
        )}
      </section>

      {deleteTarget && (
        <ConfirmDialog
          title="Удалить passkey?"
          danger
          confirmLabel="Удалить"
          busy={deleteBusy}
          onClose={() => setDeleteTarget(null)}
          onConfirm={() => void handleDeletePasskey()}
        >
          <p>Passkey «{deleteTarget.label}» будет удалён. Вход по паролю останется доступен.</p>
        </ConfirmDialog>
      )}
      {unlinkOpen && (
        <ConfirmDialog
          title="Отвязать Telegram?"
          danger
          confirmLabel="Отвязать"
          busy={unlinkBusy}
          onClose={() => setUnlinkOpen(false)}
          onConfirm={() => void handleUnlink()}
        >
          <p>
            После отвязки вход в Telegram Mini App для этого Telegram ID станет недоступен до новой привязки по коду.
            Веб-кабинет продолжит работать.
          </p>
        </ConfirmDialog>
      )}
    </div>
  );
}
