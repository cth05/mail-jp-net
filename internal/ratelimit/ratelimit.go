// Package ratelimit giới hạn tốc độ theo khóa (thường là IP) trong RAM:
// Limiter là token bucket, Distinct đếm số giá trị khác nhau trong một cửa sổ
// thời gian (dùng để chặn một IP dò hàng loạt hộp thư).
package ratelimit

import (
	"sync"
	"time"
)

// Limiter là token bucket theo khóa: tối đa Burst request liền nhau, hồi lại
// PerMinute token mỗi phút.
type Limiter struct {
	mu        sync.Mutex
	rate      float64 // token mỗi giây
	burst     float64
	m         map[string]*bucket
	lastSweep time.Time
	now       func() time.Time
}

type bucket struct {
	tokens float64
	last   time.Time
}

// New tạo Limiter. burst <= 0 thì lấy bằng perMinute.
func New(perMinute, burst int) *Limiter {
	if burst <= 0 {
		burst = perMinute
	}
	return &Limiter{rate: float64(perMinute) / 60, burst: float64(burst), m: map[string]*bucket{}, now: time.Now}
}

// Allow trừ một token của key. Nếu hết token, trả false và thời gian phải chờ.
func (l *Limiter) Allow(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.sweep(now)
	b := l.m[key]
	if b == nil {
		b = &bucket{tokens: l.burst, last: now}
		l.m[key] = b
	}
	b.tokens = min(l.burst, b.tokens+now.Sub(b.last).Seconds()*l.rate)
	b.last = now
	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	wait := time.Duration((1 - b.tokens) / l.rate * float64(time.Second))
	return false, wait
}

// sweep xóa bucket đã đầy lại (không còn ý nghĩa) để map không phình. Gọi khi giữ khóa.
func (l *Limiter) sweep(now time.Time) {
	if now.Sub(l.lastSweep) < time.Minute {
		return
	}
	l.lastSweep = now
	full := time.Duration(l.burst / l.rate * float64(time.Second))
	for k, b := range l.m {
		if now.Sub(b.last) > full {
			delete(l.m, k)
		}
	}
}

// Len trả số khóa đang theo dõi (dùng cho test).
func (l *Limiter) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.m)
}

// Distinct giới hạn số giá trị khác nhau mỗi khóa trong một cửa sổ thời gian,
// ví dụ mỗi IP chỉ mở tối đa 20 hộp thư khác nhau mỗi giờ.
type Distinct struct {
	mu        sync.Mutex
	max       int
	window    time.Duration
	m         map[string]map[string]time.Time
	lastSweep time.Time
	now       func() time.Time
}

// NewDistinct tạo bộ đếm.
func NewDistinct(max int, window time.Duration) *Distinct {
	return &Distinct{max: max, window: window, m: map[string]map[string]time.Time{}, now: time.Now}
}

// Check cho biết key còn được dùng value hay không (không ghi nhận).
// Giá trị đã dùng trong cửa sổ thì luôn được phép.
func (d *Distinct) Check(key, value string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	set := d.prune(key, d.now())
	if _, ok := set[value]; ok {
		return true
	}
	return len(set) < d.max
}

// Add ghi nhận key đã dùng value.
func (d *Distinct) Add(key, value string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	d.sweep(now)
	set := d.prune(key, now)
	if set == nil {
		set = map[string]time.Time{}
		d.m[key] = set
	}
	set[value] = now
}

// prune bỏ giá trị quá hạn của key. Gọi khi giữ khóa.
func (d *Distinct) prune(key string, now time.Time) map[string]time.Time {
	set := d.m[key]
	for v, t := range set {
		if now.Sub(t) > d.window {
			delete(set, v)
		}
	}
	return set
}

func (d *Distinct) sweep(now time.Time) {
	if now.Sub(d.lastSweep) < time.Minute {
		return
	}
	d.lastSweep = now
	for k := range d.m {
		if len(d.prune(k, now)) == 0 {
			delete(d.m, k)
		}
	}
}
