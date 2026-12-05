// Package config đọc cấu hình của ứng dụng từ biến môi trường.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"mailjp/internal/mailaddr"
)

// DefaultReserved là danh sách tên hộp thư dành riêng mặc định (RESERVED_MAILBOXES).
const DefaultReserved = "admin,administrator,webmaster,hostmaster,postmaster,abuse,security,root"

// DefaultSupportURL là liên kết mặc định của nút hỗ trợ Zalo trên trang người dùng.
const DefaultSupportURL = "https://zalo.me/0584686368"

// DomainValidationMailboxes là các tên mà CA dùng để xác minh quyền sở hữu domain
// qua email (CA/Browser Forum Baseline Requirements 3.2.2.4.4).
var DomainValidationMailboxes = []string{"admin", "administrator", "webmaster", "hostmaster", "postmaster"}

// Config chứa toàn bộ cấu hình runtime.
type Config struct {
	SMTPAddr     string
	SMTPHostname string
	HTTPAddr     string
	DBPath       string

	SiteName    string   // tên hiển thị, ví dụ "mail-jp.net"
	SiteURL     string   // URL gốc, ví dụ "https://mail-jp.net" (dùng trong tài liệu API)
	MailDomains []string // domain nhận mail, ví dụ ["flashmail.pro", "mail-jp.net"]; domain đầu là mặc định
	// Reserved là các tên hộp thư dành riêng (admin, postmaster…): vẫn nhận thư nhưng
	// người dùng không mở được, chỉ admin xem. Chống việc dùng hộp thư công khai
	// để nhận email xác minh quyền sở hữu domain (cấp chứng chỉ, đăng ký dịch vụ…).
	Reserved  []string
	AdminPath string // đường dẫn trang quản trị, ví dụ "/admin"
	// SupportURL là liên kết của nút hỗ trợ (Zalo) ở góc phải dưới trang người dùng;
	// rỗng = ẩn nút (SUPPORT_URL=-).
	SupportURL string

	AdminPasswordHash string
	APIKey            string
	SessionSecret     string

	RecaptchaVersion   string // "v2" hoặc "v3"
	RecaptchaSiteKey   string
	RecaptchaSecretKey string
	RecaptchaMinScore  float64

	MailRetention    time.Duration // thời gian giữ mail, mặc định 7 ngày
	CleanupInterval  time.Duration
	StatsRetention   time.Duration
	MaxMessageBytes  int64
	MaxSMTPConn      int
	MaxRecipients    int
	MaxPerMailbox    int
	MaxDBBytes       int64
	MaxWait          time.Duration
	TokenTTL         time.Duration
	AccessPerMinute  int // số lần bấm "Open inbox" (Truy cập) tối đa mỗi IP mỗi phút
	MailboxesPerHour int // số hộp thư khác nhau tối đa mỗi IP mỗi giờ
	APIPerMinute     int // số request API hộp thư tối đa mỗi IP mỗi phút

	AdminAPIAllow []netip.Prefix // nếu khác rỗng: chỉ các IP này gọi được REST API admin
	RealIPHeader  string         // header chứa IP thật của client (do Caddy/Cloudflare đặt)

	Location     *time.Location
	LogLevel     slog.Level
	CookieSecure bool
}

// Load đọc cấu hình từ môi trường. requireSecrets=false dùng cho các lệnh con
// không cần đủ bí mật (ví dụ healthcheck).
func Load(requireSecrets bool) (*Config, error) {
	var errs []error
	c := &Config{
		SMTPAddr:           env("SMTP_ADDR", ":25"),
		SMTPHostname:       env("SMTP_HOSTNAME", "mx.flashmail.pro"),
		HTTPAddr:           env("HTTP_ADDR", ":8080"),
		DBPath:             env("DB_PATH", "/data/mailjp.db"),
		SiteName:           env("SITE_NAME", "mail-jp.net"),
		SiteURL:            strings.TrimRight(env("SITE_URL", "https://mail-jp.net"), "/"),
		AdminPath:          "/" + strings.Trim(env("ADMIN_PATH", "/admin"), "/"),
		AdminPasswordHash:  os.Getenv("ADMIN_PASSWORD_HASH"),
		APIKey:             os.Getenv("API_KEY"),
		SessionSecret:      os.Getenv("SESSION_SECRET"),
		RecaptchaVersion:   strings.ToLower(env("RECAPTCHA_VERSION", "v2")),
		RecaptchaSiteKey:   env("RECAPTCHA_SITE_KEY", ""),
		RecaptchaSecretKey: env("RECAPTCHA_SECRET_KEY", ""),
		RealIPHeader:       env("REAL_IP_HEADER", "X-Forwarded-For"),
	}

	for _, d := range strings.Split(env("MAIL_DOMAINS", "flashmail.pro,mail-jp.net"), ",") {
		d = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(d), "."))
		if d == "" {
			continue
		}
		if !mailaddr.ValidHost(d) {
			errs = append(errs, fmt.Errorf("MAIL_DOMAINS: %q không phải tên miền hợp lệ", d))
			continue
		}
		if slices.Contains(c.MailDomains, d) {
			continue // bỏ domain lặp lại
		}
		c.MailDomains = append(c.MailDomains, d)
	}
	if len(c.MailDomains) == 0 {
		errs = append(errs, errors.New("MAIL_DOMAINS trống"))
	}
	// SUPPORT_URL: liên kết của nút hỗ trợ (Zalo) ở trang người dùng; "-" = ẩn nút; chỉ nhận http(s).
	if v := env("SUPPORT_URL", DefaultSupportURL); v != "-" {
		if u, err := url.Parse(v); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			errs = append(errs, fmt.Errorf("SUPPORT_URL=%q phải là liên kết http(s), ví dụ %s (ghi - để ẩn nút hỗ trợ)", v, DefaultSupportURL))
		} else {
			c.SupportURL = v
		}
	}
	// Mặc định: các tên mà tổ chức cấp chứng chỉ (CA/B Baseline Requirements 3.2.2.4.4)
	// và nhà đăng ký tên miền dùng để xác minh quyền sở hữu domain. "-" = tắt.
	// Giá trị tuỳ chỉnh THAY THẾ danh sách mặc định. Chỉ ghi phần tên (trước @);
	// cho phép "admin@" (dạng hiển thị trong tài liệu), còn lại phải là tên hợp lệ,
	// vì một mục không bao giờ khớp sẽ lặng lẽ tắt cơ chế bảo vệ.
	if v := env("RESERVED_MAILBOXES", DefaultReserved); v != "-" {
		for _, l := range strings.Split(v, ",") {
			l = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(l)), "@")
			if l == "" {
				continue
			}
			if !mailaddr.ValidLocal(l) {
				errs = append(errs, fmt.Errorf("RESERVED_MAILBOXES: %q không phải tên hộp thư (chỉ ghi phần trước @, ví dụ admin)", l))
				continue
			}
			if !slices.Contains(c.Reserved, l) {
				c.Reserved = append(c.Reserved, l)
			}
		}
	}

	switch c.AdminPath {
	case "/", "/api", "/static", "/inbox", "/healthz":
		errs = append(errs, fmt.Errorf("ADMIN_PATH=%q trùng với đường dẫn của trang người dùng", c.AdminPath))
	}
	for _, ch := range c.AdminPath[1:] {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '-' || ch == '_') {
			errs = append(errs, fmt.Errorf("ADMIN_PATH=%q chỉ được chứa chữ, số, '-' và '_'", c.AdminPath))
			break
		}
	}

	if c.RecaptchaVersion != "v2" && c.RecaptchaVersion != "v3" {
		errs = append(errs, fmt.Errorf("RECAPTCHA_VERSION=%q phải là v2 (khoá hộp kiểm) hoặc v3 (khoá dựa trên điểm số); khoá v2 vô hình không được hỗ trợ", c.RecaptchaVersion))
	}
	if (c.RecaptchaSiteKey == "") != (c.RecaptchaSecretKey == "") {
		errs = append(errs, errors.New("cần điền cả RECAPTCHA_SITE_KEY và RECAPTCHA_SECRET_KEY (hoặc bỏ trống cả hai)"))
	}
	c.RecaptchaMinScore = floatEnv("RECAPTCHA_MIN_SCORE", 0.5, &errs)

	c.MailRetention = durationEnv("MAIL_RETENTION", 7*24*time.Hour, &errs)
	c.CleanupInterval = durationEnv("CLEANUP_INTERVAL", 10*time.Minute, &errs)
	c.StatsRetention = durationEnv("STATS_RETENTION", 730*24*time.Hour, &errs)
	c.MaxWait = durationEnv("MAX_WAIT", 25*time.Second, &errs)
	c.TokenTTL = durationEnv("TOKEN_TTL", 24*time.Hour, &errs)
	c.MaxMessageBytes = int64(intEnv("MAX_MESSAGE_BYTES", 10<<20, &errs))
	c.MaxSMTPConn = intEnv("MAX_SMTP_CONN", 500, &errs)
	c.MaxRecipients = intEnv("MAX_RECIPIENTS", 20, &errs)
	c.MaxPerMailbox = intEnv("MAX_PER_MAILBOX", 200, &errs)
	c.MaxDBBytes = int64(intEnv("MAX_DB_MB", 10240, &errs)) << 20
	c.AccessPerMinute = intEnv("ACCESS_PER_MINUTE", 6, &errs)
	c.MailboxesPerHour = intEnv("MAILBOXES_PER_HOUR", 20, &errs)
	c.APIPerMinute = intEnv("API_PER_MINUTE", 120, &errs)
	c.CookieSecure = boolEnv("COOKIE_SECURE", true, &errs)

	if v := env("ADMIN_API_ALLOW_IPS", ""); v != "" {
		for _, s := range strings.Split(v, ",") {
			s = strings.TrimSpace(s)
			if s == "" {
				continue
			}
			if !strings.Contains(s, "/") {
				if a, err := netip.ParseAddr(s); err == nil {
					c.AdminAPIAllow = append(c.AdminAPIAllow, netip.PrefixFrom(a, a.BitLen()))
					continue
				}
			}
			p, err := netip.ParsePrefix(s)
			if err != nil {
				errs = append(errs, fmt.Errorf("ADMIN_API_ALLOW_IPS: %q: %w", s, err))
				continue
			}
			c.AdminAPIAllow = append(c.AdminAPIAllow, p.Masked())
		}
	}

	tz := env("TZ", "Asia/Ho_Chi_Minh")
	loc, err := time.LoadLocation(tz)
	if err != nil {
		errs = append(errs, fmt.Errorf("TZ=%q: %w", tz, err))
		loc = time.UTC
	}
	c.Location = loc

	if err := c.LogLevel.UnmarshalText([]byte(env("LOG_LEVEL", "info"))); err != nil {
		errs = append(errs, fmt.Errorf("LOG_LEVEL: %w", err))
	}

	if requireSecrets {
		if c.AdminPasswordHash == "" {
			errs = append(errs, errors.New("thiếu ADMIN_PASSWORD_HASH"))
		}
		if len(c.APIKey) < 16 {
			errs = append(errs, errors.New("API_KEY trống hoặc ngắn hơn 16 ký tự"))
		}
		if len(c.SessionSecret) < 32 {
			errs = append(errs, errors.New("SESSION_SECRET trống hoặc ngắn hơn 32 ký tự"))
		}
	}
	if c.MaxWait <= 0 || c.MailRetention <= 0 || c.CleanupInterval <= 0 || c.TokenTTL <= 0 {
		errs = append(errs, errors.New("MAIL_RETENTION, CLEANUP_INTERVAL, MAX_WAIT, TOKEN_TTL phải lớn hơn 0"))
	}
	return c, errors.Join(errs...)
}

// CaptchaEnabled cho biết đã cấu hình Google reCAPTCHA hay chưa.
func (c *Config) CaptchaEnabled() bool { return c.RecaptchaSecretKey != "" }

// CaptchaMode mô tả chế độ reCAPTCHA đang chạy, kèm loại khoá Google tương ứng
// (khoá khác loại → widget báo "ERROR for site owner: Invalid key type").
func (c *Config) CaptchaMode() string {
	switch {
	case !c.CaptchaEnabled():
		return "tắt"
	case c.RecaptchaVersion == "v3":
		return fmt.Sprintf("v3 — cần khoá loại “Dựa trên điểm số (v3)”, điểm tối thiểu %.2g", c.RecaptchaMinScore)
	default:
		return "v2 — cần khoá loại “Thử thách (v2) → Hộp kiểm Tôi không phải là người máy”"
	}
}

func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func intEnv(key string, def int, errs *[]error) int {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n <= 0 {
		*errs = append(*errs, fmt.Errorf("%s=%q không phải số nguyên dương", key, v))
		return def
	}
	return n
}

func floatEnv(key string, def float64, errs *[]error) float64 {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil || f < 0 || f > 1 {
		*errs = append(*errs, fmt.Errorf("%s=%q phải là số từ 0 đến 1", key, v))
		return def
	}
	return f
}

func durationEnv(key string, def time.Duration, errs *[]error) time.Duration {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	v = strings.TrimSpace(v)
	// Cho phép đơn vị ngày: "7d" = 168h.
	if n, ok := strings.CutSuffix(v, "d"); ok {
		if days, err := strconv.Atoi(n); err == nil && days > 0 {
			return time.Duration(days) * 24 * time.Hour
		}
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		*errs = append(*errs, fmt.Errorf("%s=%q: %w", key, v, err))
		return def
	}
	return d
}

func boolEnv(key string, def bool, errs *[]error) bool {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(strings.TrimSpace(v))
	if err != nil {
		*errs = append(*errs, fmt.Errorf("%s=%q: %w", key, v, err))
		return def
	}
	return b
}
