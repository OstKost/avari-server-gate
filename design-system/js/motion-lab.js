/* Avari Design System — Motion Lab (демо-стенд вариантов анимаций) */
(function () {
  'use strict';

  const EASE = {
    standard: 'cubic-bezier(0.22, 1, 0.36, 1)',
    in: 'cubic-bezier(0.4, 0, 1, 1)',
    out: 'cubic-bezier(0, 0, 0.2, 1)',
    spring: 'cubic-bezier(0.34, 1.56, 0.64, 1)'
  };

  let factor = 1;
  let reduced = false;

  function dur(ms) { return reduced ? 1 : Math.max(1, Math.round(ms * factor)); }
  function dly(ms) { return reduced ? 0 : Math.round(ms * factor); }

  function safeCancel(anim) {
    try { anim.cancel(); } catch (e) {}
  }

  function finish(anim) {
    return anim.finished.catch(function () {}).then(function () { safeCancel(anim); });
  }

  /* ======================================================================
     1. PAGE TRANSITIONS — мини-приложение с тремя экранами
     ====================================================================== */

  const MINI_SCREENS = [
    function keysScreen() {
      return '' +
        '<div class="ml-screen" data-screen="0">' +
          '<div class="ml-mini-head" data-block>' +
            '<div><div class="ml-mini-title">Ключи</div><div class="ml-mini-sub">4 профиля · 2 активных</div></div>' +
            '<span class="ml-mini-chip ml-mini-chip--gold">Стандарт</span>' +
          '</div>' +
          '<div class="ml-mini-hero" data-block>' +
            '<div class="ml-mini-chips"><span class="ml-mini-chip ml-mini-chip--gold">AmneziaWG</span><span class="ml-mini-chip">Каскад</span></div>' +
            '<strong>Ноутбук</strong>' +
            '<p>Rivendell → Bree · 14,2 ГБ за месяц</p>' +
          '</div>' +
          '<div class="ml-mini-list">' +
            '<div class="ml-mini-item" data-block><span class="ml-mini-item__icon"><svg class="icon"><use href="#i-laptop"></use></svg></span><span class="ml-mini-item__text"><strong>Ноутбук</strong><span>Rivendell-RU-AWG-Cascade-Laptop</span></span><span class="ml-mini-dot"></span></div>' +
            '<div class="ml-mini-item" data-block><span class="ml-mini-item__icon"><svg class="icon"><use href="#i-hard-drive"></use></svg></span><span class="ml-mini-item__text"><strong>Домашний ПК</strong><span>Bree-NL-AWG-Direct-PC</span></span><span class="ml-mini-dot"></span></div>' +
            '<div class="ml-mini-item" data-block><span class="ml-mini-item__icon"><svg class="icon"><use href="#i-phone"></use></svg></span><span class="ml-mini-item__text"><strong>Телефон</strong><span>Angmar-NL-Hy2-Direct-Phone</span></span><span class="ml-mini-dot ml-mini-dot--info"></span></div>' +
          '</div>' +
        '</div>';
    },
    function archScreen() {
      return '' +
        '<div class="ml-screen" data-screen="1">' +
          '<div class="ml-mini-head" data-block>' +
            '<div><div class="ml-mini-title">Архитектура</div><div class="ml-mini-sub">5 серверов · 3 доступны</div></div>' +
            '<span class="ml-mini-chip">14:32</span>' +
          '</div>' +
          '<div class="ml-mini-kpis">' +
            '<div class="ml-mini-kpi" data-block><strong>3 / 5</strong><small>Узлы онлайн</small></div>' +
            '<div class="ml-mini-kpi" data-block><strong>2 / 3</strong><small>Активные Exit</small></div>' +
            '<div class="ml-mini-kpi" data-block><strong class="warning">1</strong><small>Проверка</small></div>' +
          '</div>' +
          '<div class="ml-mini-list">' +
            '<div class="ml-mini-item" data-block><span class="ml-mini-item__icon"><svg class="icon"><use href="#i-server"></use></svg></span><span class="ml-mini-item__text"><strong>Rivendell · Россия</strong><span>Entry и Direct · AWG, Hy2</span></span><span class="ml-mini-dot"></span></div>' +
            '<div class="ml-mini-item" data-block><span class="ml-mini-item__icon"><svg class="icon"><use href="#i-server"></use></svg></span><span class="ml-mini-item__text"><strong>Bree · Нидерланды</strong><span>Exit и Direct · активный Exit</span></span><span class="ml-mini-dot"></span></div>' +
            '<div class="ml-mini-item" data-block><span class="ml-mini-item__icon"><svg class="icon"><use href="#i-alert"></use></svg></span><span class="ml-mini-item__text"><strong>Isengard · Финляндия</strong><span>недоступен с 14:28</span></span><span class="ml-mini-dot" style="background:var(--color-status-danger)"></span></div>' +
          '</div>' +
        '</div>';
    },
    function payScreen() {
      return '' +
        '<div class="ml-screen" data-screen="2">' +
          '<div class="ml-mini-head" data-block>' +
            '<div><div class="ml-mini-title">Оплата</div><div class="ml-mini-sub">Взнос за январь · Стандарт</div></div>' +
            '<span class="ml-mini-chip ml-mini-chip--gold">К оплате</span>' +
          '</div>' +
          '<div class="ml-mini-pay" data-block>' +
            '<div class="ml-mini-chips"><span class="ml-mini-chip">до 1 февраля 2027</span></div>' +
            '<div class="ml-mini-amount"><span class="gold-text">320</span><span>₮</span></div>' +
            '<div class="ml-mini-meter-row"><div class="ml-mini-meter-row__head"><span>Профили · 37,5%</span><span>120 ₮</span></div><div class="meter"><span class="meter__fill" style="width:38%"></span></div></div>' +
            '<div class="ml-mini-meter-row"><div class="ml-mini-meter-row__head"><span>Серверы · 37,5%</span><span>120 ₮</span></div><div class="meter meter--teal"><span class="meter__fill" style="width:38%"></span></div></div>' +
            '<div class="ml-mini-meter-row"><div class="ml-mini-meter-row__head"><span>Трафик · 25%</span><span>80 ₮</span></div><div class="meter meter--success"><span class="meter__fill" style="width:25%"></span></div></div>' +
          '</div>' +
          '<div class="ml-mini-list">' +
            '<div class="ml-mini-item" data-block><span class="ml-mini-item__icon"><svg class="icon"><use href="#i-clock"></use></svg></span><span class="ml-mini-item__text"><strong>Январский взнос · СБП</strong><span>12 января 2027 · на проверке</span></span><span class="ml-mini-chip ml-mini-chip--gold">320 ₮</span></div>' +
            '<div class="ml-mini-item" data-block><span class="ml-mini-item__icon"><svg class="icon"><use href="#i-check"></use></svg></span><span class="ml-mini-item__text"><strong>Декабрьский взнос · СБП</strong><span>5 декабря 2026 · подтверждён</span></span><span class="ml-mini-chip">300 ₮</span></div>' +
          '</div>' +
        '</div>';
    }
  ];

  function buildPageDemo(card) {
    const variant = card.getAttribute('data-page-demo');
    const stage = card.querySelector('[data-page-stage]');
    if (!stage) return;
    const labels = ['Ключи', 'Архитектура', 'Оплата'];

    stage.innerHTML = '' +
      '<div class="ml-stage__bar">' +
        '<span class="ml-stage__brand"><img src="assets/avari-mark.svg" alt=""><span>Avari<span class="brand__accent">.Gate</span></span></span>' +
        '<div class="ml-stage__tabs" role="tablist" aria-label="Экраны мини-приложения">' +
          labels.map(function (label, i) {
            return '<button class="ml-stage__tab' + (i === 0 ? ' is-active' : '') + '" type="button" role="tab" aria-selected="' + (i === 0 ? 'true' : 'false') + '" data-tab="' + i + '">' + label + '</button>';
          }).join('') +
        '</div>' +
      '</div>' +
      '<div class="ml-stage__viewport">' + MINI_SCREENS.map(function (fn) { return fn(); }).join('') + '</div>';

    const viewport = stage.querySelector('.ml-stage__viewport');
    const screens = Array.prototype.slice.call(stage.querySelectorAll('.ml-screen'));
    const tabs = Array.prototype.slice.call(stage.querySelectorAll('[data-tab]'));
    let current = 0;
    let busy = false;

    screens.forEach(function (screen, i) { screen.hidden = i !== 0; });

    function setTabs(index) {
      tabs.forEach(function (tab) {
        const active = Number(tab.getAttribute('data-tab')) === index;
        tab.classList.toggle('is-active', active);
        tab.setAttribute('aria-selected', active ? 'true' : 'false');
      });
    }

    async function go(next) {
      if (busy || next === current) return;
      busy = true;
      const from = current;
      const oldEl = screens[from];
      const newEl = screens[next];
      const dir = next > from ? 1 : -1;
      current = next;
      setTabs(next);

      // cancel any stray animations from a previous interrupted run
      viewport.querySelectorAll('*').forEach(function (el) {
        el.getAnimations().forEach(safeCancel);
      });

      if (variant === 'calm') {
        if (!reduced) {
          const out = oldEl.animate([
            { opacity: 1, transform: 'translateY(0)' },
            { opacity: 0, transform: 'translateY(-4px)' }
          ], { duration: dur(140), easing: EASE.in, fill: 'both' });
          await finish(out);
        }
        oldEl.hidden = true;
        newEl.hidden = false;
        if (!reduced) {
          const inn = newEl.animate([
            { opacity: 0, transform: 'translateY(8px)' },
            { opacity: 1, transform: 'translateY(0)' }
          ], { duration: dur(320), easing: EASE.standard, fill: 'both' });
          await finish(inn);
        }
      } else if (variant === 'direction') {
        newEl.hidden = false;
        if (!reduced) {
          const out = oldEl.animate([
            { opacity: 1, transform: 'translateX(0)' },
            { opacity: 0, transform: 'translateX(' + (-18 * dir) + 'px)' }
          ], { duration: dur(170), easing: EASE.in, fill: 'both' });
          const inn = newEl.animate([
            { opacity: 0, transform: 'translateX(' + (22 * dir) + 'px)' },
            { opacity: 1, transform: 'translateX(0)' }
          ], { duration: dur(340), easing: EASE.standard, fill: 'both' });
          await out.finished.catch(function () {});
          oldEl.hidden = true;
          safeCancel(out);
          await inn.finished.catch(function () {});
          safeCancel(inn);
        } else {
          oldEl.hidden = true;
        }
      } else if (variant === 'curtain') {
        newEl.hidden = false;
        if (!reduced) {
          const out = oldEl.animate([
            { opacity: 1, filter: 'blur(0px)', transform: 'scale(1)' },
            { opacity: 0, filter: 'blur(6px)', transform: 'scale(0.985)' }
          ], { duration: dur(190), easing: EASE.in, fill: 'both' });
          const inn = newEl.animate([
            { opacity: 0, filter: 'blur(6px)', transform: 'translateY(10px)' },
            { opacity: 1, filter: 'blur(0px)', transform: 'translateY(0)' }
          ], { duration: dur(460), easing: EASE.standard, fill: 'both' });
          await out.finished.catch(function () {});
          oldEl.hidden = true;
          safeCancel(out);
          await inn.finished.catch(function () {});
          safeCancel(inn);
        } else {
          oldEl.hidden = true;
        }
      } else if (variant === 'instant') {
        oldEl.hidden = true;
        newEl.hidden = false;
        const blocks = Array.prototype.slice.call(newEl.querySelectorAll('[data-block]'));
        if (!reduced) {
          const anims = blocks.map(function (block, i) {
            return block.animate([
              { opacity: 0, transform: 'translateY(8px)' },
              { opacity: 1, transform: 'translateY(0)' }
            ], { duration: dur(280), delay: dly(Math.min(i, 6) * 35), easing: EASE.standard, fill: 'both' });
          });
          await Promise.all(anims.map(function (a) { return a.finished.catch(function () {}); }));
          anims.forEach(safeCancel);
        }
      }

      busy = false;
    }

    tabs.forEach(function (tab) {
      tab.addEventListener('click', function () {
        go(Number(tab.getAttribute('data-tab')));
      });
    });
    const replay = card.querySelector('[data-page-replay]');
    if (replay) {
      replay.addEventListener('click', function () {
        go((current + 1) % screens.length);
      });
    }
  }

  /* ======================================================================
     2. LISTS — поэлементное появление
     ====================================================================== */

  const LIST_ITEMS = [
    { icon: 'laptop', title: 'Ноутбук', sub: 'Rivendell-RU-AWG-Cascade-Laptop', status: 'Работает', tone: 'ok', beacon: 'green', group: 0 },
    { icon: 'hard-drive', title: 'Домашний ПК', sub: 'Bree-NL-AWG-Direct-PC', status: 'Работает', tone: 'ok', beacon: 'green', group: 0 },
    { icon: 'phone', title: 'Телефон', sub: 'Angmar-NL-Hy2-Direct-Phone', status: 'Настраивается', tone: 'info', beacon: 'amber', group: 0 },
    { icon: 'tablet', title: 'Старый планшет', sub: 'Isengard-FI-Hy2-Direct-Tablet', status: 'Отключён', tone: 'muted', beacon: 'red', group: 1 },
    { icon: 'key', title: 'Резервный ключ', sub: 'Narsil-AWG-Direct-Router', status: 'Архив', tone: 'muted', beacon: 'muted', group: 1 },
    { icon: 'globe', title: 'Гостевой профиль', sub: 'guest-awg-direct-bree', status: 'Отключён', tone: 'muted', beacon: 'red', group: 1 },
    { icon: 'file', title: 'Тестовый ключ', sub: 'Angmar-Mieru-Direct-Phone', status: 'Архив', tone: 'muted', beacon: 'muted', group: 1 }
  ];

  function listItemHtml(item, index, grouped) {
    return '' +
      '<div class="ml-list-item" data-anim-node data-group="' + (grouped ? item.group : 0) + '" data-kind="item" data-index="' + index + '">' +
        '<span class="ml-list-item__icon" aria-hidden="true"><svg class="icon"><use href="#i-' + item.icon + '"></use></svg></span>' +
        '<span class="ml-list-item__main"><strong>' + item.title + '</strong><span>' + item.sub + '</span></span>' +
        '<span class="ml-list-item__status ml-list-item__status--' + item.tone + '"><span class="beacon beacon--' + item.beacon + '"></span>' + item.status + '</span>' +
      '</div>';
  }

  function buildListDemo(card) {
    const variant = card.getAttribute('data-list-demo');
    const stage = card.querySelector('[data-list-demo-stage]');
    if (!stage) return;
    const grouped = variant === 'grouped';

    if (grouped) {
      const g0 = LIST_ITEMS.filter(function (it) { return it.group === 0; });
      const g1 = LIST_ITEMS.filter(function (it) { return it.group === 1; });
      stage.innerHTML =
        '<div class="ml-list-group-label" data-anim-node data-kind="label" data-group="0">Активные и настройка</div>' +
        g0.map(function (it, i) { return listItemHtml(it, i, true); }).join('') +
        '<div class="ml-list-group-label" data-anim-node data-kind="label" data-group="1">Архив</div>' +
        g1.map(function (it, i) { return listItemHtml(it, i, true); }).join('');
    } else {
      stage.innerHTML = LIST_ITEMS.map(function (it, i) { return listItemHtml(it, i, false); }).join('');
    }

    const nodes = Array.prototype.slice.call(stage.querySelectorAll('[data-anim-node]'));

    function play() {
      stage.querySelectorAll('*').forEach(function (el) {
        el.getAnimations().forEach(safeCancel);
      });
      if (reduced) return;

      const anims = nodes.map(function (node) {
        const group = Number(node.getAttribute('data-group') || 0);
        const kind = node.getAttribute('data-kind') || 'item';
        const index = Number(node.getAttribute('data-index') || 0);
        let delay = 0;
        let frames;
        let timing;

        if (variant === 'soft') {
          delay = Math.min(index, 8) * 28;
          frames = [
            { opacity: 0, transform: 'translateY(8px)' },
            { opacity: 1, transform: 'translateY(0)' }
          ];
          timing = { duration: 320, easing: EASE.standard };
        } else if (variant === 'dense') {
          delay = Math.min(index, 7) * 15;
          frames = [
            { opacity: 0, transform: 'translateY(4px)' },
            { opacity: 1, transform: 'translateY(0)' }
          ];
          timing = { duration: 180, easing: EASE.out };
        } else if (variant === 'spring') {
          delay = index * 36;
          frames = [
            { opacity: 0, transform: 'translateY(12px) scale(0.985)' },
            { opacity: 1, transform: 'translateY(0) scale(1)' }
          ];
          timing = { duration: 400, easing: EASE.spring };
        } else {
          // grouped
          if (kind === 'label') {
            delay = group === 0 ? 0 : 230;
          } else {
            delay = group === 0 ? 70 + index * 24 : 290 + index * 24;
          }
          frames = [
            { opacity: 0, transform: 'translateY(8px)' },
            { opacity: 1, transform: 'translateY(0)' }
          ];
          timing = { duration: 300, easing: EASE.standard };
        }

        const a = node.animate(frames, {
          duration: dur(timing.duration),
          delay: dly(delay),
          easing: timing.easing,
          fill: 'both'
        });
        return a.finished.catch(function () {}).then(function () { safeCancel(a); });
      });
      Promise.all(anims);
    }

    const replay = card.querySelector('[data-list-replay]');
    if (replay) replay.addEventListener('click', play);

    // авто-проигрывание при первом появлении карточки в зоне видимости
    if ('IntersectionObserver' in window) {
      const io = new IntersectionObserver(function (entries) {
        entries.forEach(function (entry) {
          if (entry.isIntersecting) {
            io.unobserve(entry.target);
            setTimeout(play, 140);
          }
        });
      }, { threshold: 0.35 });
      io.observe(card);
    }
  }

  /* ======================================================================
     3. ELEMENTS — появление и исчезновение
     ====================================================================== */

  function buildElementDemo(card) {
    const variant = card.getAttribute('data-el-demo');
    const dynamic = card.querySelector('[data-el-dynamic]');
    const btn = card.querySelector('[data-el-toggle]');
    if (!dynamic || !btn) return;
    const label = btn.querySelector('span');
    let visible = true;
    let busy = false;

    if (variant === 'collapse') dynamic.style.overflow = 'hidden';

    async function setVisible(next) {
      if (busy || next === visible) return;
      busy = true;
      btn.disabled = true;
      dynamic.getAnimations().forEach(safeCancel);

      if (!next) {
        // EXIT
        if (variant === 'collapse') {
          const h = dynamic.scrollHeight;
          if (!reduced) {
            const a = dynamic.animate([
              { height: h + 'px', opacity: 1 },
              { height: '0px', opacity: 0 }
            ], { duration: dur(220), easing: EASE.in, fill: 'both' });
            await finish(a);
          }
          dynamic.style.height = '';
          dynamic.hidden = true;
        } else {
          const frames = variant === 'scale'
            ? [{ opacity: 1, transform: 'scale(1)' }, { opacity: 0, transform: 'scale(0.98)' }]
            : [{ opacity: 1, transform: 'translateY(0)' }, { opacity: 0, transform: 'translateY(-4px)' }];
          if (!reduced) {
            const a = dynamic.animate(frames, { duration: dur(140), easing: EASE.in, fill: 'both' });
            await finish(a);
          }
          dynamic.hidden = true;
        }
        visible = false;
      } else {
        // ENTER
        dynamic.hidden = false;
        if (variant === 'lift') {
          if (!reduced) {
            const a = dynamic.animate([
              { opacity: 0, transform: 'translateY(10px)' },
              { opacity: 1, transform: 'translateY(0)' }
            ], { duration: dur(320), easing: EASE.standard, fill: 'both' });
            await finish(a);
          }
        } else if (variant === 'scale') {
          if (!reduced) {
            const a = dynamic.animate([
              { opacity: 0, transform: 'scale(0.98)' },
              { opacity: 1, transform: 'scale(1)' }
            ], { duration: dur(280), easing: EASE.standard, fill: 'both' });
            await finish(a);
          }
        } else if (variant === 'collapse') {
          if (!reduced) {
            const h = dynamic.scrollHeight;
            dynamic.style.height = '0px';
            dynamic.style.opacity = '0';
            const a = dynamic.animate([
              { height: '0px', opacity: 0 },
              { height: h + 'px', opacity: 1 }
            ], { duration: dur(320), easing: EASE.standard, fill: 'both' });
            await finish(a);
            dynamic.style.height = '';
            dynamic.style.opacity = '';
          }
        } else if (variant === 'flash') {
          if (!reduced) {
            const cardEl = dynamic.querySelector('.ml-el-card') || dynamic;
            const base = dynamic.animate([
              { opacity: 0, transform: 'translateY(12px) scale(0.985)' },
              { opacity: 1, transform: 'translateY(0) scale(1)' }
            ], { duration: dur(340), easing: EASE.standard, fill: 'both' });
            const glow = cardEl.animate([
              { boxShadow: '0 0 0 0 rgba(217, 185, 110, 0.55), 0 16px 40px -22px rgba(217, 185, 110, 0.45)' },
              { boxShadow: '0 0 0 12px rgba(217, 185, 110, 0), 0 16px 40px -22px rgba(217, 185, 110, 0)' }
            ], { duration: dur(700), easing: EASE.out, fill: 'both' });
            await Promise.all([base.finished.catch(function () {}), glow.finished.catch(function () {})]);
            safeCancel(base);
            safeCancel(glow);
          }
        }
        visible = true;
      }

      if (label) label.textContent = visible ? 'Скрыть' : 'Показать';
      const use = btn.querySelector('use');
      if (use) use.setAttribute('href', visible ? '#i-eye' : '#i-plus');
      btn.disabled = false;
      busy = false;
    }

    btn.addEventListener('click', function () { setVisible(!visible); });
  }

  /* ======================================================================
     4. CHANGES — tabs, segmented, dropdown, status crossfade
     ====================================================================== */

  function animateTabPanel(panel, show) {
    if (!panel) return Promise.resolve();
    panel.getAnimations().forEach(safeCancel);
    if (reduced) { panel.hidden = !show; return Promise.resolve(); }
    if (show) {
      panel.hidden = false;
      const a = panel.animate([
        { opacity: 0, transform: 'translateY(8px)' },
        { opacity: 1, transform: 'translateY(0)' }
      ], { duration: dur(240), easing: EASE.standard, fill: 'both' });
      return finish(a);
    }
    const a = panel.animate([
      { opacity: 1, transform: 'translateY(0)' },
      { opacity: 0, transform: 'translateY(-4px)' }
    ], { duration: dur(140), easing: EASE.in, fill: 'both' });
    return finish(a).then(function () { panel.hidden = true; });
  }

  function initChangeDemos() {
    // --- Tabs + panels
    document.querySelectorAll('[data-change-demo="tabs"]').forEach(function (card) {
      const group = card.querySelector('[data-demo-tabs]');
      const panels = Array.prototype.slice.call(card.querySelectorAll('[data-tab-panel]'));
      if (!group || !panels.length) return;
      let current = 0;
      let busy = false;
      const replay = card.querySelector('[data-change-replay]');
      group.addEventListener('demo-tab-change', function (e) {
        const next = e.detail ? e.detail.index : 0;
        if (next === current || busy) return;
        busy = true;
        const oldPanel = panels[current];
        const newPanel = panels[next];
        current = next;
        animateTabPanel(oldPanel, false).then(function () {
          return animateTabPanel(newPanel, true);
        }).then(function () { busy = false; });
      });
      if (replay) {
        replay.addEventListener('click', function () {
          if (busy) return;
          const buttons = Array.prototype.slice.call(group.children).filter(function (b) { return b.tagName === 'BUTTON'; });
          if (buttons.length) buttons[(current + 1) % buttons.length].click();
        });
      }
    });

    // --- Segmented + changing output
    const segData = {
      direct: { title: 'Прямой', hint: 'Один сервер, без промежуточного Entry.' },
      cascade: { title: 'Каскад', hint: 'Трафик идёт Entry → Exit, Exit можно переключить.' },
      auto: { title: 'Авто', hint: 'Протокол и маршрут выбираются по доступности сервера.' }
    };
    document.querySelectorAll('[data-change-demo="segmented"]').forEach(function (card) {
      const group = card.querySelector('[data-segmented]');
      const output = card.querySelector('[data-seg-output]');
      if (!group || !output) return;
      const titleEl = output.querySelector('strong');
      const hintEl = output.querySelector('.ml-seg-output__hint');
      const active = group.querySelector('.is-active');
      let currentValue = active ? active.getAttribute('data-value') : 'direct';
      function render(value, animate) {
        const data = segData[value] || segData.direct;
        if (!animate || reduced) {
          if (titleEl) titleEl.textContent = data.title;
          if (hintEl) hintEl.textContent = data.hint;
          return;
        }
        const targets = [titleEl, hintEl].filter(Boolean);
        targets.forEach(function (el) { el.getAnimations().forEach(safeCancel); });
        const outs = targets.map(function (el) {
          return el.animate([{ opacity: 1, transform: 'translateY(0)' }, { opacity: 0, transform: 'translateY(-4px)' }], { duration: dur(120), easing: EASE.in, fill: 'both' });
        });
        Promise.all(outs.map(function (a) { return finish(a); })).then(function () {
          if (titleEl) titleEl.textContent = data.title;
          if (hintEl) hintEl.textContent = data.hint;
          targets.forEach(function (el) {
            const a = el.animate([{ opacity: 0, transform: 'translateY(6px)' }, { opacity: 1, transform: 'translateY(0)' }], { duration: dur(200), easing: EASE.standard, fill: 'both' });
            finish(a);
          });
        });
      }
      group.addEventListener('segment-change', function (e) {
        const value = e.detail ? e.detail.value : 'direct';
        if (value === currentValue) return;
        currentValue = value;
        render(value, true);
      });
      const replay = card.querySelector('[data-change-replay]');
      if (replay) {
        replay.addEventListener('click', function () {
          const buttons = Array.prototype.slice.call(group.querySelectorAll('button'));
          const idx = buttons.findIndex(function (b) { return b.classList.contains('is-active'); });
          buttons[(idx + 1) % buttons.length].click();
        });
      }
    });

    // --- Custom dropdown demo
    document.querySelectorAll('[data-change-demo="dropdown"]').forEach(function (card) {
      const select = card.querySelector('#ml-dropdown-demo');
      const output = card.querySelector('[data-dropdown-output]');
      const replay = card.querySelector('[data-change-replay]');
      if (!select) return;
      function titleOf(text) {
        const idx = text.indexOf(' — ');
        return idx >= 0 ? text.slice(0, idx).trim() : text.trim();
      }
      function sync(animate) {
        const opt = select.options[select.selectedIndex];
        const label = 'Выбрано: ' + titleOf(opt ? opt.textContent : '');
        if (!output) return;
        if (!animate || reduced) { output.textContent = label; return; }
        output.getAnimations().forEach(safeCancel);
        const out = output.animate([{ opacity: 1 }, { opacity: 0 }], { duration: dur(100), easing: EASE.in, fill: 'both' });
        finish(out).then(function () {
          output.textContent = label;
          const inn = output.animate([{ opacity: 0, transform: 'translateY(4px)' }, { opacity: 1, transform: 'translateY(0)' }], { duration: dur(180), easing: EASE.standard, fill: 'both' });
          finish(inn);
        });
      }
      select.addEventListener('change', function () { sync(true); });
      sync(false);
      if (replay) {
        replay.addEventListener('click', function () {
          const trigger = document.getElementById(select.id + '-trigger');
          if (trigger) trigger.click();
        });
      }
    });

    // --- Status crossfade
    const statuses = [
      { label: 'Работает', className: 'badge badge--success', title: 'Каскад Rivendell → Bree', detail: 'Подтверждено сегодня в 14:32 · узел отвечает стабильно' },
      { label: 'Настраивается', className: 'badge badge--info', title: 'Телефон · AmneziaWG · Прямой', detail: 'Профиль создаётся на узле Angmar · обычно до минуты' },
      { label: 'Недоступен', className: 'badge badge--danger', title: 'Старый планшет · Hy2 · Isengard', detail: 'Узел не отвечает с 14:28 · ключ не отозван автоматически' }
    ];
    document.querySelectorAll('[data-change-demo="status"]').forEach(function (card) {
      const badge = card.querySelector('[data-status-badge]');
      const textEl = card.querySelector('[data-status-text]');
      const titleEl = card.querySelector('[data-status-title]');
      const detailEl = card.querySelector('[data-status-detail]');
      const replay = card.querySelector('[data-change-replay]');
      if (!badge || !replay) return;
      let index = 0;
      let busy = false;
      replay.addEventListener('click', function () {
        if (busy) return;
        busy = true;
        index = (index + 1) % statuses.length;
        const data = statuses[index];
        const applyData = function () {
          badge.className = data.className;
          if (textEl) textEl.textContent = data.label;
          if (titleEl) titleEl.textContent = data.title;
          if (detailEl) detailEl.textContent = data.detail;
        };
        const targets = [badge, titleEl, detailEl].filter(Boolean);
        if (reduced) { applyData(); busy = false; return; }
        targets.forEach(function (el) { el.getAnimations().forEach(safeCancel); });
        const outs = targets.map(function (el) {
          return el.animate([{ opacity: 1, transform: 'translateY(0)' }, { opacity: 0, transform: 'translateY(-4px)' }], { duration: dur(140), easing: EASE.in, fill: 'both' });
        });
        Promise.all(outs.map(function (a) { return finish(a); })).then(function () {
          applyData();
          targets.forEach(function (el) {
            const a = el.animate([{ opacity: 0, transform: 'translateY(6px)' }, { opacity: 1, transform: 'translateY(0)' }], { duration: dur(240), easing: EASE.standard, fill: 'both' });
            finish(a);
          });
          busy = false;
        });
      });
    });
  }

  /* ======================================================================
     5. Controls + init
     ====================================================================== */

  function initControls() {
    const speedBtns = Array.prototype.slice.call(document.querySelectorAll('[data-ml-speed]'));
    speedBtns.forEach(function (btn) {
      btn.addEventListener('click', function () {
        factor = parseFloat(btn.getAttribute('data-ml-speed')) || 1;
        speedBtns.forEach(function (b) {
          const active = b === btn;
          b.classList.toggle('is-active', active);
          b.setAttribute('aria-pressed', active ? 'true' : 'false');
        });
      });
    });

    const reduceBtn = document.getElementById('ml-reduced');
    if (reduceBtn) {
      if (window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches) {
        reduced = true;
        reduceBtn.classList.add('is-active');
        reduceBtn.setAttribute('aria-pressed', 'true');
      }
      reduceBtn.addEventListener('click', function () {
        reduced = !reduced;
        reduceBtn.classList.toggle('is-active', reduced);
        reduceBtn.setAttribute('aria-pressed', reduced ? 'true' : 'false');
      });
    }
  }

  function init() {
    initControls();
    document.querySelectorAll('[data-page-demo]').forEach(buildPageDemo);
    document.querySelectorAll('[data-list-demo]').forEach(buildListDemo);
    document.querySelectorAll('[data-el-demo]').forEach(buildElementDemo);
    initChangeDemos();
  }

  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', init);
  else init();
})();
