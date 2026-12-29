import { useEffect, useMemo, useState, useSyncExternalStore, type CSSProperties } from 'react';
import { Icon } from '../ds/ui';
import { usePageActive } from '../hooks/usePageActive';
import './Snowfall.css';

const FLAKE_COUNT = 20;
export const SNOWFALL_STORAGE_KEY = 'avari-snowfall-enabled';

const snowfallListeners = new Set<() => void>();

function readSnowfallEnabled(): boolean {
  try {
    return window.localStorage.getItem(SNOWFALL_STORAGE_KEY) !== '0';
  } catch {
    return true;
  }
}

function emitSnowfallChange(): void {
  snowfallListeners.forEach((listener) => listener());
}

export function setSnowfallEnabled(enabled: boolean): void {
  try {
    if (enabled) window.localStorage.removeItem(SNOWFALL_STORAGE_KEY);
    else window.localStorage.setItem(SNOWFALL_STORAGE_KEY, '0');
  } catch {
    // localStorage может быть недоступен — переключаем только текущую вкладку.
  }
  emitSnowfallChange();
}

function subscribeSnowfall(listener: () => void): () => void {
  snowfallListeners.add(listener);
  const onStorage = (event: StorageEvent) => {
    if (event.key === null || event.key === SNOWFALL_STORAGE_KEY) listener();
  };
  window.addEventListener('storage', onStorage);
  return () => {
    snowfallListeners.delete(listener);
    window.removeEventListener('storage', onStorage);
  };
}

export function useSnowfallEnabled(): boolean {
  return useSyncExternalStore(subscribeSnowfall, readSnowfallEnabled, () => true);
}

export function SnowfallToggle({ className }: { className?: string }) {
  const enabled = useSnowfallEnabled();
  return (
    <button
      type="button"
      className={`btn btn--icon btn--ghost snow-toggle${className ? ` ${className}` : ''}`}
      aria-label="Снежинки"
      aria-pressed={enabled}
      title={enabled ? 'Отключить снежинки' : 'Включить снежинки'}
      onClick={() => setSnowfallEnabled(!enabled)}
    >
      <Icon name="snowflake" />
    </button>
  );
}

interface Flake {
  left: number;
  size: number;
  duration: number;
  delay: number;
  drift: number;
  spin: number;
  sway: number;
  swayDuration: number;
  swayDelay: number;
  opacity: number;
}

/**
 * Новогодний снегопад: декабрь — 30 января включительно.
 * После 30 января слой автоматически перестаёт рендериться.
 */
export function isSnowfallActive(date: Date = new Date()): boolean {
  const month = date.getMonth();
  const day = date.getDate();
  if (month === 11) return day >= 1;
  if (month === 0) return day <= 30;
  return false;
}

function createFlakes(count: number): Flake[] {
  let seed = 20261231;
  const rand = () => {
    seed = (seed * 1664525 + 1013904223) >>> 0;
    return seed / 0x100000000;
  };

  return Array.from({ length: count }, () => {
    const duration = 10 + rand() * 14;
    const swayDuration = 2.4 + rand() * 2.8;
    return {
      left: rand() * 100,
      size: 9 + rand() * 13,
      duration,
      delay: -rand() * duration,
      drift: -70 + rand() * 140,
      spin: (rand() < 0.5 ? -1 : 1) * (180 + rand() * 540),
      sway: 14 + rand() * 26,
      swayDuration,
      swayDelay: -rand() * swayDuration,
      opacity: 0.28 + rand() * 0.42,
    };
  });
}

export function Snowfall({ now }: { now?: Date } = {}) {
  const [inSeason, setInSeason] = useState(() => isSnowfallActive(now ?? new Date()));
  const enabled = useSnowfallEnabled();
  const pageActive = usePageActive();

  useEffect(() => {
    if (now) {
      setInSeason(isSnowfallActive(now));
      return;
    }
    const check = () => setInSeason(isSnowfallActive(new Date()));
    check();
    const timer = window.setInterval(check, 60 * 60 * 1000);
    return () => window.clearInterval(timer);
  }, [now]);

  const flakes = useMemo(() => createFlakes(FLAKE_COUNT), []);

  // Скрытая/неактивная вкладка и ручное отключение полностью снимают слой:
  // CSS-анимации снежинок не должны крутиться в фоне.
  if (!inSeason || !enabled || !pageActive) return null;

  return (
    <div className="snowfall" aria-hidden="true" data-snowfall="">
      <div className="snowfall__viewport">
        {flakes.map((flake, index) => (
          <span
            key={index}
            className="snowfall__flake"
            style={
              {
                '--snow-left': `${flake.left.toFixed(2)}%`,
                '--snow-size': `${flake.size.toFixed(1)}px`,
                '--snow-duration': `${flake.duration.toFixed(2)}s`,
                '--snow-delay': `${flake.delay.toFixed(2)}s`,
                '--snow-drift': `${flake.drift.toFixed(1)}px`,
                '--snow-spin': `${flake.spin.toFixed(0)}deg`,
                '--snow-opacity': flake.opacity.toFixed(2),
                '--snow-sway': `${flake.sway.toFixed(1)}px`,
                '--snow-sway-duration': `${flake.swayDuration.toFixed(2)}s`,
                '--snow-sway-delay': `${flake.swayDelay.toFixed(2)}s`,
              } as CSSProperties
            }
          >
            <svg viewBox="0 0 24 24" focusable="false" aria-hidden="true">
              <g
                fill="none"
                stroke="currentColor"
                strokeWidth="1.5"
                strokeLinecap="round"
                strokeLinejoin="round"
              >
                <path d="M12 2v20M3.34 7l17.32 10M3.34 17 20.66 7" />
                <path d="m12 4.6-2.1-2.1M12 4.6l2.1-2.1M12 19.4l-2.1 2.1M12 19.4l2.1 2.1M5.2 8.2 2.4 7.6M5.2 8.2l-.5-2.7M18.8 15.8l2.8.6M18.8 15.8l.5 2.7M5.2 15.8l-2.8.6M5.2 15.8l-.5 2.7M18.8 8.2l2.8-.6M18.8 8.2l.5-2.7" />
              </g>
            </svg>
          </span>
        ))}
      </div>
    </div>
  );
}
