package admin

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	sessionCookie = "mj_admin"
	sessionTTL    = 7 * 24 * time.Hour
	maxFails      = 5
	lockDuration  = 15 * time.Minute
)

// Auth quản lý phiên đăng nhập bằng cookie ký HMAC (không cần bảng phiên).
// Phiên gắn với "thế hệ" mật khẩu: đổi mật khẩu thì mọi phiên cũ hết hiệu lực.
type Auth struct {
	secret       []byte
	cookieSecure bool
	path         string // ADMIN_PATH: cookie chỉ gửi kèm request tới trang quản trị
	pwHash       atomic.Pointer[string]
	limiter      *loginLimiter
}

// NewAuth tạo Auth với secret ký cookie, hash mật khẩu hiện tại và đường dẫn trang quản trị.
func NewAuth(secret string, passwordHash string, cookieSecure bool, path string) *Auth {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte("admin-session-v1")) // khóa riêng, khác khóa ký token hộp thư
	a := &Auth{secret: m.Sum(nil), cookieSecure: cookieSecure, path: path, limiter: newLoginLimiter()}
	a.SetPasswordHash(passwordHash)
	return a
}

// SetPasswordHash đổi hash mật khẩu đang dùng.
func (a *Auth) SetPasswordHash(h string) { a.pwHash.Store(&h) }

// PasswordHash trả hash mật khẩu đang dùng.
func (a *Auth) PasswordHash() string { return *a.pwHash.Load() }

func (a *Auth) mac(parts ...string) string {
	m := hmac.New(sha256.New, a.secret)
	m.Write([]byte(strings.Join(parts, "|")))
	return hex.EncodeToString(m.Sum(nil))
}

func (a *Auth) generation() string {
	s := sha256.Sum256([]byte(a.PasswordHash()))
	return hex.EncodeToString(s[:8])
}

func (a *Auth) sessionValue(exp int64) string {
	e := strconv.FormatInt(exp, 10)
	return e + "." + a.mac("session", e, a.generation())
}

// IssueSession đặt cookie phiên mới.
func (a *Auth) IssueSession(w http.ResponseWriter) {
	exp := time.Now().Add(sessionTTL).Unix()
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: a.sessionValue(exp), Path: a.path,
		Expires: time.Unix(exp, 0), HttpOnly: true, Secure: a.cookieSecure, SameSite: http.SameSiteStrictMode,
	})
}

// ClearSession xóa cookie phiên.
func (a *Auth) ClearSession(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: "", Path: a.path, MaxAge: -1,
		HttpOnly: true, Secure: a.cookieSecure, SameSite: http.SameSiteStrictMode,
	})
}

// session trả giá trị cookie hợp lệ, hoặc "" nếu chưa đăng nhập.
func (a *Auth) session(r *http.Request) string {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return ""
	}
	e, _, ok := strings.Cut(c.Value, ".")
	if !ok {
		return ""
	}
	exp, err := strconv.ParseInt(e, 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return ""
	}
	if subtle.ConstantTimeCompare([]byte(c.Value), []byte(a.sessionValue(exp))) != 1 {
		return ""
	}
	return c.Value
}

// CSRFToken suy ra từ cookie phiên nên không cần lưu trữ.
func (a *Auth) CSRFToken(r *http.Request) string {
	s := a.session(r)
	if s == "" {
		return ""
	}
	return a.mac("csrf", s)[:32]
}

func (a *Auth) validCSRF(r *http.Request) bool {
	want := a.CSRFToken(r)
	got := r.Header.Get("X-CSRF-Token")
	if got == "" {
		got = r.PostFormValue("csrf")
	}
	return want != "" && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

// Require bảo vệ route cần đăng nhập; mọi POST còn phải có token CSRF hợp lệ.
func (a *Auth) Require(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a.session(r) == "" {
			if r.Header.Get("X-Requested-With") != "" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if strings.HasSuffix(r.URL.Path, ".json") {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			http.Redirect(w, r, a.path+"/login", http.StatusSeeOther)
			return
		}
		if r.Method == http.MethodPost && !a.validCSRF(r) {
			http.Error(w, "CSRF token không hợp lệ, hãy tải lại trang", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// loginLimiter khóa IP 15 phút sau 5 lần đăng nhập sai.
type loginLimiter struct {
	mu sync.Mutex
	m  map[string]*attempt
}

type attempt struct {
	fails       int
	lockedUntil time.Time
	last        time.Time
}

func newLoginLimiter() *loginLimiter { return &loginLimiter{m: map[string]*attempt{}} }

// Locked trả thời gian còn bị khóa (0 nếu không bị khóa).
func (l *loginLimiter) Locked(ip string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if a := l.m[ip]; a != nil {
		if d := time.Until(a.lockedUntil); d > 0 {
			return d
		}
	}
	return 0
}

func (l *loginLimiter) Fail(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	for k, a := range l.m { // dọn mục cũ để map không phình
		if now.Sub(a.last) > lockDuration && now.After(a.lockedUntil) {
			delete(l.m, k)
		}
	}
	a := l.m[ip]
	if a == nil {
		a = &attempt{}
		l.m[ip] = a
	}
	a.fails++
	a.last = now
	if a.fails >= maxFails {
		a.lockedUntil = now.Add(lockDuration)
		a.fails = 0
	}
}

func (l *loginLimiter) Success(ip string) {
	l.mu.Lock()
	delete(l.m, ip)
	l.mu.Unlock()
}
