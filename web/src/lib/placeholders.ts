/**
 * Заглушки для блоков, под которые в OpenAPI Control Plane пока нет контракта.
 * Все значения намеренно фиктивные: lorem ipsum и 444444.
 */
export const PLACEHOLDER_NUM = '444444';
export const PLACEHOLDER_TARIFF = '444444 ₮';
export const PLACEHOLDER_DATE = '444444';
export const PLACEHOLDER_LOREM =
  'Lorem ipsum dolor sit amet, consectetur adipiscing elit, sed do eiusmod tempor incididunt ut labore et dolore magna aliqua.';
export const PLACEHOLDER_LOREM_SHORT = 'Lorem ipsum dolor sit amet, consectetur adipiscing elit.';
export const PLACEHOLDER_CODE = '444444';

export const PLACEHOLDER_BREAKDOWN = [
  { label: 'Профили · 444444%', value: '444444 ₮', percent: 44, tone: 'gold' as const },
  { label: 'Серверы · 444444%', value: '444444 ₮', percent: 44, tone: 'teal' as const },
  { label: 'Трафик · 444444%', value: '444444 ₮', percent: 44, tone: 'success' as const },
];

export const PLACEHOLDER_PAYMENTS = [
  { title: 'Lorem ipsum dolor sit amet · 444444', date: '444444', amount: '444444 ₮', status: 'warning' as const, note: 'На проверке' },
  { title: 'Lorem ipsum dolor sit amet · 444444', date: '444444', amount: '444444 ₮', status: 'success' as const, note: 'Подтверждён' },
  { title: 'Lorem ipsum dolor sit amet · 444444', date: '444444', amount: '444444 ₮', status: 'danger' as const, note: 'Отклонён' },
];

export const PLACEHOLDER_REQUISITES = [
  { label: 'Получатель', value: 'Lorem ipsum dolor sit amet' },
  { label: 'Банк', value: 'Lorem ipsum' },
  { label: 'Телефон СБП', value: '+7 (444) 444-44-44' },
  { label: 'Назначение', value: 'Lorem ipsum 444444' },
];

export const PLACEHOLDER_DAYS = 444444;
export const PLACEHOLDER_TRAFFIC = `${PLACEHOLDER_NUM} ГБ`;
