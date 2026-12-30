import { useState } from 'react';
import type { NodeHealthResponse } from '../../../api/types';
import { formatDateTime } from '../../../lib/format';

type Days = 1 | 7 | 30;
type Metric = 'availability' | 'cpu' | 'memory' | 'disk';

const labels: Record<Metric, string> = {
  availability: 'Доступность',
  cpu: 'CPU, максимум',
  memory: 'RAM, максимум',
  disk: 'Диск, максимум',
};

interface Point {
  time: string;
  up: number;
  measured: number;
  cpu?: number;
  memory?: number;
  disk?: number;
}

function peak(a?: number, b?: number) {
  if (a == null || b == null) return a ?? b;
  return Math.max(a, b);
}

export function MonitoringHealthHistory({ detail, days, onChangeDays }: {
  detail: NodeHealthResponse;
  days: Days;
  onChangeDays: (days: Days) => void;
}) {
  const [metric, setMetric] = useState<Metric>('availability');
  const grouped = new Map<string, Point>();
  for (const hour of detail.history ?? []) {
    const time = days === 1 ? hour.hour : `${hour.hour.slice(0, 10)}T00:00:00Z`;
    const bucket = grouped.get(time) ?? { time, up: 0, measured: 0 };
    const up = hour.healthy + hour.attention + hour.degraded;
    bucket.up += up;
    bucket.measured += up + hour.unhealthy;
    bucket.cpu = peak(bucket.cpu, hour.cpu_max_percent);
    bucket.memory = peak(bucket.memory, hour.memory_max_percent);
    bucket.disk = peak(bucket.disk, hour.disk_max_percent);
    grouped.set(time, bucket);
  }
  const points = [...grouped.values()];
  return (
    <section className="matrix-history" aria-label="История здоровья">
      <h3 className="small">История здоровья</h3>
      <div className="row row--wrap matrix-node__header">
        <label>
          <span className="sr-only">Период истории</span>
          <select value={days} onChange={(event) => onChangeDays(Number(event.currentTarget.value) as Days)}>
            <option value={1}>24 ч</option>
            <option value={7}>7 дней</option>
            <option value={30}>30 дней</option>
          </select>
        </label>
        <label>
          <span className="sr-only">Показатель истории</span>
          <select value={metric} onChange={(event) => setMetric(event.currentTarget.value as Metric)}>
            {Object.entries(labels).map(([key, label]) => <option value={key} key={key}>{label}</option>)}
          </select>
        </label>
      </div>
      {points.length ? (
        <figure aria-label={labels[metric]}>
          <div className="matrix-history__plot">
            {points.map((point) => {
              const value = metric === 'availability' ?
                (point.measured ? 100 * point.up / point.measured : undefined) : point[metric];
              const title = `${formatDateTime(point.time)} · ${value == null ? 'нет измерения' : `${Math.round(value)}%`}`;
              return (
                <span key={point.time} className={value == null ? 'matrix-history__missing' : undefined}
                  style={{ height: `${Math.max(3, value ?? 5)}%` }} title={title} aria-label={title} role="img" />
              );
            })}
          </div>
          <figcaption className="small muted">
            {formatDateTime(points[0]!.time)} — {formatDateTime(points.at(-1)!.time)}
          </figcaption>
        </figure>
      ) : <p className="small muted">За выбранный период измерений пока нет.</p>}
      {detail.incidents?.length ? (
        <>
          <h3 className="small">Инциденты</h3>
          <ul className="matrix-node__checks">
            {detail.incidents.map((incident) => (
              <li key={incident.opened_at}>
                <strong>{incident.status === 'unhealthy' ? 'Недоступен' : 'Частично доступен'}</strong>
                <span>{formatDateTime(incident.opened_at)} · {incident.reason}</span>
                <span>{incident.resolved_at ? `Восстановлен ${formatDateTime(incident.resolved_at)}` : 'Продолжается'}</span>
              </li>
            ))}
          </ul>
        </>
      ) : null}
    </section>
  );
}
