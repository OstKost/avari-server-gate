import { useEffect, useState } from 'react';
import type { HealthAssessment, HealthCheck, HealthMatrixResponse, NodeHealthResponse, NodeHealthSummary } from '../../../api/types';
import type { Api } from '../../../api/endpoints';
import { Badge, Btn, Chip, Icon } from '../../../ds/ui';
import { probeOutcomeLabel } from '../../../lib/diagnostics';
import { formatDateTime } from '../../../lib/format';
import { MonitoringHealthHistory } from './MonitoringHealthHistory';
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
  CPU_PRESSURE: 'Процессор загружен не менее пяти минут',
  MEMORY_PRESSURE: 'Память заполнена не менее пяти минут',
  DISK_PRESSURE: 'Мало места на диске',
  INODE_PRESSURE: 'Мало свободных inode',
  CONNTRACK_PRESSURE: 'Таблица conntrack близка к заполнению',
  REBOOT_REQUIRED: 'Требуется перезагрузка',
  NTP_UNSYNCHRONIZED: 'Системное время не синхронизировано',
  SYSTEMD_FAILED_UNITS: 'Есть службы в состоянии failed',
  HOST_METRICS_STALE: 'Метрики хоста устарели',
  TLS_CERTIFICATE_INVALID: 'Сертификат не прошёл проверку',
  TLS_CERTIFICATE_EXPIRING: 'Срок действия сертификата скоро истечёт',
  DNS_DATA_INCOMPLETE: 'Часть резолверов не ответила',
  DNS_ADDRESS_MISMATCH: 'DNS вернул адрес, отличный от инвентаря',
  SINGLE_EXIT_NO_RESERVE: 'Каскад работает, резервного Exit нет',
  EGRESS_UNHEALTHY: 'Сбой egress на активном Exit',
  NO_CASCADE_ENTRY: 'Нет доступного Entry',
  NO_HEALTHY_EXIT: 'Нет доступного Exit',
  ACTIVE_EXIT_DATA_INCOMPLETE: 'Недостаточно данных об активном Exit',
  CASCADE_DATA_INCOMPLETE: 'Недостаточно свежих данных Gate о каскаде',
  MANUAL_EXIT_POLICY: 'Выход выбран вручную',
  CREDENTIAL_CAPACITY_LOW: 'Мало свободных слотов',
  INVENTORY_ADDRESS_MISMATCH: 'IP узла расходится с инвентарём',
  INVENTORY_FLAGS_MISMATCH: 'Настройки доступа или включения расходятся с инвентарём',
  INVENTORY_DATA_INCOMPLETE: 'Сведения инвентаря отсутствуют',
  INVENTORY_MATCH: 'Сведения инвентаря совпадают',
  PROTOCOL_DATA_INCOMPLETE: 'Недостаточно данных по одному или нескольким протоколам',
};

const roles = { direct: 'Direct', entry: 'Entry', exit: 'Exit' };
const paths = { direct: 'CP', ssh_direct: 'Прямой SSH', ssh_jump: 'SSH jump', external_sensor: 'Сенсор', unknown: 'Путь неизвестен' };
const points = ['control', 'ru', 'global', 'ssh_jump'] as const;
const pointLabels = { control: 'CP', ru: 'RU', global: 'Global', ssh_jump: 'M1nas / SSH jump' };

function isPending(status?: string) {
  return status === 'queued' || status === 'running';
}

function checkDetail(check: HealthCheck) {
  const latency = check.latency_ms == null ? '' : ` · ${check.latency_ms} мс`;
  return `${probeOutcomeLabel(check.outcome)}${latency}`;
}

function percentage(value?: number) {
  return value == null ? '—' : `${Math.round(value)}%`;
}

function uptime(value?: number) {
  if (value == null) return '—';
  const hours = Math.floor(value / 3600);
  return hours >= 24 ? `${Math.floor(hours / 24)} д ${hours % 24} ч` : `${hours} ч ${Math.floor(value / 60) % 60} мин`;
}

function observationAge(value?: string | null) {
  if (!value) return 'Нет наблюдений';
  const date = Date.parse(value);
  if (!Number.isFinite(date)) return 'Нет наблюдений';
  const seconds = Math.max(0, Math.floor((Date.now() - date) / 1000));
  if (seconds < 60) return `${seconds} с назад`;
  if (seconds < 3600) return `${Math.floor(seconds / 60)} мин назад`;
  if (seconds < 86400) return `${Math.floor(seconds / 3600)} ч назад`;
  return `${Math.floor(seconds / 86400)} д назад`;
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
  api, summary, refresh, sensors, controlPlane,
}: {
  api: Pick<Api, 'adminGetNodeHealth' | 'adminRecheckNodeHealth'>;
  summary: NodeHealthSummary;
  refresh: () => void;
  sensors?: HealthMatrixResponse['sensors'];
  controlPlane?: HealthAssessment;
}) {
  const [open, setOpen] = useState(false);
  const [detail, setDetail] = useState<NodeHealthResponse | null>(null);
  const [jobID, setJobID] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);
  const [days, setDays] = useState<1 | 7 | 30>(1);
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
        const next = await api.adminGetNodeHealth(nodeID, days);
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
  }, [api, days, jobID, nodeID, open, refresh, timestamp]);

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
  const resources = summary.resources;
  const host = detail?.host;
  const issues = [...new Set([health.reason, ...health.warnings])].filter((code) => code !== 'CHECKS_PASSED');
  const grouped = checks.filter((check) => check.protocol && ['tcp', 'tls', 'udp', 'quic', 'protocol', 'service'].includes(check.layer));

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
        <Chip><time dateTime={timestamp ?? undefined} title={formatDateTime(timestamp, 'Нет наблюдений')}>{observationAge(timestamp)}</time>
          {health.freshness === 'stale' ? ' · устарело' : ''}
        </Chip>
      </div>
      <div className="row row--wrap matrix-node__header" aria-label="Активные протоколы">
        {summary.protocols.map(({ protocol, latency_ms }) => (
          <Chip key={protocol}>{protocol.toUpperCase()}{latency_ms == null ? '' : ` · ${latency_ms} мс`}</Chip>
        ))}
      </div>
      <dl className="matrix-node__resources" aria-label="Ресурсы хоста">
        <div><dt>CPU</dt><dd>{percentage(resources?.cpu_percent)}</dd></div>
        <div><dt>RAM</dt><dd>{percentage(resources?.memory_percent)}</dd></div>
        <div><dt>Диск</dt><dd>{percentage(resources?.disk_percent)}</dd></div>
        <div><dt>Uptime</dt><dd>{uptime(resources?.uptime_seconds)}</dd></div>
        <div className="matrix-node__availability"><dt>Доступность 24 ч</dt><dd>{percentage(summary.availability_24h?.percent ?? undefined)}</dd></div>
      </dl>
      {resources && !resources.fresh && <p className="small">Метрики хоста устарели</p>}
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
            {host && (
              <>
                <h3 className="small">Службы и ресурсы</h3>
                <dl className="matrix-node__resources">
                  <div><dt>Load 1m</dt><dd>{host.load_1 ?? '—'}</dd></div>
                  <div><dt>Swap</dt><dd>{host.swap_total_bytes === 0 ? 'Выключен' : percentage(host.swap_percent)}</dd></div>
                  <div><dt>Inodes</dt><dd>{percentage(host.inodes_percent)}</dd></div>
                  <div><dt>Conntrack</dt><dd>{percentage(host.conntrack_percent)}</dd></div>
                  <div><dt>OOM</dt><dd>{host.oom_kills ?? '—'}</dd></div>
                  <div><dt>NTP</dt><dd>{host.ntp_synchronized == null ? '—' : host.ntp_synchronized ? 'Синхр.' : 'Нет синхр.'}</dd></div>
                </dl>
                {host.services.length > 0 && (
                  <ul className="matrix-node__checks" aria-label="Системные службы">
                    {[...host.services].sort((a, b) => Number(a.state === 'active') - Number(b.state === 'active')).map((unit) => (
                      <li key={unit.name}>
                        <strong>{unit.name}</strong> · {unit.state}{unit.restarts == null ? '' : ` · рестарты: ${unit.restarts}`}
                      </li>
                    ))}
                  </ul>
                )}
                {host.network.length > 0 && (
                  <ul className="matrix-node__checks" aria-label="Сетевые интерфейсы">
                    {host.network.map((iface) => <li key={iface.name}>
                      {iface.name} · dropped RX {iface.rx_dropped} / TX {iface.tx_dropped}
                    </li>)}
                  </ul>
                )}
              </>
            )}
            {detail?.cascades?.length ? (
              <>
                <h3 className="small">Каскады и egress</h3>
                <ul className="matrix-node__checks">
                  {detail.cascades.map((cascade) => (
                    <li key={cascade.protocol}>
                      <strong>{cascade.protocol.toUpperCase()}</strong> <MatrixBadge health={cascade.health} />
                      <span>{reasons[cascade.health.reason] ?? cascade.health.reason}</span>
                      {cascade.view?.active_exit && <span>
                        Exit {cascade.view.active_exit.display_name} · {cascade.view.active_exit.egress_health}
                      </span>}
                      {cascade.view && <span>Рабочих Exit {cascade.view.exit_pool.healthy_count}</span>}
                      {cascade.view?.last_switch && <span>
                        Смена Exit {formatDateTime(cascade.view.last_switch.at)} · {cascade.view.last_switch.manual ? 'ручная' : 'автоматическая'}
                      </span>}
                    </li>
                  ))}
                </ul>
              </>
            ) : null}
            {detail?.node.protocols.some((protocol) => protocol.capacity || protocol.mode_health) && (
              <>
                <h3 className="small">Режимы и ёмкость</h3>
                <ul className="matrix-node__checks">
                  {detail.node.protocols.map(({ protocol, mode_health, capacity }) => (
                    <li key={protocol}>
                      <strong>{protocol.toUpperCase()}</strong>
                      {capacity && <span>Профили {capacity.used} / {capacity.max}</span>}
                      {Object.entries(mode_health ?? {}).map(([mode, state]) => (
                        <span key={mode}>{mode.replace('cascade_', 'Cascade ')} · {statuses[state.status][0]}</span>
                      ))}
                    </li>
                  ))}
                </ul>
              </>
            )}
            {(controlPlane || sensors?.length || detail?.node.inventory) && (
              <>
                <h3 className="small">Точки контроля и инвентарь</h3>
                <ul className="matrix-node__checks">
                  {controlPlane && <li>Control Plane · {statuses[controlPlane.status][0]}</li>}
                  {sensors?.map((sensor) => <li key={sensor.id}>
                    {sensor.id} ({sensor.vantage_kind}) · {statuses[sensor.health.status][0]}
                  </li>)}
                  {detail?.node.inventory && <li>{reasons[detail.node.inventory.reason] ?? detail.node.inventory.reason}</li>}
                </ul>
              </>
            )}
            {detail && <MonitoringHealthHistory detail={detail} days={days} onChangeDays={setDays} />}
            {checks.length > 0 && (
              <ul className="matrix-node__checks" aria-label="Результаты проверок">
                {[...checks].sort((a, b) => Number(a.outcome === 'ok') - Number(b.outcome === 'ok')).map((check, index) => (
                  <li key={`${check.vantage}-${check.layer}-${index}`}>
                    <strong>{check.vantage} · {paths[check.path]}</strong>
                    <span>{check.layer.toUpperCase()} {check.transport}{check.port ? `/${check.port}` : ''} · {checkDetail(check)}</span>
                    {check.layer === 'certificate' && check.expires_at && <span>Действует до {formatDateTime(check.expires_at)}</span>}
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
