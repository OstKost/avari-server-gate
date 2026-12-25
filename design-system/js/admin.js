/* Avari Admin — demo interactions (design prototype only) */
(function () {
  'use strict';
  const A = window.AvariUI;
  const $ = function (sel, root) { return (root || document).querySelector(sel); };
  const $$ = function (sel, root) { return Array.prototype.slice.call((root || document).querySelectorAll(sel)); };

  /* ---------- Requests: filters + search ---------- */
  const requestItems = $('[data-filter-items="ad-requests"]');
  const requestSearch = $('#ad-request-search');
  let activeRequestFilter = 'pending';

  function applyRequestFilters(animate) {
    if (!requestItems) return;
    const q = (requestSearch ? requestSearch.value : '').trim().toLowerCase();
    const visible = [];
    $$('[data-filter-item]', requestItems).forEach(function (item) {
      const tags = (item.getAttribute('data-filter-item') || '').split(/\s+/);
      const matchesTab = activeRequestFilter === 'all' || tags.indexOf(activeRequestFilter) >= 0;
      const hay = (item.getAttribute('data-search') || item.textContent || '').toLowerCase();
      const matchesSearch = !q || hay.indexOf(q) >= 0;
      const show = matchesTab && matchesSearch;
      if (show) visible.push(item);
      item.hidden = !show;
    });
    if (animate && A && typeof A.animateItemsIn === 'function') A.animateItemsIn(visible);
  }
  document.addEventListener('avari:filter', function (e) {
    if (!e.detail || e.detail.key !== 'ad-requests') return;
    const first = !!(e.detail && e.detail.initial);
    const changed = activeRequestFilter !== e.detail.value;
    activeRequestFilter = e.detail.value;
    if (first) applyRequestFilters(false);
    else if (changed) applyRequestFilters(true);
  });
  if (requestSearch) {
    let lastQuery = '';
    requestSearch.addEventListener('input', function () {
      const q = requestSearch.value.trim();
      if (q === lastQuery) return;
      lastQuery = q;
      applyRequestFilters(true);
    });
  }

  /* ---------- Approve sheet ---------- */
  document.addEventListener('click', function (e) {
    const trigger = e.target.closest('[data-approve-trigger]');
    if (!trigger) return;
    const d = trigger.dataset;
    const login = $('#approve-login');
    const sub = $('#approve-sub');
    const meta = $('#approve-meta');
    const note = $('#approve-note');
    const avatar = $('#approve-avatar');
    if (login) login.textContent = d.login || 'Пользователь';
    if (sub) sub.textContent = 'Заявка ' + (d.id || 'reg_0000') + ' · ' + (d.created || 'сегодня');
    if (meta) meta.textContent = d.meta || 'Регистрация из веб-кабинета';
    if (note) note.textContent = d.note || '—';
    if (avatar) avatar.textContent = (d.login || 'П').trim().charAt(0).toUpperCase();
    const role = $('#approve-role');
    if (role) {
      role.value = 'standard';
      if (A && typeof A.refreshDropdowns === 'function') A.refreshDropdowns($('#approve-sheet'));
    }
    const comment = $('#approve-comment');
    if (comment) comment.value = '';
    const err = $('#approve-error');
    if (err) err.hidden = true;
  });

  const approveForm = $('#ad-approve-form');
  if (approveForm) {
    approveForm.addEventListener('submit', function (e) {
      e.preventDefault();
      const login = $('#approve-login') ? $('#approve-login').textContent : 'Пользователь';
      const roleSel = $('#approve-role');
      const roleLabel = roleSel && roleSel.options[roleSel.selectedIndex] ? roleSel.options[roleSel.selectedIndex].textContent : 'Стандарт';
      A.toast('Заявка ' + login + ' одобрена · роль «' + roleLabel + '» · bootstrap запущен');
      A.closeSheet('approve-sheet');
    });
  }

  /* ---------- Reject sheet ---------- */
  document.addEventListener('click', function (e) {
    const trigger = e.target.closest('[data-reject-trigger]');
    if (!trigger) return;
    const d = trigger.dataset;
    const login = $('#reject-login');
    const sub = $('#reject-sub');
    if (login) login.textContent = d.login || 'Пользователь';
    if (sub) sub.textContent = 'Заявка ' + (d.id || 'reg_0000') + ' будет отклонена без запуска bootstrap.';
    const reason = $('#reject-reason');
    if (reason) { reason.value = ''; reason.removeAttribute('aria-invalid'); }
    const err = $('#reject-error');
    if (err) err.hidden = true;
  });

  const rejectForm = $('#ad-reject-form');
  if (rejectForm) {
    rejectForm.addEventListener('submit', function (e) {
      e.preventDefault();
      const reason = $('#reject-reason');
      const err = $('#reject-error');
      if (!reason || !reason.value.trim()) {
        if (reason) { reason.setAttribute('aria-invalid', 'true'); reason.focus(); }
        if (err) err.hidden = false;
        return;
      }
      const login = $('#reject-login') ? $('#reject-login').textContent : 'Пользователь';
      A.toast('Заявка ' + login + ' отклонена · причина отправлена пользователю', 'alert');
      A.closeSheet('reject-sheet');
    });
    const rejectReason = $('#reject-reason');
    if (rejectReason) {
      rejectReason.addEventListener('input', function () {
        if (rejectReason.value.trim()) {
          rejectReason.removeAttribute('aria-invalid');
          const err = $('#reject-error');
          if (err) err.hidden = true;
        }
      });
    }
  }

  /* ---------- Switch exit sheet ---------- */
  document.addEventListener('click', function (e) {
    const trigger = e.target.closest('[data-switch-trigger]');
    if (!trigger) return;
    const d = trigger.dataset;
    const title = $('#switch-sheet-title');
    const sub = $('#switch-sheet-sub');
    const from = $('#switch-from');
    const proto = $('#switch-protocol');
    const target = $('#switch-target');
    const reason = $('#switch-reason');
    if (title) title.textContent = 'Переключить Exit ' + (d.protocol || 'каскада') + '?';
    if (sub) sub.textContent = (d.cascade || 'Rivendell → Bree') + ' · ' + (d.affected || '14') + ' профилей зависят от активного Exit.';
    if (from) {
      if (A && typeof A.countryText === 'function') A.countryText(from, d.active || 'Bree · Нидерланды');
      else from.textContent = d.active || 'Bree · Нидерланды';
    }
    if (proto) proto.textContent = d.protocol || 'AmneziaWG';
    if (target && d.target) target.value = d.target;
    if (A && typeof A.refreshDropdowns === 'function') A.refreshDropdowns($('#switch-sheet'));
    const preview = $('#switch-to-preview');
    if (preview && target) {
      const text = target.options[target.selectedIndex].textContent.split(' — ')[0];
      if (A && typeof A.countryText === 'function') A.countryText(preview, text);
      else preview.textContent = text;
    }
    if (reason) reason.value = '';
    const err = $('#switch-error');
    if (err) err.hidden = true;
  });
  const switchTargetEl = $('#switch-target');
  if (switchTargetEl) {
    switchTargetEl.addEventListener('change', function () {
      const preview = $('#switch-to-preview');
      if (preview) {
        const text = switchTargetEl.options[switchTargetEl.selectedIndex].textContent.split(' — ')[0];
        if (A && typeof A.countryText === 'function') A.countryText(preview, text);
        else preview.textContent = text;
      }
    });
  }

  const switchForm = $('#ad-switch-form');
  if (switchForm) {
    switchForm.addEventListener('submit', function (e) {
      e.preventDefault();
      const target = $('#switch-target');
      const label = target && target.options[target.selectedIndex] ? target.options[target.selectedIndex].textContent : 'резервный Exit';
      A.toast('Операция op_7f3a создана: переключение Exit на ' + label);
      A.closeSheet('switch-sheet');
    });
  }

  /* ---------- Refresh demo ---------- */
  function nowTime() {
    const d = new Date();
    const p = function (n) { return String(n).padStart(2, '0'); };
    return p(d.getHours()) + ':' + p(d.getMinutes()) + ':' + p(d.getSeconds());
  }
  document.addEventListener('click', function (e) {
    const btn = e.target.closest('[data-refresh-demo]');
    if (!btn) return;
    const time = nowTime();
    const sync = $('[data-sync-time]');
    if (sync) sync.textContent = time;
    const icon = btn.querySelector('.icon');
    if (icon) {
      icon.classList.add('spin');
      setTimeout(function () { icon.classList.remove('spin'); }, 750);
    }
    A.toast('Мониторинг обновлён · ' + time + ' · Collector отвечает');
  });

  /* ---------- API node select ---------- */
  const apiSelect = $('#ad-api-select');
  if (apiSelect) {
    apiSelect.addEventListener('change', function () {
      const label = apiSelect.options[apiSelect.selectedIndex].textContent;
      A.toast('Активный API-узел: ' + label + ' · сессия сохранена', 'server');
      const status = $('[data-api-status]');
      if (status) status.textContent = 'связь стабильна';
    });
  }

  /* ---------- Command palette hint (Cmd/Ctrl+K) ---------- */
  document.addEventListener('keydown', function (e) {
    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
      e.preventDefault();
      A.toast('Палитра команд появится в следующей итерации прототипа', 'search');
    }
  });
})();
