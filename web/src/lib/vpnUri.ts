/**
 * Сборка AmneziaVPN `vpn://` ссылки из проверенного клиентского AWG `.conf`.
 *
 * Формат совпадает с generate_vpn_uri из amneziawg-installer: outer JSON
 * zlib-сжат, перед сжатыми данными идёт 4-байтовая big-endian длина outer JSON,
 * всё закодировано base64url без padding. Секреты остаются только в памяти
 * страницы и не логируются.
 */

interface AwgConfSection {
  values: Map<string, string[]>;
}

function pushValue(section: AwgConfSection, key: string, value: string): void {
  const existing = section.values.get(key);
  if (existing) existing.push(value);
  else section.values.set(key, [value]);
}

function parseAwgConf(conf: string): { iface: AwgConfSection; peer: AwgConfSection } {
  const iface: AwgConfSection = { values: new Map() };
  const peer: AwgConfSection = { values: new Map() };
  let current: AwgConfSection | null = null;

  for (const rawLine of conf.replace(/^\uFEFF/, '').split(/\r?\n/)) {
    const line = rawLine.trim();
    if (!line || line.startsWith('#') || line.startsWith(';')) continue;
    if (line.startsWith('[') && line.endsWith(']')) {
      const name = line.slice(1, -1).trim().toLowerCase();
      current = name === 'interface' ? iface : name === 'peer' ? peer : null;
      continue;
    }
    if (!current) continue;
    const eq = line.indexOf('=');
    if (eq <= 0) continue;
    const key = line.slice(0, eq).trim().toLowerCase();
    const value = line.slice(eq + 1).trim();
    pushValue(current, key, value);
  }
  return { iface, peer };
}

function firstValue(section: AwgConfSection, key: string): string {
  return section.values.get(key)?.find((v) => v !== '') ?? '';
}

function allValues(section: AwgConfSection, key: string): string[] {
  return section.values.get(key) ?? [];
}

function stripCidrSuffix(address: string): string {
  return address.trim().replace(/\/[0-9]+$/, '');
}

function isV6SinkAddr(address: string): boolean {
  return address.toLowerCase().startsWith('fddd:2c4:2c4:ffff:');
}

function parseEndpoint(raw: string): { host: string; port: number } {
  const value = raw.trim();
  let host = '';
  let portText = '';
  if (value.startsWith('[')) {
    const close = value.indexOf(']:');
    if (close < 0) throw new Error('AWG .conf: некорректный IPv6 Endpoint');
    host = value.slice(1, close);
    portText = value.slice(close + 2);
  } else {
    const colon = value.lastIndexOf(':');
    if (colon <= 0) throw new Error('AWG .conf: в Endpoint не указан порт');
    host = value.slice(0, colon);
    portText = value.slice(colon + 1);
  }
  const port = Number(portText);
  if (!Number.isInteger(port) || port < 1 || port > 65535) {
    throw new Error('AWG .conf: некорректный порт в Endpoint');
  }
  return { host, port };
}

async function deflateZlib(data: Uint8Array): Promise<Uint8Array> {
  if (typeof CompressionStream !== 'function') {
    throw new Error('Браузер не поддерживает CompressionStream для ссылки vpn://');
  }
  const stream = new CompressionStream('deflate');
  const writer = stream.writable.getWriter();
  const writing = writer.write(new Uint8Array(data)).then(() => writer.close());
  const reader = stream.readable.getReader();
  const chunks: Uint8Array[] = [];
  let total = 0;
  try {
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      if (value) {
        chunks.push(value);
        total += value.length;
      }
    }
    await writing;
  } catch (err) {
    await writing.catch(() => undefined);
    throw err;
  }
  const out = new Uint8Array(total);
  let offset = 0;
  for (const chunk of chunks) {
    out.set(chunk, offset);
    offset += chunk.length;
  }
  return out;
}

function toBase64Url(bytes: Uint8Array): string {
  let binary = '';
  const chunkSize = 0x8000;
  for (let i = 0; i < bytes.length; i += chunkSize) {
    binary += String.fromCharCode(...bytes.subarray(i, i + chunkSize));
  }
  return btoa(binary).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

export async function buildAwgVpnUri(conf: string, description = 'Avari VPN'): Promise<string> {
  const { iface, peer } = parseAwgConf(conf);
  const privateKey = firstValue(iface, 'privatekey');
  const addressLine = firstValue(iface, 'address');
  const serverPubKey = firstValue(peer, 'publickey');
  const endpointRaw = firstValue(peer, 'endpoint');

  if (!privateKey) throw new Error('AWG .conf: отсутствует PrivateKey');
  if (!addressLine) throw new Error('AWG .conf: отсутствует Address');
  if (!serverPubKey) throw new Error('AWG .conf: отсутствует PublicKey сервера');
  if (!endpointRaw) throw new Error('AWG .conf: отсутствует Endpoint');

  const addressParts = addressLine.split(',').map((part) => part.trim()).filter(Boolean);
  const clientIp = stripCidrSuffix(addressParts[0] ?? '');
  if (!clientIp) throw new Error('AWG .conf: не удалось разобрать Address');
  let clientIpv6 = addressParts[1] ? stripCidrSuffix(addressParts[1]) : '';
  if (clientIpv6 && isV6SinkAddr(clientIpv6)) clientIpv6 = '';

  const { host, port } = parseEndpoint(endpointRaw);

  const required = ['h1', 'h2', 'h3', 'h4', 'jc', 'jmin', 'jmax', 's1', 's2', 's3', 's4'] as const;
  for (const key of required) {
    if (!firstValue(iface, key)) throw new Error(`AWG .conf: отсутствует параметр ${key.toUpperCase()}`);
  }

  const allowedIps = allValues(peer, 'allowedips')
    .flatMap((value) => value.split(','))
    .map((value) => value.trim())
    .filter(Boolean);
  if (allowedIps.length === 0) allowedIps.push('0.0.0.0/0');

  const dns = allValues(iface, 'dns')
    .join(',')
    .split(',')
    .map((value) => value.trim())
    .filter(Boolean);
  const dns1 = dns[0] || '1.1.1.1';
  const dns2 = dns[1] || dns1;

  const mtuRaw = firstValue(iface, 'mtu') || firstValue(peer, 'mtu');
  const mtu = /^\d+$/.test(mtuRaw) ? mtuRaw : '1280';
  const keepaliveRaw = firstValue(iface, 'persistentkeepalive') || firstValue(peer, 'persistentkeepalive');
  const keepalive = /^\d+$/.test(keepaliveRaw) ? keepaliveRaw : '33';

  const psk = firstValue(peer, 'presharedkey');
  const iValues = ['i1', 'i2', 'i3', 'i4', 'i5'].map((key) => firstValue(iface, key));
  const hasCps = iValues.some(Boolean);
  const hpk = firstValue(iface, 'headerprotectionkey');
  const cpa = firstValue(iface, 'contentpaddingaddition');

  // Как в awg_common.sh: chomp снимает только завершающий перевод строки.
  const rawConf = conf.endsWith('\n') ? conf.slice(0, -1) : conf;

  const inner: Record<string, unknown> = {
    H1: firstValue(iface, 'h1'),
    H2: firstValue(iface, 'h2'),
    H3: firstValue(iface, 'h3'),
    H4: firstValue(iface, 'h4'),
    Jc: firstValue(iface, 'jc'),
    Jmin: firstValue(iface, 'jmin'),
    Jmax: firstValue(iface, 'jmax'),
    S1: firstValue(iface, 's1'),
    S2: firstValue(iface, 's2'),
    S3: firstValue(iface, 's3'),
    S4: firstValue(iface, 's4'),
  };
  if (hasCps) {
    inner.I1 = iValues[0]!;
    inner.I2 = iValues[1]!;
    inner.I3 = iValues[2]!;
    inner.I4 = iValues[3]!;
    inner.I5 = iValues[4]!;
  }
  if (hpk) inner.HeaderProtectionKey = hpk;
  if (cpa) inner.ContentPaddingAddition = cpa;
  inner.allowed_ips = allowedIps;
  inner.client_ip = clientIp;
  inner.client_ipv6 = clientIpv6;
  inner.client_priv_key = privateKey;
  if (psk) inner.psk_key = psk;
  inner.config = rawConf;
  inner.hostName = host;
  inner.mtu = mtu;
  inner.persistent_keep_alive = keepalive;
  inner.port = port;
  inner.server_pub_key = serverPubKey;

  const outer = {
    containers: [
      {
        awg: {
          isThirdPartyConfig: true,
          last_config: JSON.stringify(inner),
          port: String(port),
          protocol_version: '2',
          transport_proto: 'udp',
        },
        container: 'amnezia-awg',
      },
    ],
    defaultContainer: 'amnezia-awg',
    description,
    dns1,
    dns2,
    hostName: host,
  };

  const outerBytes = new TextEncoder().encode(JSON.stringify(outer));
  const compressed = await deflateZlib(outerBytes);
  const payload = new Uint8Array(4 + compressed.length);
  new DataView(payload.buffer).setUint32(0, outerBytes.length, false);
  payload.set(compressed, 4);
  return `vpn://${toBase64Url(payload)}`;
}
