import type { IconName } from '../../../ds/ui';
import { Icon } from '../../../ds/ui';

export function MonitoringMetrics({
  sources,
  healthyNodeCount,
  totalNodes,
  activeExits,
  protocolCount,
  pendingRegistrations,
  pendingOperations,
}: {
  sources: { nodes: boolean; cascades: boolean; registrations: boolean; operations: boolean };
  healthyNodeCount: number;
  totalNodes: number;
  activeExits: number;
  protocolCount: number;
  pendingRegistrations: number;
  pendingOperations: number;
}) {
  const items: Array<{ icon: IconName; iconClass: string; value: string; label: string }> = [
    {
      icon: 'server',
      iconClass: 'ad-metric__icon ad-metric__icon--warning',
      value: sources.nodes ? `${healthyNodeCount} / ${totalNodes}` : '—',
      label: 'Узлы онлайн',
    },
    {
      icon: 'route',
      iconClass: 'ad-metric__icon ad-metric__icon--warning',
      value: sources.cascades ? `${activeExits} / ${protocolCount}` : '—',
      label: 'Активные Exit',
    },
    {
      icon: 'inbox',
      iconClass: 'ad-metric__icon',
      value: sources.registrations ? String(pendingRegistrations) : '—',
      label: 'Заявки ждут решения',
    },
    {
      icon: 'activity',
      iconClass: 'ad-metric__icon ad-metric__icon--teal',
      value: sources.operations ? String(pendingOperations) : '—',
      label: 'Операции pending / applying',
    },
  ];
  return (
    <div className="ad-metrics">
      {items.map((item) => (
        <div className="ad-metric" key={item.label}>
          <span className={item.iconClass} aria-hidden="true">
            <Icon name={item.icon} />
          </span>
          <div className="ad-metric__body">
            <div className="ad-metric__value">{item.value}</div>
            <span className="ad-metric__label">{item.label}</span>
          </div>
        </div>
      ))}
    </div>
  );
}
