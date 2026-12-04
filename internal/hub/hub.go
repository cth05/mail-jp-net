// Package hub báo cho các long-poll đang chờ khi một hộp thư có mail mới.
//
// Người chờ gọi Subscribe TRƯỚC khi đọc DB, đọc DB, nếu chưa có mail thì chờ
// kênh trả về. SMTP gọi Notify SAU khi ghi DB xong. Thứ tự này đảm bảo không
// bao giờ sót mail: hoặc lần đọc DB đã thấy mail, hoặc kênh sẽ bị đóng.
package hub

import (
	"sync"
	"sync/atomic"
)

type entry struct {
	ch   chan struct{}
	refs int
}

// Hub an toàn cho truy cập đồng thời.
type Hub struct {
	mu      sync.Mutex
	m       map[string]*entry
	closed  bool
	waiting atomic.Int64
}

// New tạo Hub rỗng.
func New() *Hub { return &Hub{m: map[string]*entry{}} }

var closedCh = func() chan struct{} { c := make(chan struct{}); close(c); return c }()

// Subscribe trả kênh sẽ bị đóng khi addr có mail mới, kèm hàm release phải gọi
// khi thôi chờ (để dọn bộ nhớ).
func (h *Hub) Subscribe(addr string) (<-chan struct{}, func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return closedCh, func() {}
	}
	e := h.m[addr]
	if e == nil {
		e = &entry{ch: make(chan struct{})}
		h.m[addr] = e
	}
	e.refs++
	h.waiting.Add(1)
	var once sync.Once
	return e.ch, func() {
		once.Do(func() {
			h.waiting.Add(-1)
			h.mu.Lock()
			defer h.mu.Unlock()
			e.refs--
			if e.refs == 0 && h.m[addr] == e {
				delete(h.m, addr)
			}
		})
	}
}

// Notify đánh thức mọi người đang chờ addr.
func (h *Hub) Notify(addr string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if e := h.m[addr]; e != nil {
		close(e.ch)
		delete(h.m, addr)
	}
}

// Waiting trả số long-poll đang chờ.
func (h *Hub) Waiting() int64 { return h.waiting.Load() }

// Close đánh thức tất cả và khiến Subscribe về sau trả ngay (dùng khi tắt app).
func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for k, e := range h.m {
		close(e.ch)
		delete(h.m, k)
	}
}
