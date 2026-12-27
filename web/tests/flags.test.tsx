import { describe, expect, it } from 'vitest';
import { render } from '@testing-library/react';
import { CountryFlag, countryName, countryCodeForServer, nodeCountryCode } from '../src/ds/flags';

const FLAG_COLORS: Record<string, string> = {
  DE: '#DD0000',
  CZ: '#D7141A',
  RO: '#CE1126',
  RU: '#0039A6',
  NL: '#AE1C28',
  US: '#3C3B6E',
  FI: '#003580',
};

describe('country flags and server country mapping', () => {
  it.each(Object.entries(FLAG_COLORS))('renders a real flag for %s instead of the globe fallback', (code, color) => {
    const { container, unmount } = render(<CountryFlag code={code} variant="sm" />);
    const flag = container.querySelector(`.country-flag[data-country="${code}"]`) as HTMLElement;
    expect(flag).not.toBeNull();
    const html = flag.querySelector('svg')!.innerHTML;
    expect(html).toContain(color);
    expect(html).not.toContain('#0d3b4a');
    unmount();
  });

  it('names all server countries and maps every server to its country code', () => {
    expect(countryName('DE')).toBe('Германия');
    expect(countryName('CZ')).toBe('Чехия');
    expect(countryName('RO')).toBe('Румыния');
    expect(countryName('FI')).toBe('Финляндия');
    expect(countryName('NL')).toBe('Нидерланды');
    expect(countryName('US')).toBe('США');
    expect(countryName('RU')).toBe('Россия');

    const expected: Record<string, string> = {
      Bree: 'DE',
      Isengard: 'DE',
      Fangorn: 'CZ',
      Rivendell: 'RO',
      Angmar: 'FI',
      Dolguldur: 'US',
      Mirkwood: 'RU',
      Narsil: 'NL',
    };
    for (const [server, code] of Object.entries(expected)) {
      expect(countryCodeForServer(server)).toBe(code);
      expect(nodeCountryCode('', server)).toBe(code);
      expect(nodeCountryCode('XX', server)).toBe(code);
      expect(nodeCountryCode(code, server)).toBe(code);
    }
  });
});
