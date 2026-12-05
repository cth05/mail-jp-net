package config

import (
	"slices"
	"strings"
	"testing"
)

func TestMailDomains(t *testing.T) {
	t.Setenv("MAIL_DOMAINS", "")
	c, err := Load(false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(c.MailDomains, []string{"flashmail.pro", "mail-jp.net"}) {
		t.Errorf("domain mặc định = %v", c.MailDomains)
	}

	// chữ hoa, dấu chấm cuối, khoảng trắng, lặp lại
	t.Setenv("MAIL_DOMAINS", " Mail-JP.net. , flashmail.pro,mail-jp.net,,FLASHMAIL.PRO ")
	if c, err = Load(false); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(c.MailDomains, []string{"mail-jp.net", "flashmail.pro"}) {
		t.Errorf("chuẩn hoá + bỏ lặp = %v (domain đầu phải giữ nguyên thứ tự)", c.MailDomains)
	}

	t.Setenv("MAIL_DOMAINS", "flashmail.pro,không hợp lệ")
	if _, err = Load(false); err == nil {
		t.Error("domain sai định dạng phải báo lỗi")
	}
}

func TestReservedMailboxes(t *testing.T) {
	t.Setenv("RESERVED_MAILBOXES", "")
	c, err := Load(false)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range []string{"admin", "administrator", "webmaster", "hostmaster", "postmaster"} {
		if !slices.Contains(c.Reserved, l) {
			t.Errorf("mặc định thiếu %q (CA dùng để xác minh domain): %v", l, c.Reserved)
		}
	}
	t.Setenv("RESERVED_MAILBOXES", " Admin, billing ,admin")
	if c, _ = Load(false); !slices.Equal(c.Reserved, []string{"admin", "billing"}) {
		t.Errorf("tuỳ chỉnh = %v", c.Reserved)
	}
	t.Setenv("RESERVED_MAILBOXES", "-")
	if c, _ = Load(false); len(c.Reserved) != 0 {
		t.Errorf(`"-" phải tắt danh sách: %v`, c.Reserved)
	}
	// "admin@" (cách viết trong tài liệu) được hiểu là admin.
	t.Setenv("RESERVED_MAILBOXES", "admin@, hostmaster")
	if c, err = Load(false); err != nil || !slices.Equal(c.Reserved, []string{"admin", "hostmaster"}) {
		t.Errorf(`"admin@" = %v, %v`, c.Reserved, err)
	}
	// Địa chỉ đầy đủ / tên sai không bao giờ khớp → báo lỗi thay vì lặng lẽ tắt bảo vệ.
	for _, bad := range []string{"admin@mail-jp.net", "ad min", "x@@"} {
		t.Setenv("RESERVED_MAILBOXES", bad)
		if _, err := Load(false); err == nil || !strings.Contains(err.Error(), "RESERVED_MAILBOXES") {
			t.Errorf("%q: cần lỗi RESERVED_MAILBOXES, được %v", bad, err)
		}
	}
}

func TestSupportURL(t *testing.T) {
	t.Setenv("SUPPORT_URL", "")
	if c, err := Load(false); err != nil || c.SupportURL != DefaultSupportURL {
		t.Errorf("mặc định = %q, %v", c.SupportURL, err)
	}
	t.Setenv("SUPPORT_URL", "https://zalo.me/0900000000")
	if c, err := Load(false); err != nil || c.SupportURL != "https://zalo.me/0900000000" {
		t.Errorf("tuỳ chỉnh = %q, %v", c.SupportURL, err)
	}
	t.Setenv("SUPPORT_URL", "-")
	if c, err := Load(false); err != nil || c.SupportURL != "" {
		t.Errorf(`"-" phải ẩn nút: %q, %v`, c.SupportURL, err)
	}
	for _, bad := range []string{"zalo.me/0584686368", "javascript:alert(1)", "https://", "ftp://zalo.me/1"} {
		t.Setenv("SUPPORT_URL", bad)
		if _, err := Load(false); err == nil || !strings.Contains(err.Error(), "SUPPORT_URL") {
			t.Errorf("%q: cần lỗi SUPPORT_URL, được %v", bad, err)
		}
	}
}

func TestCaptchaMode(t *testing.T) {
	t.Setenv("RECAPTCHA_SITE_KEY", "")
	t.Setenv("RECAPTCHA_SECRET_KEY", "")
	c, err := Load(false)
	if err != nil || c.CaptchaMode() != "tắt" {
		t.Fatalf("không có khoá: %q %v", c.CaptchaMode(), err)
	}
	t.Setenv("RECAPTCHA_SITE_KEY", "site")
	t.Setenv("RECAPTCHA_SECRET_KEY", "secret")
	for v, want := range map[string]string{"": "Hộp kiểm", "v2": "Hộp kiểm", "V3": "Dựa trên điểm số (v3)"} {
		t.Setenv("RECAPTCHA_VERSION", v)
		if c, err = Load(false); err != nil || !strings.Contains(c.CaptchaMode(), want) {
			t.Errorf("RECAPTCHA_VERSION=%q: %q %v", v, c.CaptchaMode(), err)
		}
	}
	t.Setenv("RECAPTCHA_VERSION", "v2-invisible")
	if _, err := Load(false); err == nil || !strings.Contains(err.Error(), "RECAPTCHA_VERSION") {
		t.Errorf("loại không hỗ trợ phải báo lỗi: %v", err)
	}
}
