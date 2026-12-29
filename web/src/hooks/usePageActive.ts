import { useEffect, useState } from 'react';

function hasWindowFocus(): boolean {
  if (typeof document === 'undefined') return false;
  if (typeof document.hasFocus !== 'function') return true;
  try {
    return document.hasFocus();
  } catch {
    return true;
  }
}

/** Вкладка видима и окно в фокусе: фоновые анимации можно не крутить. */
export function isPageActiveNow(): boolean {
  if (typeof document === 'undefined') return false;
  if (document.visibilityState === 'hidden') return false;
  return hasWindowFocus();
}

/**
 * Подписка на видимость вкладки и фокус окна.
 * Обработчик вызывается только при изменении состояния активности.
 */
export function watchPageActivity(onChange: (active: boolean) => void): () => void {
  if (typeof document === 'undefined' || typeof window === 'undefined') return () => {};
  let focused = hasWindowFocus();
  let current = document.visibilityState !== 'hidden' && focused;

  const emit = () => {
    const next = document.visibilityState !== 'hidden' && focused;
    if (next === current) return;
    current = next;
    onChange(next);
  };
  const onFocus = () => {
    focused = true;
    emit();
  };
  const onBlur = () => {
    focused = false;
    emit();
  };
  const onVisibility = () => {
    if (document.visibilityState !== 'hidden') focused = hasWindowFocus();
    emit();
  };

  document.addEventListener('visibilitychange', onVisibility);
  window.addEventListener('focus', onFocus);
  window.addEventListener('blur', onBlur);
  return () => {
    document.removeEventListener('visibilitychange', onVisibility);
    window.removeEventListener('focus', onFocus);
    window.removeEventListener('blur', onBlur);
  };
}

export function usePageActive(): boolean {
  const [active, setActive] = useState(() => isPageActiveNow());
  useEffect(() => {
    setActive(isPageActiveNow());
    return watchPageActivity(setActive);
  }, []);
  return active;
}
