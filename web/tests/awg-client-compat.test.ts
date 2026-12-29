import { describe, expect, it } from 'vitest';
import QRCode from 'qrcode';
import { qrSvgDataUrl } from '../src/lib/qr';
import {
  AWG_CLIENT_NAME_MAX,
  profileDownloadBaseName,
  sanitizeAwgImportBaseName,
} from '../src/components/portal/names';
import type { Profile } from '../src/api/types';

const denseAwgConf = `[Interface]
PrivateKey = ${'A'.repeat(43)}=
Address = 10.66.66.32/32
DNS = 1.1.1.1, 1.0.0.1
MTU = 1360
Jc = 4
Jmin = 40
Jmax = 70
S1 = 10
S2 = 20
S3 = 30
S4 = 40
H1 = 123456789
H2 = 987654321
H3 = 111111111
H4 = 222222222
I1 = <b 0000000000000000>
I2 = <b 0000000000000000>
I3 = <b 0000000000000000>
I4 = <b 0000000000000000>
I5 = <b 0000000000000000>
HeaderProtectionKey = ${'B'.repeat(43)}=
ContentPaddingAddition = 32

[Peer]
PublicKey = ${'C'.repeat(43)}=
PresharedKey = ${'D'.repeat(43)}=
Endpoint = vpn.example.com:51820
AllowedIPs = 0.0.0.0/0, ::/0
PersistentKeepalive = 25
`;

function awgProfile(technicalName: string): Profile {
  return { technical_name: technicalName, protocol: 'awg' } as Profile;
}

describe('AmneziaWG QR and import filename compatibility', () => {
  it('renders dense AWG payload as a large L-level QR with a 4-module quiet zone', async () => {
    const url = await qrSvgDataUrl(denseAwgConf);
    const svg = decodeURIComponent(url.slice(url.indexOf(',') + 1));
    const low = QRCode.create(denseAwgConf, { errorCorrectionLevel: 'L' });
    const medium = QRCode.create(denseAwgConf, { errorCorrectionLevel: 'M' });

    expect(svg).toContain('width="1024"');
    expect(svg).toContain('height="1024"');
    expect(svg).toContain(`viewBox="0 0 ${low.modules.size + 8} ${low.modules.size + 8}"`);
    expect(low.modules.size).toBeLessThan(medium.modules.size);
  });

  it('keeps valid short AWG technical names unchanged', () => {
    expect(profileDownloadBaseName(awgProfile('mi-awg-c-pc02'))).toBe('mi-awg-c-pc02');
  });

  it('sanitizes legacy or unsafe names to the Android tunnel name rule', () => {
    for (const raw of ['avari-long-profile-name.conf', 'мой профиль (1)', '---']) {
      const safe = sanitizeAwgImportBaseName(raw);
      expect(safe).toMatch(/^[A-Za-z0-9_=+.-]{1,15}$/);
      expect(safe.length).toBeLessThanOrEqual(AWG_CLIENT_NAME_MAX);
    }
    expect(sanitizeAwgImportBaseName('---')).toBe('avari-awg');
    expect(sanitizeAwgImportBaseName('мой профиль (1)')).toBe('1');
  });
});
