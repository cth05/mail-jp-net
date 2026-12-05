// Package nourl xoá mọi URL khỏi nội dung thư trước khi trả cho trang người dùng
// (trang quản trị và REST API admin vẫn thấy thư nguyên vẹn). Xoá lặng lẽ, không để
// lại dấu hiệu gì: liên kết mất href, ảnh/âm thanh/khung nhúng từ xa bị bỏ hẳn,
// url() trong CSS bị bỏ, chuỗi URL trong chữ bị cắt khỏi văn bản.
//
// Thế nào là URL trong chữ:
//   - có scheme: https://…, http://…, ftp://…, myapp://… và mailto:…;
//   - bắt đầu bằng www.;
//   - tên miền trần có đuôi là tên miền cấp cao thật (theo danh sách ICANN), có thể
//     kèm cổng và đường dẫn: example.com, bit.ly/abc, shop.example.co.jp:8080/x.
//
// Địa chỉ email không bị đụng tới (tên miền ngay sau @ hoặc phần tên trước @ không
// tính là URL). Một số đuôi trùng phần mở rộng tệp phổ biến (README.md, app.py,
// file.zip…) không tính là tên miền trần.
package nourl

import (
	"bytes"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/publicsuffix"
)

const (
	urlChars    = "[!#-&(-+\\x2D-;=?-_a-~]"
	cssURLChars = "[!#-&*+\\x2D-;=?-_a-~]"
)

var (
	// scheme://…, mailto:…, www.…, tên miền trần (kiểm tra thêm ở isBareDomain). Ký tự
	// của URL: ASCII in được, trừ khoảng trắng " ' < > ` và dấu phẩy — chữ Nhật/Việt
	// liền sau URL không bị tính vào URL, và URL trong CSV không ăn sang ô kế bên.
	reURL = regexp.MustCompile(`(?i)` +
		`\b[a-z][a-z0-9+.\-]{1,30}://` + urlChars + `*` +
		`|\bmailto:` + urlChars + `+` +
		`|\bwww\d{0,3}\.` + urlChars + `+` +
		`|\b(?:[a-z0-9](?:[a-z0-9\-]{0,61}[a-z0-9])?\.)+(?:xn--[a-z0-9\-]{1,59}|[a-z]{2,24})\b(?::\d{1,5})?(?:[/?#]` + urlChars + `*)?`)
	// Chỉ URL có scheme và www. — dùng cho CSS, nơi "tên.miền" thường là bộ chọn (.nav.link);
	// dừng ở dấu ngoặc để không ăn mất ")" của url(…)/image-set(…).
	reURLStrict = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.\-]{1,30}://` + cssURLChars + `*|\bwww\d{0,3}\.` + cssURLChars + `+`)
	reHost      = regexp.MustCompile(`(?i)^(?:[a-z0-9\-]+\.)+([a-z0-9\-]+)`)

	// Đuôi là tên miền cấp cao nhưng hay gặp làm phần mở rộng tệp.
	fileLikeTLD = map[string]bool{"zip": true, "mov": true, "md": true, "py": true, "sh": true, "rs": true, "ps": true, "pm": true}
)

// isBareDomain: m (khớp nhánh tên miền trần) có đuôi là TLD thật, không phải tên tệp.
func isBareDomain(m string) bool {
	h := reHost.FindStringSubmatch(m)
	if h == nil {
		return false
	}
	tld := strings.ToLower(h[1])
	if fileLikeTLD[tld] {
		return false
	}
	if strings.HasPrefix(tld, "xn--") {
		return true
	}
	ps, icann := publicsuffix.PublicSuffix(tld)
	return icann && ps == tld
}

// trimTail trả độ dài của m sau khi bỏ dấu câu ở cuối (thuộc câu văn, không thuộc URL),
// giữ ")" nếu URL có "(" tương ứng (ví dụ …/Foo_(bar)).
func trimTail(m string) int {
	for len(m) > 0 {
		r, size := utf8.DecodeLastRuneInString(m)
		switch r {
		case '.', ',', ';', ':', '!', '?', '\'', '"', ']', '}', '>', '»', '”', '’', '…', '、', '。', '，', '）':
		case ')':
			if strings.Count(m, "(") >= strings.Count(m, ")") {
				return len(m)
			}
		default:
			return len(m)
		}
		m = m[:len(m)-size]
	}
	return 0
}

// isClosingPunct: s bắt đầu bằng dấu câu đứng sau từ (dấu chấm, phẩy, ngoặc đóng…).
func isClosingPunct(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return strings.ContainsRune(".,;:!?)]」』）。、，", r)
}

func isWordByte(c byte) bool {
	return c == '_' || c == '-' || c == '.' || c == '@' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func strip(s string, re *regexp.Regexp, bare bool) string {
	locs := re.FindAllStringIndex(s, -1)
	if locs == nil {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	last := 0
	for _, l := range locs {
		start, end := l[0], l[1]
		m := s[start:end]
		lower := strings.ToLower(m)
		isScheme := strings.Contains(lower, "://") || strings.HasPrefix(lower, "mailto:") || strings.HasPrefix(lower, "www")
		if !isScheme {
			// Tên miền trần: bỏ qua nếu là một phần của địa chỉ email hay của từ dài hơn.
			if !bare || (start > 0 && isWordByte(s[start-1])) || (end < len(s) && s[end] == '@') || !isBareDomain(m) {
				continue
			}
		}
		end = start + trimTail(m)
		if end == start || start < last {
			continue
		}
		prevSpace := start > last && (s[start-1] == ' ' || s[start-1] == '\t')
		switch {
		case prevSpace && end < len(s) && isClosingPunct(s[end:]):
			// "xem https://x." → "xem." (không để dấu câu đứng lẻ sau khoảng trắng)
			b.WriteString(s[last : start-1])
		default:
			b.WriteString(s[last:start])
			// Bỏ một khoảng trắng thừa: "xem https://x tại" → "xem tại".
			if (start == 0 || prevSpace) && end < len(s) && (s[end] == ' ' || s[end] == '\t') {
				end++
			}
		}
		last = end
	}
	b.WriteString(s[last:])
	return b.String()
}

var (
	reSpaces2  = regexp.MustCompile(`[ \t]{2,}`)
	reTrailing = regexp.MustCompile(`(?m)[ \t]+$`)
	reBlanks   = regexp.MustCompile(`\n{3,}`)
)

// Text xoá URL khỏi văn bản nhiều dòng (thân thư dạng chữ, tệp đính kèm dạng chữ),
// dọn khoảng trắng cuối dòng và dòng trống thừa sinh ra sau khi xoá.
func Text(s string) string {
	out := strip(s, reURL, true)
	if out == s {
		return s
	}
	out = reTrailing.ReplaceAllString(out, "")
	return strings.TrimSpace(reBlanks.ReplaceAllString(out, "\n\n"))
}

// Line xoá URL khỏi một dòng (tiêu đề, tên người gửi, đoạn trích, tên tệp).
func Line(s string) string {
	out := strip(s, reURL, true)
	if out == s {
		return s
	}
	return strings.TrimSpace(reSpaces2.ReplaceAllString(out, " "))
}

// Raw xoá URL khỏi một tệp dạng chữ (CSV, JSON, RTF, .ics…) mà không dọn khoảng trắng
// hay dòng trống, để tệp đổi ít nhất có thể.
func Raw(s string) string { return strip(s, reURL, true) }

// reXMLNS là khai báo không gian tên XML của các tổ chức chuẩn (W3C, OASIS, Microsoft,
// Adobe…). Chúng là tên định danh chứ không phải liên kết, và bỏ đi thì tệp XML/SVG hỏng.
var reXMLNS = regexp.MustCompile(`(?i)\bxmlns(?::[\w.\-]+)?\s*=\s*(?:"https?://(?:www\.w3\.org|purl\.org|schemas\.[a-z0-9.\-]+|ns\.adobe\.com|docs\.oasis-open\.org)/[^"<>\s]*"|'https?://(?:www\.w3\.org|purl\.org|schemas\.[a-z0-9.\-]+|ns\.adobe\.com|docs\.oasis-open\.org)/[^'<>\s]*')`)

// XML xoá URL khỏi tệp XML/SVG như Raw nhưng giữ khai báo xmlns của tổ chức chuẩn.
func XML(s string) string {
	locs := reXMLNS.FindAllStringIndex(s, -1)
	if len(locs) == 0 {
		return Raw(s)
	}
	var b strings.Builder
	last := 0
	for _, l := range locs {
		b.WriteString(Raw(s[last:l[0]]))
		b.WriteString(s[l[0]:l[1]])
		last = l[1]
	}
	b.WriteString(Raw(s[last:]))
	return b.String()
}

// Snippet xoá URL khỏi đoạn trích đầu thư. Đoạn trích đã bị cắt ngắn (kết thúc bằng
// "…") có thể chứa nửa đầu của một URL mà regex không còn nhận ra (example.c…), nên
// từ cuối cùng bị bỏ nếu trông giống một phần URL.
func Snippet(s string) string {
	body, cut := strings.CutSuffix(s, "…")
	if !cut {
		return Line(s)
	}
	if i := strings.LastIndexAny(body, " \t\n"); i >= 0 {
		if strings.ContainsAny(body[i+1:], "./:@") {
			body = body[:i]
		}
	} else if strings.ContainsAny(body, "./:") {
		body = ""
	}
	body = Line(body)
	if body == "" {
		return ""
	}
	return body + "…"
}

var (
	reCSSImport = regexp.MustCompile(`(?i)@import\s+[^;]*;?`)
	reCSSURL    = regexp.MustCompile(`(?i)\burl\s*\(\s*(?:"[^"]*"|'[^']*'|[^)]*)\)`)
	reCSSFrag   = regexp.MustCompile(`(?i)^url\s*\(\s*["']?#`)
	reCSSEscape = regexp.MustCompile(`\\[0-9a-fA-F]{1,6}[ \t\n\f]?|\\[^\n0-9a-fA-F]`)
	reCSSDanger = regexp.MustCompile(`(?i)url\s*\(|@import|://|www\d{0,3}\.|image-set|\bsrc\s*\(`)
)

// CSS bỏ @import, url(…) (trừ url(#id) trỏ vào chính tài liệu) và URL có scheme/www.
// CSS viết bằng ký tự thoát để lách (\75 rl(…)) được giải trước khi lọc; CSS bình
// thường (kể cả tên font viết bằng ký tự thoát) giữ nguyên.
func CSS(s string) string {
	if strings.Contains(s, `\`) {
		if dec := unescapeCSS(s); reCSSDanger.MatchString(dec) {
			s = dec
		}
	}
	s = reCSSImport.ReplaceAllString(s, "")
	s = reCSSURL.ReplaceAllStringFunc(s, func(m string) string {
		if reCSSFrag.MatchString(m) {
			return m
		}
		return "none"
	})
	return strip(s, reURLStrict, false)
}

func unescapeCSS(s string) string {
	return reCSSEscape.ReplaceAllStringFunc(s, func(m string) string {
		if !isHex(m[1]) {
			return m[1:]
		}
		var r rune
		for _, c := range []byte(strings.TrimRight(m[1:], " \t\n\f")) {
			r = r<<4 | rune(hexVal(c))
		}
		if r == 0 || r > utf8.MaxRune {
			return "\uFFFD"
		}
		return string(r)
	})
}

func isHex(c byte) bool { return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' }

func hexVal(c byte) byte {
	switch {
	case c >= '0' && c <= '9':
		return c - '0'
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10
	default:
		return c - 'A' + 10
	}
}

// Phần tử bị bỏ cùng toàn bộ nội dung bên trong: chạy script, nhúng tài nguyên ngoài,
// nội dung không hiển thị, và SVG/MathML (cây con riêng, dễ giấu liên kết).
var dropElement = map[string]bool{
	"script": true, "noscript": true, "iframe": true, "frame": true, "frameset": true, "noframes": true,
	"object": true, "embed": true, "applet": true, "audio": true, "video": true, "noembed": true,
	"xmp": true, "plaintext": true, "template": true, "portal": true, "svg": true, "math": true,
	"link": true, "source": true, "track": true, "param": true,
}

// Thuộc tính mang URL: bỏ hẳn.
var urlAttr = map[string]bool{
	"href": true, "src": true, "srcset": true, "action": true, "formaction": true, "background": true,
	"poster": true, "data": true, "cite": true, "longdesc": true, "lowsrc": true, "dynsrc": true,
	"ping": true, "manifest": true, "codebase": true, "archive": true, "profile": true, "icon": true,
	"classid": true, "usemap": true, "itemtype": true, "itemid": true, "srcdoc": true, "xmlns": true,
	"xml:base": true, "attributionsrc": true, "imagesrcset": true,
}

var reDataImage = regexp.MustCompile(`(?i)^\s*data:image/(?:png|gif|jpe?g|webp|bmp);base64,`)

// HTML xoá URL khỏi HTML của thư. HTML được dựng thành cây DOM theo chuẩn HTML5 (như
// trình duyệt), dọn trên cây rồi xuất lại:
//   - liên kết mất href (chữ vẫn còn, không bấm được);
//   - ảnh từ xa bị bỏ hẳn, chỉ giữ ảnh nhúng sẵn trong thư (data:image);
//   - script, khung nhúng, âm thanh/video, SVG, chú thích bị bỏ;
//   - url() và @import trong CSS bị bỏ; URL trong chữ bị xoá.
func HTML(src string) string {
	if strings.TrimSpace(src) == "" {
		return src
	}
	doc, err := html.Parse(strings.NewReader(src))
	if err != nil {
		return html.EscapeString(Text(src))
	}
	clean(doc)
	var b bytes.Buffer
	b.Grow(len(src))
	if err := html.Render(&b, doc); err != nil {
		return ""
	}
	return b.String()
}

func clean(n *html.Node) {
	for c := n.FirstChild; c != nil; {
		next := c.NextSibling
		switch c.Type {
		case html.CommentNode:
			n.RemoveChild(c) // chú thích (kể cả <!--[if mso]>…) có thể chứa URL
		case html.TextNode:
			if n.Type == html.ElementNode && n.Data == "style" && n.Namespace == "" {
				// nội dung <style> xuất nguyên văn: lọc CSS và không để lọt "<" (</style>)
				c.Data = strings.ReplaceAll(CSS(c.Data), "<", `\3c `)
			} else {
				c.Data = strip(c.Data, reURL, true)
			}
		case html.ElementNode:
			if c.Namespace != "" || dropElement[c.Data] || (c.Data == "meta" && hasAttr(c, "http-equiv")) ||
				((c.Data == "img" || c.Data == "image" || (c.Data == "input" && strings.EqualFold(attr(c, "type"), "image"))) && !reDataImage.MatchString(attr(c, "src"))) {
				n.RemoveChild(c) // ảnh từ xa: bỏ hẳn, không để khung ảnh vỡ
				break
			}
			c.Attr = cleanAttrs(c.Data, c.Attr)
			clean(c)
		}
		c = next
	}
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Namespace == "" && a.Key == key {
			return a.Val
		}
	}
	return ""
}

func hasAttr(n *html.Node, key string) bool {
	for _, a := range n.Attr {
		if a.Namespace == "" && a.Key == key {
			return true
		}
	}
	return false
}

func cleanAttrs(tag string, attrs []html.Attribute) []html.Attribute {
	out := attrs[:0]
	for _, a := range attrs {
		k := strings.ToLower(a.Key)
		switch {
		case a.Namespace != "":
			continue // xlink:href, xml:base…
		case strings.HasPrefix(k, "on"):
			continue // trình xử lý sự kiện (không chạy được trong sandbox, nhưng có thể chứa URL)
		case k == "src" && (tag == "img" || tag == "input" || tag == "image") && reDataImage.MatchString(a.Val):
			// ảnh nhúng sẵn trong thư (cid: đã đổi thành data:image)
		case urlAttr[k] || strings.Contains(k, ":"):
			continue
		case k == "style":
			a.Val = CSS(a.Val)
			if strings.TrimSpace(a.Val) == "" {
				continue
			}
		case k == "content" || k == "value" || k == "title" || k == "alt" || k == "label" || k == "placeholder" || strings.HasPrefix(k, "data-") || strings.HasPrefix(k, "aria-"):
			a.Val = Line(a.Val)
		default:
			a.Val = strip(a.Val, reURLStrict, false)
		}
		out = append(out, a)
	}
	return out
}
