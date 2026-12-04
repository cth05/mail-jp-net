package mailparse

import (
	"strings"
	"testing"
)

const sample = "From: =?UTF-8?B?U2hvcCBOaOG6rXQgQuG6o24=?= <No-Reply@Shop.JP>\r\n" +
	"To: abc@flashmail.pro\r\n" +
	"Subject: =?UTF-8?B?TcOjIHjDoWMgbWluaA==?=\r\n" +
	"MIME-Version: 1.0\r\n" +
	"Content-Type: multipart/mixed; boundary=OUT\r\n\r\n" +
	"--OUT\r\nContent-Type: multipart/related; boundary=REL\r\n\r\n" +
	"--REL\r\nContent-Type: multipart/alternative; boundary=ALT\r\n\r\n" +
	"--ALT\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nMã của bạn là 482913.\r\n" +
	"--ALT\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<p>Mã <b>482913</b><img src=\"cid:logo@x\"><a href=\"https://e.x\">x</a></p>\r\n" +
	"--ALT--\r\n" +
	"--REL\r\nContent-Type: image/png\r\nContent-ID: <logo@x>\r\nContent-Transfer-Encoding: base64\r\n\r\n" +
	"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==\r\n" +
	"--REL--\r\n" +
	"--OUT\r\nContent-Type: application/pdf\r\nContent-Disposition: attachment; filename=\"hoa-don.pdf\"\r\n" +
	"Content-Transfer-Encoding: base64\r\n\r\nJVBERi0xLjQK\r\n--OUT--\r\n"

func TestParse(t *testing.T) {
	p := Parse([]byte(sample), "bounce@shop.jp")
	if p.FromName != "Shop Nhật Bản" || p.FromAddr != "no-reply@shop.jp" {
		t.Errorf("from = %q <%q>", p.FromName, p.FromAddr)
	}
	if p.Subject != "Mã xác minh" {
		t.Errorf("subject = %q", p.Subject)
	}
	if !strings.Contains(p.Text, "482913") || !strings.Contains(p.Snippet, "482913") {
		t.Errorf("text/snippet = %q / %q", p.Text, p.Snippet)
	}
	if len(p.Attachments) != 2 {
		t.Fatalf("attachments = %+v", p.Attachments)
	}
	var files, inline int
	for _, a := range p.Attachments {
		if a.Inline {
			inline++
		} else {
			files++
		}
	}
	if files != 1 || inline != 1 {
		t.Errorf("files=%d inline=%d: %+v", files, inline, p.Attachments)
	}
	for _, a := range p.Attachments {
		name, ct, data, err := Part([]byte(sample), a.Index)
		if err != nil || len(data) == 0 || ct == "" || name == "" {
			t.Errorf("Part(%d) = %q %q %d %v", a.Index, name, ct, len(data), err)
		}
	}
	if _, _, _, err := Part([]byte(sample), 9); err == nil {
		t.Error("Part ngoài phạm vi phải lỗi")
	}

	h := PrepareHTML(p.HTML, []byte(sample))
	if strings.Contains(h, "cid:") || !strings.Contains(h, "data:image/png;base64,") {
		t.Errorf("cid chưa được thay: %s", h)
	}
	if !strings.Contains(h, `rel="noopener noreferrer"`) || !strings.Contains(h, `<base target="_blank">`) {
		t.Errorf("thiếu rel/base: %s", h)
	}
}

func TestParseFallbackFrom(t *testing.T) {
	p := Parse([]byte("Subject: hi\r\n\r\nbody"), "Sender@Example.com")
	if p.FromAddr != "sender@example.com" || p.Subject != "hi" || p.Text != "body" {
		t.Errorf("%+v", p)
	}
}
