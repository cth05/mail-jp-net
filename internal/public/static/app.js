// mail-jp.net — giao diện người dùng (không dùng thư viện ngoài, không inline script).
(function () {
  'use strict';

  // ---------------------------------------------------------------- cấu hình
  var body = document.body;
  var CFG = {
    site: body.dataset.site || 'mail-jp.net',
    domains: JSON.parse(body.dataset.domains || '["flashmail.pro"]'),
    reserved: JSON.parse(body.dataset.reserved || '[]'),
    captchaKey: body.dataset.captchaKey || '',
    captchaVersion: body.dataset.captchaVersion || 'v2',
    retentionDays: parseInt(body.dataset.retentionDays || '7', 10),
    maxWait: parseInt(body.dataset.maxWait || '25', 10)
  };
  var DICT = window.MJ_I18N || {};
  var LANGS = ['vi', 'en', 'ja'];
  var LOCALES = { vi: 'vi-VN', en: 'en-US', ja: 'ja-JP' };
  var RE_LOCAL = /^[a-z0-9._+-]{1,64}$/;

  var $ = function (id) { return document.getElementById(id); };
  var store = {
    get: function (k, def) { try { var v = localStorage.getItem('mj.' + k); return v === null ? def : JSON.parse(v); } catch (e) { return def; } },
    set: function (k, v) { try { localStorage.setItem('mj.' + k, JSON.stringify(v)); } catch (e) {} }
  };

  // ---------------------------------------------------------------- i18n
  var lang = store.get('lang', null);
  if (LANGS.indexOf(lang) < 0) {
    var nav = (navigator.language || 'vi').slice(0, 2).toLowerCase();
    lang = LANGS.indexOf(nav) >= 0 ? nav : 'vi';
  }

  function t(key, vars) {
    var s = (DICT[lang] && DICT[lang][key]) || (DICT.vi && DICT.vi[key]) || key;
    vars = vars || {};
    if (vars.days === undefined) vars.days = CFG.retentionDays;
    return s.replace(/\{(\w+)\}/g, function (m, k) { return vars[k] !== undefined ? vars[k] : m; });
  }

  function applyI18n() {
    document.documentElement.lang = lang;
    document.querySelectorAll('[data-i18n]').forEach(function (el) { el.textContent = t(el.dataset.i18n); });
    // Chỉ dùng innerHTML cho chuỗi trong từ điển của chính trang (không có dữ liệu người dùng).
    document.querySelectorAll('[data-i18n-html]').forEach(function (el) { el.innerHTML = t(el.dataset.i18nHtml); });
    document.querySelectorAll('[data-i18n-placeholder]').forEach(function (el) { el.placeholder = t(el.dataset.i18nPlaceholder); });
    document.querySelectorAll('[data-i18n-title]').forEach(function (el) {
      el.title = t(el.dataset.i18nTitle);
      el.setAttribute('aria-label', el.title);
    });
    $('lang-label').textContent = lang.toUpperCase();
    document.querySelectorAll('[data-lang]').forEach(function (b) { b.classList.toggle('active', b.dataset.lang === lang); });
    if (state.email) renderList();
    updateLive();
  }

  // ---------------------------------------------------------------- tiện ích
  function el(tag, cls, text) {
    var e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text !== undefined && text !== null) e.textContent = text;
    return e;
  }

  function svgIcon(path, cls) {
    var ns = 'http://www.w3.org/2000/svg';
    var s = document.createElementNS(ns, 'svg');
    s.setAttribute('viewBox', '0 0 24 24');
    s.setAttribute('aria-hidden', 'true');
    if (cls) s.setAttribute('class', cls);
    var p = document.createElementNS(ns, 'path');
    p.setAttribute('d', path);
    s.appendChild(p);
    return s;
  }

  var ICONS = {
    mail: 'M4 5h16a1 1 0 0 1 1 1v12a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1V6a1 1 0 0 1 1-1zm0 1 8 6 8-6',
    clip: 'M21 11.5 12.5 20a5 5 0 0 1-7-7L14 4.5a3.5 3.5 0 0 1 5 5L10.5 18a2 2 0 0 1-3-3l8-8',
    file: 'M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8zM14 3v5h5',
    image: 'M5 4h14a1 1 0 0 1 1 1v14a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V5a1 1 0 0 1 1-1zm-1 13 5-5 4 4 3-3 4 4M15.5 8.5h.01',
    download: 'M12 4v11M7 10l5 5 5-5M5 20h14',
    close: 'M6 6l12 12M18 6 6 18',
    check: 'm5 12 5 5 9-10',
    warn: 'M12 9v4M12 17h.01M10.3 3.9 1.8 18a2 2 0 0 0 1.7 3h17a2 2 0 0 0 1.7-3L13.7 3.9a2 2 0 0 0-3.4 0z',
    bell: 'M18 8a6 6 0 0 0-12 0c0 7-3 9-3 9h18s-3-2-3-9M13.7 21a2 2 0 0 1-3.4 0'
  };

  function hashHue(s) {
    var h = 0;
    for (var i = 0; i < s.length; i++) h = (h * 31 + s.charCodeAt(i)) >>> 0;
    return h % 360;
  }

  function senderName(from) {
    if (!from) return '?';
    return from.name || from.address || '?';
  }

  function avatar(from, cls) {
    var name = senderName(from);
    var a = el('div', 'avatar' + (cls ? ' ' + cls : ''));
    var ch = Array.from(name.replace(/^["'\s]+/, ''))[0] || '?';
    a.textContent = ch.toUpperCase();
    var hue = hashHue((from && from.address) || name);
    a.style.setProperty('--h', hue);
    return a;
  }

  function fmtBytes(n) {
    if (n < 1024) return n + ' B';
    if (n < 1048576) return (n / 1024).toFixed(n < 10240 ? 1 : 0) + ' KB';
    return (n / 1048576).toFixed(1) + ' MB';
  }

  function relTime(ts) {
    var now = Date.now() / 1000;
    var d = Math.max(0, now - ts);
    if (d < 45) return t('time.now');
    if (d < 3600) return t('time.min', { n: Math.round(d / 60) || 1 });
    var date = new Date(ts * 1000), today = new Date();
    if (date.toDateString() === today.toDateString()) {
      return d < 6 * 3600 ? t('time.hour', { n: Math.floor(d / 3600) }) : date.toLocaleTimeString(LOCALES[lang], { hour: '2-digit', minute: '2-digit' });
    }
    var y = new Date(today); y.setDate(today.getDate() - 1);
    if (date.toDateString() === y.toDateString()) return t('time.yesterday');
    return date.toLocaleDateString(LOCALES[lang], { day: '2-digit', month: '2-digit' });
  }

  function fullTime(ts) {
    return new Date(ts * 1000).toLocaleString(LOCALES[lang], { dateStyle: 'medium', timeStyle: 'short' });
  }

  function randomName() {
    var cons = 'bcdfghjklmnprstvz', vow = 'aeiou', s = '';
    var buf = new Uint32Array(12);
    crypto.getRandomValues(buf);
    for (var i = 0; i < 6; i++) s += (i % 2 ? vow[buf[i] % vow.length] : cons[buf[i] % cons.length]);
    return s + (1000 + (buf[7] % 9000));
  }

  function shake(node) {
    node.classList.remove('shake');
    void node.offsetWidth;
    node.classList.add('shake');
  }

  function linkify(container, text) {
    var re = /(https?:\/\/[^\s<>"')\]]+)/g, last = 0, m;
    while ((m = re.exec(text))) {
      if (m.index > last) container.appendChild(document.createTextNode(text.slice(last, m.index)));
      var a = el('a', null, m[1]);
      a.href = m[1]; a.target = '_blank'; a.rel = 'noopener noreferrer';
      container.appendChild(a);
      last = m.index + m[1].length;
    }
    if (last < text.length) container.appendChild(document.createTextNode(text.slice(last)));
  }

  // ---------------------------------------------------------------- âm thanh
  var audioCtx = null;
  function unlockAudio() {
    try {
      if (!audioCtx) audioCtx = new (window.AudioContext || window.webkitAudioContext)();
      if (audioCtx.state === 'suspended') audioCtx.resume();
    } catch (e) { audioCtx = null; }
  }
  // Chuông hai nốt (A5 → E6) tạo bằng Web Audio, không cần tệp âm thanh.
  function chime() {
    if (!store.get('sound', true) || !audioCtx) return;
    try {
      var now = audioCtx.currentTime;
      [[880, 0], [1318.5, 0.13]].forEach(function (n) {
        var o = audioCtx.createOscillator(), g = audioCtx.createGain();
        o.type = 'sine';
        o.frequency.value = n[0];
        g.gain.setValueAtTime(0.0001, now + n[1]);
        g.gain.exponentialRampToValueAtTime(0.22, now + n[1] + 0.02);
        g.gain.exponentialRampToValueAtTime(0.0001, now + n[1] + 0.75);
        o.connect(g); g.connect(audioCtx.destination);
        o.start(now + n[1]); o.stop(now + n[1] + 0.8);
      });
    } catch (e) {}
  }
  document.addEventListener('pointerdown', unlockAudio, { passive: true });
  document.addEventListener('keydown', unlockAudio);

  // ---------------------------------------------------------------- toast
  function toast(opts) {
    var box = $('toasts');
    var tEl = el('div', 'toast toast-' + (opts.type || 'info'));
    tEl.setAttribute('role', 'status');
    var ic = el('div', 'toast-icon');
    ic.appendChild(svgIcon(ICONS[opts.icon || (opts.type === 'error' ? 'warn' : opts.type === 'mail' ? 'bell' : 'check')]));
    tEl.appendChild(ic);
    var txt = el('div', 'toast-text');
    txt.appendChild(el('strong', null, opts.title));
    if (opts.body) txt.appendChild(el('span', null, opts.body));
    if (opts.sub) txt.appendChild(el('small', null, opts.sub));
    tEl.appendChild(txt);
    var x = el('button', 'toast-close');
    x.type = 'button';
    x.setAttribute('aria-label', 'Close');
    x.appendChild(svgIcon(ICONS.close));
    tEl.appendChild(x);
    var ms = opts.duration || 4000;
    var bar = el('i', 'toast-bar');
    bar.style.animationDuration = ms + 'ms';
    tEl.appendChild(bar);
    var timer;
    function close() {
      clearTimeout(timer);
      tEl.classList.add('leaving');
      setTimeout(function () { tEl.remove(); }, 320);
    }
    x.addEventListener('click', function (e) { e.stopPropagation(); close(); });
    if (opts.onClick) {
      tEl.classList.add('clickable');
      tEl.addEventListener('click', function () { opts.onClick(); close(); });
    }
    tEl.addEventListener('mouseenter', function () { clearTimeout(timer); bar.style.animationPlayState = 'paused'; });
    tEl.addEventListener('mouseleave', function () { bar.style.animationPlayState = 'running'; timer = setTimeout(close, 1800); });
    box.appendChild(tEl);
    while (box.children.length > 4) box.firstElementChild.remove();
    timer = setTimeout(close, ms);
  }

  // ---------------------------------------------------------------- modal
  function confirmDialog(title, bodyText) {
    return new Promise(function (resolve) {
      var m = $('modal');
      $('modal-title').textContent = title;
      $('modal-body').textContent = bodyText;
      m.hidden = false;
      requestAnimationFrame(function () { m.classList.add('open'); });
      var ok = $('modal-ok');
      ok.focus();
      function done(v) {
        m.classList.remove('open');
        setTimeout(function () { m.hidden = true; }, 220);
        ok.removeEventListener('click', onOk);
        m.removeEventListener('click', onClose);
        document.removeEventListener('keydown', onKey);
        resolve(v);
      }
      function onOk() { done(true); }
      function onClose(e) { if (e.target.closest('[data-close]')) done(false); }
      function onKey(e) { if (e.key === 'Escape') done(false); }
      ok.addEventListener('click', onOk);
      m.addEventListener('click', onClose);
      document.addEventListener('keydown', onKey);
    });
  }

  // ---------------------------------------------------------------- token & lịch sử
  function tokens() { return store.get('tokens', {}); }
  function saveToken(email, token, exp) {
    var all = tokens(), now = Date.now() / 1000;
    Object.keys(all).forEach(function (k) { if (all[k].exp < now) delete all[k]; });
    all[email] = { token: token, exp: exp };
    store.set('tokens', all);
  }
  function validToken(email) {
    var e = tokens()[email];
    return e && e.exp > Date.now() / 1000 + 60 ? e.token : null;
  }
  function dropToken(email) {
    var all = tokens();
    delete all[email];
    store.set('tokens', all);
  }
  function addRecent(email) {
    var r = store.get('recent', []).filter(function (x) { return x !== email; });
    r.unshift(email);
    store.set('recent', r.slice(0, 6));
  }

  function renderRecent() {
    var list = store.get('recent', []);
    var box = $('recent'), wrap = $('recent-list');
    box.hidden = list.length === 0;
    wrap.textContent = '';
    list.forEach(function (email, i) {
      var chip = el('div', 'recent-chip');
      chip.style.setProperty('--i', i);
      var b = el('button', 'recent-open');
      b.type = 'button';
      b.appendChild(svgIcon(ICONS.mail));
      b.appendChild(el('span', null, email));
      if (validToken(email)) b.appendChild(el('i', 'recent-ok'));
      b.addEventListener('click', function () { fillAddress(email); submitAccess(); });
      var x = el('button', 'recent-x');
      x.type = 'button';
      x.title = t('recent.remove');
      x.setAttribute('aria-label', x.title);
      x.appendChild(svgIcon(ICONS.close));
      x.addEventListener('click', function () {
        store.set('recent', store.get('recent', []).filter(function (v) { return v !== email; }));
        chip.classList.add('leaving');
        setTimeout(renderRecent, 200);
      });
      chip.appendChild(b);
      chip.appendChild(x);
      wrap.appendChild(chip);
    });
  }

  // ---------------------------------------------------------------- captcha
  var captcha = { loaded: false, failed: false, widget: null, waiters: [] };

  function loadCaptcha() {
    if (!CFG.captchaKey || captcha.loaded || captcha.loading) return;
    captcha.loading = true;
    window.mjCaptchaReady = function () {
      captcha.loaded = true;
      if (CFG.captchaVersion === 'v2') {
        $('captcha-wrap').hidden = false;
        captcha.widget = grecaptcha.render('captcha', {
          sitekey: CFG.captchaKey,
          theme: document.documentElement.getAttribute('data-theme') === 'dark' ||
            (!document.documentElement.getAttribute('data-theme') && matchMedia('(prefers-color-scheme: dark)').matches) ? 'dark' : 'light',
          callback: function () { $('form-error').textContent = ''; $('captcha-wrap').classList.remove('invalid'); }
        });
      }
      captcha.waiters.forEach(function (f) { f(); });
      captcha.waiters = [];
    };
    var s = document.createElement('script');
    var hl = lang === 'vi' ? 'vi' : lang;
    s.src = CFG.captchaVersion === 'v3'
      ? 'https://www.google.com/recaptcha/api.js?render=' + encodeURIComponent(CFG.captchaKey) + '&onload=mjCaptchaReady&hl=' + hl
      : 'https://www.google.com/recaptcha/api.js?render=explicit&onload=mjCaptchaReady&hl=' + hl;
    s.async = true; s.defer = true;
    s.onerror = function () { captcha.failed = true; captcha.loading = false; };
    document.head.appendChild(s);
    if (CFG.captchaVersion === 'v3') $('captcha-terms').hidden = false;
    else $('captcha-wrap').hidden = false;
  }

  function captchaToken() {
    if (!CFG.captchaKey) return Promise.resolve('');
    if (captcha.failed) return Promise.reject(new Error('captcha-load'));
    var ready = captcha.loaded ? Promise.resolve() : new Promise(function (res, rej) {
      captcha.waiters.push(res);
      setTimeout(function () { rej(new Error('captcha-load')); }, 15000);
    });
    return ready.then(function () {
      if (CFG.captchaVersion === 'v3') {
        // v3 không có ô captcha (huy hiệu Google bị ẩn) nên lỗi khoá không hiện trên
        // trang: ghi ra Console cho chủ trang và báo người dùng thay vì treo nút.
        return new Promise(function (res, rej) {
          var timer = setTimeout(function () { fail('quá 15 giây không có token'); }, 15000);
          function fail(e) {
            clearTimeout(timer);
            if (window.console) console.error('reCAPTCHA v3 lỗi:', e, '— RECAPTCHA_VERSION=v3 cần khoá loại "Dựa trên điểm số (v3)" có tên miền này.');
            rej(new Error('captcha-load'));
          }
          grecaptcha.ready(function () {
            try {
              grecaptcha.execute(CFG.captchaKey, { action: 'access' }).then(function (tok) {
                if (!tok) return fail('token rỗng');
                clearTimeout(timer);
                res(tok);
              }, fail);
            } catch (e) { fail(e); }
          });
        });
      }
      var tok = grecaptcha.getResponse(captcha.widget);
      if (!tok) throw new Error('captcha-empty');
      return tok;
    });
  }

  function resetCaptcha() {
    if (CFG.captchaKey && captcha.loaded && CFG.captchaVersion === 'v2' && captcha.widget !== null) {
      try { grecaptcha.reset(captcha.widget); } catch (e) {}
    }
  }

  // ---------------------------------------------------------------- truy cập
  function currentDomain() {
    var sel = $('domain');
    return sel ? sel.value : CFG.domains[0];
  }

  // Domain nhận: ô chọn (khi có nhiều domain) + chữ ở tiêu đề.
  // heroTarget là domain tiêu đề đang hiện hoặc đang chuyển tới; heroFade là
  // lần chuyển đang chờ — huỷ nó trước khi đổi để không lần nào ghi đè lựa chọn mới.
  var heroTimer = null, heroIdx = 0, heroFade = null, heroTarget = CFG.domains[0];
  function reduceMotion() { return window.matchMedia && matchMedia('(prefers-reduced-motion: reduce)').matches; }

  function showHeroDomain(dom, instant) {
    var box = $('hero-domain'), txt = $('hero-domain-text');
    if (!box || !txt || heroTarget === dom) return;
    heroTarget = dom;
    heroIdx = Math.max(0, CFG.domains.indexOf(dom));
    clearTimeout(heroFade);
    heroFade = null;
    if (instant || reduceMotion() || document.hidden) {
      box.classList.remove('out', 'in');
      txt.textContent = '@' + dom;
      return;
    }
    box.classList.add('out');
    heroFade = setTimeout(function () {
      heroFade = null;
      txt.textContent = '@' + dom;
      box.classList.remove('out');
      box.classList.add('in');
      void box.offsetWidth;
      box.classList.remove('in');
    }, 280);
  }

  // Luân phiên các domain ở tiêu đề cho tới khi người dùng tự chọn domain.
  function startHeroRotation() {
    if (heroTimer || !$('hero-domain') || CFG.domains.length < 2 || reduceMotion()) return;
    heroTimer = setInterval(function () {
      if (document.hidden || state.email) return;
      showHeroDomain(CFG.domains[(heroIdx + 1) % CFG.domains.length]);
    }, 2800);
  }
  function stopHeroRotation() {
    if (heroTimer) { clearInterval(heroTimer); heroTimer = null; }
  }

  // pickDomain đặt domain trên ô chọn; byUser = người dùng tự chọn (ghi nhớ cho
  // lần sau, dừng luân phiên). Khi không luân phiên, tiêu đề luôn khớp ô chọn.
  function pickDomain(dom, byUser) {
    if (CFG.domains.indexOf(dom) < 0) return false;
    if ($('domain')) $('domain').value = dom;
    if (byUser) {
      store.set('domain', dom);
      stopHeroRotation();
    }
    if (byUser || !heroTimer) showHeroDomain(dom, !byUser);
    return true;
  }

  function fillAddress(email) {
    var parts = email.split('@');
    if (parts.length === 2 && parts[1] && !pickDomain(parts[1], false)) {
      // domain không được hỗ trợ: giữ nguyên địa chỉ để người dùng thấy và sửa
      $('local').value = email;
      return;
    }
    $('local').value = parts[0];
  }

  function readAddress() {
    var v = $('local').value.trim().toLowerCase();
    var domain = currentDomain();
    if (v.indexOf('@') >= 0) {
      var p = v.split('@');
      v = p[0];
      domain = p[1];
    }
    return { local: v, domain: domain };
  }

  function setError(msg) {
    var e = $('form-error');
    e.textContent = msg || '';
    e.classList.toggle('show', !!msg);
  }

  function setBusy(b) {
    var btn = $('access-btn');
    btn.disabled = b;
    btn.classList.toggle('loading', b);
  }

  function errorText(code, data) {
    switch (code) {
      case 'invalid_email': return t('err.invalid');
      case 'domain_not_allowed': return t('err.domain', { domain: CFG.domains.map(function (d) { return '@' + d; }).join(', ') });
      case 'reserved_mailbox': return t('err.reserved');
      case 'captcha_required': return t('err.captcha');
      case 'captcha_failed': return t('err.captchaFailed');
      case 'captcha_unavailable': return t('err.captchaUnavailable');
      case 'rate_limited': return t('err.rate', { s: (data && data.retryAfter) || 30 });
      case 'too_many_mailboxes': return t('err.tooMany');
      default: return t('err.generic');
    }
  }

  function submitAccess() {
    unlockAudio();
    setError('');
    var a = readAddress();
    var field = $('addr-field');
    if (!a.local) { setError(t('err.empty')); shake(field); $('local').focus(); return; }
    if (!RE_LOCAL.test(a.local) || /^\.|\.$|\.\./.test(a.local)) { setError(t('err.invalid')); shake(field); return; }
    if (CFG.domains.indexOf(a.domain) < 0) { setError(errorText('domain_not_allowed')); shake(field); return; }
    if (CFG.reserved.indexOf(a.local) >= 0) { setError(errorText('reserved_mailbox')); shake(field); return; }
    if (CFG.domains.length > 1) store.set('domain', a.domain);
    var email = a.local + '@' + a.domain;

    var tok = validToken(email);
    if (tok) { addRecent(email); openInbox(email, tok, true); return; }

    setBusy(true);
    captchaToken().then(function (ctoken) {
      return fetch('/api/access', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ email: email, captcha: ctoken })
      }).then(function (r) {
        return r.json().catch(function () { return { status: 'error', error: 'generic' }; });
      }).then(function (data) {
        if (data.status !== 'ok') {
          setError(errorText(data.error, data));
          if (data.error && data.error.indexOf('captcha') === 0) shake($('captcha-wrap'));
          else shake(field);
          resetCaptcha();
          return;
        }
        saveToken(data.email, data.token, data.expiresAt);
        addRecent(data.email);
        resetCaptcha();
        openInbox(data.email, data.token, true);
      });
    }).catch(function (err) {
      var msg = err && err.message;
      if (msg === 'captcha-empty') {
        setError(t('err.captcha'));
        $('captcha-wrap').classList.add('invalid');
        shake($('captcha-wrap'));
      } else if (msg === 'captcha-load') {
        setError(t('err.captchaLoad'));
      } else {
        setError(t('err.network'));
      }
    }).then(function () { setBusy(false); });
  }

  // ---------------------------------------------------------------- trạng thái hộp thư
  var state = {
    email: null, token: null,
    messages: [], byId: {},
    maxId: 0, selected: null, loaded: false,
    pollAbort: null, gen: 0, online: true,
    unseenWhileHidden: 0, mode: 'html', current: null
  };

  function api(path, opts) {
    opts = opts || {};
    opts.headers = Object.assign({ Authorization: 'Bearer ' + state.token }, opts.headers || {});
    return fetch(path, opts).then(function (r) {
      if (r.status === 401) { sessionExpired(); throw new Error('unauthorized'); }
      return r;
    });
  }

  function sessionExpired() {
    if (!state.email) return;
    var email = state.email;
    dropToken(email);
    closeInbox(false);
    fillAddress(email);
    setError(t('err.expired'));
    renderRecent();
  }

  function showView(name) {
    var home = $('view-home'), inbox = $('view-inbox');
    var show = name === 'home' ? home : inbox, hide = name === 'home' ? inbox : home;
    hide.hidden = true;
    show.hidden = false;
    show.classList.remove('enter');
    void show.offsetWidth;
    show.classList.add('enter');
    body.classList.toggle('in-inbox', name === 'inbox');
    window.scrollTo(0, 0);
  }

  function openInbox(email, token, push) {
    stopPolling();
    state.email = email;
    state.token = token;
    state.messages = [];
    state.byId = {};
    state.maxId = 0;
    state.selected = null;
    state.loaded = false;
    state.gen++;
    $('addr-text').textContent = email;
    closeReader(true);
    renderList();
    showView('inbox');
    if (push) history.pushState({ email: email }, '', '/inbox/' + encodeURIComponent(email).replace('%40', '@'));
    document.title = email + ' · ' + CFG.site;
    loadInbox(state.gen);
  }

  function closeInbox(push) {
    stopPolling();
    state.email = null;
    state.token = null;
    state.gen++;
    showView('home');
    renderRecent();
    document.title = CFG.site;
    if (push) history.pushState({}, '', '/');
    setTimeout(function () { $('local').focus(); }, 50);
  }

  function stopPolling() {
    if (state.pollAbort) state.pollAbort.abort();
    state.pollAbort = null;
  }

  function loadInbox(gen) {
    api('/api/inbox?since=0').then(function (r) { return r.json(); }).then(function (data) {
      if (gen !== state.gen) return;
      if (data.status !== 'ok') throw new Error(data.error || 'error');
      state.loaded = true;
      addMessages(data.messages, false);
      setOnline(true);
      poll(gen, 0);
    }).catch(function (e) {
      if (gen !== state.gen || (e && e.message === 'unauthorized')) return;
      setOnline(false);
      setTimeout(function () { if (gen === state.gen) loadInbox(gen); }, 3000);
    });
  }

  // Long-poll: máy chủ giữ kết nối tới {maxWait} giây, trả ngay khi có thư mới.
  function poll(gen, failures) {
    if (gen !== state.gen) return;
    var ctrl = new AbortController();
    state.pollAbort = ctrl;
    api('/api/inbox?since=' + state.maxId + '&wait=' + CFG.maxWait, { signal: ctrl.signal })
      .then(function (r) {
        if (r.status === 429) {
          var ra = parseInt(r.headers.get('Retry-After') || '10', 10);
          var err = new Error('rate'); err.retry = ra * 1000; throw err;
        }
        return r.json();
      })
      .then(function (data) {
        if (gen !== state.gen) return;
        if (data.status !== 'ok') throw new Error(data.error || 'error');
        setOnline(true);
        if (data.messages.length) addMessages(data.messages, true);
        poll(gen, 0);
      })
      .catch(function (e) {
        if (gen !== state.gen || (e && (e.name === 'AbortError' || e.message === 'unauthorized'))) return;
        setOnline(false);
        var delay = e && e.retry ? e.retry : Math.min(30000, 1500 * Math.pow(2, failures));
        setTimeout(function () { poll(gen, failures + 1); }, delay);
      });
  }

  function setOnline(on) {
    state.online = on;
    updateLive();
  }

  function updateLive() {
    var live = $('live');
    if (!live) return;
    live.dataset.state = state.online ? 'live' : 'offline';
    $('live-text').textContent = state.online ? t('live.waiting') : t('live.offline');
  }

  function addMessages(list, notify) {
    var fresh = [];
    list.forEach(function (m) {
      if (state.byId[m.id]) return;
      state.byId[m.id] = m;
      state.messages.push(m);
      if (m.id > state.maxId) state.maxId = m.id;
      fresh.push(m);
    });
    state.messages.sort(function (a, b) { return b.id - a.id; });
    renderList(notify ? fresh.map(function (m) { return m.id; }) : null);
    if (notify && fresh.length) announce(fresh);
  }

  // Thông báo thư mới: popup + chuông + thông báo hệ thống + tiêu đề tab.
  function announce(fresh) {
    chime();
    var first = fresh[0];
    var title = fresh.length > 1 ? t('toast.newMails', { n: fresh.length }) : t('toast.newMail');
    toast({
      type: 'mail', icon: 'bell', duration: 8000,
      title: title,
      body: first.subject || t('reader.noSubject'),
      sub: t('toast.from', { name: senderName(first.from) }),
      onClick: function () { selectMessage(first.id); }
    });
    if (document.hidden) {
      state.unseenWhileHidden += fresh.length;
      document.title = t('title.new', { n: state.unseenWhileHidden }) + ' · ' + CFG.site;
      if (store.get('notify', false) && 'Notification' in window && Notification.permission === 'granted') {
        try {
          var n = new Notification(title + ' — ' + state.email, {
            body: (first.subject || t('reader.noSubject')) + '\n' + t('toast.from', { name: senderName(first.from) }),
            icon: '/static/favicon.svg', tag: 'mj-' + first.id
          });
          n.onclick = function () { window.focus(); selectMessage(first.id); n.close(); };
        } catch (e) {}
      }
    }
  }

  document.addEventListener('visibilitychange', function () {
    if (!document.hidden && state.email) {
      state.unseenWhileHidden = 0;
      document.title = state.email + ' · ' + CFG.site;
    }
  });

  // ---------------------------------------------------------------- danh sách thư
  function skeleton(list) {
    for (var i = 0; i < 4; i++) {
      var li = el('li', 'mail-item skeleton');
      li.appendChild(el('div', 'avatar sk'));
      var b = el('div', 'mi-body');
      b.appendChild(el('div', 'sk sk-line w40'));
      b.appendChild(el('div', 'sk sk-line w80'));
      b.appendChild(el('div', 'sk sk-line w60'));
      li.appendChild(b);
      list.appendChild(li);
    }
  }

  function renderList(freshIds) {
    var list = $('mail-list');
    list.textContent = '';
    $('count').textContent = state.messages.length;
    $('clear-btn').hidden = state.messages.length === 0;
    if (!state.loaded) { skeleton(list); $('empty').hidden = true; return; }
    $('empty').hidden = state.messages.length > 0;
    state.messages.forEach(function (m, i) {
      var li = el('li', 'mail-item' + (m.seen ? '' : ' unread') + (state.selected === m.id ? ' selected' : ''));
      li.tabIndex = 0;
      li.dataset.id = m.id;
      li.setAttribute('role', 'button');
      if (freshIds === undefined || freshIds === null) li.style.setProperty('--i', Math.min(i, 12));
      if (freshIds && freshIds.indexOf(m.id) >= 0) li.classList.add('fresh');
      li.appendChild(avatar(m.from));
      var b = el('div', 'mi-body');
      var top = el('div', 'mi-top');
      top.appendChild(el('span', 'mi-from', senderName(m.from)));
      var time = el('time', 'mi-time', relTime(m.receivedAt));
      time.dataset.ts = m.receivedAt;
      time.title = fullTime(m.receivedAt);
      top.appendChild(time);
      b.appendChild(top);
      var subj = el('div', 'mi-subject');
      if (m.attachmentCount) subj.appendChild(svgIcon(ICONS.clip, 'mi-clip'));
      subj.appendChild(el('span', null, m.subject || t('reader.noSubject')));
      b.appendChild(subj);
      b.appendChild(el('div', 'mi-snippet', m.snippet || ''));
      li.appendChild(b);
      list.appendChild(li);
    });
    if (freshIds === null) list.classList.add('stagger');
    else list.classList.remove('stagger');
  }

  $('mail-list').addEventListener('click', function (e) {
    var li = e.target.closest('.mail-item[data-id]');
    if (li) selectMessage(parseInt(li.dataset.id, 10));
  });
  $('mail-list').addEventListener('keydown', function (e) {
    var li = e.target.closest('.mail-item[data-id]');
    if (!li) return;
    if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); selectMessage(parseInt(li.dataset.id, 10)); }
    if (e.key === 'ArrowDown' && li.nextElementSibling) { e.preventDefault(); li.nextElementSibling.focus(); }
    if (e.key === 'ArrowUp' && li.previousElementSibling) { e.preventDefault(); li.previousElementSibling.focus(); }
  });

  setInterval(function () {
    document.querySelectorAll('.mi-time[data-ts]').forEach(function (n) { n.textContent = relTime(+n.dataset.ts); });
  }, 30000);

  // ---------------------------------------------------------------- đọc thư
  function closeReader(silent) {
    state.selected = null;
    state.current = null;
    $('reader-content').hidden = true;
    $('reader-placeholder').hidden = false;
    $('mail-app').classList.remove('reading');
    body.classList.remove('reading');
    document.querySelectorAll('.mail-item.selected').forEach(function (n) { n.classList.remove('selected'); });
    if (!silent) {
      var f = $('r-frame');
      f.srcdoc = '';
    }
  }

  function selectMessage(id) {
    if (!state.byId[id]) return;
    state.selected = id;
    document.querySelectorAll('.mail-item').forEach(function (n) { n.classList.toggle('selected', +n.dataset.id === id); });
    $('reader-placeholder').hidden = true;
    $('reader-content').hidden = false;
    $('reader-loading').hidden = false;
    $('mail-app').classList.add('reading');
    body.classList.add('reading');
    var gen = state.gen;
    api('/api/inbox/messages/' + id).then(function (r) { return r.json(); }).then(function (data) {
      if (gen !== state.gen || state.selected !== id) return;
      $('reader-loading').hidden = true;
      if (data.status !== 'ok') {
        toast({ type: 'error', title: t('err.notFound') });
        removeLocal(id);
        return;
      }
      var m = data.message;
      var s = state.byId[id];
      if (s && !s.seen) {
        s.seen = true;
        var li = document.querySelector('.mail-item[data-id="' + id + '"]');
        if (li) li.classList.remove('unread');
      }
      renderReader(m);
    }).catch(function (e) {
      if (e && e.message === 'unauthorized') return;
      $('reader-loading').hidden = true;
      toast({ type: 'error', title: t('err.network') });
    });
  }

  function renderReader(m) {
    state.current = m;
    var scroll = $('reader-scroll');
    scroll.classList.remove('enter');
    void scroll.offsetWidth;
    scroll.classList.add('enter');
    scroll.scrollTop = 0;
    $('r-subject').textContent = m.subject || t('reader.noSubject');
    var av = $('r-avatar');
    var na = avatar(m.from);
    av.className = na.className;
    av.textContent = na.textContent;
    av.style.setProperty('--h', na.style.getPropertyValue('--h'));
    $('r-from-name').textContent = senderName(m.from);
    $('r-from-addr').textContent = m.from && m.from.address && m.from.name ? '<' + m.from.address + '>' : '';
    $('r-to').textContent = m.to || state.email;
    var d = $('r-date');
    d.textContent = fullTime(m.receivedAt);
    d.dateTime = new Date(m.receivedAt * 1000).toISOString();
    $('r-expire').textContent = t('reader.expires', { date: fullTime(m.expiresAt) });

    var atts = (m.attachments || []).filter(function (a) { return !a.inline; });
    var box = $('r-attachments');
    box.textContent = '';
    box.hidden = atts.length === 0;
    atts.forEach(function (a) {
      var b = el('button', 'att');
      b.type = 'button';
      b.title = t('reader.download') + ': ' + a.filename;
      b.appendChild(svgIcon(/^image\//.test(a.contentType) ? ICONS.image : ICONS.file, 'att-icon'));
      var txt = el('span', 'att-text');
      txt.appendChild(el('span', 'att-name', a.filename));
      txt.appendChild(el('small', null, fmtBytes(a.size)));
      b.appendChild(txt);
      b.appendChild(svgIcon(ICONS.download, 'att-dl'));
      b.addEventListener('click', function () { downloadAttachment(m.id, a, b); });
      box.appendChild(b);
    });

    var hasHTML = !!m.html, hasText = !!(m.text && m.text.trim());
    $('view-toggle').hidden = !(hasHTML && hasText);
    setMode(hasHTML ? (state.mode === 'text' && hasText ? 'text' : 'html') : 'text');
  }

  function setMode(mode) {
    var m = state.current;
    if (!m) return;
    state.mode = mode;
    document.querySelectorAll('#view-toggle button').forEach(function (b) { b.classList.toggle('active', b.dataset.mode === mode); });
    var frame = $('r-frame'), pre = $('r-text');
    if (mode === 'html' && m.html) {
      pre.hidden = true;
      frame.hidden = false;
      frame.style.height = '120px';
      frame.srcdoc = m.html;
    } else {
      frame.hidden = true;
      frame.srcdoc = '';
      pre.hidden = false;
      pre.textContent = '';
      linkify(pre, m.text && m.text.trim() ? m.text : t('reader.empty'));
    }
  }

  // Tự co giãn iframe theo chiều cao nội dung thư (iframe cùng origin, không chạy script).
  function fitFrame() {
    var f = $('r-frame');
    try {
      var doc = f.contentDocument;
      if (!doc || !doc.documentElement) return;
      var h = Math.max(doc.documentElement.scrollHeight, doc.body ? doc.body.scrollHeight : 0);
      f.style.height = Math.min(Math.max(h, 80), 30000) + 'px';
    } catch (e) {}
  }
  $('r-frame').addEventListener('load', function () {
    fitFrame();
    var f = $('r-frame');
    try {
      f.contentDocument.querySelectorAll('img').forEach(function (img) {
        if (!img.complete) img.addEventListener('load', fitFrame);
      });
    } catch (e) {}
    [150, 600, 1500, 3500].forEach(function (ms) { setTimeout(fitFrame, ms); });
  });
  window.addEventListener('resize', function () { if (!$('r-frame').hidden) fitFrame(); });

  $('view-toggle').addEventListener('click', function (e) {
    var b = e.target.closest('button[data-mode]');
    if (b) setMode(b.dataset.mode);
  });

  function downloadAttachment(id, a, btn) {
    btn.classList.add('busy');
    api('/api/inbox/messages/' + id + '/attachments/' + a.index).then(function (r) {
      if (!r.ok) throw new Error('download');
      return r.blob();
    }).then(function (blob) {
      var url = URL.createObjectURL(blob);
      var link = el('a');
      link.href = url;
      link.download = a.filename || 'attachment';
      document.body.appendChild(link);
      link.click();
      link.remove();
      setTimeout(function () { URL.revokeObjectURL(url); }, 10000);
    }).catch(function (e) {
      if (e && e.message !== 'unauthorized') toast({ type: 'error', title: t('err.download') });
    }).then(function () { btn.classList.remove('busy'); });
  }

  function removeLocal(id) {
    var li = document.querySelector('.mail-item[data-id="' + id + '"]');
    var finish = function () {
      delete state.byId[id];
      state.messages = state.messages.filter(function (m) { return m.id !== id; });
      if (state.selected === id) closeReader();
      renderList(false);
    };
    if (li) {
      li.style.height = li.offsetHeight + 'px';
      li.classList.add('removing');
      setTimeout(finish, 280);
    } else finish();
  }

  $('delete-btn').addEventListener('click', function () {
    var id = state.selected;
    if (!id) return;
    confirmDialog(t('modal.deleteTitle'), t('modal.deleteBody')).then(function (ok) {
      if (!ok) return;
      api('/api/inbox/messages/' + id, { method: 'DELETE' }).then(function (r) {
        if (!r.ok && r.status !== 404) throw new Error('delete');
        removeLocal(id);
        toast({ type: 'success', title: t('toast.deleted') });
      }).catch(function (e) { if (e && e.message !== 'unauthorized') toast({ type: 'error', title: t('err.generic') }); });
    });
  });

  $('clear-btn').addEventListener('click', function () {
    var n = state.messages.length;
    if (!n) return;
    confirmDialog(t('modal.clearTitle'), t('modal.clearBody', { n: n })).then(function (ok) {
      if (!ok) return;
      api('/api/inbox', { method: 'DELETE' }).then(function (r) {
        if (!r.ok) throw new Error('clear');
        state.messages = [];
        state.byId = {};
        closeReader();
        renderList(false);
        toast({ type: 'success', title: t('toast.cleared') });
      }).catch(function (e) { if (e && e.message !== 'unauthorized') toast({ type: 'error', title: t('err.generic') }); });
    });
  });

  $('back-btn').addEventListener('click', function () { closeReader(); });

  document.addEventListener('keydown', function (e) {
    if (e.key === 'Escape' && $('modal').hidden && state.selected && body.classList.contains('reading')) closeReader();
  });

  // ---------------------------------------------------------------- thanh công cụ hộp thư
  $('copy-btn').addEventListener('click', function () {
    var btn = this, text = state.email;
    var done = function () {
      btn.classList.add('copied');
      setTimeout(function () { btn.classList.remove('copied'); }, 1600);
      toast({ type: 'success', title: t('inbox.copied'), body: text, duration: 2500 });
    };
    if (navigator.clipboard && window.isSecureContext) {
      navigator.clipboard.writeText(text).then(done, function () { legacyCopy(text) && done(); });
    } else if (legacyCopy(text)) done();
  });

  function legacyCopy(text) {
    var ta = el('textarea');
    ta.value = text;
    ta.setAttribute('readonly', '');
    ta.style.position = 'fixed';
    ta.style.opacity = '0';
    document.body.appendChild(ta);
    ta.select();
    var ok = false;
    try { ok = document.execCommand('copy'); } catch (e) {}
    ta.remove();
    return ok;
  }

  $('addr-text').addEventListener('click', function () { $('copy-btn').click(); });

  $('refresh-btn').addEventListener('click', function () {
    var btn = this;
    btn.classList.add('spin');
    setTimeout(function () { btn.classList.remove('spin'); }, 700);
    // Cắt long-poll hiện tại để hỏi lại máy chủ ngay.
    var gen = ++state.gen;
    stopPolling();
    api('/api/inbox?since=' + state.maxId).then(function (r) { return r.json(); }).then(function (data) {
      if (gen !== state.gen) return;
      if (data.status === 'ok' && data.messages.length) addMessages(data.messages, true);
      setOnline(true);
      poll(gen, 0);
    }).catch(function (e) {
      if (gen !== state.gen || (e && e.message === 'unauthorized')) return;
      setOnline(false);
      setTimeout(function () { poll(gen, 1); }, 3000);
    });
  });

  function syncToggles() {
    var s = $('sound-btn'), n = $('notify-btn');
    s.setAttribute('aria-pressed', String(!!store.get('sound', true)));
    var notifOn = !!store.get('notify', false) && 'Notification' in window && Notification.permission === 'granted';
    n.setAttribute('aria-pressed', String(notifOn));
    n.hidden = !('Notification' in window);
  }

  $('sound-btn').addEventListener('click', function () {
    var on = !store.get('sound', true);
    store.set('sound', on);
    syncToggles();
    if (on) { unlockAudio(); chime(); }
    toast({ type: 'info', icon: on ? 'bell' : 'check', title: on ? t('inbox.soundOn') : t('inbox.soundOff'), duration: 2000 });
  });

  $('notify-btn').addEventListener('click', function () {
    if (!('Notification' in window)) return;
    var on = store.get('notify', false) && Notification.permission === 'granted';
    if (on) {
      store.set('notify', false);
      syncToggles();
      toast({ type: 'info', title: t('inbox.desktopOff'), duration: 2000 });
      return;
    }
    Notification.requestPermission().then(function (p) {
      if (p === 'granted') {
        store.set('notify', true);
        toast({ type: 'success', title: t('inbox.desktopOn'), duration: 2000 });
      } else {
        toast({ type: 'error', title: t('inbox.desktopDenied'), duration: 5000 });
      }
      syncToggles();
    });
  });

  $('switch-btn').addEventListener('click', function () { closeInbox(true); });

  // ---------------------------------------------------------------- giao diện, ngôn ngữ
  function themeNow() {
    var a = document.documentElement.getAttribute('data-theme');
    if (a) return a;
    return matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
  }
  $('theme-btn').addEventListener('click', function () {
    var next = themeNow() === 'dark' ? 'light' : 'dark';
    document.documentElement.classList.add('theme-anim');
    document.documentElement.setAttribute('data-theme', next);
    store.set('theme', next);
    setTimeout(function () { document.documentElement.classList.remove('theme-anim'); }, 500);
  });

  var langMenu = $('lang-menu');
  $('lang-btn').addEventListener('click', function (e) {
    e.stopPropagation();
    var list = langMenu.querySelector('.menu-list');
    var open = list.hidden;
    list.hidden = !open;
    this.setAttribute('aria-expanded', String(open));
    langMenu.classList.toggle('open', open);
  });
  langMenu.querySelector('.menu-list').addEventListener('click', function (e) {
    var b = e.target.closest('[data-lang]');
    if (!b) return;
    lang = b.dataset.lang;
    store.set('lang', lang);
    applyI18n();
    renderRecent();
    if (state.current) renderReader(state.current);
    this.hidden = true;
    langMenu.classList.remove('open');
  });
  document.addEventListener('click', function () {
    var list = langMenu.querySelector('.menu-list');
    if (!list.hidden) { list.hidden = true; langMenu.classList.remove('open'); }
  });

  // ---------------------------------------------------------------- trang chủ
  $('access-form').addEventListener('submit', function (e) { e.preventDefault(); submitAccess(); });
  // Gõ hoặc dán cả địa chỉ (abc@mail-jp.net): tách phần domain sang ô chọn.
  function splitTyped(inp) {
    var p = inp.value.trim().toLowerCase().split('@');
    if (p.length === 2 && $('domain') && pickDomain(p[1], true)) inp.value = p[0];
  }
  $('local').addEventListener('input', function () {
    setError('');
    if (this.value.indexOf('@') >= 0) splitTyped(this);
  });
  $('local').addEventListener('paste', function () {
    var self = this;
    setTimeout(function () { splitTyped(self); }, 0);
  });
  if ($('domain')) {
    // Chọn bằng chuột/chạm thì chuyển con trỏ về ô tên. Chọn bằng bàn phím thì
    // giữ focus ở ô chọn: trình duyệt bắn "change" ở mỗi lần nhấn mũi tên, nên
    // chuyển focus sẽ khiến không thể duyệt tiếp các domain.
    var domainByPointer = false;
    $('domain').addEventListener('pointerdown', function () { domainByPointer = true; });
    $('domain').addEventListener('keydown', function () { domainByPointer = false; });
    $('domain').addEventListener('blur', function () { domainByPointer = false; });
    $('domain').addEventListener('change', function () {
      pickDomain(this.value, true);
      setError('');
      if (domainByPointer) { domainByPointer = false; $('local').focus(); }
    });
  }
  $('random-btn').addEventListener('click', function () {
    var inp = $('local');
    inp.value = randomName();
    inp.classList.remove('pop');
    void inp.offsetWidth;
    inp.classList.add('pop');
    this.classList.remove('roll');
    void this.offsetWidth;
    this.classList.add('roll');
    setError('');
    inp.focus();
  });
  $('recent-clear').addEventListener('click', function () { store.set('recent', []); renderRecent(); });
  $('brand').addEventListener('click', function (e) {
    if (state.email) { e.preventDefault(); closeInbox(true); }
  });

  // ---------------------------------------------------------------- điều hướng
  function route() {
    var m = location.pathname.match(/^\/inbox\/([^/]+)$/);
    if (m) {
      var email = decodeURIComponent(m[1]).toLowerCase();
      if (email.indexOf('@') < 0) email += '@' + CFG.domains[0];
      var tok = validToken(email);
      if (tok) { if (state.email !== email) openInbox(email, tok, false); return; }
      if (state.email) closeInbox(false);
      fillAddress(email);
      history.replaceState({}, '', '/');
      setTimeout(function () { $('access-btn').focus(); }, 60);
      return;
    }
    if (state.email) closeInbox(false);
  }
  window.addEventListener('popstate', route);

  // ---------------------------------------------------------------- khởi động
  $('year').textContent = new Date().getFullYear();
  if (!$('domain') && CFG.domains.length) $('domain-text').textContent = CFG.domains[0];
  // nhớ domain đã chọn lần trước (mặc định: domain đầu tiên)
  pickDomain(store.get('domain', CFG.domains[0]), false);
  startHeroRotation();
  applyI18n();
  syncToggles();
  renderRecent();
  loadCaptcha();
  route();
  if (!state.email) $('local').focus({ preventScroll: true });
})();
