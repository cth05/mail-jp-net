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
  // Tiêu đề trang chủ do máy chủ dựng (tên site + mô tả), dùng lại khi rời hộp thư.
  var HOME_TITLE = document.title || CFG.site;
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
  // Mặc định tiếng Anh cho mọi người dùng, không theo ngôn ngữ trình duyệt; chỉ
  // đổi khi người dùng tự chọn trong menu (lưu ở mj.locale). Khoá cũ mj.lang được
  // bỏ đi một lần, để lựa chọn tự động từ phiên bản trước không còn giữ lại.
  try { localStorage.removeItem('mj.lang'); localStorage.removeItem('mj.domain'); } catch (e) {}
  var lang = store.get('locale', null);
  if (LANGS.indexOf(lang) < 0) lang = 'en';

  function t(key, vars) {
    var s = (DICT[lang] && DICT[lang][key]) || (DICT.en && DICT.en[key]) || key;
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
    // Nút đã có chữ: chỉ đặt chú thích khi rê chuột, tên nút vẫn là chữ hiển thị.
    document.querySelectorAll('[data-i18n-tip]').forEach(function (el) { el.title = t(el.dataset.i18nTip); });
    var cur = document.querySelector('.menu-list [data-lang="' + lang + '"]');
    $('lang-label').textContent = cur ? cur.textContent : lang.toUpperCase();
    $('lang-code').textContent = lang.toUpperCase();
    document.querySelectorAll('[data-lang]').forEach(function (b) { b.classList.toggle('active', b.dataset.lang === lang); });
    syncTheme();
    syncTitle();
    syncToggles();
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
    var hl = lang;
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
  // Khách nhập cả địa chỉ (ten@flashmail.pro); không còn ô chọn domain.
  function fillAddress(email) {
    $('email').value = email;
    markInvalid(false);
    setError('');
  }

  function readAddress() {
    var v = $('email').value.trim().toLowerCase();
    var at = v.lastIndexOf('@');
    return at < 0 ? { local: v, domain: '', at: false } : { local: v.slice(0, at), domain: v.slice(at + 1), at: true };
  }

  // Phần sau @ đang gõ không thể thành domain hợp lệ nữa (vd. "@gmail", hai dấu @):
  // báo "Email sai" ngay, không đợi bấm nút.
  function domainAlreadyWrong(v) {
    var at = v.indexOf('@');
    if (at < 0) return false;
    if (v.indexOf('@', at + 1) >= 0) return true;
    var d = v.slice(at + 1);
    return !CFG.domains.some(function (x) { return x.indexOf(d) === 0; });
  }

  function domainList() {
    var ds = CFG.domains.map(function (d) { return '@' + d; });
    return ds.length < 2 ? ds.join('') : ds.slice(0, -1).join(', ') + t('word.or') + ds[ds.length - 1];
  }
  function wrongEmailText() { return t('err.wrongEmail', { domains: domainList() }); }

  function markInvalid(on) { $('addr-field').classList.toggle('invalid', !!on); }

  function setError(msg) {
    var e = $('form-error');
    msg = msg || '';
    // Không ghi lại cùng nội dung: #form-error là role=alert, mỗi lần ghi trình đọc
    // màn hình có thể đọc lại cả câu (khi đang gõ sai domain, mỗi phím một lần).
    if (e.textContent !== msg) e.textContent = msg;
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
      case 'domain_not_allowed': return wrongEmailText();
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
    var fail = function (msg) { setError(msg); markInvalid(true); shake(field); $('email').focus(); };
    if (!a.local && !a.at) { fail(t('err.empty', { domain: CFG.domains[0] })); return; }
    if (!a.at || a.local.indexOf('@') >= 0 || CFG.domains.indexOf(a.domain) < 0) { fail(wrongEmailText()); return; }
    if (!RE_LOCAL.test(a.local) || /^\.|\.$|\.\./.test(a.local)) { fail(t('err.invalid')); return; }
    if (CFG.reserved.indexOf(a.local) >= 0) { fail(errorText('reserved_mailbox')); return; }
    markInvalid(false);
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
          else { markInvalid(true); shake(field); }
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
    forgetNav(email);
    closeInbox(false);
    history.replaceState(null, '', '/');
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
    state.current = null;
    state.loaded = false;
    state.gen++;
    state.unseenWhileHidden = 0;
    $('addr-text').textContent = email;
    renderList();
    showView('inbox');
    if (push) history.pushState({ mj: rememberNav(email) }, '', '/');
    clearReader();
    syncTitle();
    loadInbox(state.gen);
  }

  function closeInbox(push) {
    stopPolling();
    state.email = null;
    state.token = null;
    state.gen++;
    state.unseenWhileHidden = 0;
    $('addr-text').textContent = '';
    showView('home');
    renderRecent();
    if (push) history.pushState(null, '', '/');
    clearReader();
    syncTitle();
    setTimeout(function () { $('email').focus(); }, 50);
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
      syncTitle();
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
      syncTitle();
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
      if (f.srcdoc) f.srcdoc = '';
    }
  }

  // Rời hộp thư: không để nội dung thư cũ nằm lại trong trang (ẩn) sau khi đăng xuất
  // hay chuyển sang hộp thư khác. Gọi SAU history.pushState: đổi srcdoc của iframe là
  // một lần điều hướng, nếu xảy ra ngay trước pushState thì Chrome nuốt mất mục lịch sử
  // mới (nút Back hỏng).
  function clearReader() {
    closeReader(false);
    ['r-subject', 'r-from-name', 'r-from-addr', 'r-to', 'r-date', 'r-avatar', 'r-text', 'r-expire'].forEach(function (id) { $(id).textContent = ''; });
    $('r-attachments').textContent = '';
    $('r-attachments').hidden = true;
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
  var copiedTimer = null;
  $('copy-btn').addEventListener('click', function () {
    var btn = this, text = state.email;
    var done = function () {
      btn.classList.add('copied');
      $('copy-label').textContent = t('inbox.copiedBtn');
      clearTimeout(copiedTimer);
      copiedTimer = setTimeout(function () {
        btn.classList.remove('copied');
        $('copy-label').textContent = t('inbox.copyBtn');
      }, 1600);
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

  function onOff(on) { return t(on ? 'state.on' : 'state.off'); }
  function syncToggles() {
    var s = $('sound-btn'), n = $('notify-btn');
    var soundOn = !!store.get('sound', true);
    s.setAttribute('aria-pressed', String(soundOn));
    $('sound-label').textContent = t('inbox.soundBtn', { state: onOff(soundOn) });
    var notifOn = !!store.get('notify', false) && 'Notification' in window && Notification.permission === 'granted';
    n.setAttribute('aria-pressed', String(notifOn));
    $('notify-label').textContent = t('inbox.desktopBtn', { state: onOff(notifOn) });
    // Trình duyệt không có Notification (Safari trên iPhone khi chưa thêm vào màn hình chính).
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

  // Đăng xuất: quên token của hộp thư này trên thiết bị (mở lại phải xác minh
  // captcha), về trang chủ. Địa chỉ vẫn ở "Hộp thư gần đây" để mở lại nếu cần.
  $('logout-btn').addEventListener('click', function () {
    var email = state.email;
    if (!email) return;
    dropToken(email);
    forgetNav(email);
    // Thay mục lịch sử hiện tại (không thêm mục mới): nút Back không đưa về hộp thư đã rời.
    closeInbox(false);
    history.replaceState(null, '', '/');
    toast({ type: 'success', title: t('inbox.loggedOut'), body: email, duration: 3000 });
  });

  // ---------------------------------------------------------------- giao diện, ngôn ngữ
  function themeNow() {
    var a = document.documentElement.getAttribute('data-theme');
    if (a) return a;
    return matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
  }
  // Nhãn nút giao diện ghi chế độ đang dùng ("Sáng"/"Tối"), biểu tượng đổi theo CSS.
  function syncTheme() { $('theme-label').textContent = t(themeNow() === 'dark' ? 'theme.dark' : 'theme.light'); }
  $('theme-btn').addEventListener('click', function () {
    var next = themeNow() === 'dark' ? 'light' : 'dark';
    document.documentElement.classList.add('theme-anim');
    document.documentElement.setAttribute('data-theme', next);
    store.set('theme', next);
    syncTheme();
    setTimeout(function () { document.documentElement.classList.remove('theme-anim'); }, 500);
  });
  // Chưa chọn giao diện thì theo hệ điều hành: cập nhật nhãn khi hệ điều hành đổi.
  var darkMQ = matchMedia('(prefers-color-scheme: dark)');
  if (darkMQ.addEventListener) darkMQ.addEventListener('change', syncTheme);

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
    store.set('locale', lang);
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
  $('email').addEventListener('input', function () {
    var wrong = domainAlreadyWrong(this.value.trim().toLowerCase());
    setError(wrong ? wrongEmailText() : '');
    markInvalid(wrong);
  });
  // Rời ô nhập khi địa chỉ chưa đủ hoặc sai domain: báo luôn.
  $('email').addEventListener('blur', function () {
    var a = readAddress();
    if ((a.local || a.at) && (!a.at || a.local.indexOf('@') >= 0 || CFG.domains.indexOf(a.domain) < 0)) {
      setError(wrongEmailText());
      markInvalid(true);
    }
  });
  $('recent-clear').addEventListener('click', function () { store.set('recent', []); renderRecent(); });
  // Bấm chuột vào nút dưới ô nhập (Mở hộp thư, hộp thư gần đây, Xoá lịch sử): giữ focus
  // ở ô nhập. Nếu không, ô nhập mất focus ngay lúc nhấn chuột, dòng "Email sai" hiện ra
  // đẩy các nút xuống, và lúc thả chuột con trỏ đã nằm ngoài nút nên cú bấm bị mất.
  // (Chỉ chặn chuyển focus; sự kiện click và thao tác bàn phím vẫn như cũ.)
  ['recent', 'access-btn'].forEach(function (id) {
    $(id).addEventListener('mousedown', function (e) {
      if (e.button === 0 && e.target.closest('button') && document.activeElement === $('email')) e.preventDefault();
    });
  });
  $('brand').addEventListener('click', function (e) {
    if (state.email) { e.preventDefault(); closeInbox(true); }
  });

  // ---------------------------------------------------------------- điều hướng
  // Địa chỉ email không bao giờ nằm trong URL, lịch sử trình duyệt hay tiêu đề tab:
  // URL luôn là "/", mỗi mục lịch sử của hộp thư chỉ giữ một mã ngẫu nhiên, còn
  // email ứng với mã đó nằm trong sessionStorage (riêng từng tab, mất khi đóng tab).
  // Nhờ vậy nút Back/Forward và tải lại trang vẫn mở đúng hộp thư.
  var NAV_KEY = 'mj.nav';
  function navMap() {
    try { return JSON.parse(sessionStorage.getItem(NAV_KEY)) || {}; } catch (e) { return {}; }
  }
  function saveNav(m) {
    try {
      if (Object.keys(m).length) sessionStorage.setItem(NAV_KEY, JSON.stringify(m));
      else sessionStorage.removeItem(NAV_KEY);
    } catch (e) {}
  }
  function rememberNav(email) {
    var m = navMap(), keys = Object.keys(m);
    // Giữ tối đa 30 mục gần nhất, đủ cho nút Back trong một phiên.
    while (keys.length >= 30) delete m[keys.shift()];
    var k = Math.random().toString(36).slice(2, 10) + keys.length.toString(36);
    m[k] = email;
    saveNav(m);
    return k;
  }
  function forgetNav(email) {
    var m = navMap();
    Object.keys(m).forEach(function (k) { if (m[k] === email) delete m[k]; });
    saveNav(m);
  }
  function syncTitle() {
    if (!state.email) { document.title = HOME_TITLE; return; }
    document.title = (state.unseenWhileHidden ? t('title.new', { n: state.unseenWhileHidden }) : t('inbox.title')) + ' · ' + CFG.site;
  }

  function route() {
    var k = history.state && history.state.mj;
    // URL luôn chỉ là "/": bỏ đường dẫn lạ, ?query và #hash (vd. "/?email=..." khi form
    // từng bị gửi lúc trang chưa chạy script), giữ mã hộp thư của mục lịch sử nếu có.
    if (location.pathname !== '/' || location.search || location.hash) history.replaceState(k ? history.state : null, '', '/');
    if (k) {
      var email = navMap()[k];
      var tok = email && validToken(email);
      if (tok) { if (state.email !== email) openInbox(email, tok, false); return; }
      history.replaceState(null, '', '/');
      if (email) {
        // Quyền xem đã hết hạn: về trang chủ, điền sẵn địa chỉ và báo cần xác minh lại
        // (như khi phiên hết hạn lúc đang xem). Mục đã đăng xuất thì không còn email ở đây.
        forgetNav(email);
        if (state.email) closeInbox(false);
        fillAddress(email);
        setError(t('err.expired'));
        setTimeout(function () { $('access-btn').focus(); }, 60);
        return;
      }
    }
    if (state.email) closeInbox(false);
  }
  window.addEventListener('popstate', route);

  // ---------------------------------------------------------------- nút hỗ trợ Zalo
  // Ảnh biểu tượng lấy từ site khác: nếu không tải được thì thay bằng biểu tượng
  // điện thoại vẽ sẵn, để nút không thành ô trống. (Không dùng onerror inline vì CSP.)
  (function () {
    var img = document.querySelector('#zalo-btn img');
    if (!img) return;
    var fallback = function () {
      var box = img.parentNode;
      box.classList.add('no-img');
      box.replaceChild(svgIcon('M6.6 10.8a15.1 15.1 0 0 0 6.6 6.6l2.2-2.2a1 1 0 0 1 1-.25 11.4 11.4 0 0 0 3.6.57 1 1 0 0 1 1 1V20a1 1 0 0 1-1 1A17 17 0 0 1 3 4a1 1 0 0 1 1-1h3.5a1 1 0 0 1 1 1c0 1.25.2 2.45.57 3.57a1 1 0 0 1-.25 1z'), img);
    };
    if (img.complete && img.naturalWidth === 0) fallback();
    else img.addEventListener('error', fallback);
  })();

  // ---------------------------------------------------------------- khởi động
  $('year').textContent = new Date().getFullYear();
  applyI18n();
  syncToggles();
  renderRecent();
  loadCaptcha();
  route();
  if (!state.email) $('email').focus({ preventScroll: true });
})();
