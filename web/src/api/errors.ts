import type { ErrorCode, ErrorResponse } from './types';

/** Код ошибки API; `NETWORK_ERROR`/`UNKNOWN` — клиентские. */
export type ClientErrorCode = ErrorCode | 'NETWORK_ERROR' | 'UNKNOWN';

export class ApiError extends Error {
  readonly status: number;
  readonly code: ClientErrorCode;
  readonly requestId?: string;
  readonly details?: unknown;
  readonly retryAfter?: number;

  constructor(init: {
    status: number;
    code: ClientErrorCode;
    message: string;
    requestId?: string;
    details?: unknown;
    retryAfter?: number;
  }) {
    super(init.message);
    this.name = 'ApiError';
    this.status = init.status;
    this.code = init.code;
    this.requestId = init.requestId;
    this.details = init.details;
    this.retryAfter = init.retryAfter;
  }
}

export function isApiError(err: unknown): err is ApiError {
  return err instanceof ApiError;
}

export function parseRetryAfter(value: string | null | undefined, now = Date.now()): number | undefined {
  if (!value) return undefined;
  const trimmed = value.trim();
  if (/^\d+$/.test(trimmed)) return Number.parseInt(trimmed, 10);
  const date = Date.parse(trimmed);
  if (Number.isNaN(date)) return undefined;
  return Math.max(0, Math.ceil((date - now) / 1000));
}

export function parseErrorResponse(body: unknown): ErrorResponse['error'] | null {
  if (!body || typeof body !== 'object') return null;
  const error = (body as { error?: unknown }).error;
  if (!error || typeof error !== 'object') return null;
  const e = error as Record<string, unknown>;
  if (typeof e.code !== 'string' || typeof e.message !== 'string') return null;
  return {
    code: e.code as ErrorCode,
    message: e.message,
    request_id: typeof e.request_id === 'string' ? e.request_id : '',
    details: (e.details ?? null) as ErrorResponse['error']['details'],
  };
}

const CODE_MESSAGES: Partial<Record<ClientErrorCode, string>> = {
  NETWORK_ERROR: 'Нет связи с сервером Avari Keys. Проверьте подключение и повторите попытку.',
  VALIDATION_ERROR: 'Проверьте правильность заполнения полей.',
  UNAUTHENTICATED: 'Требуется вход.',
  INVALID_CREDENTIALS: 'Неверный логин или пароль.',
  INVALID_INIT_DATA: 'Данные Telegram недействительны или устарели. Откройте Mini App заново.',
  INVALID_CODE: 'Неверный или просроченный одноразовый код.',
  SESSION_EXPIRED: 'Сессия истекла. Войдите снова.',
  REFRESH_REUSE_DETECTED: 'Сессия отозвана из-за повторного использования токена. Войдите снова.',
  STEP_UP_REQUIRED: 'Требуется подтверждение личности (step-up) для этого действия.',
  APPROVAL_REQUIRED: 'Аккаунт ещё не одобрен администратором.',
  ADMIN_ONLY: 'Действие доступно только администратору.',
  FORBIDDEN: 'Доступ запрещён.',
  TELEGRAM_NOT_LINKED: 'Telegram ID не привязан к веб-аккаунту. Получите код в веб-кабинете и привяжите Telegram.',
  TELEGRAM_ALREADY_LINKED: 'Этот Telegram ID уже привязан к другому аккаунту.',
  TELEGRAM_DELIVERY_FAILED: 'Не удалось отправить подтверждение в Telegram. Подтвердите действие паролем или passkey.',
  USERNAME_TAKEN: 'Логин уже занят.',
  RATE_LIMITED: 'Слишком много запросов. Повторите позже.',
  NOT_FOUND: 'Ресурс не найден.',
  REGISTRATION_NOT_FOUND: 'Заявка не найдена.',
  PROFILE_NOT_FOUND: 'Профиль не найден.',
  OPERATION_NOT_FOUND: 'Операция не найдена.',
  NODE_NOT_FOUND: 'Узел не найден.',
  USER_NOT_FOUND: 'Пользователь не найден.',
  PASSKEY_NOT_FOUND: 'Passkey не найден.',
  PROFILE_QUOTA_EXCEEDED: 'Превышена квота профилей (до 99 активных, до 99 на протокол).',
  NODE_CAPACITY_EXCEEDED: 'На выбранном узле закончилась ёмкость. Выберите другой узел или протокол.',
  NO_ELIGIBLE_NODE: 'Нет доступного подходящего узла для этого профиля.',
  CASCADE_UNAVAILABLE: 'Каскад сейчас недоступен. Можно создать прямой (direct) профиль.',
  SECRET_UNAVAILABLE: 'Секрет профиля временно недоступен.',
  NODE_UNAVAILABLE: 'Сервер недоступен. Попробуйте позже; уже выданные профили не затронуты.',
  OPERATION_PENDING: 'Операция по профилю ещё выполняется. Секрет временно недоступен.',
  CREDENTIAL_CONFLICT: 'Конфликт состояния credential. Обновите страницу.',
  REVISION_CONFLICT: 'Данные уже изменены другим действием. Обновите страницу и повторите.',
  IDEMPOTENCY_CONFLICT: 'Повторный запрос с другим содержимым. Обновите страницу.',
  REGISTRATION_ALREADY_DECIDED: 'Заявка уже обработана.',
  REGISTRATION_NOT_APPROVED: 'Заявка ещё не одобрена.',
  MCP_TOKEN_NOT_FOUND: 'MCP-токен не найден. Обновите список.',
  MCP_ACTION_NOT_FOUND: 'Заявка агента не найдена. Обновите список.',
  MCP_ACTION_EXPIRED: 'Срок действия заявки истёк или токен был отозван. Попросите агента создать заявку заново.',
  MCP_ACTION_CONFLICT: 'Заявка уже обработана или её состояние изменилось. Обновите список.',
  MCP_PENDING_LIMIT: 'Слишком много заявок агента в ожидании подтверждения. Подтвердите или отклоните их.',
  INTERNAL_ERROR: 'Внутренняя ошибка сервера. Попробуйте повторить действие позже.',
  UNKNOWN: 'Не удалось выполнить запрос.',
};

/** Человекочитаемое сообщение об ошибке на русском; никогда не содержит секретов. */
export function errorMessage(err: unknown): string {
  if (!isApiError(err)) return CODE_MESSAGES.UNKNOWN!;
  const base = CODE_MESSAGES[err.code];
  if (err.code === 'RATE_LIMITED') {
    const wait = err.retryAfter !== undefined ? ` Повторите через ${err.retryAfter} с.` : '';
    return `${base}${wait}`;
  }
  if (base) {
    // Для части кодов полезно показать серверное пояснение (например, причина отклонения).
    if (
      ['VALIDATION_ERROR', 'CASCADE_UNAVAILABLE', 'NO_ELIGIBLE_NODE', 'NODE_UNAVAILABLE', 'OPERATION_PENDING', 'SECRET_UNAVAILABLE'].includes(
        err.code,
      ) &&
      err.message
    ) {
      return `${base} (${err.message})`;
    }
    return base;
  }
  return err.message || CODE_MESSAGES.UNKNOWN!;
}
