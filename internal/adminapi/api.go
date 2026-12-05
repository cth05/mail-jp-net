// Package adminapi là REST API chỉ dành cho admin, ẩn khỏi trang người dùng:
// không có liên kết hay mã nào phía client gọi tới, và mọi request thiếu/sai
// API key (hoặc từ IP ngoài danh sách cho phép) đều nhận đúng response 404 mặc
// định như đường dẫn không tồn tại.
//
//	GET    /api/admin/v1/messages?email=&since=&wait=&limit=      thư của một hộp thư (đầy đủ nội dung)
//	GET    /api/admin/v1/messages?q=&domain=&from=&to=&limit=&offset=  tìm thư trong toàn hệ thống
//	GET    /api/admin/v1/messages/{id}                            một thư
//	GET    /api/admin/v1/messages/{id}/raw                        mail gốc (.eml)
//	GET    /api/admin/v1/messages/{id}/attachments/{idx}          tệp đính kèm
//	DELETE /api/admin/v1/messages/{id}                            xóa thư
//	GET    /api/admin/v1/mailboxes?q=&domain=&limit=&offset=      danh sách hộp thư
//	DELETE /api/admin/v1/mailboxes/{email}                        xóa cả hộp thư
//	GET    /api/admin/v1/stats?period=day|week|month&n=           thống kê
package adminapi

import (
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"mailjp/internal/db"
	"mailjp/internal/httpx"
	"mailjp/internal/hub"
	"mailjp/internal/mailaddr"
	"mailjp/internal/public"
	"mailjp/internal/ratelimit"
	"mailjp/internal/stats"
)

// Prefix là tiền tố của mọi endpoint.
const Prefix = "/api/admin/v1"

// Handler gom phụ thuộc của API.
type Handler struct {
	DB        *db.DB
	Hub       *hub.Hub
	Keys      *KeyHolder
	Stats     *stats.Service
	Domains   mailaddr.Domains
	IP        httpx.IPResolver
	Allow     []netip.Prefix // rỗng = mọi IP (vẫn cần API key)
	MaxWait   time.Duration
	Retention time.Duration
	Log       *slog.Logger

	fails *ratelimit.Limiter
}

// Register gắn route vào mux.
func (h *Handler) Register(mux *http.ServeMux) {
	h.fails = ratelimit.New(20, 20) // tối đa 20 lần sai key mỗi phút mỗi IP
	route := func(pattern string, fn http.HandlerFunc) {
		method, path, _ := strings.Cut(pattern, " ")
		mux.Handle(method+" "+Prefix+path, h.auth(fn))
	}
	route("GET /messages", h.listMessages)
	route("GET /messages/{id}", h.getMessage)
	route("GET /messages/{id}/raw", h.getRaw)
	route("GET /messages/{id}/attachments/{idx}", h.getAttachment)
	route("DELETE /messages/{id}", h.deleteMessage)
	route("GET /mailboxes", h.listMailboxes)
	route("DELETE /mailboxes/{email}", h.deleteMailbox)
	route("GET /stats", h.getStats)
	mux.Handle(Prefix+"/", h.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpx.Error(w, http.StatusNotFound, "unknown_endpoint")
	})))
}

func (h *Handler) allowedIP(ip string) bool {
	if len(h.Allow) == 0 {
		return true
	}
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	for _, p := range h.Allow {
		if p.Contains(a.Unmap()) {
			return true
		}
	}
	return false
}

// auth: sai IP, thiếu hoặc sai key → 404 giống hệt đường dẫn không tồn tại.
func (h *Handler) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := h.IP.IP(r)
		if !h.allowedIP(ip) {
			http.NotFound(w, r)
			return
		}
		key := r.Header.Get("X-API-Key")
		if key == "" {
			key, _ = strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		}
		if !h.Keys.Verify(strings.TrimSpace(key)) {
			if ok, _ := h.fails.Allow(ip); ok && key != "" {
				h.Log.Warn("REST API admin: sai API key", "ip", ip, "path", r.URL.Path)
			}
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func intParam(r *http.Request, name string, def, lo, hi int) (int, bool) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return def, true
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, false
	}
	return min(max(n, lo), hi), true
}

func (h *Handler) parseDay(v string, end bool) (int64, bool) {
	if v == "" {
		return 0, true
	}
	if n, err := strconv.ParseInt(v, 10, 64); err == nil {
		return n, true // unix giây
	}
	t, err := time.ParseInLocation(stats.DayFormat, v, h.Stats.Loc)
	if err != nil {
		return 0, false
	}
	if end {
		t = t.AddDate(0, 0, 1) // "to" tính cả ngày đó
	}
	return t.Unix(), true
}

func (h *Handler) listMessages(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, ok := intParam(r, "limit", 50, 1, 500)
	if !ok {
		httpx.Error(w, http.StatusBadRequest, "invalid_limit")
		return
	}
	if email := q.Get("email"); email != "" {
		addr, valid, _ := h.Domains.ParseAllowed(email)
		if !valid {
			httpx.Error(w, http.StatusBadRequest, "invalid_email")
			return
		}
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
		// Long-poll trên danh sách rút gọn, có thư mới thì mới đọc đầy đủ.
		sums, err := public.WaitForMessages(r.Context(), h.DB, h.Hub, addr, since, wait, limit)
		if err != nil {
			if r.Context().Err() == nil {
				h.fail(w, err)
			}
			return
		}
		msgs := []db.Message{}
		if len(sums) > 0 {
			if msgs, err = h.DB.ListMailboxFull(r.Context(), addr, since, limit); err != nil {
				h.fail(w, err)
				return
			}
		}
		status := "ok"
		if len(msgs) == 0 {
			status = "empty"
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": status, "email": addr, "count": len(msgs), "messages": msgs})
		return
	}

	offset, ok := intParam(r, "offset", 0, 0, 1<<30)
	if !ok {
		httpx.Error(w, http.StatusBadRequest, "invalid_offset")
		return
	}
	from, ok1 := h.parseDay(q.Get("from"), false)
	to, ok2 := h.parseDay(q.Get("to"), true)
	if !ok1 || !ok2 {
		httpx.Error(w, http.StatusBadRequest, "invalid_date")
		return
	}
	domain, ok := domainParam(q.Get("domain"))
	if !ok {
		httpx.Error(w, http.StatusBadRequest, "invalid_domain")
		return
	}
	list, total, err := h.DB.SearchMessages(r.Context(), db.Filter{Query: q.Get("q"), Domain: domain, From: from, To: to, Offset: offset, Limit: limit})
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok", "total": total, "offset": offset, "limit": limit, "messages": list})
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

func (h *Handler) getMessage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		httpx.Error(w, http.StatusNotFound, "not_found")
		return
	}
	m, err := h.DB.GetMessage(r.Context(), id, "")
	if errors.Is(err, db.ErrNotFound) {
		httpx.Error(w, http.StatusNotFound, "not_found")
		return
	}
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok", "message": m,
		"expiresAt": m.ReceivedAt + int64(h.Retention.Seconds())})
}

func (h *Handler) getRaw(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		httpx.Error(w, http.StatusNotFound, "not_found")
		return
	}
	raw, err := h.DB.Raw(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		httpx.Error(w, http.StatusNotFound, "not_found")
		return
	}
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.ServeDownload(w, "message-"+strconv.FormatInt(id, 10)+".eml", "message/rfc822", raw)
}

func (h *Handler) getAttachment(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		httpx.Error(w, http.StatusNotFound, "not_found")
		return
	}
	public.ServeAttachment(w, r, h.DB, h.Log, id, r.PathValue("idx"), "")
}

func (h *Handler) deleteMessage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		httpx.Error(w, http.StatusNotFound, "not_found")
		return
	}
	deleted, err := h.DB.DeleteMessage(r.Context(), id, "")
	if err != nil {
		h.fail(w, err)
		return
	}
	if !deleted {
		httpx.Error(w, http.StatusNotFound, "not_found")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok", "deleted": 1})
}

func (h *Handler) listMailboxes(w http.ResponseWriter, r *http.Request) {
	limit, ok1 := intParam(r, "limit", 50, 1, 500)
	offset, ok2 := intParam(r, "offset", 0, 0, 1<<30)
	if !ok1 || !ok2 {
		httpx.Error(w, http.StatusBadRequest, "invalid_paging")
		return
	}
	domain, ok := domainParam(r.URL.Query().Get("domain"))
	if !ok {
		httpx.Error(w, http.StatusBadRequest, "invalid_domain")
		return
	}
	list, total, err := h.DB.ListMailboxes(r.Context(), r.URL.Query().Get("q"), domain, offset, limit)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok", "total": total, "offset": offset, "limit": limit, "mailboxes": list})
}

func (h *Handler) deleteMailbox(w http.ResponseWriter, r *http.Request) {
	addr, valid, _ := h.Domains.ParseAllowed(r.PathValue("email"))
	if !valid {
		httpx.Error(w, http.StatusBadRequest, "invalid_email")
		return
	}
	n, err := h.DB.DeleteMailbox(r.Context(), addr)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok", "email": addr, "deleted": n})
}

func (h *Handler) getStats(w http.ResponseWriter, r *http.Request) {
	period := r.URL.Query().Get("period")
	if period == "" {
		period = stats.PeriodDay
	}
	defN := map[string]int{stats.PeriodDay: 30, stats.PeriodWeek: 12, stats.PeriodMonth: 12}[period]
	if defN == 0 {
		httpx.Error(w, http.StatusBadRequest, "invalid_period")
		return
	}
	n, ok := intParam(r, "n", defN, 1, 366)
	if !ok {
		httpx.Error(w, http.StatusBadRequest, "invalid_n")
		return
	}
	series, err := h.Stats.Series(r.Context(), period, n)
	if err != nil {
		h.fail(w, err)
		return
	}
	ov, err := h.DB.GetOverview(r.Context())
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok", "period": period, "domains": h.Domains, "buckets": series, "stored": ov})
}

// domainParam chuẩn hoá tham số domain (bỏ @ ở đầu, chữ thường). Rỗng = không lọc.
func domainParam(v string) (string, bool) {
	v = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(v), "@"))
	if v == "" {
		return "", true
	}
	return v, mailaddr.ValidHost(v)
}

func (h *Handler) fail(w http.ResponseWriter, err error) {
	h.Log.Error("REST API admin", "err", err)
	httpx.Error(w, http.StatusInternalServerError, "internal")
}
