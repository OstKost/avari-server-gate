import { useCallback, useEffect, useRef, useState } from 'react';
import { useAuth } from '../../auth/AuthContext';
import { useStepUp } from '../../auth/StepUpContext';
import { isApiError } from '../../api/errors';
import type { MCPAction, MCPToken, MCPTokenCreatedResponse } from '../../api/types';
import { Badge, Btn, ErrorBanner, Icon, NoticeBox, Sheet, Spinner, copyToClipboard, showToast } from '../../ds/ui';
import { formatDateTime } from '../../lib/format';
import { buildMcpAgentPrompt } from '../../lib/mcpAgentPrompt';
import { mcpUrl, siteOrigin } from '../../lib/publicUrls';
import { ConfirmDialog } from '../ui';

export function TmaMcpSheet({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { api } = useAuth();
  const { runWithStepUp } = useStepUp();
  const MCP_URL = mcpUrl();
  const prompt = buildMcpAgentPrompt(siteOrigin());
  const [tokens, setTokens] = useState<MCPToken[]>([]);
  const [actions, setActions] = useState<MCPAction[]>([]);
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState<unknown>(null);
  const [name, setName] = useState('');
  const [createBusy, setCreateBusy] = useState(false);
  const [createError, setCreateError] = useState<unknown>(null);
  const [created, setCreated] = useState<MCPTokenCreatedResponse | null>(null);
  const [revokeTarget, setRevokeTarget] = useState<MCPToken | null>(null);
  const [busyId, setBusyId] = useState<string | null>(null);
  const [actionError, setActionError] = useState<unknown>(null);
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
      const [t, a] = await Promise.all([api.listMcpTokens(), api.listMcpActions()]);
      if (!mountedRef.current) return;
      setTokens(t.items);
      setActions(a.items);
    } catch (err) {
      if (mountedRef.current) setLoadError(err);
    } finally {
      if (mountedRef.current) setLoading(false);
    }
  }, [api]);

  useEffect(() => {
    if (!open) return;
    setLoading(true);
    void load();
  }, [open, load]);

  const createToken = async () => {
    const trimmed = name.trim();
    setCreateError(null);
    if (!trimmed) {
      setCreateError('Укажите название токена, например «Claude Code».');
      return;
    }
    setCreateBusy(true);
    try {
      const res = await api.createMcpToken(trimmed);
      if (!mountedRef.current) return;
      setCreated(res);
      setName('');
      showToast('MCP-токен создан — сохраните его сейчас', 'key');
      await load();
    } catch (err) {
      if (mountedRef.current) setCreateError(err);
    } finally {
      if (mountedRef.current) setCreateBusy(false);
    }
  };

  const revoke = async (id: string) => {
    setActionError(null);
    setBusyId(id);
    try {
      await api.revokeMcpToken(id);
      if (!mountedRef.current) return;
      if (created?.id === id) setCreated(null);
      showToast('MCP-токен отозван', 'trash');
      await load();
    } catch (err) {
      if (mountedRef.current) setActionError(err);
    } finally {
      if (mountedRef.current) setBusyId(null);
    }
  };

  const decide = async (action: MCPAction, decision: 'approve' | 'reject') => {
    setActionError(null);
    setBusyId(action.action_id);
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
        showToast(
          updated.export
            ? 'Экспорт одобрен: файл и QR доступны агенту через MCP resources; скачать ключ можно в разделе «Ключи»'
            : updated.tool === 'prepare_export_profile'
              ? 'Экспорт одобрен'
              : 'Операция по ключу запущена — статус в разделе «Ключи»',
          'check',
        );
      } else if (updated.status === 'failed') showToast(updated.error?.message ?? 'Не удалось выполнить действие', 'alert');
      else showToast('Заявка отклонена', 'check');
      await load();
    } catch (err) {
      if (mountedRef.current) {
        if (!(isApiError(err) && err.code === 'STEP_UP_REQUIRED')) setActionError(err);
        await load();
      }
    } finally {
      if (mountedRef.current) setBusyId(null);
    }
  };

  const pending = actions.filter((a) => a.status === 'pending');
  const activeTokens = tokens.filter((t) => t.active);

  return (
    <Sheet
      open={open}
      onClose={onClose}
      title="AI-агенты"
      eyebrow="MCP"
      subtitle="Токены, заявки на ключи, экспорт и инструкция для агента — без отдельной вкладки в меню."
      variant="bottom"
      footer={
        <Btn variant="primary" block onClick={onClose}>
          Готово
        </Btn>
      }
    >
      <div className="stack stack--sm" data-testid="tma-mcp-sheet">
        {loadError !== null && <ErrorBanner error={loadError} title="Не удалось загрузить MCP:" />}
        {actionError !== null && <ErrorBanner error={actionError} title="Действие не выполнено:" />}

        {pending.length > 0 && (
          <section className="stack stack--sm" aria-label="Заявки агентов">
            <div className="row row--between">
              <strong className="small">Заявки от агентов</strong>
              <Badge tone="warning">{pending.length} ждут решения</Badge>
            </div>
            {pending.map((a) => (
              <div key={a.action_id} className="tma-setting-row" data-testid={`tma-mcp-action-${a.action_id}`}>
                <div className="stack stack--sm grow">
                  <strong className="small">{a.summary}</strong>
                  <span className="muted small">до {formatDateTime(a.expires_at)}</span>
                  <div className="row row--wrap" style={{ gap: 6 }}>
                    <Btn
                      variant="primary"
                      size="sm"
                      icon="check"
                      busy={busyId === a.action_id}
                      onClick={() => void decide(a, 'approve')}
                    >
                      Подтвердить
                    </Btn>
                    <Btn
                      variant="ghost"
                      size="sm"
                      icon="close"
                      disabled={busyId === a.action_id}
                      onClick={() => void decide(a, 'reject')}
                    >
                      Отклонить
                    </Btn>
                  </div>
                </div>
              </div>
            ))}
          </section>
        )}

        <section className="stack stack--sm" aria-label="MCP-токены">
          <div className="row row--between">
            <strong className="small">MCP-токены</strong>
            <Badge tone={activeTokens.length ? 'success' : 'neutral'}>{activeTokens.length} активных</Badge>
          </div>
          <div className="field">
            <label className="field__label" htmlFor="tma-mcp-token-name">
              Название токена
            </label>
            <div className="row row--wrap" style={{ alignItems: 'flex-end' }}>
              <input
                className="input grow"
                id="tma-mcp-token-name"
                type="text"
                maxLength={64}
                placeholder="Например, Claude Code"
                value={name}
                onChange={(e) => setName(e.target.value)}
                disabled={createBusy}
                autoComplete="off"
              />
              <Btn variant="primary" size="sm" icon="plus" busy={createBusy} onClick={() => void createToken()}>
                Создать токен
              </Btn>
            </div>
            <p className="field__hint">
              URL сервера: <code>{MCP_URL}</code> · заголовок <code>Authorization: Bearer &lt;токен&gt;</code>
            </p>
          </div>
          {createError !== null && <ErrorBanner error={createError} title="Токен не создан:" />}
          {created && (
            <NoticeBox tone="gold" title="Сохраните токен — он больше не будет показан" icon="key">
              <div className="stack stack--sm">
                <code data-testid="tma-mcp-token-created" style={{ wordBreak: 'break-all' }}>
                  {created.token}
                </code>
                <div>
                  <Btn
                    variant="secondary"
                    size="sm"
                    icon="copy"
                    onClick={() => {
                      void copyToClipboard(created.token, 'Токен скопирован').then((ok) => {
                        if (!ok) showToast('Не удалось скопировать токен', 'alert');
                      });
                    }}
                  >
                    Скопировать токен
                  </Btn>
                </div>
              </div>
            </NoticeBox>
          )}
          {loading && tokens.length === 0 ? (
            <Spinner label="Загружаем MCP-токены…" />
          ) : tokens.length === 0 ? (
            <p className="muted small">Токенов пока нет.</p>
          ) : (
            <div className="tma-setting-group">
              {tokens.map((t) => (
                <div key={t.id} className="tma-setting-row" data-testid={`tma-mcp-token-${t.id}`}>
                  <span className="tma-setting-row__text">
                    <strong>
                      {t.name}{' '}
                      <Badge tone={t.active ? 'success' : 'neutral'}>
                        {t.active ? 'активен' : t.revoked_at ? 'отозван' : 'истёк'}
                      </Badge>
                    </strong>
                    <span>
                      до {formatDateTime(t.expires_at)} · {formatDateTime(t.last_used_at, 'не использовался')}
                    </span>
                  </span>
                  {t.active && (
                    <Btn
                      variant="ghost"
                      size="sm"
                      icon="trash"
                      busy={busyId === t.id}
                      onClick={() => setRevokeTarget(t)}
                    >
                      Отозвать
                    </Btn>
                  )}
                </div>
              ))}
            </div>
          )}
        </section>

        <section className="stack stack--sm" aria-label="Инструкция для агента">
          <strong className="small">Инструкция и промпт для агента</strong>
          <p className="muted small" style={{ margin: 0 }}>
            Отправьте агенту готовый промпт или ссылку на онлайн-инструкцию. Агент сам не подтверждает заявки и не
            получает секреты ключей.
          </p>
          <div className="row row--wrap">
            <Btn
              variant="secondary"
              size="sm"
              icon="copy"
              onClick={() => {
                void copyToClipboard(prompt, 'Промпт для агента скопирован').then((ok) => {
                  if (!ok) showToast('Не удалось скопировать промпт', 'alert');
                });
              }}
            >
              Скопировать промпт
            </Btn>
            <a className="btn btn--secondary btn--sm" href="/mcp-guide" target="_blank" rel="noreferrer">
              <Icon name="file" className="icon--sm" />
              Открыть инструкцию
            </a>
            <a className="btn btn--ghost btn--sm" href="/mcp-agent-prompt.txt" target="_blank" rel="noreferrer">
              <Icon name="terminal" className="icon--sm" />
              Текст .txt
            </a>
          </div>
        </section>

        <NoticeBox tone="info" title="Как получить ключ" icon="key">
          Агент готовит заявку (создать, ротировать, отозвать или выдать экспорт) → вы подтверждаете её здесь, в
          веб-кабинете или кнопкой в Telegram → агент получает результат. Для экспорта файл и QR приходят ботом, а также
          одноразово доступны агенту через MCP resources; в любой момент ключ можно скачать в разделе «Ключи».
        </NoticeBox>
      </div>

      {revokeTarget && (
        <ConfirmDialog
          title={`Отозвать MCP-токен «${revokeTarget.name}»?`}
          danger
          confirmLabel="Отозвать токен"
          busy={busyId === revokeTarget.id}
          onClose={() => setRevokeTarget(null)}
          onConfirm={() => {
            const target = revokeTarget;
            setRevokeTarget(null);
            void revoke(target.id);
          }}
        >
          <p>Токен сразу перестанет работать, а его ожидающие заявки будут отменены.</p>
        </ConfirmDialog>
      )}
    </Sheet>
  );
}
