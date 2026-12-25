/* Avari TMA — demo interactions (design prototype only) */
(function () {
  'use strict';
  const A = window.AvariUI;
  const $ = function (sel, root) { return (root || document).querySelector(sel); };
  const $$ = function (sel, root) { return Array.prototype.slice.call((root || document).querySelectorAll(sel)); };

  /* ---------- Новый ключ в списке: золотой акцент при добавлении ---------- */
  const TMA_DEVICE_LABELS = { phone: 'Телефон', laptop: 'Ноутбук', pc: 'Компьютер', tablet: 'Планшет', router: 'Роутер', tv: 'Телевизор' };
  const TMA_DEVICE_ICONS = { phone: 'phone', laptop: 'laptop', pc: 'hard-drive', tablet: 'tablet', router: 'router', tv: 'tv' };
  const TMA_SERVER_CODES = { angmar: 'NL', bree: 'NL', rivendell: 'RU', narsil: 'US', isengard: 'FI' };
  function serverSlug(name) {
    return String(name || '').trim().toLowerCase().replace(/[\s_]+/g, '-');
  }
  function serverArtUrl(name) {
    return "url('../assets/nodes/" + serverSlug(name) + ".webp')";
  }
  function applyServerArt(el, name) {
    if (!el || !name) return;
    el.setAttribute('data-server-art', serverSlug(name));
    el.style.setProperty('--server-art', serverArtUrl(name));
  }
  let tmaCreatedSeq = 0;

  function addCreatedKeyRow(parts, name, title) {
    const container = $('[data-filter-items="tma-keys"]');
    const template = container && container.querySelector('.tma-row');
    if (!container || !template || !N) return null;
    const row = template.cloneNode(true);
    const server = N.SERVERS[parts.server] || N.SERVERS[N.DEFAULTS.server];
    const proto = N.PROTOCOLS[parts.protocol] || N.PROTOCOLS.hy2;
    const isCascade = parts.route === 'cascade';
    const routeRu = isCascade ? 'Каскад' : 'Прямой';
    const code = TMA_SERVER_CODES[server.value] || 'NL';
    const seq = ++tmaCreatedSeq;
    const id = 'tma-created-' + seq;
    const label = TMA_DEVICE_LABELS[parts.device] || 'Устройство';
    const file = name + '.conf';
    const values = {
      'key-id': id,
      'key-name': name,
      'key-title': title || name,
      'key-label': label,
      'key-status': 'Настраивается',
      'key-tone': 'warning',
      'key-protocol': proto.label,
      'key-route': routeRu + ' · ' + server.name,
      'key-country': server.country,
      'key-traffic': '0 Б',
      'key-activity': 'создан только что',
      'key-exit': server.name + ' · ' + code,
      'key-file': file,
      'key-can-connect': '0',
      'key-note': 'Профиль создаётся на узле ' + server.name + '. Статус обновится автоматически, обычно это занимает до минуты.'
    };

    row.setAttribute('data-filter-item', 'active');
    applyServerArt(row, server.value);
    ['key-created', 'key-latency-ms', 'key-speed-mbps', 'key-health'].forEach(function (k) { row.removeAttribute('data-' + k); });
    Object.keys(values).forEach(function (k) { row.setAttribute('data-' + k, values[k]); });
    const titleEl = row.querySelector('.tma-row__title');
    if (titleEl) titleEl.textContent = title || name;
    const subEl = row.querySelector('.tma-row__sub');
    if (subEl) {
      subEl.textContent = name;
      subEl.classList.add('tma-row__sub--mono');
      subEl.setAttribute('title', name);
    }
    const statusEl = row.querySelector('.tma-row__trail .tma-status');
    if (statusEl) {
      statusEl.className = 'tma-status tma-status--wait';
      statusEl.innerHTML = '<span class="beacon beacon--amber"></span>Настраивается';
    }
    const rowIcon = row.querySelector('.tma-row__icon .icon');
    if (rowIcon && A && typeof A.setIcon === 'function') A.setIcon(rowIcon, TMA_DEVICE_ICONS[parts.device] || 'phone');
    const countrySlot = row.querySelector('.tma-row__country');
    if (countrySlot) {
      countrySlot.innerHTML = '';
      if (A && typeof A.createCountryFlag === 'function') countrySlot.appendChild(A.createCountryFlag(code, 'xs'));
    } else {
      const iconWrap = row.querySelector('.tma-row__icon');
      if (iconWrap && A && typeof A.createCountryFlag === 'function') {
        const badge = document.createElement('span');
        badge.className = 'tma-row__country';
        badge.appendChild(A.createCountryFlag(code, 'xs'));
        iconWrap.appendChild(badge);
      }
    }

    container.insertBefore(row, container.firstChild);
    if (A && typeof A.refreshIcons === 'function') A.refreshIcons(row, true);

    const countEl = $('.tma-view[data-view="keys"] .tma-block-title span');
    if (countEl) countEl.textContent = String(container.querySelectorAll('.tma-row').length);
    const group = $('[data-filter-group="tma-keys"]');
    if (A && typeof A.applyFilter === 'function') A.applyFilter(group, { silent: true });
    if (!row.hidden && A && typeof A.revealAdded === 'function') {
      setTimeout(function () { if (!row.hidden) A.revealAdded(row); }, 240);
    }
    return row;
  }

  /* ---------- Create key: profile name generator ---------- */
  const N = window.AvariProfileNames;
  const form = $('#tma-create-form');
  const routeGroup = $('[data-segmented="tma-route"]', form);
  const serverSel = $('#tma-key-server');
  const serverChoices = $$('[data-server-choice]', form);
  function syncServerChoiceUI() {
    if (!serverSel) return;
    const value = serverSel.value;
    serverChoices.forEach(function (btn) {
      const active = btn.getAttribute('data-server-choice') === value;
      btn.classList.toggle('is-selected', active);
      btn.setAttribute('aria-checked', active ? 'true' : 'false');
    });
  }
  serverChoices.forEach(function (btn) {
    btn.addEventListener('click', function () {
      if (!serverSel || btn.disabled) return;
      serverSel.value = btn.getAttribute('data-server-choice') || '';
      syncServerChoiceUI();
      serverSel.dispatchEvent(new Event('change', { bubbles: true }));
    });
  });
  const protocolSel = $('#tma-key-protocol');
  const deviceSel = $('#tma-key-device');
  const titleInput = $('#tma-key-title');
  const titleError = $('#tma-key-title-error');
  const nameInput = $('#tma-key-name');
  const nameError = $('#tma-key-name-error');
  const nameWarning = $('#tma-name-warning');
  const nameWarningText = $('#tma-name-warning-text');
  const nameSuggest = $('#tma-name-suggest');

  function currentRoute() {
    const active = routeGroup && routeGroup.querySelector('.segmented__item.is-active');
    return active ? active.getAttribute('data-value') : 'direct';
  }
  function currentParts() {
    return {
      server: serverSel ? serverSel.value : N.DEFAULTS.server,
      protocol: protocolSel ? protocolSel.value : N.DEFAULTS.protocol,
      route: currentRoute(),
      device: deviceSel ? deviceSel.value : N.DEFAULTS.device
    };
  }
  function syncProtocolOptions(preferred) {
    if (!serverSel || !protocolSel) return;
    const server = N.SERVERS[serverSel.value] || N.SERVERS[N.DEFAULTS.server];
    const wanted = preferred || protocolSel.value || server.defaultProtocol;
    const next = server.protocols.indexOf(wanted) >= 0 ? wanted : server.defaultProtocol;
    protocolSel.innerHTML = server.protocols.map(function (p) {
      return '<option value="' + p + '"' + (p === next ? ' selected' : '') + '>' + N.PROTOCOLS[p].optionLabel + '</option>';
    }).join('');
    protocolSel.value = next;
    if (A && typeof A.rebuildDropdown === 'function') A.rebuildDropdown(protocolSel);
  }
  function refreshNameUI() {
    const name = nameInput ? nameInput.value.trim() : '';
    const duplicate = N.isDuplicate(name);
    if (nameWarning) {
      if (A && typeof A.setCollapsible === 'function') A.setCollapsible(nameWarning, duplicate, { gold: false });
      else nameWarning.hidden = !duplicate;
    }
    if (duplicate && nameWarningText) {
      nameWarningText.textContent = 'Профиль «' + name + '» уже есть. Дубль разрешён — или выберите похожее имя из подсказок.';
    }
    if (!nameSuggest) return;
    nameSuggest.innerHTML = '';
    const list = N.suggestions(currentParts(), name);
    if (!list.length) return;
    const label = document.createElement('span');
    label.className = 'name-suggest__label';
    label.textContent = 'Похожие';
    nameSuggest.appendChild(label);
    list.forEach(function (candidate) {
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'name-suggest__chip';
      btn.textContent = candidate;
      btn.setAttribute('aria-label', 'Подставить имя ' + candidate);
      btn.addEventListener('click', function () {
        if (!nameInput) return;
        nameInput.value = candidate;
        nameInput.removeAttribute('aria-invalid');
        if (nameError) nameError.hidden = true;
        refreshNameUI();
        nameInput.focus();
      });
      nameSuggest.appendChild(btn);
    });
  }
  function setNameFromBase() {
    if (!nameInput) return;
    nameInput.value = N.baseName(currentParts());
    nameInput.removeAttribute('aria-invalid');
    if (nameError) nameError.hidden = true;
    refreshNameUI();
  }
  function resetCreateForm() {
    if (!form) return;
    form.reset();
    syncProtocolOptions('hy2');
    syncServerChoiceUI();
    const direct = routeGroup && routeGroup.querySelector('[data-value="direct"]');
    if (direct) direct.click();
    setNameFromBase();
  }

  if (form && N) {
    if (serverSel) {
      serverSel.addEventListener('change', function () {
        const server = N.SERVERS[serverSel.value];
        syncServerChoiceUI();
        syncProtocolOptions(server ? server.defaultProtocol : undefined);
        setNameFromBase();
      });
    }
    if (protocolSel) protocolSel.addEventListener('change', setNameFromBase);
    if (deviceSel) deviceSel.addEventListener('change', setNameFromBase);
    form.addEventListener('segment-change', setNameFromBase);
    if (titleInput) {
      titleInput.addEventListener('input', function () {
        if (titleInput.value.trim()) {
          titleInput.removeAttribute('aria-invalid');
          if (titleError) titleError.hidden = true;
        }
      });
    }
    if (nameInput) {
      nameInput.addEventListener('input', function () {
        if (nameInput.value.trim()) {
          nameInput.removeAttribute('aria-invalid');
          if (nameError) nameError.hidden = true;
        }
        refreshNameUI();
      });
    }

    syncServerChoiceUI();
    syncProtocolOptions();
    setNameFromBase();

    form.addEventListener('submit', function (e) {
      e.preventDefault();
      const title = titleInput ? titleInput.value.trim() : '';
      if (!title) {
        if (titleInput) {
          titleInput.setAttribute('aria-invalid', 'true');
          titleInput.focus();
        }
        if (titleError) titleError.hidden = false;
        return;
      }
      const name = nameInput ? nameInput.value.trim() : '';
      if (!name) {
        if (nameInput) {
          nameInput.setAttribute('aria-invalid', 'true');
          nameInput.focus();
        }
        if (nameError) nameError.hidden = false;
        return;
      }
      const parts = currentParts();
      const duplicate = N.isDuplicate(name);
      addCreatedKeyRow(parts, name, title);
      A.toast('Ключ «' + title + '» создаётся · ' + name + (duplicate ? ' · дубль имени' : ''));
      A.closeSheet('tma-create-sheet');
      resetCreateForm();
    });
  }

  /* ---------- Key profiles & export formats (demo fixtures) ---------- */
  const FORMATS = {
    awg_conf: {
      label: 'AmneziaWG .conf',
      short: 'AmneziaWG',
      ext: 'conf',
      hasLink: false,
      kind: 'config',
      linkReason: 'Для AmneziaWG ссылка не предусмотрена — используйте файл .conf или QR.'
    },
    hysteria2_uri: {
      label: 'Hysteria 2 URI',
      short: 'Hy2',
      ext: 'uri',
      hasLink: true,
      kind: 'uri',
      linkReason: 'Ссылка hy2:// доступна: это тот же payload, что в QR и файле .uri.'
    },
    hysteria2_yaml: {
      label: 'Hysteria 2 YAML',
      short: 'Hy2',
      ext: 'yaml',
      hasLink: false,
      kind: 'config',
      linkReason: 'Для Hy2 · каскад ссылка не предусмотрена — используйте файл .yaml или QR.'
    },
    mieru_json: {
      label: 'Mieru JSON',
      short: 'Mieru',
      ext: 'json',
      hasLink: false,
      kind: 'config',
      linkReason: 'Для Mieru ссылка не предусмотрена — используйте файл .json или QR.'
    }
  };

  const KEY_PROFILES = {
    notebook: {
      format: 'awg_conf',
      file: 'Rivendell-RU-AWG-Cascade-Laptop.conf',
      payload: [
        '# Avari.Gate — демонстрационный файл (EXAMPLE_ONLY, не реальный секрет)',
        '# Профиль: Rivendell-RU-AWG-Cascade-Laptop',
        '[Interface]',
        'PrivateKey = EXAMPLE_ONLY_notebook_private_key',
        'Address = 10.66.66.32/32',
        'DNS = 10.66.66.1',
        'MTU = 1280',
        'Jc = 4',
        'Jmin = 40',
        'Jmax = 70',
        'S1 = 12',
        'S2 = 13',
        'S3 = 14',
        'S4 = 15',
        'H1 = 1234-2345',
        'H2 = 2346-3457',
        'H3 = 3458-4569',
        'H4 = 4570-5681',
        '',
        '[Peer]',
        'PublicKey = EXAMPLE_ONLY_notebook_peer_public_key',
        'PresharedKey = EXAMPLE_ONLY_notebook_preshared_key',
        'Endpoint = example-rivendell.invalid:51820',
        'AllowedIPs = 0.0.0.0/0, ::/0',
        'PersistentKeepalive = 33',
        ''
      ].join('\n')
    },
    homepc: {
      format: 'awg_conf',
      file: 'Bree-NL-AWG-Direct-PC.conf',
      payload: [
        '# Avari.Gate — демонстрационный файл (EXAMPLE_ONLY, не реальный секрет)',
        '# Профиль: Bree-NL-AWG-Direct-PC',
        '[Interface]',
        'PrivateKey = EXAMPLE_ONLY_homepc_private_key',
        'Address = 10.66.66.41/32',
        'DNS = 10.66.66.1',
        'MTU = 1280',
        '',
        '[Peer]',
        'PublicKey = EXAMPLE_ONLY_homepc_peer_public_key',
        'PresharedKey = EXAMPLE_ONLY_homepc_preshared_key',
        'Endpoint = example-bree.invalid:51820',
        'AllowedIPs = 0.0.0.0/0, ::/0',
        'PersistentKeepalive = 33',
        ''
      ].join('\n')
    },
    phone: {
      format: 'hysteria2_uri',
      file: 'Angmar-NL-Hy2-Direct-Phone.uri',
      payload: 'hy2://EXAMPLE_ONLY_phone_not_a_real_secret@example-angmar.invalid:443/?sni=example-angmar.invalid&insecure=0#Angmar-NL-Hy2-Direct-Phone'
    },
    oldtablet: {
      format: 'hysteria2_uri',
      file: 'Isengard-FI-Hy2-Direct-Tablet.uri',
      payload: 'hy2://EXAMPLE_ONLY_oldtablet_not_a_real_secret@example-isengard.invalid:443/?sni=example-isengard.invalid&insecure=0#Isengard-FI-Hy2-Direct-Tablet'
    }
  };

  let currentConfigId = 'notebook';
  let currentKeyId = 'notebook';

  function profileFor(id) {
    return (id && KEY_PROFILES[id]) || KEY_PROFILES.notebook;
  }
  function formatFor(profile) {
    return FORMATS[profile.format] || FORMATS.awg_conf;
  }
  function previewFor(profile) {
    const format = formatFor(profile);
    if (format.kind === 'uri') return profile.payload;
    const lines = profile.payload.split('\n');
    if (format.ext === 'conf') return '[Interface] … ' + lines.length + ' строк · .conf';
    if (format.ext === 'json') return '{ "servers": … } · ' + lines.length + ' строк · .json';
    if (format.ext === 'yaml') return 'server: … · ' + lines.length + ' строк · .yaml';
    return format.label;
  }
  function downloadProfile(profile) {
    try {
      const blob = new Blob([profile.payload], { type: 'text/plain;charset=utf-8' });
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = profile.file;
      document.body.appendChild(a);
      a.click();
      a.remove();
      setTimeout(function () { URL.revokeObjectURL(url); }, 1000);
    } catch (err) {
      /* demo only */
    }
    A.toast('Файл ' + profile.file + ' подготовлен', 'download');
  }
  function copyProfilePayload(profile, message) {
    A.copy(profile.payload).then(function () {
      A.toast(message, 'copy');
    });
  }

  /* ---------- Config / QR sheet ---------- */
  function fillConfigSheet(d) {
    const profile = profileFor(d.configId);
    const format = formatFor(profile);
    currentConfigId = d.configId || 'notebook';
    const set = function (id, val) { const el = $('#' + id); if (el) el.textContent = val || '—'; };
    set('tma-config-title', d.configTitle || d.configLabel || d.configKey || 'Ключ');
    set('tma-config-auto', d.configKey || '');
    set('tma-config-uri', previewFor(profile));
    set('tma-config-proto', d.configProtocol || format.short);
    set('tma-config-route', d.configRoute || 'Прямой');
    const configExit = $('#tma-config-exit');
    if (configExit) {
      if (A && typeof A.countryText === 'function') A.countryText(configExit, d.configExit || 'Bree · NL');
      else configExit.textContent = d.configExit || 'Bree · NL';
    }
    set('tma-config-format', format.label);
    set('tma-qr-caption', format.label);
    set('tma-download-label', 'Скачать .' + format.ext);
    set('tma-config-link-note', format.linkReason);
    const linkBtn = $('#tma-copy-link');
    if (linkBtn) {
      linkBtn.disabled = !format.hasLink;
      linkBtn.setAttribute('aria-disabled', format.hasLink ? 'false' : 'true');
      linkBtn.title = format.hasLink ? 'Скопировать ссылку hy2://' : 'Ссылка не предусмотрена для этого формата';
    }
    const previewCopy = $('#tma-copy-preview');
    if (previewCopy) previewCopy.setAttribute('aria-label', format.kind === 'uri' ? 'Скопировать ссылку' : 'Скопировать конфигурацию');
  }

  document.addEventListener('click', function (e) {
    const trigger = e.target.closest('[data-config-trigger]');
    if (!trigger) return;
    fillConfigSheet(trigger.dataset);
  });

  const cfgDownload = $('#tma-download-config');
  if (cfgDownload) cfgDownload.addEventListener('click', function () { downloadProfile(profileFor(currentConfigId)); });
  const cfgPreviewCopy = $('#tma-copy-preview');
  if (cfgPreviewCopy) cfgPreviewCopy.addEventListener('click', function () {
    copyProfilePayload(profileFor(currentConfigId), 'Конфигурация скопирована в буфер обмена');
  });
  const cfgCopy = $('#tma-copy-config');
  if (cfgCopy) cfgCopy.addEventListener('click', function () {
    copyProfilePayload(profileFor(currentConfigId), 'Конфигурация скопирована в буфер обмена');
  });
  const cfgCopyLink = $('#tma-copy-link');
  if (cfgCopyLink) cfgCopyLink.addEventListener('click', function () {
    const profile = profileFor(currentConfigId);
    if (!formatFor(profile).hasLink) return;
    copyProfilePayload(profile, 'Ссылка hy2:// скопирована в буфер обмена');
  });

  /* ---------- Key details sheet ---------- */
  const keyTone = { success: 'badge--success', info: 'badge--info', warning: 'badge--warning', danger: 'badge--danger', neutral: 'badge--neutral' };

  function fillKeySheet(d) {
    const keyId = d.keyId || 'notebook';
    const profile = profileFor(keyId);
    const format = formatFor(profile);
    currentKeyId = keyId;

    const set = function (id, val) { const el = $('#' + id); if (el) el.textContent = val || '—'; };
    set('tma-key-sheet-title', d.keyTitle || d.keyLabel || d.keyName || 'Ключ');
    set('tma-key-sheet-auto', d.keyName || '');
    set('tma-key-status-text', d.keyStatus || 'Статус');
    set('tma-key-protocol-chip', d.keyProtocol || format.short);
    set('tma-key-format-chip', format.short + ' · .' + format.ext);
    set('tma-key-route', d.keyRoute || '—');
    const keyCountry = $('#tma-key-country');
    if (keyCountry) {
      if (A && typeof A.countryText === 'function') A.countryText(keyCountry, d.keyCountry || '—');
      else keyCountry.textContent = d.keyCountry || '—';
    }
    set('tma-key-traffic', d.keyTraffic || '—');
    set('tma-key-activity', d.keyActivity || '—');
    set('tma-key-note', d.keyNote || '');
    const keySheetSection = $('#tma-key-sheet .sheet');
    const keyExitName = String(d.keyExit || '').split('·')[0].trim();
    if (keySheetSection && keyExitName) applyServerArt(keySheetSection, keyExitName);

    const badge = $('#tma-key-status');
    if (badge) {
      badge.className = 'badge ' + (keyTone[d.keyTone] || 'badge--neutral');
      badge.innerHTML = '<span class="badge__dot"></span><span id="tma-key-status-text"></span>';
      const txt = $('#tma-key-status-text');
      if (txt) txt.textContent = d.keyStatus || 'Статус';
    }

    const can = d.keyCanConnect === '1';
    const actions = $('#tma-key-actions');
    const unavailable = $('#tma-key-unavailable');
    const hint = $('#tma-key-config-hint');
    const why = $('#tma-key-why');
    if (actions) actions.hidden = !can;
    if (unavailable) unavailable.hidden = can;
    if (why) why.textContent = can ? format.linkReason : '';

    if (can) {
      if (hint) hint.textContent = 'Доступна сейчас';
      set('tma-key-download-label', 'Скачать .' + format.ext);
      const link = $('#tma-key-copy-link');
      if (link) {
        link.disabled = !format.hasLink;
        link.setAttribute('aria-disabled', format.hasLink ? 'false' : 'true');
        link.title = format.hasLink ? 'Скопировать ссылку hy2://' : 'Ссылка не предусмотрена для этого формата';
      }
    } else {
      const isPending = d.keyTone === 'info';
      if (hint) hint.textContent = isPending ? 'Появится после настройки' : 'Временно недоступна';
      const lead = isPending
        ? 'Секрет появится после настройки ключа.'
        : 'Секрет временно недоступен: узел не отвечает.';
      const actionsText = 'Будут доступны: QR, файл .' + format.ext + ', копирование конфигурации' + (format.hasLink ? ' и ссылка hy2://.' : '. Ссылка для этого протокола не предусмотрена.');
      set('tma-key-unavailable-text', lead + ' ' + actionsText);
    }

    const connect = $('#tma-key-connect');
    if (connect) {
      connect.hidden = !can;
      if (can) {
        connect.setAttribute('data-config-id', keyId);
        connect.setAttribute('data-config-key', d.keyName || '');
        connect.setAttribute('data-config-title', d.keyTitle || d.keyLabel || d.keyName || '');
        connect.setAttribute('data-config-label', d.keyLabel || '');
        connect.setAttribute('data-config-protocol', d.keyProtocol || format.short);
        connect.setAttribute('data-config-route', d.keyRoute || '');
        connect.setAttribute('data-config-exit', d.keyExit || '');
        connect.setAttribute('data-config-file', profile.file);
      }
    }
  }

  document.addEventListener('click', function (e) {
    const trigger = e.target.closest('[data-key-trigger]');
    if (!trigger) return;
    fillKeySheet(trigger.dataset);
  });

  const keyDownload = $('#tma-key-download');
  if (keyDownload) keyDownload.addEventListener('click', function () { downloadProfile(profileFor(currentKeyId)); });
  const keyCopy = $('#tma-key-copy-config');
  if (keyCopy) keyCopy.addEventListener('click', function () {
    copyProfilePayload(profileFor(currentKeyId), 'Конфигурация скопирована в буфер обмена');
  });
  const keyCopyLink = $('#tma-key-copy-link');
  if (keyCopyLink) keyCopyLink.addEventListener('click', function () {
    const profile = profileFor(currentKeyId);
    if (!formatFor(profile).hasLink) return;
    copyProfilePayload(profile, 'Ссылка hy2:// скопирована в буфер обмена');
  });

  /* ---------- Active connection (hero): последний созданный за 48 ч → самый быстрый рабочий ---------- */
  const DEMO_NOW = Date.parse('2026-12-25T14:32:00+03:00');
  const RECENT_WINDOW_MS = 48 * 60 * 60 * 1000;

  function readKeyCandidates() {
    return $$('[data-filter-items="tma-keys"] .tma-row').map(function (row) {
      const d = row.dataset;
      return {
        row: row,
        id: d.keyId || '',
        created: d.keyCreated ? Date.parse(d.keyCreated) : NaN,
        latency: d.keyLatencyMs !== undefined && d.keyLatencyMs !== '' ? Number(d.keyLatencyMs) : null,
        speed: d.keySpeedMbps !== undefined && d.keySpeedMbps !== '' ? Number(d.keySpeedMbps) : null,
        health: d.keyHealth ? Number(d.keyHealth) : 0,
        working: d.keyCanConnect === '1' && d.keyTone === 'success'
      };
    });
  }

  function pickActiveKey(nowMs) {
    const now = typeof nowMs === 'number' ? nowMs : DEMO_NOW;
    const entries = readKeyCandidates();
    if (!entries.length) return null;

    // Кандидаты для «Активного подключения» — только работоспособные сейчас.
    const working = entries.filter(function (k) {
      return k.working && !Number.isNaN(k.created) && k.created <= now;
    });

    // 1) Последний созданный рабочий ключ в окне 48 часов.
    const recent = working.filter(function (k) {
      return now - k.created <= RECENT_WINDOW_MS;
    }).sort(function (a, b) { return b.created - a.created; });
    if (recent.length) return { key: recent[0], rule: 'recent', now: now };

    // 2) Иначе — самый работоспособный и быстрый: health → RTT ↓ → скорость ↑ → свежесть.
    const healthy = working.filter(function (k) {
      return k.health >= 99 && k.latency !== null;
    }).sort(function (a, b) {
      if (b.health !== a.health) return b.health - a.health;
      if (a.latency !== b.latency) return a.latency - b.latency;
      if ((b.speed || 0) !== (a.speed || 0)) return (b.speed || 0) - (a.speed || 0);
      return b.created - a.created;
    });
    if (healthy.length) return { key: healthy[0], rule: 'fastest', now: now };

    // 3) Нет работоспособных — показываем последний созданный с его фактическим статусом.
    const newest = entries.slice().sort(function (a, b) {
      return (b.created || 0) - (a.created || 0);
    })[0];
    return { key: newest, rule: 'fallback', now: now };
  }

  function formatCreated(ts, now) {
    const dayFmt = new Intl.DateTimeFormat('ru-RU', { timeZone: 'Europe/Moscow', day: 'numeric', month: 'long' });
    const timeFmt = new Intl.DateTimeFormat('ru-RU', { timeZone: 'Europe/Moscow', hour: '2-digit', minute: '2-digit' });
    const day = dayFmt.format(new Date(ts));
    const today = dayFmt.format(new Date(now));
    const yesterday = dayFmt.format(new Date(now - 86400000));
    if (day === today) return 'сегодня, ' + timeFmt.format(new Date(ts));
    if (day === yesterday) return 'вчера, ' + timeFmt.format(new Date(ts));
    return day;
  }

  function applyActiveHero(nowMs) {
    const hero = $('#tma-hero');
    if (!hero) return null;
    const picked = pickActiveKey(nowMs);
    if (!picked) { hero.hidden = true; return null; }

    const key = picked.key;
    const d = key.row.dataset;
    const set = function (id, val) { const el = $('#' + id); if (el) el.textContent = val || '—'; };

    set('tma-hero-title', d.keyTitle || d.keyLabel || d.keyName || '');
    set('tma-hero-auto', d.keyName || '');
    set('tma-hero-traffic', d.keyTraffic);
    set('tma-hero-activity', d.keyActivity);

    const status = $('#tma-hero-status');
    if (status) {
      status.className = 'badge badge--' + (d.keyTone || 'neutral');
      status.innerHTML = '<span class="badge__dot"></span><span id="tma-hero-status-text"></span>';
      const statusText = $('#tma-hero-status-text');
      if (statusText) statusText.textContent = d.keyStatus || 'Статус';
    }

    const parts = (d.keyRoute || '').split(' · ');
    const routeType = parts[0] || 'Прямой';
    const routeName = parts[1] || d.keyExit || '—';

    const chips = $('#tma-hero-chips');
    if (chips) {
      chips.textContent = '';
      const exitParts = (d.keyExit || '').split('·');
      const exitCode = exitParts.length > 1 ? exitParts[exitParts.length - 1].trim() : '';
      [[d.keyProtocol || 'VPN', 'chip chip--gold'], [routeType, 'chip'], [routeName, 'chip', exitCode]].forEach(function (item) {
        const span = document.createElement('span');
        span.className = item[1];
        if (item[2] && A && typeof A.createCountryFlag === 'function') {
          const routeParts = item[0].split(' → ');
          if (routeParts.length > 1) {
            span.appendChild(document.createTextNode(routeParts[0] + ' → '));
            span.appendChild(A.createCountryFlag(item[2], 'xs'));
            span.appendChild(document.createTextNode(routeParts.slice(1).join(' → ')));
          } else {
            span.appendChild(A.createCountryFlag(item[2], 'xs'));
            span.appendChild(document.createTextNode(item[0]));
          }
        } else {
          span.appendChild(document.createTextNode(item[0]));
        }
        chips.appendChild(span);
      });
    }

    const why = $('#tma-hero-why');
    if (why) {
      let icon = 'sparkles';
      let text = '';
      if (picked.rule === 'recent') {
        text = 'Последний созданный ключ за 48 ч · создан ' + formatCreated(key.created, picked.now);
      } else if (picked.rule === 'fastest') {
        icon = 'zap';
        text = 'Самый быстрый рабочий профиль сейчас · ' + key.latency + ' мс' +
          (key.speed ? ' · ' + key.speed + ' Мбит/с' : '');
      } else {
        icon = 'info';
        text = 'Нет работоспособных ключей · показан последний созданный';
      }
      why.innerHTML = '<svg class="icon" aria-hidden="true"><use href="#i-' + icon + '"></use></svg><span></span>';
      const whyText = why.querySelector('span');
      if (whyText) whyText.textContent = text;
      if (A && typeof A.refreshIcons === 'function') A.refreshIcons(why);
    }

    const can = d.keyCanConnect === '1';
    const connect = $('#tma-hero-connect');
    if (connect) {
      connect.hidden = !can;
      if (can) {
        connect.dataset.configId = key.id || 'notebook';
        connect.dataset.configKey = d.keyName || '';
        connect.dataset.configTitle = d.keyTitle || d.keyLabel || d.keyName || '';
        connect.dataset.configLabel = d.keyLabel || '';
        connect.dataset.configProtocol = d.keyProtocol || '';
        connect.dataset.configRoute = routeType;
        connect.dataset.configExit = d.keyExit || '';
      }
    }

    const details = $('#tma-hero-details');
    if (details) {
      Object.keys(details.dataset).forEach(function (k) {
        if (k.indexOf('key') === 0 && k !== 'keyTrigger') delete details.dataset[k];
      });
      Object.keys(d).forEach(function (k) {
        if (k.indexOf('key') === 0) details.dataset[k] = d[k];
      });
      details.setAttribute('aria-label', 'Подробнее о ключе ' + (d.keyTitle || d.keyLabel || d.keyName || ''));
    }

    const heroInner = $('.tma-hero__inner', hero);
    const heroExitName = String(d.keyExit || '').split('·')[0].trim();
    if (heroInner && heroExitName) applyServerArt(heroInner, heroExitName);

    hero.hidden = false;
    hero.dataset.activeKey = key.id || '';
    hero.dataset.activeRule = picked.rule;
    return { id: key.id, rule: picked.rule };
  }

  applyActiveHero();
  window.AvariTMA = {
    DEMO_NOW: DEMO_NOW,
    pickActiveKey: pickActiveKey,
    applyActiveHero: applyActiveHero
  };

  /* ---------- Server details sheet ---------- */
  document.addEventListener('click', function (e) {
    const trigger = e.target.closest('[data-server-trigger]');
    if (!trigger) return;
    const d = trigger.dataset;
    const set = function (id, val) { const el = $('#' + id); if (el) el.textContent = val || '—'; };
    set('tma-server-title', d.serverName || 'Сервер');
    const serverSub = $('#tma-server-sub');
    if (serverSub) {
      if (A && typeof A.countryText === 'function') A.countryText(serverSub, d.serverSub || '');
      else serverSub.textContent = d.serverSub || '';
    }
    set('tma-server-status-text', d.serverStatus || 'Статус');
    set('tma-server-role', d.serverRole || '—');
    set('tma-server-checked', d.serverChecked || '—');
    set('tma-server-capacity', d.serverCapacity || '—');
    set('tma-server-protocols', d.serverProtocols || '—');
    const serverSheetSection = $('#tma-server-sheet .sheet');
    if (serverSheetSection && d.serverName) applyServerArt(serverSheetSection, d.serverName);

    const badge = $('#tma-server-status');
    if (badge) {
      badge.className = 'badge ' + (keyTone[d.serverTone] || 'badge--neutral');
      badge.innerHTML = '<span class="badge__dot"></span><span id="tma-server-status-text"></span>';
      const txt = $('#tma-server-status-text');
      if (txt) txt.textContent = d.serverStatus || 'Статус';
    }
    const note = $('#tma-server-note');
    if (note) {
      const has = !!d.serverNote;
      if (A && typeof A.setCollapsible === 'function') A.setCollapsible(note, has, { gold: false });
      else note.hidden = !has;
      const txt = $('#tma-server-note-text');
      if (txt) txt.textContent = d.serverNote || '';
    }
  });

  /* ---------- Bottom tabbar: «Профиль» открывает шит и подсвечивается ---------- */
  const profileTab = $('[data-profile-tab]');
  function setTabbarActive(viewId) {
    $$('.tma-tabbar__item[data-go]').forEach(function (b) {
      const active = b.getAttribute('data-go') === viewId;
      b.classList.toggle('is-active', active);
      if (active) b.setAttribute('aria-current', 'page');
      else b.removeAttribute('aria-current');
    });
  }
  if (profileTab) {
    document.addEventListener('avari:sheet-open', function (e) {
      if (!e.target || e.target.id !== 'tma-profile-sheet') return;
      profileTab.classList.add('is-active');
      profileTab.setAttribute('aria-current', 'page');
      profileTab.setAttribute('aria-expanded', 'true');
      $$('.tma-tabbar__item[data-go]').forEach(function (b) {
        b.classList.remove('is-active');
        b.removeAttribute('aria-current');
      });
    });
    document.addEventListener('avari:sheet-close', function (e) {
      if (!e.target || e.target.id !== 'tma-profile-sheet') return;
      profileTab.classList.remove('is-active');
      profileTab.removeAttribute('aria-current');
      profileTab.setAttribute('aria-expanded', 'false');
      const activeView = document.querySelector('.tma-view:not([hidden])');
      setTabbarActive(activeView ? activeView.getAttribute('data-view') : 'keys');
    });
  }

  /* ---------- Pay sheet ---------- */
  const payForm = $('#tma-pay-form');
  if (payForm) {
    payForm.addEventListener('submit', function (e) {
      e.preventDefault();
      const amount = $('#tma-pay-amount');
      const note = $('#tma-pay-note');
      const value = amount ? Number(String(amount.value).replace(/[^\d.]/g, '')) : NaN;
      if (!value || value <= 0) {
        A.toast('Укажите сумму к оплате', 'alert');
        if (amount) amount.focus();
        return;
      }
      A.toast('Заявка на ' + value + ' ₮ отправлена на проверку');
      A.closeSheet('tma-pay-sheet');
      if (note) note.value = '';
    });
  }
})();
