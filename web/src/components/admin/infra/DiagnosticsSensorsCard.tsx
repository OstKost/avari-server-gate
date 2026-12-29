import type { DiagnosticsStatusResponse } from '../../../api/types';
import { Badge, Chip, NoticeBox } from '../../../ds/ui';
import { formatDateTime } from '../../../lib/format';
import { sensorBeaconClass, sensorStatusLabel, sensorStatusTone } from '../../../lib/diagnostics';

export function DiagnosticsSensorsCard({ status }: { status: DiagnosticsStatusResponse }) {
  const probes = status.external_probes;
  return (
    <article className="card ad-diag" data-testid="diagnostics-sensors">
      <div className="ad-diag__config">
        <div className="row row--wrap" style={{ gap: 6 }}>
          <Badge tone={status.enabled ? 'success' : 'neutral'} dot>
            {status.enabled ? 'Диагностика включена' : 'Диагностика выключена'}
          </Badge>
          <Chip>config.yaml → diagnostics</Chip>
          <Chip>интервал {status.interval_seconds}с</Chip>
          <Chip>таймаут {status.timeout_ms}мс</Chip>
          <Chip>stale {status.stale_after_seconds}с</Chip>
          <Chip>TCP {status.tcp_ports.join(', ') || '—'}</Chip>
        </div>
        <span className="small muted">
          Узлов с диагностикой: {status.nodes_with_diagnostics} / {status.total_nodes} · последний прогон{' '}
          {formatDateTime(status.last_run_at, '—')}
        </span>
      </div>
      <div className="ad-diag__points">
        <div className="ad-diag-point" data-testid="diagnostics-control-point">
          <span
            className={status.control_point.status === 'ok' ? 'beacon beacon--green' : 'beacon beacon--amber'}
            aria-hidden="true"
          />
          <div className="ad-diag-point__body">
            <strong>
              {status.control_point.id}{' '}
              <span className="mono xs muted">· встроенная точка Control Plane</span>
            </strong>
            <span className="small muted">
              TCP/TLS-пробы с CP · узлов: {status.control_point.nodes_checked}
            </span>
            <span className="mono xs muted">
              последний ответ: {formatDateTime(status.control_point.last_checked_at, '—')}
              {status.control_point.error_class ? ` · ${status.control_point.error_class}` : ''}
            </span>
          </div>
          <Badge tone={status.control_point.status === 'ok' ? 'success' : 'neutral'} dot>
            {status.control_point.status === 'ok' ? 'работает' : 'нет данных'}
          </Badge>
        </div>
        {probes.map((probe) => (
          <div key={probe.id} className="ad-diag-point" data-testid={`diagnostics-probe-${probe.id}`}>
            <span className={sensorBeaconClass(probe.status)} aria-hidden="true" />
            <div className="ad-diag-point__body">
              <strong>
                {probe.id}{' '}
                <span className="mono xs muted">· {probe.vantage_kind === 'ru' ? 'РФ' : 'внешняя'}</span>
              </strong>
              <span className="small muted">
                <code>{probe.host || '—'}</code> · {probe.url || 'URL не задан'} · таймаут {probe.timeout_ms}мс · узлов:{' '}
                {probe.nodes_checked}
              </span>
              <span className="mono xs muted">
                последний ответ: {formatDateTime(probe.last_ok_at, '—')}
                {probe.last_checked_at ? ` · проверен ${formatDateTime(probe.last_checked_at, '—')}` : ''}
                {probe.error_class ? ` · ошибка: ${probe.error_class}` : ''}
              </span>
            </div>
            <Badge tone={sensorStatusTone(probe.status)} dot>
              {sensorStatusLabel(probe.status)}
            </Badge>
          </div>
        ))}
        {probes.length === 0 && (
          <NoticeBox tone="warning" title="Внешние сенсоры не настроены" icon="alert">
            Добавьте <code>diagnostics.external_probes</code> в config.yaml: без внешней точки сбой виден только с control, и
            узел остаётся degraded (нужна внешняя точка).
          </NoticeBox>
        )}
      </div>
    </article>
  );
}
