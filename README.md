# mail-jp.net

Dịch vụ hộp thư tạm cho hai domain **@flashmail.pro** và **@mail-jp.net**, chạy tại **https://mail-jp.net**.

Toàn bộ hệ thống là **một file chạy Go duy nhất**: SMTP server nhận mail, trang người dùng, trang quản trị và REST API ẩn cho admin. Dữ liệu lưu trong SQLite. HTTPS do Caddy đảm nhận. Công nghệ giống dự án tham khảo [cth05/tempmail](https://github.com/cth05/tempmail).

## Tính năng

**Trang người dùng** (`/`)
- Nhập **đầy đủ địa chỉ email** (ví dụ `example@flashmail.pro` hoặc `example@mail-jp.net`) rồi bấm **Open inbox**. Gõ sai domain thì trang báo **Email sai** ngay, không gửi lên máy chủ. Nút được bảo vệ bằng **Google reCAPTCHA** (v2 hoặc v3) và **giới hạn tốc độ theo IP**: số lần truy cập mỗi phút và số hộp thư khác nhau mỗi giờ, để chặn quét hàng loạt.
- Hộp thư cập nhật tức thì bằng long-poll. Khi có thư mới, trang hiện **popup kèm âm thanh**, cập nhật số chưa đọc trên tiêu đề tab và gửi thông báo desktop (nếu người dùng cho phép).
- Xem thư HTML an toàn (iframe sandbox, không chạy script), xem bản văn bản, tải tệp đính kèm, xoá thư.
- **Không hiện URL nào trong nội dung thư**: máy chủ xoá hẳn mọi URL (`https://…`, `www.…`, `mailto:`, tên miền như `example.com/abc`) khỏi tiêu đề, tên người gửi, đoạn trích, thân thư dạng chữ và HTML, tên tệp và tệp đính kèm dạng chữ (HTML, CSV, TXT, JSON, XML/SVG, `.ics`, thư chuyển tiếp `.eml`…) trước khi gửi cho trình duyệt, kể cả khi gọi thẳng API `/api/inbox`. Không để lại dấu hay thông báo. Liên kết trở thành chữ thường, ảnh và font tải từ ngoài bị bỏ (ảnh nhúng trong thư vẫn hiện), CSP của trang chặn mọi tài nguyên ngoài. Địa chỉ email và mã xác minh được giữ nguyên. Tệp nhị phân (PDF, ảnh, Word/Excel, ZIP…) không sửa được nên tải về nguyên bản.
- **Không để email trong URL**: đường dẫn luôn là `/`, lịch sử trình duyệt và tiêu đề tab không chứa địa chỉ; nút Back và tải lại trang vẫn mở đúng hộp thư (nhớ theo từng tab, mất khi đóng tab). Liên kết kiểu cũ `/inbox/...` chuyển về trang chủ.
- Nút **Log out / Đăng xuất** màu đỏ: rời hộp thư và quên quyền truy cập trên thiết bị (mở lại phải qua captcha).
- Mặc định **tiếng Anh** cho mọi người dùng; đổi được sang Tiếng Việt / 日本語 (lựa chọn được nhớ). Các nút đều ghi rõ chức năng bằng chữ.
- Nút **hỗ trợ Zalo** ở góc phải dưới (`SUPPORT_URL`).
- Giao diện sáng/tối, hiệu ứng mượt, bố cục riêng cho điện thoại.

**Trang quản trị** (`ADMIN_PATH`, mặc định `/admin`)
- Truy cập **toàn bộ thư** trong hệ thống, **đầy đủ URL** như thư gốc: tìm theo người nhận, người gửi, tiêu đề, khoảng ngày; xem HTML, văn bản, mã nguồn; tải `.eml` và tệp đính kèm; xoá thư hoặc cả hộp thư.
- **Thống kê theo ngày / tuần / tháng** bằng biểu đồ và bảng số liệu: thư nhận (tách theo từng domain nhận), dung lượng, lượt truy cập, lượt bị chặn, thư sai domain. Lọc thư và hộp thư theo domain. Bấm vào từng cột để xem chi tiết: một ngày theo từng giờ, một tuần hoặc tháng theo từng ngày, kèm top hộp thư, top domain gửi và danh sách thư.
- Đổi mật khẩu, tạo API key mới, xem tài liệu API.

**REST API ẩn cho admin** (`/api/admin/v1`)
- Không có liên kết hay JavaScript nào phía người dùng gọi tới. Thiếu hoặc sai API key thì nhận `404 page not found`, giống hệt đường dẫn không tồn tại.
- Trả thư **nguyên vẹn, đủ URL** (không qua bộ lọc của trang người dùng).
- `GET /api/admin/v1/messages?email=abc@mail-jp.net` lấy thư theo địa chỉ email (chỉ ghi `abc` thì hiểu là `abc@flashmail.pro`). Hỗ trợ long-poll `since` + `wait` để chờ mã OTP.
- Có thể giới hạn IP bằng `ADMIN_API_ALLOW_IPS`.

**Lưu trữ**
- Thư lưu **tối đa 7 ngày** (`MAIL_RETENTION`), sau đó tự động bị xoá và dung lượng được trả lại. Số liệu thống kê vẫn được giữ.

**Bảo vệ domain**
- Các hộp thư như `admin@`, `postmaster@`, `webmaster@`… (`RESERVED_MAILBOXES`) vẫn nhận thư nhưng chỉ admin xem được, để không ai dùng hộp thư công khai nhận email xác minh quyền sở hữu domain.

## Cấu trúc

```
cmd/mailjp/            main: serve, hash-password, gen-secret, reset-password, reset-apikey, backup, healthcheck
internal/config        đọc cấu hình từ biến môi trường
internal/smtpd         SMTP server (go-smtp), chỉ nhận cho MAIL_DOMAINS
internal/mailparse     phân tích MIME (enmime), xử lý HTML, ảnh nhúng cid:
internal/db            SQLite (modernc.org/sqlite, WAL), thư, thống kê, cài đặt
internal/hub           đánh thức long-poll khi có thư mới
internal/stats         bộ đếm, gom số liệu ngày/tuần/tháng
internal/captcha       xác minh Google reCAPTCHA
internal/ratelimit     token bucket + giới hạn số hộp thư khác nhau theo IP
internal/public        trang người dùng + API hộp thư
internal/nourl         xoá URL khỏi chữ, HTML, CSS (chỉ dùng cho trang người dùng)
internal/admin         trang quản trị (HTML + Chart.js)
internal/adminapi      REST API ẩn cho admin
deploy/                docker-compose.yml, Caddyfile, .env.example, ops.sh, systemd
docs/DEPLOY-CENTOS9.md hướng dẫn triển khai trên CentOS 9
```

## Triển khai

Xem **[docs/DEPLOY-CENTOS9.md](docs/DEPLOY-CENTOS9.md)**: DNS, firewalld, SELinux, Docker, reCAPTCHA, `.env`, kiểm tra, sao lưu, xử lý sự cố.

Tóm tắt:

```bash
cd /opt/mail-jp-net/deploy
cp .env.example .env && chmod 600 .env     # điền SESSION_SECRET, API_KEY, ADMIN_PASSWORD_HASH, RECAPTCHA_*
mkdir -p data && chown 65532:65532 data
docker compose up -d --build
```

DNS cần có: `A mail-jp.net`, `A mx.flashmail.pro` → IP VPS; `MX flashmail.pro` và `MX mail-jp.net` → `mx.flashmail.pro`; nên thêm `CAA` chỉ cho phép Let's Encrypt (dùng Cloudflare thì phải tắt Universal SSL thì CAA mới có tác dụng, xem Phụ lục A). Chi tiết ở mục 2 của hướng dẫn.

## Phát triển

Cần Go 1.26.

```bash
make run      # web http://localhost:8080, admin /admin (mật khẩu: matkhau-thu-nghiem), SMTP :2525
make test     # go test -race ./...
make docker   # build image
```

Gửi thư thử: `swaks --to test@flashmail.pro --server localhost:2525` hoặc `swaks --to test@mail-jp.net --server localhost:2525`.

## Ví dụ API

```bash
KEY=...   # API key
# Lấy thư của abc@flashmail.pro, chờ tối đa 25 giây nếu chưa có thư
curl -s -H "X-API-Key: $KEY" 'https://mail-jp.net/api/admin/v1/messages?email=abc&wait=25'
# Lấy thư của abc@mail-jp.net (hộp thư khác với abc@flashmail.pro)
curl -s -H "X-API-Key: $KEY" 'https://mail-jp.net/api/admin/v1/messages?email=abc@mail-jp.net&wait=25'
# Tìm trong toàn bộ thư; domain= để chỉ lấy thư gửi tới một domain
curl -s -H "X-API-Key: $KEY" 'https://mail-jp.net/api/admin/v1/messages?q=OTP&domain=mail-jp.net&from=2026-12-01'
# Thống kê 12 tuần gần nhất
curl -s -H "X-API-Key: $KEY" 'https://mail-jp.net/api/admin/v1/stats?period=week&n=12'
```

Tài liệu đầy đủ nằm trong trang quản trị, mục **REST API**.
