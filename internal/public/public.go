// Package public là trang người dùng: nhập địa chỉ (@flashmail.pro, @mail-jp.net…), xác minh
// Google reCAPTCHA (kèm giới hạn tốc độ theo IP để chống dò hàng loạt), rồi xem
// hộp thư với thông báo thư mới theo thời gian thực (long-poll).
package public

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"html/template"
	"io/fs"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"mailjp/internal/captcha"
	"mailjp/internal/db"
	"mailjp/internal/httpx"
	"mailjp/internal/hub"
	"mailjp/internal/mailaddr"
	"mailjp/internal/mailparse"
	"mailjp/internal/ratelimit"
	"mailjp/internal/stats"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticRoot embed.FS

var staticFS, _ = fs.Sub(staticRoot, "static")

var assetVersion = httpx.AssetVersion(staticFS)

// Options cấu hình trang người dùng.
type Options struct {
	DB       *db.DB
	Hub      *hub.Hub
	Domains  mailaddr.Domains
	Reserved []string // tên hộp thư dành riêng: người dùng không mở được (xem config.Reserved)
	Captcha  *captcha.Verifier
	Counters *stats.Counters
	Tokens   *Tokens
	IP       httpx.IPResolver
	Log      *slog.Logger

	SiteName         string
	SupportURL       string // liên kết nút hỗ trợ (Zalo) ở góc phải dưới; rỗng = ẩn nút
	RecaptchaSiteKey string
	RecaptchaVersion string
	Retention        time.Duration
	MaxWait          time.Duration

	AccessPerMinute  int // số lần gọi /api/access mỗi IP mỗi phút
	MailboxesPerHour int // số hộp thư khác nhau mỗi IP mỗi giờ
	APIPerMinute     int // số request API hộp thư mỗi IP mỗi phút
}

// Handler phục vụ trang người dùng và API hộp thư.
type Handler struct {
	Options
	access   *ratelimit.Limiter
	api      *ratelimit.Limiter
	distinct *ratelimit.Distinct
	reserved map[string]bool
	page     *template.Template
}

// New tạo Handler.
func New(o Options) (*Handler, error) {
	t, err := template.New("").Funcs(template.FuncMap{
		"asset": func(name string) string { return "/static/" + name + "?v=" + assetVersion },
		// tách tên ở tiêu đề theo dấu "-" để giãn khoảng hai bên dấu (MAIL - JP.NET)
		"splitDash": func(s string) []string { return strings.Split(s, "-") },
	}).ParseFS(templateFS, "templates/index.html")
	if err != nil {
		return nil, err
	}
	burst := max(o.AccessPerMinute/2, 3)
	reserved := map[string]bool{}
	for _, l := range o.Reserved {
		reserved[strings.ToLower(l)] = true
	}
	return &Handler{
		Options:  o,
		access:   ratelimit.New(o.AccessPerMinute, min(burst, o.AccessPerMinute)),
		api:      ratelimit.New(o.APIPerMinute, max(o.APIPerMinute/2, 10)),
		distinct: ratelimit.NewDistinct(o.MailboxesPerHour, time.Hour),
		reserved: reserved,
		page:     t,
	}, nil
}

// isReserved cho biết địa chỉ (đã chuẩn hoá) có phần tên nằm trong danh sách dành riêng.
func (h *Handler) isReserved(addr string) bool {
	at := strings.LastIndexByte(addr, '@')
	return at > 0 && h.reserved[addr[:at]]
}

// Register gắn route vào mux.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.Handle("GET /static/", http.StripPrefix("/static/", httpx.CacheStatic(http.FileServerFS(staticFS))))
	mux.HandleFunc("GET /{$}", h.index)
	mux.HandleFunc("GET /inbox/", inboxRedirect)
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/static/favicon.svg?v="+assetVersion, http.StatusMovedPermanently)
	})
	mux.HandleFunc("GET /robots.txt", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write([]byte("User-agent: *\nAllow: /$\nDisallow: /inbox/\nDisallow: /api/\n"))
	})
	mux.HandleFunc("GET /healthz", h.healthz)

	mux.HandleFunc("POST /api/access", h.postAccess)
	mux.HandleFunc("GET /api/inbox", h.withMailbox(h.getInbox))
	mux.HandleFunc("DELETE /api/inbox", h.withMailbox(h.clearInbox))
	mux.HandleFunc("GET /api/inbox/messages/{id}", h.withMailbox(h.getMessage))
	mux.HandleFunc("DELETE /api/inbox/messages/{id}", h.withMailbox(h.deleteMessage))
	mux.HandleFunc("GET /api/inbox/messages/{id}/attachments/{idx}", h.withMailbox(h.getAttachment))
}

// csp cho trang người dùng: chỉ chạy script của site và của Google reCAPTCHA.
// Thư hiển thị trong iframe srcdoc kế thừa CSP này (sandbox không cho chạy script).
// Thư đã được xoá mọi URL; img-src/font-src chỉ cho ảnh, font của site và data: (ảnh
// nhúng trong thư) để dù bộ lọc có sót thì trình duyệt cũng không tải gì từ ngoài.
// pcccdaihiep.com: ảnh nút Zalo.
const csp = "default-src 'self'; " +
	"script-src 'self' https://www.google.com/recaptcha/ https://www.gstatic.com/recaptcha/; " +
	"frame-src https://www.google.com/recaptcha/ https://recaptcha.google.com/recaptcha/; " +
	"style-src 'self' 'unsafe-inline'; img-src 'self' data: https://pcccdaihiep.com; font-src 'self' data:; " +
	"connect-src 'self'; frame-ancestors 'none'; form-action 'self'; base-uri 'self'; object-src 'none'"

type pageData struct {
	SiteName         string
	Domains          []string
	DomainsJSON      string
	DomainsText      string   // "@flashmail.pro, @mail-jp.net" cho tiêu đề và mô tả trang
	HeroNames        []string // tên ở tiêu đề trang chủ: tên site rồi các domain còn lại ("mail-jp.net & flashmail.pro")
	EmailPlaceholder string   // gợi ý ô nhập: "example@flashmail.pro / mail-jp.net"
	ReservedJSON     string   // tên dành riêng, để trang báo lỗi ngay trước khi làm captcha
	RecaptchaSiteKey string
	RecaptchaVersion string
	RetentionDays    int
	MaxWait          int
	SupportURL       string
}

func (h *Handler) index(w http.ResponseWriter, r *http.Request) {
	dj, _ := json.Marshal(h.Domains)
	rj, _ := json.Marshal(append([]string{}, h.Reserved...))
	data := pageData{
		SiteName: h.SiteName, Domains: h.Domains, DomainsJSON: string(dj), DomainsText: "@" + strings.Join(h.Domains, ", @"),
		ReservedJSON:     string(rj),
		RecaptchaSiteKey: h.RecaptchaSiteKey, RecaptchaVersion: h.RecaptchaVersion,
		RetentionDays: int(math.Round(h.Retention.Hours() / 24)), MaxWait: int(h.MaxWait.Seconds()),
		SupportURL: h.SupportURL,
		HeroNames:  heroNames(h.SiteName, h.Domains), EmailPlaceholder: "example@" + strings.Join(h.Domains, " / "),
	}
	if !h.Captcha.Enabled() {
		data.RecaptchaSiteKey = ""
	}
	var buf bytes.Buffer
	if err := h.page.ExecuteTemplate(&buf, "index.html", data); err != nil {
		h.Log.Error("render trang chủ", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Security-Policy", csp)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	w.Write(buf.Bytes())
}

// inboxRedirect: bản cũ đặt địa chỉ email trong đường dẫn (/inbox/<email>). Nay
// email không bao giờ nằm trong URL: liên kết, dấu trang cũ đều chuyển về trang
// chủ, không mang theo email (cũng không điền sẵn vào ô nhập).
func inboxRedirect(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, "/", http.StatusFound)
}

// heroNames: tên site đứng đầu, sau đó là các domain nhận thư khác tên site.
func heroNames(site string, domains []string) []string {
	names := []string{site}
	for _, d := range domains {
		if !strings.EqualFold(d, site) {
			names = append(names, d)
		}
	}
	return names
}

func (h *Handler) healthz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if err := h.DB.Ping(ctx); err != nil {
		httpx.Error(w, http.StatusServiceUnavailable, "db_unavailable")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type accessRequest struct {
	Email   string `json:"email"`
	Captcha string `json:"captcha"`
}

// postAccess: người dùng bấm "Truy cập". Thứ tự kiểm tra: giới hạn tốc độ →
// địa chỉ hợp lệ → giới hạn số hộp thư khác nhau → captcha → cấp token.
func (h *Handler) postAccess(w http.ResponseWriter, r *http.Request) {
	ip := h.IP.IP(r)
	if ok, wait := h.access.Allow(ip); !ok {
		h.Counters.Blocked()
		retry := int(math.Ceil(wait.Seconds()))
		w.Header().Set("Retry-After", strconv.Itoa(retry))
		httpx.Error(w, http.StatusTooManyRequests, "rate_limited", "retryAfter", retry)
		return
	}
	var req accessRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		httpx.Error(w, http.StatusBadRequest, "bad_request")
		return
	}
	addr, ok, domainOK := h.Domains.ParseAllowed(req.Email)
	if !ok {
		httpx.Error(w, http.StatusBadRequest, "invalid_email")
		return
	}
	if !domainOK {
		httpx.Error(w, http.StatusBadRequest, "domain_not_allowed", "domains", h.Domains)
		return
	}
	if h.isReserved(addr) {
		h.Log.Info("chặn mở hộp thư dành riêng", "ip", ip, "mailbox", addr)
		httpx.Error(w, http.StatusForbidden, "reserved_mailbox")
		return
	}
	if !h.distinct.Check(ip, addr) {
		h.Counters.Blocked()
		h.Log.Warn("IP mở quá nhiều hộp thư", "ip", ip)
		httpx.Error(w, http.StatusTooManyRequests, "too_many_mailboxes", "retryAfter", 3600)
		return
	}
	if err := h.Captcha.Verify(r.Context(), req.Captcha, ip); err != nil {
		switch {
		case errors.Is(err, captcha.ErrMissing):
			httpx.Error(w, http.StatusBadRequest, "captcha_required")
		case errors.Is(err, captcha.ErrUnavailable):
			h.Log.Error("không xác minh được captcha", "err", err)
			httpx.Error(w, http.StatusServiceUnavailable, "captcha_unavailable")
		case errors.Is(err, captcha.ErrConfig):
			h.Log.Error("Google từ chối RECAPTCHA_SECRET_KEY: khoá bí mật sai, hãy chép lại Khóa bí mật của đúng khoá đang dùng làm RECAPTCHA_SITE_KEY", "err", err)
			httpx.Error(w, http.StatusServiceUnavailable, "captcha_unavailable")
		default:
			h.Counters.Blocked()
			// invalid-input-response ở MỌI lượt thường là khoá bí mật của một khoá khác
			// (không cùng cặp với RECAPTCHA_SITE_KEY).
			h.Log.Info("captcha sai", "ip", ip, "err", err)
			httpx.Error(w, http.StatusBadRequest, "captcha_failed")
		}
		return
	}
	h.distinct.Add(ip, addr)
	h.Counters.Access()
	tok, exp := h.Tokens.Issue(addr)
	h.Log.Info("mở hộp thư", "ip", ip, "mailbox", addr)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok", "email": addr, "token": tok, "expiresAt": exp})
}

type mailboxHandler func(w http.ResponseWriter, r *http.Request, addr string)

// withMailbox kiểm tra token (header Authorization: Bearer) và giới hạn tốc độ.
func (h *Handler) withMailbox(next mailboxHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ip := h.IP.IP(r)
		if ok, wait := h.api.Allow(ip); !ok {
			h.Counters.Blocked()
			retry := int(math.Ceil(wait.Seconds()))
			w.Header().Set("Retry-After", strconv.Itoa(retry))
			httpx.Error(w, http.StatusTooManyRequests, "rate_limited", "retryAfter", retry)
			return
		}
		tok, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		addr, ok := h.Tokens.Verify(strings.TrimSpace(tok))
		if !ok || h.isReserved(addr) {
			httpx.Error(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		next(w, r, addr)
	}
}

const pageLimit = 100

func (h *Handler) getInbox(w http.ResponseWriter, r *http.Request, addr string) {
	q := r.URL.Query()
	var since int64
	if v := q.Get("since"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			httpx.Error(w, http.StatusBadRequest, "invalid_since")
			return
		}
		since = n
	}
	var wait time.Duration
	if v := q.Get("wait"); v != "" {
		n, err := strconv.ParseFloat(v, 64)
		if err != nil || n < 0 {
			httpx.Error(w, http.StatusBadRequest, "invalid_wait")
			return
		}
		wait = min(time.Duration(n*float64(time.Second)), h.MaxWait)
	}
	msgs, err := WaitForMessages(r.Context(), h.DB, h.Hub, addr, since, wait, pageLimit)
	if err != nil {
		if r.Context().Err() != nil {
			return // client đã ngắt
		}
		h.Log.Error("đọc hộp thư", "err", err)
		httpx.Error(w, http.StatusInternalServerError, "internal")
		return
	}
	stripSummaries(msgs)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"status": "ok", "email": addr, "messages": msgs, "now": time.Now().Unix(),
		"retention": int64(h.Retention.Seconds()),
	})
}

// WaitForMessages trả thư có id > since; nếu chưa có và wait > 0 thì chờ tới
// khi có thư mới (long-poll), hết wait hoặc client ngắt. Đăng ký nhận báo trước
// khi đọc DB nên không bao giờ sót thư tới giữa hai bước.
func WaitForMessages(ctx context.Context, d *db.DB, hb *hub.Hub, addr string, since int64, wait time.Duration, limit int) ([]db.Summary, error) {
	if wait <= 0 {
		return d.ListMailbox(ctx, addr, since, limit)
	}
	ch, release := hb.Subscribe(addr)
	defer release()
	msgs, err := d.ListMailbox(ctx, addr, since, limit)
	if err != nil || len(msgs) > 0 {
		return msgs, err
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-ch:
	case <-t.C:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return d.ListMailbox(ctx, addr, since, limit)
}

func (h *Handler) clearInbox(w http.ResponseWriter, r *http.Request, addr string) {
	n, err := h.DB.DeleteMailbox(r.Context(), addr)
	if err != nil {
		h.Log.Error("xóa hộp thư", "err", err)
		httpx.Error(w, http.StatusInternalServerError, "internal")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok", "deleted": n})
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

// MessageView là thư trả cho giao diện: HTML đã chuẩn bị để hiển thị an toàn.
type MessageView struct {
	*db.Message
	ExpiresAt int64 `json:"expiresAt"`
}

// LoadMessageView đọc thư và chuẩn bị HTML (ảnh nhúng cid:, liên kết an toàn).
func LoadMessageView(ctx context.Context, d *db.DB, id int64, mailbox string, retention time.Duration) (*MessageView, error) {
	m, err := d.GetMessage(ctx, id, mailbox)
	if err != nil {
		return nil, err
	}
	var raw []byte
	if strings.Contains(strings.ToLower(m.HTML), "cid:") {
		raw, _ = d.Raw(ctx, id)
	}
	m.HTML = mailparse.PrepareHTML(m.HTML, raw)
	return &MessageView{Message: m, ExpiresAt: m.ReceivedAt + int64(retention.Seconds())}, nil
}

func (h *Handler) getMessage(w http.ResponseWriter, r *http.Request, addr string) {
	id, ok := pathID(r)
	if !ok {
		httpx.Error(w, http.StatusNotFound, "not_found")
		return
	}
	v, err := LoadMessageView(r.Context(), h.DB, id, addr, h.Retention)
	if errors.Is(err, db.ErrNotFound) {
		httpx.Error(w, http.StatusNotFound, "not_found")
		return
	}
	if err != nil {
		h.Log.Error("đọc thư", "err", err)
		httpx.Error(w, http.StatusInternalServerError, "internal")
		return
	}
	v.RemoteIP = "" // không lộ IP máy gửi cho người dùng
	stripMessage(v.Message)
	if !v.Seen {
		if err := h.DB.MarkSeen(r.Context(), id); err == nil {
			v.Seen = true
		}
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok", "message": v})
}

func (h *Handler) deleteMessage(w http.ResponseWriter, r *http.Request, addr string) {
	id, ok := pathID(r)
	if !ok {
		httpx.Error(w, http.StatusNotFound, "not_found")
		return
	}
	deleted, err := h.DB.DeleteMessage(r.Context(), id, addr)
	if err != nil {
		h.Log.Error("xóa thư", "err", err)
		httpx.Error(w, http.StatusInternalServerError, "internal")
		return
	}
	if !deleted {
		httpx.Error(w, http.StatusNotFound, "not_found")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

// ServeAttachment trả tệp đính kèm thứ idx của thư id (mailbox rỗng = không kiểm tra hộp thư).
func ServeAttachment(w http.ResponseWriter, r *http.Request, d *db.DB, log *slog.Logger, id int64, idxStr, mailbox string) {
	if name, ct, data, ok := loadAttachment(w, r, d, log, id, idxStr, mailbox); ok {
		httpx.ServeDownload(w, name, ct, data)
	}
}

// loadAttachment đọc tệp đính kèm; lỗi thì tự trả 404 và ok = false.
func loadAttachment(w http.ResponseWriter, r *http.Request, d *db.DB, log *slog.Logger, id int64, idxStr, mailbox string) (name, ct string, data []byte, ok bool) {
	idx, err := strconv.Atoi(idxStr)
	if err != nil || idx < 0 {
		httpx.Error(w, http.StatusNotFound, "not_found")
		return
	}
	if _, err := d.GetMessage(r.Context(), id, mailbox); err != nil {
		httpx.Error(w, http.StatusNotFound, "not_found")
		return
	}
	raw, err := d.Raw(r.Context(), id)
	if err != nil {
		httpx.Error(w, http.StatusNotFound, "not_found")
		return
	}
	name, ct, data, err = mailparse.Part(raw, idx)
	if err != nil {
		if !errors.Is(err, mailparse.ErrNoPart) {
			log.Warn("đọc tệp đính kèm", "id", id, "err", err)
		}
		httpx.Error(w, http.StatusNotFound, "not_found")
		return
	}
	return name, ct, data, true
}

func (h *Handler) getAttachment(w http.ResponseWriter, r *http.Request, addr string) {
	id, ok := pathID(r)
	if !ok {
		httpx.Error(w, http.StatusNotFound, "not_found")
		return
	}
	if name, ct, data, ok := loadAttachment(w, r, h.DB, h.Log, id, r.PathValue("idx"), addr); ok {
		name, ct, data = stripAttachment(name, ct, data) // tệp dạng chữ: xoá URL
		httpx.ServeDownload(w, name, ct, data)
	}
}
