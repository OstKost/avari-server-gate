/* ==========================================================================
   Avari Design System — генерация имён профилей
   Шаблон по умолчанию: Сервер-Страна-Протокол-Тип-Устройство
   Пример-эталон: Angmar-NL-Hy2-Direct-Phone
   ========================================================================== */
(function () {
  'use strict';

  const SERVERS = {
    angmar: {
      value: 'angmar', name: 'Angmar', code: 'NL', country: 'Нидерланды',
      label: 'Angmar · Нидерланды — Direct · Hy2, Mieru (проверка)',
      shortLabel: 'Angmar · Нидерланды',
      protocols: ['hy2', 'mieru'], defaultProtocol: 'hy2', cascade: false
    },
    bree: {
      value: 'bree', name: 'Bree', code: 'NL', country: 'Нидерланды',
      label: 'Bree · Нидерланды — Exit и Direct · AWG, Hy2, Mieru',
      shortLabel: 'Bree · Нидерланды',
      protocols: ['awg', 'hy2', 'mieru'], defaultProtocol: 'awg', cascade: true
    },
    rivendell: {
      value: 'rivendell', name: 'Rivendell', code: 'RU', country: 'Россия',
      label: 'Rivendell · Россия — Entry и Direct · AWG, Hy2',
      shortLabel: 'Rivendell · Россия',
      protocols: ['awg', 'hy2'], defaultProtocol: 'awg', cascade: true
    },
    narsil: {
      value: 'narsil', name: 'Narsil', code: 'US', country: 'США',
      label: 'Narsil · США — Exit и Direct · AWG, Hy2',
      shortLabel: 'Narsil · США',
      protocols: ['awg', 'hy2'], defaultProtocol: 'awg', cascade: true
    },
    isengard: {
      value: 'isengard', name: 'Isengard', code: 'FI', country: 'Финляндия',
      label: 'Isengard · Финляндия — недоступен',
      shortLabel: 'Isengard · Финляндия',
      protocols: ['hy2'], defaultProtocol: 'hy2', cascade: true, disabled: true
    }
  };

  const PROTOCOLS = {
    awg: { short: 'AWG', label: 'AmneziaWG', optionLabel: 'AmneziaWG — AWG' },
    hy2: { short: 'Hy2', label: 'Hy2', optionLabel: 'Hy2' },
    mieru: { short: 'Mieru', label: 'Mieru', optionLabel: 'Mieru' }
  };

  const DEVICE_ORDER = ['phone', 'laptop', 'pc', 'tablet', 'router', 'tv'];
  const DEVICES = {
    phone: { name: 'Phone', label: 'Phone — телефон' },
    laptop: { name: 'Laptop', label: 'Laptop — ноутбук' },
    pc: { name: 'PC', label: 'PC — компьютер' },
    tablet: { name: 'Tablet', label: 'Tablet — планшет' },
    router: { name: 'Router', label: 'Router — роутер' },
    tv: { name: 'TV', label: 'TV — телевизор' }
  };

  /* Уже существующие профили пользователя (демо-сценарий) */
  const EXISTING = [
    'Rivendell-RU-AWG-Cascade-Laptop',
    'Bree-NL-AWG-Direct-PC',
    'Angmar-NL-Hy2-Direct-Phone',
    'Isengard-FI-Hy2-Direct-Tablet'
  ];

  const DEFAULTS = { server: 'angmar', protocol: 'hy2', route: 'direct', device: 'phone' };

  function norm(value) {
    return String(value || '').trim().toLowerCase();
  }

  function deviceName(device) {
    return DEVICES[device] ? DEVICES[device].name : 'Phone';
  }

  function baseName(parts) {
    const p = parts || DEFAULTS;
    const server = SERVERS[p.server] || SERVERS.angmar;
    const protocol = PROTOCOLS[p.protocol] || PROTOCOLS.hy2;
    const route = p.route === 'cascade' ? 'Cascade' : 'Direct';
    return [server.name, server.code, protocol.short, route, deviceName(p.device)].join('-');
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
    const base = baseName(p);
    const current = String(currentName || '').trim();
    const out = [];
    const seen = new Set([norm(current)]);
    function push(name) {
      const key = norm(name);
      if (!name || seen.has(key)) return;
      seen.add(key);
      out.push(name);
    }

    if (current && norm(current) !== norm(base)) push(base);

    // Если имя уже занято — сначала предлагаем свободный номерной вариант
    if (isDuplicate(current) || (!current && isDuplicate(base))) {
      for (let n = 2; n <= 9; n++) {
        const candidate = base + '-' + n;
        if (!isDuplicate(candidate)) { push(candidate); break; }
      }
    }

    // Похожие по устройству
    rotateDevices(p.device).slice(0, 3).forEach(function (device) {
      push(baseName(Object.assign({}, p, { device: device })));
    });

    // Похожие по протоколу (только поддерживаемые сервером)
    server.protocols.forEach(function (protocol) {
      if (protocol !== p.protocol) push(baseName(Object.assign({}, p, { protocol: protocol })));
    });

    // Похожий по типу подключения
    const altRoute = p.route === 'cascade' ? 'direct' : 'cascade';
    if (altRoute === 'direct' || server.cascade) {
      push(baseName(Object.assign({}, p, { route: altRoute })));
    }

    // Нумерованный вариант, если имя свободно
    if (!isDuplicate(base) && !isDuplicate(current)) push(base + '-2');

    return out.slice(0, 7);
  }

  window.AvariProfileNames = {
    SERVERS: SERVERS,
    PROTOCOLS: PROTOCOLS,
    DEVICES: DEVICES,
    DEVICE_ORDER: DEVICE_ORDER,
    EXISTING: EXISTING,
    DEFAULTS: DEFAULTS,
    TEMPLATE_EXAMPLE: 'Angmar-NL-Hy2-Direct-Phone',
    baseName: baseName,
    isDuplicate: isDuplicate,
    suggestions: suggestions
  };
})();
