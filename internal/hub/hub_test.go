package hub

import (
	"testing"
	"time"
)

func TestNotifyWakesSubscribers(t *testing.T) {
	h := New()
	ch1, rel1 := h.Subscribe("a@x.pro")
	ch2, rel2 := h.Subscribe("a@x.pro")
	other, relOther := h.Subscribe("b@x.pro")
	defer rel1()
	defer rel2()
	defer relOther()
	if h.Waiting() != 3 {
		t.Fatalf("Waiting = %d", h.Waiting())
	}
	h.Notify("a@x.pro")
	for _, ch := range []<-chan struct{}{ch1, ch2} {
		select {
		case <-ch:
		case <-time.After(time.Second):
			t.Fatal("không được đánh thức")
		}
	}
	select {
	case <-other:
		t.Fatal("hộp thư khác bị đánh thức nhầm")
	default:
	}
}

func TestReleaseCleansUp(t *testing.T) {
	h := New()
	_, rel := h.Subscribe("a@x.pro")
	rel()
	rel() // gọi hai lần không sao
	if len(h.m) != 0 || h.Waiting() != 0 {
		t.Fatalf("chưa dọn: %d entry, waiting %d", len(h.m), h.Waiting())
	}
	// Sau Notify, release của người chờ cũ không được xóa entry mới.
	_, relOld := h.Subscribe("a@x.pro")
	h.Notify("a@x.pro")
	chNew, relNew := h.Subscribe("a@x.pro")
	relOld()
	h.Notify("a@x.pro")
	select {
	case <-chNew:
	default:
		t.Fatal("entry mới bị xóa nhầm")
	}
	relNew()
}

func TestClose(t *testing.T) {
	h := New()
	ch, rel := h.Subscribe("a@x.pro")
	defer rel()
	h.Close()
	select {
	case <-ch:
	default:
		t.Fatal("Close phải đánh thức người chờ")
	}
	ch2, rel2 := h.Subscribe("a@x.pro")
	defer rel2()
	select {
	case <-ch2:
	default:
		t.Fatal("Subscribe sau Close phải trả kênh đã đóng")
	}
}
