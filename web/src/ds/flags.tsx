import type { CSSProperties } from 'react';

/** Inline SVG флагов из design-system/js/ui.js (без внешних запросов и эмодзи). */
export function FlagSvg({ code }: { code: string }) {
  const c = String(code || '').toUpperCase();
  if (c === 'RU') {
    return (
      <>
        <rect width="24" height="16" fill="#fff" />
        <rect y="5.34" width="24" height="5.33" fill="#0039A6" />
        <rect y="10.67" width="24" height="5.33" fill="#D52B1E" />
      </>
    );
  }
  if (c === 'NL') {
    return (
      <>
        <rect width="24" height="16" fill="#fff" />
        <rect width="24" height="5.34" fill="#AE1C28" />
        <rect y="10.67" width="24" height="5.33" fill="#21468B" />
      </>
    );
  }
  if (c === 'US') {
    const stars = [];
    for (let row = 0; row < 4; row++) {
      for (let col = 0; col < 5; col++) {
        stars.push(
          <circle key={`${row}-${col}`} cx={1.5 + col * 1.75} cy={1.4 + row * 1.55} r="0.42" fill="#fff" />,
        );
      }
    }
    const stripes = [];
    for (let i = 0; i < 7; i++) {
      stripes.push(
        <rect key={i} y={(i * 32) / 13} width="24" height={16 / 13} fill={i % 2 === 0 ? '#B22234' : '#fff'} />,
      );
    }
    return (
      <>
        <rect width="24" height="16" fill="#fff" />
        {stripes}
        <rect width="10.4" height="8.62" fill="#3C3B6E" />
        {stars}
      </>
    );
  }
  if (c === 'FI') {
    return (
      <>
        <rect width="24" height="16" fill="#fff" />
        <rect x="6.8" width="3.8" height="16" fill="#003580" />
        <rect y="5.9" width="24" height="3.8" fill="#003580" />
      </>
    );
  }
  if (c === 'SG') {
    return (
      <>
        <rect width="24" height="16" fill="#fff" />
        <rect width="24" height="8" fill="#EF3340" />
        <circle cx="5.2" cy="4" r="2.2" fill="#fff" />
        <circle cx="6" cy="4" r="1.9" fill="#EF3340" />
      </>
    );
  }
  if (c === 'DE') {
    return (
      <>
        <rect width="24" height="16" fill="#000" />
        <rect y="5.34" width="24" height="5.33" fill="#DD0000" />
        <rect y="10.67" width="24" height="5.33" fill="#FFCE00" />
      </>
    );
  }
  if (c === 'CZ') {
    return (
      <>
        <rect width="24" height="8" fill="#fff" />
        <rect y="8" width="24" height="8" fill="#D7141A" />
        <path d="M0 0 9.5 8 0 16Z" fill="#11457E" />
      </>
    );
  }
  if (c === 'RO') {
    return (
      <>
        <rect width="8" height="16" fill="#002B7F" />
        <rect x="8" width="8" height="16" fill="#FCD116" />
        <rect x="16" width="8" height="16" fill="#CE1126" />
      </>
    );
  }
  return (
    <>
      <rect width="24" height="16" fill="#0d3b4a" />
      <g fill="none" stroke="#9ad8e8" strokeWidth="1.35">
        <circle cx="12" cy="8" r="5.3" />
        <path d="M6.7 8h10.6M12 2.7c2 2 2 8.6 0 10.6M12 2.7c-2 2-2 8.6 0 10.6" />
      </g>
    </>
  );
}

export function CountryFlag({
  code,
  variant,
  className,
  style,
}: {
  code: string;
  variant?: 'xs' | 'sm' | 'lg' | 'xl';
  className?: string;
  style?: CSSProperties;
}) {
  return (
    <span
      className={`country-flag${variant ? ` country-flag--${variant}` : ''}${className ? ` ${className}` : ''}`}
      data-country={String(code || '').toUpperCase()}
      aria-hidden="true"
      style={style}
    >
      <svg viewBox="0 0 24 16" aria-hidden="true" focusable="false">
        <FlagSvg code={String(code || '').toUpperCase()} />
      </svg>
    </span>
  );
}

export const COUNTRY_NAMES: Record<string, string> = {
  RU: 'Россия',
  NL: 'Нидерланды',
  US: 'США',
  FI: 'Финляндия',
  SG: 'Сингапур',
  JP: 'Япония',
  DE: 'Германия',
  CZ: 'Чехия',
  RO: 'Румыния',
  GB: 'Великобритания',
  FR: 'Франция',
  SE: 'Швеция',
  CH: 'Швейцария',
  TR: 'Турция',
  KZ: 'Казахстан',
  PL: 'Польша',
  CA: 'Канада',
  AU: 'Австралия',
};

export function countryName(code: string | null | undefined): string {
  if (!code) return '—';
  const key = code.toUpperCase();
  return COUNTRY_NAMES[key] ?? key;
}

export function countryCodeForServer(name: string | null | undefined): string {
  const map: Record<string, string> = {
    mirkwood: 'RU',
    rivendell: 'RO',
    bree: 'DE',
    fangorn: 'CZ',
    angmar: 'FI',
    isengard: 'DE',
    dolguldur: 'US',
    'dol-guldur': 'US',
    narsil: 'NL',
    mithlond: 'NL',
    entmoot: 'NL',
    moria: 'RU',
    'moria-doors': 'RU',
    m1nas: 'RU',
  };
  return map[(name ?? '').trim().toLowerCase()] ?? '';
}

/** Код страны узла из API с fallback по имени сервера для старых/неполных данных. */
export function nodeCountryCode(
  country: string | null | undefined,
  serverName: string | null | undefined,
): string {
  const code = String(country ?? '').trim().toUpperCase();
  if (code && code !== 'XX') return code;
  return countryCodeForServer(serverName);
}
