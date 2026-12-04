package adminapi

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"sync/atomic"
)

// KeyHolder giữ SHA-256 của API key hiện tại. Trang Cài đặt đổi key bằng
// SetHex, có hiệu lực ngay cho request tiếp theo.
type KeyHolder struct{ sum atomic.Pointer[[32]byte] }

// HashKey trả SHA-256 dạng hex của key (giá trị lưu trong DB).
func HashKey(key string) string {
	s := sha256.Sum256([]byte(key))
	return hex.EncodeToString(s[:])
}

// SetHex đặt key từ chuỗi hex SHA-256 (đọc từ DB).
func (k *KeyHolder) SetHex(h string) bool {
	b, err := hex.DecodeString(h)
	if err != nil || len(b) != 32 {
		return false
	}
	var sum [32]byte
	copy(sum[:], b)
	k.sum.Store(&sum)
	return true
}

// Verify so sánh key bằng thời gian hằng.
func (k *KeyHolder) Verify(key string) bool {
	want := k.sum.Load()
	if want == nil || key == "" {
		return false
	}
	got := sha256.Sum256([]byte(key))
	return subtle.ConstantTimeCompare(got[:], want[:]) == 1
}

// GenerateKey tạo API key mới 32 byte ngẫu nhiên dạng hex (64 ký tự).
func GenerateKey() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
