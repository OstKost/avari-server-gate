import { useEffect, useRef } from 'react';
import { isPageActiveNow, watchPageActivity } from '../../hooks/usePageActive';

/**
 * Живое «поле сигнала» в hero: сетка вертикальных штрихов, реагирующая на курсор.
 * Рисуется на canvas без внешних ассетов и учитывает палитру активной темы.
 */
export function SignalField({ className }: { className?: string }) {
  const ref = useRef<HTMLCanvasElement>(null);

  useEffect(() => {
    const canvas = ref.current;
    if (!canvas) return;
    // jsdom не реализует canvas 2D; в тестах поле сигнала не нужно.
    if (typeof navigator !== 'undefined' && /jsdom/i.test(navigator.userAgent)) return;
    const ctx = canvas.getContext('2d');
    if (!ctx) return;

    const reduced =
      typeof window.matchMedia === 'function' && window.matchMedia('(prefers-reduced-motion: reduce)').matches;

    let accent = '#D9B96E';
    let teal = '#6EA8C4';
    let bright = '#F7E5B2';

    const readColors = () => {
      try {
        const styles = getComputedStyle(document.documentElement);
        accent = styles.getPropertyValue('--color-accent').trim() || accent;
        teal = styles.getPropertyValue('--color-action-secondary').trim() || teal;
        bright = styles.getPropertyValue('--color-action-primary-hover').trim() || accent;
      } catch {
        // jsdom / отсутствие стилей — остаются значения по умолчанию
      }
    };
    readColors();

    const pointer = { x: -9999, y: -9999, active: 0 };
    const smooth = { x: -9999, y: -9999, strength: 0 };
    let frame = 0;
    let last = 0;
    let inView = typeof IntersectionObserver === 'undefined';
    let pageActive = isPageActiveNow();
    let width = 1;
    let height = 1;
    let dpr = 1;

    const resizeCanvas = () => {
      const rect = canvas.getBoundingClientRect();
      width = Math.max(1, rect.width || canvas.clientWidth || 1);
      height = Math.max(1, rect.height || canvas.clientHeight || 1);
      dpr = Math.min(2, window.devicePixelRatio || 1);
      const pixelWidth = Math.round(width * dpr);
      const pixelHeight = Math.round(height * dpr);
      if (canvas.width !== pixelWidth || canvas.height !== pixelHeight) {
        canvas.width = pixelWidth;
        canvas.height = pixelHeight;
      }
    };

    const draw = (now: number) => {
      const w = width;
      const h = height;
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      ctx.clearRect(0, 0, w, h);
      ctx.lineCap = 'round';
      ctx.lineWidth = 2.2;

      if (smooth.x < -5000) {
        smooth.x = pointer.x;
        smooth.y = pointer.y;
      } else {
        smooth.x += (pointer.x - smooth.x) * 0.14;
        smooth.y += (pointer.y - smooth.y) * 0.14;
      }
      smooth.strength += (pointer.active - smooth.strength) * 0.08;

      const t = now / 1000;
      const radius = Math.min(230, Math.max(140, w * 0.24));
      const stepX = 18;
      const stepY = 24;

      for (let y = 20; y < h - 8; y += stepY) {
        for (let x = 12 + (Math.round(y / stepY) % 2) * (stepX / 2); x < w - 8; x += stepX) {
          const nx = x / w;
          const ny = y / h;
          // Плотнее у правого края (за формой входа) и мягко тает слева под заголовком.
          const field = Math.min(1, Math.max(0, (nx - 0.18) / 0.5));
          const vertical = Math.min(
            1,
            Math.max(0, 1 - Math.abs(ny - 0.5) * 1.55),
            Math.min(1, (h - y) / 110 + 0.15),
          );
          const baseFade = Math.min(1, Math.max(0, field * vertical));
          const dx = x - smooth.x;
          const dy = y - smooth.y;
          const dist = Math.hypot(dx, dy);
          const hover = smooth.strength > 0.01 && dist < radius ? (1 - dist / radius) ** 2 * smooth.strength : 0;
          if (baseFade <= 0.01 && hover <= 0.02) continue;

          const wave =
            Math.sin(x * 0.026 + t * 1.4 + y * 0.012) * 0.5 +
            Math.cos(x * 0.061 - t * 1.9 + y * 0.021) * 0.32 +
            Math.sin(y * 0.055 + t * 0.9) * 0.28;
          const signal = Math.max(0, wave * 0.5 + 0.16) + hover * 1.15;
          const bar = 2 + 17 * Math.min(1.6, signal);
          const alpha = Math.min(1, Math.max(baseFade * (0.14 + signal * 0.42), hover * 0.85));
          ctx.globalAlpha = alpha;
          if (hover > 0.42 || signal > 0.86) ctx.strokeStyle = bright;
          else if (signal > 0.56) ctx.strokeStyle = accent;
          else ctx.strokeStyle = teal;
          ctx.beginPath();
          ctx.moveTo(x, y - bar / 2);
          ctx.lineTo(x, y + bar / 2);
          ctx.stroke();
        }
      }
      ctx.globalAlpha = 1;
    };

    const stop = () => {
      if (frame) cancelAnimationFrame(frame);
      frame = 0;
    };

    const loop = (now: number) => {
      frame = 0;
      if (reduced || !inView || !pageActive) return;
      if (now - last < 36) {
        frame = requestAnimationFrame(loop);
        return;
      }
      last = now;
      draw(now);
      if (inView && pageActive) frame = requestAnimationFrame(loop);
    };

    const start = () => {
      if (reduced || frame !== 0 || !inView || !pageActive) return;
      last = performance.now();
      draw(last);
      frame = requestAnimationFrame(loop);
    };

    const onMove = (e: PointerEvent) => {
      const rect = canvas.getBoundingClientRect();
      pointer.x = e.clientX - rect.left;
      pointer.y = e.clientY - rect.top;
      pointer.active = 1;
    };
    const onLeave = () => {
      pointer.active = 0;
    };

    const themeObserver =
      typeof MutationObserver === 'function'
        ? new MutationObserver(() => {
            readColors();
            if (reduced) draw(performance.now());
          })
        : null;
    themeObserver?.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] });

    let resizeObserver: ResizeObserver | null = null;
    const onResize = () => {
      resizeCanvas();
      if (reduced || (inView && pageActive)) draw(performance.now());
    };
    if (typeof ResizeObserver !== 'undefined') {
      resizeObserver = new ResizeObserver(onResize);
      resizeObserver.observe(canvas);
    } else {
      window.addEventListener('resize', onResize);
    }

    let intersectionObserver: IntersectionObserver | null = null;
    let unwatchPage: (() => void) | null = null;
    if (!reduced) {
      if (typeof IntersectionObserver !== 'undefined') {
        intersectionObserver = new IntersectionObserver(
          (entries) => {
            const entry = entries[entries.length - 1];
            const next = entry ? entry.isIntersecting : false;
            if (next === inView) return;
            inView = next;
            if (inView) start();
            else stop();
          },
          { threshold: 0 },
        );
        intersectionObserver.observe(canvas);
      }
      window.addEventListener('pointermove', onMove, { passive: true });
      window.addEventListener('pointerleave', onLeave);
      unwatchPage = watchPageActivity((active) => {
        pageActive = active;
        if (active) start();
        else stop();
      });
    }

    resizeCanvas();
    if (reduced) draw(performance.now());
    else if (typeof IntersectionObserver === 'undefined') start();

    return () => {
      stop();
      intersectionObserver?.disconnect();
      unwatchPage?.();
      resizeObserver?.disconnect();
      if (!resizeObserver) window.removeEventListener('resize', onResize);
      themeObserver?.disconnect();
      window.removeEventListener('pointermove', onMove);
      window.removeEventListener('pointerleave', onLeave);
    };
  }, []);

  return <canvas ref={ref} className={className} aria-hidden="true" />;
}
