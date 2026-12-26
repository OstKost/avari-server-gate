import { useEffect } from 'react';

/** Навешивает класс на <body> (lk-body / ad-body / tma-body) на время жизни экрана. */
export function useBodyClass(className: string) {
  useEffect(() => {
    document.body.classList.add(className);
    return () => {
      document.body.classList.remove(className);
    };
  }, [className]);
}
