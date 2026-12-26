import { describe, expect, it } from 'vitest';
import { inflateSync } from 'node:zlib';
import { buildAwgVpnUri } from '../src/lib/vpnUri';

const SAMPLE_CONF = `[Interface]
PrivateKey = EXAMPLE_ONLY_PRIVATE_KEY_BASE64=
Address = 10.66.66.32/32
DNS = 1.1.1.1, 1.0.0.1
MTU = 1280
Jc = 4
Jmin = 40
Jmax = 70
S1 = 12
S2 = 13
S3 = 14
S4 = 15
H1 = 100-200
H2 = 300-400
H3 = 500-600
H4 = 700-800
I1 = <b 0x0102030405060708090a0b0c0d0e0f10>
HeaderProtectionKey = EXAMPLE_ONLY_HPK_BASE64=
ContentPaddingAddition = 32-128

[Peer]
PublicKey = EXAMPLE_ONLY_SERVER_PUBLIC_KEY=
PresharedKey = EXAMPLE_ONLY_PSK_BASE64=
Endpoint = angmar.example.invalid:39743
AllowedIPs = 0.0.0.0/0, ::/0
PersistentKeepalive = 25
`;

function decodeVpnUri(uri: string): { outer: any; payload: Uint8Array } {
  expect(uri.startsWith('vpn://')).toBe(true);
  const raw = uri.slice('vpn://'.length);
  expect(raw).not.toContain('=');
  expect(raw).not.toContain('+');
  expect(raw).not.toContain('/');
  const payload = Buffer.from(raw.replace(/-/g, '+').replace(/_/g, '/'), 'base64');
  const length = payload.readUInt32BE(0);
  const jsonBytes = inflateSync(payload.subarray(4));
  expect(jsonBytes.length).toBe(length);
  return { outer: JSON.parse(jsonBytes.toString('utf8')), payload };
}

describe('buildAwgVpnUri', () => {
  it('собирает совместимый vpn:// URI из .conf без потери параметров', async () => {
    const uri = await buildAwgVpnUri(SAMPLE_CONF, 'Avari · Angmar (FI)');
    const { outer } = decodeVpnUri(uri);

    expect(outer.defaultContainer).toBe('amnezia-awg');
    expect(outer.description).toBe('Avari · Angmar (FI)');
    expect(outer.hostName).toBe('angmar.example.invalid');
    expect(outer.dns1).toBe('1.1.1.1');
    expect(outer.dns2).toBe('1.0.0.1');
    expect(outer.containers).toHaveLength(1);
    expect(outer.containers[0].container).toBe('amnezia-awg');
    expect(outer.containers[0].awg.isThirdPartyConfig).toBe(true);
    expect(outer.containers[0].awg.port).toBe('39743');
    expect(outer.containers[0].awg.protocol_version).toBe('2');
    expect(outer.containers[0].awg.transport_proto).toBe('udp');

    const inner = JSON.parse(outer.containers[0].awg.last_config);
    expect(inner).toMatchObject({
      H1: '100-200',
      H2: '300-400',
      H3: '500-600',
      H4: '700-800',
      Jc: '4',
      Jmin: '40',
      Jmax: '70',
      S1: '12',
      S2: '13',
      S3: '14',
      S4: '15',
      I1: '<b 0x0102030405060708090a0b0c0d0e0f10>',
      HeaderProtectionKey: 'EXAMPLE_ONLY_HPK_BASE64=',
      ContentPaddingAddition: '32-128',
      allowed_ips: ['0.0.0.0/0', '::/0'],
      client_ip: '10.66.66.32',
      client_ipv6: '',
      client_priv_key: 'EXAMPLE_ONLY_PRIVATE_KEY_BASE64=',
      psk_key: 'EXAMPLE_ONLY_PSK_BASE64=',
      config: SAMPLE_CONF.slice(0, -1),
      hostName: 'angmar.example.invalid',
      mtu: '1280',
      persistent_keep_alive: '25',
      port: 39743,
      server_pub_key: 'EXAMPLE_ONLY_SERVER_PUBLIC_KEY=',
    });
  });

  it('отбрасывает IPv6-адрес стока и не добавляет пустой psk_key', async () => {
    const conf = SAMPLE_CONF.replace('Address = 10.66.66.32/32', 'Address = 10.66.66.32/32, fddd:2c4:2c4:ffff::a42:421').replace(
      'PresharedKey = EXAMPLE_ONLY_PSK_BASE64=\n',
      '',
    );
    const { outer } = decodeVpnUri(await buildAwgVpnUri(conf));
    const inner = JSON.parse(outer.containers[0].awg.last_config);
    expect(inner.client_ipv6).toBe('');
    expect(inner.psk_key).toBeUndefined();
    expect(inner.config).toContain('Address = 10.66.66.32/32, fddd:2c4:2c4:ffff::a42:421');
  });

  it('явно сообщает об отсутствующих обязательных параметрах', async () => {
    await expect(buildAwgVpnUri('[Interface]\nPrivateKey = x\n')).rejects.toThrow(/Address/);
  });
});
