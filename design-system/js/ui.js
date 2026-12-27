/* ==========================================================================
   Avari Design System — shared UI behaviours
   No dependencies. Works over http(s) and file://.
   ========================================================================== */
(function () {
  'use strict';

  /* ---------- Motion curves (совпадают с токенами --ease-*) ---------- */
  const EASE = {
    standard: 'cubic-bezier(0.22, 1, 0.36, 1)',
    in: 'cubic-bezier(0.4, 0, 1, 1)',
    out: 'cubic-bezier(0, 0, 0.2, 1)',
    spring: 'cubic-bezier(0.34, 1.56, 0.64, 1)'
  };

  /* ---------- Icons sprite ---------- */
  const ICONS = {
    grid: '<rect x="3" y="3" width="7" height="7" rx="1.5"/><rect x="14" y="3" width="7" height="7" rx="1.5"/><rect x="3" y="14" width="7" height="7" rx="1.5"/><rect x="14" y="14" width="7" height="7" rx="1.5"/>',
    key: '<circle cx="15" cy="9" r="4"/><path d="M12 12 4 20v1h3v-2h2v-2h2l1.5-1.5"/>',
    wallet: '<path d="M4 7a2 2 0 0 1 2-2h12v4"/><path d="M4 7v10a2 2 0 0 0 2 2h14V9H6a2 2 0 0 1-2-2Z"/><path d="M16 13.5h2"/>',
    route: '<circle cx="5" cy="18" r="2"/><circle cx="12" cy="6" r="2"/><circle cx="19" cy="18" r="2"/><path d="m6.8 16.3 4-8.4M13.2 8l4 8.3"/>',
    server: '<rect x="4" y="3" width="16" height="7" rx="2"/><rect x="4" y="14" width="16" height="7" rx="2"/><path d="M8 6.5h.01M8 17.5h.01M12 6.5h4M12 17.5h4"/>',
    shield: '<path d="M12 3 5 6v5c0 4.5 3 7.5 7 10 4-2.5 7-5.5 7-10V6l-7-3Z"/>',
    'shield-check': '<path d="M12 3 5 6v5c0 4.5 3 7.5 7 10 4-2.5 7-5.5 7-10V6l-7-3Z"/><path d="m9 12 2 2 4-4"/>',
    'shield-alert': '<path d="M12 3 5 6v5c0 4.5 3 7.5 7 10 4-2.5 7-5.5 7-10V6l-7-3Z"/><path d="M12 8v4M12 15h.01"/>',
    bell: '<path d="M6 9a6 6 0 1 1 12 0c0 5 2 5 2 7H4c0-2 2-2 2-7Z"/><path d="M10 20a2 2 0 0 0 4 0"/>',
    inbox: '<path d="M4 13 6.5 5h11L20 13v6H4v-6Z"/><path d="M4 13h5l2 3h2l2-3h5"/>',
    users: '<path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2"/><circle cx="9" cy="7" r="4"/><path d="M22 21v-2a4 4 0 0 0-3-3.87M16 3.13a4 4 0 0 1 0 7.75"/>',
    user: '<path d="M20 21v-2a4 4 0 0 0-4-4H8a4 4 0 0 0-4 4v2"/><circle cx="12" cy="7" r="4"/>',
    search: '<circle cx="11" cy="11" r="7"/><path d="m20 20-3.5-3.5"/>',
    plus: '<path d="M12 5v14M5 12h14"/>',
    close: '<path d="m6 6 12 12M18 6 6 18"/>',
    menu: '<path d="M4 7h16M4 12h16M4 18h16"/>',
    'chevron-left': '<path d="m14.5 6-6 6 6 6"/>',
    'chevron-right': '<path d="m9.5 6 6 6-6 6"/>',
    'chevron-down': '<path d="m6 9.5 6 6 6-6"/>',
    'arrow-right': '<path d="M5 12h14M13 6l6 6-6 6"/>',
    'arrow-up-right': '<path d="M7 17 17 7M8 7h9v9"/>',
    check: '<path d="m5 12.5 4.5 4.5L19 7"/>',
    alert: '<path d="M12 4 3 20h18L12 4Z"/><path d="M12 9v5M12 17h.01"/>',
    info: '<circle cx="12" cy="12" r="9"/><path d="M12 11v5M12 8h.01"/>',
    globe: '<circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3c3 3 3 15 0 18M12 3c-3 3-3 15 0 18"/>',
    clock: '<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>',
    copy: '<rect x="8" y="8" width="12" height="12" rx="2"/><path d="M16 8V6a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h2"/>',
    download: '<path d="M12 4v11M8 11l4 4 4-4M5 20h14"/>',
    qr: '<rect x="3" y="3" width="7" height="7" rx="1"/><rect x="14" y="3" width="7" height="7" rx="1"/><rect x="3" y="14" width="7" height="7" rx="1"/><path d="M14 14h3v3h-3zM20 14h1M14 20h1M18 18h3v3h-3z"/>',
    refresh: '<path d="M20 11a8 8 0 0 0-14-4L4 9M4 4v5h5M4 13a8 8 0 0 0 14 4l2-2M20 20v-5h-5"/>',
    lock: '<rect x="4" y="10" width="16" height="11" rx="2"/><path d="M8 10V7a4 4 0 0 1 8 0v3"/>',
    fingerprint: '<path d="M12 10a2 2 0 0 0-2 2c0 3-1 5-2 6M14 12a4 4 0 0 0-8 0c0 2-.5 4-1 5M16 10a7 7 0 0 0-11 5M14 17c1-2 1-3 1-5M17 12c0 3-.5 6-2 8"/>',
    send: '<path d="m21 3-9.5 9.5M21 3l-6 18-4.5-8.5L2 8l19-5Z"/>',
    laptop: '<rect x="4" y="5" width="16" height="10" rx="1.5"/><path d="M2 19h20l-2-4H4l-2 4Z"/>',
    phone: '<rect x="7" y="2" width="10" height="20" rx="2.5"/><path d="M11 18h2"/>',
    tablet: '<rect x="4" y="2" width="16" height="20" rx="2.5"/><path d="M10 18h4"/>',
    tv: '<rect x="3" y="5" width="18" height="12" rx="2"/><path d="M8 21h8M12 17v4"/>',
    sliders: '<path d="M4 7h9M17 7h3M4 17h3M11 17h9"/><circle cx="15" cy="7" r="2"/><circle cx="9" cy="17" r="2"/>',
    logout: '<path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4M16 17l5-5-5-5M21 12H9"/>',
    trash: '<path d="M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13M10 11v5M14 11v5"/>',
    activity: '<path d="M3 12h4l2.5-7 5 14L17 12h4"/>',
    layers: '<path d="m12 3 9 5-9 5-9-5 9-5ZM3 13l9 5 9-5M3 17l9 5 9-5"/>',
    eye: '<path d="M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7S2 12 2 12Z"/><circle cx="12" cy="12" r="3"/>',
    file: '<path d="M6 3h8l4 4v14H6z"/><path d="M14 3v4h4M9 13h6M9 17h4"/>',
    dots: '<circle cx="5" cy="12" r="1"/><circle cx="12" cy="12" r="1"/><circle cx="19" cy="12" r="1"/>',
    terminal: '<rect x="3" y="4" width="18" height="16" rx="2"/><path d="m7 9 3 3-3 3M13 15h4"/>',
    zap: '<path d="M13 2 4 14h7l-1 8 9-12h-7l1-8Z"/>',
    'hard-drive': '<rect x="3" y="5" width="18" height="14" rx="2"/><path d="M3 13h18M7 16h.01M11 16h2"/>',
    'circle-check': '<circle cx="12" cy="12" r="9"/><path d="m8 12 3 3 5-6"/>',
    filter: '<path d="M4 5h16l-6 8v5l-4 2v-7L4 5Z"/>',
    card: '<rect x="3" y="5" width="18" height="14" rx="2"/><path d="M3 10h18M7 15h4"/>',
    calendar: '<rect x="3" y="5" width="18" height="16" rx="2"/><path d="M8 3v4M16 3v4M3 10h18"/>',
    wifi: '<path d="M2.5 8.5a15 15 0 0 1 19 0M5.5 12a10 10 0 0 1 13 0M8.5 15.5a5 5 0 0 1 7 0"/><circle cx="12" cy="19" r="1"/>',
    sparkles: '<path d="m12 3 1.7 4.8L18.5 9.5l-4.8 1.7L12 16l-1.7-4.8L5.5 9.5l4.8-1.7L12 3ZM19 15l.8 2.2L22 18l-2.2.8L19 21l-.8-2.2L16 18l2.2-.8L19 15Z"/>',
    power: '<path d="M12 3v9M6.3 6.3a8 8 0 1 0 11.4 0"/>',
    swap: '<path d="M7 4 3 8l4 4M3 8h14M17 20l4-4-4-4M21 16H7"/>',
    router: '<rect x="4" y="13" width="16" height="7" rx="2"/><path d="M8 16.5h.01M12 16.5h.01M7 13V9M17 13V9M7 9a5 5 0 0 1 10 0"/>',
    download_cloud: '<path d="M7 18a4 4 0 0 1-.5-8A6 6 0 0 1 18 9a4.5 4.5 0 0 1 .5 9H7Z"/><path d="M12 11v6M9.5 14.5 12 17l2.5-2.5"/>',
    archive: '<rect x="3" y="4" width="18" height="5" rx="1.6"/><path d="M5 9h14v9.5a1.8 1.8 0 0 1-1.8 1.8H6.8A1.8 1.8 0 0 1 5 18.5z"/><path d="M9.5 13h5"/>',
    'circle-x': '<circle cx="12" cy="12" r="9"/><path d="m9 9 6 6M15 9l-6 6"/>',
    moon: '<path d="M20.5 14.2A8.5 8.5 0 0 1 9.8 3.5a8.5 8.5 0 1 0 10.7 10.7z"/>',
    sun: '<circle cx="12" cy="12" r="4"/><path d="M12 2v2.5M12 19.5V22M4.9 4.9l1.8 1.8M17.3 17.3l1.8 1.8M2 12h2.5M19.5 12H22M4.9 19.1l1.8-1.8M17.3 6.7l1.8-1.8"/>',
    waves: '<path d="M3 8c3-3 6 3 9 0s6-3 9 0M3 13c3-3 6 3 9 0s6-3 9 0M3 18c3-3 6 3 9 0s6-3 9 0"/>'
  };

  /* ---------- Country flags (inline SVG, без внешних запросов и эмодзи) ----------
     Иконка страны — самостоятельный элемент .country-flag[data-country].
     Поддерживаемые коды легко расширять; для неизвестного кода показывается глобус. */
  const COUNTRY_NAMES = {
    'Россия': 'RU', 'Нидерланды': 'NL', 'США': 'US', 'Финляндия': 'FI',
    'Германия': 'DE', 'Чехия': 'CZ', 'Румыния': 'RO', 'Сингапур': 'SG'
  };
  const COUNTRY_TITLES = {
    RU: 'Россия', NL: 'Нидерланды', US: 'США', FI: 'Финляндия',
    DE: 'Германия', CZ: 'Чехия', RO: 'Румыния', SG: 'Сингапур'
  };
  const SERVER_COUNTRY_CODES = {
    Mirkwood: 'RU', Bree: 'DE', Fangorn: 'CZ', Narsil: 'NL', Angmar: 'FI',
    Isengard: 'DE', Dolguldur: 'US', Rivendell: 'RO', Mithlond: 'NL', Entmoot: 'NL'
  };

  function flagMarkup(code) {
    const c = String(code || '').toUpperCase();
    if (c === 'RU') {
      return '<rect width="24" height="16" fill="#fff"/>'
        + '<rect y="5.34" width="24" height="5.33" fill="#0039A6"/>'
        + '<rect y="10.67" width="24" height="5.33" fill="#D52B1E"/>';
    }
    if (c === 'NL') {
      return '<rect width="24" height="16" fill="#fff"/>'
        + '<rect width="24" height="5.34" fill="#AE1C28"/>'
        + '<rect y="10.67" width="24" height="5.33" fill="#21468B"/>';
    }
    if (c === 'US') {
      let stars = '';
      for (let row = 0; row < 4; row++) {
        for (let col = 0; col < 5; col++) {
          stars += '<circle cx="' + (1.5 + col * 1.75) + '" cy="' + (1.4 + row * 1.55) + '" r="0.42" fill="#fff"/>';
        }
      }
      let stripes = '<rect width="24" height="16" fill="#fff"/>';
      for (let i = 0; i < 7; i++) {
        stripes += '<rect y="' + (i * 32 / 13) + '" width="24" height="' + (16 / 13) + '" fill="#B22234"/>';
      }
      return stripes + '<rect width="10.4" height="8.62" fill="#3C3B6E"/>' + stars;
    }
    if (c === 'FI') {
      return '<rect width="24" height="16" fill="#fff"/>'
        + '<rect x="6.8" width="3.8" height="16" fill="#003580"/>'
        + '<rect y="5.9" width="24" height="3.8" fill="#003580"/>';
    }
    if (c === 'DE') {
      return '<rect width="24" height="16" fill="#000"/>'
        + '<rect y="5.34" width="24" height="5.33" fill="#DD0000"/>'
        + '<rect y="10.67" width="24" height="5.33" fill="#FFCE00"/>';
    }
    if (c === 'CZ') {
      return '<rect width="24" height="8" fill="#fff"/>'
        + '<rect y="8" width="24" height="8" fill="#D7141A"/>'
        + '<path d="M0 0 9.5 8 0 16Z" fill="#11457E"/>';
    }
    if (c === 'RO') {
      return '<rect width="8" height="16" fill="#002B7F"/>'
        + '<rect x="8" width="8" height="16" fill="#FCD116"/>'
        + '<rect x="16" width="8" height="16" fill="#CE1126"/>';
    }
    if (c === 'SG') {
      return '<rect width="24" height="16" fill="#fff"/>'
        + '<rect width="24" height="8" fill="#EF3340"/>'
        + '<circle cx="5.2" cy="4" r="2.2" fill="#fff"/>'
        + '<circle cx="6" cy="4" r="1.9" fill="#EF3340"/>';
    }
    return '<rect width="24" height="16" fill="#0d3b4a"/>'
      + '<g fill="none" stroke="#9ad8e8" stroke-width="1.35">'
      + '<circle cx="12" cy="8" r="5.3"/><path d="M6.7 8h10.6M12 2.7c2 2 2 8.6 0 10.6M12 2.7c-2 2-2 8.6 0 10.6"/>'
      + '</g>';
  }

  function countryFlagEl(code, variant) {
    const span = document.createElement('span');
    span.className = 'country-flag' + (variant ? ' country-flag--' + variant : '');
    span.setAttribute('data-country', String(code || '').toUpperCase());
    span.setAttribute('aria-hidden', 'true');
    span.dataset.flagReady = '1';
    span.innerHTML = '<svg viewBox="0 0 24 16" aria-hidden="true" focusable="false">' + flagMarkup(code) + '</svg>';
    return span;
  }

  function hydrateCountryFlags(root) {
    const scope = root && root.querySelectorAll ? root : document;
    const list = [];
    if (scope.matches && scope.matches('[data-country]:not([data-flag-ready])')) list.push(scope);
    scope.querySelectorAll('[data-country]:not([data-flag-ready])').forEach(function (el) { list.push(el); });
    list.forEach(function (el) {
      el.innerHTML = '<svg viewBox="0 0 24 16" aria-hidden="true" focusable="false">' + flagMarkup(el.getAttribute('data-country')) + '</svg>';
      el.dataset.flagReady = '1';
    });
  }

  function createCountryFlag(code, variant) {
    return countryFlagEl(code, variant);
  }

  function appendCountryText(parent, text) {
    const src = text == null ? '' : String(text);
    const re = /(Россия|Нидерланды|США|Финляндия|Германия|Чехия|Румыния|Сингапур|\b(?:RU|NL|US|FI|DE|CZ|RO|SG)\b)/g;
    let last = 0;
    let match;
    while ((match = re.exec(src))) {
      if (match.index > last) parent.appendChild(document.createTextNode(src.slice(last, match.index)));
      const token = match[0];
      const code = COUNTRY_NAMES[token] || (/^[A-Z]{2}$/.test(token) ? token : '');
      if (code) parent.appendChild(countryFlagEl(code, 'xs'));
      parent.appendChild(document.createTextNode(token));
      last = re.lastIndex;
    }
    if (last < src.length) parent.appendChild(document.createTextNode(src.slice(last)));
  }

  function countryText(el, text) {
    if (!el) return;
    el.textContent = '';
    appendCountryText(el, text);
  }

  function serverCountryCode(name) {
    return SERVER_COUNTRY_CODES[name] || '';
  }

  /* ---------- Animated icon specs (как в Avari Cluster / social-clone) ----------
     Иконка собирается из слоёв: ni-fill (заливка активного состояния),
     ni-stroke (контур, по которому бежит луч при наведении/активации),
     ni-cut (вырезы в заливке) и ni-tip (светящаяся точка на конце луча). */
  const TRACE_DURATION = 750;
  const TRACE_STAGGER = 90;
  let animIconUid = 0;

  function animFilter(id) {
    return '<filter id="' + id + '-g" x="-2" y="-2" width="5" height="5" filterUnits="objectBoundingBox"><feGaussianBlur stdDeviation="1.1" result="b"/><feMerge><feMergeNode in="b"/><feMergeNode in="SourceGraphic"/></feMerge></filter>';
  }
  function animTip(id) {
    return '<circle class="ni-tip" r="1.35" cx="0" cy="0" filter="url(#' + id + '-g)"/>';
  }
  function traceLayer(markup) {
    return markup.replace(/^<(\w+)/, '<$1 class="ni-stroke ni-cut" pathLength="1" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"');
  }
  function shapeIconSpec(shapes, strokes) {
    return function (id) {
      const mask = '<mask id="' + id + '-m" maskUnits="userSpaceOnUse" x="-2" y="-2" width="28" height="28">'
        + '<g fill="#fff" stroke="none">' + shapes.join('') + '</g>'
        + '<g fill="none" stroke="#000" stroke-linecap="round" stroke-linejoin="round" stroke-width="2.4">' + strokes.join('') + '</g>'
        + '</mask>';
      return '<defs>' + mask + animFilter(id) + '</defs>'
        + '<g class="ni-fill" mask="url(#' + id + '-m)"><g fill="currentColor" stroke="currentColor" stroke-width="1.9" stroke-linejoin="round">' + shapes.join('') + '</g></g>'
        + shapes.concat(strokes).map(traceLayer).join('')
        + animTip(id);
    };
  }
  function strokeIconSpec(paths) {
    return function (id) {
      return '<defs>' + animFilter(id) + '</defs>'
        + paths.map(function (d) {
          return '<path class="ni-stroke" d="' + d + '" pathLength="1" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"/>';
        }).join('')
        + animTip(id);
    };
  }

  const ANIM_ICON_SPECS = {
    key: function (id) {
      const shaft = 'M11.7 11.7 19.8 19.8';
      const tooth1 = 'M15.4 15.4l2-2';
      const tooth2 = 'M17.8 17.8l2-2';
      return '<defs>'
        + '<mask id="' + id + '-m" maskUnits="userSpaceOnUse" x="-2" y="-2" width="28" height="28">'
        + '<circle cx="8.5" cy="8.5" r="4.5" fill="#fff"/>'
        + '<path d="' + shaft + '" fill="none" stroke="#fff" stroke-width="3.2" stroke-linecap="round"/>'
        + '<path d="' + tooth1 + '" fill="none" stroke="#fff" stroke-width="1.9" stroke-linecap="round"/>'
        + '<path d="' + tooth2 + '" fill="none" stroke="#fff" stroke-width="1.9" stroke-linecap="round"/>'
        + '<circle cx="8.5" cy="8.5" r="1.9" fill="#000"/>'
        + '</mask>' + animFilter(id) + '</defs>'
        + '<g class="ni-fill" mask="url(#' + id + '-m)">'
        + '<circle cx="8.5" cy="8.5" r="4.5" fill="currentColor"/>'
        + '<path d="' + shaft + '" fill="none" stroke="currentColor" stroke-width="3.2" stroke-linecap="round"/>'
        + '<path d="' + tooth1 + '" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round"/>'
        + '<path d="' + tooth2 + '" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round"/>'
        + '</g>'
        + '<circle class="ni-stroke ni-cut" cx="8.5" cy="8.5" r="4.5" pathLength="1" fill="none" stroke="currentColor" stroke-width="1.9"/>'
        + '<circle class="ni-stroke ni-cut" cx="8.5" cy="8.5" r="1.9" pathLength="1" fill="none" stroke="currentColor" stroke-width="1.9"/>'
        + '<path class="ni-stroke ni-cut" d="' + shaft + '" pathLength="1" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round"/>'
        + '<path class="ni-stroke ni-cut" d="' + tooth1 + '" pathLength="1" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round"/>'
        + '<path class="ni-stroke ni-cut" d="' + tooth2 + '" pathLength="1" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round"/>'
        + animTip(id);
    },
    wallet: function (id) {
      const body = 'M4 7a2 2 0 0 1 2-2h11a2 2 0 0 1 2 2v1h-2.5a2.5 2.5 0 0 0 0 5H19v3a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2z';
      const pocket = 'M19 8v5h-2.5a2.5 2.5 0 0 1 0-5H19';
      return '<defs>'
        + '<mask id="' + id + '-m" maskUnits="userSpaceOnUse" x="-2" y="-2" width="28" height="28">'
        + '<path d="' + body + '" fill="#fff"/>'
        + '<path d="' + pocket + '" fill="none" stroke="#000" stroke-width="2.6" stroke-linecap="round" stroke-linejoin="round"/>'
        + '</mask>' + animFilter(id) + '</defs>'
        + '<g class="ni-fill" mask="url(#' + id + '-m)"><path d="' + body + '" fill="currentColor" stroke="currentColor" stroke-linejoin="round" stroke-width="1.9"/></g>'
        + '<path class="ni-stroke ni-cut" d="' + body + '" pathLength="1" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"/>'
        + '<path class="ni-stroke ni-cut" d="' + pocket + '" pathLength="1" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"/>'
        + animTip(id);
    },
    route: shapeIconSpec(
      ['<circle cx="5.5" cy="18" r="2.6"/>', '<circle cx="12" cy="6" r="2.6"/>', '<circle cx="18.5" cy="18" r="2.6"/>'],
      ['<path d="M7.4 16 10.2 8.2"/>', '<path d="M13.8 8.2 16.6 16"/>']
    ),
    inbox: shapeIconSpec(
      ['<path d="M5.2 5.5h13.6A1.7 1.7 0 0 1 20.5 7.2v9.6a1.7 1.7 0 0 1-1.7 1.7H5.2a1.7 1.7 0 0 1-1.7-1.7V7.2a1.7 1.7 0 0 1 1.7-1.7z"/>'],
      ['<path d="M3.5 12.6h4.7l1.3 2.3h5l1.3-2.3h4.7"/>']
    ),
    activity: shapeIconSpec(
      ['<rect x="3.5" y="4.5" width="17" height="11.5" rx="2.2"/>'],
      ['<path d="M6.5 10.5h3l1.5-3 2.5 6 1.5-3h2.5"/>', '<path d="M9 20h6"/>', '<path d="M12 16v4"/>']
    ),
    server: shapeIconSpec(
      ['<rect x="4" y="4" width="16" height="6" rx="1.6"/>', '<rect x="4" y="14" width="16" height="6" rx="1.6"/>'],
      ['<path d="M7.2 7h.01"/>', '<path d="M11 7h5"/>', '<path d="M7.2 17h.01"/>', '<path d="M11 17h5"/>']
    ),
    grid: shapeIconSpec(
      ['<rect x="3" y="3" width="7" height="7" rx="1.5"/>', '<rect x="14" y="3" width="7" height="7" rx="1.5"/>', '<rect x="3" y="14" width="7" height="7" rx="1.5"/>', '<rect x="14" y="14" width="7" height="7" rx="1.5"/>'],
      []
    ),
    clock: shapeIconSpec(
      ['<circle cx="12" cy="12" r="9"/>'],
      ['<path d="M12 7v5l3 2"/>']
    ),
    'circle-check': shapeIconSpec(
      ['<circle cx="12" cy="12" r="9"/>'],
      ['<path d="m8 12 3 3 5-6"/>']
    ),
    'circle-x': shapeIconSpec(
      ['<circle cx="12" cy="12" r="9"/>'],
      ['<path d="m9 9 6 6"/>', '<path d="M15 9l-6 6"/>']
    ),
    archive: shapeIconSpec(
      ['<rect x="3" y="4" width="18" height="5" rx="1.6"/>', '<path d="M5 9h14v9.5a1.8 1.8 0 0 1-1.8 1.8H6.8A1.8 1.8 0 0 1 5 18.5z"/>'],
      ['<path d="M9.5 13h5"/>']
    ),
    terminal: shapeIconSpec(
      ['<rect x="3" y="4" width="18" height="16" rx="2.2"/>'],
      ['<path d="m7 9 3 3-3 3"/>', '<path d="M13 15h4"/>']
    ),
    file: shapeIconSpec(
      ['<path d="M6 3h8l4 4v14H6z"/>'],
      ['<path d="M14 3v4h4"/>', '<path d="M9 13h6"/>', '<path d="M9 17h4"/>']
    ),
    user: shapeIconSpec(
      ['<circle cx="12" cy="7" r="4"/>', '<path d="M20 21v-2a4 4 0 0 0-4-4H8a4 4 0 0 0-4 4v2z"/>'],
      []
    ),
    'arrow-right': strokeIconSpec(['M5 12h14', 'M13 6l6 6-6 6']),
    moon: shapeIconSpec(
      ['<path d="M20.5 14.2A8.5 8.5 0 0 1 9.8 3.5a8.5 8.5 0 1 0 10.7 10.7z"/>'],
      []
    ),
    sun: function (id) {
      const shape = '<circle cx="12" cy="12" r="4"/>';
      const rays = '<path class="ni-stroke" d="M12 2v2.5M12 19.5V22M4.9 4.9l1.8 1.8M17.3 17.3l1.8 1.8M2 12h2.5M19.5 12H22M4.9 19.1l1.8-1.8M17.3 6.7l1.8-1.8" pathLength="1" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round"/>';
      return '<defs><mask id="' + id + '-m" maskUnits="userSpaceOnUse" x="-2" y="-2" width="28" height="28"><g fill="#fff" stroke="none">' + shape + '</g></mask>' + animFilter(id) + '</defs>'
        + '<g class="ni-fill" mask="url(#' + id + '-m)"><circle cx="12" cy="12" r="4" fill="currentColor" stroke="currentColor" stroke-width="1.9"/></g>'
        + '<circle class="ni-stroke ni-cut" cx="12" cy="12" r="4" pathLength="1" fill="none" stroke="currentColor" stroke-width="1.9"/>'
        + rays + animTip(id);
    },
    waves: strokeIconSpec([
      'M3 8c3-3 6 3 9 0s6-3 9 0',
      'M3 13c3-3 6 3 9 0s6-3 9 0',
      'M3 18c3-3 6 3 9 0s6-3 9 0'
    ])
  };

  Object.assign(ANIM_ICON_SPECS, {
    laptop: shapeIconSpec(
      ['<rect x="4" y="5" width="16" height="10" rx="1.8"/>'],
      ['<path d="M2 19h20l-2-4H4l-2 4Z"/>']
    ),
    phone: shapeIconSpec(
      ['<rect x="7" y="2" width="10" height="20" rx="2.5"/>'],
      ['<path d="M11 18h2"/>']
    ),
    tablet: shapeIconSpec(
      ['<rect x="4" y="2" width="16" height="20" rx="2.5"/>'],
      ['<path d="M10 18h4"/>']
    ),
    tv: shapeIconSpec(
      ['<rect x="3" y="5" width="18" height="12" rx="2"/>'],
      ['<path d="M8 21h8"/>', '<path d="M12 17v4"/>']
    ),
    'hard-drive': shapeIconSpec(
      ['<rect x="3" y="5" width="18" height="14" rx="2"/>'],
      ['<path d="M3 13h18"/>', '<path d="M7 16h.01"/>', '<path d="M11 16h2"/>']
    ),
    router: shapeIconSpec(
      ['<rect x="4" y="13" width="16" height="7" rx="2"/>'],
      ['<path d="M8 16.5h.01M12 16.5h.01"/>', '<path d="M7 13V9M17 13V9"/>', '<path d="M7 9a5 5 0 0 1 10 0"/>']
    ),
    globe: shapeIconSpec(
      ['<circle cx="12" cy="12" r="9"/>'],
      ['<path d="M3 12h18"/>', '<path d="M12 3c3 3 3 15 0 18"/>', '<path d="M12 3c-3 3-3 15 0 18"/>']
    ),
    bell: shapeIconSpec(
      ['<path d="M6 9a6 6 0 1 1 12 0c0 5 2 5 2 7H4c0-2 2-2 2-7Z"/>'],
      ['<path d="M10 20a2 2 0 0 0 4 0"/>']
    ),
    'shield-check': shapeIconSpec(
      ['<path d="M12 3 5 6v5c0 4.5 3 7.5 7 10 4-2.5 7-5.5 7-10V6l-7-3Z"/>'],
      ['<path d="m9 12 2 2 4-4"/>']
    ),
    'shield-alert': shapeIconSpec(
      ['<path d="M12 3 5 6v5c0 4.5 3 7.5 7 10 4-2.5 7-5.5 7-10V6l-7-3Z"/>'],
      ['<path d="M12 8v4M12 15h.01"/>']
    ),
    shield: shapeIconSpec(
      ['<path d="M12 3 5 6v5c0 4.5 3 7.5 7 10 4-2.5 7-5.5 7-10V6l-7-3Z"/>'],
      []
    ),
    sparkles: shapeIconSpec(
      ['<path d="m12 3 1.7 4.8L18.5 9.5l-4.8 1.7L12 16l-1.7-4.8L5.5 9.5l4.8-1.7L12 3Z"/>',
       '<path d="M19 15l.8 2.2L22 18l-2.2.8L19 21l-.8-2.2L16 18l2.2-.8L19 15Z"/>'],
      []
    ),
    qr: shapeIconSpec(
      ['<rect x="3" y="3" width="7" height="7" rx="1"/>', '<rect x="14" y="3" width="7" height="7" rx="1"/>',
       '<rect x="3" y="14" width="7" height="7" rx="1"/>', '<path d="M14 14h3v3h-3zM20 14h1M14 20h1M18 18h3v3h-3z"/>'],
      []
    ),
    plus: strokeIconSpec(['M12 5v14', 'M5 12h14']),
    download: strokeIconSpec(['M12 4v11', 'M8 11l4 4 4-4', 'M5 20h14']),
    refresh: strokeIconSpec(['M20 11a8 8 0 0 0-14-4L4 9', 'M4 4v5h5', 'M4 13a8 8 0 0 0 14 4l2-2', 'M20 20v-5h-5']),
    check: strokeIconSpec(['m5 12.5 4.5 4.5L19 7']),
    alert: shapeIconSpec(
      ['<path d="M12 4 3 20h18L12 4Z"/>'],
      ['<path d="M12 9v5M12 17h.01"/>']
    ),
    info: shapeIconSpec(
      ['<circle cx="12" cy="12" r="9"/>'],
      ['<path d="M12 11v5M12 8h.01"/>']
    ),
    search: strokeIconSpec(['M11 4a7 7 0 1 0 0 14 7 7 0 0 0 0-14Z', 'm16.5 16.5 3.5 3.5']),
    zap: shapeIconSpec(
      ['<path d="M13 2 4 14h7l-1 8 9-12h-7l1-8Z"/>'],
      []
    ),
    swap: strokeIconSpec(['M7 4 3 8l4 4', 'M3 8h14', 'M17 20l4-4-4-4', 'M21 16H7']),
    send: shapeIconSpec(
      ['<path d="m21 3-9.5 9.5M21 3l-6 18-4.5-8.5L2 8l19-5Z"/>'],
      []
    )
  });

  const genericSpecCache = {};
  function genericIconSpec(name) {
    if (genericSpecCache[name]) return genericSpecCache[name];
    const raw = ICONS[name] || '';
    genericSpecCache[name] = function (id) {
      const traced = raw.replace(/<(path|circle|rect|line|polyline|polygon|ellipse)\b/g, '<$1 class="ni-stroke" pathLength="1"');
      return '<defs>' + animFilter(id) + '</defs>' + traced + animTip(id);
    };
    return genericSpecCache[name];
  }
  function iconSpecFor(name) {
    if (!ICONS[name]) return null;
    return ANIM_ICON_SPECS[name] || genericIconSpec(name);
  }

  /* Индивидуальный характер движения иконок при наведении/клике.
     Трассировка контура общая, а transform-анимация подбирается по смыслу иконки. */
  const ICON_MOTIONS = {
    bell: { duration: 900, easing: 'cubic-bezier(0.36, 0.07, 0.19, 0.97)', keyframes: [
      { transform: 'rotate(0deg)' }, { transform: 'rotate(13deg)' }, { transform: 'rotate(-11deg)' },
      { transform: 'rotate(7deg)' }, { transform: 'rotate(-4deg)' }, { transform: 'rotate(0deg)' }
    ] },
    laptop: { duration: 620, keyframes: [
      { transform: 'translateY(0) scale(1)' }, { transform: 'translateY(-2px) scale(1.05)' },
      { transform: 'translateY(0) scale(1)' }, { transform: 'translateY(-1px) scale(1.02)' }, { transform: 'translateY(0) scale(1)' }
    ] },
    phone: { duration: 620, keyframes: [
      { transform: 'rotate(0deg) translateX(0)' }, { transform: 'rotate(-8deg) translateX(-1px)' },
      { transform: 'rotate(7deg) translateX(1px)' }, { transform: 'rotate(-4deg) translateX(0)' }, { transform: 'rotate(0deg) translateX(0)' }
    ] },
    tablet: { duration: 680, keyframes: [
      { transform: 'rotate(0deg)' }, { transform: 'rotate(-5deg) scale(1.04)' }, { transform: 'rotate(4deg) scale(1.04)' },
      { transform: 'rotate(-2deg)' }, { transform: 'rotate(0deg)' }
    ] },
    'hard-drive': { duration: 700, keyframes: [
      { transform: 'scale(1)' }, { transform: 'scale(0.94)' }, { transform: 'scale(1.08)' }, { transform: 'scale(1)' }
    ] },
    router: { duration: 720, keyframes: [
      { transform: 'translateY(0) scale(1)' }, { transform: 'translateY(-1px) scale(1.07)' },
      { transform: 'translateY(0) scale(1)' }, { transform: 'translateY(-1px) scale(1.04)' }, { transform: 'translateY(0) scale(1)' }
    ] },
    tv: { duration: 620, keyframes: [
      { transform: 'scale(1)' }, { transform: 'scale(1.07) rotate(-1deg)' }, { transform: 'scale(0.97)' }, { transform: 'scale(1.03)' }, { transform: 'scale(1)' }
    ] },
    globe: { duration: 760, keyframes: [
      { transform: 'rotate(0deg) scale(1)' }, { transform: 'rotate(-10deg) scale(1.05)' },
      { transform: 'rotate(8deg) scale(1.05)' }, { transform: 'rotate(0deg) scale(1)' }
    ] },
    route: { duration: 700, keyframes: [
      { transform: 'translateX(0)' }, { transform: 'translateX(1.5px)' }, { transform: 'translateX(-1px)' }, { transform: 'translateX(0)' }
    ] },
    activity: { duration: 760, keyframes: [
      { transform: 'scale(1)' }, { transform: 'scale(1.14)' }, { transform: 'scale(0.96)' }, { transform: 'scale(1.06)' }, { transform: 'scale(1)' }
    ] },
    sparkles: { duration: 760, keyframes: [
      { transform: 'rotate(0deg) scale(1)' }, { transform: 'rotate(16deg) scale(1.14)' },
      { transform: 'rotate(-10deg) scale(0.96)' }, { transform: 'rotate(0deg) scale(1)' }
    ] },
    zap: { duration: 560, keyframes: [
      { transform: 'scale(1)' }, { transform: 'scale(1.18) rotate(-6deg)' }, { transform: 'scale(0.96)' }, { transform: 'scale(1)' }
    ] },
    key: { duration: 720, keyframes: [
      { transform: 'rotate(0deg) scale(1)' }, { transform: 'rotate(-14deg) scale(1.06)' },
      { transform: 'rotate(8deg) scale(1.04)' }, { transform: 'rotate(0deg) scale(1)' }
    ] },
    qr: { duration: 680, keyframes: [
      { transform: 'scale(1)' }, { transform: 'scale(0.94)' }, { transform: 'scale(1.07)' }, { transform: 'scale(1)' }
    ] },
    refresh: { duration: 850, keyframes: [
      { transform: 'rotate(0deg)' }, { transform: 'rotate(360deg)' }
    ] },
    download: { duration: 620, keyframes: [
      { transform: 'translateY(0)' }, { transform: 'translateY(-2px)' }, { transform: 'translateY(1px)' }, { transform: 'translateY(0)' }
    ] },
    copy: { duration: 560, keyframes: [
      { transform: 'translate(0,0)' }, { transform: 'translate(1.5px,-1.5px)' }, { transform: 'translate(0,0)' }
    ] },
    plus: { duration: 560, keyframes: [
      { transform: 'rotate(0deg) scale(1)' }, { transform: 'rotate(90deg) scale(1.1)' }, { transform: 'rotate(0deg) scale(1)' }
    ] },
    send: { duration: 620, keyframes: [
      { transform: 'translate(0,0) rotate(0deg)' }, { transform: 'translate(2px,-2px) rotate(-8deg)' }, { transform: 'translate(0,0) rotate(0deg)' }
    ] },
    alert: { duration: 620, keyframes: [
      { transform: 'translateX(0)' }, { transform: 'translateX(-2px) rotate(-5deg)' }, { transform: 'translateX(2px) rotate(5deg)' },
      { transform: 'translateX(-1px) rotate(-2deg)' }, { transform: 'translateX(0)' }
    ] },
    search: { duration: 620, keyframes: [
      { transform: 'rotate(0deg)' }, { transform: 'rotate(-10deg) translateX(-1px)' }, { transform: 'rotate(8deg) translateX(1px)' }, { transform: 'rotate(0deg)' }
    ] },
    check: { duration: 560, keyframes: [
      { transform: 'scale(1)' }, { transform: 'scale(1.22)' }, { transform: 'scale(0.95)' }, { transform: 'scale(1)' }
    ] },
    'circle-check': { duration: 600, keyframes: [
      { transform: 'scale(1)' }, { transform: 'scale(0.9)' }, { transform: 'scale(1.15)' }, { transform: 'scale(1)' }
    ] },
    eye: { duration: 620, keyframes: [
      { transform: 'scaleY(1)' }, { transform: 'scaleY(0.55) scaleX(1.04)' }, { transform: 'scaleY(1)' }
    ] },
    swap: { duration: 680, keyframes: [
      { transform: 'rotate(0deg)' }, { transform: 'rotate(180deg)' }, { transform: 'rotate(0deg)' }
    ] },
    sliders: { duration: 620, keyframes: [
      { transform: 'translateX(0)' }, { transform: 'translateX(2px)' }, { transform: 'translateX(-1px)' }, { transform: 'translateX(0)' }
    ] },
    lock: { duration: 620, keyframes: [
      { transform: 'rotate(0deg)' }, { transform: 'rotate(-8deg)' }, { transform: 'rotate(6deg)' }, { transform: 'rotate(0deg)' }
    ] },
    fingerprint: { duration: 700, keyframes: [
      { transform: 'scale(1)', opacity: 1 }, { transform: 'scale(0.94)', opacity: 0.7 }, { transform: 'scale(1.06)', opacity: 1 }, { transform: 'scale(1)' }
    ] },
    shield: { duration: 640, keyframes: [
      { transform: 'scale(1)' }, { transform: 'scale(1.08)' }, { transform: 'scale(0.97)' }, { transform: 'scale(1)' }
    ] },
    'shield-check': { duration: 680, keyframes: [
      { transform: 'scale(1)' }, { transform: 'scale(0.92)' }, { transform: 'scale(1.1)' }, { transform: 'scale(1)' }
    ] },
    'shield-alert': { duration: 680, keyframes: [
      { transform: 'scale(1)' }, { transform: 'scale(0.94) rotate(-3deg)' }, { transform: 'scale(1.1) rotate(3deg)' }, { transform: 'scale(1)' }
    ] },
    server: { duration: 680, keyframes: [
      { transform: 'translateY(0)' }, { transform: 'translateY(-1.5px) scale(1.04)' }, { transform: 'translateY(0)' }
    ] },
    clock: { duration: 720, keyframes: [
      { transform: 'rotate(0deg)' }, { transform: 'rotate(0deg)' }, { transform: 'rotate(18deg)' }, { transform: 'rotate(0deg)' }
    ] },
    'arrow-right': { duration: 600, keyframes: [
      { transform: 'translateX(0)' }, { transform: 'translateX(3px)' }, { transform: 'translateX(0)' }
    ] },
    'chevron-right': { duration: 600, keyframes: [
      { transform: 'translateX(0)' }, { transform: 'translateX(2.5px)' }, { transform: 'translateX(0)' }
    ] },
    'chevron-left': { duration: 600, keyframes: [
      { transform: 'translateX(0)' }, { transform: 'translateX(-2.5px)' }, { transform: 'translateX(0)' }
    ] },
    'chevron-down': { duration: 600, keyframes: [
      { transform: 'translateY(0)' }, { transform: 'translateY(2px)' }, { transform: 'translateY(0)' }
    ] },
    moon: { duration: 720, keyframes: [
      { transform: 'rotate(0deg)' }, { transform: 'rotate(-12deg) scale(1.06)' }, { transform: 'rotate(0deg) scale(1)' }
    ] },
    sun: { duration: 760, keyframes: [
      { transform: 'rotate(0deg) scale(1)' }, { transform: 'rotate(45deg) scale(1.08)' }, { transform: 'rotate(0deg) scale(1)' }
    ] },
    waves: { duration: 760, keyframes: [
      { transform: 'translateX(0)' }, { transform: 'translateX(-2px)' }, { transform: 'translateX(2px)' }, { transform: 'translateX(0)' }
    ] },
    user: { duration: 640, keyframes: [
      { transform: 'scale(1) translateY(0)' }, { transform: 'scale(1.08) translateY(-1px)' }, { transform: 'scale(1) translateY(0)' }
    ] },
    trash: { duration: 600, keyframes: [
      { transform: 'rotate(0deg)' }, { transform: 'rotate(-8deg)' }, { transform: 'rotate(7deg)' }, { transform: 'rotate(0deg)' }
    ] },
    power: { duration: 680, keyframes: [
      { transform: 'scale(1)', opacity: 1 }, { transform: 'scale(1.08)', opacity: 0.75 }, { transform: 'scale(1)', opacity: 1 }
    ] },
    wifi: { duration: 720, keyframes: [
      { transform: 'scale(1)', opacity: 1 }, { transform: 'scale(1.08)', opacity: 0.72 }, { transform: 'scale(1)', opacity: 1 }
    ] },
    card: { duration: 640, keyframes: [
      { transform: 'translateY(0) rotate(0deg)' }, { transform: 'translateY(-2px) rotate(-2deg)' }, { transform: 'translateY(0) rotate(0deg)' }
    ] }
  };

  function injectSprite() {
    if (document.getElementById('avari-icons')) return;
    const symbols = Object.keys(ICONS)
      .map((name) => '<symbol id="i-' + name + '" viewBox="0 0 24 24">' + ICONS[name] + '</symbol>')
      .join('');
    const sprite = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
    sprite.setAttribute('id', 'avari-icons');
    sprite.setAttribute('aria-hidden', 'true');
    sprite.setAttribute('focusable', 'false');
    sprite.style.position = 'absolute';
    sprite.style.width = '0';
    sprite.style.height = '0';
    sprite.style.overflow = 'hidden';
    sprite.innerHTML = symbols;
    document.body.insertBefore(sprite, document.body.firstChild);
  }

  /* ---------- Animated icons ----------
     Прогрессивное усиление всех <svg class="icon"><use href="#i-…">:
     контур трассируется при наведении/фокусе/клике, у активных вкладок и
     навигации проявляется заливка, а движение подбирается по типу иконки. */
  const ANIM_ICON_GROUPS = '.lk-nav, .lk-tabbar, .ad-nav, .tma-tabbar, .tabs, .segmented, .theme-switch';
  const THEME_ICON_NAMES = { keys: 'moon', light: 'sun', tide: 'waves' };
  const boundAnimSvgs = new WeakSet();

  function genericIconMotion() {
    return { duration: TRACE_DURATION, easing: 'ease-out', keyframes: [
      { transform: 'rotate(-6deg)' }, { transform: 'rotate(0deg)' }
    ] };
  }

  function markLiveIcons(root) {
    const scope = root && root.querySelectorAll ? root : document;
    const selectors = '.lk-hero .icon, .tma-hero .icon, .lk-key-card__icon .icon, .tma-row__icon .icon';
    const list = [];
    if (scope.matches && scope.matches(selectors)) list.push(scope);
    scope.querySelectorAll(selectors).forEach(function (svg) { list.push(svg); });
    list.forEach(function (svg, index) {
      if (!svg.classList.contains('av-nav-svg')) return;
      svg.classList.add('av-live-svg');
      if (!svg.style.getPropertyValue('--live-delay')) {
        svg.style.setProperty('--live-delay', ((index % 6) * 0.16).toFixed(2) + 's');
      }
    });
  }

  function playLiveIntro(root) {
    if (prefersReducedMotion()) return;
    const scope = root && root.querySelectorAll ? root : document;
    const list = Array.prototype.slice.call(scope.querySelectorAll('.lk-hero .av-nav-svg, .tma-hero .av-nav-svg'));
    list.slice(0, 12).forEach(function (svg, index) {
      setTimeout(function () {
        if (svg.isConnected) runAnimTrace(svg);
      }, 120 + index * 85);
    });
  }

  function ringBell(svg) {
    if (!svg || prefersReducedMotion()) return;
    runAnimTrace(svg);
  }

  function traceEase(t) {
    let u = t;
    for (let i = 0; i < 6; i++) {
      const x = ((1.9 * u - 2.85) * u + 1.95) * u - t;
      const dx = (5.7 * u - 5.7) * u + 1.95;
      if (Math.abs(x) < 1e-5 || !dx) break;
      u -= x / dx;
    }
    u = Math.max(0, Math.min(1, u));
    return u * u * (3 - 2 * u);
  }

  function stopAnimTrace(svg) {
    if (!svg) return;
    cancelAnimationFrame(svg._animRaf || 0);
    svg._animRaf = 0;
    (svg._animAnims || []).forEach(function (anim) {
      try { anim.cancel(); } catch (e) {}
    });
    svg._animAnims = [];
    const tip = svg.querySelector('.ni-tip');
    if (tip) tip.style.opacity = '0';
  }

  function runAnimTrace(svg) {
    if (!svg || prefersReducedMotion() || typeof svg.animate !== 'function') return;
    const strokes = Array.prototype.slice.call(svg.querySelectorAll('.ni-stroke'));
    if (!strokes.length) return;
    stopAnimTrace(svg);
    const anims = [];
    strokes.forEach(function (stroke, index) {
      try {
        anims.push(stroke.animate([
          { strokeDashoffset: 1 },
          { strokeDashoffset: 0 }
        ], {
          duration: TRACE_DURATION,
          delay: index * TRACE_STAGGER,
          easing: 'cubic-bezier(0.65, 0, 0.35, 1)',
          fill: 'backwards'
        }));
      } catch (e) {}
    });
    const motion = ICON_MOTIONS[svg.getAttribute('data-anim-icon')] || genericIconMotion();
    try {
      anims.push(svg.animate(motion.keyframes, {
        duration: motion.duration || TRACE_DURATION,
        easing: motion.easing || 'ease-out'
      }));
    } catch (e) {}
    svg._animAnims = anims;

    const tip = svg.querySelector('.ni-tip');
    const first = strokes[0];
    if (!tip || !first) return;
    let length = 0;
    try { length = first.getTotalLength(); } catch (e) { length = 0; }
    if (!length) { tip.style.opacity = '0'; return; }
    const start = performance.now();
    tip.style.opacity = '0';
    const step = function (now) {
      const t = Math.min(1, (now - start) / TRACE_DURATION);
      try {
        const point = first.getPointAtLength(traceEase(t) * length);
        tip.setAttribute('cx', String(point.x));
        tip.setAttribute('cy', String(point.y));
      } catch (e) {}
      tip.style.opacity = String(t < 0.08 ? t / 0.08 : t > 0.85 ? Math.max(0, (1 - t) / 0.15) : 1);
      if (t < 1) {
        svg._animRaf = requestAnimationFrame(step);
      } else {
        tip.style.opacity = '0';
        svg._animRaf = 0;
      }
    };
    svg._animRaf = requestAnimationFrame(step);
  }

  function startAnimHold(svg, trace) {
    if (!svg || prefersReducedMotion()) return;
    const count = svg.querySelectorAll('.ni-stroke').length;
    const total = TRACE_DURATION + count * TRACE_STAGGER;
    svg.setAttribute('data-hold', '1');
    svg.style.setProperty('--ni-delay', '0s');
    if (trace) runAnimTrace(svg);
    if (svg._animHoldTimer) clearTimeout(svg._animHoldTimer);
    svg._animHoldTimer = setTimeout(function () {
      svg._animHoldTimer = null;
      svg.removeAttribute('data-hold');
    }, total);
  }

  function isIconHostActive(host) {
    if (!host) return false;
    return host.getAttribute('aria-current') === 'page'
      || host.getAttribute('aria-selected') === 'true'
      || host.getAttribute('aria-pressed') === 'true'
      || host.getAttribute('aria-expanded') === 'true'
      || host.classList.contains('is-active')
      || host.classList.contains('is-selected');
  }

  function setAnimSvgActive(svg, active, animate) {
    const was = svg.classList.contains('is-active');
    if (active) {
      if (!was) {
        if (animate && !prefersReducedMotion()) {
          startAnimHold(svg, true);
          svg.classList.add('is-active');
          svg.classList.remove('is-activated');
          void svg.getBoundingClientRect();
          svg.classList.add('is-activated');
          if (svg._animPopTimer) clearTimeout(svg._animPopTimer);
          svg._animPopTimer = setTimeout(function () {
            svg.classList.remove('is-activated');
            svg._animPopTimer = null;
          }, 540);
        } else {
          svg.classList.add('is-active');
          svg.removeAttribute('data-hold');
        }
      }
    } else if (was || svg.hasAttribute('data-hold')) {
      svg.classList.remove('is-active', 'is-activated');
      if (svg._animHoldTimer) { clearTimeout(svg._animHoldTimer); svg._animHoldTimer = null; }
      if (svg._animPopTimer) { clearTimeout(svg._animPopTimer); svg._animPopTimer = null; }
      svg.removeAttribute('data-hold');
      svg.style.setProperty('--ni-delay', '0s');
      stopAnimTrace(svg);
    }
  }

  function syncAnimatedIcons(animate, root) {
    const scope = root || document;
    if (!scope.querySelectorAll) return;
    scope.querySelectorAll('.av-nav-svg').forEach(function (svg) {
      const host = svg.closest('button, a');
      setAnimSvgActive(svg, isIconHostActive(host), animate === true);
    });
  }

  function iconTriggerFor(svg) {
    const button = svg.closest('button, a, label, [role="button"]');
    if (button) return button;
    const keySlot = svg.closest('.lk-key-card__icon, .tma-row__icon');
    if (keySlot) return keySlot.closest('.lk-key-card, .tma-row') || keySlot;
    const tile = svg.closest('.lk-hero__meta-item, .tma-hero__why, .tma-hero__stats, .lk-hero__badges, .tma-hero__top');
    if (tile) return tile;
    return svg;
  }

  function bindIconMotion(svg) {
    if (boundAnimSvgs.has(svg)) return;
    boundAnimSvgs.add(svg);
    const trigger = iconTriggerFor(svg);
    const play = function (e) {
      if (e && e.type === 'pointerenter' && e.pointerType && e.pointerType !== 'mouse') return;
      runAnimTrace(svg);
    };
    trigger.addEventListener('pointerenter', play);
    trigger.addEventListener('focusin', play);
    trigger.addEventListener('click', play);
    if (trigger === svg) {
      svg.addEventListener('pointerdown', function (e) {
        if (e.pointerType && e.pointerType !== 'mouse') runAnimTrace(svg);
      });
    }
  }

  function buildAnimatedIcon(svg, name, force) {
    const spec = iconSpecFor(name);
    if (!spec) return;
    if (!force && svg.dataset.animIcon === name) return;
    const id = 'av-ni-' + name + '-' + (++animIconUid);
    svg.classList.add('av-nav-svg');
    svg.setAttribute('data-anim-icon', name);
    svg.setAttribute('aria-hidden', 'true');
    svg.setAttribute('focusable', 'false');
    if (!svg.getAttribute('viewBox')) svg.setAttribute('viewBox', '0 0 24 24');
    svg.innerHTML = spec(id);
    bindIconMotion(svg);
  }

  function iconNameFor(svg) {
    if (svg.dataset.animIcon) return svg.dataset.animIcon;
    const use = svg.querySelector('use');
    if (!use) return '';
    const href = use.getAttribute('href') || use.getAttribute('xlink:href') || '';
    return href.replace(/^#i-/, '');
  }

  function upgradeIcons(root, force) {
    const scope = root && root.querySelectorAll ? root : document;
    const list = [];
    if (scope.matches && scope.matches('svg.icon')) list.push(scope);
    if (scope.querySelectorAll) scope.querySelectorAll('svg.icon').forEach(function (svg) { list.push(svg); });
    list.forEach(function (svg) {
      if (svg.closest && svg.closest('#avari-icons')) return;
      const already = svg.classList.contains('av-nav-svg');
      if (already && !force) return;
      const name = iconNameFor(svg);
      if (!name || !ICONS[name]) return;
      buildAnimatedIcon(svg, name, force || already);
    });
    markLiveIcons(scope);
  }

  function setIcon(svg, name) {
    if (!svg || !ICONS[name]) return;
    svg.classList.remove('av-nav-svg');
    svg.removeAttribute('data-anim-icon');
    svg.innerHTML = '<use href="#i-' + name + '"></use>';
    buildAnimatedIcon(svg, name, true);
    markLiveIcons(svg.parentElement || svg);
  }

  function refreshIcons(root, force) {
    const scope = root || document;
    hydrateCountryFlags(scope);
    if (force && scope.querySelectorAll) {
      scope.querySelectorAll('.av-nav-svg').forEach(function (svg) {
        const name = svg.getAttribute('data-anim-icon');
        if (name && ICONS[name]) buildAnimatedIcon(svg, name, true);
      });
    }
    upgradeIcons(scope, false);
    return scope;
  }

  function initAnimatedIcons() {
    // 1. Иконки тем (Keys / Light / Tide) добавляются автоматически, если их нет.
    document.querySelectorAll('.theme-switch [data-theme-set], .segmented [data-theme-set]').forEach(function (btn) {
      if (btn.querySelector('svg')) return;
      const name = THEME_ICON_NAMES[btn.getAttribute('data-theme-set')];
      if (!name) return;
      const svgNS = 'http://www.w3.org/2000/svg';
      const svg = document.createElementNS(svgNS, 'svg');
      svg.setAttribute('class', 'icon icon--xs');
      svg.setAttribute('aria-hidden', 'true');
      svg.setAttribute('focusable', 'false');
      const use = document.createElementNS(svgNS, 'use');
      use.setAttribute('href', '#i-' + name);
      svg.appendChild(use);
      btn.insertBefore(svg, btn.firstChild);
    });

    // 2. Апгрейд всех иконок страницы: навигация, кнопки, карточки ключей, колокольчик и т.д.
    hydrateCountryFlags(document);
    upgradeIcons(document, false);

    // 3. Следим за сменой активного состояния и анимируем переход.
    document.querySelectorAll(ANIM_ICON_GROUPS).forEach(function (group) {
      if (group.dataset.animIconsReady === '1') return;
      group.dataset.animIconsReady = '1';
      if (typeof MutationObserver === 'undefined') return;
      const mo = new MutationObserver(function (mutations) {
        let relevant = false;
        for (let i = 0; i < mutations.length; i++) {
          const t = mutations[i].target;
          if (!t || t.nodeType !== 1) continue;
          if (t.namespaceURI === 'http://www.w3.org/2000/svg') continue;
          if (t.closest && t.closest('.av-nav-svg')) continue;
          if (t.classList && t.classList.contains('ui-indicator')) continue;
          const host = t.closest ? t.closest('button, a') : null;
          if (!host || host === group || !group.contains(host)) continue;
          relevant = true;
          break;
        }
        if (!relevant || group._animIconRaf) return;
        group._animIconRaf = requestAnimationFrame(function () {
          group._animIconRaf = 0;
          syncAnimatedIcons(true, group);
        });
      });
      mo.observe(group, {
        subtree: true,
        attributes: true,
        attributeFilter: ['class', 'aria-selected', 'aria-pressed', 'aria-current', 'aria-expanded']
      });
    });

    // 4. Начальное состояние — без анимации (как при первой отрисовке).
    syncAnimatedIcons(false, document);

    // 5. Живые иконки активного подключения и типов ключей: лёгкое фоновое движение + вступительная трассировка.
    const currentView = document.querySelector('[data-view]:not([hidden])');
    playLiveIntro(currentView || document);

    // 6. Колокольчик: один раз приветственно звенит после загрузки, дальше — при наведении/фокусе/клике.
    setTimeout(function () {
      const bell = document.querySelector('.lk-bell .av-nav-svg, .ad-icon-btn .av-nav-svg');
      if (bell) ringBell(bell);
    }, 900);

    // 7. Динамически добавленные элементы (клоны карточек, тосты, перерисованные строки).
    if (typeof MutationObserver !== 'undefined' && !document.body._avariIconObserver) {
      document.body._avariIconObserver = true;
      let queued = false;
      const pending = [];
      const mo = new MutationObserver(function (mutations) {
        mutations.forEach(function (m) {
          m.addedNodes.forEach(function (node) {
            if (node.nodeType === 1) pending.push(node);
          });
        });
        if (!pending.length || queued) return;
        queued = true;
        requestAnimationFrame(function () {
          queued = false;
          const nodes = pending.splice(0);
          nodes.forEach(function (node) {
            if (node.closest && node.closest('.av-nav-svg')) return;
            if (node.closest && node.closest('.country-flag') && !(node.matches && node.matches('.country-flag'))) return;
            hydrateCountryFlags(node);
            upgradeIcons(node, false);
          });
        });
      });
      mo.observe(document.body, { childList: true, subtree: true });
    }
  }

  /* ---------- Theme ---------- */
  const THEME_KEY = 'avari-ds-theme';
  const THEMES = ['keys', 'light', 'tide'];

  function getStoredTheme() {
    try {
      const t = localStorage.getItem(THEME_KEY);
      return THEMES.indexOf(t) >= 0 ? t : null;
    } catch (e) { return null; }
  }

  function applyTheme(theme, persist) {
    const next = THEMES.indexOf(theme) >= 0 ? theme : 'keys';
    document.documentElement.setAttribute('data-theme', next);
    document.querySelectorAll('[data-theme-set]').forEach((btn) => {
      const active = btn.getAttribute('data-theme-set') === next;
      btn.setAttribute('aria-pressed', active ? 'true' : 'false');
      btn.classList.toggle('is-active', active);
    });
    if (persist !== false) {
      try { localStorage.setItem(THEME_KEY, next); } catch (e) {}
    }
    document.dispatchEvent(new CustomEvent('avari:theme', { detail: { theme: next } }));
  }

  /* ---------- Sheets ---------- */
  let activeSheet = null;
  let returnFocus = null;
  let focusTimer = null;

  function focusables(root) {
    return Array.prototype.slice.call(
      root.querySelectorAll('a[href], button:not([disabled]), input:not([disabled]):not([type="hidden"]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])')
    ).filter(function (el) {
      if (el.hasAttribute('hidden')) return false;
      if (el.closest('[hidden]')) return false;
      return el.offsetWidth > 0 || el.offsetHeight > 0 || el.getClientRects().length > 0;
    });
  }

  function openSheet(id, trigger) {
    const root = typeof id === 'string' ? document.getElementById(id) : id;
    if (!root) return;
    if (activeSheet && activeSheet !== root) closeSheet(activeSheet, false);
    returnFocus = trigger || document.activeElement;
    activeSheet = root;
    root.classList.add('is-open');
    root.setAttribute('aria-hidden', 'false');
    document.body.classList.add('has-sheet');
    const panel = root.querySelector('.sheet');
    if (panel) {
      panel.setAttribute('tabindex', '-1');
      clearTimeout(focusTimer);
      focusTimer = setTimeout(function () {
        if (!root.classList.contains('is-open')) return;
        const items = focusables(panel);
        const autofocus = panel.querySelector('[autofocus]');
        (autofocus || panel).focus({ preventScroll: true });
      }, 60);
    }
    root.dispatchEvent(new CustomEvent('avari:sheet-open', { bubbles: true }));
  }

  function closeSheet(target, restore) {
    const root = typeof target === 'string' ? document.getElementById(target) : (target || activeSheet);
    if (!root || !root.classList.contains('is-open')) return;
    root.classList.remove('is-open');
    root.setAttribute('aria-hidden', 'true');
    if (activeSheet === root) {
      activeSheet = null;
      document.body.classList.remove('has-sheet');
      if (restore !== false && returnFocus && typeof returnFocus.focus === 'function') {
        try { returnFocus.focus({ preventScroll: true }); } catch (e) {}
      }
      returnFocus = null;
    }
    root.dispatchEvent(new CustomEvent('avari:sheet-close', { bubbles: true }));
  }

  function onKeydown(e) {
    if (e.key === 'Escape') {
      if (openDropdown) { e.preventDefault(); closeDropdown(openDropdown, true); return; }
      if (activeSheet) { e.preventDefault(); closeSheet(activeSheet); return; }
      const openSidebar = document.querySelector('[data-sidebar].is-open');
      if (openSidebar) { closeMobileSidebar(); return; }
    }
    if (e.key === 'Tab' && activeSheet) {
      const panel = activeSheet.querySelector('.sheet');
      if (!panel) return;
      const items = focusables(panel);
      if (!items.length) { e.preventDefault(); panel.focus(); return; }
      const first = items[0];
      const last = items[items.length - 1];
      if (e.shiftKey) {
        if (document.activeElement === first || document.activeElement === panel || !panel.contains(document.activeElement)) {
          e.preventDefault();
          last.focus();
        }
      } else if (document.activeElement === last) {
        e.preventDefault();
        first.focus();
      }
    }
  }

  /* ---------- Toast ---------- */
  let toastEl = null;
  let toastTimer = null;
  function toast(message, icon) {
    if (!toastEl) {
      toastEl = document.createElement('div');
      toastEl.className = 'toast';
      toastEl.setAttribute('role', 'status');
      toastEl.setAttribute('aria-live', 'polite');
      document.body.appendChild(toastEl);
    }
    const ic = icon || 'check';
    toastEl.innerHTML = '<svg class="icon icon--sm" aria-hidden="true"><use href="#i-' + ic + '"></use></svg><span></span>';
    toastEl.querySelector('span').textContent = message;
    toastEl.classList.add('is-visible');
    upgradeIcons(toastEl, false);
    const toastIcon = toastEl.querySelector('.av-nav-svg');
    if (toastIcon) runAnimTrace(toastIcon);
    goldAccent(toastEl);
    clearTimeout(toastTimer);
    toastTimer = setTimeout(function () { toastEl.classList.remove('is-visible'); }, 2600);
  }

  /* ---------- Copy ---------- */
  function copyText(text) {
    if (navigator.clipboard && window.isSecureContext) {
      return navigator.clipboard.writeText(text).catch(function () { return fallbackCopy(text); });
    }
    return Promise.resolve(fallbackCopy(text));
  }
  function fallbackCopy(text) {
    try {
      const ta = document.createElement('textarea');
      ta.value = text;
      ta.setAttribute('readonly', '');
      ta.style.position = 'fixed';
      ta.style.opacity = '0';
      document.body.appendChild(ta);
      ta.select();
      document.execCommand('copy');
      document.body.removeChild(ta);
    } catch (e) {}
  }

  /* ---------- Views / navigation ---------- */
  let viewAnimSeq = 0;
  let viewAnimating = false;

  function appKind() {
    const b = document.body;
    if (!b) return 'default';
    if (b.classList.contains('lk-body')) return 'lk';
    if (b.classList.contains('ad-body')) return 'admin';
    if (b.classList.contains('tma-body')) return 'tma';
    return 'default';
  }

  function pageTransitionFor() {
    const kind = appKind();
    if (kind === 'lk') {
      return window.matchMedia && window.matchMedia('(max-width: 1179px)').matches ? 'slide' : 'calm';
    }
    if (kind === 'admin') return 'cascade';
    if (kind === 'tma') return 'slide';
    return 'calm';
  }

  function cancelAnimationsDeep(root) {
    if (!root) return;
    if (typeof root.getAnimations === 'function') {
      root.getAnimations({ subtree: true }).forEach(function (a) {
        if (!a.id || a.id.indexOf('avari-') !== 0) return;
        try { a.cancel(); } catch (e) {}
      });
      return;
    }
    if (root.querySelectorAll) {
      root.querySelectorAll('*').forEach(function (el) { cancelAnimations(el); });
    }
  }

  function collectViewBlocks(view) {
    const blocks = [];
    const add = function (el) {
      if (!el || el.hidden || el.hasAttribute('hidden') || blocks.indexOf(el) >= 0) return;
      if (!el.getClientRects || !el.getClientRects().length) return;
      blocks.push(el);
    };

    const grid = view.querySelector('.ad-main-grid');
    if (appKind() !== 'admin' || !grid) {
      Array.prototype.forEach.call(view.children, add);
      return blocks;
    }

    Array.prototype.forEach.call(view.children, function (child) {
      if (child !== grid) add(child);
    });
    Array.prototype.forEach.call(grid.children, function (col) {
      Array.prototype.forEach.call(col.children, function (node) {
        if (node.matches && node.matches('section[aria-label="Зоны мониторинга"]')) {
          const zones = node.querySelectorAll(':scope > details');
          if (zones.length) { Array.prototype.forEach.call(zones, add); return; }
        }
        add(node);
      });
    });
    return blocks.length ? blocks : Array.prototype.slice.call(view.children);
  }

  function visibleNodes(root, selector) {
    if (!root) return [];
    return Array.prototype.slice.call(root.querySelectorAll(selector)).filter(function (el) {
      return !el.hidden && !el.closest('[hidden]') && el.getClientRects().length;
    });
  }

  /* TMA: списки анимируются blur reveal только если их содержимое изменилось с прошлого показа экрана. */
  const tmaViewSnapshots = new WeakMap();

  function tmaListSignature(list) {
    return (list.getAttribute('data-version') || '') + '\u0001' + list.innerHTML;
  }
  function tmaViewListSignatures(view) {
    return Array.prototype.map.call(view.querySelectorAll('.tma-list'), tmaListSignature);
  }
  function rememberTmaViewLists() {
    if (appKind() !== 'tma') return;
    document.querySelectorAll('[data-view]').forEach(function (view) {
      if (view.hidden) return;
      tmaViewSnapshots.set(view, tmaViewListSignatures(view));
    });
  }
  function animateTmaListsIfChanged(view) {
    const lists = Array.prototype.slice.call(view.querySelectorAll('.tma-list'));
    if (!lists.length) return;
    const signatures = lists.map(tmaListSignature);
    const prev = tmaViewSnapshots.get(view);
    tmaViewSnapshots.set(view, signatures);
    if (!prev || prefersReducedMotion() || typeof Element.prototype.animate !== 'function') return;

    const changedLists = lists.filter(function (list, i) { return prev[i] !== signatures[i]; });
    if (!changedLists.length) return;

    const items = [];
    changedLists.forEach(function (list) {
      Array.prototype.slice.call(list.children).forEach(function (el) {
        if (!el.hidden && el.getClientRects().length) items.push(el);
      });
    });
    if (items.length) animateBlurReveal(items, { duration: 360, stagger: 32 });
  }

  function animateViewLists(view) {
    if (!view) return;
    const kind = appKind();
    if (kind === 'tma') {
      // TMA: выбран мягкий каскад для всех списков (включая смену фильтра и показ экрана).
      const items = visibleNodes(view, '.tma-list > *');
      if (items.length) animateItemsIn(items, { variant: 'soft' });
      return;
    }
    if (prefersReducedMotion()) return;
    if (kind === 'lk') {
      [
        '.lk-keys > [data-filter-item]',
        '.lk-servers > *',
        '.lk-history > *'
      ].forEach(function (sel) {
        const items = visibleNodes(view, sel);
        if (items.length) animateItemsIn(items, { variant: 'spring' });
      });
    } else if (kind === 'admin') {
      const requests = visibleNodes(view, '.ad-requests > [data-filter-item]');
      if (requests.length) animateItemsIn(requests, { variant: 'spring' });
      // Секциями: сначала узлы, затем каскады (пауза 90 ms между секциями).
      const nodes = visibleNodes(view, '.ad-node-grid > *');
      if (nodes.length) animateItemsIn(nodes, { variant: 'spring' });
      const cascades = visibleNodes(view, '.ad-cascade-grid > *');
      if (cascades.length) animateItemsIn(cascades, { variant: 'spring', delayOffset: nodes.length ? 90 : 0 });
    }
  }

  function finishShowView(target, opts, targetId) {
    document.querySelectorAll('[data-view-title]').forEach(function (el) {
      el.textContent = target.getAttribute('data-title') || '';
    });

    if (opts && opts.focus) {
      const heading = target.querySelector('h1');
      if (heading) {
        heading.setAttribute('tabindex', '-1');
        heading.focus({ preventScroll: true });
      }
    }

    if (!opts || opts.hash !== false) {
      try { history.replaceState(null, '', '#' + targetId); } catch (e) {}
    }

    closeMobileSidebar();
    document.dispatchEvent(new CustomEvent('avari:view', { detail: { view: targetId } }));
    if (typeof requestAnimationFrame === 'function') {
      requestAnimationFrame(function () { refreshIndicators(false); });
    }
    animateViewLists(target);
    playLiveIntro(target);
  }

  function showView(id, opts) {
    opts = opts || {};
    const views = Array.prototype.slice.call(document.querySelectorAll('[data-view]'));
    if (!views.length) return;
    let target = views.find(function (v) { return v.getAttribute('data-view') === id; });
    if (!target) target = views[0];
    const targetId = target.getAttribute('data-view');

    // Запоминаем состояние списков уходящего экрана TMA до перехода.
    rememberTmaViewLists();

    const previous = views.filter(function (v) { return v !== target && !v.hidden; });
    const wasAnimating = viewAnimating;
    const seq = ++viewAnimSeq;
    views.forEach(cancelAnimationsDeep);

    document.querySelectorAll('[data-go]').forEach(function (el) {
      const active = el.getAttribute('data-go') === targetId;
      el.classList.toggle('is-active', active);
      if (active) el.setAttribute('aria-current', 'page');
      else el.removeAttribute('aria-current');
    });

    const scroller = target.closest('.scroll-root');
    if (scroller) scroller.scrollTop = 0;
    else window.scrollTo(0, 0);

    const canAnimate = !opts.initial && !prefersReducedMotion()
      && typeof Element.prototype.animate === 'function'
      && previous.length > 0 && (wasAnimating || previous[0] !== target);

    if (!canAnimate) {
      views.forEach(function (v) { v.hidden = v !== target; });
      viewAnimating = false;
      finishShowView(target, opts, targetId);
      return;
    }

    const type = pageTransitionFor();
    const prev = previous[0];
    const prevIndex = views.indexOf(prev);
    const targetIndex = views.indexOf(target);
    const dir = opts.dir !== undefined ? opts.dir : (targetIndex >= prevIndex ? 1 : -1);

    viewAnimating = true;
    target.classList.remove('enter');

    if (type === 'cascade') {
      views.forEach(function (v) { v.hidden = v !== target; });
      const blocks = collectViewBlocks(target);
      const anims = blocks.map(function (block, i) {
        const a = block.animate([
          { opacity: 0, transform: 'translateY(8px)' },
          { opacity: 1, transform: 'translateY(0)' }
        ], {
          id: 'avari-motion',
          duration: 280,
          delay: Math.min(i, 8) * 35,
          easing: EASE.standard,
          fill: 'both'
        });
        a.finished.catch(function () {}).then(function () {
          if (seq !== viewAnimSeq) return;
          try { a.cancel(); } catch (e) {}
        });
        return a;
      });
      Promise.all(anims.map(function (a) { return a.finished.catch(function () {}); })).then(function () {
        if (seq !== viewAnimSeq) return;
        viewAnimating = false;
        finishShowView(target, opts, targetId);
      });
      return;
    }

    const isSlide = type === 'slide';
    const outFrames = isSlide
      ? [{ opacity: 1, transform: 'translateX(0)' }, { opacity: 0, transform: 'translateX(' + (-18 * dir) + 'px)' }]
      : [{ opacity: 1, transform: 'translateY(0)' }, { opacity: 0, transform: 'translateY(-4px)' }];
    const inFrames = isSlide
      ? [{ opacity: 0, transform: 'translateX(' + (22 * dir) + 'px)' }, { opacity: 1, transform: 'translateX(0)' }]
      : [{ opacity: 0, transform: 'translateY(8px)' }, { opacity: 1, transform: 'translateY(0)' }];

    const out = prev.animate(outFrames, {
      id: 'avari-motion',
      duration: isSlide ? 170 : 140,
      easing: EASE.in,
      fill: 'both'
    });

    out.finished.catch(function () {}).then(function () {
      if (seq !== viewAnimSeq) return;
      try { out.cancel(); } catch (e) {}
      views.forEach(function (v) { if (v !== target) v.hidden = true; });
      target.hidden = false;

      const inn = target.animate(inFrames, {
        id: 'avari-motion',
        duration: isSlide ? 340 : 320,
        easing: EASE.standard,
        fill: 'both'
      });
      inn.finished.catch(function () {}).then(function () {
        if (seq !== viewAnimSeq) return;
        try { inn.cancel(); } catch (e) {}
        viewAnimating = false;
        finishShowView(target, opts, targetId);
      });
    });
  }

  /* ---------- Mobile sidebar ---------- */
  function openMobileSidebar() {
    const sidebar = document.querySelector('[data-sidebar]');
    const scrim = document.querySelector('[data-sidebar-scrim]');
    if (!sidebar) return;
    sidebar.classList.add('is-open');
    if (scrim) scrim.classList.add('is-open');
    document.body.classList.add('has-sidebar');
    document.querySelectorAll('[data-sidebar-toggle]').forEach(function (b) { b.setAttribute('aria-expanded', 'true'); });
  }
  function closeMobileSidebar() {
    const sidebar = document.querySelector('[data-sidebar]');
    const scrim = document.querySelector('[data-sidebar-scrim]');
    if (!sidebar) return;
    sidebar.classList.remove('is-open');
    if (scrim) scrim.classList.remove('is-open');
    document.body.classList.remove('has-sidebar');
    document.querySelectorAll('[data-sidebar-toggle]').forEach(function (b) { b.setAttribute('aria-expanded', 'false'); });
  }

  /* ---------- Sliders ---------- */
  function initSliders() {
    document.querySelectorAll('[data-slider]').forEach(function (slider) {
      const track = slider.querySelector('[data-slider-track]');
      const slides = Array.prototype.slice.call(slider.querySelectorAll('[data-slide]'));
      if (!track || slides.length < 2) return;
      const dots = Array.prototype.slice.call(slider.querySelectorAll('[data-slider-dot]'));
      const counter = slider.querySelector('[data-slider-count]');
      const live = slider.querySelector('[data-slider-live]');
      let index = 0;

      function update(announce) {
        track.style.transform = 'translateX(' + (-index * 100) + '%)';
        slides.forEach(function (s, i) {
          const active = i === index;
          s.setAttribute('aria-hidden', active ? 'false' : 'true');
          if (active) s.removeAttribute('inert'); else s.setAttribute('inert', '');
        });
        dots.forEach(function (d, i) {
          d.classList.toggle('is-active', i === index);
          d.setAttribute('aria-current', i === index ? 'true' : 'false');
        });
        if (counter) counter.textContent = (index + 1) + ' / ' + slides.length;
        if (live && announce) live.textContent = 'Слайд ' + (index + 1) + ' из ' + slides.length + ': ' + (slides[index].getAttribute('data-slide-title') || '');
      }
      function go(delta) {
        index = (index + delta + slides.length) % slides.length;
        update(true);
      }
      slider.querySelectorAll('[data-slider-prev]').forEach(function (b) { b.addEventListener('click', function () { go(-1); }); });
      slider.querySelectorAll('[data-slider-next]').forEach(function (b) { b.addEventListener('click', function () { go(1); }); });
      dots.forEach(function (d, i) { d.addEventListener('click', function () { index = i; update(true); }); });
      slider.addEventListener('keydown', function (e) {
        if (e.key === 'ArrowLeft') { go(-1); }
        if (e.key === 'ArrowRight') { go(1); }
      });
      let startX = null;
      const viewport = slider.querySelector('[data-slider-viewport]') || slider;
      viewport.addEventListener('pointerdown', function (e) { if (e.pointerType === 'mouse' || e.pointerType === 'touch') startX = e.clientX; });
      viewport.addEventListener('pointerup', function (e) {
        if (startX === null) return;
        const dx = e.clientX - startX;
        startX = null;
        if (Math.abs(dx) > 42) go(dx < 0 ? 1 : -1);
      });
      viewport.addEventListener('pointercancel', function () { startX = null; });
      update(false);
    });
  }

  /* ---------- Motion helpers ---------- */
  function prefersReducedMotion() {
    return !!(window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches);
  }
  function cancelAnimations(el) {
    if (!el || typeof el.getAnimations !== 'function') return;
    el.getAnimations().forEach(function (a) { try { a.cancel(); } catch (e) {} });
  }
  function goldAccent(el) {
    if (!el || prefersReducedMotion()) return;
    el.classList.remove('is-gold-accent');
    void el.offsetWidth;
    el.classList.add('is-gold-accent');
    clearTimeout(el._goldTimer);
    el._goldTimer = setTimeout(function () {
      el.classList.remove('is-gold-accent');
      el._goldTimer = null;
    }, 780);
  }
  function defaultListVariant() {
    const kind = appKind();
    if (kind === 'lk' || kind === 'admin') return 'spring';
    return 'soft';
  }
  function animateItemsIn(elements, opts) {
    opts = opts || {};
    const items = Array.prototype.slice.call(elements || []).filter(function (el) {
      return el && !el.hidden && !(el.closest && el.closest('[hidden]'));
    });
    if (!items.length || prefersReducedMotion() || typeof Element.prototype.animate !== 'function') return;
    const variant = opts.variant || defaultListVariant();
    const offset = opts.delayOffset || 0;

    // Группы для варианта «секциями»: data-anim-group на элементе или предке.
    const groups = [];
    const groupIndex = new Map();
    items.forEach(function (el) {
      const holder = (el.closest && el.closest('[data-anim-group]')) || null;
      const key = holder ? holder.getAttribute('data-anim-group') : (el.getAttribute('data-anim-group') || '0');
      if (!groupIndex.has(key)) { groupIndex.set(key, groups.length); groups.push({ key: key, count: 0 }); }
      el._animGroupIndex = groupIndex.get(key);
    });

    items.forEach(function (el, i) {
      let frames;
      let timing;
      if (variant === 'grouped') {
        const gi = el._animGroupIndex || 0;
        const g = groups[gi] || { count: 0 };
        const kind = el.getAttribute('data-anim-kind') || 'item';
        const index = kind === 'label' ? 0 : g.count++;
        const base = gi * 230;
        const delay = kind === 'label' ? base : base + (gi === 0 ? 70 : 60) + index * 24;
        frames = [
          { opacity: 0, transform: 'translateY(8px)' },
          { opacity: 1, transform: 'translateY(0)' }
        ];
        timing = { duration: 300, delay: delay, easing: EASE.standard };
      } else if (variant === 'dense') {
        frames = [
          { opacity: 0, transform: 'translateY(4px)' },
          { opacity: 1, transform: 'translateY(0)' }
        ];
        timing = { duration: 180, delay: Math.min(i, 7) * 15, easing: EASE.out };
      } else if (variant === 'spring') {
        frames = [
          { opacity: 0, transform: 'translateY(12px) scale(0.985)' },
          { opacity: 1, transform: 'translateY(0) scale(1)' }
        ];
        timing = { duration: 400, delay: Math.min(i, 8) * 36, easing: EASE.spring };
      } else {
        // soft — мягкий каскад (TMA и базовый вариант)
        frames = [
          { opacity: 0, transform: 'translateY(8px)' },
          { opacity: 1, transform: 'translateY(0)' }
        ];
        timing = { duration: 320, delay: Math.min(i, 8) * 28, easing: EASE.standard };
      }
      cancelAnimations(el);
      const a = el.animate(frames, {
        id: 'avari-motion',
        duration: timing.duration,
        delay: offset + timing.delay,
        easing: timing.easing,
        fill: 'both'
      });
      a.finished.catch(function () {}).then(function () { try { a.cancel(); } catch (e) {} });
    });
  }
  /* Blur reveal (Motion Lab C): старый контент растворяется в blur, новый проявляется из blur. */
  function animateBlurOut(elements) {
    const items = Array.prototype.slice.call(elements || []);
    items.forEach(function (el) {
      cancelAnimations(el);
      el.animate([
        { opacity: 1, filter: 'blur(0px)', transform: 'translateY(0) scale(1)' },
        { opacity: 0, filter: 'blur(6px)', transform: 'translateY(-4px) scale(0.985)' }
      ], {
        id: 'avari-motion-blur',
        duration: 140,
        easing: 'cubic-bezier(0.4, 0, 1, 1)',
        fill: 'both'
      });
    });
  }
  function animateBlurReveal(elements, opts) {
    opts = opts || {};
    const items = Array.prototype.slice.call(elements || []).filter(function (el) {
      return el && !el.hidden && !(el.closest && el.closest('[hidden]'));
    });
    if (!items.length || prefersReducedMotion() || typeof Element.prototype.animate !== 'function') return;
    const offset = opts.delayOffset || 0;
    const stagger = opts.stagger !== undefined ? opts.stagger : 32;
    const duration = opts.duration || 360;
    items.forEach(function (el, i) {
      cancelAnimations(el);
      const a = el.animate([
        { opacity: 0, filter: 'blur(10px)', transform: 'translateY(10px) scale(0.985)' },
        { opacity: 1, filter: 'blur(0px)', transform: 'translateY(0) scale(1)' }
      ], {
        id: 'avari-motion-blur',
        duration: duration,
        delay: offset + Math.min(i, 8) * stagger,
        easing: 'cubic-bezier(0.22, 1, 0.36, 1)',
        fill: 'both'
      });
      a.finished.catch(function () {}).then(function () { try { a.cancel(); } catch (e) {} });
    });
  }
  function revealAdded(el) {
    if (!el) return;
    animateItemsIn([el], { variant: 'spring' });
    goldAccent(el);
  }

  /* ---------- Collapse / expand by height ---------- */
  const COLLAPSE_PROPS = ['height', 'opacity', 'padding-top', 'padding-bottom', 'margin-top', 'margin-bottom', 'border-top-width', 'border-bottom-width', 'overflow', 'will-change'];
  function clearCollapseStyles(el) {
    COLLAPSE_PROPS.forEach(function (p) { el.style.removeProperty(p); });
  }
  function collapseState(el) {
    const cs = window.getComputedStyle(el);
    return {
      height: el.offsetHeight + 'px',
      opacity: cs.opacity,
      paddingTop: cs.paddingTop,
      paddingBottom: cs.paddingBottom,
      marginTop: cs.marginTop,
      marginBottom: cs.marginBottom,
      borderTopWidth: cs.borderTopWidth,
      borderBottomWidth: cs.borderBottomWidth
    };
  }
  const COLLAPSED = {
    height: '0px',
    opacity: 0,
    paddingTop: '0px',
    paddingBottom: '0px',
    marginTop: '0px',
    marginBottom: '0px',
    borderTopWidth: '0px',
    borderBottomWidth: '0px'
  };
  function setCollapsible(el, show, opts) {
    opts = opts || {};
    if (!el) return;
    show = !!show;
    if (el._collapseAnim) {
      if (el._collapseTarget === show) return;
      try { el._collapseAnim.cancel(); } catch (e) {}
      el._collapseAnim = null;
      clearCollapseStyles(el);
      el.hidden = !el._collapseTarget;
    }
    if (show === !el.hidden) { el._collapseTarget = show; return; }
    el._collapseTarget = show;

    if (prefersReducedMotion() || typeof el.animate !== 'function') {
      el.hidden = !show;
      if (show && opts.gold) goldAccent(el);
      return;
    }

    if (show) {
      el.hidden = false;
      const natural = collapseState(el);
      el.style.overflow = 'hidden';
      el.style.willChange = 'height, opacity';
      const a = el.animate([COLLAPSED, natural], {
        id: 'avari-motion',
        duration: 320,
        easing: EASE.standard,
        fill: 'both'
      });
      el._collapseAnim = a;
      if (opts.gold) goldAccent(el);
      a.finished.catch(function () {}).then(function () {
        if (el._collapseAnim !== a) return;
        el._collapseAnim = null;
        try { a.cancel(); } catch (e) {}
        clearCollapseStyles(el);
      });
    } else {
      const current = collapseState(el);
      el.style.overflow = 'hidden';
      el.style.willChange = 'height, opacity';
      const a = el.animate([current, COLLAPSED], {
        id: 'avari-motion',
        duration: 220,
        easing: EASE.in,
        fill: 'both'
      });
      el._collapseAnim = a;
      a.finished.catch(function () {}).then(function () {
        if (el._collapseAnim !== a) return;
        el._collapseAnim = null;
        try { a.cancel(); } catch (e) {}
        clearCollapseStyles(el);
        el.hidden = true;
        el._collapseTarget = false;
      });
    }
  }

  /* ---------- <details> accordions: height collapse + gold accent ---------- */
  function detailsBody(details) {
    return details.querySelector('.lk-details__body, .ad-zone__body, .tma-formats__body, [data-details-body]') || details.lastElementChild;
  }
  function openDetailsAnimated(details, body) {
    if (details._detailsBusy) return;
    if (prefersReducedMotion() || typeof body.animate !== 'function') {
      details.open = true;
      goldAccent(details);
      return;
    }
    details._detailsBusy = true;
    details.open = true;
    const natural = collapseState(body);
    body.style.overflow = 'hidden';
    body.style.willChange = 'height, opacity';
    const a = body.animate([COLLAPSED, natural], {
      id: 'avari-motion',
      duration: 320,
      easing: EASE.standard,
      fill: 'both'
    });
    body._detailsAnim = a;
    goldAccent(details);
    a.finished.catch(function () {}).then(function () {
      if (body._detailsAnim !== a) return;
      body._detailsAnim = null;
      try { a.cancel(); } catch (e) {}
      clearCollapseStyles(body);
      details._detailsBusy = false;
    });
  }
  function closeDetailsAnimated(details, body) {
    if (details._detailsBusy) return;
    if (prefersReducedMotion() || typeof body.animate !== 'function') {
      details.open = false;
      return;
    }
    details._detailsBusy = true;
    const current = collapseState(body);
    body.style.overflow = 'hidden';
    body.style.willChange = 'height, opacity';
    const a = body.animate([current, COLLAPSED], {
      id: 'avari-motion',
      duration: 220,
      easing: EASE.in,
      fill: 'both'
    });
    body._detailsAnim = a;
    a.finished.catch(function () {}).then(function () {
      if (body._detailsAnim !== a) return;
      body._detailsAnim = null;
      try { a.cancel(); } catch (e) {}
      clearCollapseStyles(body);
      details.open = false;
      details._detailsBusy = false;
    });
  }
  function onDetailsClick(e) {
    const summary = e.target.closest ? e.target.closest('summary') : null;
    if (!summary) return;
    const details = summary.parentElement;
    if (!details || details.tagName !== 'DETAILS') return;
    if (details.hasAttribute('data-motion-off')) return;
    const body = detailsBody(details);
    if (!body) return;
    e.preventDefault();
    if (details._detailsBusy) return;
    if (details.open) closeDetailsAnimated(details, body);
    else openDetailsAnimated(details, body);
  }
  function initDetailsMotion() {
    if (document.documentElement.dataset.detailsMotionReady === '1') return;
    document.documentElement.dataset.detailsMotionReady = '1';
    document.addEventListener('click', onDetailsClick, true);
  }

  /* ---------- Filters ---------- */
  const blurFilterState = new WeakMap();

  function applyFilter(group, opts) {
    if (!group) return;
    const key = group.getAttribute('data-filter-group');
    const activeBtn = group.querySelector('[data-filter].is-active, [data-filter][aria-selected="true"]');
    const value = activeBtn ? activeBtn.getAttribute('data-filter') : 'all';
    const container = document.querySelector('[data-filter-items="' + key + '"]');
    if (!container) return;
    const animate = !(opts && (opts.initial || opts.silent));
    const changed = group.dataset.filterValue !== value;
    group.dataset.filterValue = value;

    const swapVisibility = function () {
      const visible = [];
      container.querySelectorAll('[data-filter-item]').forEach(function (item) {
        const tags = (item.getAttribute('data-filter-item') || '').split(/\s+/);
        const show = value === 'all' || tags.indexOf(value) >= 0;
        if (show) visible.push(item);
        item.hidden = !show;
      });
      return visible;
    };

    // blur-reveal: старые строки blur-out → смена состава → новые строки blur-in каскадом.
    if (animate && changed && container.getAttribute('data-filter-animation') === 'blur-reveal'
        && !prefersReducedMotion() && typeof Element.prototype.animate === 'function') {
      let state = blurFilterState.get(container);
      if (!state) { state = { token: 0, timer: null }; blurFilterState.set(container, state); }
      if (state.timer) { clearTimeout(state.timer); state.timer = null; }
      const token = ++state.token;
      const oldVisible = Array.prototype.slice.call(container.querySelectorAll('[data-filter-item]')).filter(function (item) {
        return !item.hidden;
      });

      const finish = function () {
        if (state.token !== token) return;
        state.timer = null;
        container.querySelectorAll('[data-filter-item]').forEach(cancelAnimations);
        const visible = swapVisibility();
        animateBlurReveal(visible);
        document.dispatchEvent(new CustomEvent('avari:filter', { detail: { key: key, value: value, initial: false } }));
      };

      if (!oldVisible.length) { finish(); return; }
      animateBlurOut(oldVisible);
      state.timer = setTimeout(finish, 120);
      return;
    }

    const visible = swapVisibility();
    if (animate && changed) {
      if (container.getAttribute('data-filter-animation') === 'blur-reveal') animateBlurReveal(visible);
      else animateItemsIn(visible);
    }
    document.dispatchEvent(new CustomEvent('avari:filter', { detail: { key: key, value: value, initial: !animate } }));
  }

  /* ---------- Sliding indicators (tabs / segmented / theme-switch) ---------- */
  const indicatorStates = [];

  function indicatorButtons(group) {
    return Array.prototype.slice.call(group.children).filter(function (el) { return el.tagName === 'BUTTON'; });
  }
  function activeIndicatorButton(group) {
    const buttons = indicatorButtons(group);
    for (let i = 0; i < buttons.length; i++) {
      const b = buttons[i];
      if (b.classList.contains('is-active') || b.getAttribute('aria-selected') === 'true' || b.getAttribute('aria-pressed') === 'true') return b;
    }
    return null;
  }
  function updateIndicator(state, animate) {
    const group = state.group;
    let indicator = state.indicator;
    if (!indicator || !indicator.isConnected) {
      indicator = document.createElement('span');
      indicator.className = 'ui-indicator';
      indicator.setAttribute('aria-hidden', 'true');
      group.insertBefore(indicator, group.firstChild);
      group.classList.add('has-sliding-indicator');
      state.indicator = indicator;
    }
    const active = activeIndicatorButton(group);
    if (!active) { indicator.style.opacity = '0'; state.lastActive = null; return; }
    const gr = group.getBoundingClientRect();
    const ar = active.getBoundingClientRect();
    if (!ar.width || !ar.height) { indicator.style.opacity = '0'; state.lastActive = active; return; }
    const x = ar.left - gr.left - group.clientLeft;
    const y = ar.top - gr.top - group.clientTop;
    const changed = state.lastActive !== active;
    const snap = !animate || state.lastActive === null || !changed;
    if (snap) indicator.style.transition = 'none';
    indicator.style.width = ar.width + 'px';
    indicator.style.height = ar.height + 'px';
    indicator.style.transform = 'translate3d(' + x + 'px, ' + y + 'px, 0)';
    indicator.style.opacity = '1';
    if (snap) { void indicator.offsetWidth; indicator.style.transition = ''; }
    state.lastActive = active;
  }
  function refreshIndicators(animate) {
    indicatorStates.forEach(function (state) { updateIndicator(state, animate === true); });
  }
  function initIndicators() {
    if (typeof MutationObserver === 'undefined') return;
    document.querySelectorAll('.tabs, .segmented, .theme-switch').forEach(function (group) {
      if (group.dataset.indicatorReady === '1') return;
      group.dataset.indicatorReady = '1';
      const state = { group: group, indicator: null, lastActive: null };
      indicatorStates.push(state);
      updateIndicator(state, false);
      const mo = new MutationObserver(function () { updateIndicator(state, true); });
      mo.observe(group, { subtree: true, attributes: true, attributeFilter: ['class', 'aria-selected', 'aria-pressed'] });
      if (typeof ResizeObserver !== 'undefined') {
        const ro = new ResizeObserver(function () { updateIndicator(state, false); });
        ro.observe(group);
      }
    });
  }

  /* ---------- Custom dropdown (progressive enhancement of select) ---------- */
  const dropdowns = [];
  let openDropdown = null;
  let dropdownSeq = 0;
  let dropdownScrollRaf = 0;

  function splitOptionLabel(text) {
    const idx = text.indexOf(' — ');
    if (idx >= 0) return { title: text.slice(0, idx).trim(), hint: text.slice(idx + 3).trim() };
    return { title: text.trim(), hint: '' };
  }
  function getDropdownBounds(el) {
    let node = el.parentElement;
    while (node && node !== document.body && node !== document.documentElement) {
      const cs = window.getComputedStyle(node);
      if (/(auto|scroll|hidden|clip)/.test(cs.overflowY + ' ' + cs.overflowX)) {
        return node.getBoundingClientRect();
      }
      node = node.parentElement;
    }
    return { top: 0, left: 0, right: window.innerWidth, bottom: window.innerHeight, width: window.innerWidth, height: window.innerHeight };
  }
  function syncDropdown(state) {
    const select = state.select;
    const selected = select.options[select.selectedIndex];
    const valueEl = state.trigger.querySelector('.dropdown__value');
    if (valueEl) {
      if (selected) countryText(valueEl, (selected.textContent || '').trim());
      else valueEl.textContent = '';
    }
    state.options.forEach(function (o) {
      const sel = o.index === select.selectedIndex;
      o.el.classList.toggle('is-selected', sel);
      o.el.setAttribute('aria-selected', sel ? 'true' : 'false');
    });
  }
  function positionDropdown(state) {
    const rect = state.trigger.getBoundingClientRect();
    if (!rect.width || !rect.height) return;
    const bounds = getDropdownBounds(state.wrap);
    const menu = state.menu;
    state.wrap.classList.remove('dropdown--up', 'dropdown--right');
    menu.style.maxHeight = '';
    const naturalHeight = menu.scrollHeight;
    const pad = 8;
    const spaceBelow = bounds.bottom - rect.bottom - pad;
    const spaceAbove = rect.top - bounds.top - pad;
    const wanted = Math.min(naturalHeight, 280);
    const openUp = spaceBelow < wanted && spaceAbove > spaceBelow;
    if (openUp) state.wrap.classList.add('dropdown--up');
    const available = Math.max(120, openUp ? spaceAbove : spaceBelow);
    menu.style.maxHeight = Math.min(280, Math.floor(available)) + 'px';
    const menuWidth = Math.max(menu.offsetWidth, rect.width);
    if (rect.left + menuWidth > bounds.right - 8) state.wrap.classList.add('dropdown--right');
  }
  function setActiveDropdown(state, index, scroll) {
    const option = state.options[index];
    if (!option) return;
    state.activeIndex = index;
    state.options.forEach(function (o, i) {
      o.el.classList.toggle('is-highlighted', i === index);
    });
    state.trigger.setAttribute('aria-activedescendant', option.el.id);
    if (scroll) {
      const menu = state.menu;
      const top = option.el.offsetTop;
      const bottom = top + option.el.offsetHeight;
      if (top < menu.scrollTop) menu.scrollTop = Math.max(0, top - 4);
      else if (bottom > menu.scrollTop + menu.clientHeight) menu.scrollTop = bottom - menu.clientHeight + 4;
    }
  }
  function firstEnabledIndex(state) {
    for (let i = 0; i < state.options.length; i++) if (!state.options[i].selectOption.disabled) return i;
    return 0;
  }
  function lastEnabledIndex(state) {
    for (let i = state.options.length - 1; i >= 0; i--) if (!state.options[i].selectOption.disabled) return i;
    return 0;
  }
  function moveDropdown(state, step) {
    const n = state.options.length;
    if (!n) return;
    let idx = state.activeIndex;
    for (let k = 0; k < n; k++) {
      idx = (idx + step + n) % n;
      if (!state.options[idx].selectOption.disabled) { setActiveDropdown(state, idx, true); return; }
    }
  }
  function openDropdownMenu(state) {
    if (openDropdown && openDropdown !== state) closeDropdown(openDropdown, false);
    let index = state.select.selectedIndex;
    if (index < 0 || !state.options[index] || state.options[index].selectOption.disabled) index = firstEnabledIndex(state);
    state.activeIndex = index;
    positionDropdown(state);
    state.open = true;
    state.wrap.classList.add('is-open');
    state.trigger.setAttribute('aria-expanded', 'true');
    state.menu.setAttribute('aria-hidden', 'false');
    openDropdown = state;
    setActiveDropdown(state, index, false);
  }
  function closeDropdown(state, focusTrigger) {
    if (!state || !state.open) return;
    state.open = false;
    state.wrap.classList.remove('is-open');
    state.trigger.setAttribute('aria-expanded', 'false');
    state.menu.setAttribute('aria-hidden', 'true');
    state.trigger.removeAttribute('aria-activedescendant');
    state.options.forEach(function (o) { o.el.classList.remove('is-highlighted'); });
    if (openDropdown === state) openDropdown = null;
    if (focusTrigger) state.trigger.focus({ preventScroll: true });
  }
  function closeAllDropdowns(focusTrigger) {
    if (openDropdown) closeDropdown(openDropdown, focusTrigger);
  }
  function chooseDropdown(state, index, closeAfter) {
    const option = state.options[index];
    if (!option || option.selectOption.disabled) return;
    if (state.select.selectedIndex !== option.index) {
      state.select.selectedIndex = option.index;
      syncDropdown(state);
      state.select.dispatchEvent(new Event('change', { bubbles: true }));
    } else {
      syncDropdown(state);
    }
    if (closeAfter) closeDropdown(state, true);
  }
  function refreshDropdowns(root) {
    dropdowns.forEach(function (state) {
      if (!root || root === state.select || root === state.wrap || (root.contains && (root.contains(state.select) || root.contains(state.wrap)))) {
        syncDropdown(state);
      }
    });
  }
  function enhanceSelect(select) {
    if (select.dataset.avDropdown === '1' || select.multiple) return;
    const wrap = select.closest('.select-wrap') || select.parentElement;
    if (!wrap) return;
    select.dataset.avDropdown = '1';
    wrap.classList.add('dropdown');
    const id = 'av-dd-' + (++dropdownSeq);
    const triggerId = select.id ? select.id + '-trigger' : id + '-trigger';
    const menuId = id + '-menu';
    let labelText = (select.getAttribute('aria-label') || '').trim();
    let labelEl = null;
    if (select.id) {
      labelEl = document.querySelector('label[for="' + select.id + '"]');
      if (labelEl && !labelText) labelText = (labelEl.textContent || '').replace(/\s+/g, ' ').trim();
    }

    const trigger = document.createElement('button');
    trigger.type = 'button';
    trigger.className = 'dropdown__trigger';
    trigger.id = triggerId;
    trigger.setAttribute('aria-haspopup', 'listbox');
    trigger.setAttribute('aria-expanded', 'false');
    trigger.setAttribute('aria-controls', menuId);
    if (labelText) trigger.setAttribute('aria-label', labelText);
    trigger.innerHTML = '<span class="dropdown__value"></span><svg class="icon dropdown__chevron" aria-hidden="true"><use href="#i-chevron-down"></use></svg>';
    if (labelEl) labelEl.setAttribute('for', triggerId);

    const menu = document.createElement('div');
    menu.className = 'dropdown__menu';
    menu.id = menuId;
    menu.setAttribute('role', 'listbox');
    menu.setAttribute('aria-hidden', 'true');
    if (labelText) menu.setAttribute('aria-label', labelText);

    const state = {
      select: select, wrap: wrap, trigger: trigger, menu: menu, options: [],
      activeIndex: Math.max(0, select.selectedIndex), open: false, typeBuffer: '', typeTimer: null
    };

    function buildOptions() {
      menu.innerHTML = '';
      const list = Array.prototype.slice.call(select.options).map(function (opt, index) {
        const parts = splitOptionLabel(opt.textContent || opt.label || '');
        const el = document.createElement('div');
        el.className = 'dropdown__option';
        el.id = id + '-opt-' + index;
        el.setAttribute('role', 'option');
        el.setAttribute('data-value', opt.value);
        el.style.setProperty('--i', String(index));
        if (opt.disabled) {
          el.classList.add('is-disabled');
          el.setAttribute('aria-disabled', 'true');
        }
        el.innerHTML = '<span class="dropdown__option-text"><span class="dropdown__option-title"></span><span class="dropdown__option-hint"></span></span><svg class="icon dropdown__option-check" aria-hidden="true"><use href="#i-check"></use></svg>';
        countryText(el.querySelector('.dropdown__option-title'), parts.title);
        const hintEl = el.querySelector('.dropdown__option-hint');
        if (parts.hint) hintEl.textContent = parts.hint; else hintEl.remove();
        el.addEventListener('click', function (e) {
          e.preventDefault();
          e.stopPropagation();
          chooseDropdown(state, index, true);
        });
        el.addEventListener('pointerenter', function () {
          if (state.open && !opt.disabled) setActiveDropdown(state, index, false);
        });
        menu.appendChild(el);
        return { el: el, selectOption: opt, index: index };
      });
      state.options = list;
    }

    buildOptions();
    select.hidden = true;
    select.setAttribute('aria-hidden', 'true');
    select.tabIndex = -1;
    wrap.appendChild(trigger);
    wrap.appendChild(menu);

    state.activeIndex = Math.max(0, select.selectedIndex);
    state.rebuild = function () {
      if (state.open) closeDropdown(state, false);
      buildOptions();
      state.activeIndex = Math.max(0, select.selectedIndex);
      syncDropdown(state);
    };
    dropdowns.push(state);
    syncDropdown(state);

    trigger.addEventListener('click', function (e) {
      e.preventDefault();
      if (state.open) closeDropdown(state, true);
      else openDropdownMenu(state);
    });
    trigger.addEventListener('keydown', function (e) {
      const key = e.key;
      if (key === 'ArrowDown' || key === 'ArrowUp') {
        e.preventDefault();
        e.stopPropagation();
        if (!state.open) openDropdownMenu(state);
        else moveDropdown(state, key === 'ArrowDown' ? 1 : -1);
      } else if (key === 'Home' || key === 'End') {
        if (!state.open) return;
        e.preventDefault();
        e.stopPropagation();
        setActiveDropdown(state, key === 'Home' ? firstEnabledIndex(state) : lastEnabledIndex(state), true);
      } else if (key === 'Enter' || key === ' ') {
        e.preventDefault();
        e.stopPropagation();
        if (!state.open) openDropdownMenu(state);
        else chooseDropdown(state, state.activeIndex, true);
      } else if (key === 'Escape') {
        if (state.open) {
          e.preventDefault();
          e.stopPropagation();
          closeDropdown(state, true);
        }
      } else if (key === 'Tab') {
        if (state.open) closeDropdown(state, false);
      } else if (key.length === 1 && !e.metaKey && !e.ctrlKey && !e.altKey) {
        state.typeBuffer += key.toLowerCase();
        clearTimeout(state.typeTimer);
        state.typeTimer = setTimeout(function () { state.typeBuffer = ''; }, 450);
        if (!state.open) openDropdownMenu(state);
        let match = -1;
        for (let i = 0; i < state.options.length; i++) {
          const o = state.options[i];
          if (!o.selectOption.disabled && (o.selectOption.textContent || '').trim().toLowerCase().indexOf(state.typeBuffer) === 0) { match = i; break; }
        }
        if (match >= 0) setActiveDropdown(state, match, true);
      }
    });
  }
  function rebuildDropdown(select) {
    const state = dropdowns.find(function (s) { return s.select === select; });
    if (state && typeof state.rebuild === 'function') state.rebuild();
  }
  function initDropdowns() {
    document.querySelectorAll('select.select, select.ad-api__select, .select-wrap > select').forEach(enhanceSelect);
  }

  /* ---------- Global listeners ---------- */
  function init() {
    injectSprite();
    applyTheme(getStoredTheme() || document.documentElement.getAttribute('data-theme') || 'keys', false);

    document.addEventListener('click', function (e) {
      const t = e.target;

      const themeBtn = t.closest('[data-theme-set]');
      if (themeBtn) { applyTheme(themeBtn.getAttribute('data-theme-set'), true); return; }

      const goBtn = t.closest('[data-go]');
      if (goBtn) {
        if (goBtn.tagName === 'A') e.preventDefault();
        showView(goBtn.getAttribute('data-go'), { focus: false });
        return;
      }

      const openBtn = t.closest('[data-sheet-open]');
      if (openBtn) {
        e.preventDefault();
        openSheet(openBtn.getAttribute('data-sheet-open'), openBtn);
        return;
      }

      const closeBtn = t.closest('[data-sheet-close]');
      if (closeBtn) {
        e.preventDefault();
        const root = closeBtn.closest('.sheet-root');
        if (root) closeSheet(root);
        return;
      }

      const scrim = t.closest('.sheet-scrim');
      if (scrim) {
        const root = scrim.closest('.sheet-root');
        if (root) closeSheet(root);
        return;
      }

      const sidebarToggle = t.closest('[data-sidebar-toggle]');
      if (sidebarToggle) {
        const sidebar = document.querySelector('[data-sidebar]');
        if (sidebar && sidebar.classList.contains('is-open')) closeMobileSidebar();
        else openMobileSidebar();
        return;
      }
      if (t.closest('[data-sidebar-scrim]')) { closeMobileSidebar(); return; }

      const copyBtn = t.closest('[data-copy]');
      if (copyBtn) {
        let text = copyBtn.getAttribute('data-copy');
        if (!text) {
          const sel = copyBtn.getAttribute('data-copy-target');
          const src = sel ? document.querySelector(sel) : copyBtn.closest('.secret-row') && copyBtn.closest('.secret-row').querySelector('code');
          text = src ? src.textContent : '';
        }
        if (text) {
          copyText(text).then(function () { toast(copyBtn.getAttribute('data-copy-toast') || 'Скопировано в буфер обмена', 'copy'); });
        }
        return;
      }

      const toastBtn = t.closest('[data-toast]');
      if (toastBtn) {
        toast(toastBtn.getAttribute('data-toast'), toastBtn.getAttribute('data-toast-icon') || 'check');
        return;
      }

      const segBtn = t.closest('[data-segmented] button');
      if (segBtn) {
        const group = segBtn.closest('[data-segmented]');
        group.querySelectorAll('button').forEach(function (b) {
          const active = b === segBtn;
          b.classList.toggle('is-active', active);
          b.setAttribute('aria-pressed', active ? 'true' : 'false');
        });
        const input = group.getAttribute('data-input') && document.getElementById(group.getAttribute('data-input'));
        if (input) input.value = segBtn.getAttribute('data-value') || segBtn.textContent.trim();
        group.dispatchEvent(new CustomEvent('segment-change', { bubbles: true, detail: { value: segBtn.getAttribute('data-value') || segBtn.textContent.trim(), button: segBtn } }));
        return;
      }

      const demoTab = t.closest('[data-demo-tabs] > button');
      if (demoTab) {
        const group = demoTab.closest('[data-demo-tabs]');
        const buttons = Array.prototype.slice.call(group.children).filter(function (el) { return el.tagName === 'BUTTON'; });
        buttons.forEach(function (b) {
          const active = b === demoTab;
          b.classList.toggle('is-active', active);
          b.setAttribute('aria-selected', active ? 'true' : 'false');
          b.setAttribute('tabindex', active ? '0' : '-1');
        });
        group.dispatchEvent(new CustomEvent('demo-tab-change', { bubbles: true, detail: { index: buttons.indexOf(demoTab), button: demoTab } }));
        return;
      }

      const filterBtn = t.closest('[data-filter]');
      if (filterBtn) {
        const group = filterBtn.closest('[data-filter-group]');
        if (group) {
          const key = group.getAttribute('data-filter-group');
          const value = filterBtn.getAttribute('data-filter');
          group.querySelectorAll('[data-filter]').forEach(function (b) {
            const active = b === filterBtn;
            b.classList.toggle('is-active', active);
            b.setAttribute('aria-selected', active ? 'true' : 'false');
            b.setAttribute('aria-pressed', active ? 'true' : 'false');
          });
          applyFilter(group);
        }
        return;
      }

      const choice = t.closest('[data-choice]');
      if (choice) {
        const group = choice.closest('[data-choice-group]');
        if (group) {
          group.querySelectorAll('[data-choice]').forEach(function (el) {
            const active = el === choice;
            el.classList.toggle('is-selected', active);
            el.setAttribute('aria-pressed', active ? 'true' : 'false');
          });
          group.dispatchEvent(new CustomEvent('choice-change', { bubbles: true, detail: { value: choice.getAttribute('data-choice'), button: choice } }));
        }
        return;
      }
    });

    document.addEventListener('keydown', onKeydown);

    document.addEventListener('pointerdown', function (e) {
      if (openDropdown && !openDropdown.wrap.contains(e.target)) closeDropdown(openDropdown, false);
    }, true);

    document.addEventListener('scroll', function () {
      if (!openDropdown || dropdownScrollRaf) return;
      dropdownScrollRaf = requestAnimationFrame(function () {
        dropdownScrollRaf = 0;
        if (openDropdown) positionDropdown(openDropdown);
      });
    }, true);

    window.addEventListener('resize', function () {
      refreshIndicators(false);
      if (openDropdown) positionDropdown(openDropdown);
    });

    document.addEventListener('avari:view', function () {
      closeAllDropdowns(false);
      refreshIndicators(false);
    });
    document.addEventListener('avari:sheet-open', function () { closeAllDropdowns(false); });
    document.addEventListener('avari:sheet-close', function () { closeAllDropdowns(false); });
    document.addEventListener('reset', function (e) {
      const form = e.target;
      setTimeout(function () { refreshDropdowns(form); }, 0);
    }, true);

    if (document.fonts && document.fonts.ready) {
      document.fonts.ready.then(function () { refreshIndicators(false); }).catch(function () {});
    }
    window.addEventListener('load', function () { refreshIndicators(false); });

    // apply initial filters
    document.querySelectorAll('[data-filter-group]').forEach(function (group) {
      applyFilter(group, { initial: true });
    });

    const views = document.querySelectorAll('[data-view]');
    if (views.length) {
      const hash = (location.hash || '').replace('#', '');
      const hasHashView = hash && Array.prototype.some.call(views, function (v) { return v.getAttribute('data-view') === hash; });
      showView(hasHashView ? hash : views[0].getAttribute('data-view'), { hash: false, initial: true });
    }

    window.addEventListener('hashchange', function () {
      const hash = (location.hash || '').replace('#', '');
      const viewsNow = document.querySelectorAll('[data-view]');
      if (!viewsNow.length) return;
      const exists = Array.prototype.some.call(viewsNow, function (v) { return v.getAttribute('data-view') === hash; });
      if (exists) {
        const current = document.querySelector('[data-view]:not([hidden])');
        if (!current || current.getAttribute('data-view') !== hash) showView(hash, { hash: false });
      }
    });

    initIndicators();
    initAnimatedIcons();
    initDropdowns();
    initSliders();
    initDetailsMotion();
  }

  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', init);
  else init();

  window.AvariUI = {
    toast: toast,
    copy: copyText,
    openSheet: openSheet,
    closeSheet: closeSheet,
    showView: showView,
    applyTheme: applyTheme,
    closeMobileSidebar: closeMobileSidebar,
    animateItemsIn: animateItemsIn,
    animateBlurReveal: animateBlurReveal,
    applyFilter: applyFilter,
    goldAccent: goldAccent,
    revealAdded: revealAdded,
    setCollapsible: setCollapsible,
    refreshDropdowns: refreshDropdowns,
    rebuildDropdown: rebuildDropdown,
    refreshIndicators: refreshIndicators,
    syncAnimatedIcons: syncAnimatedIcons,
    refreshIcons: refreshIcons,
    setIcon: setIcon,
    createCountryFlag: createCountryFlag,
    countryText: countryText,
    serverCountryCode: serverCountryCode,
    refreshCountryFlags: hydrateCountryFlags
  };
})();
