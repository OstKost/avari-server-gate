/* Avari LK — demo interactions (design prototype only) */
(function () {
  'use strict';
  const A = window.AvariUI;
  const N = window.AvariProfileNames;
  const $ = function (sel, root) { return (root || document).querySelector(sel); };
  const $$ = function (sel, root) { return Array.prototype.slice.call((root || document).querySelectorAll(sel)); };

  /* ---------- Новый ключ в ленте: золотой акцент при добавлении ---------- */
  const LK_DEVICE_LABELS = { phone: 'Телефон', laptop: 'Ноутбук', pc: 'Компьютер', tablet: 'Планшет', router: 'Роутер', tv: 'Телевизор' };
  const LK_DEVICE_ICONS = { phone: 'phone', laptop: 'laptop', pc: 'hard-drive', tablet: 'tablet', router: 'router', tv: 'tv' };
  const LK_SERVER_CODES = { angmar: 'NL', bree: 'NL', rivendell: 'RU', narsil: 'US', isengard: 'FI' };
  let createdKeySeq = 0;

  function setMetaItemText(item, text, countryCode) {
    if (!item) return;
    const icon = item.querySelector('svg.icon');
    item.textContent = '';
    if (countryCode && A && typeof A.createCountryFlag === 'function') item.appendChild(A.createCountryFlag(countryCode, 'xs'));
    else if (icon) item.appendChild(icon);
    item.appendChild(document.createTextNode(text));
  }

  function addCreatedKeyCard(parts, name, title) {
    const container = $('[data-filter-items="lk-keys"]');
    if (!container || !N) return null;
    const template = container.querySelector('.lk-key-card[data-filter-item="pending"]') || container.querySelector('.lk-key-card');
    if (!template) return null;
    const card = template.cloneNode(true);
    const server = N.SERVERS[parts.server] || N.SERVERS[N.DEFAULTS.server];
    const proto = N.PROTOCOLS[parts.protocol] || N.PROTOCOLS.hy2;
    const isCascade = parts.route === 'cascade';
    const routeRu = isCascade ? 'Каскад' : 'Прямой';
    const code = LK_SERVER_CODES[server.value] || 'NL';
    const seq = ++createdKeySeq;
    const id = 'created-' + seq;
    const label = LK_DEVICE_LABELS[parts.device] || 'Устройство';
    const file = name + '.conf';
    const uri = (proto.short === 'AWG' ? 'vpn://awg/' : 'vpn://' + proto.short.toLowerCase() + '/') + 'EXAMPLE_ONLY_' + id + '_demo_payload';
    const values = {
      'key-name': name,
      'key-title': title || name,
      'key-label': label,
      'key-status': 'Настраивается',
      'key-tone': 'info',
      'key-protocol': proto.label,
      'key-route': routeRu + ' · ' + server.name,
      'key-country': server.country,
      'key-traffic': '0 Б',
      'key-activity': 'создан только что',
      'key-entry': isCascade ? 'Rivendell · RU' : '—',
      'key-exit': server.name + ' · ' + code,
      'key-uri': uri,
      'key-file': file,
      'key-can-connect': '0',
      'key-note': 'Профиль создаётся на узле ' + server.name + '. Статус обновится автоматически, обычно это занимает до минуты.'
    };

    card.setAttribute('data-filter-item', 'pending');
    card.setAttribute('data-server-art', server.value);
    card.style.setProperty('--server-art', "url('../assets/nodes/" + server.value + ".webp')");
    Object.keys(values).forEach(function (k) { card.setAttribute('data-' + k, values[k]); });
    card.removeAttribute('data-created');
    const detailsBtn = card.querySelector('[data-details-trigger]');
    if (detailsBtn) {
      Object.keys(values).forEach(function (k) { detailsBtn.setAttribute('data-' + k, values[k]); });
      detailsBtn.setAttribute('data-key-name', name);
    }

    const nameEl = card.querySelector('.lk-key-card__name');
    if (nameEl) nameEl.textContent = title || name;
    const autoEl = card.querySelector('.lk-key-card__auto');
    if (autoEl) { autoEl.textContent = name; autoEl.setAttribute('title', name); }
    const chips = card.querySelectorAll('.lk-key-card__meta .chip');
    if (chips[0]) chips[0].textContent = proto.short;
    if (chips[1]) chips[1].textContent = routeRu;
    const metaItems = card.querySelectorAll('.lk-key-card__meta-item');
    setMetaItemText(metaItems[0], server.name);
    setMetaItemText(metaItems[1], server.country, code);
    setMetaItemText(metaItems[2], 'создан только что');
    const keyIcon = card.querySelector('.lk-key-card__icon .icon');
    if (keyIcon && A && typeof A.setIcon === 'function') A.setIcon(keyIcon, LK_DEVICE_ICONS[parts.device] || 'phone');

    container.insertBefore(card, container.firstChild);
    if (A && typeof A.refreshIcons === 'function') A.refreshIcons(card, true);

    const group = $('[data-filter-group="lk-keys"]');
    ['all', 'pending'].forEach(function (filter) {
      const countEl = group && group.querySelector('[data-filter="' + filter + '"] .tab__count');
      if (countEl) countEl.textContent = String((Number(countEl.textContent) || 0) + 1);
    });
    const headlineCount = $('#lk-keys-list-title .count');
    if (headlineCount) headlineCount.textContent = String((Number(headlineCount.textContent) || 0) + 1);

    if (A && typeof A.applyFilter === 'function') A.applyFilter(group, { silent: true });
    if (!card.hidden && A && typeof A.revealAdded === 'function') {
      setTimeout(function () { if (!card.hidden) A.revealAdded(card); }, 240);
    }
    return card;
  }

  /* ---------- Profile name generator ---------- */
  const form = $('#lk-create-form');
  const routeGroup = $('[data-segmented="route"]', form);
  const serverSel = $('#lk-key-server');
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
  const protocolSel = $('#lk-key-protocol');
  const deviceSel = $('#lk-key-device');
  const titleInput = $('#lk-key-title');
  const titleError = $('#lk-key-title-error');
  const nameInput = $('#lk-key-name');
  const nameError = $('#lk-key-name-error');
  const nameWarning = $('#lk-name-warning');
  const nameWarningText = $('#lk-name-warning-text');
  const nameSuggest = $('#lk-name-suggest');
  const quickTitle = $('#lk-quick-title');
  const quickCreate = $('[data-quick-create]');

  function currentRoute() {
    const active = routeGroup ? routeGroup.querySelector('.segmented__item.is-active') : null;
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
    if (quickTitle) quickTitle.value = '';
    syncProtocolOptions('hy2');
    syncServerChoiceUI();
    const directBtn = routeGroup && routeGroup.querySelector('[data-value="direct"]');
    if (directBtn) directBtn.click();
    setNameFromBase();
  }

  if (quickTitle && quickCreate) {
    quickCreate.addEventListener('click', function () {
      const value = quickTitle.value.trim();
      if (value && titleInput) {
        titleInput.value = value;
        titleInput.removeAttribute('aria-invalid');
        if (titleError) titleError.hidden = true;
      }
    });
    quickTitle.addEventListener('keydown', function (e) {
      if (e.key === 'Enter') {
        e.preventDefault();
        quickCreate.click();
      }
    });
  }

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
      addCreatedKeyCard(parts, name, title);
      A.toast('Ключ «' + title + '» создаётся · ' + name + (duplicate ? ' · дубль имени' : ''));
      A.closeSheet('create-sheet');
      resetCreateForm();
    });
  }

  /* ---------- Filter counter ---------- */
  document.addEventListener('avari:filter', function (e) {
    if (!e.detail || e.detail.key !== 'lk-keys') return;
    const container = $('[data-filter-items="lk-keys"]');
    const total = $('.lk-keys-bar__total');
    if (!container || !total) return;
    const n = $$('[data-filter-item]', container).filter(function (el) { return !el.hidden; }).length;
    let word = 'конфигураций';
    const mod10 = n % 10, mod100 = n % 100;
    if (mod10 === 1 && mod100 !== 11) word = 'конфигурация';
    else if (mod10 >= 2 && mod10 <= 4 && (mod100 < 12 || mod100 > 14)) word = 'конфигурации';
    total.textContent = n + ' ' + word;
  });

  /* ---------- Config sheet ---------- */
  document.addEventListener('click', function (e) {
    const trigger = e.target.closest('[data-config-trigger]');
    if (!trigger) return;
    const d = trigger.dataset;
    const title = $('#config-sheet-title');
    const sheetSub = $('#config-sheet-sub');
    const name = $('#config-title');
    const label = $('#config-label');
    const uri = $('#config-uri');
    const proto = $('#config-protocol');
    const route = $('#config-route');
    const entry = $('#config-entry');
    const exit = $('#config-exit');
    const download = $('[data-download-config]');
    if (title) title.textContent = d.configTitle || d.configLabel || d.configKey || 'Ключ';
    if (sheetSub) sheetSub.textContent = d.configKey || '';
    if (name) name.textContent = d.configTitle || d.configLabel || d.configKey || 'Ключ';
    if (label) label.textContent = d.configKey || '';
    if (uri) uri.textContent = d.configUri || 'vpn://awg/EXAMPLE_ONLY_demo_payload';
    if (proto) proto.textContent = d.configProtocol || 'AmneziaWG';
    if (route) route.textContent = d.configRoute || 'Прямой';
    if (entry) {
      if (A && typeof A.countryText === 'function') A.countryText(entry, d.configEntry || '—');
      else entry.textContent = d.configEntry || '—';
    }
    if (exit) {
      if (A && typeof A.countryText === 'function') A.countryText(exit, d.configExit || '—');
      else exit.textContent = d.configExit || '—';
    }
    if (download) {
      const profile = d.configKey || 'Профиль';
      download.setAttribute('data-download-config', profile);
      download.setAttribute('data-config-file', d.configFile || (profile + '.conf'));
    }
  });

  // Actual demo download (fictitious payload only)
  document.addEventListener('click', function (e) {
    const btn = e.target.closest('[data-download-config]');
    if (!btn) return;
    e.preventDefault();
    const name = btn.getAttribute('data-download-config') || 'Профиль';
    const fileName = btn.getAttribute('data-config-file') || (name + '.conf');
    const body = [
      '# Avari.Gate — демонстрационный файл (EXAMPLE_ONLY, не реальный секрет)',
      '# Профиль: ' + name,
      '[Interface]',
      'PrivateKey = EXAMPLE_ONLY_PRIVATE_KEY_NOT_REAL',
      'Address = 10.66.0.2/32',
      'DNS = 1.1.1.1',
      '',
      '[Peer]',
      'PublicKey = EXAMPLE_ONLY_PUBLIC_KEY_NOT_REAL',
      'Endpoint = bree.example.invalid:51820',
      'AllowedIPs = 0.0.0.0/0, ::/0',
      ''
    ].join('\n');
    try {
      const blob = new Blob([body], { type: 'text/plain;charset=utf-8' });
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = fileName;
      document.body.appendChild(a);
      a.click();
      a.remove();
      setTimeout(function () { URL.revokeObjectURL(url); }, 1000);
      A.toast('Файл ' + fileName + ' подготовлен');
    } catch (err) {
      A.toast('Файл конфигурации подготовлен', 'download');
    }
  });

  /* ---------- Details sheet ---------- */
  const detailsTone = {
    success: 'badge--success',
    info: 'badge--info',
    warning: 'badge--warning',
    danger: 'badge--danger',
    neutral: 'badge--neutral'
  };

  document.addEventListener('click', function (e) {
    const trigger = e.target.closest('[data-details-trigger]');
    if (!trigger) return;
    const d = trigger.dataset;
    const setText = function (id, val) { const el = $('#' + id); if (el) el.textContent = val || '—'; };
    setText('details-title', d.keyTitle || d.keyLabel || d.keyName || 'Ключ');
    setText('details-auto', d.keyName || '');
    setText('details-status-text', d.keyStatus || 'Статус');
    setText('details-protocol', d.keyProtocol || 'AmneziaWG');
    setText('details-route', d.keyRoute || '—');
    const countryEl = $('#details-country');
    if (countryEl) {
      if (A && typeof A.countryText === 'function') A.countryText(countryEl, d.keyCountry || '—');
      else countryEl.textContent = d.keyCountry || '—';
    }
    setText('details-traffic', d.keyTraffic || '—');
    setText('details-activity', d.keyActivity || '—');
    setText('details-note', d.keyNote || 'Секрет не хранится в браузере.');

    const badge = $('#details-status');
    if (badge) {
      badge.className = 'badge ' + (detailsTone[d.keyTone] || 'badge--neutral');
      badge.innerHTML = '<span class="badge__dot"></span><span id="details-status-text"></span>';
      const txt = $('#details-status-text');
      if (txt) txt.textContent = d.keyStatus || 'Статус';
    }

    const connect = $('#details-connect');
    if (connect) {
      const can = d.keyCanConnect === '1';
      connect.hidden = !can;
      if (can) {
        connect.setAttribute('data-config-key', d.keyName || '');
        connect.setAttribute('data-config-title', d.keyTitle || d.keyLabel || d.keyName || '');
        connect.setAttribute('data-config-label', d.keyLabel || '');
        connect.setAttribute('data-config-protocol', d.keyProtocol || 'AmneziaWG');
        connect.setAttribute('data-config-route', d.keyRoute || '');
        connect.setAttribute('data-config-entry', d.keyEntry || '');
        connect.setAttribute('data-config-exit', d.keyExit || '');
        connect.setAttribute('data-config-uri', d.keyUri || 'vpn://awg/EXAMPLE_ONLY_demo_payload');
        connect.setAttribute('data-config-file', d.keyFile || ((d.keyName || 'avari-profile') + '.conf'));
      }
    }
  });

  /* ---------- Pay sheet ---------- */
  const payForm = $('#lk-pay-form');
  if (payForm) {
    payForm.addEventListener('submit', function (e) {
      e.preventDefault();
      const amount = $('#lk-pay-amount');
      const note = $('#lk-pay-note');
      const value = amount ? Number(String(amount.value).replace(/[^\d.]/g, '')) : NaN;
      if (!value || value <= 0) {
        A.toast('Укажите сумму к оплате', 'alert');
        if (amount) amount.focus();
        return;
      }
      A.toast('Заявка на ' + value + ' ₮ отправлена на проверку');
      A.closeSheet('pay-sheet');
      if (note) note.value = '';
    });
  }

  /* ---------- Demo: form/button micro feedback ---------- */
  document.addEventListener('submit', function (e) {
    if (e.target && e.target.id === 'lk-display-name-form') {
      e.preventDefault();
      A.toast('Отображаемое имя сохранено');
    }
  });
})();
