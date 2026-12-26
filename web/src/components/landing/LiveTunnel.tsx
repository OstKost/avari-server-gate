import { useEffect, useState } from 'react';

interface ProtocolDemo {
  id: 'awg' | 'hy2' | 'mieru';
  label: string;
  route: string;
  format: string;
  ext: string;
  lines: Array<{ tag: string; who: string; text: string }>;
  notes: string[];
}

const PROTOCOLS: ProtocolDemo[] = [
  {
    id: 'awg',
    label: 'AmneziaWG',
    route: 'Rivendell → Bree',
    format: 'awg_conf',
    ext: '.conf',
    lines: [
      { tag: 'RU', who: 'Rivendell · Entry', text: 'Ключ принят, рукопожатие AmneziaWG установлено.' },
      { tag: 'CP', who: 'Control Plane', text: 'Маршрут согласован: Rivendell → Bree, каскад Entry → Exit.' },
      { tag: 'NL', who: 'Bree · Exit', text: 'Выходной узел поднят, трафик пошёл через каскад.' },
      { tag: 'KEY', who: 'Профиль «Ноутбук»', text: 'Готов к подключению: откройте QR или скачайте .conf.' },
    ],
    notes: [
      'AmneziaWG · обфусцированный WireGuard',
      'Rivendell → Bree · два узла',
      'Формат: awg_conf (.conf)',
      'Ссылка протоколом не предусмотрена',
    ],
  },
  {
    id: 'hy2',
    label: 'Hysteria2',
    route: 'Rivendell → Bree',
    format: 'hysteria2_yaml',
    ext: '.yaml',
    lines: [
      { tag: 'RU', who: 'Rivendell · Entry', text: 'Сессия Hysteria2 по QUIC/UDP поднята.' },
      { tag: 'CP', who: 'Control Plane', text: 'Каскадный маршрут: Rivendell → Bree, формат yaml.' },
      { tag: 'NL', who: 'Bree · Exit', text: 'Поток проходит через выходной узел, потери сглажены.' },
      { tag: 'KEY', who: 'Профиль «Телефон»', text: 'Готов к подключению: QR, .yaml или копирование конфигурации.' },
    ],
    notes: [
      'Hysteria2 · QUIC / UDP',
      'Rivendell → Bree · каскад',
      'Формат: hysteria2_yaml (.yaml)',
      'Ссылка hy2:// предусмотрена для Direct',
    ],
  },
  {
    id: 'mieru',
    label: 'Mieru',
    route: 'Rivendell → Angmar',
    format: 'mieru_json',
    ext: '.json',
    lines: [
      { tag: 'RU', who: 'Rivendell · Entry', text: 'Трафик Mieru замаскирован под обычные соединения.' },
      { tag: 'CP', who: 'Control Plane', text: 'Активный Exit — Angmar, состояние gate известно.' },
      { tag: 'NL', who: 'Angmar · Exit', text: 'Выходной узел отвечает, канал стабилен.' },
      { tag: 'KEY', who: 'Профиль «Планшет»', text: 'Готов к подключению: QR, .json или копирование конфигурации.' },
    ],
    notes: [
      'Mieru · маскировка под обычный трафик',
      'Rivendell → Angmar · каскад',
      'Формат: mieru_json (.json)',
      'Ссылка протоколом не предусмотрена',
    ],
  },
];

function pad2(value: number): string {
  return String(value).padStart(2, '0');
}

export function LiveTunnel() {
  const [protocolIndex, setProtocolIndex] = useState(0);
  const [tick, setTick] = useState(0);

  useEffect(() => {
    const reduced =
      typeof window.matchMedia === 'function' && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
    if (reduced) {
      setTick(140);
      return;
    }
    setTick(0);
    const id = window.setInterval(() => setTick((t) => (t >= 150 ? 150 : t + 1)), 90);
    return () => window.clearInterval(id);
  }, [protocolIndex]);

  const protocol = PROTOCOLS[protocolIndex]!;
  const seconds = 14 + Math.floor(tick * 0.09);
  const clock = `14:32:${pad2(seconds % 60)}`;

  return (
    <div className="landing-live-wrap">
      <div className="landing-hud">
        <span>
          <span className="landing-beacon landing-beacon--live" aria-hidden="true" />
          Демо-сценарий интерфейса
        </span>
        <span>Данные иллюстративные</span>
      </div>
      <div className="landing-live card">
        <div className="landing-live__top">
          <div className="landing-live__title">
            <span className="landing-win-dots" aria-hidden="true">
              <i />
              <i />
              <i />
            </span>
            <strong>live · {protocol.route}</strong>
            <time>{clock}</time>
          </div>
          <div className="landing-wave" aria-hidden="true">
            {[4, 14, 9, 16, 5, 12, 8, 15, 7, 9, 6, 3].map((height, i) => (
              <i key={i} style={{ height, animationDelay: `-${i * 0.23}s` }} />
            ))}
          </div>
          <span className="badge badge--success landing-live__status">
            <span className="badge__dot" aria-hidden="true" />
            Защищено
          </span>
          <div className="segmented landing-live__tabs" role="group" aria-label="Протокол демо-подключения">
            {PROTOCOLS.map((p, i) => (
              <button
                key={p.id}
                type="button"
                className={`segmented__item${i === protocolIndex ? ' is-active' : ''}`}
                aria-pressed={i === protocolIndex}
                onClick={() => setProtocolIndex(i)}
              >
                {p.label}
              </button>
            ))}
          </div>
        </div>

        <div className="landing-live__body">
          <div className="landing-live__stream">
            <div className="landing-label">Путь подключения</div>
            {protocol.lines.map((line, i) => {
              const visible = Math.max(0, Math.min(line.text.length, Math.floor((tick - i * 17) * 1.9)));
              return (
                <div key={`${protocol.id}-${line.who}`} className="landing-line" style={{ opacity: visible > 0 ? 1 : 0.28 }}>
                  <span className="landing-line__tag" aria-hidden="true">
                    {line.tag}
                  </span>
                  <div>
                    <strong>{line.who}</strong>
                    <p>
                      {line.text.slice(0, visible)}
                      <span aria-hidden="true" style={{ visibility: 'hidden' }}>
                        {line.text.slice(visible)}
                      </span>
                    </p>
                  </div>
                </div>
              );
            })}
          </div>

          <div className="landing-live__summary">
            <div className="landing-label">Итог</div>
            {protocol.notes.map((note, i) => (
              <div
                key={note}
                className="landing-note"
                style={{ opacity: tick > i * 19 + 12 ? 1 : 0.18, transform: tick > i * 19 + 12 ? 'none' : 'translateY(4px)' }}
              >
                {note}
              </div>
            ))}
            <div className="landing-live__format">
              <span className="badge badge--gold">{protocol.ext}</span>
              <code>{protocol.format}</code>
            </div>
            <div className="landing-live__done">
              <span className="landing-beacon" aria-hidden="true" />
              Секрет запрашивается по требованию и не остаётся в браузере
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}
