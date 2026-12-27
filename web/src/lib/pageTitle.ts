const APP = 'Avari Keys';
const ADMIN = 'Avari Server Gate';

const STATIC_TITLES: Record<string, string> = {
  '/': `${APP} — личный кабинет и ключи доступа`,
  '/mcp-guide': `MCP для AI-агентов — ${APP}`,
  '/login': `Вход — ${APP}`,
  '/start': `Доступ по заявке — ${APP}`,
  '/forgot': `Восстановление пароля — ${APP}`,
  '/reset': `Новый пароль — ${APP}`,
  '/tma': `Telegram Mini App — ${APP}`,
  '/app': `Мои ключи — ${APP}`,
  '/app/security': `Безопасность — ${APP}`,
  '/app/agents': `AI-агенты — ${APP}`,
  '/admin': `Админ-панель — ${ADMIN}`,
  '/admin/monitoring': `Мониторинг — ${ADMIN}`,
  '/admin/registrations': `Заявки — ${ADMIN}`,
  '/admin/users': `Пользователи — ${ADMIN}`,
  '/admin/mcp': `MCP — ${ADMIN}`,
  '/admin/pult': `Пульт — ${ADMIN}`,
  '/admin/nodes': `Узлы — ${ADMIN}`,
  '/admin/cascades': `Каскады — ${ADMIN}`,
  '/admin/operations': `Операции — ${ADMIN}`,
  '/admin/audit': `Аудит — ${ADMIN}`,
};

export function pageTitleFor(path: string): string {
  if (STATIC_TITLES[path]) return STATIC_TITLES[path];
  if (/^\/app\/profiles\/[^/]+$/.test(path)) return `Профиль — ${APP}`;
  return `Страница не найдена — ${APP}`;
}
