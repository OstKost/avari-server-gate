import { useEffect, useState } from 'react';
import type { HealthAssessment, HealthCheck, NodeHealthResponse, NodeHealthSummary } from '../../../api/types';
import type { Api } from '../../../api/endpoints';
import { Badge, Btn, Chip, Icon } from '../../../ds/ui';
import { probeOutcomeLabel } from '../../../lib/diagnostics';
import { formatDateTime } from '../../../lib/format';
import './monitoringNodeHealth.css';

const statuses = {
  healthy: ['Здоров', 'success'],
  attention: ['Требует внимания', 'success'],
  degraded: ['Частично доступен', 'warning'],
  unhealthy: ['Недоступен', 'danger'],
  unknown: ['Неизвестно', 'neutral'],
} as const;

const reasons: Record<string, string> = {
  NO_OBSERVATIONS: 'Недостаточно свежих наблюдений',
  NODE_DISABLED: 'Узел выключен',
  CHECKS_PASSED: 'Проверки прошли',
  GATE_AND_CLIENT_PROBES_FAILED: 'Gate и клиентские порты не отвечают',
  CLIENT_PATH_DEGRADED: 'Часть клиентских проверок не прошла',
  GATE_UNREACHABLE: 'Клиентский порт отвечает, Gate недоступен',
  GATE_DATA_INCOMPLETE: 'Недостаточно свежих данных Gate',
  SENSOR_DATA_INCOMPLETE: 'Часть сенсоров не ответила',
  UDP_RESULT_INCONCLUSIVE: 'Нет подтверждения на UDP-пути',
  HIGH_LATENCY: 'Высокая задержка',
};

const roles = { direct: 'Direct', entry: 'Entry', exit: 'Exit' };
const paths = { direct: 'CP', ssh_jump: 'SSH jump', external_sensor: 'Сенсор' };
const points = ['control', 'ru', 'global', 'ssh_jump'] as const;
const pointLabels = { control: 'CP', ru: 'RU', global: 'Global', ssh_jump: 'M1nas / SSH jump' };

function isPending(status?: string) {
  return status === 'queued' || status === 'running';
}

function checkDetail(check: HealthCheck) {
  const latency = check.latency_ms == null ? '' : ` · ${check.latency_ms} мс`;
  return `${probeOutcomeLabel(check.outcome)}${latency}`;
}

export function MatrixBadge({ health }: { health: HealthAssessment }) {
  const [label, tone] = statuses[health.status];
  const warning = health.warnings.map((code) => reasons[code] ?? code).join(', ');
  return (
    <Badge tone={tone} dot>
      {label}
      {health.status === 'attention' && (
        <span className="matrix-attention" title={warning} aria-label={warning || label} role="img">
          <Icon name="alert" />
        </span>
      )}
    </Badge>
  );
}

export function MonitoringNodeHealth({
  api, summary, refresh,
}: {
  api: Pick<Api, 'adminGetNodeHealth' | 'adminRecheckNodeHealth'>;
  summary: NodeHealthSummary;
  refresh: () => void;
}) {
  const [open, setOpen] = useState(false);
  const [detail, setDetail] = useState<NodeHealthResponse | null>(null);
  const [jobID, setJobID] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');
  const nodeID = summary.node_id;
  const timestamp = summary.health.checked_at;
  const pending = submitting || Boolean(jobID) || isPending(detail?.recheck?.status);

  useEffect(() => {
    if (!open && !jobID) return;
    let active = true;
    let timer: ReturnType<typeof setTimeout>;
    const poll = async () => {
      try {
        const next = await api.adminGetNodeHealth(nodeID);
        if (!active) return;
        setDetail(next);
        if (isPending(next.recheck?.status)) {
          timer = setTimeout(() => void poll(), 2000);
        } else if (jobID) {
          setJobID(null);
          if (next.recheck?.id !== jobID || next.recheck.status === 'failed') {
            setError('Перепроверка не завершилась. Запустите её ещё раз.');
          } else {
            refresh();
          }
        }
      } catch {
        if (!active) return;
        setJobID(null);
        setError('Не удалось загрузить результаты проверки.');
      }
    };
    void poll();
    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [api, jobID, nodeID, open, refresh, timestamp]);

  async function recheck() {
    setError('');
    setSubmitting(true);
    try {
      const job = await api.adminRecheckNodeHealth(nodeID);
      setJobID(job.id);
      setOpen(true);
    } catch {
      setError('Не удалось поставить проверку в очередь.');
    } finally {
      setSubmitting(false);
    }
  }

  const health = detail?.node.health.checked_at === summary.health.checked_at ? detail.node.health : summary.health;
  const checks = detail?.checks ?? [];
  const issues = [...new Set([health.reason, ...health.warnings])].filter((code) => code !== 'CHECKS_PASSED');
  const grouped = checks.filter((check) => check.protocol && check.layer !== 'sensor');

  return (
    <section className="matrix-node" aria-label="Здоровье узла">
      <div className="row row--wrap matrix-node__header">
        <MatrixBadge health={health} />
        <span className="small">{reasons[health.reason] ?? health.reason}</span>
      </div>
      <div className="row row--wrap matrix-node__header">
        {summary.roles.map((role) => <Chip key={role}>{roles[role]}</Chip>)}
        {summary.admin_only && <Chip>Только администраторы</Chip>}
        <Chip>Gate {summary.gate_version ?? '—'}</Chip>
        <Chip>{formatDateTime(timestamp, 'Нет наблюдений')}{health.freshness === 'stale' ? ' · устарело' : ''}</Chip>
      </div>
      <div className="row row--wrap matrix-node__header" aria-label="Активные протоколы">
        {summary.protocols.map(({ protocol, latency_ms }) => (
          <Chip key={protocol}>{protocol.toUpperCase()}{latency_ms == null ? '' : ` · ${latency_ms} мс`}</Chip>
        ))}
      </div>
      <div className="row row--wrap matrix-node__header">
        <Btn variant="secondary" size="sm" icon="refresh" busy={pending} disabled={!summary.enabled || pending} onClick={() => void recheck()}>
          Проверить
        </Btn>
        <span className="small" role="status">{pending ? 'Проверка в очереди или выполняется' : ''}</span>
      </div>
      {error && <p className="small" role="alert">{error}</p>}
      <details open={open} onToggle={(event) => {
        const expanded = event.currentTarget.open;
        setOpen(expanded);
        if (expanded) setError('');
      }}>
        <summary>Матрица проверок</summary>
        {open && (
          <>
            {issues.length > 0 && <ul aria-label="Проблемы и предупреждения">{issues.map((code) => (
              <li key={code}>{reasons[code] ?? code}</li>
            ))}</ul>}
            {!detail && !error && <p role="status">Загружаем результаты проверок…</p>}
            {detail && summary.protocols.length > 0 && (
              <div className="matrix-node__table" tabIndex={0} role="region" aria-label="Проверки по точкам наблюдения">
                <table>
                  <thead><tr><th scope="col">Протокол</th>{points.map((point) => (
                    <th scope="col" key={point}>{pointLabels[point]}</th>
                  ))}</tr></thead>
                  <tbody>{summary.protocols.map(({ protocol }) => (
                    <tr key={protocol}>
                      <th scope="row">{protocol.toUpperCase()}</th>
                      {points.map((point) => {
                        const matches = grouped.filter((check) => check.protocol === protocol && (
                          point === 'ssh_jump' ? check.path === 'ssh_jump' : check.path !== 'ssh_jump' && check.vantage_kind === point
                        ));
                        return <td key={point}>{matches.length ? matches.map(checkDetail).join('; ') : '—'}</td>;
                      })}
                    </tr>
                  ))}</tbody>
                </table>
              </div>
            )}
            {checks.length > 0 && (
              <ul className="matrix-node__checks" aria-label="Результаты проверок">
                {[...checks].sort((a, b) => Number(a.outcome === 'ok') - Number(b.outcome === 'ok')).map((check, index) => (
                  <li key={`${check.vantage}-${check.layer}-${index}`}>
                    <strong>{check.vantage} · {paths[check.path]}</strong>
                    <span>{check.layer.toUpperCase()} {check.transport}{check.port ? `/${check.port}` : ''} · {checkDetail(check)}</span>
                    {check.error_class && <span>{check.error_class}</span>}
                  </li>
                ))}
              </ul>
            )}
          </>
        )}
      </details>
    </section>
  );
}
