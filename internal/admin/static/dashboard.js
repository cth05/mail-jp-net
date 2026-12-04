// Trang Tổng quan + Chi tiết thống kê: biểu đồ Chart.js, bảng số liệu bấm được.
(function () {
  'use strict';
  var BASE = document.body.dataset.base || '/admin';
  var fmt = new Intl.NumberFormat('vi-VN');
  var charts = {};
  var PERIOD_COL = { day: 'Ngày', week: 'Tuần', month: 'Tháng' };

  function css(name) { return getComputedStyle(document.documentElement).getPropertyValue(name).trim(); }
  function bytes(n) {
    if (n < 1024) return n + ' B';
    if (n < 1048576) return (n / 1024).toFixed(1) + ' KB';
    if (n < 1073741824) return (n / 1048576).toFixed(1) + ' MB';
    return (n / 1073741824).toFixed(2) + ' GB';
  }
  function el(tag, cls, text) {
    var e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text !== undefined && text !== null) e.textContent = text;
    return e;
  }
  function timeStr(ts) {
    var d = new Date(ts * 1000);
    return d.toLocaleString('vi-VN', { day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit' });
  }

  function gradient(ctx, area) {
    var g = ctx.createLinearGradient(0, area.bottom, 0, area.top);
    g.addColorStop(0, css('--chart-a'));
    g.addColorStop(1, css('--chart-b'));
    return g;
  }

  // Biểu đồ cột (thư nhận) + đường (lượt truy cập). onPick(i) khi bấm vào một cột.
  function drawChart(id, buckets, onPick) {
    var canvas = document.getElementById(id);
    if (!canvas || !window.Chart) return;
    var labels = buckets.map(function (b) { return b.label; });
    var received = buckets.map(function (b) { return b.received; });
    var accesses = buckets.map(function (b) { return b.accesses; });
    var c = charts[id];
    if (c) {
      c.data.labels = labels;
      c.data.datasets[0].data = received;
      c.data.datasets[1].data = accesses;
      c.$onPick = onPick;
      c.update();
      return;
    }
    c = new Chart(canvas, {
      data: {
        labels: labels,
        datasets: [
          {
            type: 'bar', label: 'Thư nhận', data: received, order: 2, borderRadius: 6, maxBarThickness: 38,
            backgroundColor: function (ctx) { var a = ctx.chart.chartArea; return a ? gradient(ctx.chart.ctx, a) : css('--chart-a'); },
            hoverBackgroundColor: css('--chart-b')
          },
          {
            type: 'line', label: 'Lượt truy cập', data: accesses, order: 1, tension: .35, borderWidth: 2,
            borderColor: css('--chart-line'), backgroundColor: css('--chart-line'), pointRadius: 0, pointHoverRadius: 4, yAxisID: 'y'
          }
        ]
      },
      options: {
        responsive: true, maintainAspectRatio: false,
        animation: { duration: 700, easing: 'easeOutQuart' },
        interaction: { mode: 'index', intersect: false },
        plugins: {
          legend: { display: true, position: 'top', align: 'end', labels: { boxWidth: 10, boxHeight: 10, usePointStyle: true, color: css('--muted') } },
          tooltip: {
            backgroundColor: css('--tooltip'), titleColor: '#fff', bodyColor: '#e5e7eb', padding: 10, cornerRadius: 10, displayColors: true,
            callbacks: { label: function (ctx) { return ' ' + ctx.dataset.label + ': ' + fmt.format(ctx.parsed.y); } }
          }
        },
        scales: {
          x: { grid: { display: false }, ticks: { color: css('--muted'), maxRotation: 0, autoSkipPadding: 12 } },
          y: { beginAtZero: true, ticks: { precision: 0, color: css('--muted') }, grid: { color: css('--line') }, border: { display: false } }
        },
        onClick: function (evt, els, chart) {
          var pts = chart.getElementsAtEventForMode(evt, 'index', { intersect: false }, false);
          if (pts.length && chart.$onPick) chart.$onPick(pts[0].index);
        },
        onHover: function (evt, els, chart) {
          chart.canvas.style.cursor = chart.$onPick && els.length ? 'pointer' : 'default';
        }
      }
    });
    c.$onPick = onPick;
    charts[id] = c;
  }

  document.addEventListener('themechange', function () {
    Object.keys(charts).forEach(function (k) { charts[k].destroy(); delete charts[k]; });
    if (window.__mjRedraw) window.__mjRedraw();
  });

  // ------------------------------------------------ Trang chi tiết thống kê
  var detail = document.getElementById('chart-detail');
  if (detail) {
    var parts = JSON.parse(detail.dataset.parts || '[]');
    var child = detail.dataset.child;
    window.__mjRedraw = function () {
      drawChart('chart-detail', parts, child ? function (i) { location.href = BASE + '/stats/day/' + parts[i].key; } : null);
    };
    window.__mjRedraw();
    return;
  }

  // ------------------------------------------------ Trang tổng quan
  var tilesBox = document.getElementById('tiles');
  if (!tilesBox) return;
  var period = 'day';
  var last = null;
  try { period = sessionStorage.getItem('mj.period') || 'day'; } catch (e) {}

  function setDelta(node, cur, prev) {
    node.classList.remove('up', 'down');
    if (!prev) { node.textContent = cur ? '+' + fmt.format(cur) : '0'; if (cur) node.classList.add('up'); return; }
    var p = Math.round((cur - prev) * 100 / prev);
    node.textContent = (p > 0 ? '▲ ' : p < 0 ? '▼ ' : '') + Math.abs(p) + '%';
    if (p > 0) node.classList.add('up');
    if (p < 0) node.classList.add('down');
  }

  function animateNumber(node, to, isBytes) {
    var from = parseInt(node.dataset.v || '0', 10);
    node.dataset.v = to;
    if (isBytes) { node.textContent = bytes(to); return; }
    if (from === to || matchMedia('(prefers-reduced-motion: reduce)').matches) { node.textContent = fmt.format(to); return; }
    var start = performance.now(), dur = 600;
    function step(now) {
      var k = Math.min(1, (now - start) / dur);
      k = 1 - Math.pow(1 - k, 3);
      node.textContent = fmt.format(Math.round(from + (to - from) * k));
      if (k < 1) requestAnimationFrame(step);
    }
    requestAnimationFrame(step);
  }

  function renderTiles(t) {
    document.querySelectorAll('[data-k]').forEach(function (n) {
      var v = t[n.dataset.k];
      if (v !== undefined) animateNumber(n, v, n.dataset.fmt === 'bytes');
    });
    document.querySelectorAll('[data-delta]').forEach(function (n) {
      var k = n.dataset.delta.split(':');
      setDelta(n, t[k[0]], t[k[1]]);
    });
    var links = { day: t.todayKey, week: t.weekKey, month: t.monthKey };
    document.querySelectorAll('[data-link]').forEach(function (a) {
      a.href = BASE + '/stats/' + a.dataset.link + '/' + links[a.dataset.link];
    });
    var tl = document.getElementById('today-link');
    if (tl) tl.href = BASE + '/stats/day/' + t.todayKey;
  }

  function renderSeries(s) {
    document.getElementById('period-col').textContent = PERIOD_COL[s.period];
    var tbody = document.querySelector('#series-table tbody');
    tbody.textContent = '';
    var rows = s.series.slice().reverse();
    var maxV = Math.max.apply(null, rows.map(function (b) { return b.received; }).concat([1]));
    rows.forEach(function (b) {
      var href = BASE + '/stats/' + s.period + '/' + b.key;
      var tr = tbody.insertRow();
      tr.className = 'row-link';
      tr.dataset.href = href;
      var a = el('a', null, b.label);
      a.href = href;
      tr.insertCell().appendChild(a);
      [[b.received, true], [b.accesses], [b.blocked], [b.rejected]].forEach(function (v) {
        var td = tr.insertCell();
        td.className = 'num';
        if (v[1]) td.appendChild(el('b', null, fmt.format(v[0]))); else td.textContent = fmt.format(v[0]);
      });
      var tdB = tr.insertCell(); tdB.className = 'num muted'; tdB.textContent = bytes(b.bytes);
      var tdBar = tr.insertCell(); tdBar.className = 'num';
      var bar = el('span', 'bar'), i = el('i');
      i.style.width = Math.round(b.received * 100 / maxV) + '%';
      bar.appendChild(i); tdBar.appendChild(bar);
    });
    drawChart('chart-series', s.series, function (i) { location.href = BASE + '/stats/' + s.period + '/' + s.series[i].key; });
    drawChart('chart-hourly', s.hourly, function () { location.href = BASE + '/stats/day/' + s.tiles.todayKey; });
  }

  function renderRank(id, list, hrefFn) {
    var ol = document.getElementById(id);
    ol.textContent = '';
    if (!list.length) { ol.appendChild(el('li', 'muted', 'Chưa có dữ liệu.')); return; }
    var maxN = list[0].n || 1;
    list.forEach(function (c) {
      var li = el('li');
      var a = el('a', null, c.key);
      a.href = hrefFn(c.key);
      li.appendChild(a);
      li.appendChild(el('b', null, fmt.format(c.n)));
      var bar = el('span', 'rank-bar');
      bar.style.width = Math.max(4, Math.round(c.n * 100 / maxN)) + '%';
      li.appendChild(bar);
      ol.appendChild(li);
    });
  }

  function renderRecent(list) {
    var tbody = document.getElementById('recent');
    tbody.textContent = '';
    if (!list.length) {
      var td = tbody.insertRow().insertCell();
      td.colSpan = 5; td.className = 'muted'; td.textContent = 'Chưa có thư nào.';
      return;
    }
    list.forEach(function (m) {
      var tr = tbody.insertRow();
      tr.className = 'row-link' + (m.seen ? '' : ' unread');
      tr.dataset.href = BASE + '/messages/' + m.id;
      var t = tr.insertCell(); t.className = 'nowrap muted small'; t.textContent = timeStr(m.receivedAt);
      var mb = el('a', 'mb-link', m.mailbox); mb.href = BASE + '/messages?mailbox=' + encodeURIComponent(m.mailbox);
      var c1 = tr.insertCell(); c1.className = 'nowrap'; c1.appendChild(mb);
      var c2 = tr.insertCell(); c2.className = 'ellipsis from-cell'; c2.textContent = m.from.name || m.from.address; c2.title = m.from.address;
      var c3 = tr.insertCell(); c3.className = 'subject-cell';
      var s = el('a'); s.href = BASE + '/messages/' + m.id; s.appendChild(el('strong', null, m.subject || '(Không có tiêu đề)'));
      c3.appendChild(s);
      if (m.attachmentCount) c3.appendChild(el('span', 'clip', ' 📎'));
      c3.appendChild(el('span', 'snippet', m.snippet));
      var c4 = tr.insertCell(); c4.className = 'num nowrap muted small'; c4.textContent = bytes(m.size);
    });
  }

  function load() {
    fetch(BASE + '/stats.json?period=' + period, { credentials: 'same-origin', headers: { 'X-Requested-With': 'fetch' } })
      .then(function (r) {
        if (r.status === 401) { location.href = BASE + '/login'; throw new Error('auth'); }
        return r.json();
      })
      .then(function (s) {
        last = s;
        renderTiles(s.tiles);
        renderSeries(s);
        renderRank('top-mailboxes', s.topMailboxes, function (k) { return BASE + '/messages?mailbox=' + encodeURIComponent(k); });
        renderRank('top-senders', s.topSenders, function (k) { return BASE + '/messages?q=' + encodeURIComponent(k); });
        renderRecent(s.recent);
        tilesBox.classList.add('ready');
      })
      .catch(function () {});
  }

  window.__mjRedraw = function () { if (last) renderSeries(last); };

  var seg = document.getElementById('period-seg');
  seg.querySelectorAll('button').forEach(function (b) { b.classList.toggle('active', b.dataset.period === period); });
  seg.addEventListener('click', function (e) {
    var b = e.target.closest('button[data-period]');
    if (!b || b.dataset.period === period) return;
    period = b.dataset.period;
    try { sessionStorage.setItem('mj.period', period); } catch (err) {}
    seg.querySelectorAll('button').forEach(function (x) { x.classList.toggle('active', x === b); });
    load();
  });

  load();
  setInterval(function () { if (!document.hidden) load(); }, 15000);
})();
