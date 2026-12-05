package admin

import (
	"slices"
	"testing"

	"mailjp/internal/db"
	"mailjp/internal/stats"
)

func TestDomainBreakdown(t *testing.T) {
	cfg := []string{"flashmail.pro", "mail-jp.net"}
	counts := []db.DomainCount{
		{Domain: "flashmail.pro", Received: 5, Bytes: 500},
		{Domain: "old.example", Received: 1, Bytes: 100}, // domain đã bỏ khỏi cấu hình
	}
	rows := domainBreakdown(cfg, counts, 10, 1100)
	if len(rows) != 4 {
		t.Fatalf("muốn 4 dòng (2 domain cấu hình + domain cũ + chưa phân loại), có %+v", rows)
	}
	want := []domainRow{
		{Domain: "flashmail.pro", Received: 5, Bytes: 500, Pct: 50, Active: true, Slot: 1},
		{Domain: "mail-jp.net", Received: 0, Bytes: 0, Pct: 0, Active: true, Slot: 2}, // 0 thư vẫn hiện
		{Domain: "old.example", Received: 1, Bytes: 100, Pct: 10},
		{Domain: "", Received: 4, Bytes: 500, Pct: 40},
	}
	for i := range want {
		if rows[i] != want[i] {
			t.Errorf("dòng %d = %+v, muốn %+v", i, rows[i], want[i])
		}
	}
	if rows := domainBreakdown(cfg, nil, 0, 0); len(rows) != 2 || rows[0].Pct != 0 {
		t.Errorf("không có thư: %+v", rows)
	}
}

func TestDomainRowsFor(t *testing.T) {
	cfg := []string{"flashmail.pro", "mail-jp.net", "third.example"}
	parts := []stats.Bucket{
		{Key: "a", DayRow: db.DayRow{Received: 3}, Domains: []db.DomainCount{{Domain: "flashmail.pro", Received: 1}, {Domain: "mail-jp.net", Received: 2}}},
		{Key: "b"},
	}
	rows, other := domainRowsFor(cfg, parts, true)
	if other || len(rows[0].Cells) != 3 {
		t.Fatalf("không có phần dư thì bỏ ô Khác: other=%v %+v", other, rows[0].Cells)
	}
	if rows[0].Cells[0] != (domCell{N: 1, Slot: 1}) || rows[0].Cells[1] != (domCell{N: 2, Slot: 2}) || rows[0].Cells[2] != (domCell{N: 0, Slot: 0}) {
		t.Errorf("ô theo domain = %+v (domain thứ ba dùng màu xám)", rows[0].Cells)
	}
	parts[1].Received = 4 // thư chưa phân loại
	rows, other = domainRowsFor(cfg, parts, true)
	if !other || len(rows[1].Cells) != 4 || rows[1].Cells[3].N != 4 || len(rows[0].Cells) != 4 {
		t.Errorf("có phần dư phải thêm ô Khác cho mọi dòng: other=%v %+v", other, rows)
	}
	if rows, other := domainRowsFor(cfg, parts, false); other || rows[0].Cells != nil || rows[0].Key != "a" {
		t.Errorf("không tách domain: %+v %v", rows, other)
	}
}

func TestDomainOptions(t *testing.T) {
	cfg := []string{"flashmail.pro", "mail-jp.net"}
	if got := domainOptions(cfg, "old.example"); !slices.Equal(got, []string{"flashmail.pro", "mail-jp.net", "old.example"}) {
		t.Errorf("domain đang lọc ngoài cấu hình phải có trong lựa chọn: %v", got)
	}
	if got := domainOptions(cfg, "mail-jp.net"); len(got) != 2 {
		t.Errorf("không lặp: %v", got)
	}
	if got := domainOptions(cfg, ""); &got[0] == &cfg[0] {
		t.Error("phải trả bản sao, không dùng chung mảng cấu hình")
	}
}
