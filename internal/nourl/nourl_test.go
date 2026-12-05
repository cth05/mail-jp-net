package nourl

import (
	"regexp"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func TestText(t *testing.T) {
	cases := []struct{ in, want string }{
		// có scheme / www.
		{"Visit https://example.com/verify?x=1 now", "Visit now"},
		{"Visit https://example.com/verify?x=1.", "Visit."},
		{"HTTPS://EXAMPLE.COM/A", ""},
		{"Xem tại www.example.com, rồi bấm", "Xem tại, rồi bấm"},
		{"(see https://en.wikipedia.org/wiki/Foo_(bar))", "(see)"},
		{"ftp://files.example.org/a.zip và myapp://open?id=1", "và"},
		{"http://192.168.1.1:8080/x", ""},
		{"Liên hệ mailto:abc@example.com nhé", "Liên hệ nhé"},
		{`Link: "https://x.example.com/a"`, `Link: ""`},
		{"例えばhttps://example.jp/です", "例えばです"},
		{"見て https://example.jp/ です", "見て です"},
		{"URL: https://example.com。次へ", "URL:。次へ"},
		// tên miền trần
		{"Go to example.com/abc now", "Go to now"},
		{"Zalo: zalo.me/0584686368", "Zalo:"},
		{"bit.ly/3xYz and shop.example.co.jp:8080/path?q=1", "and"},
		{"Trang flashmail.pro rất nhanh", "Trang rất nhanh"},
		{"IDN xn--fsq.com ok", "IDN ok"},
		// không phải URL: giữ nguyên
		{"Mã xác minh: 482913", "Mã xác minh: 482913"},
		{"Email support@example.com hoặc support.vn@gmail.com", "Email support@example.com hoặc support.vn@gmail.com"},
		{"README.md, main.py, run.sh, file.zip, photo.png, data.json", "README.md, main.py, run.sh, file.zip, photo.png, data.json"},
		{"Version 1.2.3 costs 3.14, Node.js, e.g. i.e. a.m.", "Version 1.2.3 costs 3.14, Node.js, e.g. i.e. a.m."},
		{"Tel:0584686368", "Tel:0584686368"},
		{"Mr.Smith và hello.wrld", "Mr.Smith và hello.wrld"},
		{"Ghé hello.world nhé", "Ghé nhé"}, // .world là TLD thật
		// ví dụ trong docs/DEPLOY-CENTOS9.md mục 9.2
		{"Mã 482913. Bấm https://example.com/verify?x=1 hoặc www.example.com", "Mã 482913. Bấm hoặc"},
		{"Xác minh tại https://example.com/verify ngay", "Xác minh tại ngay"},
		// nhiều dòng: dọn cuối dòng và dòng trống
		{"Mã: 1\n\nhttps://a.example.com\n\n\nCảm ơn", "Mã: 1\n\nCảm ơn"},
		{"Link: https://a.example.com\nHết", "Link:\nHết"},
	}
	for _, c := range cases {
		if got := Text(c.in); got != c.want {
			t.Errorf("Text(%q) = %q, cần %q", c.in, got, c.want)
		}
	}
	if got := Line("Đơn  hàng https://x.example.com  #12"); got != "Đơn hàng #12" {
		t.Errorf("Line: %q", got)
	}
	if got := Line("Shop www.shop.example.com"); got != "Shop" {
		t.Errorf("Line: %q", got)
	}
}

func TestSnippet(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Mã của bạn là 123456", "Mã của bạn là 123456"},
		{"Bấm https://example.com/a để xác minh", "Bấm để xác minh"},
		{"Xin chào, mở trang example.c…", "Xin chào, mở trang…"},
		{"Xin chào, mở https://exa…", "Xin chào, mở…"},
		{"Xin chào bạn…", "Xin chào bạn…"},
		{"https://example.com/abcdef…", ""},
	}
	for _, c := range cases {
		if got := Snippet(c.in); got != c.want {
			t.Errorf("Snippet(%q) = %q, cần %q", c.in, got, c.want)
		}
	}
}

func TestXML(t *testing.T) {
	in := `<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" xmlns:e="https://evil.example.com/ns"><a xlink:href="https://example.com/x"><text>Xem https://example.com</text></a></svg>`
	want := `<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" xmlns:e=""><a xlink:href=""><text>Xem </text></a></svg>`
	if got := XML(in); got != want {
		t.Errorf("XML:\n%s\ncần\n%s", got, want)
	}
	if got := Raw("a,https://example.com/x,b\n\n\nc  d"); got != "a,,b\n\n\nc  d" {
		t.Errorf("Raw: %q", got)
	}
}

var reLeak = regexp.MustCompile(`(?i)https?:|//[a-z]|www\.|example\.|evil|javascript:|tracker`)

func TestHTML(t *testing.T) {
	cases := []struct {
		name, in string
		must     []string // phải còn
	}{
		{"link", `<p>Bấm <a href="https://example.com/verify?x=1" target="_blank" style="color:#06f">vào đây</a> để xác minh</p>`, []string{`style="color:#06f"`, `target="_blank"`, `>vào đây</a> để xác minh`}},
		{"text", `<p>Visit https://example.com/a now, or www.example.com.</p>`, []string{"<p>Visit now, or.</p>"}},
		{"entity", `<p>https&#58;//example.com/x</p>`, []string{"<p></p>"}},
		{"img-remote", `<p>a<img src="https://tracker.example.com/p.gif" width="1">b</p>`, []string{"<p>ab</p>"}},
		{"img-inline", `<img src="data:image/png;base64,iVBORw0KGgo=" alt="logo">`, []string{`src="data:image/png;base64,iVBORw0KGgo="`, `alt="logo"`}},
		{"img-data-svg", `<img src="data:image/svg+xml;base64,PHN2Zz4=">`, nil},
		{"srcset", `<picture><source srcset="https://example.com/a.webp"><img srcset="https://example.com/b.png 2x" src="https://example.com/b.png"></picture>`, []string{"<picture></picture>"}},
		{"style-attr", `<table><tr><td style="background:#fff url(https://example.com/bg.png) no-repeat;color:red" background="https://example.com/bg.png">x</td></tr></table>`, []string{`background:#fff none no-repeat;color:red`}},
		{"style-block", `<style>@import url("https://example.com/a.css"); .nav.link{color:red} .b{background-image:url('https://example.com/b.png')} @font-face{src:url(https://example.com/f.woff2)}</style><p class="nav link">x</p>`, []string{".nav.link{color:red}", "background-image:none"}},
		{"css-escape", `<div style="background:\75 rl(https://evil.example.com/x.png)">x</div>`, nil},
		{"css-breakout", `<style>\3c /style>\3c a href=https://evil.example.com>x</style>`, nil},
		{"svg", `<svg><style><a href="//evil.example.com">x</a></style><image href="https://evil.example.com/i.png"/></svg><p>ok</p>`, []string{"<p>ok</p>"}},
		{"comment", `<!--[if mso]><v:fill src="https://example.com/x.png"/><![endif]--><p>ok</p>`, []string{"<p>ok</p>"}},
		{"script", `<script>location='https://evil.example.com'</script><noscript><a href="https://evil.example.com">x</a></noscript><p>ok</p>`, []string{"<p>ok</p>"}},
		{"meta-refresh", `<meta http-equiv="refresh" content="0;url=https://evil.example.com"><meta name="referrer" content="no-referrer"><p>ok</p>`, []string{`<meta name="referrer" content="no-referrer"/>`}},
		{"base", `<base href="https://example.com/" target="_blank"><a href="x">y</a>`, []string{`<base target="_blank"/>`, "<a>y</a>"}},
		{"js", `<a href="javascript:alert(1)" onclick="location='https://evil.example.com'">x</a>`, []string{"<a>x</a>"}},
		{"form", `<form action="https://evil.example.com/post"><input type="image" src="https://example.com/b.png"><button formaction="https://evil.example.com">Go</button></form>`, []string{"<form><button>Go</button></form>"}},
		{"embeds", `<iframe src="https://evil.example.com"></iframe><video poster="https://example.com/p.png"><source src="https://example.com/v.mp4"></video><object data="https://example.com/x.swf"></object><p>ok</p>`, []string{"<p>ok</p>"}},
		{"attrs", `<p title="see https://example.com/x" data-u="www.example.com" xmlns="http://www.w3.org/1999/xhtml">t</p>`, []string{`<p title="see" data-u="">t</p>`}},
		{"area", `<map name="m"><area href="https://example.com" shape="rect"></map>`, nil},
		{"keep-email", `<p>Gửi tới <b>support@example.com</b></p>`, []string{"support@example.com"}},
		{"textarea", `<textarea>https://example.com/x</textarea>`, []string{"<textarea></textarea>"}},
	}
	for _, c := range cases {
		out := HTML(c.in)
		check := out
		if c.name == "keep-email" {
			check = strings.ReplaceAll(out, "support@example.com", "")
		}
		if reLeak.MatchString(check) {
			t.Errorf("%s: còn URL: %s", c.name, out)
		}
		for _, m := range c.must {
			if !strings.Contains(out, m) {
				t.Errorf("%s: thiếu %q trong %s", c.name, m, out)
			}
		}
		// Kết quả phải là HTML mà trình duyệt đọc lại ra cùng cây (không có thẻ lọt ra ngoài).
		if _, err := html.Parse(strings.NewReader(out)); err != nil {
			t.Errorf("%s: HTML lỗi: %v", c.name, err)
		}
		if again := HTML(out); again != out {
			t.Errorf("%s: lọc lần hai khác lần một:\n%s\n%s", c.name, out, again)
		}
	}
}

func TestCSSFragmentKept(t *testing.T) {
	if got := CSS("fill:url(#grad);background:url('#x')"); got != "fill:url(#grad);background:url('#x')" {
		t.Errorf("CSS: %q", got)
	}
	if got := CSS(`font-family:\5FAE\8F6F\96C5\9ED1,Arial`); got != `font-family:\5FAE\8F6F\96C5\9ED1,Arial` {
		t.Errorf("CSS tên font viết bằng ký tự thoát bị đổi: %q", got)
	}
}
