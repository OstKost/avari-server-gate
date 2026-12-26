import { useState } from 'react';
import { Icon } from '../../ds/ui';
import markUrl from '../../ds/assets/avari-mark.svg';

const ROUTES = [
  {
    id: 'awg',
    label: 'AmneziaWG',
    exit: 'Bree',
    exitMeta: 'NL · Exit · здоров',
    path: 'Rivendell → Bree',
    mode: 'каскад Entry → Exit',
    format: 'awg_conf → .conf',
    note: 'Два узла: вход и выход. Exit переключается из админки без пересоздания ключа.',
  },
  {
    id: 'hy2',
    label: 'Hysteria2',
    exit: 'Bree',
    exitMeta: 'NL · Exit · здоров',
    path: 'Rivendell → Bree',
    mode: 'каскад · QUIC / UDP',
    format: 'hysteria2_yaml → .yaml',
    note: 'Для каскада выдаётся yaml, для прямого подключения — hysteria2_uri (.uri).',
  },
  {
    id: 'mieru',
    label: 'Mieru',
    exit: 'Angmar',
    exitMeta: 'NL · Exit · проверка',
    path: 'Rivendell → Angmar',
    mode: 'каскад · маскировка',
    format: 'mieru_json → .json',
    note: 'Трафик маскируется под обычные соединения; состояние gate известно, Exit активен.',
  },
];

const DEVICES = [
  { icon: 'laptop', label: 'Ноутбук' },
  { icon: 'phone', label: 'Телефон' },
  { icon: 'tablet', label: 'Планшет' },
] as const;

export function CascadeFlow() {
  const [routeId, setRouteId] = useState('awg');
  const route = ROUTES.find((r) => r.id === routeId) ?? ROUTES[0]!;

  return (
    <div className="landing-flow card">
      <div className="landing-flow__bar">
        <span className="landing-label">Схема прохождения трафика</span>
        <div className="segmented" role="group" aria-label="Протокол схемы">
          {ROUTES.map((r) => (
            <button
              key={r.id}
              type="button"
              className={`segmented__item${r.id === routeId ? ' is-active' : ''}`}
              aria-pressed={r.id === routeId}
              onClick={() => setRouteId(r.id)}
            >
              {r.label}
            </button>
          ))}
        </div>
      </div>

      <div className="landing-flow__scene">
        <svg className="landing-flow__lines" viewBox="0 0 1000 340" preserveAspectRatio="none" aria-hidden="true">
          <path className="flow-path flow-path--in" d="M 150 86 C 310 86, 320 170, 470 170" />
          <path className="flow-path flow-path--in flow-path--delay" d="M 150 170 C 320 170, 340 170, 470 170" />
          <path className="flow-path flow-path--in flow-path--delay2" d="M 150 254 C 310 254, 320 170, 470 170" />
          <path className="flow-path flow-path--out" d="M 530 170 C 650 170, 660 132, 790 132" />
          <path className="flow-path flow-path--out flow-path--delay" d="M 530 170 C 650 170, 660 228, 790 228" />
        </svg>

        <div className="landing-flow__devices">
          {DEVICES.map((device) => (
            <div key={device.label} className="landing-device">
              <span className="landing-device__icon">
                <Icon name={device.icon} className="icon--sm" />
              </span>
              <span>{device.label}</span>
              <span className="landing-device__bars" aria-hidden="true">
                <i />
                <i />
                <i />
              </span>
            </div>
          ))}
        </div>

        <div className="landing-flow__hub">
          <div className="landing-hub-orb">
            <span className="landing-hub-orb__ring" aria-hidden="true" />
            <span className="landing-hub-orb__ring landing-hub-orb__ring--slow" aria-hidden="true" />
            <img src={markUrl} alt="" />
          </div>
          <strong>Avari.Gate</strong>
          <small>Control Plane</small>
        </div>

        <div className="landing-flow__exits">
          <div className="landing-exit">
            <small>Entry</small>
            <strong>Rivendell</strong>
            <span>
              <Icon name="globe" className="icon--xs" /> RU · здоров
            </span>
          </div>
          <div className="landing-exit landing-exit--soft">
            <small>Gate</small>
            <strong>проверен</strong>
            <span>
              <Icon name="shield-check" className="icon--xs" /> маршрут согласован
            </span>
          </div>
          <div className="landing-exit landing-exit--accent" key={route.exit}>
            <small>Exit</small>
            <strong>{route.exit}</strong>
            <span>
              <Icon name="route" className="icon--xs" /> {route.exitMeta}
            </span>
          </div>
        </div>
      </div>

      <div className="landing-flow__foot">
        <div>
          <small>Маршрут</small>
          <strong>{route.path}</strong>
          <span>{route.mode}</span>
        </div>
        <div>
          <small>Формат конфигурации</small>
          <strong>{route.format}</strong>
          <span>QR кодирует тот же payload, что и файл</span>
        </div>
        <div>
          <small>Что это даёт</small>
          <span>{route.note}</span>
        </div>
      </div>
    </div>
  );
}
