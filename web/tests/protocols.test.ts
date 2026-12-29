import { describe, expect, it } from 'vitest';

import {
  PROTOCOL_CAPABILITIES,
  PROTOCOL_CODES,
  PROTOCOL_DEFAULT_MAX_CREDENTIALS,
  PROTOCOL_FORMATS,
  PROTOCOL_LABELS,
  PROTOCOL_ROUTES,
  PROTOCOL_SHORT_LABELS,
  PROTOCOLS,
  ROUTES,
  ROUTE_LABELS,
  isProtocol,
  isRoute,
} from '../src/generated/protocols';
import { PROTOCOLS as API_PROTOCOLS, PROTOCOL_LABELS as API_PROTOCOL_LABELS } from '../src/api/types';

describe('generated protocol catalog', () => {
  it('exports consistent protocol and route metadata without hardcoded sets', () => {
    expect(PROTOCOLS.length).toBeGreaterThan(0);
    expect(new Set(PROTOCOLS).size).toBe(PROTOCOLS.length);
    expect(ROUTES.length).toBeGreaterThan(0);
    expect(new Set(ROUTES).size).toBe(ROUTES.length);
    expect(API_PROTOCOLS).toEqual(PROTOCOLS);
    expect(API_PROTOCOL_LABELS).toEqual(PROTOCOL_LABELS);
    for (const protocol of PROTOCOLS) {
      expect(isProtocol(protocol)).toBe(true);
      expect(PROTOCOL_LABELS[protocol]).toBeTruthy();
      expect(PROTOCOL_SHORT_LABELS[protocol]).toBeTruthy();
      expect(PROTOCOL_CODES[protocol]).toBeTruthy();
      expect(PROTOCOL_DEFAULT_MAX_CREDENTIALS[protocol]).toBeGreaterThan(0);
      expect(PROTOCOL_ROUTES[protocol].length).toBeGreaterThan(0);
      for (const route of PROTOCOL_ROUTES[protocol]) expect(ROUTES).toContain(route);
      expect(PROTOCOL_CAPABILITIES[protocol].length).toBeGreaterThan(0);
      expect(PROTOCOL_FORMATS[protocol].length).toBeGreaterThan(0);
    }
    for (const route of ROUTES) {
      expect(isRoute(route)).toBe(true);
      expect(ROUTE_LABELS[route]).toBeTruthy();
    }
    expect(isProtocol('__unknown__')).toBe(false);
    expect(isRoute('__unknown__')).toBe(false);
  });
});
