package public

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"strconv"
	"strings"
	"time"
)

// Tokens cấp và kiểm tra token truy cập hộp thư. Token chỉ được cấp sau khi
// người dùng vượt qua captcha, gắn với một địa chỉ và có hạn dùng; không cần
// lưu trữ phía server.
//
// Định dạng: base64url(địa chỉ) "." hạn (unix giây) "." base64url(HMAC-SHA256[:24]).
type Tokens struct {
	key []byte
	ttl time.Duration
	now func() time.Time
}

// NewTokens suy ra khóa ký riêng từ SESSION_SECRET.
func NewTokens(secret string, ttl time.Duration) *Tokens {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte("mailbox-token-v1"))
	return &Tokens{key: m.Sum(nil), ttl: ttl, now: time.Now}
}

var b64 = base64.RawURLEncoding

func (t *Tokens) sign(addr, exp string) string {
	m := hmac.New(sha256.New, t.key)
	m.Write([]byte(addr + "|" + exp))
	return b64.EncodeToString(m.Sum(nil)[:24])
}

// Issue tạo token cho addr, trả token và thời điểm hết hạn.
func (t *Tokens) Issue(addr string) (string, int64) {
	exp := t.now().Add(t.ttl).Unix()
	e := strconv.FormatInt(exp, 10)
	return b64.EncodeToString([]byte(addr)) + "." + e + "." + t.sign(addr, e), exp
}

// Verify trả địa chỉ của token hợp lệ, còn hạn.
func (t *Tokens) Verify(tok string) (string, bool) {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 || len(tok) > 512 {
		return "", false
	}
	a, err := b64.DecodeString(parts[0])
	if err != nil {
		return "", false
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || t.now().Unix() > exp {
		return "", false
	}
	addr := string(a)
	if !hmac.Equal([]byte(parts[2]), []byte(t.sign(addr, parts[1]))) {
		return "", false
	}
	return addr, true
}
