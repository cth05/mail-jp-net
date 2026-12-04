// Đặt giao diện sáng/tối trước khi trang hiển thị để không bị nháy màu.
(function () {
  try {
    var t = JSON.parse(localStorage.getItem('mj.theme'));
    if (t === 'light' || t === 'dark') document.documentElement.setAttribute('data-theme', t);
  } catch (e) {}
})();
