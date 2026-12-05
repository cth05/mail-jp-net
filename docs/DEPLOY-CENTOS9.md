# Hướng dẫn triển khai mail-jp.net trên CentOS Stream 9

Tài liệu này hướng dẫn từng bước đưa **mail-jp.net** (trang web) lên một VPS chạy CentOS Stream 9, nhận mail cho hai domain **@flashmail.pro** và **@mail-jp.net**. Cách làm giống hệt trên RHEL 9, Rocky Linux 9 và AlmaLinux 9.

Cách triển khai khuyến nghị là **Docker Compose**: một container `app` (SMTP + web + API) và một container `caddy` (HTTPS tự động bằng Let's Encrypt). Nếu không muốn dùng Docker, xem [Phụ lục B](#phụ-lục-b-cài-không-dùng-docker-systemd).

```
                 Internet
   ┌───────────────┴────────────────┐
   │ cổng 25 (SMTP)                 │ cổng 80/443 (HTTPS)
   ▼                                ▼
┌──────────────────────┐   ┌──────────────────┐
│ app (mailjp)         │◄──│ caddy            │
│  • SMTP :25          │   │  • TLS tự động   │
│  • web/API :8080     │   │  • mail-jp.net   │
│  • SQLite /data      │   └──────────────────┘
└──────────────────────┘
   nhận mail @flashmail.pro và @mail-jp.net
   thư lưu tối đa 7 ngày, tự dọn
```

## Mục lục

1. [Chuẩn bị](#1-chuẩn-bị)
2. [Cấu hình DNS](#2-cấu-hình-dns)
3. [Chuẩn bị máy chủ CentOS 9](#3-chuẩn-bị-máy-chủ-centos-9)
4. [Cài Docker CE](#4-cài-docker-ce)
5. [Lấy mã nguồn](#5-lấy-mã-nguồn)
6. [Tạo khóa Google reCAPTCHA](#6-tạo-khóa-google-recaptcha)
7. [Tạo file cấu hình .env](#7-tạo-file-cấu-hình-env)
8. [Khởi chạy](#8-khởi-chạy)
9. [Kiểm tra từng phần](#9-kiểm-tra-từng-phần)
10. [Vận hành hằng ngày](#10-vận-hành-hằng-ngày)
11. [Bảo mật khuyến nghị](#11-bảo-mật-khuyến-nghị)
12. [Xử lý sự cố](#12-xử-lý-sự-cố)
- [Phụ lục A: dùng Cloudflare](#phụ-lục-a-dùng-cloudflare)
- [Phụ lục B: cài không dùng Docker (systemd)](#phụ-lục-b-cài-không-dùng-docker-systemd)
- [Phụ lục C: chạy thử trên máy cá nhân](#phụ-lục-c-chạy-thử-trên-máy-cá-nhân)

---

## 1. Chuẩn bị

| Thứ cần có | Ghi chú |
|---|---|
| VPS CentOS Stream 9 (hoặc RHEL/Rocky/Alma 9) | Tối thiểu 1 vCPU, 1 GB RAM, 20 GB ổ đĩa. Khuyến nghị 2 vCPU, 2 GB RAM. |
| Một địa chỉ IPv4 public | Ví dụ trong tài liệu: `203.0.113.10`. Thay bằng IP thật của bạn. |
| **Cổng 25 vào (inbound) không bị chặn** | Một số nhà cung cấp chặn cổng 25. Hệ thống chỉ cần **nhận** mail (inbound), không gửi ra. Hỏi nhà cung cấp nếu không chắc. |
| Quyền quản lý DNS của `mail-jp.net` và `flashmail.pro` | Tại nhà đăng ký tên miền hoặc Cloudflare. |
| Tài khoản Google | Để tạo khóa reCAPTCHA. |

Mọi lệnh bên dưới chạy bằng `root` (hoặc thêm `sudo` phía trước).

## 2. Cấu hình DNS

Hệ thống nhận mail cho **cả hai** domain `flashmail.pro` và `mail-jp.net`. Cả hai dùng chung một máy chủ nhận mail là `mx.flashmail.pro`, nên chỉ cần **một** bản ghi A cho `mx`, rồi trỏ MX của từng domain về đó.

Tạo các bản ghi sau (thay `203.0.113.10` bằng IP VPS):

| Domain | Loại | Tên | Giá trị | Ghi chú |
|---|---|---|---|---|
| mail-jp.net | A | `@` | `203.0.113.10` | Trang web |
| mail-jp.net | A | `www` | `203.0.113.10` | Tự chuyển về `mail-jp.net` |
| flashmail.pro | A | `mx` | `203.0.113.10` | Máy chủ nhận mail `mx.flashmail.pro` |
| flashmail.pro | MX | `@` | `mx.flashmail.pro` (priority `10`) | Mail gửi tới `*@flashmail.pro` đi về VPS |
| **mail-jp.net** | **MX** | `@` | `mx.flashmail.pro` (priority `10`) | Mail gửi tới `*@mail-jp.net` cũng đi về VPS |
| flashmail.pro | TXT | `@` | `v=spf1 -all` | Domain không gửi mail, chống giả mạo người gửi |
| mail-jp.net | TXT | `@` | `v=spf1 -all` | Như trên |
| flashmail.pro | TXT | `_dmarc` | `v=DMARC1; p=reject` | Chống giả mạo (khuyến nghị) |
| mail-jp.net | TXT | `_dmarc` | `v=DMARC1; p=reject` | Như trên |
| flashmail.pro | CAA | `@` | `0 issue "letsencrypt.org"` | Chỉ Let's Encrypt được cấp chứng chỉ (khuyến nghị mạnh, xem bên dưới) |
| mail-jp.net | CAA | `@` | `0 issue "letsencrypt.org"` | Như trên |

> **Quan trọng khi cho `mail-jp.net` nhận mail.** Sau khi trỏ MX, *mọi* thư gửi tới `@mail-jp.net` đều vào hệ thống hộp thư tạm, và ai biết địa chỉ đều đọc được. Vì vậy:
> - Nếu `mail-jp.net` đang dùng email thật (Google Workspace, Zoho…), bản ghi MX cũ sẽ bị thay thế: đừng dùng địa chỉ `@mail-jp.net` cho tài khoản quan trọng (nhà đăng ký tên miền, Cloudflare, VPS…). Nếu domain đang gửi mail qua dịch vụ khác thì **không** thêm `v=spf1 -all`; mỗi domain chỉ được có một bản ghi SPF.
> - Một số tổ chức cấp chứng chỉ (CA) xác minh quyền sở hữu domain bằng cách gửi mail tới `admin@`, `administrator@`, `webmaster@`, `hostmaster@`, `postmaster@`. Ứng dụng đã **chặn người dùng mở các hộp thư này** (biến `RESERVED_MAILBOXES`; thư vẫn nhận và admin xem được). Bản ghi **CAA** ở trên chặn thêm một lớp: chỉ Let's Encrypt (không xác minh qua email) được cấp chứng chỉ cho domain. **Nếu dùng Cloudflare**, lớp CAA này chỉ có tác dụng khi đã tắt *Universal SSL*, xem [Phụ lục A](#phụ-lục-a-dùng-cloudflare).
> - Không cần bản ghi A riêng cho `mx.mail-jp.net`: MX của `mail-jp.net` trỏ thẳng sang `mx.flashmail.pro`.

> Nếu dùng Cloudflare: bản ghi `mx.flashmail.pro` **bắt buộc** để chế độ *DNS only* (đám mây xám), vì Cloudflare không chuyển tiếp SMTP. Bản ghi MX của `mail-jp.net` vẫn hoạt động kể cả khi `mail-jp.net` bật proxy (đám mây cam), vì nó trỏ tới `mx.flashmail.pro`. Xem thêm [Phụ lục A](#phụ-lục-a-dùng-cloudflare).

Kiểm tra sau vài phút (chạy ở máy nào cũng được):

```bash
dig +short A mail-jp.net
dig +short MX flashmail.pro
dig +short MX mail-jp.net
dig +short A mx.flashmail.pro
dig +short CAA mail-jp.net
```

Kết quả mong muốn: `203.0.113.10`, `10 mx.flashmail.pro.`, `10 mx.flashmail.pro.`, `203.0.113.10` và **chỉ một dòng** `0 issue "letsencrypt.org"`. Nếu dòng CAA còn liệt kê thêm `pki.goog`, `ssl.com`, `sectigo.com`… thì Cloudflare đang tự thêm CAA (xem Phụ lục A).

## 3. Chuẩn bị máy chủ CentOS 9

### 3.1. Cập nhật và cài công cụ

```bash
dnf -y update
dnf -y install git curl tar nmap-ncat bind-utils policycoreutils-python-utils
dnf -y install epel-release && dnf -y install swaks   # công cụ gửi mail thử
timedatectl set-timezone Asia/Ho_Chi_Minh
hostnamectl set-hostname mx.flashmail.pro
```

### 3.2. Gỡ Postfix (nếu có)

Bản cài CentOS thường có sẵn Postfix chiếm cổng 25, khiến app không mở được cổng:

```bash
ss -ltnp | grep ':25 ' || echo "cổng 25 đang trống"
systemctl disable --now postfix 2>/dev/null; dnf -y remove postfix 2>/dev/null || true
```

### 3.3. Tường lửa firewalld

```bash
systemctl enable --now firewalld
firewall-cmd --permanent --add-service=ssh
firewall-cmd --permanent --add-service=smtp      # 25
firewall-cmd --permanent --add-service=http      # 80 (Let's Encrypt + chuyển hướng)
firewall-cmd --permanent --add-service=https     # 443
firewall-cmd --permanent --add-port=443/udp      # HTTP/3
firewall-cmd --reload
firewall-cmd --list-all
```

> Lưu ý: cổng do Docker publish (`ports:` trong `docker-compose.yml`) được Docker tự mở và **không bị firewalld chặn**. Vì vậy cổng nội bộ `8080` của app không được publish ra ngoài. Đừng thêm `8080` vào `ports:`.

### 3.4. SELinux

CentOS 9 bật SELinux ở chế độ *Enforcing*. **Hãy giữ nguyên**, không cần tắt:

```bash
getenforce        # Enforcing
```

Các volume trong `docker-compose.yml` đã có nhãn `:Z` để container được phép đọc/ghi thư mục dữ liệu khi SELinux bật.

### 3.5. (Tùy chọn) Tối ưu mạng và swap

```bash
# sau bước 5 (khi đã có mã nguồn):
cp /opt/mail-jp-net/deploy/sysctl-mailjp.conf /etc/sysctl.d/99-mailjp.conf && sysctl --system

# swap 2 GB cho VPS ít RAM
fallocate -l 2G /swapfile && chmod 600 /swapfile && mkswap /swapfile && swapon /swapfile
echo '/swapfile none swap sw 0 0' >> /etc/fstab
```

## 4. Cài Docker CE

CentOS 9 có sẵn Podman, dễ xung đột với Docker. Gỡ trước rồi cài Docker CE từ kho chính thức:

```bash
dnf -y remove docker docker-client docker-client-latest docker-common docker-latest \
  docker-latest-logrotate docker-logrotate docker-engine podman buildah runc 2>/dev/null || true
dnf -y install dnf-plugins-core
dnf config-manager --add-repo https://download.docker.com/linux/centos/docker-ce.repo
dnf -y install docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin
systemctl enable --now docker
docker --version && docker compose version
```

(Tùy chọn, nâng cao) Bật SELinux cho cả container để cô lập tốt hơn:

```bash
cat > /etc/docker/daemon.json <<'EOF'
{
  "selinux-enabled": true,
  "log-driver": "json-file",
  "log-opts": { "max-size": "10m", "max-file": "3" }
}
EOF
systemctl restart docker
```

## 5. Lấy mã nguồn

```bash
cd /opt
git clone https://github.com/cth05/mail-jp-net.git
cd /opt/mail-jp-net
git log --oneline -1
```

> Repo private: tạo deploy key trên VPS (`ssh-keygen -t ed25519 -f ~/.ssh/mailjp_deploy -N ""`), thêm nội dung file `.pub` vào GitHub → repo → *Settings → Deploy keys*, rồi clone bằng `GIT_SSH_COMMAND="ssh -i ~/.ssh/mailjp_deploy" git clone git@github.com:cth05/mail-jp-net.git`.

## 6. Tạo khóa Google reCAPTCHA

reCAPTCHA chặn bot dò hàng loạt hộp thư ở nút **Open inbox** (*Truy cập*).

1. Mở <https://www.google.com/recaptcha/admin/create> và đăng nhập Google.
2. **Nhãn**: `mail-jp.net`.
3. **Loại reCAPTCHA**: chọn một trong hai loại dưới đây. `RECAPTCHA_VERSION` trong `.env` phải **khớp đúng loại khoá**:

   | Loại khoá chọn trên Google | `RECAPTCHA_VERSION` | Người dùng thấy |
   |---|---|---|
   | *Thử thách (v2)* → *Hộp kiểm "Tôi không phải là người máy"* (khuyến nghị) | `v2` | Ô tích "Tôi không phải là người máy" |
   | *Dựa trên điểm số (v3)* | `v3` | Không có ô tích, chỉ có dòng chữ nhỏ về Google |

   - Đừng chọn *Huy hiệu reCAPTCHA vô hình* (v2 vô hình) hoặc *Android*: ứng dụng không hỗ trợ.
   - Sai loại (ví dụ khoá v3 nhưng `.env` để `v2`) thì ô captcha hiện **`ERROR for site owner: Invalid key type`**. Ở chế độ `v3` không có ô captcha nên lỗi không hiện trên trang (xem mục 6.1).
4. **Tên miền**: `mail-jp.net` (thêm `localhost` nếu muốn thử trên máy).
5. Bấm **Gửi**, sau đó sao chép:
   - **Khóa trang web** (site key) → `RECAPTCHA_SITE_KEY`
   - **Khóa bí mật** (secret key) → `RECAPTCHA_SECRET_KEY`

   Hai khoá phải cùng một cặp (cùng một khoá trên Google). Đổi khoá thì đổi cả hai.

> Google có thể yêu cầu gắn khóa với một dự án Google Cloud. Cứ làm theo hướng dẫn trên màn hình; khóa vẫn dùng được bình thường.
>
> VPS phải gọi được `https://www.google.com` để xác minh captcha. Nếu không gọi được, người dùng sẽ thấy lỗi *"The captcha service is unreachable…"* (Tiếng Việt: *"Không kết nối được dịch vụ captcha"*).

### 6.1. Lỗi reCAPTCHA thường gặp

**Chế độ `v2`**: lỗi cấu hình hiện bằng chữ đỏ *ERROR for site owner: …* ngay trong ô captcha trên trang chủ.

| Thông báo | Nguyên nhân | Cách sửa |
|---|---|---|
| `Invalid key type` | Loại khoá trên Google khác `RECAPTCHA_VERSION` | Xem loại khoá (bên dưới), sửa `RECAPTCHA_VERSION` cho khớp; nếu là khoá *v2 vô hình* thì tạo khoá mới loại *Hộp kiểm* |
| `Invalid domain for site key` | `mail-jp.net` chưa có trong danh sách tên miền của khoá | Thêm `mail-jp.net` vào mục *Tên miền* của khoá, đợi vài phút |
| `Invalid site key` | `RECAPTCHA_SITE_KEY` sai, thiếu ký tự, hoặc dán nhầm khoá bí mật | Sao chép lại **Khóa trang web** |

**Chế độ `v3`**: không có ô captcha và huy hiệu của Google được ẩn, nên các lỗi trên **không hiện trên trang**. Dấu hiệu: bấm **Open inbox** báo lỗi captcha (*"Could not load Google reCAPTCHA…"* hoặc *"Captcha verification failed…"*; Tiếng Việt: *"Không tải được Google reCAPTCHA…"* / *"Xác minh captcha không thành công"*), và Console của trình duyệt (F12) có lỗi của reCAPTCHA (ví dụ `reCAPTCHA v3 lỗi: …` hoặc `Invalid key type`). Vì vậy đừng coi việc trang không báo lỗi là đã sửa xong: hãy thử bấm **Open inbox**.

Lỗi về khoá bí mật (chung cho cả hai chế độ, ô captcha vẫn hiện bình thường):

| Hiện tượng | Nguyên nhân | Cách sửa |
|---|---|---|
| Bấm **Open inbox** báo *"The captcha service is unreachable…"* (vi: *"Không kết nối được dịch vụ captcha"*), log có `Google từ chối RECAPTCHA_SECRET_KEY` | Khoá bí mật sai (Google không nhận ra) | Chép lại **Khóa bí mật** của đúng khoá đang dùng |
| Lần nào bấm **Open inbox** cũng báo *"Captcha verification failed…"* (vi: *"Xác minh captcha không thành công"*), log có `captcha sai` kèm `invalid-input-response` | Khoá bí mật là của một khoá khác, không cùng cặp với site key | Chép cả **Khóa trang web** và **Khóa bí mật** từ cùng một khoá |

Xem loại của khoá đang dùng: mở <https://www.google.com/recaptcha/admin>, chọn trang `mail-jp.net`, bấm biểu tượng **Cài đặt** (bánh răng). Dòng *Loại reCAPTCHA* ghi *v2 Hộp kiểm*, *v2 Vô hình* hoặc *v3*. Nếu khoá được quản lý trong Google Cloud Console (*Security → reCAPTCHA*): khoá *dựa trên điểm số* là `v3`, khoá *thử thách hộp kiểm* là `v2`. Không đổi được loại của một khoá đã tạo; muốn loại khác thì tạo khoá mới.

Ứng dụng đang chạy với chế độ nào thì xem ở trang quản trị → **Cài đặt** → *Google reCAPTCHA* (có ghi loại khoá cần dùng và site key), hoặc dòng log khởi động `"recaptcha":"v2 — …"`.

Sửa `.env` xong, áp dụng bằng:

```bash
cd /opt/mail-jp-net/deploy
docker compose up -d app        # tạo lại container với .env mới ("restart" KHÔNG đọc lại .env)
./ops.sh logs app 20 | grep -i recaptcha
```

Cài theo Phụ lục B (systemd): sửa `/etc/mailjp/mailjp.env`, rồi `systemctl restart mailjp && journalctl -u mailjp -n 20 | grep -i recaptcha`.

Kết quả phải có dòng `"recaptcha":"v2 — …"` (hoặc `v3 — …`). Nếu thấy `lỗi: RECAPTCHA_…` thì giá trị trong `.env` không hợp lệ (dòng lỗi ghi rõ lý do) và app chưa chạy. Cuối cùng tải lại trang chủ (Ctrl+F5) và thử bấm **Truy cập**.

## 7. Tạo file cấu hình .env

```bash
cd /opt/mail-jp-net/deploy
cp .env.example .env
chmod 600 .env
```

### 7.1. Build image và tạo các bí mật

```bash
docker compose build app

openssl rand -hex 32                                # → SESSION_SECRET
openssl rand -hex 32                                # → API_KEY
docker compose run --rm app mailjp hash-password    # nhập mật khẩu admin (≥ 10 ký tự) → ADMIN_PASSWORD_HASH
```

### 7.2. Điền vào .env

```bash
vi .env
```

Các dòng quan trọng:

```ini
SESSION_SECRET=3f9c...(64 ký tự hex)
API_KEY=a71e...(64 ký tự hex)
ADMIN_PASSWORD_HASH='$2a$12$....'      # giữ dấu nháy đơn vì có ký tự $

# RECAPTCHA_VERSION khớp loại khoá ở mục 6: v2 = Hộp kiểm, v3 = Dựa trên điểm số
RECAPTCHA_VERSION=v2
RECAPTCHA_SITE_KEY=6Lc...
RECAPTCHA_SECRET_KEY=6Lc...

SITE_NAME=mail-jp.net
SITE_URL=https://mail-jp.net
MAIL_DOMAINS=flashmail.pro,mail-jp.net    # domain đầu là mặc định khi chỉ ghi phần tên (API admin)
SMTP_HOSTNAME=mx.flashmail.pro

ADMIN_PATH=/quan-tri-7f3a              # nên đổi thành chuỗi khó đoán
TZ=Asia/Ho_Chi_Minh
```

Ý nghĩa các biến khác (giữ mặc định nếu không có nhu cầu riêng):

| Biến | Mặc định | Ý nghĩa |
|---|---|---|
| `MAIL_RETENTION` | `7d` | Thời gian giữ thư; quá hạn thì tự xoá |
| `CLEANUP_INTERVAL` | `10m` | Chu kỳ chạy tác vụ dọn thư |
| `MAX_PER_MAILBOX` | `200` | Mỗi hộp thư chỉ giữ 200 thư mới nhất |
| `MAX_MESSAGE_BYTES` | `10485760` | Thư lớn hơn 10 MB bị từ chối |
| `MAX_DB_MB` | `10240` | DB vượt 10 GB thì SMTP tạm từ chối (452) cho tới khi dọn bớt |
| `ACCESS_PER_MINUTE` | `6` | Số lần bấm **Open inbox** mỗi IP mỗi phút |
| `MAILBOXES_PER_HOUR` | `20` | Số hộp thư *khác nhau* một IP được mở mỗi giờ (chống quét) |
| `API_PER_MINUTE` | `120` | Số request API hộp thư mỗi IP mỗi phút |
| `TOKEN_TTL` | `24h` | Sau khi qua captcha, trình duyệt xem được hộp thư trong 24 giờ |
| `ADMIN_API_ALLOW_IPS` | (rỗng) | Chỉ các IP/dải này gọi được REST API admin, ví dụ `203.0.113.5,198.51.100.0/24` |
| `STATS_RETENTION` | `730d` | Giữ số liệu thống kê 2 năm |
| `SUPPORT_URL` | `https://zalo.me/0584686368` | Liên kết nút hỗ trợ Zalo ở góc phải dưới trang người dùng. Đặt `-` để ẩn nút. Chỉ nhận liên kết `http(s)://` |
| `RESERVED_MAILBOXES` | `admin,administrator,webmaster,hostmaster,postmaster,abuse,security,root` | Tên hộp thư dành riêng: vẫn nhận thư (admin xem được) nhưng người dùng không mở được trên trang chính. Chỉ ghi phần tên trước `@`, áp dụng cho mọi domain. Giá trị tự đặt **thay thế** danh sách mặc định (không cộng thêm), nên hãy giữ 5 tên đầu. Đặt `-` để tắt (không khuyến nghị) |

> `ADMIN_PASSWORD_HASH` và `API_KEY` trong `.env` chỉ là **giá trị ban đầu**. Sau khi đổi mật khẩu hoặc tạo API key mới trong trang quản trị, giá trị trong DB được dùng.

### 7.3. Kiểm tra Caddyfile

`deploy/Caddyfile` đã cấu hình sẵn `mail-jp.net` và `www.mail-jp.net`. Nếu muốn nhận email thông báo từ Let's Encrypt, bỏ dấu `#` ở dòng `email` trong khối `{ }` đầu file.

## 8. Khởi chạy

```bash
cd /opt/mail-jp-net/deploy
mkdir -p data && chown 65532:65532 data     # app chạy bằng user không phải root (uid 65532)
docker compose up -d --build
docker compose ps
docker compose logs -f app                  # Ctrl+C để thoát
```

Log khởi động đúng sẽ có dòng:

```
{"level":"INFO","msg":"mailjp đã khởi động","smtp":":25","http":":8080","domains":["flashmail.pro","mail-jp.net"],"recaptcha":"v2 — cần khoá loại “Thử thách (v2) → Hộp kiểm Tôi không phải là người máy”",...}
```

Caddy cần khoảng 10–60 giây để lấy chứng chỉ HTTPS lần đầu (`docker compose logs caddy`).

## 9. Kiểm tra từng phần

### 9.1. Trang web

```bash
curl -s https://mail-jp.net/healthz          # {"status":"ok"}
```

Mở <https://mail-jp.net>, nhập **đầy đủ địa chỉ** (ví dụ `thu-nghiem-123@flashmail.pro`), tick captcha rồi bấm **Open inbox** (giao diện mặc định tiếng Anh; chọn Tiếng Việt thì nút là *Truy cập*). Chỉ nhập tên, hoặc domain khác hai domain trên, trang báo *Wrong email* (*Email sai*).

### 9.2. Gửi mail thử

Từ VPS (gửi vào cổng 25 trên chính máy):

```bash
swaks --to thu-nghiem-123@flashmail.pro --server 127.0.0.1 \
  --header "Subject: Mã xác minh 482913" --body "Xin chào, mã của bạn là 482913"
swaks --to thu-nghiem-123@mail-jp.net --server 127.0.0.1 \
  --header "Subject: Thư thử cho mail-jp.net" --body "Xin chào"
```

Trang hộp thư đang mở sẽ hiện ngay popup **New email** (*Thư mới*) kèm âm thanh.

Thử phần **xoá URL**: gửi thư có liên kết rồi so sánh trang người dùng với trang quản trị.

```bash
swaks --to thu-nghiem-123@flashmail.pro --server 127.0.0.1 \
  --header "Subject: Xác minh tại https://example.com/verify ngay" \
  --body "Mã 482913. Bấm https://example.com/verify?x=1 hoặc www.example.com"
```

Trang người dùng hiện tiêu đề *Xác minh tại ngay* và thân thư *Mã 482913. Bấm hoặc*: URL bị xoá hẳn, không có dấu hiệu gì. Trang quản trị (mục 9.3) và REST API (mục 9.4) vẫn thấy đủ `https://example.com/verify?x=1`.

Lưu ý `thu-nghiem-123@flashmail.pro` và `thu-nghiem-123@mail-jp.net` là **hai hộp thư khác nhau**: muốn xem hộp thư thứ hai, bấm **Log out** rồi nhập đầy đủ địa chỉ đó.

Từ bên ngoài: dùng Gmail/Outlook gửi thư tới `thu-nghiem-123@flashmail.pro` và `thu-nghiem-123@mail-jp.net`. Nếu không nhận được, kiểm tra cổng 25 từ một máy khác:

```bash
nc -vz mx.flashmail.pro 25        # phải thấy "Connected"
```

Gửi tới domain khác phải bị từ chối:

```bash
swaks --to abc@gmail.com --server 127.0.0.1     # <** 550 5.1.1 mailbox domain not served here
```

### 9.3. Trang quản trị

Mở `https://mail-jp.net/quan-tri-7f3a` (theo `ADMIN_PATH`) và đăng nhập bằng mật khẩu đã tạo ở bước 7.1. Ở đó có:

- **Tổng quan**: số thư hôm nay/tuần/tháng, biểu đồ theo ngày, tuần, tháng; cột thư nhận chia màu theo từng domain (`@flashmail.pro`, `@mail-jp.net`). Bấm vào cột hoặc dòng để xem chi tiết từng ngày (theo giờ) hoặc từng tuần/tháng (theo ngày), kèm bảng *Thư nhận theo domain* và danh sách thư của khoảng đó.
- **Tất cả thư**: tìm theo người nhận, người gửi, tiêu đề, domain nhận, khoảng ngày; xem HTML, văn bản, mã nguồn; tải `.eml` và tệp đính kèm; xoá thư.
- **Hộp thư**: mọi hộp thư đang có thư, lọc được theo domain.
- **REST API**: tài liệu API ẩn cho admin.
- **Cài đặt**: đổi mật khẩu, tạo API key mới.

### 9.4. REST API ẩn

```bash
KEY=<API_KEY trong .env>
curl -s -H "X-API-Key: $KEY" 'https://mail-jp.net/api/admin/v1/messages?email=thu-nghiem-123'
# {"status":"ok","email":"thu-nghiem-123@flashmail.pro","count":1,"messages":[...]}   ← chỉ ghi tên = domain đầu tiên
curl -s -H "X-API-Key: $KEY" 'https://mail-jp.net/api/admin/v1/messages?email=thu-nghiem-123@mail-jp.net'
# {"status":"ok","email":"thu-nghiem-123@mail-jp.net","count":1,"messages":[...]}

curl -s 'https://mail-jp.net/api/admin/v1/messages?email=thu-nghiem-123'
# 404 page not found   ← thiếu/sai key: trả 404 giống đường dẫn không tồn tại
```

Có thể chờ thư mới bằng long-poll: thêm `&since=<id lớn nhất đã có>&wait=25`. Danh sách đầy đủ có trong trang quản trị → **REST API**.

## 10. Vận hành hằng ngày

Script `deploy/ops.sh` gom các thao tác thường dùng:

```bash
cd /opt/mail-jp-net/deploy
./ops.sh status            # trạng thái, RAM, ổ đĩa, dung lượng DB
./ops.sh logs app 200      # 200 dòng log cuối của app
./ops.sh restart app
./ops.sh health
```

### 10.1. Cập nhật phiên bản mới

```bash
cd /opt/mail-jp-net/deploy
./ops.sh deploy            # git pull + build lại app + chờ healthy (Caddy vẫn chạy)
./ops.sh deploy-all        # dùng khi có thay đổi Caddyfile hoặc docker-compose.yml
```

**Thời gian build.** Docker giữ lại bộ nhớ đệm build của Go giữa các lần deploy (cache mount của BuildKit, có sẵn từ Docker 23). Lần build đầu tiên phải dịch toàn bộ, nhất là SQLite thuần Go: trên VPS 1–2 vCPU mất vài phút. Các lần sau chỉ dịch lại phần code thay đổi (nâng cấp một thư viện thì dịch lại thư viện đó), thường xong trong khoảng nửa phút. Cuối lệnh, `ops.sh` in tổng thời gian deploy.

Đừng chạy `docker builder prune` hay `docker system prune -a` nếu ổ đĩa còn đủ chỗ: các lệnh này xoá luôn bộ nhớ đệm, và lần deploy kế tiếp lại phải dịch toàn bộ. Bộ nhớ đệm chỉ chiếm vài trăm MB; xem bằng `docker buildx du`.

### 10.2. Tự dọn thư sau 7 ngày

App tự chạy tác vụ dọn mỗi `CLEANUP_INTERVAL` (10 phút): xoá thư có thời điểm nhận cũ hơn `MAIL_RETENTION` (7 ngày), sau đó trả lại dung lượng trống cho ổ đĩa. Không cần cron. Số liệu thống kê (số thư theo ngày/tuần/tháng) vẫn được giữ sau khi thư bị xoá.

Muốn giữ thư 3 ngày: đặt `MAIL_RETENTION=3d` trong `.env`, rồi chạy `docker compose up -d app`.

### 10.3. Sao lưu hằng ngày

```bash
cp /opt/mail-jp-net/deploy/systemd/mailjp-backup.service /opt/mail-jp-net/deploy/systemd/mailjp-backup.timer /etc/systemd/system/
systemctl daemon-reload
systemctl enable --now mailjp-backup.timer
systemctl list-timers | grep mailjp
```

Bản sao lưu nằm ở `/root/backups/mailjp-backup-YYYYMMDD-HHMMSS.db.gz`; hệ thống giữ 14 bản gần nhất. Sao lưu ngay bằng tay: `./ops.sh backup`.

Khôi phục:

```bash
cd /opt/mail-jp-net/deploy
docker compose stop app
rm -f data/mailjp.db-wal data/mailjp.db-shm
gunzip -c /root/backups/mailjp-backup-20261204-030000.db.gz > data/mailjp.db
chown 65532:65532 data/mailjp.db
docker compose start app
```

### 10.4. Đổi mật khẩu và API key

Vào trang quản trị → **Cài đặt**:

- **Đổi mật khẩu**: các phiên đăng nhập khác bị đăng xuất.
- **Tạo API key mới**: key chỉ hiện một lần; key cũ hết hiệu lực ngay.

### 10.5. Quên mật khẩu admin

```bash
cd /opt/mail-jp-net/deploy
docker compose run --rm app mailjp hash-password     # tạo hash mới, dán vào ADMIN_PASSWORD_HASH trong .env
docker compose run --rm app mailjp reset-password    # ghi đè vào DB
docker compose restart app
```

Tương tự cho API key: sửa `API_KEY` trong `.env`, chạy `docker compose run --rm app mailjp reset-apikey`, rồi `docker compose restart app`.

### 10.6. Thêm hoặc bớt domain nhận mail

1. Tạo bản ghi MX của domain mới trỏ về `mx.flashmail.pro`, kèm SPF/DMARC/CAA như mục 2.
2. Sửa `.env`: `MAIL_DOMAINS=flashmail.pro,mail-jp.net,domain-moi.com`. Domain đầu tiên là mặc định khi chỉ ghi phần tên (API admin).
3. `docker compose up -d app`.

Trang chủ tự thêm domain mới vào tiêu đề và gợi ý ô nhập, và nhận địa chỉ của domain đó (địa chỉ domain khác bị báo *Email sai*); trang quản trị tự thêm cột và màu cho domain mới (hai domain đầu có màu riêng, từ domain thứ ba gộp vào nhóm *Khác* trên biểu đồ nhưng vẫn có cột riêng trong bảng). Bỏ một domain khỏi `MAIL_DOMAINS` thì SMTP ngừng nhận cho domain đó; thư cũ vẫn xem được trong trang quản trị tới khi hết hạn lưu. Số liệu theo domain bắt đầu được ghi từ phiên bản này; thư nhận trước đó hiện là *Chưa phân loại*.

## 11. Bảo mật khuyến nghị

- Đặt `ADMIN_PATH` khó đoán. Nếu admin dùng IP cố định, bật khối `@admin_block` trong `Caddyfile` để chỉ IP đó vào được trang quản trị.
- Đặt `ADMIN_API_ALLOW_IPS` nếu tool gọi API chạy từ IP cố định.
- Đăng nhập sai 5 lần thì IP bị khoá 15 phút; nên cài thêm `fail2ban` cho SSH.
- Tắt đăng nhập SSH bằng mật khẩu: `PasswordAuthentication no` trong `/etc/ssh/sshd_config`, rồi `systemctl restart sshd`.
- Không publish cổng `8080`; không tắt captcha trên môi trường thật.
- Trang người dùng không bao giờ nhận URL trong nội dung thư: máy chủ xoá trước khi trả về, nên gọi thẳng API `/api/inbox` cũng không lấy được. CSP của trang chỉ cho tải ảnh/font của chính site, ảnh nhúng `data:` và ảnh nút Zalo, nên thư không tải được gì từ ngoài (không lộ IP người đọc cho bên gửi). Tệp đính kèm nhị phân (PDF, ảnh, Word/Excel, ZIP…) không sửa được nên vẫn tải về nguyên bản. Admin luôn thấy thư nguyên vẹn.
- Ai biết địa chỉ hộp thư đều xem được thư sau khi qua captcha. Đây là bản chất của dịch vụ mail tạm, nên nhắc người dùng chọn tên khó đoán.

## 12. Xử lý sự cố

| Hiện tượng | Nguyên nhân thường gặp | Cách xử lý |
|---|---|---|
| `docker compose up` báo `address already in use` cổng 25 | Postfix đang chạy | Mục 3.2 |
| Không nhận được mail từ Gmail | Sai MX, cổng 25 bị chặn, hoặc `mx` đang bật proxy Cloudflare | `dig MX flashmail.pro`, `dig MX mail-jp.net`, `nc -vz mx.flashmail.pro 25` từ máy ngoài, xem `./ops.sh logs app` |
| `@flashmail.pro` nhận được nhưng `@mail-jp.net` thì không | Thiếu MX của `mail-jp.net`, hoặc `.env` chưa có `mail-jp.net` | `dig +short MX mail-jp.net` phải ra `10 mx.flashmail.pro.`; log khởi động phải có `"domains":["flashmail.pro","mail-jp.net"]` |
| Log có `smtp rcpt rejected` | Thư gửi tới domain không có trong `MAIL_DOMAINS` | Sửa `MAIL_DOMAINS` |
| Người dùng thấy *"Tên hộp thư này được dành riêng…"* | Tên nằm trong `RESERVED_MAILBOXES` (admin, postmaster…) | Bình thường. Admin xem thư của các hộp này ở mục **Tất cả thư** |
| SMTP trả `452 temporarily out of storage` | DB vượt `MAX_DB_MB` | Tăng `MAX_DB_MB`, giảm `MAIL_RETENTION` hoặc thêm ổ đĩa |
| Caddy không lấy được chứng chỉ | DNS chưa trỏ đúng, cổng 80/443 bị chặn | `docker compose logs caddy`, kiểm tra DNS và firewalld |
| App khởi động lỗi `permission denied` với `/data` | Thư mục `data` chưa đổi chủ | `chown -R 65532:65532 /opt/mail-jp-net/deploy/data` |
| Bị chặn ghi dù đã `chown` (SELinux) | Thiếu nhãn `:Z` hoặc nhãn hỏng | `ausearch -m avc -ts recent`; `chcon -Rt container_file_t deploy/data` |
| Ô captcha báo *ERROR for site owner: Invalid key type* | Loại khoá Google khác `RECAPTCHA_VERSION` | Mục 6.1 |
| Người dùng thấy *"The captcha service is unreachable…"* (vi: *"Không kết nối được dịch vụ captcha"*) | VPS không gọi được `www.google.com`, hoặc khoá bí mật sai (log có `Google từ chối RECAPTCHA_SECRET_KEY`) | `curl -I https://www.google.com` trên VPS; mục 6.1 |
| Người dùng luôn thấy *"Captcha verification failed…"* (vi: *"Xác minh captcha không thành công"*) | Khoá bí mật không cùng cặp với site key (log `captcha sai` có `invalid-input-response`), hoặc điểm v3 thấp hơn `RECAPTCHA_MIN_SCORE` | Mục 6.1 |
| Chế độ `v3`: bấm **Open inbox** báo *"Could not load Google reCAPTCHA…"* (vi: *"Không tải được Google reCAPTCHA"*) | Khoá không phải loại v3, sai tên miền, hoặc trình chặn quảng cáo | Console (F12) của trình duyệt; xem loại khoá ở mục 6.1 |
| Người dùng thấy *"Bạn thao tác quá nhanh…"* hoặc *"Bạn đã mở quá nhiều hộp thư khác nhau…"* | Rate limit theo IP (chống quét) | Tăng `ACCESS_PER_MINUTE` / `MAILBOXES_PER_HOUR` nếu nhiều người dùng chung IP |
| Mọi người bị coi là cùng một IP | Đứng sau proxy/CDN khác | Xem [Phụ lục A](#phụ-lục-a-dùng-cloudflare) |
| Người dùng báo thư "mất link xác minh", nút trong thư bấm không được | Trang người dùng cố ý xoá mọi URL (`https://…`, `www.…`, tên miền) | Bình thường. Mã xác minh dạng số vẫn hiện; admin xem link đầy đủ ở **Tất cả thư** hoặc REST API |
| Quên mật khẩu admin | | Mục 10.5 |
| App `unhealthy` | Lỗi cấu hình `.env` | `docker compose logs app` sẽ ghi rõ biến nào sai |

---

## Phụ lục A: dùng Cloudflare

- `mx.flashmail.pro`: **DNS only** (đám mây xám). Bắt buộc.
- Bản ghi MX của `flashmail.pro` và `mail-jp.net`: Cloudflare luôn để DNS only, chỉ cần trỏ đúng về `mx.flashmail.pro`. Đừng để `mail-jp.net` thiếu MX rồi trông vào bản ghi A: khi bật proxy, A trỏ về IP Cloudflare và mail sẽ không tới.
- Bản ghi CAA: khi *Universal SSL* đang bật (mặc định, kể cả khi mọi bản ghi để DNS only) mà domain có bản ghi CAA, Cloudflare **tự thêm CAA cho các CA nó dùng** (Let's Encrypt, Google Trust Services, SSL.com, Sectigo). Các bản ghi này không hiện trong dashboard nhưng có trong `dig`. Vì vậy CAA `letsencrypt.org` không còn giới hạn được CA, và có CA trong số đó cho phép xác minh domain bằng email `admin@…`.
  - Mọi bản ghi của domain đều DNS only (khuyến nghị, Caddy tự lấy chứng chỉ): vào **SSL/TLS → Edge Certificates → Disable Universal SSL** cho cả `mail-jp.net` và `flashmail.pro`. Sau đó `dig +short CAA mail-jp.net` chỉ còn `0 issue "letsencrypt.org"`.
  - Có bản ghi bật proxy (đám mây cam): Cloudflare cần Universal SSL để phục vụ HTTPS nên **không tắt được**. Khi đó `RESERVED_MAILBOXES` là lớp bảo vệ duy nhất, đừng tắt hoặc bớt các tên `admin`, `administrator`, `webmaster`, `hostmaster`, `postmaster`.
- `mail-jp.net`: khuyến nghị **DNS only**. Caddy tự lấy chứng chỉ, IP người dùng chính xác.
- Nếu muốn bật proxy (đám mây cam) cho `mail-jp.net`:
  0. Nếu đã tắt Universal SSL ở trên: bật lại (**SSL/TLS → Edge Certificates → Enable Universal SSL**) và đợi chứng chỉ biên ở trạng thái *Active* rồi mới bật proxy, nếu không HTTPS sẽ lỗi ở Cloudflare. Từ lúc này `RESERVED_MAILBOXES` là lớp bảo vệ duy nhất cho `mail-jp.net` (xem ghi chú CAA ở trên).
  1. Cloudflare → SSL/TLS → chế độ **Full (strict)**.
  2. Thêm vào khối `{ }` đầu `Caddyfile` để Caddy chỉ tin header IP từ Cloudflare (lấy danh sách mới nhất tại <https://www.cloudflare.com/ips/>):
     ```
     servers {
         trusted_proxies static 173.245.48.0/20 103.21.244.0/22 103.22.200.0/22 103.31.4.0/22 141.101.64.0/18 108.162.192.0/18 190.93.240.0/20 188.114.96.0/20 197.234.240.0/22 198.41.128.0/17 162.158.0.0/15 104.16.0.0/13 104.24.0.0/14 172.64.0.0/13 131.0.72.0/22 2400:cb00::/32 2606:4700::/32 2803:f800::/32 2405:b500::/32 2405:8100::/32 2a06:98c0::/29 2c0f:f248::/32
         client_ip_headers CF-Connecting-IP
     }
     ```
  3. Trong khối `mail-jp.net { ... }`, thêm `request_header X-Real-IP {client_ip}`.
  4. Trong `.env`: `REAL_IP_HEADER=X-Real-IP`, sau đó chạy `./ops.sh deploy-all`.

## Phụ lục B: cài không dùng Docker (systemd)

### B.1. Cài Go và build

```bash
curl -LO https://go.dev/dl/go1.26.0.linux-amd64.tar.gz
rm -rf /usr/local/go && tar -C /usr/local -xzf go1.26.0.linux-amd64.tar.gz
export PATH=$PATH:/usr/local/go/bin

cd /opt/mail-jp-net
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /usr/local/bin/mailjp ./cmd/mailjp
restorecon -v /usr/local/bin/mailjp
```

### B.2. User, cấu hình và dịch vụ

```bash
useradd --system --no-create-home --shell /sbin/nologin mailjp
mkdir -p /etc/mailjp
cp /opt/mail-jp-net/deploy/.env.example /etc/mailjp/mailjp.env
vi /etc/mailjp/mailjp.env                 # điền như mục 7.2, nhưng KHÔNG để chú thích "# …" ở cuối dòng giá trị
chown root:mailjp /etc/mailjp/mailjp.env && chmod 640 /etc/mailjp/mailjp.env

cp /opt/mail-jp-net/deploy/systemd/mailjp.service /etc/systemd/system/
systemctl daemon-reload
systemctl enable --now mailjp
systemctl status mailjp
journalctl -u mailjp -f
```

> systemd (`EnvironmentFile=`) chỉ bỏ qua dòng **bắt đầu** bằng `#`; phần `# …` ở cuối một dòng giá trị (như các ví dụ ở mục 7.2) sẽ bị tính vào giá trị. Xoá các chú thích cuối dòng đó khi điền `mailjp.env`.

Dịch vụ nghe cổng 25 (nhờ `CAP_NET_BIND_SERVICE`, không cần root) và `127.0.0.1:8080`. Dữ liệu nằm ở `/var/lib/mailjp/mailjp.db`. Tạo hash mật khẩu bằng `mailjp hash-password`.

### B.3. Caddy

```bash
dnf -y install 'dnf-command(copr)'
dnf -y copr enable @caddy/caddy
dnf -y install caddy
cp /opt/mail-jp-net/deploy/Caddyfile /etc/caddy/Caddyfile
sed -i 's/reverse_proxy app:8080/reverse_proxy 127.0.0.1:8080/' /etc/caddy/Caddyfile
systemctl enable --now caddy
```

Nếu SELinux chặn Caddy kết nối tới app (log Caddy báo `permission denied` khi proxy), chạy `setsebool -P httpd_can_network_connect 1`.

### B.4. Sao lưu

```bash
sudo -u mailjp DB_PATH=/var/lib/mailjp/mailjp.db /usr/local/bin/mailjp backup /var/lib/mailjp/backup.db
gzip -c /var/lib/mailjp/backup.db > /root/backups/mailjp-$(date +%F).db.gz && rm -f /var/lib/mailjp/backup.db
```

## Phụ lục C: chạy thử trên máy cá nhân

Cần Go 1.26:

```bash
make run
# web:        http://localhost:8080
# quản trị:   http://localhost:8080/admin   (mật khẩu: matkhau-thu-nghiem)
# SMTP:       localhost:2525 (captcha tắt vì không có key)
swaks --to test@flashmail.pro --server localhost:2525
swaks --to test@mail-jp.net --server localhost:2525
```
