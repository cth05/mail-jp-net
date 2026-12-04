package ratelimit

import (
	"testing"
	"time"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time      { return c.t }
func (c *clock) add(d time.Duration) { c.t = c.t.Add(d) }
func newClock() *clock               { return &clock{t: time.Unix(1_800_000_000, 0)} }

func TestLimiter(t *testing.T) {
	c := newClock()
	l := New(6, 3) // 3 liền nhau, hồi 1 token mỗi 10 giây
	l.now = c.now
	for i := range 3 {
		if ok, _ := l.Allow("ip"); !ok {
			t.Fatalf("request %d phải được phép", i)
		}
	}
	ok, wait := l.Allow("ip")
	if ok || wait <= 0 || wait > 10*time.Second {
		t.Fatalf("request thứ 4 phải bị chặn, wait=%v", wait)
	}
	if ok, _ := l.Allow("ip-khac"); !ok {
		t.Fatal("IP khác không bị ảnh hưởng")
	}
	c.add(10 * time.Second)
	if ok, _ := l.Allow("ip"); !ok {
		t.Fatal("sau 10 giây phải có lại 1 token")
	}
	c.add(2 * time.Minute)
	l.Allow("x")
	if l.Len() != 1 {
		t.Fatalf("bucket cũ chưa được dọn: %d", l.Len())
	}
}

func TestDistinct(t *testing.T) {
	c := newClock()
	d := NewDistinct(2, time.Hour)
	d.now = c.now
	for _, v := range []string{"a", "b"} {
		if !d.Check("ip", v) {
			t.Fatalf("%s phải được phép", v)
		}
		d.Add("ip", v)
	}
	if d.Check("ip", "c") {
		t.Fatal("hộp thư thứ 3 phải bị chặn")
	}
	if !d.Check("ip", "a") {
		t.Fatal("hộp thư đã mở thì luôn được phép")
	}
	c.add(61 * time.Minute)
	if !d.Check("ip", "c") {
		t.Fatal("hết cửa sổ thì phải được phép lại")
	}
}
