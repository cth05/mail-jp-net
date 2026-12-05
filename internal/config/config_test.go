package config

import (
	"slices"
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
}
