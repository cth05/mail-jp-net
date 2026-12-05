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

  // ---------------------------------------------------------- theo domain nhận
  // Số domain (theo thứ tự cấu hình) có màu riêng; domain thứ ba trở đi và thư
  // chưa phân loại gộp vào nhóm "Khác" màu xám. Khớp maxDomainSeries ở handlers.go.
  var MAX_DOM = 2;
  var OTHER_TITLE = 'Domain khác hoặc thư nhận trước khi có thống kê theo domain';

  function domCount(b, dom) {
    var l = b.domains || [];
    for (var i = 0; i < l.length; i++) if (l[i].domain === dom) return l[i].received;
    return 0;
  }
  // Tách số thư nhận của từng khoảng theo domain. cols: mỗi domain cấu hình một
  // cột; rest: phần còn lại (domain đã bỏ cấu hình / thư trước khi có thống kê).
  function splitDomains(buckets, domains) {
    var cols = domains.map(function (dom, i) {
      return { domain: dom, slot: i < MAX_DOM ? i + 1 : 0, data: buckets.map(function (b) { return domCount(b, dom); }) };
    });
    var rest = buckets.map(function (b, k) {
      var sum = 0;
      cols.forEach(function (c) { sum += c.data[k]; });
      return Math.max(0, b.received - sum);
    });
    return { cols: cols, rest: rest, hasRest: rest.some(function (v) { return v > 0; }) };
  }
  function slotColor(slot) { return css(slot ? '--dom-' + slot : '--dom-other'); }

  function byDataset(a, b) { return a.datasetIndex - b.datasetIndex; }

  function barSet(label, data, color) {
    var surface = css('--card');
    return {
      type: 'bar', label: label, data: data, order: 2, stack: 'mail', maxBarThickness: 38,
      backgroundColor: color, hoverBackgroundColor: color,
      // khe 2px màu nền giữa các đoạn chồng nhau; chỉ bo góc đầu trên của cột
      borderColor: surface, hoverBorderColor: surface, borderWidth: { top: 2 }, borderSkipped: 'start', borderRadius: 6
    };
  }

  // Các dataset của biểu đồ: cột thư nhận (một màu, hoặc chồng theo domain khi
  // có từ 2 domain) + đường lượt truy cập, tất cả dùng chung một trục y.
  function datasetsFor(buckets, domains) {
    var sets = [];
    if (domains && domains.length > 1) {
      var sp = splitDomains(buckets, domains);
      var other = sp.rest.slice();
      sp.cols.forEach(function (c) {
        if (c.slot) sets.push(barSet('@' + c.domain, c.data, slotColor(c.slot)));
        else c.data.forEach(function (v, k) { other[k] += v; });
      });
      if (other.some(function (v) { return v > 0; })) sets.push(barSet('Khác', other, slotColor(0)));
    } else {
      sets.push({
        type: 'bar', label: 'Thư nhận', data: buckets.map(function (b) { return b.received; }), order: 2, stack: 'mail',
        borderRadius: 6, maxBarThickness: 38,
        backgroundColor: function (ctx) { var a = ctx.chart.chartArea; return a ? gradient(ctx.chart.ctx, a) : css('--chart-a'); },
        hoverBackgroundColor: css('--chart-b')
      });
    }
    sets.push({
      type: 'line', label: 'Lượt truy cập', data: buckets.map(function (b) { return b.accesses; }), order: 1, stack: 'accesses',
      tension: .35, borderWidth: 2, borderColor: css('--chart-line'), backgroundColor: css('--chart-line'),
      pointRadius: 0, pointHoverRadius: 4, yAxisID: 'y'
    });
    return sets;
  }

  // Biểu đồ cột (thư nhận) + đường (lượt truy cập). onPick(i) khi bấm vào một cột.
  // domains: danh sách domain nhận để chia cột theo domain (null = một màu).
  function drawChart(id, buckets, onPick, domains) {
    var canvas = document.getElementById(id);
    if (!canvas || !window.Chart) return;
    var labels = buckets.map(function (b) { return b.label; });
    var sets = datasetsFor(buckets, domains);
    var sig = sets.map(function (d) { return d.label; }).join('|');
    var stacked = sets.length > 2;
    var c = charts[id];
    if (c && c.$sig === sig) {
      // cùng bộ dataset: chỉ thay số liệu để có hiệu ứng chuyển mượt
      c.data.labels = labels;
      sets.forEach(function (d, i) { c.data.datasets[i].data = d.data; });
      c.$onPick = onPick;
      c.$buckets = buckets;
      c.update();
      return;
    }
    if (c) c.destroy();
    c = new Chart(canvas, {
      data: { labels: labels, datasets: sets },
      options: {
        responsive: true, maintainAspectRatio: false,
        animation: { duration: 700, easing: 'easeOutQuart' },
        interaction: { mode: 'index', intersect: false },
        plugins: {
          // chú thích + tooltip theo thứ tự dataset: domain (thứ tự cấu hình) trước, lượt truy cập sau
          legend: { display: true, position: 'top', align: 'end', labels: { boxWidth: 10, boxHeight: 10, usePointStyle: true, color: css('--muted'), sort: byDataset } },
          tooltip: {
            backgroundColor: css('--tooltip'), titleColor: '#fff', bodyColor: '#e5e7eb', footerColor: '#fff', padding: 10, cornerRadius: 10,
            displayColors: true, boxPadding: 4, itemSort: byDataset,
            callbacks: {
              label: function (ctx) { return ' ' + ctx.dataset.label + ': ' + fmt.format(ctx.parsed.y); },
              footer: function (items) {
                var ch = items.length && items[0].chart;
                if (!ch || !ch.$stacked) return '';
                var b = ch.$buckets[items[0].dataIndex];
                return b ? 'Tổng thư nhận: ' + fmt.format(b.received) : '';
              }
            }
          }
        },
        scales: {
          x: { stacked: true, grid: { display: false }, ticks: { color: css('--muted'), maxRotation: 0, autoSkipPadding: 12 } },
          y: { stacked: true, beginAtZero: true, ticks: { precision: 0, color: css('--muted') }, grid: { color: css('--line') }, border: { display: false } }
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
    c.$sig = sig;
    c.$stacked = stacked;
    c.$buckets = buckets;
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
    var detailDomains = JSON.parse(detail.dataset.domains || '[]');
    var child = detail.dataset.child;
    window.__mjRedraw = function () {
      drawChart('chart-detail', parts, child ? function (i) { location.href = BASE + '/stats/day/' + parts[i].key; } : null, detailDomains);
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

  // Tiêu đề bảng số liệu: thêm một cột cho mỗi domain nhận khi có nhiều domain.
  function renderHead(s, sp) {
    var tr = document.querySelector('#series-table thead tr');
    tr.textContent = '';
    function th(text, num, slot, title) {
      var h = el('th', num ? 'num' : null);
      if (slot !== undefined) h.appendChild(el('span', 'sw sw-' + slot));
      h.appendChild(document.createTextNode(text));
      if (title) h.title = title;
      tr.appendChild(h);
    }
    th(PERIOD_COL[s.period]);
    th('Thư nhận', true);
    if (sp) {
      sp.cols.forEach(function (c) { th('@' + c.domain, true, c.slot); });
      if (sp.hasRest) th('Khác', true, 0, OTHER_TITLE);
    }
    th('Lượt truy cập', true); th('Bị chặn', true); th('Thư sai domain', true); th('Dung lượng', true); th('');
  }

  // Thanh tỷ lệ cuối dòng: một dải gradient, hoặc chia đoạn theo màu domain.
  function ratioBar(b, k, pct, sp) {
    var bar = el('span', 'bar');
    if (!sp) {
      var i = el('i');
      i.style.width = pct + '%';
      bar.appendChild(i);
      return bar;
    }
    var fill = el('span', 'bar-fill');
    fill.style.width = pct + '%';
    var segs = sp.cols.map(function (c) { return [c.slot, c.data[k]]; }).concat([[0, sp.rest[k]]]);
    segs.forEach(function (sg) {
      if (!sg[1]) return;
      var seg = el('i', 'sw-' + sg[0]);
      seg.style.flexGrow = sg[1];
      fill.appendChild(seg);
    });
    bar.classList.add('split-bar');
    bar.appendChild(fill);
    return bar;
  }

  function renderSeries(s) {
    var domains = s.domains || [];
    var sp = domains.length > 1 ? splitDomains(s.series, domains) : null;
    renderHead(s, sp);
    var tbody = document.querySelector('#series-table tbody');
    tbody.textContent = '';
    var maxV = Math.max.apply(null, s.series.map(function (b) { return b.received; }).concat([1]));
    for (var k = s.series.length - 1; k >= 0; k--) {
      var b = s.series[k];
      var href = BASE + '/stats/' + s.period + '/' + b.key;
      var tr = tbody.insertRow();
      tr.className = 'row-link';
      tr.dataset.href = href;
      var a = el('a', null, b.label);
      a.href = href;
      tr.insertCell().appendChild(a);
      var cells = [[b.received, true]];
      if (sp) {
        sp.cols.forEach(function (c) { cells.push([c.data[k]]); });
        if (sp.hasRest) cells.push([sp.rest[k]]);
      }
      cells.push([b.accesses], [b.blocked], [b.rejected]);
      cells.forEach(function (v) {
        var td = tr.insertCell();
        td.className = 'num';
        if (v[1]) td.appendChild(el('b', null, fmt.format(v[0]))); else td.textContent = fmt.format(v[0]);
      });
      var tdB = tr.insertCell(); tdB.className = 'num muted'; tdB.textContent = bytes(b.bytes);
      var tdBar = tr.insertCell(); tdBar.className = 'num';
      tdBar.appendChild(ratioBar(b, k, Math.round(b.received * 100 / maxV), sp));
    }
    drawChart('chart-series', s.series, function (i) { location.href = BASE + '/stats/' + s.period + '/' + s.series[i].key; }, domains);
    drawChart('chart-hourly', s.hourly, function () { location.href = BASE + '/stats/day/' + s.tiles.todayKey; }, null);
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
