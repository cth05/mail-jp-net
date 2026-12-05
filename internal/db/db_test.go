package db

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func openTest(t *testing.T) *DB {
	t.Helper()
	d, err := Open(context.Background(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func msg(subject string, at time.Time) NewMessage {
	return NewMessage{FromName: "Shop", FromAddr: "no-reply@shop.jp", Subject: subject, Snippet: subject,
		Text: "nội dung " + subject, HTML: "<p>" + subject + "</p>", Size: 100, ReceivedAt: at,
		Raw:         []byte("Subject: " + subject + "\r\n\r\nbody"),
		Attachments: []Attachment{{Index: 0, Filename: "a.pdf", ContentType: "application/pdf", Size: 10}, {Index: 1, Inline: true}}}
}

func TestInsertListGetDelete(t *testing.T) {
	ctx := context.Background()
	d := openTest(t)
	var av int
	d.r.QueryRow(`PRAGMA auto_vacuum`).Scan(&av)
	if av != 2 {
		t.Errorf("auto_vacuum = %d, muốn 2 (INCREMENTAL)", av)
	}
	now := time.Now()
	ids, err := d.InsertMessages(ctx, msg("Xin chào", now), []string{"a@flashmail.pro", "b@flashmail.pro"}, "2026-12-04", "2026-12-04 10", 0)
	if err != nil || len(ids) != 2 {
		t.Fatalf("insert: %v %v", ids, err)
	}
	list, err := d.ListMailbox(ctx, "a@flashmail.pro", 0, 10)
	if err != nil || len(list) != 1 || list[0].Subject != "Xin chào" || list[0].AttachmentCount != 1 {
		t.Fatalf("list: %+v %v", list, err)
	}
	if _, err := d.GetMessage(ctx, ids[0], "b@flashmail.pro"); err != ErrNotFound {
		t.Fatalf("thư của hộp khác phải là ErrNotFound: %v", err)
	}
	m, err := d.GetMessage(ctx, ids[0], "a@flashmail.pro")
	if err != nil || m.HTML != "<p>Xin chào</p>" || len(m.Attachments) != 2 {
		t.Fatalf("get: %+v %v", m, err)
	}
	raw, err := d.Raw(ctx, ids[0])
	if err != nil || string(raw) != "Subject: Xin chào\r\n\r\nbody" {
		t.Fatalf("raw: %q %v", raw, err)
	}
	if err := d.MarkSeen(ctx, ids[0]); err != nil {
		t.Fatal(err)
	}
	o, _ := d.GetOverview(ctx)
	if o.Messages != 2 || o.Mailboxes != 2 || o.Unread != 1 {
		t.Fatalf("overview: %+v", o)
	}
	rows, _ := d.DailyRange(ctx, "2026-12-01", "2026-12-31")
	if rows["2026-12-04"].Received != 2 || rows["2026-12-04"].Bytes != 200 {
		t.Fatalf("stats: %+v", rows)
	}
	if ok, _ := d.DeleteMessage(ctx, ids[1], "a@flashmail.pro"); ok {
		t.Fatal("không được xóa thư của hộp khác")
	}
	if ok, _ := d.DeleteMessage(ctx, ids[1], ""); !ok {
		t.Fatal("admin xóa được mọi thư")
	}
	if _, err := d.Raw(ctx, ids[1]); err != ErrNotFound {
		t.Fatalf("raw phải bị xóa theo (ON DELETE CASCADE): %v", err)
	}
}

func TestTrimAndCleanup(t *testing.T) {
	ctx := context.Background()
	d := openTest(t)
	old := time.Now().Add(-8 * 24 * time.Hour)
	for i := range 5 {
		if _, err := d.InsertMessages(ctx, msg("cũ", old.Add(time.Duration(i)*time.Second)), []string{"x@flashmail.pro"}, "d", "h", 3); err != nil {
			t.Fatal(err)
		}
	}
	list, _ := d.ListMailbox(ctx, "x@flashmail.pro", 0, 10)
	if len(list) != 3 {
		t.Fatalf("hộp thư phải giữ 3 thư mới nhất, còn %d", len(list))
	}
	d.InsertMessages(ctx, msg("mới", time.Now()), []string{"y@flashmail.pro"}, "d", "h", 3)
	n, err := d.DeleteOlderThan(ctx, time.Now().Add(-7*24*time.Hour))
	if err != nil || n != 3 {
		t.Fatalf("dọn: %d %v", n, err)
	}
	if err := d.Vacuum(ctx, 1000); err != nil {
		t.Fatal(err)
	}
	o, _ := d.GetOverview(ctx)
	if o.Messages != 1 {
		t.Fatalf("còn %d thư", o.Messages)
	}
	var raws int
	d.r.QueryRow(`SELECT COUNT(*) FROM message_raw`).Scan(&raws)
	if raws != 1 {
		t.Fatalf("message_raw còn %d dòng", raws)
	}
	if used, total, err := d.SizeBytes(ctx); err != nil || used <= 0 || total < used {
		t.Fatalf("size: %d %d %v", used, total, err)
	}
}

func TestSearchAndMailboxes(t *testing.T) {
	ctx := context.Background()
	d := openTest(t)
	now := time.Now()
	d.InsertMessages(ctx, msg("OTP 123456", now), []string{"alice@flashmail.pro"}, "d", "h", 0)
	d.InsertMessages(ctx, msg("Welcome_100%", now), []string{"bob@flashmail.pro"}, "d", "h", 0)
	d.InsertMessages(ctx, msg("Hello", now), []string{"bob@flashmail.pro"}, "d", "h", 0)

	list, total, err := d.SearchMessages(ctx, Filter{Query: "otp"})
	if err != nil || total != 1 || list[0].Mailbox != "alice@flashmail.pro" {
		t.Fatalf("search: %+v %d %v", list, total, err)
	}
	if _, total, _ := d.SearchMessages(ctx, Filter{Query: "_100%"}); total != 1 {
		t.Fatalf("ký tự đặc biệt LIKE phải được escape, total=%d", total)
	}
	if _, total, _ := d.SearchMessages(ctx, Filter{Mailbox: "bob@flashmail.pro", Limit: 1}); total != 2 {
		t.Fatalf("lọc hộp thư: %d", total)
	}
	mbs, total, err := d.ListMailboxes(ctx, "", "", 0, 10)
	if err != nil || total != 2 || mbs[0].Address != "bob@flashmail.pro" || mbs[0].Count != 2 {
		t.Fatalf("mailboxes: %+v %d %v", mbs, total, err)
	}
	top, _ := d.TopSenders(ctx, 0, now.Unix()+1, 5)
	if len(top) != 1 || top[0].Key != "shop.jp" || top[0].N != 3 {
		t.Fatalf("top senders: %+v", top)
	}
}

func TestDomainFilterAndStats(t *testing.T) {
	ctx := context.Background()
	d := openTest(t)
	now := time.Now()
	ins := func(subject string, to ...string) {
		t.Helper()
		if _, err := d.InsertMessages(ctx, msg(subject, now), to, "2026-12-05", "2026-12-05 10", 0); err != nil {
			t.Fatal(err)
		}
	}
	ins("A", "alice@flashmail.pro")
	ins("B1", "bob@mail-jp.net")
	ins("B2", "bob@mail-jp.net")
	ins("C", "carol@mail-jp.net")
	ins("X", "x@flashmail.pro", "y@mail-jp.net") // một thư, hai người nhận ở hai domain

	cases := []struct {
		domain string
		want   int64
	}{
		{"mail-jp.net", 4}, {"MAIL-JP.NET", 4}, {"flashmail.pro", 2},
		{"jp.net", 0},      // phải khớp nguyên domain, không khớp đuôi "mail-jp.net"
		{"mail_jp.net", 0}, // "_" là ký tự thường, không phải ký tự đại diện của LIKE
		{"other.example", 0},
	}
	for _, c := range cases {
		if _, total, err := d.SearchMessages(ctx, Filter{Domain: c.domain}); err != nil || total != c.want {
			t.Errorf("Filter.Domain=%q: total=%d err=%v, muốn %d", c.domain, total, err, c.want)
		}
	}
	if _, total, _ := d.SearchMessages(ctx, Filter{Domain: "mail-jp.net", Query: "b"}); total != 2 {
		t.Errorf("domain + từ khoá: %d", total)
	}
	mbs, total, err := d.ListMailboxes(ctx, "", "mail-jp.net", 0, 10)
	if err != nil || total != 3 || len(mbs) != 3 {
		t.Fatalf("ListMailboxes theo domain: %+v %d %v", mbs, total, err)
	}
	for _, m := range mbs {
		if MailboxDomain(m.Address) != "mail-jp.net" {
			t.Errorf("hộp thư sai domain: %s", m.Address)
		}
	}
	if mbs, total, _ := d.ListMailboxes(ctx, "ali", "flashmail.pro", 0, 10); total != 1 || mbs[0].Address != "alice@flashmail.pro" {
		t.Errorf("q + domain: %+v %d", mbs, total)
	}
	if _, total, _ := d.ListMailboxes(ctx, "ali", "mail-jp.net", 0, 10); total != 0 {
		t.Errorf("q + domain khác: %d", total)
	}

	byDay, err := d.DomainDailyRange(ctx, "2026-12-01", "2026-12-31")
	if err != nil {
		t.Fatal(err)
	}
	got := byDay["2026-12-05"]
	if got["flashmail.pro"].Received != 2 || got["mail-jp.net"].Received != 4 || len(got) != 2 {
		t.Errorf("stats_domain_daily = %+v", got)
	}
	if got["mail-jp.net"].Bytes != 400 {
		t.Errorf("bytes theo domain = %d, muốn 400 (4 người nhận × 100)", got["mail-jp.net"].Bytes)
	}
	daily, _ := d.DailyRange(ctx, "2026-12-05", "2026-12-05")
	if daily["2026-12-05"].Received != 6 {
		t.Errorf("tổng thư nhận = %d, phải bằng tổng theo domain (6)", daily["2026-12-05"].Received)
	}

	if err := d.PruneStats(ctx, "2026-12-06", "2026-12-06 00"); err != nil {
		t.Fatal(err)
	}
	if byDay, _ = d.DomainDailyRange(ctx, "2026-12-01", "2026-12-31"); len(byDay) != 0 {
		t.Errorf("PruneStats phải xoá cả thống kê theo domain: %+v", byDay)
	}
}

func TestMailboxDomain(t *testing.T) {
	for in, want := range map[string]string{"a@b.c": "b.c", "x@y@mail-jp.net": "mail-jp.net", "noat": ""} {
		if got := MailboxDomain(in); got != want {
			t.Errorf("MailboxDomain(%q) = %q, muốn %q", in, got, want)
		}
	}
}
