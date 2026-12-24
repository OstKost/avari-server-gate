import { useCallback, useEffect, useRef, useState } from 'react';
import { useAuth, registerPasskeyWithApi } from '../auth/AuthContext';
import { AppLayout } from '../components/AppLayout';
import { Badge, Button, ConfirmDialog, ErrorBanner, Field, Notice, Spinner } from '../components/ui';
import { formatDateTime } from '../lib/format';
import { Link, Navigate } from '../lib/router';
import type { Passkey, TelegramDeepLinkResponse, TelegramLinkCodeResponse } from '../api/types';

export function SecurityPage() {
  const { api, status, user, refreshMe } = useAuth();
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
    if (status === 'authenticated' && user?.status === 'active') void loadPasskeys();
  }, [loadPasskeys, status, user?.status]);

  useEffect(() => {
    if (!deepLink || user?.telegram?.linked) return;
    const timer = window.setInterval(() => {
      void refreshMe();
    }, 2000);
    return () => window.clearInterval(timer);
  }, [deepLink, refreshMe, user?.telegram?.linked]);

  useEffect(() => {
    if (user?.telegram?.linked) setDeepLink(null);
  }, [user?.telegram?.linked]);

  if (status === 'loading') {
    return (
      <AppLayout active="security">
        <Spinner label="Загружаем настройки безопасности…" />
      </AppLayout>
    );
  }
  if (status !== 'authenticated' || !user) return <Navigate to="/login" />;
  if (user.status !== 'active') return <Navigate to="/start" />;

  const handleAddPasskey = async () => {
    setAddError(null);
    setAddBusy(true);
    try {
      await registerPasskeyWithApi(api, label.trim() || undefined);
      setLabel('');
      await loadPasskeys();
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
      setDeleteTarget(null);
      await loadPasskeys();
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
    <AppLayout active="security">
      <div className="page page-medium">
        <h1>Безопасность аккаунта</h1>

        <section className="card" aria-label="Passkey">
          <div className="section-head">
            <h2>Passkey</h2>
            <Badge tone="muted">WebAuthn</Badge>
          </div>
          <p className="muted">
            Passkey — дополнительный способ входа без пароля. Приватные ключи остаются на устройстве; сервер хранит
            только публичные данные.
          </p>
          {loading ? (
            <Spinner label="Загружаем passkey…" />
          ) : passkeys.length === 0 ? (
            <p className="muted">Passkey пока не добавлены.</p>
          ) : (
            <ul className="list">
              {passkeys.map((pk) => (
                <li key={pk.passkey_id} className="list-row">
                  <div>
                    <strong>{pk.label}</strong>
                    <div className="muted small">
                      Добавлен: {formatDateTime(pk.created_at)} · Последнее использование:{' '}
                      {formatDateTime(pk.last_used_at, 'не использовался')}
                    </div>
                  </div>
                  <Button variant="ghost" size="sm" onClick={() => setDeleteTarget(pk)}>
                    Удалить
                  </Button>
                </li>
              ))}
            </ul>
          )}
          {error !== null && <ErrorBanner error={error} />}
          <div className="form-inline">
            <Field label="Название нового passkey" htmlFor="passkey-label">
              <input
                id="passkey-label"
                type="text"
                maxLength={64}
                placeholder="Например, Ключ ноутбука"
                value={label}
                onChange={(e) => setLabel(e.target.value)}
                disabled={addBusy}
              />
            </Field>
            <Button onClick={() => void handleAddPasskey()} busy={addBusy}>
              Добавить passkey
            </Button>
          </div>
          {addError !== null && <ErrorBanner error={addError} title="Passkey не добавлен:" />}
        </section>

        <section className="card" aria-label="Привязка Telegram">
          <div className="section-head">
            <h2>Привязка Telegram</h2>
            {user.telegram?.linked ? <Badge tone="success">привязан</Badge> : <Badge tone="neutral">не привязан</Badge>}
          </div>
          <p className="muted">
            Привяжите Telegram одноразовой ссылкой через бота или кодом и свежим <code>initData</code> в Mini App.
            Автопривязка по username из профиля регистрации запрещена.
          </p>
          {user.telegram?.linked ? (
            <div className="linked-box">
              <p>
                Привязанный Telegram ID: <code>{user.telegram.telegram_user_id}</code>
                {user.telegram.telegram_username ? ` (@${user.telegram.telegram_username})` : ''}
                <br />
                <span className="muted small">Привязан: {formatDateTime(user.telegram.linked_at)}</span>
              </p>
              <Button variant="secondary" onClick={() => setUnlinkOpen(true)}>
                Отвязать Telegram
              </Button>
            </div>
          ) : (
            <p className="muted">Telegram ещё не привязан. Создайте одноразовый код и введите его в Telegram Mini App.</p>
          )}

          <div className="form-actions">
            <Button variant="secondary" onClick={() => void handleTelegramDeepLink()} busy={deepLinkBusy}>
              Привязать через Telegram
            </Button>
            <Button variant="secondary" onClick={() => void handleGenerateLinkCode()} busy={linkBusy}>
              Получить код привязки
            </Button>
          </div>
          {deepLinkError !== null && <ErrorBanner error={deepLinkError} title="Ссылка не создана:" />}
          {deepLink && !user.telegram?.linked && (
            <Notice tone="info" title="Подтвердите привязку в Telegram">
              Откройте бота и отправьте появившееся сообщение. Ссылка действует до {formatDateTime(deepLink.expires_at)}.{' '}
              <a href={deepLink.deep_link} target="_blank" rel="noreferrer">
                Открыть Telegram ещё раз
              </a>
            </Notice>
          )}
          {linkError !== null && <ErrorBanner error={linkError} title="Код не создан:" />}
          {linkCode && (
            <div className="one-time-code-box" role="status">
              <div className="section-head">
                <h3>Одноразовый код привязки</h3>
                <Badge tone="success">{linkCacheControl ?? 'no-store'}</Badge>
              </div>
              <code className="one-time-code" data-testid="telegram-link-code">
                {linkCode.code}
              </code>
              <p className="muted small">
                Действует до {formatDateTime(linkCode.expires_at)}. Код показывается один раз и хранится только в
                памяти страницы. Введите его в Telegram Mini App (раздел привязки) — после подтверждения Telegram ID
                появится здесь.
              </p>
              <Button
                variant="ghost"
                size="sm"
                onClick={() => {
                  setLinkCode(null);
                  setLinkCacheControl(null);
                }}
              >
                Скрыть код
              </Button>
            </div>
          )}
          {unlinkError !== null && <ErrorBanner error={unlinkError} title="Не удалось отвязать Telegram:" />}
          <p className="muted small">
            <Link to="/tma">Открыть Telegram Mini App</Link>
          </p>
        </section>

        <section className="card">
          <h2>Где хранятся секреты</h2>
          <Notice tone="info">
            Access JWT и CSRF-токен хранятся только в памяти вкладки; refresh — в HttpOnly/Secure/SameSite=Lax cookie.
            Секреты профилей запрашиваются через <code>POST /v1/profiles/{'{id}'}/secret</code> с{' '}
            <code>Cache-Control: no-store</code>, не попадают в localStorage/sessionStorage/URL и очищаются при
            закрытии карточки.
          </Notice>
        </section>
      </div>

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
    </AppLayout>
  );
}
