package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/smtp"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"mailjp/internal/config"
	"mailjp/internal/db"
	"mailjp/internal/public"
)

const (
	testAPIKey   = "test-api-key-0123456789abcdef"
	testPassword = "mat-khau-admin-123"
)

type env struct {
	t     *testing.T
	app   *app
	http  *httptest.Server
	smtpA string
}

func newEnv(t *testing.T, opts ...func(*config.Config)) *env {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(testPassword), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	loc, _ := time.LoadLocation("Asia/Ho_Chi_Minh")
	cfg := &config.Config{
		SMTPHostname: "mx.flashmail.pro", DBPath: filepath.Join(t.TempDir(), "mailjp.db"),
		SiteName: "mail-jp.net", SiteURL: "https://mail-jp.net", MailDomains: []string{"flashmail.pro", "mail-jp.net"}, AdminPath: "/admin",
		Reserved:          strings.Split(config.DefaultReserved, ","),
		AdminPasswordHash: string(hash), APIKey: testAPIKey, SessionSecret: "session-secret-for-tests-0123456789",
		RecaptchaVersion: "v2", MailRetention: 7 * 24 * time.Hour, CleanupInterval: time.Hour, StatsRetention: 730 * 24 * time.Hour,
		MaxMessageBytes: 1 << 20, MaxSMTPConn: 20, MaxRecipients: 10, MaxPerMailbox: 100, MaxDBBytes: 1 << 30,
		MaxWait: 5 * time.Second, TokenTTL: time.Hour, AccessPerMinute: 6, MailboxesPerHour: 20, APIPerMinute: 600,
		RealIPHeader: "X-Forwarded-For", Location: loc, CookieSecure: false,
	}
	for _, o := range opts {
		o(cfg)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	a, err := newApp(context.Background(), cfg, log)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go a.smtp.Serve(ln)
	ts := httptest.NewServer(a.handler)
	t.Cleanup(func() {
		a.hub.Close()
		ts.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		a.smtp.Shutdown(ctx)
		a.db.Close()
	})
	return &env{t: t, app: a, http: ts, smtpA: ln.Addr().String()}
}

func (e *env) send(to, subject string) {
	e.t.Helper()
	msg := "From: Shop <no-reply@shop.example.jp>\r\nTo: " + to + "\r\nSubject: " + subject + "\r\n" +
		"MIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=XX\r\n\r\n" +
		"--XX\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<p>Mã: <b>482913</b> <a href=\"https://example.com\">link</a></p>\r\n" +
		"--XX\r\nContent-Type: application/pdf\r\nContent-Disposition: attachment; filename=\"hoa-don.pdf\"\r\n" +
		"Content-Transfer-Encoding: base64\r\n\r\nJVBERi0xLjQK\r\n--XX--\r\n"
	if err := smtp.SendMail(e.smtpA, nil, "no-reply@shop.example.jp", []string{to}, []byte(msg)); err != nil {
		e.t.Fatalf("gửi mail tới %s: %v", to, err)
	}
}

// do gửi request và giải mã JSON (nếu out != nil). Trả về status.
func (e *env) do(c *http.Client, method, path string, hdr map[string]string, body string, out any) int {
	e.t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, _ := http.NewRequest(method, e.http.URL+path, rd)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	if body != "" && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if c == nil {
		c = http.DefaultClient
	}
	resp, err := c.Do(req)
	if err != nil {
		e.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if out != nil {
		if p, ok := out.(*string); ok {
			*p = string(b)
		} else if err := json.Unmarshal(b, out); err != nil {
			e.t.Fatalf("%s %s: JSON lỗi %v: %s", method, path, err, b)
		}
	}
	return resp.StatusCode
}

type inbox struct {
	Status   string `json:"status"`
	Email    string `json:"email"`
	Messages []struct {
		ID      int64  `json:"id"`
		Subject string `json:"subject"`
	} `json:"messages"`
}

func (e *env) access(email, ip string) (int, string) {
	var r struct {
		Token string `json:"token"`
		Error string `json:"error"`
	}
	code := e.do(nil, "POST", "/api/access", map[string]string{"X-Forwarded-For": ip}, `{"email":"`+email+`"}`, &r)
	if code == 200 {
		return code, r.Token
	}
	return code, r.Error
}

func TestEndToEnd(t *testing.T) {
	e := newEnv(t)

	// SMTP: nhận cho flashmail.pro, từ chối domain khác.
	e.send("Test@FlashMail.pro", "Mã xác minh 482913")
	if err := smtp.SendMail(e.smtpA, nil, "a@b.c", []string{"x@gmail.com"}, []byte("Subject: x\r\n\r\nx")); err == nil ||
		!strings.Contains(err.Error(), "550") {
		t.Fatalf("muốn 550 cho domain lạ, nhận %v", err)
	}

	// Truy cập hộp thư (captcha tắt trong test) rồi đọc thư.
	code, tok := e.access("test", "203.0.113.1")
	if code != 200 {
		t.Fatalf("access: %d %s", code, tok)
	}
	auth := map[string]string{"Authorization": "Bearer " + tok, "X-Forwarded-For": "203.0.113.1"}
	var ib inbox
	if c := e.do(nil, "GET", "/api/inbox", auth, "", &ib); c != 200 || ib.Email != "test@flashmail.pro" || len(ib.Messages) != 1 {
		t.Fatalf("inbox: %d %+v", c, ib)
	}
	id := ib.Messages[0].ID

	var msg struct {
		Message struct {
			HTML        string `json:"html"`
			RemoteIP    string `json:"remoteIp"`
			Attachments []struct {
				Filename string `json:"filename"`
			} `json:"attachments"`
		} `json:"message"`
	}
	if c := e.do(nil, "GET", fmt.Sprintf("/api/inbox/messages/%d", id), auth, "", &msg); c != 200 {
		t.Fatalf("message: %d", c)
	}
	if msg.Message.RemoteIP != "" {
		t.Errorf("không được lộ IP máy gửi cho người dùng: %q", msg.Message.RemoteIP)
	}
	if !strings.Contains(msg.Message.HTML, `rel="noopener noreferrer"`) || len(msg.Message.Attachments) != 1 {
		t.Errorf("HTML/attachment chưa đúng: %+v", msg.Message)
	}
	var pdf string
	if c := e.do(nil, "GET", fmt.Sprintf("/api/inbox/messages/%d/attachments/0", id), auth, "", &pdf); c != 200 || !strings.HasPrefix(pdf, "%PDF") {
		t.Errorf("tải đính kèm: %d %q", c, pdf)
	}

	// Không có token / token của hộp thư khác.
	if c := e.do(nil, "GET", "/api/inbox", nil, "", nil); c != 401 {
		t.Errorf("thiếu token: muốn 401, nhận %d", c)
	}
	_, other := e.access("other", "203.0.113.1")
	if c := e.do(nil, "GET", fmt.Sprintf("/api/inbox/messages/%d", id), map[string]string{"Authorization": "Bearer " + other}, "", nil); c != 404 {
		t.Errorf("đọc thư của hộp khác: muốn 404, nhận %d", c)
	}
	if c := e.do(nil, "GET", "/api/inbox", map[string]string{"Authorization": "Bearer " + tok + "x"}, "", nil); c != 401 {
		t.Errorf("token bị sửa: muốn 401, nhận %d", c)
	}

	// Long-poll: thư mới đánh thức request đang chờ.
	done := make(chan inbox, 1)
	start := time.Now()
	go func() {
		var r inbox
		e.do(nil, "GET", fmt.Sprintf("/api/inbox?since=%d&wait=5", id), auth, "", &r)
		done <- r
	}()
	time.Sleep(300 * time.Millisecond)
	e.send("test@flashmail.pro", "Thư thứ hai")
	select {
	case r := <-done:
		if len(r.Messages) != 1 || r.Messages[0].Subject != "Thư thứ hai" {
			t.Errorf("long-poll trả sai: %+v", r)
		}
		if d := time.Since(start); d > 3*time.Second {
			t.Errorf("long-poll chậm: %v", d)
		}
	case <-time.After(7 * time.Second):
		t.Fatal("long-poll không trả về")
	}

	// Rate limit: một IP bấm "Truy cập" liên tục sẽ bị 429.
	limited := false
	for i := range 10 {
		if c, _ := e.access(fmt.Sprintf("scan%d", i), "198.51.100.7"); c == 429 {
			limited = true
			break
		}
	}
	if !limited {
		t.Error("không bị giới hạn tốc độ sau 10 lần truy cập liên tục")
	}
}

func TestAdminAPIHidden(t *testing.T) {
	e := newEnv(t)
	e.send("otp@flashmail.pro", "OTP 111222")

	var unknown, nokey, badkey string
	e.do(nil, "GET", "/api/admin/v1/khong-ton-tai", nil, "", &unknown)
	if c := e.do(nil, "GET", "/api/admin/v1/messages?email=otp", nil, "", &nokey); c != 404 {
		t.Errorf("thiếu key: muốn 404, nhận %d", c)
	}
	if c := e.do(nil, "GET", "/api/admin/v1/messages?email=otp", map[string]string{"X-API-Key": "sai"}, "", &badkey); c != 404 {
		t.Errorf("sai key: muốn 404, nhận %d", c)
	}
	if nokey != unknown || badkey != unknown {
		t.Errorf("response khi thiếu key phải giống hệt đường dẫn không tồn tại: %q / %q / %q", nokey, badkey, unknown)
	}

	key := map[string]string{"X-API-Key": testAPIKey}
	var r struct {
		Status   string `json:"status"`
		Messages []struct {
			Subject  string `json:"subject"`
			Text     string `json:"text"`
			RemoteIP string `json:"remoteIp"`
		} `json:"messages"`
	}
	if c := e.do(nil, "GET", "/api/admin/v1/messages?email=otp", key, "", &r); c != 200 || r.Status != "ok" || len(r.Messages) != 1 {
		t.Fatalf("fetch theo email: %d %+v", c, r)
	}
	if r.Messages[0].Subject != "OTP 111222" || r.Messages[0].RemoteIP == "" {
		t.Errorf("thư trả về thiếu dữ liệu: %+v", r.Messages[0])
	}
	if c := e.do(nil, "GET", "/api/admin/v1/messages?email=empty@flashmail.pro", map[string]string{"Authorization": "Bearer " + testAPIKey}, "", &r); c != 200 || r.Status != "empty" {
		t.Errorf("hộp thư rỗng: %d %+v", c, r)
	}
	var found struct {
		Total int64 `json:"total"`
	}
	today := time.Now().In(e.app.cfg.Location).Format("2006-01-02")
	if c := e.do(nil, "GET", "/api/admin/v1/messages?q=OTP&from="+today, key, "", &found); c != 200 || found.Total != 1 {
		t.Errorf("tìm kiếm toàn hệ thống: %d %+v", c, found)
	}
	if c := e.do(nil, "GET", "/api/admin/v1/messages?q=OTP&to=2000-01-01", key, "", &found); c != 200 || found.Total != 0 {
		t.Errorf("lọc theo ngày: %d %+v", c, found)
	}
	var st struct {
		Buckets []struct {
			Received int64 `json:"received"`
		} `json:"buckets"`
	}
	if c := e.do(nil, "GET", "/api/admin/v1/stats?period=week&n=4", key, "", &st); c != 200 || len(st.Buckets) != 4 || st.Buckets[3].Received != 1 {
		t.Errorf("stats: %d %+v", c, st)
	}
	if c := e.do(nil, "DELETE", "/api/admin/v1/mailboxes/otp@flashmail.pro", key, "", nil); c != 200 {
		t.Errorf("xoá hộp thư: %d", c)
	}
	if e.do(nil, "GET", "/api/admin/v1/messages?email=otp", key, "", &r); r.Status != "empty" {
		t.Errorf("hộp thư vẫn còn thư sau khi xoá: %+v", r)
	}
}

func TestAdminPanel(t *testing.T) {
	e := newEnv(t)
	e.send("panel@flashmail.pro", "Thư cho trang quản trị")

	jar, _ := cookiejar.New(nil)
	noFollow := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	resp, err := noFollow.Get(e.http.URL + "/admin/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/admin/login" {
		t.Fatalf("chưa đăng nhập phải chuyển tới /admin/login, nhận %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	form := map[string]string{"Content-Type": "application/x-www-form-urlencoded"}
	if c := e.do(noFollow, "POST", "/admin/login", form, "password=sai-mat-khau", nil); c != 401 {
		t.Errorf("sai mật khẩu: muốn 401, nhận %d", c)
	}
	if c := e.do(noFollow, "POST", "/admin/login", form, "password="+url.QueryEscape(testPassword), nil); c != http.StatusSeeOther {
		t.Fatalf("đăng nhập: %d", c)
	}

	now := time.Now().In(e.app.cfg.Location)
	monday := now.AddDate(0, 0, -((int(now.Weekday()) + 6) % 7))
	pages := []string{
		"/admin/", "/admin/stats/day/" + now.Format("2006-01-02"), "/admin/stats/week/" + monday.Format("2006-01-02"),
		"/admin/stats/month/" + now.Format("2006-01"), "/admin/mailboxes", "/admin/mailboxes?q=panel",
		"/admin/messages", "/admin/messages?q=quản+trị&mailbox=panel@flashmail.pro", "/admin/messages/1",
		"/admin/api-docs", "/admin/settings",
	}
	for _, p := range pages {
		var body string
		if c := e.do(noFollow, "GET", p, nil, "", &body); c != 200 {
			t.Errorf("GET %s: %d %.200s", p, c, body)
		}
	}
	var sj map[string]any
	if c := e.do(noFollow, "GET", "/admin/stats.json?period=month", nil, "", &sj); c != 200 || sj["tiles"] == nil {
		t.Errorf("stats.json: %d %v", c, sj)
	}
	var raw string
	if c := e.do(noFollow, "GET", "/admin/messages/1/raw", nil, "", &raw); c != 200 || !strings.Contains(raw, "Subject:") {
		t.Errorf("raw: %d", c)
	}

	// POST thiếu CSRF bị chặn; có CSRF thì xoá được.
	if c := e.do(noFollow, "POST", "/admin/messages/1/delete", form, "x=1", nil); c != 403 {
		t.Errorf("POST thiếu CSRF: muốn 403, nhận %d", c)
	}
	var page string
	e.do(noFollow, "GET", "/admin/messages/1", nil, "", &page)
	m := regexp.MustCompile(`name="csrf" value="([0-9a-f]+)"`).FindStringSubmatch(page)
	if m == nil {
		t.Fatal("không thấy CSRF token trong trang")
	}
	if c := e.do(noFollow, "POST", "/admin/messages/1/delete", form, "csrf="+m[1], nil); c != http.StatusSeeOther {
		t.Errorf("xoá thư: %d", c)
	}
	resp, err = noFollow.Get(e.http.URL + "/admin/messages/1")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || !strings.Contains(resp.Header.Get("Location"), "err=not_found") {
		t.Errorf("thư đã xoá phải chuyển về danh sách kèm thông báo, nhận %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
}

// login đăng nhập trang quản trị, trả client giữ cookie (không tự theo redirect).
func (e *env) login() *http.Client {
	e.t.Helper()
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	form := map[string]string{"Content-Type": "application/x-www-form-urlencoded"}
	if code := e.do(c, "POST", "/admin/login", form, "password="+url.QueryEscape(testPassword), nil); code != http.StatusSeeOther {
		e.t.Fatalf("đăng nhập: %d", code)
	}
	return c
}

// mail-jp.net nhận mail giống hệt flashmail.pro; mỗi domain là một không gian hộp thư riêng.
func TestMultiDomain(t *testing.T) {
	e := newEnv(t)
	e.send("an@mail-jp.net", "Cho an ở mail-jp")
	e.send("an@flashmail.pro", "Cho an ở flashmail")
	e.send("Binh@MAIL-JP.NET", "Chữ hoa")
	e.send("admin@mail-jp.net", "Xác minh tên miền")
	if err := smtp.SendMail(e.smtpA, nil, "a@b.c", []string{"x@jp.net"}, []byte("Subject: x\r\n\r\nx")); err == nil ||
		!strings.Contains(err.Error(), "550") {
		t.Fatalf("domain không cấu hình phải bị 550, nhận %v", err)
	}

	// Trang người dùng: hai hộp thư "an" độc lập; chỉ ghi tên = domain đầu tiên.
	ipN := 0
	nextIP := func() string { ipN++; return fmt.Sprintf("203.0.113.%d", 20+ipN) }
	inboxOf := func(email string) inbox {
		t.Helper()
		code, tok := e.access(email, nextIP())
		if code != 200 {
			t.Fatalf("access %s: %d %s", email, code, tok)
		}
		var ib inbox
		if c := e.do(nil, "GET", "/api/inbox", map[string]string{"Authorization": "Bearer " + tok}, "", &ib); c != 200 {
			t.Fatalf("inbox %s: %d", email, c)
		}
		return ib
	}
	if ib := inboxOf("an@mail-jp.net"); ib.Email != "an@mail-jp.net" || len(ib.Messages) != 1 || ib.Messages[0].Subject != "Cho an ở mail-jp" {
		t.Errorf("an@mail-jp.net: %+v", ib)
	}
	if ib := inboxOf("an"); ib.Email != "an@flashmail.pro" || len(ib.Messages) != 1 || ib.Messages[0].Subject != "Cho an ở flashmail" {
		t.Errorf("an (mặc định flashmail.pro): %+v", ib)
	}
	if ib := inboxOf("binh@mail-jp.net"); len(ib.Messages) != 1 {
		t.Errorf("địa chỉ chữ hoa phải được chuẩn hoá: %+v", ib)
	}
	if code, errCode := e.access("x@gmail.com", nextIP()); code != 400 || errCode != "domain_not_allowed" {
		t.Errorf("domain lạ: %d %s", code, errCode)
	}

	// Hộp thư dành riêng: người dùng không mở được, kể cả viết hoa hoặc chỉ ghi tên.
	for _, a := range []string{"admin@mail-jp.net", "PostMaster@flashmail.pro", "webmaster"} {
		if code, errCode := e.access(a, nextIP()); code != 403 || errCode != "reserved_mailbox" {
			t.Errorf("hộp thư dành riêng %s: %d %s", a, code, errCode)
		}
	}
	// Token cũ (cấp trước khi tên bị đưa vào danh sách) cũng không dùng được.
	tok, _ := public.NewTokens(e.app.cfg.SessionSecret, time.Hour).Issue("hostmaster@mail-jp.net")
	if c := e.do(nil, "GET", "/api/inbox", map[string]string{"Authorization": "Bearer " + tok}, "", nil); c != 401 {
		t.Errorf("token của hộp thư dành riêng: muốn 401, nhận %d", c)
	}

	// REST API admin: theo địa chỉ, theo domain, thống kê theo domain.
	key := map[string]string{"X-API-Key": testAPIKey}
	var r struct {
		Status   string `json:"status"`
		Email    string `json:"email"`
		Total    int64  `json:"total"`
		Messages []struct {
			Mailbox string `json:"mailbox"`
		} `json:"messages"`
		Mailboxes []struct {
			Address string `json:"address"`
		} `json:"mailboxes"`
	}
	if c := e.do(nil, "GET", "/api/admin/v1/messages?email=admin@mail-jp.net", key, "", &r); c != 200 || len(r.Messages) != 1 {
		t.Errorf("admin vẫn đọc được hộp thư dành riêng: %d %+v", c, r)
	}
	if c := e.do(nil, "GET", "/api/admin/v1/messages?domain=mail-jp.net", key, "", &r); c != 200 || r.Total != 3 {
		t.Errorf("tìm theo domain: %d %+v", c, r)
	}
	for _, m := range r.Messages {
		if !strings.HasSuffix(m.Mailbox, "@mail-jp.net") {
			t.Errorf("thư sai domain trong kết quả lọc: %s", m.Mailbox)
		}
	}
	if c := e.do(nil, "GET", "/api/admin/v1/mailboxes?domain=@Flashmail.Pro", key, "", &r); c != 200 || r.Total != 1 || r.Mailboxes[0].Address != "an@flashmail.pro" {
		t.Errorf("hộp thư theo domain: %d %+v", c, r)
	}
	for _, bad := range []string{"/api/admin/v1/messages?domain=a%20b", "/api/admin/v1/mailboxes?domain=-x-"} {
		var er struct {
			Error string `json:"error"`
		}
		if c := e.do(nil, "GET", bad, key, "", &er); c != 400 || er.Error != "invalid_domain" {
			t.Errorf("%s: %d %+v", bad, c, er)
		}
	}
	var st struct {
		Domains []string `json:"domains"`
		Buckets []struct {
			Received int64            `json:"received"`
			Domains  []db.DomainCount `json:"domains"`
		} `json:"buckets"`
	}
	if c := e.do(nil, "GET", "/api/admin/v1/stats?period=day&n=1", key, "", &st); c != 200 || len(st.Buckets) != 1 {
		t.Fatalf("stats: %d %+v", c, st)
	}
	if strings.Join(st.Domains, ",") != "flashmail.pro,mail-jp.net" {
		t.Errorf("stats.domains = %v", st.Domains)
	}
	b := st.Buckets[0]
	got := map[string]int64{}
	for _, dc := range b.Domains {
		got[dc.Domain] = dc.Received
	}
	if b.Received != 4 || got["mail-jp.net"] != 3 || got["flashmail.pro"] != 1 {
		t.Errorf("thống kê theo domain: received=%d %+v", b.Received, b.Domains)
	}

	// Trang quản trị: bộ lọc domain, bảng theo domain, cài đặt.
	c := e.login()
	now := time.Now().In(e.app.cfg.Location)
	monday := now.AddDate(0, 0, -((int(now.Weekday()) + 6) % 7))
	checks := map[string][]string{
		"/admin/messages?domain=mail-jp.net":  {"Thư gửi tới", "an@mail-jp.net", `<option value="mail-jp.net" selected>`},
		"/admin/messages?domain=old.example":  {`<option value="old.example" selected>`, "Không có thư nào"},
		"/admin/mailboxes?domain=mail-jp.net": {"binh@mail-jp.net", `name="domain"`},
		"/admin/stats/week/" + monday.Format("2006-01-02"): {
			"Thư nhận theo domain", "@mail-jp.net", "@flashmail.pro", "data-domains=",
		},
		"/admin/stats/day/" + now.Format("2006-01-02"): {"Thư nhận theo domain"},
		"/admin/settings": {"<code>admin@</code>", "<code>@mail-jp.net</code>", "Google reCAPTCHA", "Tắt (chưa đặt"},
		"/admin/api-docs": {"abc@mail-jp.net", "invalid_domain"},
	}
	for path, wants := range checks {
		var body string
		if code := e.do(c, "GET", path, nil, "", &body); code != 200 {
			t.Errorf("GET %s: %d", path, code)
			continue
		}
		for _, w := range wants {
			if !strings.Contains(body, w) {
				t.Errorf("GET %s: thiếu %q", path, w)
			}
		}
	}
	var body string
	e.do(c, "GET", "/admin/messages?domain=mail-jp.net", nil, "", &body)
	if strings.Contains(body, "an@flashmail.pro") {
		t.Error("lọc domain mail-jp.net vẫn hiện thư của flashmail.pro")
	}
	// Ô hộp thư chỉ ghi tên + chọn domain → ghép với domain đã chọn; địa chỉ đầy
	// đủ khác domain đã chọn → ô domain theo địa chỉ (không AND ra 0 thư).
	for _, tc := range []struct{ path, want, not, sel string }{
		{"/admin/messages?mailbox=an&domain=mail-jp.net", "Cho an ở mail-jp", "Cho an ở flashmail", "mail-jp.net"},
		{"/admin/messages?mailbox=an&domain=flashmail.pro", "Cho an ở flashmail", "Cho an ở mail-jp", "flashmail.pro"},
		{"/admin/messages?mailbox=an%40mail-jp.net&domain=flashmail.pro", "Cho an ở mail-jp", "Cho an ở flashmail", "mail-jp.net"},
		{"/admin/messages?mailbox=an", "Cho an ở flashmail", "Cho an ở mail-jp", "flashmail.pro"},
		// Ô hộp thư hiện lại phần tên: đổi ô domain rồi lọc lại sẽ ghép với domain mới.
		{"/admin/messages?mailbox=an&domain=mail-jp.net", `name="mailbox" value="an"`, `type="text" name="mailbox" value="an@`, "mail-jp.net"},
	} {
		body = ""
		e.do(c, "GET", tc.path, nil, "", &body)
		if !strings.Contains(body, tc.want) || strings.Contains(body, tc.not) {
			t.Errorf("GET %s: cần %q, không được có %q", tc.path, tc.want, tc.not)
		}
		if tc.sel != "" && !strings.Contains(body, `<option value="`+tc.sel+`" selected>`) {
			t.Errorf("GET %s: ô domain phải chọn %s", tc.path, tc.sel)
		}
	}
	// Mọi khoảng ngày/tuần/tháng trong API luôn có "domains" (mảng, kể cả rỗng).
	var raw map[string]any
	e.do(nil, "GET", "/api/admin/v1/stats?period=day&n=3", key, "", &raw)
	for i, bk := range raw["buckets"].([]any) {
		if d, ok := bk.(map[string]any)["domains"].([]any); !ok || d == nil {
			t.Errorf("bucket %d thiếu mảng domains: %v", i, bk)
		}
	}
	var sj struct {
		Domains []string `json:"domains"`
	}
	if code := e.do(c, "GET", "/admin/stats.json?period=week", nil, "", &sj); code != 200 || len(sj.Domains) != 2 {
		t.Errorf("stats.json domains: %d %+v", code, sj)
	}

	// Trang chủ: tiêu đề nêu cả hai domain, một ô nhập cả địa chỉ (gợi ý đủ hai
	// domain, không còn ô chọn domain) và danh sách tên dành riêng.
	var home string
	e.do(nil, "GET", "/", nil, "", &home)
	for _, w := range []string{"@flashmail.pro, @mail-jp.net", `placeholder="example@flashmail.pro / mail-jp.net"`,
		`<span class="bh-line">mail<span class="bh-dash">-</span>jp.net</span><span class="bh-amp">&amp;</span><span class="bh-line">flashmail.pro</span>`, "data-reserved="} {
		if !strings.Contains(home, w) {
			t.Errorf("trang chủ thiếu %q", w)
		}
	}
	if strings.Contains(home, `<select id="domain"`) {
		t.Error("trang chủ vẫn còn ô chọn domain")
	}
}

// TestHomeDefaults: trang mặc định tiếng Anh, có nút Đăng xuất và nút hỗ trợ Zalo
// (ẩn được bằng SUPPORT_URL=-), không còn nút tạo tên ngẫu nhiên.
func TestHomeDefaults(t *testing.T) {
	var home string
	if code := newEnv(t, func(c *config.Config) { c.SupportURL = config.DefaultSupportURL }).do(nil, "GET", "/", nil, "", &home); code != 200 {
		t.Fatalf("trang chủ %d", code)
	}
	for _, w := range []string{`<html lang="en">`, `id="logout-btn"`, `<a id="zalo-btn" href="https://zalo.me/0584686368" target="_blank" rel="noopener nofollow"`} {
		if !strings.Contains(home, w) {
			t.Errorf("trang chủ thiếu %q", w)
		}
	}
	for _, w := range []string{`id="random-btn"`, `id="switch-btn"`} {
		if strings.Contains(home, w) {
			t.Errorf("trang chủ vẫn còn %q", w)
		}
	}
	home = ""
	newEnv(t).do(nil, "GET", "/", nil, "", &home)
	if strings.Contains(home, "zalo-btn") {
		t.Error("SupportURL rỗng mà vẫn hiện nút hỗ trợ")
	}
}

// TestNoEmailInURL: email không bao giờ nằm trong URL. Đường dẫn kiểu cũ /inbox/<email>
// chuyển thẳng về "/" (không giữ email ở đâu cả), trang và script không dựng URL có email.
func TestNoEmailInURL(t *testing.T) {
	e := newEnv(t)
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, p := range []string{"/inbox/abc@flashmail.pro", "/inbox/abc", "/inbox/", "/inbox/a/b"} {
		req, _ := http.NewRequest("GET", e.http.URL+p, nil)
		resp, err := noFollow.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/" {
			t.Errorf("%s: %d → %q, cần 302 → \"/\"", p, resp.StatusCode, resp.Header.Get("Location"))
		}
		if resp.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: Cache-Control %q", p, resp.Header.Get("Cache-Control"))
		}
	}
	var home string
	if code := e.do(nil, "GET", "/inbox/abc@flashmail.pro", nil, "", &home); code != 200 || !strings.Contains(home, `id="email"`) {
		t.Fatalf("theo chuyển hướng: %d", code)
	}
	if strings.Contains(home, "abc@flashmail.pro") {
		t.Error("trang chủ sau chuyển hướng vẫn chứa email từ đường dẫn")
	}
	// Ô nhập không có name: nếu form bị gửi kiểu thường (trang chưa chạy script),
	// trình duyệt không đưa email vào chuỗi truy vấn (/?email=...).
	if strings.Contains(home, `name="email"`) {
		t.Error(`ô nhập email có name="email": gửi form khi chưa có script sẽ đưa email vào URL`)
	}
	var js string
	if code := e.do(nil, "GET", "/static/app.js", nil, "", &js); code != 200 || !strings.Contains(js, "history.pushState") {
		t.Fatalf("app.js: %d", code)
	}
	if strings.Contains(js, "'/inbox/'") || strings.Contains(js, "pushState({ email") {
		t.Error("app.js vẫn đưa email vào URL hoặc lịch sử trình duyệt")
	}
}

// Trang người dùng và API của nó không trả URL nào trong nội dung thư; Admin và REST API
// Admin vẫn thấy thư nguyên vẹn.
func TestClientHidesURLs(t *testing.T) {
	e := newEnv(t)
	to := "links@flashmail.pro"
	inner := "From: Bạn <friend@inner.test>\r\nTo: links@flashmail.pro\r\nSubject: Fwd https://inner.example.com/x\r\n" +
		"Date: Mon, 01 Dec 2025 10:00:00 +0900\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nXem https://inner.example.com/a nhé\r\n"
	msg := "From: \"Shop www.example.com\" <no-reply@shop.example.jp>\r\nTo: " + to + "\r\n" +
		"Subject: =?UTF-8?B?" + base64.StdEncoding.EncodeToString([]byte("Xác minh tại https://example.com/verify?x=1 ngay")) + "?=\r\n" +
		"MIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=XX\r\n\r\n" +
		"--XX\r\nContent-Type: multipart/alternative; boundary=YY\r\n\r\n" +
		"--YY\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nMã: 482913\r\nBấm https://example.com/verify?x=1 hoặc zalo.me/0584686368 để xác minh.\r\n" +
		"--YY\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<p>Mã: <b>482913</b> <a href=\"https://example.com/verify?x=1\">Xác minh</a> " +
		"<img src=\"https://tracker.example.com/p.gif\"> www.example.com</p>\r\n--YY--\r\n" +
		"--XX\r\nContent-Type: text/csv; charset=utf-8\r\nContent-Disposition: attachment; filename=\"links https://example.com/a.csv\"\r\n\r\n" +
		"ten,link,ma\r\nA,https://example.com/a,111\r\n" +
		"--XX\r\nContent-Type: text/html; charset=utf-8\r\nContent-Disposition: attachment; filename=\"trang.html\"\r\n\r\n" +
		"<a href=\"https://example.com/b\">B</a> https://example.com/c\r\n" +
		"--XX\r\nContent-Type: application/octet-stream\r\nContent-Disposition: attachment; filename=\"ghi-chu.dat\"\r\n\r\n" +
		"Ghi chu: https://example.com/d\r\n" +
		"--XX\r\nContent-Type: message/rfc822\r\nContent-Disposition: attachment; filename=\"fwd.eml\"\r\n\r\n" + inner +
		"--XX\r\nContent-Type: application/pdf\r\nContent-Disposition: attachment; filename=\"hoa-don.pdf\"\r\n" +
		"Content-Transfer-Encoding: base64\r\n\r\nJVBERi0xLjQK\r\n--XX--\r\n"
	if err := smtp.SendMail(e.smtpA, nil, "no-reply@shop.example.jp", []string{to}, []byte(msg)); err != nil {
		t.Fatal(err)
	}
	leak := regexp.MustCompile(`(?i)https?:|https?\\u003a|//[a-z]|www\.|example\.(com|org)|zalo\.me`)

	_, tok := e.access(to, "203.0.113.200")
	auth := map[string]string{"Authorization": "Bearer " + tok}
	var list, one string
	if c := e.do(nil, "GET", "/api/inbox", auth, "", &list); c != 200 || !strings.Contains(list, "Xác minh tại ngay") {
		t.Fatalf("inbox: %d %s", c, list)
	}
	if m := leak.FindString(list); m != "" {
		t.Errorf("danh sách thư còn URL %q: %s", m, list)
	}
	if c := e.do(nil, "GET", "/api/inbox/messages/1", auth, "", &one); c != 200 {
		t.Fatalf("message: %d", c)
	}
	if m := leak.FindString(one); m != "" {
		t.Errorf("thư còn URL %q: %s", m, one)
	}
	var mv struct {
		Message struct {
			From        db.Address `json:"from"`
			Text, HTML  string
			Attachments []db.Attachment `json:"attachments"`
		} `json:"message"`
	}
	json.Unmarshal([]byte(one), &mv)
	m := mv.Message
	if m.From.Name != "Shop" || m.From.Address != "no-reply@shop.example.jp" || !strings.Contains(m.Text, "Mã: 482913") ||
		!strings.Contains(m.Text, "Bấm hoặc để xác minh.") || !strings.Contains(m.HTML, "<b>482913</b>") || !strings.Contains(m.HTML, ">Xác minh</a>") {
		t.Errorf("nội dung sau khi lọc: %+v", m)
	}
	if len(m.Attachments) != 5 || m.Attachments[0].Filename != "links.csv" {
		t.Fatalf("tệp đính kèm: %+v", m.Attachments)
	}

	get := func(path string, hdr map[string]string) string {
		t.Helper()
		var body string
		if c := e.do(nil, "GET", path, hdr, "", &body); c != 200 {
			t.Fatalf("GET %s: %d", path, c)
		}
		return body
	}
	for i, must := range []string{"ten,link,ma\r\nA,,111", ">B</a>", "Ghi chu:", "Subject: Fwd"} {
		body := get(fmt.Sprintf("/api/inbox/messages/1/attachments/%d", i), auth)
		if lm := leak.FindString(body); lm != "" || !strings.Contains(body, must) {
			t.Errorf("tệp %d (%s): còn %q hoặc thiếu %q: %q", i, m.Attachments[i].Filename, lm, must, body)
		}
	}
	if pdf := get("/api/inbox/messages/1/attachments/4", auth); pdf != "%PDF-1.4\n" {
		t.Errorf("tệp nhị phân phải giữ nguyên: %q", pdf)
	}

	// Admin: REST API và trang quản trị vẫn thấy đầy đủ URL.
	key := map[string]string{"X-API-Key": testAPIKey}
	full := "https://example.com/verify?x=1"
	if body := get("/api/admin/v1/messages/1", key); strings.Count(body, full) < 3 || !strings.Contains(body, "Shop www.example.com") {
		t.Errorf("REST API Admin phải thấy URL: %s", body)
	}
	if body := get("/api/admin/v1/messages?email="+to, key); !strings.Contains(body, full) {
		t.Errorf("REST API Admin (theo hộp thư) phải thấy URL: %s", body)
	}
	if body := get("/api/admin/v1/messages/1/attachments/0", key); !strings.Contains(body, "https://example.com/a") {
		t.Errorf("REST API Admin: tệp đính kèm phải nguyên vẹn: %q", body)
	}
	jar, _ := cookiejar.New(nil)
	admin := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	e.do(admin, "POST", "/admin/login", map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, "password="+url.QueryEscape(testPassword), nil)
	var page string
	if c := e.do(admin, "GET", "/admin/messages/1", nil, "", &page); c != 200 || !strings.Contains(page, full) || !strings.Contains(page, "zalo.me/0584686368") {
		t.Errorf("trang Admin phải thấy URL: %d", c)
	}
}

func TestRetentionCleanup(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	old := time.Now().Add(-8 * 24 * time.Hour)
	newMsg := func(subject string, at time.Time) db.NewMessage {
		return db.NewMessage{FromAddr: "a@b.c", Subject: subject, ReceivedAt: at, Raw: []byte("Subject: " + subject + "\r\n\r\nx")}
	}
	if _, err := e.app.db.InsertMessages(ctx, newMsg("cũ", old), []string{"keep@flashmail.pro"}, old.Format("2006-01-02"), old.Format("2006-01-02 15"), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := e.app.db.InsertMessages(ctx, newMsg("mới", time.Now()), []string{"keep@flashmail.pro"}, time.Now().Format("2006-01-02"), time.Now().Format("2006-01-02 15"), 0); err != nil {
		t.Fatal(err)
	}
	e.app.janitor.once(ctx)
	list, err := e.app.db.ListMailbox(ctx, "keep@flashmail.pro", 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Subject != "mới" {
		t.Errorf("sau khi dọn: %+v", list)
	}
}

// TestSettingsCaptcha: trang Cài đặt cho biết chế độ reCAPTCHA, loại khoá cần dùng
// và site key, để đối chiếu khi Google báo "Invalid key type".
func TestSettingsCaptcha(t *testing.T) {
	for _, tc := range []struct{ version, want, hint string }{
		{"v2", "Hộp kiểm Tôi không phải là người máy", "<i>Invalid key type</i>"},
		{"v3", "Dựa trên điểm số (v3)", "Console (F12)"},
	} {
		e := newEnv(t, func(c *config.Config) {
			c.RecaptchaVersion, c.RecaptchaSiteKey, c.RecaptchaSecretKey, c.RecaptchaMinScore = tc.version, "6Lc<site>&key", "secret", 0.5
		})
		var body string
		if code := e.do(e.login(), "GET", "/admin/settings", nil, "", &body); code != 200 {
			t.Fatalf("%s: settings %d", tc.version, code)
		}
		for _, w := range []string{tc.want, tc.hint, "<code>6Lc&lt;site&gt;&amp;key</code>"} {
			if !strings.Contains(body, w) {
				t.Errorf("%s: thiếu %q", tc.version, w)
			}
		}
		var home string
		e.do(nil, "GET", "/", nil, "", &home)
		if !strings.Contains(home, `data-captcha-version="`+tc.version+`"`) {
			t.Errorf("%s: trang chủ không mang đúng chế độ captcha", tc.version)
		}
	}
}
