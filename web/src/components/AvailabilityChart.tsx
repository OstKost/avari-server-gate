import { useEffect, useMemo, useState } from 'react';
import { useAuth } from '../auth/AuthContext';
import type { AvailabilityHistory } from '../api/types';
import { useSlidingIndicator } from '../hooks/useSlidingIndicator';

import './availabilityChart.css';

const series = [
  { key: 'healthy', label: 'Доступны', color: 'var(--color-status-success)' },
  { key: 'degraded', label: 'Частично', color: 'var(--color-status-warning)', dash: '6 3' },
  { key: 'unhealthy', label: 'Недоступны', color: 'var(--color-status-danger)', dash: '2 3' },
  { key: 'unknown', label: 'Нет статуса', color: 'var(--color-status-info)', dash: '8 3 2 3' },
] as const;

const clock = (slot: number) => new Date(slot * 1000).toLocaleTimeString('ru-RU', {
  hour: '2-digit', minute: '2-digit',
});

const date = (slot: number) => new Date(slot * 1000).toLocaleDateString('ru-RU', {
  day: '2-digit', month: '2-digit',
});

const periods = [[1, '24 часа'], [7, '7 дней'], [30, '30 дней']] as const;
type Days = typeof periods[number][0];

function smoothSamples(samples: (number | undefined)[]): (number | undefined)[] {
  return samples.map((current, index) => {
    if (current === undefined) return undefined;
    let weighted = 6 * current;
    let weight = 6;
    // Keep each side of a missing observation visually separate.
    for (const direction of [-1, 1]) {
      const neighbor = samples[index + direction];
      if (neighbor === undefined) continue;
      weighted += 4 * neighbor;
      weight += 4;
      const next = samples[index + 2 * direction];
      if (next === undefined) continue;
      weighted += next;
      weight += 1;
    }
    return weighted / weight;
  });
}

function smoothPath(samples: (number | undefined)[]): string {
  const commands: string[] = [];
  const tangent = (index: number, current: number): number => {
    const before = samples[index - 1];
    const after = samples[index + 1];
    if (before === undefined) return after === undefined ? 0 : after - current;
    if (after === undefined) return current - before;
    const riseBefore = current - before;
    const riseAfter = after - current;
    // The harmonic mean limits slopes between samples and flattens local extrema.
    return riseBefore * riseAfter > 0 ? 2 * riseBefore * riseAfter / (riseBefore + riseAfter) : 0;
  };
  const rounded = (value: number) => Math.round(value * 1000) / 1000;

  samples.forEach((current, index) => {
    if (current === undefined) return;
    const before = samples[index - 1];
    if (before === undefined) {
      commands.push(`M${index} ${rounded(current)}`);
      // A round cap shows a single sample even when both neighbors are missing.
      if (samples[index + 1] === undefined) commands.push(`L${index} ${rounded(current)}`);
      return;
    }
    const startSlope = tangent(index - 1, before);
    const endSlope = tangent(index, current);
    if (startSlope === current - before && endSlope === startSlope) {
      commands.push(`L${index} ${rounded(current)}`);
      return;
    }
    const startY = rounded(before + startSlope / 3);
    const endY = rounded(current - endSlope / 3);
    commands.push(`C${rounded(index - 2 / 3)} ${startY} ${rounded(index - 1 / 3)} ${endY} ${index} ${rounded(current)}`);
  });
  return commands.join('');
}

export function AvailabilityChart({ padding = 16 }: { padding?: number } = {}) {
  const [days, setDays] = useState<Days>(1);
  const { groupRef, indicatorRef } = useSlidingIndicator(String(days));
  return (
    <section className="card" style={{ padding, minWidth: 0 }} aria-label="Доступность серверов">
      <div style={{ display: 'flex', justifyContent: 'space-between', flexWrap: 'wrap', gap: 8, alignItems: 'center' }}>
        <strong>Доступность серверов</strong>
        <div ref={groupRef} className="segmented segmented--xs has-sliding-indicator" role="group" aria-label="Период графика">
          <span ref={indicatorRef} className="ui-indicator" aria-hidden="true" />
          {periods.map(([value, label]) => (
            <button
              key={value}
              type="button"
              className="segmented__item"
              aria-pressed={days === value}
              onClick={() => setDays(value)}
            >
              {label}
            </button>
          ))}
        </div>
      </div>
      <div className="muted small">Сглаженные линии · замеры каждые 15 минут</div>
      <HistoryPlot key={days} days={days} />
    </section>
  );
}

function HistoryPlot({ days }: { days: Days }) {
  const count = days * 96;
  const last = count - 1;
  const { api } = useAuth();
  const [history, setHistory] = useState<AvailabilityHistory>();
  const [failed, setFailed] = useState(false);
  const [selected, setSelected] = useState(last);

  useEffect(() => {
    const controller = new AbortController();
    let timer: number;
    async function refresh() {
      try {
        const data = await api.getAvailabilityHistory(days, controller.signal);
        if (controller.signal.aborted) return;
        setHistory(data);
        setFailed(false);
      } catch {
        if (!controller.signal.aborted) setFailed(true);
      }
      if (!controller.signal.aborted) {
        const delay = 900000 - Date.now() % 900000 + 5000;
        timer = window.setTimeout(refresh, delay);
      }
    }
    void refresh();
    return () => { controller.abort(); window.clearTimeout(timer); };
  }, [api, days]);

  const { slots, bySlot, lines, ticks, max } = useMemo(() => {
    const bySlot = new Map(history?.items.map(point => [point.slot, point]));
    const slots = Array.from({ length: count }, (_, i) => (history?.slot ?? 0) - (last - i) * 900);
    const points = Array.from(bySlot.values());
    const peak = points.reduce((highest, point) => Math.max(highest, ...series.map(({ key }) => point[key])), 1);
    const step = Math.ceil(peak / 4);
    const max = Math.ceil(peak / step) * step;
    const ticks = Array.from({ length: max / step + 1 }, (_, index) => max - index * step);
    const lines = series
      .filter(({ key }) => key !== 'unknown' || points.some(point => point.unknown > 0))
      .map(line => {
        const samples = slots.map(slot => {
          const point = bySlot.get(slot);
          return point ? max - point[line.key] : undefined;
        });
        const positions = smoothSamples(samples);
        return { ...line, positions, path: smoothPath(positions), dash: 'dash' in line ? line.dash : undefined };
      });
    return { slots, bySlot, lines, ticks, max };
  }, [history, count, last]);
  const point = bySlot.get(slots[selected]);
  const timestamp = (days === 1 ? '' : date(slots[selected]) + ' ') + clock(slots[selected]);
  const summary = point ? lines.map(({ key, label }) => `${label} ${point[key]}`).join(', ') : 'Нет замера';

  return (
    <>
      {failed && <p role="status">Не удалось обновить историю</p>}
      {!history ? (!failed && <p>Загружаем историю…</p>) : !bySlot.size ? (
        <p>Ожидаем первый замер</p>
      ) : (
        <>
          <div className="availability-chart__legend">
            <b>{timestamp}</b>
            {lines.map(({ key, label, color, dash }) => (
              <span key={key} className="availability-chart__series">
                <svg width="20" height="10" aria-hidden="true">
                  <line x1="1" x2="19" y1="5" y2="5" stroke={color} strokeWidth="2" strokeDasharray={dash} />
                </svg>
                {label} <b>{point?.[key] ?? '—'}</b>
              </span>
            ))}
            {!point && <span>Нет замера</span>}
          </div>
          <div className="availability-chart__axes">
            <div className="availability-chart__y-axis muted" aria-hidden="true">
              {ticks.map(tick => <span key={tick} style={{ top: `${100 * (1 - tick / max)}%` }}>{tick}</span>)}
            </div>
            <div
              className="availability-chart__plot"
              onPointerMove={event => {
                const rect = event.currentTarget.getBoundingClientRect();
                const index = Math.round(last * (event.clientX - rect.left) / rect.width);
                setSelected(Math.max(0, Math.min(last, index)));
              }}
            >
              <svg width="100%" height="100%" viewBox={`0 0 ${last} ${max}`} preserveAspectRatio="none" aria-hidden="true">
                {ticks.map(tick => (
                  <line key={tick} x1={0} x2={last} y1={max - tick} y2={max - tick}
                    stroke="var(--color-border-default)" vectorEffect="non-scaling-stroke" />
                ))}
                {lines.map(({ key, color, dash, path }) => (
                  <path key={key} data-status={key} d={path} fill="none" stroke={color} strokeWidth="2"
                    strokeDasharray={dash} strokeLinecap="round" strokeLinejoin="round" vectorEffect="non-scaling-stroke" />
                ))}
              </svg>
              <div className="availability-chart__cursor" style={{ left: `${100 * selected / last}%` }} aria-hidden="true">
                {lines.map(({ key, color, positions }) => {
                  const position = positions[selected];
                  if (position === undefined || position === max) return null;
                  return <span key={key} style={{ top: `${100 * position / max}%`, backgroundColor: color }} />;
                })}
              </div>
              <input type="range" min={0} max={last} value={selected} aria-label="Время замера"
                aria-valuetext={`${timestamp}, ${summary}`}
                onChange={event => setSelected(event.target.valueAsNumber)} />
            </div>
            <div className="availability-chart__x-axis muted small" aria-hidden="true">
              {[0, 0.25, 0.5, 0.75, 1].map(fraction => {
                const slot = slots[Math.round(last * fraction)];
                return <span key={fraction}>{days === 1 ? clock(slot) : date(slot)}</span>;
              })}
            </div>
          </div>
        </>
      )}
    </>
  );
}
