import { AnimatedAnswer } from '../ds/disclosure';
import { useCallback, useEffect, useState, type ReactNode } from 'react';
import { Button } from '../components/ui';
import { CompareSlider } from '../components/landing/CompareSlider';
import { LandingAuth, type LandingAuthTab } from '../components/landing/LandingAuth';
import { AuroraRoutes } from '../components/routes/AuroraRoutes';
import { useAuth } from '../auth/AuthContext';
import type { AvailabilityResponse } from '../api/types';
import { LiveTunnel } from '../components/landing/LiveTunnel';
import { SignalField } from '../components/landing/SignalField';
import { SnowfallToggle } from '../components/Snowfall';
import { Btn, Icon, ThemeSwitch, type IconName } from '../ds/ui';
import { Link } from '../lib/router';
import markUrl from '../ds/assets/avari-mark.svg';

const NAV_LINKS = [
  ['#features', 'Возможности'],
  ['#architecture', 'Архитектура'],
  ['#how', 'Как это работает'],
  ['#security', 'Безопасность'],
  ['#faq', 'Вопросы'],
] as const;

function goToHome() {
  try {
    window.scrollTo({ top: 0, behavior: 'smooth' });
  } catch {
    // jsdom
  }
}

function scrollToId(id: string) {
  const el = document.getElementById(id);
  if (el && typeof el.scrollIntoView === 'function') {
    try {
      el.scrollIntoView({ behavior: 'smooth', block: 'start' });
    } catch {
      // старые браузеры / jsdom
    }
  }
}

function LandingHeader({ onAuth }: { onAuth: (tab: LandingAuthTab) => void }) {
  const [menuOpen, setMenuOpen] = useState(false);
  return (
    <header className="landing-header">
      <div className="landing-wrap landing-header__inner">
        <Link to="/" className="brand landing-brand" aria-label="Avari Keys — на главную">
          <img className="brand__mark" src={markUrl} alt="" />
          <span className="brand__text">
            <span className="brand__name">
              Avari<span className="brand__accent">.Keys</span>
            </span>
            <span className="brand__caption">Avari Server Gate</span>
          </span>
        </Link>

        <nav className="landing-nav landing-nav--desktop" aria-label="Разделы страницы">
          {NAV_LINKS.map(([href, label]) => (
            <a key={href} href={href}>
              {label}
            </a>
          ))}
        </nav>

        <div className="landing-header__actions">
          <SnowfallToggle className="btn--sm landing-header__snow" />
          <div className="landing-header__theme">
            <ThemeSwitch />
          </div>
          <button type="button" className="btn btn--ghost btn--sm landing-header__login" onClick={() => onAuth('login')}>
            Войти
          </button>
          <Btn size="sm" onClick={() => onAuth('register')} className="landing-header__cta">
            Получить доступ
          </Btn>
          <button
            type="button"
            className="btn btn--icon btn--sm landing-menu-btn"
            aria-label={menuOpen ? 'Закрыть меню' : 'Открыть меню'}
            aria-expanded={menuOpen}
            aria-controls="landing-mobile-nav"
            onClick={() => setMenuOpen((open) => !open)}
          >
            <Icon name={menuOpen ? 'close' : 'menu'} />
          </button>
        </div>
      </div>
      {menuOpen && (
        <div className="landing-mobile" id="landing-mobile-nav">
          <div className="landing-wrap">
            <nav className="landing-mobile__links" aria-label="Разделы страницы (мобильное меню)">
              {NAV_LINKS.map(([href, label]) => (
                <a key={href} href={href} onClick={() => setMenuOpen(false)}>
                  {label}
                </a>
              ))}
            </nav>
            <div className="landing-mobile__theme">
              <ThemeSwitch block />
            </div>
            <div className="landing-mobile__actions">
              <Btn
                variant="secondary"
                block
                onClick={() => {
                  setMenuOpen(false);
                  onAuth('login');
                }}
              >
                Войти
              </Btn>
              <Btn
                block
                onClick={() => {
                  setMenuOpen(false);
                  onAuth('register');
                }}
              >
                Получить доступ
              </Btn>
            </div>
          </div>
        </div>
      )}
    </header>
  );
}

function SectionIntro({
  label,
  title,
  copy,
  align = 'split',
}: {
  label: string;
  title: ReactNode;
  copy: ReactNode;
  align?: 'split' | 'center';
}) {
  return (
    <div className={`landing-intro landing-intro--${align}`}>
      <div>
        <span className="landing-label landing-label--pill">
          <span className="landing-wave-icon" aria-hidden="true">
            <i />
            <i />
            <i />
            <i />
          </span>
          {label}
        </span>
        <h2>{title}</h2>
      </div>
      <p>{copy}</p>
    </div>
  );
}

const FEATURES: Array<{
  icon: IconName;
  title: string;
  text: string;
}> = [
  {
    icon: 'route',
    title: 'Каскады Entry → Exit',
    text: 'Трафик входит на входной узел и выходит через выходной. Exit переключается из админки без пересоздания ключа.',
  },
  {
    icon: 'shield-check',
    title: 'AmneziaWG',
    text: 'Обфусцированный WireGuard. Конфигурация в формате awg_conf — привычный .conf и QR для быстрого подключения.',
  },
  {
    icon: 'zap',
    title: 'Hysteria2',
    text: 'Быстрый QUIC/UDP-транспорт для нестабильных сетей: .uri для прямого подключения и .yaml для каскада.',
  },
  {
    icon: 'waves',
    title: 'Mieru',
    text: 'Трафик маскируется под обычные соединения. Конфигурация mieru_json в формате .json и QR в кабинете.',
  },
  {
    icon: 'fingerprint',
    title: 'Passkey и Telegram',
    text: 'Вход по логину и паролю или через Telegram initData. Passkey (WebAuthn) доступен на cp.avari.dev; привязка аккаунта — по коду из кабинета.',
  },
  {
    icon: 'send',
    title: 'Telegram Mini App',
    text: 'Ключи, мониторинг серверов, оплата и профиль — прямо в Telegram. Тот же аккаунт и те же ключи, что и в веб-кабинете.',
  },
];

const STEPS = [
  {
    title: 'Оставьте заявку',
    text: 'Логин, пароль и пара слов о себе. Telegram указывать необязательно — веб-кабинет работает без него.',
  },
  {
    title: 'Дождитесь одобрения',
    text: 'Администратор проверяет заявку. Статус рассмотрения и подготовка профиля обновляются в кабинете автоматически.',
  },
  {
    title: 'Создайте ключ',
    text: 'Выберите сервер, протокол, тип подключения и устройство. Имя профиля соберётся само, а дубли подсветятся заранее.',
  },
  {
    title: 'Подключитесь',
    text: 'Откройте QR или скачайте .conf / .uri / .yaml / .json. Секрет показывается по требованию и очищается при закрытии.',
  },
];

const WHY_CARDS: Array<{ icon: IconName; title: string; text: string; points: string[] }> = [
  {
    icon: 'lock',
    title: 'Секреты — только по требованию',
    text: 'Конфигурация не кэшируется в браузере и не попадает в URL. Запрос идёт отдельным POST с no-store.',
    points: ['POST /v1/profiles/{id}/secret', 'Cache-Control: no-store', 'Очистка при закрытии шита'],
  },
  {
    icon: 'shield',
    title: 'Вход без лишних следов',
    text: 'Access-токен живёт только в памяти вкладки, refresh — в HttpOnly cookie. Пароли не сохраняются.',
    points: ['Passkey (WebAuthn) на cp.avari.dev', 'Telegram initData и код привязки', 'CSRF-заголовок на изменяющих запросах'],
  },
  {
    icon: 'layers',
    title: 'Три поверхности, один контур',
    text: 'Личный кабинет, админ-панель и Telegram Mini App работают с одним аккаунтом и одним набором ключей.',
    points: ['Веб-кабинет /app', 'Админ-панель /admin', 'Telegram Mini App /tma'],
  },
];

const SURFACES = [
  {
    id: 'lk',
    tab: 'Личный кабинет',
    label: 'Веб-кабинет · /app',
    title: 'Ключи, архитектура и оплата на одном экране.',
    items: [
      'Активное подключение, фильтры и карточки ключей',
      'Маршруты: схема подключения и доступность серверов',
      'Профиль и безопасность: passkey, Telegram, MCP',
      'Оплата, лимиты тарифа и история платежей',
    ],
    preview: ['Ключи · Маршруты · Оплата', 'Ноутбук · работает · каскад', 'Mirkwood → Bree · здоров', 'Профиль и безопасность'],
  },
  {
    id: 'tma',
    tab: 'Telegram Mini App',
    label: 'Telegram · /tma',
    title: 'Весь кабинет в кармане, внутри Telegram.',
    items: [
      'Вход через initData или привязка по коду',
      'Ключи, QR и скачивание конфигурации в пару касаний',
      'Мониторинг серверов и детали узла в bottom sheet',
      'Оплата и профиль в том же аккаунте',
    ],
    preview: ['Ключи · Мониторинг · Оплата', 'Активное подключение', 'Сервер · детали', 'Профиль и настройки'],
  },
  {
    id: 'admin',
    tab: 'Админ-панель',
    label: 'Администрирование · /admin',
    title: 'Мониторинг, заявки и каскады под контролем.',
    items: [
      'Мониторинг узлов, проблемы и последние операции',
      'Заявки на доступ: одобрение и отклонение с причиной',
      'Узлы и каскады: capabilities, ёмкость, переключение Exit',
      'Операции, аудит и подтверждение действий (step-up)',
    ],
    preview: ['Мониторинг · Заявки · Узлы', 'Проблемы и аварии', 'Mirkwood · Entry · 34%', 'Операции · Аудит'],
  },
];

const FAQ_ITEMS = [
  [
    'Чем Avari Keys отличается от Avari Gate?',
    'Avari Keys — это веб-кабинет и Telegram Mini App: здесь вы получаете доступ, создаёте ключи и управляете ими. Avari Gate — отдельное приложение-клиент для подключения на устройстве: оно использует готовую конфигурацию из кабинета.',
  ],
  [
    'Как получить доступ?',
    'Зарегистрируйтесь по заявке прямо на этой странице. Пока администратор рассматривает заявку, вы видите её статус. После одобрения открываются ключи, архитектура и оплата.',
  ],
  [
    'Где хранятся пароли и секреты?',
    'Пароль передаётся только в теле POST /v1/auth/login и не сохраняется. Конфигурация запрашивается через POST /v1/profiles/{id}/secret с Cache-Control: no-store и очищается при закрытии шита.',
  ],
  [
    'Какие устройства и форматы поддерживаются?',
    'iOS, Android, macOS, Windows, Linux и роутеры. Формат зависит от протокола и маршрута: .conf для AmneziaWG, .uri или .yaml для Hysteria2, .json для Mieru. QR кодирует тот же payload, что и файл.',
  ],
  [
    'Нужен ли Telegram?',
    'Нет. Веб-кабинет и регистрация работают без Telegram. Telegram Mini App — дополнительный способ входа по initData или по коду привязки из кабинета.',
  ],
  [
    'Что такое каскад и зачем он нужен?',
    'Трафик проходит через два узла: Entry принимает соединение, Exit выпускает его в интернет. В архитектуре видно состояние маршрута и gate, а активный Exit можно переключить из админ-панели.',
  ],
];

function SurfacesTabs() {
  const [active, setActive] = useState(0);
  const surface = SURFACES[active]!;
  return (
    <div className="landing-surfaces">
      <div className="landing-surfaces__tabs" role="tablist" aria-label="Возможности Avari Keys">
        {SURFACES.map((item, i) => (
          <button
            key={item.id}
            type="button"
            role="tab"
            id={`surface-tab-${item.id}`}
            aria-selected={i === active}
            aria-controls={`surface-panel-${item.id}`}
            className={i === active ? 'is-active' : undefined}
            onClick={() => setActive(i)}
          >
            <span>{item.tab}</span>
            <small>0{i + 1}</small>
          </button>
        ))}
      </div>
      <article
        className="landing-surfaces__panel"
        role="tabpanel"
        id={`surface-panel-${surface.id}`}
        aria-labelledby={`surface-tab-${surface.id}`}
      >
        <div>
          <small className="landing-surfaces__label">{surface.label}</small>
          <h3>{surface.title}</h3>
          {surface.items.map((item) => (
            <div className="landing-check" key={item}>
              <Icon name="check" className="icon--sm" />
              {item}
            </div>
          ))}
        </div>
        <aside className="landing-surfaces__aside" aria-label={`Превью: ${surface.tab}`}>
          <small>Что внутри</small>
          <div className="landing-surfaces__window" aria-hidden="true">
            <span className="landing-surfaces__window-bar">
              <i />
              <i />
              <i />
            </span>
            {surface.preview.map((line, i) => (
              <div key={line} className={`landing-surfaces__row${i === 0 ? ' is-title' : ''}`}>
                {i > 0 && <span className="landing-beacon" />}
                {line}
              </div>
            ))}
          </div>
        </aside>
      </article>
    </div>
  );
}

function FAQ() {
  const [open, setOpen] = useState<number | null>(0);
  return (
    <div className="landing-faq">
      {FAQ_ITEMS.map(([question, answer], i) => {
        const expanded = open === i;
        return (
          <article key={question} className={expanded ? 'is-open' : undefined}>
            <button
              type="button"
              aria-expanded={expanded}
              aria-controls={`faq-answer-${i}`}
              onClick={() => setOpen(expanded ? null : i)}
            >
              {question}
              <b aria-hidden="true">{expanded ? '−' : '+'}</b>
            </button>
            <AnimatedAnswer id={`faq-answer-${i}`} expanded={expanded}>{answer}</AnimatedAnswer>
          </article>
        );
      })}
    </div>
  );
}

export function LandingPage() {
  const [authTab, setAuthTab] = useState<LandingAuthTab>('login');
  const { api } = useAuth();
  const [topology, setTopology] = useState<AvailabilityResponse | null>(null);
  const [topologyError, setTopologyError] = useState(false);

  useEffect(() => {
    let cancelled = false;
    const load = () => {
      void api
        .getPublicTopology()
        .then((res) => {
          if (!cancelled) {
            setTopology(res);
            setTopologyError(false);
          }
        })
        .catch(() => {
          if (!cancelled) setTopologyError(true);
        });
    };
    load();
    const timer = window.setInterval(load, 30000);
    return () => {
      cancelled = true;
      window.clearInterval(timer);
    };
  }, [api]);

  const openAuth = useCallback((tab: LandingAuthTab) => {
    setAuthTab(tab);
    const el = document.getElementById('auth');
    if (el && typeof el.scrollIntoView === 'function') {
      try {
        el.scrollIntoView({ behavior: 'smooth', block: 'center' });
      } catch {
        // ignore
      }
    }
  }, []);

  return (
    <div className="landing">
      <LandingHeader onAuth={openAuth} />

      <main>
        <section className="landing-hero">
          <div className="landing-hero__bg" aria-hidden="true">
            <SignalField className="landing-hero__canvas" />
          </div>
          <div className="landing-wrap landing-hero__grid">
            <div className="landing-hero__copy">
              <span className="landing-label landing-label--pill landing-hero__badge">
                <span className="landing-wave-icon" aria-hidden="true">
                  <i />
                  <i />
                  <i />
                  <i />
                </span>
                AmneziaWG · Hysteria2 · Mieru
              </span>
              <h1>
                Свободный интернет — <em>без шума</em> и лишних глаз.
              </h1>
              <p className="landing-hero__lead">
                Avari Keys — личный кабинет и ключи для Avari Gate. Каскады Entry → Exit, три протокола, ключи
                в пару кликов, веб-кабинет и Telegram Mini App в одном аккаунте.
              </p>
              <div className="landing-hero__actions">
                <Btn size="lg" icon="arrow-right" onClick={() => openAuth('register')}>
                  Получить доступ
                </Btn>
                <button type="button" className="btn btn--secondary btn--lg" onClick={() => scrollToId('how')}>
                  Как это работает
                </button>
              </div>
              <ul className="landing-hero__meta">
                <li>
                  <Icon name="lock" className="icon--sm" /> Секреты не хранятся в браузере
                </li>
                <li>
                  <Icon name="fingerprint" className="icon--sm" /> Telegram и безопасный вход
                </li>
                <li>
                  <Icon name="file" className="icon--sm" /> .conf · .uri · .yaml · .json
                </li>
              </ul>
            </div>

            <div className="landing-hero__auth">
              <LandingAuth tab={authTab} onTabChange={setAuthTab} />
            </div>
          </div>
          <button type="button" className="landing-hero__scroll" onClick={() => scrollToId('tour')}>
            <span>Смотреть, как устроено</span>
            <Icon name="chevron-down" className="icon--sm" />
          </button>
        </section>

        <section className="landing-section landing-tour" id="tour">
          <div className="landing-wrap">
            <SectionIntro
              label="Подключение вживую"
              title={
                <>
                  Путь ключа, который <em>видно целиком.</em>
                </>
              }
              copy="Выберите протокол и посмотрите, как ключ проходит от входного узла к выходному. Так же устроен и кабинет: без чёрных ящиков и лишних шагов."
            />
            <LiveTunnel/>
            <p className="landing-ticker-label">Один аккаунт — все ваши устройства</p>
            <div className="landing-ticker" aria-label="Поддерживаемые устройства и платформы">
              <div className="landing-ticker__track">
                {[0, 1].map((group) => (
                  <div key={group} aria-hidden={group > 0}>
                    {['iOS', 'Android', 'macOS', 'Windows', 'Linux', 'Роутеры', 'Ноутбук', 'ПК', 'Планшет'].map(
                      (item) => (
                        <span key={`${group}-${item}`}>{item}</span>
                      ),
                    )}
                  </div>
                ))}
              </div>
            </div>
          </div>
        </section>

        <section className="landing-section landing-features-section" id="features">
          <div className="landing-wrap">
            <SectionIntro
              label="Возможности"
              title={
                <>
                  Всё для приватного <em>подключения.</em>
                </>
              }
              copy="Протоколы, каскады и вход без пароля собраны в одном месте. Ниже — то, что доступно в кабинете и Telegram Mini App уже сейчас."
            />
            <div className="landing-features-grid">
              {FEATURES.map((feature) => (
                <article key={feature.title} className="landing-feature card">
                  <span className="landing-feature__icon">
                    <Icon name={feature.icon} />
                  </span>
                  <div>
                    <h3>{feature.title}</h3>
                    <p>{feature.text}</p>
                  </div>
                </article>
              ))}
            </div>
          </div>
        </section>

        <section className="landing-section landing-arch-section" id="architecture">
          <div className="landing-wrap">
            <SectionIntro
              label="Архитектура"
              title={
                <>
                  Каскад, где каждый шаг <em>под контролем.</em>
                </>
              }
              copy="Entry принимает соединение, Exit выпускает его в интернет, Direct ведёт напрямую, а РуНет отвечает за российские сайты. Наведите на Компьютер или Телефон, чтобы увидеть свой маршрут и что происходит с трафиком."
            />
            <AuroraRoutes availability={topology} surface="landing" error={topologyError} />
            <div className="landing-stats" role="list">
              <div role="listitem">
                <strong>3</strong>
                <span>протокола: AmneziaWG, Hysteria2, Mieru</span>
              </div>
              <div role="listitem">
                <strong>2</strong>
                <span>маршрута: каскад Entry → Exit и прямой Direct</span>
              </div>
              <div role="listitem">
                <strong>4</strong>
                <span>формата конфигурации: .conf, .uri, .yaml, .json</span>
              </div>
              <div role="listitem">
                <strong>0</strong>
                <span>секретов остаётся в браузере после закрытия</span>
              </div>
            </div>
          </div>
        </section>

        <section className="landing-section landing-surfaces-section">
          <div className="landing-wrap">
            <SectionIntro
              label="Три поверхности"
              title={
                <>
                  Один аккаунт — <em>три интерфейса.</em>
                </>
              }
              copy="Начните с веб-кабинета, управляйте доступом из админ-панели и подключайтесь из Telegram. Везде один аккаунт, одни ключи и одни правила."
            />
            <SurfacesTabs />
          </div>
        </section>

        <section className="landing-section landing-how" id="how">
          <div className="landing-wrap">
            <SectionIntro
              label="Как это работает"
              title={
                <>
                  От заявки до ключа — <em>четыре шага.</em>
                </>
              }
              copy="Регистрация открыта всем, но ключи выдаются только после ручного одобрения администратором. Так мы сохраняем контроль над доступом."
            />
            <ol className="landing-steps">
              {STEPS.map((step, i) => (
                <li key={step.title}>
                  <span className="landing-steps__num">0{i + 1}</span>
                  <h3>{step.title}</h3>
                  <p>{step.text}</p>
                </li>
              ))}
            </ol>
          </div>
        </section>

        <section className="landing-section landing-why" id="security">
          <div className="landing-wrap">
            <SectionIntro
              label="Безопасность"
              title={
                <>
                  Приватность — это <em>устройство</em> сервиса.
                </>
              }
              copy="Мы не просим лишнего и не оставляем секреты там, где их можно случайно увидеть. Вот три принципа, на которых собран Avari Keys."
            />
            <div className="landing-why-grid">
              {WHY_CARDS.map((card) => (
                <article key={card.title} className="landing-why-card card">
                  <span className="landing-feature__icon">
                    <Icon name={card.icon} />
                  </span>
                  <h3>{card.title}</h3>
                  <p>{card.text}</p>
                  <ul>
                    {card.points.map((point) => (
                      <li key={point}>{point}</li>
                    ))}
                  </ul>
                </article>
              ))}
            </div>
          </div>
        </section>

        <section className="landing-section landing-compare-section">
          <div className="landing-wrap">
            <SectionIntro
              label="Сравнение"
              title={
                <>
                  Обычный VPN или <em>каскад</em> Avari Keys?
                </>
              }
              copy="Потяните ползунок и сравните, как устроен путь до сайта в обоих случаях. Слева — каскад Avari Keys, справа — типичный VPN с одним сервером."
            />
            <CompareSlider />
          </div>
        </section>

        <section className="landing-section landing-faq-section" id="faq">
          <div className="landing-wrap landing-faq-wrap">
            <SectionIntro
              label="Вопросы"
              title={
                <>
                  Коротко о <em>главном.</em>
                </>
              }
              copy="Если ответа нет в списке — начните с заявки или откройте Telegram Mini App: там тот же аккаунт и те же настройки."
            />
            <FAQ />
          </div>
        </section>

        <section className="landing-cta">
          <div className="landing-wrap landing-cta__inner">
            <span className="landing-label landing-label--pill">
              <span className="landing-wave-icon" aria-hidden="true">
                <i />
                <i />
                <i />
                <i />
              </span>
              Доступ по заявке
            </span>
            <h2>
              Готовы выйти в интернет <em>без лишнего шума?</em>
            </h2>
            <p>
              Оставьте заявку — мы откроем кабинет после одобрения. Логин, пароль и две минуты времени.
            </p>
            <div className="landing-cta__actions">
              <Button onClick={() => openAuth('register')}>Оставить заявку</Button>
              <Button variant="secondary" onClick={() => openAuth('login')}>
                У меня уже есть аккаунт
              </Button>
            </div>
          </div>
        </section>
      </main>

      <footer className="landing-footer">
        <div className="landing-wrap landing-footer__top">
          <div className="landing-footer__brand">
            <Link to="/" className="brand" onClick={goToHome}>
              <img className="brand__mark" src={markUrl} alt="" />
              <span className="brand__text">
                <span className="brand__name">
                  Avari<span className="brand__accent">.Keys</span>
                </span>
                <span className="brand__caption">Avari Server Gate</span>
              </span>
            </Link>
            <p>
              Личный кабинет и ключи для Avari Gate: каскады Entry → Exit на AmneziaWG, Hysteria2 и Mieru,
              веб-кабинет и Telegram Mini App в одном аккаунте.
            </p>
            <div className="landing-footer__theme">
              <ThemeSwitch />
            </div>
          </div>
          <div className="landing-footer__col">
            <strong>Продукт</strong>
            <a href="#features">Возможности</a>
            <a href="#architecture">Архитектура</a>
            <a href="#security">Безопасность</a>
            <a href="#faq">Вопросы</a>
          </div>
          <div className="landing-footer__col">
            <strong>Приложения</strong>
            <Link to="/app">Личный кабинет</Link>
            <Link to="/tma">Telegram Mini App</Link>
            <Link to="/admin">Админ-панель</Link>
            <Link to="/login">Вход</Link>
          </div>
          <div className="landing-footer__col">
            <strong>Доступ</strong>
            <Link to="/start">Регистрация по заявке</Link>
            <Link to="/forgot">Восстановление пароля</Link>
            <Link to="/tma">Войти через Telegram</Link>
            <a href="#auth" onClick={() => openAuth('register')}>
              Оставить заявку
            </a>
          </div>
        </div>
        <div className="landing-wrap landing-footer__bottom">
          <span>© 2026 Avari Keys · Avari Server Gate</span>
          <span>Секреты не передаются через URL и не хранятся в браузере</span>
        </div>
      </footer>
    </div>
  );
}
