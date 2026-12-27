import { useState } from 'react';
import { Icon } from '../../ds/ui';

const AVARI_POINTS = [
  'Два узла: Entry и Exit · выход можно переключить',
  'Три протокола: AmneziaWG, Hysteria2, Mieru',
  'Четыре формата конфигурации: .conf, .uri, .yaml, .json',
  'Секрет запрашивается по требованию и не хранится в браузере',
];

const PLAIN_POINTS = [
  'Один сервер — одна точка входа и выхода',
  'Обычно один протокол на все сети и устройства',
  'Настройки и ключи лежат в приложении целиком',
  'Нет отдельного Telegram Mini App и админ-панели',
];

function SceneNodes({ cascade }: { cascade?: boolean }) {
  return (
    <div className="landing-scene__nodes">
      <span className="landing-scene__node">
        <Icon name="laptop" className="icon--sm" />
        Устройство
      </span>
      {cascade ? (
        <>
          <span className="landing-scene__node landing-scene__node--gold">
            <Icon name="server" className="icon--sm" />
            Mirkwood · Entry
          </span>
          <span className="landing-scene__node landing-scene__node--gold">
            <Icon name="route" className="icon--sm" />
            Bree · Exit
          </span>
        </>
      ) : (
        <span className="landing-scene__node landing-scene__node--muted">
          <Icon name="server" className="icon--sm" />
          Один сервер
        </span>
      )}
      <span className="landing-scene__node">
        <Icon name="globe" className="icon--sm" />
        Интернет
      </span>
    </div>
  );
}

export function CompareSlider() {
  const [position, setPosition] = useState(50);

  return (
    <div className="landing-compare">
      <div className="landing-compare__legend">
        <span>← Avari Keys · каскад Entry → Exit</span>
        <span>Обычный VPN · один сервер →</span>
      </div>
      <div className="landing-compare__stage">
        <div className="landing-scene landing-scene--plain" aria-hidden="true">
          <div className="landing-scene__bar">
            <span className="landing-win-dots">
              <i />
              <i />
              <i />
            </span>
            <small>Обычный VPN · один узел</small>
            <span className="badge badge--neutral">1 сервер</span>
          </div>
          <SceneNodes />
          <div className="landing-scene__note">
            <Icon name="alert" className="icon--sm" />
            Один узел — одна точка отказа. Настройки хранятся в приложении.
          </div>
        </div>

        <div
          className="landing-scene landing-scene--avari"
          style={{ clipPath: `inset(0 ${100 - position}% 0 0)` }}
          aria-hidden="true"
        >
          <div className="landing-scene__bar">
            <span className="landing-win-dots">
              <i />
              <i />
              <i />
            </span>
            <small>Avari Keys · каскад Entry → Exit</small>
            <span className="badge badge--success">
              <span className="badge__dot" />
              каскад
            </span>
          </div>
          <SceneNodes cascade />
          <div className="landing-scene__note landing-scene__note--accent">
            <Icon name="shield-check" className="icon--sm" />
            Трафик входит в Entry и выходит через Exit. Профиль и QR — в кабинете и Telegram.
          </div>
        </div>

        <div className="landing-compare__handle" style={{ left: `${position}%` }} aria-hidden="true">
          <span>Ⅱ</span>
        </div>
        <input
          type="range"
          min={10}
          max={90}
          value={position}
          onChange={(event) => setPosition(Number(event.target.value))}
          className="landing-compare__range"
          aria-label="Сравнить обычный VPN и каскад Avari Keys"
        />
      </div>

      <div className="landing-compare__lists">
        <article>
          <small>
            <span className="landing-beacon" aria-hidden="true" /> Avari Keys
          </small>
          {AVARI_POINTS.map((point) => (
            <div className="landing-check" key={point}>
              <Icon name="check" className="icon--sm" />
              {point}
            </div>
          ))}
        </article>
        <article>
          <small>Обычный VPN</small>
          {PLAIN_POINTS.map((point) => (
            <div className="landing-check landing-check--muted" key={point}>
              <Icon name="close" className="icon--sm" />
              {point}
            </div>
          ))}
        </article>
      </div>
    </div>
  );
}
