import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';

/**
 * Переезжающая «пилюля» для .tabs / .segmented / .theme-switch.
 * Рендерим <span className="ui-indicator" aria-hidden="true" /> первым ребёнком группы
 * и на каждом изменении activeKey измеряем активный элемент, плавно перенося индикатор.
 */
export function useSlidingIndicator<T extends HTMLElement = HTMLDivElement>(activeKey: string) {
  const [group, setGroup] = useState<T | null>(null);
  const indicatorRef = useRef<HTMLSpanElement | null>(null);
  const lastKeyRef = useRef<string | null>(null);
  const groupRef = useCallback((node: T | null) => setGroup(node), []);

  const update = useCallback(
    (animate: boolean) => {
      const indicator = indicatorRef.current;
      if (!group || !indicator) return;
      const controls = Array.from(group.children).filter(
        (el): el is HTMLElement => el.tagName === 'BUTTON' || el.tagName === 'A',
      );
      const active = controls.find(
        (b) =>
          b.classList.contains('is-active') ||
          b.getAttribute('aria-selected') === 'true' ||
          b.getAttribute('aria-pressed') === 'true',
      );
      if (!active) {
        indicator.style.opacity = '0';
        lastKeyRef.current = null;
        return;
      }
      const gr = group.getBoundingClientRect();
      const ar = active.getBoundingClientRect();
      if (!ar.width || !ar.height) {
        indicator.style.opacity = '0';
        lastKeyRef.current = activeKey;
        return;
      }
      const x = ar.left - gr.left - group.clientLeft;
      const y = ar.top - gr.top - group.clientTop;
      const changed = lastKeyRef.current !== activeKey;
      const snap = !animate || lastKeyRef.current === null || !changed;
      if (snap) indicator.style.transition = 'none';
      indicator.style.width = `${ar.width}px`;
      indicator.style.height = `${ar.height}px`;
      indicator.style.transform = `translate3d(${x}px, ${y}px, 0)`;
      indicator.style.opacity = '1';
      if (snap) {
        void indicator.offsetWidth;
        indicator.style.transition = '';
      }
      lastKeyRef.current = activeKey;
    },
    [activeKey, group],
  );

  const updateRef = useRef(update);
  useLayoutEffect(() => {
    updateRef.current = update;
    update(true);
  }, [update]);

  useEffect(() => {
    if (!group) return;
    const remeasure = () => updateRef.current(false);
    const ro = typeof ResizeObserver !== 'undefined' ? new ResizeObserver(remeasure) : null;
    ro?.observe(group);
    window.addEventListener('resize', remeasure);
    let cancelled = false;
    if (typeof document !== 'undefined' && document.fonts?.ready) {
      document.fonts.ready
        .then(() => {
          if (!cancelled) remeasure();
        })
        .catch(() => undefined);
    }
    return () => {
      cancelled = true;
      ro?.disconnect();
      window.removeEventListener('resize', remeasure);
    };
  }, [group]);

  return { groupRef, indicatorRef };
}
