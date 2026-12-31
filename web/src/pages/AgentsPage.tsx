import { AnimatedDetails } from '../ds/disclosure';
import { useCallback, useEffect, useRef, useState } from 'react';
import { useAuth } from '../auth/AuthContext';
import { useStepUp } from '../auth/StepUpContext';
import { isApiError } from '../api/errors';
import type { MCPAction, MCPActionStatus, MCPToken, MCPTokenCreatedResponse } from '../api/types';
import { ProfileSheet } from '../components/lk/LkSheets';
import { LkShell, type LkView } from '../components/lk/LkShell';
import { ConfirmDialog } from '../components/ui';
import {
  Badge,
  Btn,
  Chip,
  ErrorBanner,
  Icon,
  NoticeBox,
  Spinner,
  copyToClipboard,
  showToast,
} from '../ds/ui';
import { formatDateTime } from '../lib/format';
import { buildMcpAgentPrompt } from '../lib/mcpAgentPrompt';
import { mcpUrl, siteOrigin } from '../lib/publicUrls';
import { Navigate, useRouter } from '../lib/router';

const ACTION_STATUS: Record<MCPActionStatus, { label: string; tone: 'warning' | 'success' | 'danger' | 'neutral' | 'info' }> = {
  pending: { label: 'Ждёт подтверждения', tone: 'warning' },
  accepted: { label: 'Подтверждена — профиль создаётся', tone: 'success' },
  failed: { label: 'Ошибка выполнения', tone: 'danger' },
  rejected: { label: 'Отклонена', tone: 'neutral' },
  expired: { label: 'Истекла', tone: 'neutral' },
};

function tokenTone(t: MCPToken): 'success' | 'neutral' | 'danger' {
  if (t.active) return 'success';
  if (t.revoked_at) return 'neutral';
  return 'danger';
}

function tokenStatus(t: MCPToken): string {
  if (t.active) return 'активен';
  if (t.revoked_at) return 'отозван';
  return 'истёк';
}

export function AgentsPage() {
  const { api, status, user, logout } = useAuth();
  const { runWithStepUp } = useStepUp();
  const { navigate } = useRouter();
  const MCP_URL = mcpUrl();
  const MCP_GUIDE_URL = `${siteOrigin()}/mcp-guide`;
  const prompt = buildMcpAgentPrompt(siteOrigin());
  const [tokens, setTokens] = useState<MCPToken[]>([]);
  const [actions, setActions] = useState<MCPAction[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<unknown>(null);

  const [tokenName, setTokenName] = useState('');
  const [createBusy, setCreateBusy] = useState(false);
  const [createError, setCreateError] = useState<unknown>(null);
  const [created, setCreated] = useState<MCPTokenCreatedResponse | null>(null);
  const [revokeTarget, setRevokeTarget] = useState<MCPToken | null>(null);
  const [revokeBusy, setRevokeBusy] = useState<string | null>(null);
  const [revokeError, setRevokeError] = useState<unknown>(null);

  const [actionBusy, setActionBusy] = useState<string | null>(null);
  const [actionError, setActionError] = useState<unknown>(null);
  const [profileOpen, setProfileOpen] = useState(false);
  const mountedRef = useRef(true);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const load = useCallback(async () => {
    setLoadError(null);
    try {
      const [tokensRes, actionsRes] = await Promise.all([api.listMcpTokens(), api.listMcpActions()]);
      if (!mountedRef.current) return;
      setTokens(tokensRes.items);
      setActions(actionsRes.items);
    } catch (err) {
      if (mountedRef.current) setLoadError(err);
    } finally {
      if (mountedRef.current) setLoading(false);
    }
  }, [api]);

  useEffect(() => {
    if (status === 'authenticated' && user?.status === 'active') void load();
  }, [load, status, user?.status]);

  if (status === 'loading') {
    return (
      <div className="lk-body" style={{ minHeight: '100vh', display: 'grid', placeItems: 'center' }}>
        <Spinner label="Загружаем AI-агентов…" />
      </div>
    );
  }
  if (status !== 'authenticated' || !user) return <Navigate to="/login" />;
  if (user.status !== 'active') return <Navigate to="/start" />;

  const pendingCount = actions.filter((a) => a.status === 'pending').length;
  const activeTokens = tokens.filter((t) => t.active).length;

  const handleLogout = () => {
    void logout().then(() => navigate('/login', { replace: true }));
  };

  const handleView = (next: LkView) => {
    if (next === 'agents') return;
    if (next === 'security') navigate('/app/security');
    else if (next === 'keys') navigate('/app');
    else navigate(`/app#${next}`);
  };

  const handleCreate = async () => {
    const name = tokenName.trim();
    setCreateError(null);
    if (!name) {
      setCreateError('Укажите название токена, например «Claude Code».');
      return;
    }
    setCreateBusy(true);
    try {
      const res = await api.createMcpToken(name);
      if (!mountedRef.current) return;
      setCreated(res);
      setTokenName('');
      showToast('MCP-токен создан — сохраните его сейчас', 'key');
      await load();
    } catch (err) {
      if (mountedRef.current) setCreateError(err);
    } finally {
      if (mountedRef.current) setCreateBusy(false);
    }
  };

  const handleRevoke = async (id: string) => {
    setRevokeError(null);
    setRevokeBusy(id);
    try {
      await api.revokeMcpToken(id);
      if (!mountedRef.current) return;
      if (created?.id === id) setCreated(null);
      showToast('MCP-токен отозван', 'trash');
      await load();
    } catch (err) {
      if (mountedRef.current) setRevokeError(err);
    } finally {
      if (mountedRef.current) setRevokeBusy(null);
    }
  };

  const handleDecision = async (action: MCPAction, decision: 'approve' | 'reject') => {
    setActionError(null);
    setActionBusy(action.action_id);
    try {
      const updated =
        decision === 'approve'
          ? await runWithStepUp(
              () => api.approveMcpAction(action.action_id),
              `Подтвердить заявку агента: ${action.summary}`,
            )
          : await api.rejectMcpAction(action.action_id);
      if (!mountedRef.current) return;
      if (updated.status === 'accepted') {
        showToast('Профиль создаётся — статус в разделе «Мои ключи»', 'check');
      } else if (updated.status === 'failed') {
        showToast(updated.error?.message ?? 'Не удалось создать профиль', 'alert');
      } else {
        showToast('Заявка отклонена', 'check');
      }
      await load();
    } catch (err) {
      if (mountedRef.current) {
        if (!(isApiError(err) && err.code === 'STEP_UP_REQUIRED')) setActionError(err);
        await load();
      }
    } finally {
      if (mountedRef.current) setActionBusy(null);
    }
  };

  return (
    <>
      <LkShell
        view="agents"
        onView={handleView}
        user={user}
        onOpenProfile={() => setProfileOpen(true)}
        onLogout={handleLogout}
        onRefresh={() => void load()}
        refreshing={loading}
      >
        <div className="lk-view lk-grid">
          <div className="lk-feed">
            <div className="lk-greeting">
              <div>
                <p className="eyebrow">MCP · AI-агенты</p>
                <h1 id="lk-agents-title">Подключение AI-агентов</h1>
                <p>
                  Создайте персональный токен и подключите Claude Code, Cursor или собственного MCP-агента. Агент видит
                  только ваши профили и может запросить создание ключа — оно выполняется после вашего подтверждения.
                </p>
              </div>
              <Badge tone={pendingCount > 0 ? 'warning' : activeTokens > 0 ? 'success' : 'neutral'} dot>
                {pendingCount > 0 ? `${pendingCount} ждут решения` : activeTokens > 0 ? 'MCP активен' : 'MCP не подключён'}
              </Badge>
            </div>

            {loadError !== null && <ErrorBanner error={loadError} title="Не удалось загрузить данные:" />}

            <section className="card stack" id="mcp-token-section" aria-labelledby="mcp-token-create-title">
              <div className="row row--between row--wrap">
                <div>
                  <p className="lk-sheet-section-title" id="mcp-token-create-title">
                    MCP-токен
                  </p>
                  <p className="muted small" style={{ margin: 0 }}>
                    URL сервера: <code>{MCP_URL}</code> · заголовок <code>Authorization: Bearer &lt;токен&gt;</code>
                  </p>
                </div>
                <Badge tone={activeTokens > 0 ? 'success' : 'neutral'}>{activeTokens} активных</Badge>
              </div>

              <div className="row row--wrap" style={{ alignItems: 'flex-end' }}>
                <div className="field grow">
                  <label className="field__label" htmlFor="mcp-token-name">
                    Название токена
                  </label>
                  <input
                    className="input"
                    id="mcp-token-name"
                    type="text"
                    maxLength={64}
                    placeholder="Например, Claude Code"
                    value={tokenName}
                    onChange={(e) => setTokenName(e.target.value)}
                    disabled={createBusy}
                    autoComplete="off"
                  />
                </div>
                <Btn variant="primary" icon="plus" busy={createBusy} onClick={() => void handleCreate()}>
                  Создать токен
                </Btn>
              </div>
              {createError !== null && <ErrorBanner error={createError} title="Токен не создан:" />}

              <div className="mcp-guide-box" data-testid="mcp-setup-guide">
                <div className="row row--between row--wrap" style={{ alignItems: 'center' }}>
                  <strong>Инструкция и промпт для агента</strong>
                  <Badge tone="info">онлайн</Badge>
                </div>
                <p className="muted small" style={{ margin: 0 }}>
                  Отправьте агенту готовый промпт: он подскажет, как создать токен, проверит подключение и поможет
                  получить ключ. Полная инструкция доступна онлайн:{' '}
                  <a href="/mcp-guide" target="_blank" rel="noreferrer">
                    {MCP_GUIDE_URL}
                  </a>
                  , прямая ссылка для агента:{' '}
                  <a href="/mcp-agent-prompt.txt" target="_blank" rel="noreferrer">
                    /mcp-agent-prompt.txt
                  </a>
                  .
                </p>
                <div className="row row--wrap">
                  <a className="btn btn--secondary btn--sm" href="/mcp-guide" target="_blank" rel="noreferrer">
                    <Icon name="file" className="icon--sm" />
                    Открыть инструкцию
                  </a>
                  <Btn
                    variant="primary"
                    size="sm"
                    icon="copy"
                    onClick={() => {
                      void copyToClipboard(prompt, 'Промпт для агента скопирован').then((ok) => {
                        if (!ok) showToast('Не удалось скопировать промпт', 'alert');
                      });
                    }}
                  >
                    Скопировать промпт для агента
                  </Btn>
                </div>
                <AnimatedDetails className="mcp-guide-details">
                  <summary>Показать текст промпта</summary>
                  <pre className="mcp-guide-prompt" data-testid="mcp-agent-prompt-preview">
                    {prompt}
                  </pre>
                </AnimatedDetails>
              </div>

              {created && (
                <NoticeBox tone="gold" title="Сохраните токен — он больше не будет показан" icon="key">
                  <div className="stack stack--sm">
                    <code data-testid="mcp-token-created" style={{ wordBreak: 'break-all' }}>
                      {created.token}
                    </code>
                    <div className="row row--wrap">
                      <Btn
                        variant="secondary"
                        size="sm"
                        icon="copy"
                        onClick={() => {
                          void copyToClipboard(created.token, 'Токен скопирован').then((ok) => {
                            if (!ok) showToast('Не удалось скопировать — выделите токен вручную', 'alert');
                          });
                        }}
                      >
                        Скопировать токен
                      </Btn>
                    </div>
                    <p className="muted small" style={{ margin: 0 }}>
                      Claude Code:{' '}
                      <code>claude mcp add --transport http avari {MCP_URL} --header "Authorization: Bearer YOUR_TOKEN"</code>
                      . Для Cursor добавьте сервер с тем же URL и заголовком. Токен действует 90 дней; после отзыва он
                      сразу перестаёт работать.
                    </p>
                  </div>
                </NoticeBox>
              )}
            </section>

            <section className="card stack" aria-labelledby="mcp-tokens-title">
              <div className="row row--between">
                <p className="lk-sheet-section-title" id="mcp-tokens-title">
                  Мои токены
                </p>
              </div>
              {revokeError !== null && <ErrorBanner error={revokeError} title="Не удалось отозвать токен:" />}
              {loading ? (
                <p className="muted small">Загружаем токены…</p>
              ) : tokens.length === 0 ? (
                <p className="muted small">Токенов пока нет. Создайте первый, чтобы подключить агента.</p>
              ) : (
                <ul className="lk-setting-list" style={{ margin: 0, padding: 0, listStyle: 'none' }}>
                  {tokens.map((t) => (
                    <li key={t.id} className="lk-setting-row" data-testid={`mcp-token-${t.id}`}>
                      <span className="lk-setting-row__icon" aria-hidden="true">
                        <Icon name="key" />
                      </span>
                      <div className="lk-setting-row__text">
                        <strong>
                          {t.name} <Badge tone={tokenTone(t)}>{tokenStatus(t)}</Badge>
                        </strong>
                        <span>
                          Создан {formatDateTime(t.created_at)} · до {formatDateTime(t.expires_at)} · последнее
                          использование {formatDateTime(t.last_used_at, 'не использовался')}
                        </span>
                      </div>
                      {t.active && (
                        <Btn
                          variant="ghost"
                          size="sm"
                          icon="trash"
                          busy={revokeBusy === t.id}
                          onClick={() => setRevokeTarget(t)}
                        >
                          Отозвать
                        </Btn>
                      )}
                    </li>
                  ))}
                </ul>
              )}
            </section>

            <section className="card stack" aria-labelledby="mcp-actions-title">
              <div className="row row--between row--wrap">
                <div>
                  <p className="lk-sheet-section-title" id="mcp-actions-title">
                    Заявки от агентов
                  </p>
                  <p className="muted small" style={{ margin: 0 }}>
                    Агент не может изменить ключи сам: он готовит заявку, а вы подтверждаете или отклоняете её здесь
                    (или кнопкой в Telegram, если аккаунт привязан).
                  </p>
                </div>
                <Badge tone={pendingCount > 0 ? 'warning' : 'neutral'}>{pendingCount} ждут решения</Badge>
              </div>
              {actionError !== null && <ErrorBanner error={actionError} title="Заявка не выполнена:" />}
              {!loading && actions.length === 0 ? (
                <p className="muted small">
                  Заявок пока нет. Когда агент вызовет prepare_create_profile, заявка появится здесь.
                </p>
              ) : (
                <ul className="lk-setting-list" style={{ margin: 0, padding: 0, listStyle: 'none' }}>
                  {actions.map((a) => {
                    const st = ACTION_STATUS[a.status] ?? { label: a.status, tone: 'neutral' as const };
                    return (
                      <li key={a.action_id} className="lk-setting-row" data-testid={`mcp-action-${a.action_id}`}>
                        <span className="lk-setting-row__icon" aria-hidden="true">
                          <Icon name={a.status === 'pending' ? 'clock' : 'key'} />
                        </span>
                        <div className="lk-setting-row__text">
                          <strong>
                            {a.summary} <Badge tone={st.tone}>{st.label}</Badge>
                          </strong>
                          <span>
                            Создана {formatDateTime(a.created_at)} · до {formatDateTime(a.expires_at)}
                            {a.decided_at ? ` · решение ${formatDateTime(a.decided_at)}` : ''}
                          </span>
                          {a.status === 'accepted' && a.operation_id && (
                            <span>
                              Профиль <code>{a.profile_id}</code> · операция <code>{a.operation_id}</code> — статус в
                              разделе <a href="/app">«Мои ключи»</a>.
                            </span>
                          )}
                          {a.status === 'accepted' && a.export && (
                            <span data-testid={`mcp-export-${a.action_id}`}>
                              Экспорт <code>{a.export.filename}</code> · {a.export.size} Б ·{' '}
                              {a.export.qr_available ? 'с QR' : 'без QR'} · действует до{' '}
                              {formatDateTime(a.export.expires_at)}. Агент получает файл одноразово через MCP
                              resources; вы также можете скачать ключ в разделе <a href="/app">«Мои ключи»</a>.
                            </span>
                          )}
                          {a.status === 'failed' && a.error && (
                            <span>
                              Ошибка: {a.error.message} (<code>{a.error.code}</code>)
                            </span>
                          )}
                        </div>
                        {a.status === 'pending' && (
                          <div className="row row--wrap" style={{ gap: 6 }}>
                            <Btn
                              variant="primary"
                              size="sm"
                              icon="check"
                              busy={actionBusy === a.action_id}
                              onClick={() => void handleDecision(a, 'approve')}
                            >
                              Подтвердить
                            </Btn>
                            <Btn
                              variant="ghost"
                              size="sm"
                              icon="close"
                              disabled={actionBusy === a.action_id}
                              onClick={() => void handleDecision(a, 'reject')}
                            >
                              Отклонить
                            </Btn>
                          </div>
                        )}
                      </li>
                    );
                  })}
                </ul>
              )}
            </section>
          </div>

          <aside className="lk-rail" aria-label="Сводка MCP">
            <section className="card">
              <h2 className="rail-title">
                MCP <Chip tone="gold">AI-агенты</Chip>
              </h2>
              <div className="lk-summary-grid">
                <div className="lk-summary-stat">
                  <strong>{activeTokens}</strong>
                  <span>Активных токенов</span>
                </div>
                <div className="lk-summary-stat">
                  <strong>{pendingCount}</strong>
                  <span>Ждут подтверждения</span>
                </div>
              </div>
              <Btn variant="secondary" size="sm" block icon="file" onClick={() => navigate('/mcp-guide')}>
                Открыть инструкцию
              </Btn>
              <Btn
                variant="secondary"
                size="sm"
                block
                icon="copy"
                onClick={() => {
                  void copyToClipboard(prompt, 'Промпт для агента скопирован').then((ok) => {
                    if (!ok) showToast('Не удалось скопировать промпт', 'alert');
                  });
                }}
              >
                Скопировать промпт
              </Btn>
            </section>

            <section className="card">
              <h2 className="rail-title">Безопасность MCP</h2>
              <ul className="small muted" style={{ margin: '0 0 12px', paddingLeft: 18, display: 'grid', gap: 6 }}>
                <li>Токен показывается один раз и хранится только как хеш.</li>
                <li>Агент не получает секреты, QR и конфигурации ключей.</li>
                <li>Заявки на создание ключа подтверждаете только вы в этом разделе.</li>
                <li>Отзыв токена сразу закрывает доступ и отменяет его ожидающие заявки.</li>
              </ul>
              <Btn variant="ghost" size="sm" block icon="shield-check" onClick={() => navigate('/app/security')}>
                Безопасность аккаунта
              </Btn>
            </section>
          </aside>
        </div>
      </LkShell>

      <ProfileSheet
        open={profileOpen}
        onClose={() => setProfileOpen(false)}
        user={user}
        onLogout={handleLogout}
        onOpenMcp={() =>
          window.requestAnimationFrame(() =>
            document.getElementById('mcp-token-section')?.scrollIntoView({ behavior: 'smooth', block: 'start' }),
          )
        }
      />

      {revokeTarget && (
        <ConfirmDialog
          title={`Отозвать MCP-токен «${revokeTarget.name}»?`}
          danger
          confirmLabel="Отозвать токен"
          busy={revokeBusy === revokeTarget.id}
          onClose={() => setRevokeTarget(null)}
          onConfirm={() => {
            const target = revokeTarget;
            setRevokeTarget(null);
            void handleRevoke(target.id);
          }}
        >
          <p>
            Токен сразу перестанет работать, а его ожидающие заявки будут отменены. Это действие нельзя отменить — при
            необходимости создайте новый токен.
          </p>
        </ConfirmDialog>
      )}
    </>
  );
}
