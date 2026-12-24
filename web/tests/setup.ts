import '@testing-library/jest-dom/vitest';
import { afterEach, vi } from 'vitest';
import { cleanup, configure } from '@testing-library/react';

configure({ asyncUtilTimeout: 4000 });

// jsdom не реализует scrollTo; Router вызывает его при навигации.
window.scrollTo = () => {};

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  // Очищаем только не-HttpOnly cookies (csrf), чтобы тесты не влияли друг на друга.
  for (const part of document.cookie.split(';')) {
    const name = part.split('=')[0]?.trim();
    if (name) document.cookie = `${name}=; Path=/; Max-Age=0`;
  }
  localStorage.clear();
  sessionStorage.clear();
});
