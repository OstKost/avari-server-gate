import { useEffect, useMemo, useState } from 'react';
import { useAuth } from '../auth/AuthContext';
import type { AvailabilityHistory } from '../api/types';

const series = [
  ['healthy', 'Доступны', '#21ad78'],
  ['degraded', 'Частично', '#e7ac28'],
  ['unhealthy', 'Недоступны', '#e75454'],
] as const;

const clock = (slot: number) => new Date(slot * 1000).toLocaleTimeString('ru-RU', {
  hour: '2-digit', minute: '2-digit',
});

const date = (slot: number) => new Date(slot * 1000).toLocaleDateString('ru-RU', {
  day: '2-digit', month: '2-digit',
});

const periods = [[1, '24 часа'], [7, '7 дней'], [30, '30 дней']] as const;
type Days = typeof periods[number][0];

export function AvailabilityChart() {
  const [days, setDays] = useState<Days>(1);
  return (
    <section className="card" style={{ padding: 16, minWidth: 0 }} aria-label="Доступность серверов">
      <div style={{ display: 'flex', justifyContent: 'space-between', flexWrap: 'wrap', gap: 8, alignItems: 'center' }}>
        <strong>Доступность серверов</strong>
        <div role="group" aria-label="Период графика" style={{ display: 'flex', gap: 4 }}>
          {periods.map(([value, label]) => (
            <button key={value} type="button" aria-pressed={days === value} onClick={() => setDays(value)}
              style={{ borderRadius: 8, padding: '8px 10px', cursor: 'pointer', fontSize: 13,
                border: days === value ? '1px solid currentColor' : '1px solid transparent',
                background: days === value ? '#21ad7826' : 'transparent', color: 'inherit' }}>
              {label}
            </button>
          ))}
        </div>
      </div>
      <div className="muted small">Замеры каждые 15 минут</div>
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

  const { slots, bySlot, paths, max } = useMemo(() => {
    const bySlot = new Map(history?.items.map(p => [p.slot, p]));
    const slots = Array.from({ length: count }, (_, i) => (history?.slot ?? 0) - (last - i) * 900);
    const max = Math.max(1, ...Array.from(bySlot.values(), p => p.healthy + p.degraded + p.unhealthy + p.unknown));
    // One SVG path per status keeps all 2,880 monthly samples without thousands of DOM nodes.
    const paths = series.map(() => '');
    slots.forEach((slot, i) => {
      const p = bySlot.get(slot);
      if (!p) return;
      let y = max;
      series.forEach(([key], j) => {
        y -= p[key];
        if (p[key]) paths[j] += `M${i} ${y}h${days === 1 ? 0.85 : 1}v${p[key]}H${i}Z`;
      });
    });
    return { slots, bySlot, paths, max };
  }, [history, count, last, days]);
  const point = bySlot.get(slots[selected]);
  const timestamp = (days === 1 ? '' : date(slots[selected]) + ' ') + clock(slots[selected]);
  const summary = point
    ? series.map(([key, label]) => label + ' ' + point[key]).join(', ') + (point.unknown ? ', нет статуса ' + point.unknown : '')
    : 'Нет замера';

  return (
    <>
      {failed && <p role="status">Не удалось обновить историю</p>}
      {!history ? (!failed && <p>Загружаем историю…</p>) : !bySlot.size ? (
        <p>Ожидаем первый замер</p>
      ) : (
        <>
          <div style={{ display: 'flex', gap: 12, flexWrap: 'wrap', marginBlock: 12, fontSize: 13 }}>
            <b>{timestamp}</b>
            {series.map(([key, label, color]) => (
              <span key={key}><span style={{ color }}>●</span> {label} <b>{point?.[key] ?? '—'}</b></span>
            ))}
            {!point ? <span>Нет замера</span> : point.unknown > 0 && <span>Нет статуса {point.unknown}</span>}
          </div>
          <div style={{ position: 'relative', display: 'flex', height: 110, gap: 1, borderBottom: '1px solid #8886' }}
            onPointerMove={event => {
              const rect = event.currentTarget.getBoundingClientRect();
              setSelected(Math.max(0, Math.min(last, Math.floor(count * (event.clientX - rect.left) / rect.width))));
            }}>
            <svg width="100%" height="100%" viewBox={`0 0 ${count} ${max}`} preserveAspectRatio="none" aria-hidden="true">
              {series.map(([key, , color], i) => <path key={key} fill={color} d={paths[i]} />)}
            </svg>
            <div style={{ position: 'absolute', top: 0, bottom: 0, left: `${100 * (selected + 0.5) / count}%`,
              borderLeft: '1px solid currentColor', pointerEvents: 'none' }} />
            <input type="range" min={0} max={last} value={selected} aria-label="Время замера"
              aria-valuetext={timestamp + ', ' + summary}
              onChange={e => setSelected(e.target.valueAsNumber)}
              style={{ position: 'absolute', inset: 0, width: '100%', height: '100%', margin: 0, opacity: 0, cursor: 'crosshair' }} />
          </div>
          <div className="muted small" style={{ display: 'flex', justifyContent: 'space-between', marginTop: 6 }}>
            {[0, count / 4, count / 2, count * 3 / 4, last].map(i => <span key={i}>{days === 1 ? clock(slots[i]) : date(slots[i])}</span>)}
          </div>
        </>
      )}
    </>
  );
}
