package stats

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"mailjp/internal/db"
)

func TestBoundsAndSeries(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Ho_Chi_Minh")
	d, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	now := time.Date(2026, 12, 4, 10, 30, 0, 0, loc) // thứ Sáu
	s := &Service{DB: d, Loc: loc, Now: func() time.Time { return now }}

	if k := s.Key(PeriodWeek, now); k != "2026-11-30" {
		t.Errorf("tuần bắt đầu thứ Hai: %s", k)
	}
	st, en, err := s.Bounds(PeriodWeek, "2026-12-02") // ngày giữa tuần được đưa về thứ Hai
	if err != nil || st.Format(DayFormat) != "2026-11-30" || en.Format(DayFormat) != "2026-12-07" {
		t.Errorf("Bounds week = %v %v %v", st, en, err)
	}
	if _, _, err := s.Bounds(PeriodMonth, "2026-13"); err == nil {
		t.Error("tháng 13 phải lỗi")
	}

	ctx := context.Background()
	for _, at := range []time.Time{now, now.AddDate(0, 0, -1), now.AddDate(0, 0, -1), now.AddDate(0, -1, 0)} {
		m := db.NewMessage{FromAddr: "a@b.c", Subject: "x", ReceivedAt: at, Size: 10, Raw: []byte("x")}
		if _, err := d.InsertMessages(ctx, m, []string{"a@flashmail.pro"}, at.Format(DayFormat), at.Format(HourFormat), 0); err != nil {
			t.Fatal(err)
		}
	}
	days, err := s.Series(ctx, PeriodDay, 3)
	if err != nil || len(days) != 3 || days[2].Key != "2026-12-04" || days[2].Received != 1 || days[1].Received != 2 {
		t.Errorf("Series day = %+v %v", days, err)
	}
	months, _ := s.Series(ctx, PeriodMonth, 2)
	if months[0].Key != "2026-11" || months[0].Received != 1 || months[1].Received != 3 {
		t.Errorf("Series month = %+v", months)
	}
	total, parts, err := s.Detail(ctx, PeriodDay, "2026-12-04")
	if err != nil || total.Received != 1 || len(parts) != 24 || parts[10].Received != 1 {
		t.Errorf("Detail day = %+v (%d giờ) %v", total, len(parts), err)
	}
	total, parts, _ = s.Detail(ctx, PeriodMonth, "2026-12")
	if total.Received != 3 || len(parts) != 31 {
		t.Errorf("Detail month = %+v (%d ngày)", total, len(parts))
	}
}

func TestDomainBreakdown(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Ho_Chi_Minh")
	d, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	now := time.Date(2026, 12, 4, 10, 30, 0, 0, loc) // thứ Sáu
	s := &Service{DB: d, Loc: loc, Now: func() time.Time { return now }}
	ctx := context.Background()
	ins := func(at time.Time, to string) {
		t.Helper()
		m := db.NewMessage{FromAddr: "a@b.c", Subject: "x", ReceivedAt: at, Size: 10, Raw: []byte("x")}
		if _, err := d.InsertMessages(ctx, m, []string{to}, at.Format(DayFormat), at.Format(HourFormat), 0); err != nil {
			t.Fatal(err)
		}
	}
	yesterday := now.AddDate(0, 0, -1)
	ins(now, "a@flashmail.pro")
	ins(now, "b@mail-jp.net")
	ins(now, "c@mail-jp.net")
	ins(yesterday, "d@mail-jp.net")

	count := func(list []db.DomainCount, dom string) int64 {
		for _, c := range list {
			if c.Domain == dom {
				return c.Received
			}
		}
		return -1
	}

	days, err := s.Series(ctx, PeriodDay, 2)
	if err != nil {
		t.Fatal(err)
	}
	if count(days[1].Domains, "flashmail.pro") != 1 || count(days[1].Domains, "mail-jp.net") != 2 || len(days[1].Domains) != 2 {
		t.Errorf("hôm nay theo domain = %+v", days[1].Domains)
	}
	if count(days[0].Domains, "mail-jp.net") != 1 || len(days[0].Domains) != 1 {
		t.Errorf("hôm qua theo domain = %+v", days[0].Domains)
	}
	if days[1].Domains[0].Domain != "flashmail.pro" {
		t.Errorf("danh sách domain phải sắp theo tên: %+v", days[1].Domains)
	}

	weeks, _ := s.Series(ctx, PeriodWeek, 1)
	if count(weeks[0].Domains, "mail-jp.net") != 3 || count(weeks[0].Domains, "flashmail.pro") != 1 {
		t.Errorf("tuần theo domain = %+v", weeks[0].Domains)
	}

	total, parts, err := s.Detail(ctx, PeriodWeek, s.Key(PeriodWeek, now))
	if err != nil {
		t.Fatal(err)
	}
	if count(total.Domains, "mail-jp.net") != 3 || count(total.Domains, "flashmail.pro") != 1 {
		t.Errorf("Detail tuần (tổng) = %+v", total.Domains)
	}
	// thứ Năm 03/12 = parts[3], thứ Sáu 04/12 = parts[4]
	if count(parts[3].Domains, "mail-jp.net") != 1 || count(parts[4].Domains, "mail-jp.net") != 2 || len(parts[0].Domains) != 0 {
		t.Errorf("Detail tuần (từng ngày) = %+v / %+v / %+v", parts[3].Domains, parts[4].Domains, parts[0].Domains)
	}

	total, parts, _ = s.Detail(ctx, PeriodDay, "2026-12-04")
	if count(total.Domains, "mail-jp.net") != 2 || count(total.Domains, "flashmail.pro") != 1 {
		t.Errorf("Detail ngày (tổng) = %+v", total.Domains)
	}
	for _, p := range parts {
		if len(p.Domains) != 0 {
			t.Errorf("số liệu theo giờ không có tách domain: %+v", p)
			break
		}
	}
}
