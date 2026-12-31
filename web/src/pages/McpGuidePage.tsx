import { AppLayout } from '../components/AppLayout';
import { Badge, Btn, Icon, NoticeBox, copyToClipboard, showToast } from '../ds/ui';
import { buildMcpAgentPrompt } from '../lib/mcpAgentPrompt';
import { mcpPromptUrl, mcpUrl, siteOrigin } from '../lib/publicUrls';
import { Link } from '../lib/router';

const TOOLS: Array<{ name: string; what: string }> = [
  { name: 'get_me', what: 'логин, роль, статус аккаунта и квоты' },
  { name: 'list_profiles', what: 'ваши VPN-ключи без секретов' },
  { name: 'get_availability', what: 'доступные протоколы, маршруты и серверы' },
  { name: 'get_operation', what: 'статус операции создания ключа' },
  { name: 'prepare_create_profile', what: 'подготовить заявку на новый ключ (ключ ещё не создаётся)' },
  { name: 'get_action', what: 'статус заявки: подтверждена, отклонена, истекла или ошибка' },
];

export function McpGuidePage() {
  const MCP_URL = mcpUrl();
  const MCP_PROMPT_URL = mcpPromptUrl();
  const claudeCommand = `claude mcp add --transport http avari ${MCP_URL} --header "Authorization: Bearer $AVARI_MCP_TOKEN"`;
  const jsonConfig = JSON.stringify({
    mcpServers: {
      avari: { url: MCP_URL, headers: { Authorization: 'Bearer <MCP-токен>' } },
    },
  }, null, 2);
  const prompt = buildMcpAgentPrompt(siteOrigin());
  const copy = (text: string, message: string) => {
    void copyToClipboard(text, message).then((ok) => {
      if (!ok) showToast('Не удалось скопировать — выделите текст вручную', 'alert');
    });
  };

  return (
    <AppLayout active={null}>
      <div className="page page-medium stack">
        <div className="auth-hero">
          <p className="eyebrow">MCP · Инструкция</p>
          <h1>Подключение AI-агента к Avari</h1>
          <p>
            Эта страница доступна онлайн без входа: её можно открыть самому или отправить ссылку агенту. Агент
            подключается по MCP, помогает выбрать параметры ключа и просит вас подтвердить создание в веб-кабинете.
          </p>
          <div className="row row--wrap">
            <Link to="/app/agents" className="btn btn--primary btn--sm">
              <Icon name="sparkles" className="icon--sm" />
              Создать MCP-токен в кабинете
            </Link>
            <Btn
              variant="secondary"
              size="sm"
              icon="copy"
              onClick={() => copy(prompt, 'Промпт для агента скопирован')}
            >
              Скопировать промпт для агента
            </Btn>
            <a className="btn btn--ghost btn--sm" href="/mcp-agent-prompt.txt" target="_blank" rel="noreferrer">
              <Icon name="file" className="icon--sm" />
              Открыть текст промпта
            </a>
          </div>
        </div>

        <section className="card stack" aria-labelledby="mcp-guide-connect">
          <h2 id="mcp-guide-connect">1. Подключение</h2>
          <div className="stack stack--sm">
            <p style={{ margin: 0 }}>
              <strong>URL сервера:</strong> <code>{MCP_URL}</code>
              <br />
              <strong>Транспорт:</strong> Streamable HTTP (JSON-RPC 2.0, <code>POST /mcp</code>, без SSE)
              <br />
              <strong>Заголовок:</strong> <code>Authorization: Bearer &lt;MCP-токен&gt;</code>
            </p>
            <ol className="mcp-guide-steps">
              <li>
                Откройте <Link to="/app/agents">«AI-агенты»</Link> в веб-кабинете и нажмите «Создать токен».
                Скопируйте токен <code>avm_…</code> — он показывается один раз.
              </li>
              <li>
                Добавьте MCP-сервер в клиент. Для Claude Code:
                <pre className="mcp-guide-code" tabIndex={0} aria-label="Команда Claude Code"><code>{claudeCommand}</code></pre>
                <Btn variant="secondary" size="sm" icon="copy" onClick={() => copy(claudeCommand, 'Команда скопирована')}>
                  Скопировать команду
                </Btn>
                <p>Для Cursor и других клиентов с JSON-конфигом:</p>
                <pre className="mcp-guide-code" tabIndex={0} aria-label="Пример конфигурации JSON"><code>{jsonConfig}</code></pre>
                <Btn variant="secondary" size="sm" icon="copy" onClick={() => copy(jsonConfig, 'JSON скопирован')}>
                  Скопировать JSON
                </Btn>
              </li>
              <li>
                Перезапустите клиент или откройте новый чат. Агент должен увидеть инструменты <code>get_me</code>,{' '}
                <code>list_profiles</code>, <code>get_availability</code>, <code>get_operation</code>,{' '}
                <code>prepare_create_profile</code>, <code>get_action</code>.
              </li>
            </ol>
          </div>
          <NoticeBox tone="warning" title="Токен — это доступ к вашим ключам" icon="shield-alert">
            Не отправляйте токен в публичные чаты и не коммитьте его в git. Если токен случайно раскрыт — отзовите его
            на странице «AI-агенты» и создайте новый: отзыв действует сразу.
          </NoticeBox>
        </section>

        <section className="card stack" aria-labelledby="mcp-guide-prompt">
          <div className="row row--between row--wrap">
            <h2 id="mcp-guide-prompt" style={{ margin: 0 }}>
              2. Промпт для агента
            </h2>
            <Badge tone="info">онлайн</Badge>
          </div>
          <p className="muted small" style={{ margin: 0 }}>
            Скопируйте текст ниже и отправьте своему агенту. Он подскажет, как получить токен, проверит подключение и
            поможет создать ключ. Прямая ссылка для агента:{' '}
            <a href={MCP_PROMPT_URL} target="_blank" rel="noreferrer">
              {MCP_PROMPT_URL}
            </a>
          </p>
          <pre className="mcp-guide-prompt" data-testid="mcp-agent-prompt-text">
            {prompt}
          </pre>
          <div className="row row--wrap">
            <Btn
              variant="primary"
              size="sm"
              icon="copy"
              onClick={() => copy(prompt, 'Промпт для агента скопирован')}
            >
              Скопировать промпт
            </Btn>
            <a className="btn btn--secondary btn--sm" href="/mcp-agent-prompt.txt" target="_blank" rel="noreferrer">
              <Icon name="file" className="icon--sm" />
              Открыть .txt
            </a>
          </div>
        </section>

        <section className="card stack" aria-labelledby="mcp-guide-key">
          <h2 id="mcp-guide-key">3. Как получить VPN-ключ</h2>
          <ol className="mcp-guide-steps">
            <li>
              Попросите агента: «Покажи доступные протоколы и создай ключ для ноутбука». Агент вызовет{' '}
              <code>get_me</code>, <code>list_profiles</code> и <code>get_availability</code>, затем{' '}
              <code>prepare_create_profile</code>.
            </li>
            <li>
              <code>prepare_create_profile</code> ничего не создаёт — он формирует заявку. Откройте{' '}
              <Link to="/app/agents">«AI-агенты» → «Заявки от агентов»</Link>, проверьте описание (название, протокол,
              маршрут) и нажмите «Подтвердить» или «Отклонить». Только вы можете подтвердить заявку.
            </li>
            <li>
              После подтверждения агент через <code>get_action</code> и <code>get_operation</code> увидит статус
              создания профиля. Это может занять до минуты.
            </li>
            <li>
              <strong>Секрет и QR через MCP не передаются.</strong> Откройте{' '}
              <Link to="/app">«Мои ключи»</Link>, найдите ключ и нажмите «Подключиться» (или «Подробнее» → «Показать QR
              и скачать»), чтобы скачать <code>.conf</code>/QR или скопировать ссылку.
            </li>
          </ol>
        </section>

        <section className="card stack" aria-labelledby="mcp-guide-tools">
          <h2 id="mcp-guide-tools">4. Что доступно агенту</h2>
          <ul className="mcp-guide-tools">
            {TOOLS.map((tool) => (
              <li key={tool.name}>
                <code>{tool.name}</code> — {tool.what}
              </li>
            ))}
          </ul>
          <p className="muted small" style={{ margin: 0 }}>
            Ротация, отзыв профилей, экспорт секретов, админские действия и подтверждение заявок через MCP недоступны —
            для этого используйте веб-кабинет.
          </p>
        </section>

        <NoticeBox tone="info" title="Нужно создать токен?" icon="key">
          <Link to="/app/agents">Перейти в «AI-агенты»</Link> — там же можно отозвать токен и посмотреть историю
          заявок.
        </NoticeBox>
      </div>
    </AppLayout>
  );
}
