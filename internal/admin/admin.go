// Package admin là trang quản trị (HTML render phía server + JS nhúng sẵn +
// Chart.js): đăng nhập, tổng quan và thống kê theo ngày/tuần/tháng có thể bấm
// vào xem chi tiết, toàn bộ hộp thư và thư trong hệ thống, tài liệu REST API,
// cài đặt (đổi mật khẩu, tạo API key).
package admin

import (
	"bytes"
	"embed"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"math"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"mailjp/internal/adminapi"
	"mailjp/internal/db"
	"mailjp/internal/httpx"
	"mailjp/internal/hub"
	"mailjp/internal/mailaddr"
	"mailjp/internal/stats"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticRoot embed.FS

var staticFS, _ = fs.Sub(staticRoot, "static")

var assetVersion = httpx.AssetVersion(staticFS)

// Handler gom các phụ thuộc của trang quản trị.
type Handler struct {
	Path      string // ADMIN_PATH, ví dụ "/admin"
	SiteName  string
	SiteURL   string
	DB        *db.DB
	Hub       *hub.Hub
	Stats     *stats.Service
	Keys      *adminapi.KeyHolder
	Auth      *Auth
	Domains   mailaddr.Domains
	IP        httpx.IPResolver
	Loc       *time.Location
	Retention time.Duration
	MaxWait   time.Duration
	APIAllow  []netip.Prefix
	SMTPHost  string
	Reserved  []string // tên hộp thư dành riêng (người dùng không mở được)
	// Captcha mô tả chế độ reCAPTCHA (config.CaptchaMode), CaptchaSiteKey là site key
	// công khai — hiện ở trang Cài đặt để đối chiếu với khoá trên Google.
	Captcha, CaptchaSiteKey, CaptchaVersion string
	Started                                 time.Time
	Log                                     *slog.Logger

	pages map[string]*template.Template
}

// Init nạp template; gọi một lần trước Register.
func (h *Handler) Init() error {
	funcs := template.FuncMap{
		"asset": func(name string) string { return h.Path + "/static/" + name + "?v=" + assetVersion },
		"p":     func(s string) string { return h.Path + s },
		"time": func(ts int64) string {
			if ts == 0 {
				return "—"
			}
			return time.Unix(ts, 0).In(h.Loc).Format("02/01/2006 15:04")
		},
		"timeSec": func(ts int64) string { return time.Unix(ts, 0).In(h.Loc).Format("02/01/2006 15:04:05") },
		"ago":     func(ts int64) string { return ago(time.Unix(ts, 0)) },
		"bytes":   fmtBytes,
		"num":     fmtNum,
		"esc":     url.PathEscape,
		"q":       url.QueryEscape,
		"add":     func(a, b int) int { return a + b },
		// domcount trả số thư nhận của domain trong danh sách theo domain của một khoảng.
		"domcount": func(list []db.DomainCount, dom string) int64 {
			for _, c := range list {
				if c.Domain == dom {
					return c.Received
				}
			}
			return 0
		},
		"pct": func(a, b int64) int {
			if b <= 0 {
				return 0
			}
			return int(math.Round(float64(a) * 100 / float64(b)))
		},
	}
	h.pages = map[string]*template.Template{}
	for _, page := range []string{"login", "dashboard", "stats", "mailboxes", "messages", "message", "apidocs", "settings"} {
		t, err := template.New("").Funcs(funcs).ParseFS(templateFS, "templates/layout.html", "templates/"+page+".html")
		if err != nil {
			return fmt.Errorf("template %s: %w", page, err)
		}
		h.pages[page] = t
	}
	return nil
}

// Register gắn route trang quản trị vào mux.
func (h *Handler) Register(mux *http.ServeMux) {
	P := h.Path
	mux.Handle("GET "+P+"/static/", http.StripPrefix(P+"/static/", httpx.CacheStatic(http.FileServerFS(staticFS))))
	mux.HandleFunc("GET "+P, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, P+"/", http.StatusSeeOther) })
	mux.HandleFunc("GET "+P+"/login", h.loginPage)
	mux.HandleFunc("POST "+P+"/login", h.loginSubmit)

	admin := func(pattern string, fn http.HandlerFunc) {
		method, path, _ := strings.Cut(pattern, " ")
		mux.Handle(method+" "+P+path, h.Auth.Require(fn))
	}
	admin("POST /logout", h.logout)
	admin("GET /{$}", h.dashboardPage)
	admin("GET /stats.json", h.statsJSON)
	admin("GET /stats/{period}/{key}", h.statsDetailPage)
	admin("GET /mailboxes", h.mailboxesPage)
	admin("POST /mailboxes/delete", h.mailboxDelete)
	admin("GET /messages", h.messagesPage)
	admin("GET /messages/{id}", h.messagePage)
	admin("GET /messages/{id}/raw", h.messageRaw)
	admin("GET /messages/{id}/attachments/{idx}", h.messageAttachment)
	admin("POST /messages/{id}/delete", h.messageDelete)
	admin("GET /api-docs", h.apiDocsPage)
	admin("GET /settings", h.settingsPage)
	admin("POST /settings/password", h.settingsPassword)
	admin("POST /settings/apikey", h.settingsAPIKey)
}

// pageData là dữ liệu chung cho layout.
type pageData struct {
	Title    string
	Nav      string
	CSRF     string
	Site     string
	Path     string
	Search   string
	Flash    string
	FlashErr string
	Data     any
}

// Thông báo sau khi chuyển hướng (?ok=… / ?err=…): chỉ nhận mã có sẵn, không
// hiển thị chữ tùy ý từ URL.
var (
	flashOK = map[string]string{
		"deleted":         "Đã xoá thư.",
		"mailbox_deleted": "Đã xoá toàn bộ thư của hộp thư.",
		"password":        "Đã đổi mật khẩu. Các phiên đăng nhập khác đã bị đăng xuất.",
	}
	flashErr = map[string]string{
		"not_found": "Không tìm thấy thư (có thể đã bị dọn dẹp).",
	}
)

const csp = "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: https: http:; " +
	"font-src 'self' data: https:; frame-ancestors 'none'; form-action 'self'; base-uri 'self'; object-src 'none'"

// render vẽ trang `page` với tiêu đề và dữ liệu cho trước.
func (h *Handler) render(w http.ResponseWriter, r *http.Request, page, title string, data any) {
	h.renderStatus(w, r, http.StatusOK, page, title, data)
}

func (h *Handler) renderStatus(w http.ResponseWriter, r *http.Request, code int, page, title string, data any) {
	t := h.pages[page]
	pd := pageData{Title: title, Nav: page, CSRF: h.Auth.CSRFToken(r), Site: h.SiteName, Path: h.Path,
		Search: r.URL.Query().Get("q"), Flash: flashOK[r.URL.Query().Get("ok")], FlashErr: flashErr[r.URL.Query().Get("err")], Data: data}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "layout", pd); err != nil {
		h.Log.Error("render template", "page", page, "err", err)
		http.Error(w, "lỗi hiển thị", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", csp)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.WriteHeader(code)
	w.Write(buf.Bytes())
}

func (h *Handler) fail(w http.ResponseWriter, err error) {
	h.Log.Error("trang quản trị", "err", err)
	http.Error(w, "lỗi đọc dữ liệu", http.StatusInternalServerError)
}

func (h *Handler) redirect(w http.ResponseWriter, r *http.Request, path string) {
	http.Redirect(w, r, h.Path+path, http.StatusSeeOther)
}

func fmtBytes(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1<<20:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	case n < 1<<30:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	default:
		return fmt.Sprintf("%.2f GB", float64(n)/(1<<30))
	}
}

func fmtNum(v any) string {
	var n int64
	switch x := v.(type) {
	case int:
		n = int64(x)
	case int64:
		n = x
	default:
		return fmt.Sprint(v)
	}
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(c)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

func ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "vừa xong"
	case d < time.Hour:
		return fmt.Sprintf("%d phút trước", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d giờ trước", int(d.Hours()))
	default:
		return fmt.Sprintf("%d ngày trước", int(d.Hours()/24))
	}
}

// pager là dữ liệu phân trang.
type pager struct {
	Page, Pages int
	Total       int64
	Prev, Next  string
	Links       []pageLink
}

type pageLink struct {
	N       int
	URL     string
	Current bool
	Gap     bool
}

func newPager(r *http.Request, page, perPage int, total int64) pager {
	pages := int((total + int64(perPage) - 1) / int64(perPage))
	if pages < 1 {
		pages = 1
	}
	u := func(n int) string {
		q := r.URL.Query()
		q.Del("ok")
		q.Del("err")
		q.Set("page", strconv.Itoa(n))
		return r.URL.Path + "?" + q.Encode()
	}
	p := pager{Page: page, Pages: pages, Total: total}
	if page > 1 {
		p.Prev = u(page - 1)
	}
	if page < pages {
		p.Next = u(page + 1)
	}
	last := 0
	for n := 1; n <= pages; n++ {
		if n == 1 || n == pages || (n >= page-2 && n <= page+2) {
			if last != 0 && n-last > 1 {
				p.Links = append(p.Links, pageLink{Gap: true})
			}
			p.Links = append(p.Links, pageLink{N: n, URL: u(n), Current: n == page})
			last = n
		}
	}
	return p
}

func pageParam(r *http.Request) int {
	n, err := strconv.Atoi(r.URL.Query().Get("page"))
	if err != nil || n < 1 {
		return 1
	}
	return n
}
