// Package stats đếm số liệu phụ (mail bị từ chối, lượt mở hộp thư, lượt bị
// chặn) trong RAM rồi ghi gộp xuống SQLite theo chu kỳ, và tổng hợp số liệu
// theo ngày / tuần / tháng cho trang quản trị.
//
// Số mail nhận được ghi thẳng trong cùng transaction lưu mail (db.InsertMessages)
// nên luôn chính xác tuyệt đối.
package stats

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"sync/atomic"
	"time"

	"mailjp/internal/db"
)

// Định dạng khóa ngày/giờ trong SQLite.
const (
	DayFormat   = "2006-01-02"
	HourFormat  = "2006-01-02 15"
	MonthFormat = "2006-01"
)

// Counters giữ bộ đếm chưa ghi xuống DB.
type Counters struct {
	rejected atomic.Int64
	accesses atomic.Int64
	blocked  atomic.Int64
}

// NewCounters tạo bộ đếm rỗng.
func NewCounters() *Counters { return &Counters{} }

// Rejected cộng một mail bị từ chối ở bước RCPT.
func (c *Counters) Rejected() { c.rejected.Add(1) }

// Access cộng một lượt mở hộp thư thành công.
func (c *Counters) Access() { c.accesses.Add(1) }

// Blocked cộng một lượt bị chặn (rate limit, captcha sai, vượt giới hạn hộp thư).
func (c *Counters) Blocked() { c.blocked.Add(1) }

// Pending là phần chưa ghi xuống DB.
type Pending struct{ Rejected, Accesses, Blocked int64 }

// Peek đọc giá trị hiện tại mà không đặt lại.
func (c *Counters) Peek() Pending {
	return Pending{c.rejected.Load(), c.accesses.Load(), c.blocked.Load()}
}

func (c *Counters) take() Pending {
	return Pending{c.rejected.Swap(0), c.accesses.Swap(0), c.blocked.Swap(0)}
}

func (c *Counters) putBack(p Pending) {
	c.rejected.Add(p.Rejected)
	c.accesses.Add(p.Accesses)
	c.blocked.Add(p.Blocked)
}

// Flusher ghi gộp Counters xuống DB.
type Flusher struct {
	C        *Counters
	DB       *db.DB
	Loc      *time.Location
	Retain   time.Duration
	Interval time.Duration
	Log      *slog.Logger
}

// Flush ghi một lần.
func (f *Flusher) Flush(ctx context.Context) error {
	p := f.C.take()
	if p == (Pending{}) {
		return nil
	}
	now := time.Now().In(f.Loc)
	err := f.DB.AddCounters(ctx, db.CounterDelta{
		Day: now.Format(DayFormat), Hour: now.Format(HourFormat),
		Rejected: p.Rejected, Accesses: p.Accesses, Blocked: p.Blocked,
	})
	if err != nil {
		f.C.putBack(p)
	}
	return err
}

// Prune xóa thống kê cũ hơn Retain.
func (f *Flusher) Prune(ctx context.Context) error {
	cut := time.Now().In(f.Loc).Add(-f.Retain)
	return f.DB.PruneStats(ctx, cut.Format(DayFormat), cut.Format(HourFormat))
}

// Run ghi gộp mỗi Interval, dọn thống kê cũ mỗi ngày và ghi lần cuối khi ctx bị hủy.
func (f *Flusher) Run(ctx context.Context) {
	t := time.NewTicker(f.Interval)
	defer t.Stop()
	prune := time.NewTicker(24 * time.Hour)
	defer prune.Stop()
	if err := f.Prune(ctx); err != nil {
		f.Log.Warn("dọn thống kê cũ lỗi", "err", err)
	}
	for {
		select {
		case <-ctx.Done():
			if err := f.Flush(context.Background()); err != nil {
				f.Log.Error("ghi thống kê lần cuối lỗi", "err", err)
			}
			return
		case <-t.C:
			if err := f.Flush(ctx); err != nil {
				f.Log.Warn("ghi thống kê lỗi", "err", err)
			}
		case <-prune.C:
			if err := f.Prune(ctx); err != nil {
				f.Log.Warn("dọn thống kê cũ lỗi", "err", err)
			}
		}
	}
}

// Chu kỳ thống kê.
const (
	PeriodDay   = "day"
	PeriodWeek  = "week"
	PeriodMonth = "month"
)

// Bucket là số liệu của một khoảng thời gian (một ngày, tuần, tháng hoặc giờ).
type Bucket struct {
	Key   string `json:"key"`   // "2026-12-04" | "2026-11-30" (thứ Hai) | "2026-12" | "14"
	Label string `json:"label"` // nhãn hiển thị ngắn
	Start int64  `json:"start"` // unix giây, tính cả
	End   int64  `json:"end"`   // unix giây, không tính
	db.DayRow
	// Domains là số thư nhận theo từng domain nhận (sắp theo tên domain, chỉ gồm
	// domain có thư; mảng rỗng nếu không có). Chỉ có ở khoảng tính theo
	// ngày/tuần/tháng; khoảng theo giờ không tách domain (null).
	Domains []db.DomainCount `json:"domains"`
}

// domainAcc cộng dồn số liệu theo domain.
type domainAcc map[string]db.DomainCount

func (a domainAcc) add(day map[string]db.DomainCount) {
	for dom, c := range day {
		x := a[dom]
		x.Domain = dom
		x.Received += c.Received
		x.Bytes += c.Bytes
		a[dom] = x
	}
}

// list trả danh sách sắp theo tên domain (thứ tự cố định để vẽ biểu đồ chồng).
func (a domainAcc) list() []db.DomainCount {
	out := make([]db.DomainCount, 0, len(a))
	for _, c := range a {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Domain < out[j].Domain })
	return out
}

// Service tổng hợp số liệu cho trang quản trị và REST API.
type Service struct {
	DB  *db.DB
	C   *Counters
	Loc *time.Location
	Now func() time.Time // để test; mặc định time.Now
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().In(s.Loc)
	}
	return time.Now().In(s.Loc)
}

func (s *Service) midnight(t time.Time) time.Time {
	t = t.In(s.Loc)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, s.Loc)
}

func (s *Service) monday(t time.Time) time.Time {
	m := s.midnight(t)
	wd := (int(m.Weekday()) + 6) % 7 // thứ Hai = 0
	return m.AddDate(0, 0, -wd)
}

// Today trả khóa ngày hôm nay.
func (s *Service) Today() string { return s.now().Format(DayFormat) }

// days đọc số liệu các ngày trong [start, end) và cộng phần chưa ghi của hôm nay.
func (s *Service) days(ctx context.Context, start, end time.Time) (map[string]db.DayRow, error) {
	rows, err := s.DB.DailyRange(ctx, start.Format(DayFormat), end.AddDate(0, 0, -1).Format(DayFormat))
	if err != nil {
		return nil, err
	}
	today := s.now().Format(DayFormat)
	if today >= start.Format(DayFormat) && s.midnight(s.now()).Before(end) && s.C != nil {
		p := s.C.Peek()
		r := rows[today]
		r.Day = today
		r.Rejected += p.Rejected
		r.Accesses += p.Accesses
		r.Blocked += p.Blocked
		rows[today] = r
	}
	return rows, nil
}

// Bounds trả khoảng [start, end) của một khóa thuộc chu kỳ period.
func (s *Service) Bounds(period, key string) (start, end time.Time, err error) {
	switch period {
	case PeriodDay:
		start, err = time.ParseInLocation(DayFormat, key, s.Loc)
		end = start.AddDate(0, 0, 1)
	case PeriodWeek:
		start, err = time.ParseInLocation(DayFormat, key, s.Loc)
		if err == nil && start.Weekday() != time.Monday {
			start = s.monday(start)
		}
		end = start.AddDate(0, 0, 7)
	case PeriodMonth:
		start, err = time.ParseInLocation(MonthFormat, key, s.Loc)
		end = start.AddDate(0, 1, 0)
	default:
		err = fmt.Errorf("chu kỳ không hợp lệ %q", period)
	}
	return start, end, err
}

// Key trả khóa của khoảng chứa t theo chu kỳ.
func (s *Service) Key(period string, t time.Time) string {
	switch period {
	case PeriodWeek:
		return s.monday(t).Format(DayFormat)
	case PeriodMonth:
		return t.In(s.Loc).Format(MonthFormat)
	default:
		return t.In(s.Loc).Format(DayFormat)
	}
}

// Label trả nhãn hiển thị của khoảng [start, end).
func Label(period string, start, end time.Time) string {
	switch period {
	case PeriodWeek:
		last := end.AddDate(0, 0, -1)
		return start.Format("02/01") + "–" + last.Format("02/01")
	case PeriodMonth:
		return start.Format("01/2006")
	default:
		return start.Format("02/01")
	}
}

// Series trả n khoảng gần nhất (cũ → mới) của chu kỳ, khoảng cuối chứa hôm nay.
func (s *Service) Series(ctx context.Context, period string, n int) ([]Bucket, error) {
	if n <= 0 {
		n = 1
	}
	now := s.now()
	var first time.Time
	step := func(t time.Time, k int) time.Time { return t.AddDate(0, 0, k) }
	switch period {
	case PeriodDay:
		first = s.midnight(now).AddDate(0, 0, -(n - 1))
	case PeriodWeek:
		first = s.monday(now).AddDate(0, 0, -7*(n-1))
		step = func(t time.Time, k int) time.Time { return t.AddDate(0, 0, 7*k) }
	case PeriodMonth:
		m := s.midnight(now)
		first = time.Date(m.Year(), m.Month(), 1, 0, 0, 0, 0, s.Loc).AddDate(0, -(n - 1), 0)
		step = func(t time.Time, k int) time.Time { return t.AddDate(0, k, 0) }
	default:
		return nil, fmt.Errorf("chu kỳ không hợp lệ %q", period)
	}
	last := step(first, n)
	rows, err := s.days(ctx, first, last)
	if err != nil {
		return nil, err
	}
	doms, err := s.DB.DomainDailyRange(ctx, first.Format(DayFormat), last.AddDate(0, 0, -1).Format(DayFormat))
	if err != nil {
		return nil, err
	}
	out := make([]Bucket, n)
	for i := range out {
		st, en := step(first, i), step(first, i+1)
		b := Bucket{Key: s.Key(period, st), Label: Label(period, st, en), Start: st.Unix(), End: en.Unix()}
		acc := domainAcc{}
		for d := st; d.Before(en); d = d.AddDate(0, 0, 1) {
			b.Add(rows[d.Format(DayFormat)])
			acc.add(doms[d.Format(DayFormat)])
		}
		b.Domains = acc.list()
		b.Day = ""
		out[i] = b
	}
	return out, nil
}

// Detail trả tổng của một khoảng và số liệu chi tiết bên trong: theo giờ nếu
// là một ngày, theo ngày nếu là tuần hoặc tháng.
func (s *Service) Detail(ctx context.Context, period, key string) (Bucket, []Bucket, error) {
	start, end, err := s.Bounds(period, key)
	if err != nil {
		return Bucket{}, nil, err
	}
	total := Bucket{Key: s.Key(period, start), Label: Label(period, start, end), Start: start.Unix(), End: end.Unix()}
	rows, err := s.days(ctx, start, end)
	if err != nil {
		return Bucket{}, nil, err
	}
	doms, err := s.DB.DomainDailyRange(ctx, start.Format(DayFormat), end.AddDate(0, 0, -1).Format(DayFormat))
	if err != nil {
		return Bucket{}, nil, err
	}
	totalDoms := domainAcc{}
	var parts []Bucket
	if period == PeriodDay {
		total.DayRow = rows[start.Format(DayFormat)]
		total.Day = ""
		totalDoms.add(doms[start.Format(DayFormat)])
		total.Domains = totalDoms.list()
		hours, err := s.DB.HourlyRange(ctx, start.Format(HourFormat), end.Add(-time.Hour).Format(HourFormat))
		if err != nil {
			return Bucket{}, nil, err
		}
		now := s.now()
		pending := Pending{}
		if s.C != nil {
			pending = s.C.Peek()
		}
		for h := start; h.Before(end); h = h.Add(time.Hour) {
			hr := hours[h.Format(HourFormat)]
			b := Bucket{Key: h.Format("15"), Label: h.Format("15") + "h", Start: h.Unix(), End: h.Add(time.Hour).Unix()}
			b.Received, b.Accesses = hr.Received, hr.Accesses
			if h.Format(HourFormat) == now.Format(HourFormat) {
				b.Accesses += pending.Accesses
			}
			parts = append(parts, b)
		}
		return total, parts, nil
	}
	for d := start; d.Before(end); d = d.AddDate(0, 0, 1) {
		r := rows[d.Format(DayFormat)]
		total.Add(r)
		r.Day = ""
		dayDoms := domainAcc{}
		dayDoms.add(doms[d.Format(DayFormat)])
		totalDoms.add(doms[d.Format(DayFormat)])
		parts = append(parts, Bucket{Key: d.Format(DayFormat), Label: d.Format("02/01"), Start: d.Unix(), End: d.AddDate(0, 0, 1).Unix(),
			DayRow: r, Domains: dayDoms.list()})
	}
	total.Domains = totalDoms.list()
	return total, parts, nil
}
