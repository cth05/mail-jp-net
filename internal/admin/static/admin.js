// Tiện ích chung cho trang quản trị (không dùng inline script để giữ CSP chặt).
(function () {
  'use strict';
  var root = document.documentElement;

  // Giao diện sáng/tối (dùng chung khóa với trang người dùng).
  var themeBtn = document.getElementById('theme-btn');
  if (themeBtn) themeBtn.addEventListener('click', function () {
    var cur = root.getAttribute('data-theme') || (matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light');
    var next = cur === 'dark' ? 'light' : 'dark';
    root.setAttribute('data-theme', next);
    try { localStorage.setItem('mj.theme', JSON.stringify(next)); } catch (e) {}
    document.dispatchEvent(new CustomEvent('themechange'));
  });

  // Menu trên điện thoại.
  var menuBtn = document.getElementById('menu-btn');
  var backdrop = document.getElementById('backdrop');
  function toggleMenu(open) { document.body.classList.toggle('menu-open', open); }
  if (menuBtn) menuBtn.addEventListener('click', function () { toggleMenu(!document.body.classList.contains('menu-open')); });
  if (backdrop) backdrop.addEventListener('click', function () { toggleMenu(false); });

  // Phím tắt "/" để tìm kiếm.
  document.addEventListener('keydown', function (e) {
    if (e.key === '/' && !/INPUT|TEXTAREA|SELECT/.test(document.activeElement.tagName)) {
      var s = document.querySelector('.search input');
      if (s) { e.preventDefault(); s.focus(); s.select(); }
    }
  });

  // Bấm cả dòng để mở liên kết.
  document.addEventListener('click', function (e) {
    var row = e.target.closest('tr[data-href]');
    if (!row || e.target.closest('a, button, form, input')) return;
    if (e.ctrlKey || e.metaKey) window.open(row.dataset.href, '_blank');
    else location.href = row.dataset.href;
  });

  // Sao chép.
  document.addEventListener('click', function (e) {
    var btn = e.target.closest('[data-copy]');
    if (!btn) return;
    var text = btn.getAttribute('data-copy');
    var done = function () {
      var old = btn.textContent;
      btn.textContent = 'Đã sao chép ✓';
      btn.classList.add('copied');
      setTimeout(function () { btn.textContent = old; btn.classList.remove('copied'); }, 1500);
    };
    if (navigator.clipboard && window.isSecureContext) navigator.clipboard.writeText(text).then(done);
    else {
      var ta = document.createElement('textarea');
      ta.value = text; document.body.appendChild(ta); ta.select();
      try { document.execCommand('copy'); done(); } catch (err) {}
      ta.remove();
    }
  });

  // Hỏi lại trước khi xoá.
  document.addEventListener('submit', function (e) {
    var msg = e.target.getAttribute('data-confirm');
    if (msg && !window.confirm(msg)) e.preventDefault();
  });

  // Tab trên trang xem thư.
  document.addEventListener('click', function (e) {
    var tab = e.target.closest('.tab[data-tab]');
    if (!tab) return;
    var card = tab.closest('.card');
    card.querySelectorAll('.tab').forEach(function (t) { t.classList.toggle('active', t === tab); });
    card.querySelectorAll('.tab-panel').forEach(function (p) { p.hidden = p.dataset.panel !== tab.dataset.tab; });
    if (tab.dataset.tab === 'html') fitFrame();
  });

  // iframe hiển thị thư: cùng origin nhưng không chạy script, tự co theo nội dung.
  var frame = document.getElementById('mail-frame');
  function fitFrame() {
    if (!frame) return;
    try {
      var d = frame.contentDocument;
      if (!d || !d.documentElement) return;
      var h = Math.max(d.documentElement.scrollHeight, d.body ? d.body.scrollHeight : 0);
      frame.style.height = Math.min(Math.max(h, 80), 30000) + 'px';
    } catch (err) {}
  }
  if (frame) {
    frame.addEventListener('load', function () {
      fitFrame();
      try { frame.contentDocument.querySelectorAll('img').forEach(function (img) { img.addEventListener('load', fitFrame); }); } catch (err) {}
      [200, 800, 2000].forEach(function (ms) { setTimeout(fitFrame, ms); });
    });
    window.addEventListener('resize', fitFrame);
    fitFrame();
  }

  // Ẩn thông báo sau vài giây và bỏ ?ok= khỏi URL.
  document.querySelectorAll('.flash.ok[role=status]').forEach(function (f) {
    setTimeout(function () { f.classList.add('fade'); }, 4000);
  });
  if (/[?&](ok|err)=/.test(location.search)) {
    var u = new URL(location.href);
    u.searchParams.delete('ok'); u.searchParams.delete('err');
    history.replaceState(null, '', u.pathname + (u.search || '') + u.hash);
  }
})();
