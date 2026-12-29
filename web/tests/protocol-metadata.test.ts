import { describe, expect, it } from 'vitest';

import { protoShort } from '../src/components/admin/PultRoutes';
import { formatForProfile, tmaFormatHelpRows } from '../src/components/tma/TmaSheets';
import type { Protocol } from '../src/api/types';
import {
  FORMAT_EXTENSIONS,
  FORMAT_LABELS,
  FORMAT_LINK_SUPPORTED,
  FORMAT_SHORT_LABELS,
  PROTOCOLS,
  PROTOCOL_FORMATS,
  PROTOCOL_LABELS,
  PROTOCOL_ROUTES,
  PROTOCOL_SHORT_LABELS,
} from '../src/generated/protocols';

describe('protocol metadata consumers', () => {
  it('derives PultRoutes short labels from generated catalog metadata', () => {
    for (const protocol of PROTOCOLS) {
      expect(protoShort(protocol)).toBe(PROTOCOL_SHORT_LABELS[protocol]);
    }
    expect(protoShort('testproto' as Protocol)).toBe('testproto');
  });

  it('derives TMA format choices from generated catalog formats', () => {
    for (const protocol of PROTOCOLS) {
      for (const route of PROTOCOL_ROUTES[protocol]) {
        const selected = formatForProfile({ protocol, route });
        expect(PROTOCOL_FORMATS[protocol]).toContain(selected.format);
        expect(selected.label).toContain(PROTOCOL_LABELS[protocol]);
      }
    }
    expect(formatForProfile({ protocol: 'awg', route: 'direct' })).toEqual({
      format: 'awg_conf',
      ext: 'conf',
      label: 'AmneziaWG .conf',
      link: false,
    });
    expect(formatForProfile({ protocol: 'hy2', route: 'cascade' })).toEqual({
      format: 'hysteria2_yaml',
      ext: 'yaml',
      label: 'Hysteria 2 YAML',
      link: false,
    });
    expect(formatForProfile({ protocol: 'hy2', route: 'direct' })).toEqual({
      format: 'hysteria2_uri',
      ext: 'uri',
      label: 'Hysteria 2 URI',
      link: true,
    });
    const fallback = formatForProfile({ protocol: 'testproto' as Protocol, route: 'direct' });
    expect(fallback.format).toBe('');
    expect(fallback.label).toBe('testproto');
  });

  it('keeps format labels, short labels, extensions and links in generated metadata', () => {
    expect(FORMAT_LABELS).toMatchObject({
      awg_conf: 'AmneziaWG .conf',
      hysteria2_uri: 'Hysteria 2 URI',
      hysteria2_yaml: 'Hysteria 2 YAML',
      mieru_json: 'Mieru JSON',
    });
    expect(FORMAT_SHORT_LABELS).toMatchObject({
      awg_conf: 'AWG .conf',
      hysteria2_uri: 'Hy2 .uri',
      hysteria2_yaml: 'Hy2 .yaml',
      mieru_json: 'Mieru .json',
    });
    expect(FORMAT_EXTENSIONS).toMatchObject({
      awg_conf: 'conf',
      hysteria2_uri: 'uri',
      hysteria2_yaml: 'yaml',
      mieru_json: 'json',
    });
    expect(FORMAT_LINK_SUPPORTED).toMatchObject({
      awg_conf: false,
      hysteria2_uri: true,
      hysteria2_yaml: false,
      mieru_json: false,
    });
    for (const protocol of PROTOCOLS) {
      for (const format of PROTOCOL_FORMATS[protocol]) {
        expect(FORMAT_LABELS[format]).toBeTruthy();
        expect(FORMAT_SHORT_LABELS[format]).toBeTruthy();
        expect(FORMAT_EXTENSIONS[format]).toBeTruthy();
        expect(typeof FORMAT_LINK_SUPPORTED[format]).toBe('boolean');
      }
    }
  });

  it('builds the TMA formats help block only from catalog metadata', () => {
    const rows = tmaFormatHelpRows();
    const covered = new Set(rows.map((row) => row.format));
    for (const protocol of PROTOCOLS) {
      for (const route of PROTOCOL_ROUTES[protocol]) {
        covered.add(formatForProfile({ protocol, route }).format);
      }
      for (const format of PROTOCOL_FORMATS[protocol]) expect(covered.has(format)).toBe(true);
    }
    for (const row of rows) {
      expect(row.label).toBe(PROTOCOL_LABELS[row.protocol]);
      expect(row.ext).toBe(FORMAT_EXTENSIONS[row.format]);
      expect(row.link).toBe(FORMAT_LINK_SUPPORTED[row.format]);
      expect(row.routeTitle).not.toBe('');
    }
    const awg = rows.find((row) => row.format === 'awg_conf');
    expect(awg).toMatchObject({ label: 'AmneziaWG', ext: 'conf', link: false });
    expect(awg?.routes).toEqual(['direct', 'cascade']);
    const uri = rows.find((row) => row.format === 'hysteria2_uri');
    expect(uri).toMatchObject({ ext: 'uri', link: true });
  });
});
