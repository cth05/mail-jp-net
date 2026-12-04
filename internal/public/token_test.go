package public

import (
	"strings"
	"testing"
	"time"
)

func TestTokens(t *testing.T) {
	tk := NewTokens("secret-1", time.Hour)
	tok, exp := tk.Issue("abc@flashmail.pro")
	if exp <= time.Now().Unix() {
		t.Fatal("hạn token phải ở tương lai")
	}
	if addr, ok := tk.Verify(tok); !ok || addr != "abc@flashmail.pro" {
		t.Fatalf("Verify = %q %v", addr, ok)
	}
	// Đổi địa chỉ trong token (giữ chữ ký) phải bị từ chối.
	parts := strings.Split(tok, ".")
	forged := b64.EncodeToString([]byte("victim@flashmail.pro")) + "." + parts[1] + "." + parts[2]
	if _, ok := tk.Verify(forged); ok {
		t.Error("token giả mạo địa chỉ vẫn hợp lệ")
	}
	// Kéo dài hạn cũng phải bị từ chối.
	if _, ok := tk.Verify(parts[0] + ".9999999999." + parts[2]); ok {
		t.Error("token sửa hạn vẫn hợp lệ")
	}
	// Khoá khác (SESSION_SECRET khác) không chấp nhận.
	if _, ok := NewTokens("secret-2", time.Hour).Verify(tok); ok {
		t.Error("token ký bằng khoá khác vẫn hợp lệ")
	}
	// Hết hạn.
	tk.now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	if _, ok := tk.Verify(tok); ok {
		t.Error("token hết hạn vẫn hợp lệ")
	}
	for _, bad := range []string{"", "a.b", "a.b.c.d", "!!.1.x", strings.Repeat("a", 600)} {
		if _, ok := tk.Verify(bad); ok {
			t.Errorf("Verify(%q) phải sai", bad)
		}
	}
}
