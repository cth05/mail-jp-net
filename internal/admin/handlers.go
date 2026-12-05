package admin

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"

	"mailjp/internal/adminapi"
	"mailjp/internal/db"
	"mailjp/internal/httpx"
	"mailjp/internal/mailaddr"
	"mailjp/internal/public"
	"mailjp/internal/stats"
)

// ---------------------------------------------------------------- đăng nhập

type loginData struct{ Error string }

func (h *Handler) loginPage(w http.ResponseWriter, r *http.Request) {
	if h.Auth.session(r) != "" {
		h.redirect(w, r, "/")
		return
	}
	h.render(w, r, "login", "Đăng nhập", loginData{})
}

func (h *Handler) loginSubmit(w http.ResponseWriter, r *http.Request) {
	ip := h.IP.IP(r)
	if d := h.Auth.limiter.Locked(ip); d > 0 {
		h.renderStatus(w, r, http.StatusTooManyRequests, "login", "Đăng nhập",
			loginData{Error: fmt.Sprintf("Sai quá nhiều lần. Thử lại sau %d phút.", int(d.Minutes())+1)})
		return
	}
	pw := r.PostFormValue("password")
	if bcrypt.CompareHashAndPassword([]byte(h.Auth.PasswordHash()), []byte(pw)) != nil {
		h.Auth.limiter.Fail(ip)
		h.Log.Warn("đăng nhập admin sai", "ip", ip)
		h.renderStatus(w, r, http.StatusUnauthorized, "login", "Đăng nhập", loginData{Error: "Mật khẩu không đúng."})
		return
	}
	h.Auth.limiter.Success(ip)
	h.Auth.IssueSession(w)
	h.Log.Info("đăng nhập admin thành công", "ip", ip)
	h.redirect(w, r, "/")
}

func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	h.Auth.ClearSession(w)
	h.redirect(w, r, "/login")
}

// ---------------------------------------------------------------- tổng quan

type dashboardData struct {
	Domains   []string
	Retention int
}

func (h *Handler) dashboardPage(w http.ResponseWriter, r *http.Request) {
	h.render(w, r, "dashboard", "Tổng quan", dashboardData{Domains: h.Domains, Retention: int(h.Retention.Hours() / 24)})
}

type tiles struct {
	Today         int64  `json:"today"`
	Yesterday     int64  `json:"yesterday"`
	Week          int64  `json:"week"`
	LastWeek      int64  `json:"lastWeek"`
	Month         int64  `json:"month"`
	LastMonth     int64  `json:"lastMonth"`
	AccessesToday int64  `json:"accessesToday"`
	BlockedToday  int64  `json:"blockedToday"`
	RejectedToday int64  `json:"rejectedToday"`
	AllTime       int64  `json:"allTime"`
	Stored        int64  `json:"stored"`
	Mailboxes     int64  `json:"mailboxes"`
	Unread        int64  `json:"unread"`
	StoredBytes   int64  `json:"storedBytes"`
	DBBytes       int64  `json:"dbBytes"`
	Waiting       int64  `json:"waiting"`
	UptimeSeconds int64  `json:"uptimeSeconds"`
	TodayKey      string `json:"todayKey"`
	WeekKey       string `json:"weekKey"`
	MonthKey      string `json:"monthKey"`
}

func (h *Handler) loadTiles(r *http.Request) (tiles, error) {
	ctx := r.Context()
	var t tiles
	day, err := h.Stats.Series(ctx, stats.PeriodDay, 2)
	if err != nil {
		return t, err
	}
	week, err := h.Stats.Series(ctx, stats.PeriodWeek, 2)
	if err != nil {
		return t, err
	}
	month, err := h.Stats.Series(ctx, stats.PeriodMonth, 2)
	if err != nil {
		return t, err
	}
	all, err := h.DB.TotalAllTime(ctx)
	if err != nil {
		return t, err
	}
	ov, err := h.DB.GetOverview(ctx)
	if err != nil {
		return t, err
	}
	_, dbTotal, err := h.DB.SizeBytes(ctx)
	if err != nil {
		return t, err
	}
	t.Yesterday, t.Today = day[0].Received, day[1].Received
	t.LastWeek, t.Week = week[0].Received, week[1].Received
	t.LastMonth, t.Month = month[0].Received, month[1].Received
	t.AccessesToday, t.BlockedToday, t.RejectedToday = day[1].Accesses, day[1].Blocked, day[1].Rejected
	t.TodayKey, t.WeekKey, t.MonthKey = day[1].Key, week[1].Key, month[1].Key
	t.AllTime = all.Received
	t.Stored, t.Mailboxes, t.Unread, t.StoredBytes = ov.Messages, ov.Mailboxes, ov.Unread, ov.Bytes
	t.DBBytes = dbTotal
	t.Waiting = h.Hub.Waiting()
	t.UptimeSeconds = int64(time.Since(h.Started).Seconds())
	return t, nil
}

// statsJSON trả số liệu cho trang Tổng quan (tự làm mới mỗi 15 giây).
func (h *Handler) statsJSON(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	period := r.URL.Query().Get("period")
	n := map[string]int{stats.PeriodDay: 30, stats.PeriodWeek: 12, stats.PeriodMonth: 12}[period]
	if n == 0 {
		period, n = stats.PeriodDay, 30
	}
	t, err := h.loadTiles(r)
	if err != nil {
		h.fail(w, err)
		return
	}
	series, err := h.Stats.Series(ctx, period, n)
	if err != nil {
		h.fail(w, err)
		return
	}
	_, hourly, err := h.Stats.Detail(ctx, stats.PeriodDay, h.Stats.Today())
	if err != nil {
		h.fail(w, err)
		return
	}
	now := time.Now()
	from := now.Add(-h.Retention).Unix()
	topMb, err := h.DB.TopMailboxes(ctx, from, now.Unix()+1, 8)
	if err != nil {
		h.fail(w, err)
		return
	}
	topSend, err := h.DB.TopSenders(ctx, from, now.Unix()+1, 8)
	if err != nil {
		h.fail(w, err)
		return
	}
	recent, _, err := h.DB.SearchMessages(ctx, db.Filter{Limit: 8})
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"period": period, "tiles": t, "series": series, "hourly": hourly,
		"topMailboxes": topMb, "topSenders": topSend, "recent": recent, "now": now.Unix(), "domains": h.Domains,
	})
}

// ---------------------------------------------------------------- chi tiết thống kê

type statsDetailData struct {
	Period      string
	PeriodName  string
	Total       stats.Bucket
	Parts       []stats.Bucket
	PartsJSON   string
	ChildPeriod string // "day" nếu dòng chi tiết bấm được (tuần/tháng → ngày)
	Prev, Next  string
	StartDate   string
	EndDate     string // ngày cuối (tính cả)
	Stored      int64
	TopMbs      []db.Count
	TopSenders  []db.Count
	Messages    []db.Summary
	Purged      bool // khoảng thời gian đã quá hạn lưu trữ, thư đã bị dọn
	Retention   int
	Rows        []partRow   // các dòng của bảng chi tiết (Parts kèm số thư theo domain)
	MultiDomain bool        // có hơn một domain nhận → hiện thống kê theo domain
	DomainRows  []domainRow // tổng thư nhận theo domain trong khoảng này
	DomainCols  []domainCol // cột theo domain của bảng chi tiết (chỉ tuần/tháng)
	ShowOther   bool        // bảng chi tiết có cột "Khác"
	DomainsJSON string      // domain cho biểu đồ cột chồng (rỗng = biểu đồ một màu)
}

// maxDomainSeries là số domain (theo thứ tự cấu hình) có màu riêng trên biểu đồ;
// domain thứ ba trở đi và thư chưa phân loại gộp vào nhóm "Khác" màu xám.
// Giữ khớp với MAX_DOM trong static/dashboard.js.
const maxDomainSeries = 2

// domainSlot trả màu của domain cấu hình thứ i: 1, 2 hoặc 0 (xám).
func domainSlot(i int) int {
	if i >= 0 && i < maxDomainSeries {
		return i + 1
	}
	return 0
}

// domainRow là một dòng "thư nhận theo domain".
type domainRow struct {
	Domain   string // rỗng = thư chưa phân loại (nhận trước khi có thống kê theo domain)
	Received int64
	Bytes    int64
	Pct      int
	Active   bool // domain đang cấu hình nhận mail
	Slot     int  // màu, xem domainSlot
}

type domainCol struct {
	Domain string
	Slot   int
}

// domCell là số thư của một domain trong một dòng của bảng chi tiết.
type domCell struct {
	N    int64
	Slot int
}

// partRow là một dòng của bảng chi tiết: số liệu một giờ/ngày, kèm số thư theo
// domain khi có nhiều domain (mỗi domain cấu hình một ô, thêm ô "Khác" nếu cần).
type partRow struct {
	stats.Bucket
	Cells []domCell
}

// domainBreakdown gộp số liệu theo domain: các domain đang cấu hình luôn có mặt
// (kể cả 0 thư), rồi tới domain cũ còn số liệu, cuối cùng là phần chưa phân loại.
func domainBreakdown(configured []string, counts []db.DomainCount, total, totalBytes int64) []domainRow {
	byDom := map[string]db.DomainCount{}
	var sum, sumBytes int64
	for _, c := range counts {
		byDom[c.Domain] = c
		sum += c.Received
		sumBytes += c.Bytes
	}
	pct := func(n int64) int {
		if total <= 0 {
			return 0
		}
		return int(math.Round(float64(n) * 100 / float64(total)))
	}
	var out []domainRow
	seen := map[string]bool{}
	for i, dom := range configured {
		c := byDom[dom]
		out = append(out, domainRow{Domain: dom, Received: c.Received, Bytes: c.Bytes, Pct: pct(c.Received),
			Active: true, Slot: domainSlot(i)})
		seen[dom] = true
	}
	for _, c := range counts {
		if !seen[c.Domain] && c.Received > 0 {
			out = append(out, domainRow{Domain: c.Domain, Received: c.Received, Bytes: c.Bytes, Pct: pct(c.Received)})
		}
	}
	if rest := total - sum; rest > 0 {
		out = append(out, domainRow{Received: rest, Bytes: max(totalBytes-sumBytes, 0), Pct: pct(rest)})
	}
	return out
}

// domainRowsFor tạo các dòng bảng chi tiết. withDomains = thêm ô theo domain;
// trả kèm showOther = có dòng nào còn thư ngoài các domain cấu hình.
func domainRowsFor(configured []string, parts []stats.Bucket, withDomains bool) (rows []partRow, showOther bool) {
	rows = make([]partRow, len(parts))
	for i, p := range parts {
		rows[i].Bucket = p
		if !withDomains {
			continue
		}
		var sum int64
		for k, dom := range configured {
			var n int64
			for _, c := range p.Domains {
				if c.Domain == dom {
					n = c.Received
					break
				}
			}
			sum += n
			rows[i].Cells = append(rows[i].Cells, domCell{N: n, Slot: domainSlot(k)})
		}
		rest := max(p.Received-sum, 0)
		if rest > 0 {
			showOther = true
		}
		rows[i].Cells = append(rows[i].Cells, domCell{N: rest})
	}
	if withDomains && !showOther {
		for i := range rows {
			rows[i].Cells = rows[i].Cells[:len(rows[i].Cells)-1]
		}
	}
	return rows, showOther
}

// domainOptions là danh sách cho ô chọn domain khi lọc: các domain đang cấu hình,
// thêm domain đang lọc nếu nó không còn trong cấu hình (vd. domain đã ngừng nhận).
func domainOptions(configured []string, cur string) []string {
	out := slices.Clone(configured)
	if cur != "" && !slices.Contains(out, cur) {
		out = append(out, cur)
	}
	return out
}

func (h *Handler) statsDetailPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	period, key := r.PathValue("period"), r.PathValue("key")
	start, end, err := h.Stats.Bounds(period, key)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	canonical := h.Stats.Key(period, start)
	if canonical != key {
		h.redirect(w, r, "/stats/"+period+"/"+canonical)
		return
	}
	total, parts, err := h.Stats.Detail(ctx, period, key)
	if err != nil {
		h.fail(w, err)
		return
	}
	d := statsDetailData{Period: period, Total: total, Parts: parts, Retention: int(h.Retention.Hours() / 24),
		StartDate: start.Format(stats.DayFormat), EndDate: end.AddDate(0, 0, -1).Format(stats.DayFormat),
		MultiDomain: len(h.Domains) > 1}
	d.DomainRows = domainBreakdown(h.Domains, total.Domains, total.Received, total.Bytes)
	switch period {
	case stats.PeriodDay:
		d.PeriodName = "Ngày " + start.Format("02/01/2006")
		d.Prev, d.Next = h.Stats.Key(period, start.AddDate(0, 0, -1)), h.Stats.Key(period, end)
	case stats.PeriodWeek:
		d.PeriodName = "Tuần " + total.Label + "/" + start.Format("2006")
		d.Prev, d.Next = h.Stats.Key(period, start.AddDate(0, 0, -7)), h.Stats.Key(period, end)
		d.ChildPeriod = stats.PeriodDay
	case stats.PeriodMonth:
		d.PeriodName = "Tháng " + start.Format("01/2006")
		d.Prev, d.Next = h.Stats.Key(period, start.AddDate(0, -1, 0)), h.Stats.Key(period, end)
		d.ChildPeriod = stats.PeriodDay
	}
	if end.After(time.Now()) {
		d.Next = ""
	}
	pj, _ := json.Marshal(parts)
	d.PartsJSON = string(pj)
	// Giờ trong ngày không có số liệu theo domain: chỉ tách theo domain ở tuần/tháng.
	perDomain := d.MultiDomain && d.ChildPeriod != ""
	d.Rows, d.ShowOther = domainRowsFor(h.Domains, parts, perDomain)
	if perDomain {
		for i, dom := range h.Domains {
			d.DomainCols = append(d.DomainCols, domainCol{Domain: dom, Slot: domainSlot(i)})
		}
		dj, _ := json.Marshal(h.Domains)
		d.DomainsJSON = string(dj)
	}
	from, to := start.Unix(), end.Unix()
	d.Purged = end.Before(time.Now().Add(-h.Retention))
	if d.Stored, err = h.DB.CountRange(ctx, from, to); err != nil {
		h.fail(w, err)
		return
	}
	if d.TopMbs, err = h.DB.TopMailboxes(ctx, from, to, 10); err != nil {
		h.fail(w, err)
		return
	}
	if d.TopSenders, err = h.DB.TopSenders(ctx, from, to, 10); err != nil {
		h.fail(w, err)
		return
	}
	if d.Messages, _, err = h.DB.SearchMessages(ctx, db.Filter{From: from, To: to, Limit: 15}); err != nil {
		h.fail(w, err)
		return
	}
	h.render(w, r, "stats", "Thống kê · "+d.PeriodName, d)
}

// ---------------------------------------------------------------- hộp thư

const perPage = 50

type mailboxesData struct {
	Query      string
	Domain     string   // domain đang lọc
	DomainOpts []string // lựa chọn của ô lọc domain
	List       []db.MailboxInfo
	Pager      pager
}

// domainFilter đọc tham số ?domain= (bỏ @ ở đầu); giá trị không hợp lệ bị bỏ qua.
func domainFilter(r *http.Request) string {
	v := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(r.URL.Query().Get("domain")), "@"))
	if v == "" || !mailaddr.ValidHost(v) {
		return ""
	}
	return v
}

func (h *Handler) mailboxesPage(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	dom := domainFilter(r)
	page := pageParam(r)
	list, total, err := h.DB.ListMailboxes(r.Context(), q, dom, (page-1)*perPage, perPage)
	if err != nil {
		h.fail(w, err)
		return
	}
	h.render(w, r, "mailboxes", "Hộp thư", mailboxesData{Query: q, Domain: dom, DomainOpts: domainOptions(h.Domains, dom), List: list,
		Pager: newPager(r, page, perPage, total)})
}

func (h *Handler) mailboxDelete(w http.ResponseWriter, r *http.Request) {
	addr, ok, _ := h.Domains.ParseAllowed(r.PostFormValue("mailbox"))
	if !ok {
		h.redirect(w, r, "/mailboxes")
		return
	}
	n, err := h.DB.DeleteMailbox(r.Context(), addr)
	if err != nil {
		h.fail(w, err)
		return
	}
	h.Log.Info("admin xoá hộp thư", "mailbox", addr, "deleted", n)
	h.redirect(w, r, "/mailboxes?ok=mailbox_deleted")
}

// ---------------------------------------------------------------- thư

type messagesData struct {
	Query, Mailbox, From, To string
	MailboxInput             string   // giá trị hiện trong ô hộp thư (chỉ phần tên khi khớp ô domain)
	Domain                   string   // domain đang lọc
	DomainOpts               []string // lựa chọn của ô lọc domain
	List                     []db.Summary
	Pager                    pager
	Filtered                 bool
}

func (h *Handler) messagesPage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	d := messagesData{Query: strings.TrimSpace(q.Get("q")), From: q.Get("from"), To: q.Get("to"), Domain: domainFilter(r)}
	d.DomainOpts = domainOptions(h.Domains, d.Domain)
	f := db.Filter{Query: d.Query, Domain: d.Domain, Limit: perPage}
	if raw := strings.TrimSpace(q.Get("mailbox")); raw != "" {
		mb := raw
		// Chỉ ghi phần tên + đã chọn domain → ghép với domain đó (không lấy domain mặc định).
		if !strings.Contains(mb, "@") && d.Domain != "" {
			mb += "@" + d.Domain
		}
		if addr, ok, _ := h.Domains.ParseAllowed(mb); ok {
			// Ô domain luôn theo domain của hộp thư đang lọc (không AND hai điều kiện
			// mâu thuẫn ra 0 thư) và ô hộp thư chỉ hiện phần tên: đổi ô domain rồi
			// lọc lại sẽ ghép tên với domain mới thay vì bị địa chỉ cũ ghi đè.
			dom := db.MailboxDomain(addr)
			d.Mailbox, f.Mailbox = addr, addr
			d.Domain, f.Domain = dom, dom
			d.DomainOpts = domainOptions(h.Domains, dom)
			d.MailboxInput = strings.TrimSuffix(addr, "@"+dom)
		} else {
			d.Mailbox, f.Mailbox, d.MailboxInput = mb, mb, raw
		}
	}
	if t, err := time.ParseInLocation(stats.DayFormat, d.From, h.Loc); err == nil {
		f.From = t.Unix()
	} else {
		d.From = ""
	}
	if t, err := time.ParseInLocation(stats.DayFormat, d.To, h.Loc); err == nil {
		f.To = t.AddDate(0, 0, 1).Unix()
	} else {
		d.To = ""
	}
	d.Filtered = d.Query != "" || d.Mailbox != "" || d.Domain != "" || d.From != "" || d.To != ""
	page := pageParam(r)
	f.Offset = (page - 1) * perPage
	list, total, err := h.DB.SearchMessages(r.Context(), f)
	if err != nil {
		h.fail(w, err)
		return
	}
	d.List, d.Pager = list, newPager(r, page, perPage, total)
	h.render(w, r, "messages", "Thư", d)
}

type messageData struct {
	M         *public.MessageView
	Source    string
	SourceCut bool
	Files     []db.Attachment
	Inline    int
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

func (h *Handler) messagePage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	v, err := public.LoadMessageView(r.Context(), h.DB, id, "", h.Retention)
	if errors.Is(err, db.ErrNotFound) {
		h.redirect(w, r, "/messages?err=not_found")
		return
	}
	if err != nil {
		h.fail(w, err)
		return
	}
	d := messageData{M: v}
	if raw, err := h.DB.Raw(r.Context(), id); err == nil {
		const maxSource = 512 << 10
		if len(raw) > maxSource {
			raw, d.SourceCut = raw[:maxSource], true
		}
		d.Source = strings.ToValidUTF8(string(raw), "�")
		if !utf8.ValidString(d.Source) {
			d.Source = ""
		}
	}
	for _, a := range v.Attachments {
		if a.Inline {
			d.Inline++
		} else {
			d.Files = append(d.Files, a)
		}
	}
	title := v.Subject
	if title == "" {
		title = "(Không có tiêu đề)"
	}
	h.render(w, r, "message", title, d)
}

func (h *Handler) messageRaw(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	raw, err := h.DB.Raw(r.Context(), id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	httpx.ServeDownload(w, "message-"+strconv.FormatInt(id, 10)+".eml", "message/rfc822", raw)
}

func (h *Handler) messageAttachment(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	public.ServeAttachment(w, r, h.DB, h.Log, id, r.PathValue("idx"), "")
}

func (h *Handler) messageDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if _, err := h.DB.DeleteMessage(r.Context(), id, ""); err != nil {
		h.fail(w, err)
		return
	}
	back := r.PostFormValue("back")
	// Chỉ quay lại trang trong khu quản trị (chống open redirect).
	if !strings.HasPrefix(back, h.Path+"/") || strings.HasPrefix(back, "//") || strings.Contains(back, "\\") {
		back = h.Path + "/messages"
	}
	sep := "?"
	if strings.Contains(back, "?") {
		sep = "&"
	}
	http.Redirect(w, r, back+sep+"ok=deleted", http.StatusSeeOther)
}

// ---------------------------------------------------------------- tài liệu API & cài đặt

type apiDocsData struct {
	BaseURL   string
	Prefix    string
	Domain    string   // domain mặc định (đầu tiên) — dùng khi chỉ nhập phần tên
	Domains   []string // mọi domain nhận
	Alt       string   // một domain khác domain mặc định để làm ví dụ (rỗng nếu chỉ có một)
	StatsEx   []string // 1–2 domain cho ví dụ thống kê, sắp theo tên như API trả về
	MaxWait   int
	Retention int
	Allow     []string
}

func (h *Handler) apiDocsPage(w http.ResponseWriter, r *http.Request) {
	d := apiDocsData{BaseURL: h.SiteURL, Prefix: adminapi.Prefix, Domain: h.Domains[0], Domains: h.Domains,
		MaxWait: int(h.MaxWait.Seconds()), Retention: int(h.Retention.Hours() / 24)}
	if len(h.Domains) > 1 {
		d.Alt = h.Domains[1]
	}
	d.StatsEx = slices.Clone(h.Domains[:min(2, len(h.Domains))])
	slices.Sort(d.StatsEx)
	for _, p := range h.APIAllow {
		d.Allow = append(d.Allow, p.String())
	}
	h.render(w, r, "apidocs", "REST API", d)
}

type settingsData struct {
	NewKey    string
	PwError   string
	SMTPHost  string
	Domains   []string
	Reserved  []string
	Captcha   string
	SiteKey   string
	CaptchaV3 bool
	Retention int
	DBBytes   int64
	Uptime    string
}

func (h *Handler) settingsData(r *http.Request) settingsData {
	_, total, _ := h.DB.SizeBytes(r.Context())
	up := time.Since(h.Started).Round(time.Minute)
	return settingsData{SMTPHost: h.SMTPHost, Domains: h.Domains, Reserved: h.Reserved, Retention: int(h.Retention.Hours() / 24),
		Captcha: h.Captcha, SiteKey: h.CaptchaSiteKey, CaptchaV3: h.CaptchaVersion == "v3",
		DBBytes: total, Uptime: fmt.Sprintf("%d ngày %d giờ %d phút", int(up.Hours())/24, int(up.Hours())%24, int(up.Minutes())%60)}
}

func (h *Handler) settingsPage(w http.ResponseWriter, r *http.Request) {
	h.render(w, r, "settings", "Cài đặt", h.settingsData(r))
}

func (h *Handler) settingsPassword(w http.ResponseWriter, r *http.Request) {
	d := h.settingsData(r)
	cur, pw, pw2 := r.PostFormValue("current"), r.PostFormValue("password"), r.PostFormValue("confirm")
	switch {
	case bcrypt.CompareHashAndPassword([]byte(h.Auth.PasswordHash()), []byte(cur)) != nil:
		d.PwError = "Mật khẩu hiện tại không đúng."
	case utf8.RuneCountInString(pw) < 10:
		d.PwError = "Mật khẩu mới cần ít nhất 10 ký tự."
	case len(pw) > 72:
		d.PwError = "Mật khẩu mới tối đa 72 byte."
	case pw != pw2:
		d.PwError = "Hai lần nhập mật khẩu mới không khớp."
	}
	if d.PwError != "" {
		h.renderStatus(w, r, http.StatusBadRequest, "settings", "Cài đặt", d)
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(pw), 12)
	if err != nil {
		h.fail(w, err)
		return
	}
	if err := h.DB.SetSetting(r.Context(), db.SettingAdminPasswordHash, string(hash)); err != nil {
		h.fail(w, err)
		return
	}
	h.Auth.SetPasswordHash(string(hash))
	h.Auth.IssueSession(w) // phiên hiện tại tiếp tục dùng được, phiên khác hết hiệu lực
	h.Log.Info("admin đổi mật khẩu", "ip", h.IP.IP(r))
	h.redirect(w, r, "/settings?ok=password")
}

func (h *Handler) settingsAPIKey(w http.ResponseWriter, r *http.Request) {
	key := adminapi.GenerateKey()
	sum := adminapi.HashKey(key)
	if err := h.DB.SetSetting(r.Context(), db.SettingAPIKeySHA256, sum); err != nil {
		h.fail(w, err)
		return
	}
	h.Keys.SetHex(sum)
	h.Log.Info("admin tạo API key mới", "ip", h.IP.IP(r))
	d := h.settingsData(r)
	d.NewKey = key
	h.render(w, r, "settings", "Cài đặt", d)
}
