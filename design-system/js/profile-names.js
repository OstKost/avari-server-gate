/* ==========================================================================
   Avari Design System — генерация имён профилей
   Шаблон: {node}-{proto}-{route}-{dev}{nn}, ≤15 ASCII-символов
   Пример-эталон: ag-hy2-d-ph01
   ========================================================================== */
(function () {
  'use strict';

  const SERVERS = {
    angmar: {
      value: 'angmar', name: 'Angmar', code: 'FI', country: 'Финляндия',
      label: 'Angmar · Финляндия — Direct · Hy2, Mieru (проверка)',
      shortLabel: 'Angmar · Финляндия',
      protocols: ['hy2', 'mieru'], defaultProtocol: 'hy2', cascade: false
    },
    bree: {
      value: 'bree', name: 'Bree', code: 'DE', country: 'Германия',
      label: 'Bree · Германия — Exit и Direct · AWG, Hy2, Mieru',
      shortLabel: 'Bree · Германия',
      protocols: ['awg', 'hy2', 'mieru'], defaultProtocol: 'awg', cascade: true
    },
    mirkwood: {
      value: 'mirkwood', name: 'Mirkwood', code: 'RU', country: 'Россия',
      label: 'Mirkwood · Россия — Entry и Direct · AWG, Hy2',
      shortLabel: 'Mirkwood · Россия',
      protocols: ['awg', 'hy2'], defaultProtocol: 'awg', cascade: true
    },
    narsil: {
      value: 'narsil', name: 'Narsil', code: 'NL', country: 'Нидерланды',
      label: 'Narsil · Нидерланды — Exit и Direct · AWG, Hy2',
      shortLabel: 'Narsil · Нидерланды',
      protocols: ['awg', 'hy2'], defaultProtocol: 'awg', cascade: true
    },
    isengard: {
      value: 'isengard', name: 'Isengard', code: 'DE', country: 'Германия',
      label: 'Isengard · Германия — недоступен',
      shortLabel: 'Isengard · Германия',
      protocols: ['hy2'], defaultProtocol: 'hy2', cascade: true, disabled: true
    }
  };

  const PROTOCOLS = {
    awg: { short: 'AWG', label: 'AmneziaWG', optionLabel: 'AmneziaWG — AWG', code: 'awg' },
    hy2: { short: 'Hy2', label: 'Hy2', optionLabel: 'Hy2', code: 'hy2' },
    mieru: { short: 'Mieru', label: 'Mieru', optionLabel: 'Mieru', code: 'mi' }
  };

  const NODE_CODES = {
    angmar: 'ag', bree: 'br', mirkwood: 'mw', narsil: 'ns', isengard: 'is', mithlond: 'mt'
  };

  const DEVICE_ORDER = ['phone', 'laptop', 'pc', 'tablet', 'router', 'tv'];
  const DEVICES = {
    phone: { name: 'Phone', label: 'Phone — телефон', code: 'ph' },
    laptop: { name: 'Laptop', label: 'Laptop — ноутбук', code: 'lt' },
    pc: { name: 'PC', label: 'PC — компьютер', code: 'pc' },
    tablet: { name: 'Tablet', label: 'Tablet — планшет', code: 'tb' },
    router: { name: 'Router', label: 'Router — роутер', code: 'rt' },
    tv: { name: 'TV', label: 'TV — телевизор', code: 'tv' }
  };

  /* Уже существующие профили пользователя (демо-сценарий) */
  const EXISTING = [
    'mw-awg-c-lt01',
    'br-awg-d-pc01',
    'ag-hy2-d-ph01',
    'is-hy2-d-tb01'
  ];

  const DEFAULTS = { server: 'angmar', protocol: 'hy2', route: 'direct', device: 'phone' };

  function norm(value) {
    return String(value || '').trim().toLowerCase();
  }

  function nodeCode(parts) {
    const server = SERVERS[parts.server] || SERVERS.angmar;
    const key = norm(server.value || server.name);
    const known = NODE_CODES[key];
    if (known) return known;
    const compact = key.replace(/[^a-z0-9]/g, '').slice(0, 2);
    if (!compact) return 'nd';
    return compact.length === 1 ? compact + 'x' : compact;
  }

  function protocolCode(protocol) {
    const p = PROTOCOLS[protocol] || PROTOCOLS.hy2;
    return p.code;
  }

  function deviceCode(device) {
    const d = DEVICES[device] || DEVICES.phone;
    return d.code;
  }

  function prefixName(parts) {
    const p = Object.assign({}, DEFAULTS, parts || {});
    const route = p.route === 'cascade' ? 'c' : 'd';
    return [nodeCode(p), protocolCode(p.protocol), route, deviceCode(p.device)].join('-');
  }

  function nextName(parts, extra) {
    const prefix = prefixName(parts);
    let max = 0;
    EXISTING.concat(extra || []).forEach(function (name) {
      if (typeof name !== 'string' || !name.startsWith(prefix)) return;
      const suffix = name.slice(prefix.length);
      if (!/^\d+$/.test(suffix)) return;
      const n = Number(suffix);
      if (n > max) max = n;
    });
    const seq = max + 1;
    const suffix = seq <= 99 ? String(seq).padStart(2, '0') : String(seq);
    return prefix + suffix;
  }

  function baseName(parts) {
    return nextName(parts || DEFAULTS, []);
  }

  function isDuplicate(name) {
    const n = norm(name);
    if (!n) return false;
    return EXISTING.some(function (existing) { return norm(existing) === n; });
  }

  function rotateDevices(currentDevice) {
    const idx = Math.max(0, DEVICE_ORDER.indexOf(currentDevice));
    const out = [];
    for (let step = 1; step < DEVICE_ORDER.length; step++) {
      const d = DEVICE_ORDER[(idx + step) % DEVICE_ORDER.length];
      if (d !== currentDevice) out.push(d);
    }
    return out;
  }

  function suggestions(parts, currentName) {
    const p = Object.assign({}, DEFAULTS, parts || {});
    const server = SERVERS[p.server] || SERVERS.angmar;
    const current = String(currentName || '').trim();
    const out = [];
    const seen = new Set([norm(current)]);
    function push(candidate) {
      const key = norm(candidate);
      if (!candidate || seen.has(key)) return;
      seen.add(key);
      out.push(candidate);
    }
    push(nextName(p, out));

    rotateDevices(p.device).slice(0, 3).forEach(function (device) {
      push(nextName(Object.assign({}, p, { device: device }), out));
    });

    server.protocols.forEach(function (protocol) {
      if (protocol !== p.protocol) push(nextName(Object.assign({}, p, { protocol: protocol }), out));
    });

    const altRoute = p.route === 'cascade' ? 'direct' : 'cascade';
    if (altRoute === 'direct' || server.cascade) {
      push(nextName(Object.assign({}, p, { route: altRoute }), out));
    }

    return out.slice(0, 7);
  }

  window.AvariProfileNames = {
    SERVERS: SERVERS,
    PROTOCOLS: PROTOCOLS,
    DEVICES: DEVICES,
    DEVICE_ORDER: DEVICE_ORDER,
    EXISTING: EXISTING,
    DEFAULTS: DEFAULTS,
    TEMPLATE_EXAMPLE: 'ag-hy2-d-ph01',
    baseName: baseName,
    isDuplicate: isDuplicate,
    suggestions: suggestions
  };
})();
