package admin

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"

	"mailjp/internal/adminapi"
	"mailjp/internal/db"
	"mailjp/internal/httpx"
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
		"topMailboxes": topMb, "topSenders": topSend, "recent": recent, "now": now.Unix(),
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
		StartDate: start.Format(stats.DayFormat), EndDate: end.AddDate(0, 0, -1).Format(stats.DayFormat)}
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
	Query string
	List  []db.MailboxInfo
	Pager pager
}

func (h *Handler) mailboxesPage(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	page := pageParam(r)
	list, total, err := h.DB.ListMailboxes(r.Context(), q, (page-1)*perPage, perPage)
	if err != nil {
		h.fail(w, err)
		return
	}
	h.render(w, r, "mailboxes", "Hộp thư", mailboxesData{Query: q, List: list, Pager: newPager(r, page, perPage, total)})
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
	List                     []db.Summary
	Pager                    pager
	Filtered                 bool
}

func (h *Handler) messagesPage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	d := messagesData{Query: strings.TrimSpace(q.Get("q")), From: q.Get("from"), To: q.Get("to")}
	f := db.Filter{Query: d.Query, Limit: perPage}
	if mb := strings.TrimSpace(q.Get("mailbox")); mb != "" {
		if addr, ok, _ := h.Domains.ParseAllowed(mb); ok {
			d.Mailbox, f.Mailbox = addr, addr
		} else {
			d.Mailbox, f.Mailbox = mb, mb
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
	d.Filtered = d.Query != "" || d.Mailbox != "" || d.From != "" || d.To != ""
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
	Domain    string
	MaxWait   int
	Retention int
	Allow     []string
}

func (h *Handler) apiDocsPage(w http.ResponseWriter, r *http.Request) {
	d := apiDocsData{BaseURL: h.SiteURL, Prefix: adminapi.Prefix, Domain: h.Domains[0],
		MaxWait: int(h.MaxWait.Seconds()), Retention: int(h.Retention.Hours() / 24)}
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
	Retention int
	DBBytes   int64
	Uptime    string
}

func (h *Handler) settingsData(r *http.Request) settingsData {
	_, total, _ := h.DB.SizeBytes(r.Context())
	up := time.Since(h.Started).Round(time.Minute)
	return settingsData{SMTPHost: h.SMTPHost, Domains: h.Domains, Retention: int(h.Retention.Hours() / 24),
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
